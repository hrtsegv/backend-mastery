---
title: "Replacing one server creates two majorities"
sidebar_label: "Raft III: snapshots and members"
description: "The log grows forever, and the list of servers changes while they vote. When a snapshot is worth it, why a new server needs 20 minutes, two majorities without a common server, and the error that sat in Raft's own dissertation for a year."
---

# Replacing one server creates two majorities

A server has a broken disk. An engineer changes the list in the configuration: `1, 2, 3` becomes `1, 2, 4`. The change goes to the servers one after the other, as usual. For a few seconds, some have the old list and others the new one.

In these seconds, 1 and 3 elect a leader. That is a majority of the old list. 2 and 4 elect one too. That is a majority of the new list. Both elections are valid, and both leaders confirm writes.

:::tip[Predict first]
You change a cluster in one step. In which cases can a majority of the old list and one of the new list have no server in common: adding one, adding two, replacing one of three, replacing one of five? Second question: a new server needs 100 GB of data at 100 MB/s, while the others write 20 MB/s. How long until it is up to date?
:::

## The log has to end somewhere

A log that contains every command since the beginning grows forever. After a restart, a server would have to execute all of them again. So each server occasionally stores a **snapshot**: the complete state of the state machine, plus

- the index and the term of the last entry it contains, for the comparison with the next one,
- the list of members at this point,
- and the sessions of the clients. That one is forgotten most often, and [Chapter 12](./12-exactly-once-effects.md) shows the result.

Afterwards it may delete the log up to there. Each server does this on its own, without asking anybody. All entries in the snapshot are committed, so there is nothing left to agree on.

### When?

Too often costs disk bandwidth, too rarely costs time at the restart and space. A simple rule: when the log is larger than the last snapshot, times a factor. Then the snapshots cost, at most, a constant share of the writes.

etcd goes by the number of entries: a snapshot of the log's position every 10,000 entries, and it keeps 5,000 more for slow followers **[Implementation detail: etcd 3.7]**. The reserve is important. A follower that is 4,000 entries behind gets these. One that is further behind than the log reaches back needs *everything*.

### While it's being written

A state of 8 GB isn't written in an instant, and commands go on arriving. You need a view that doesn't change: persistent data structures, a database with [MVCC](../08-databases/05-mvcc.md), or `fork` with copy-on-write as in Redis. Copying the state while holding a lock is the simplest way, and it stops the cluster for seconds.

### A follower that is too far behind

If the leader no longer has the entry that a follower needs, it sends the snapshot (`InstallSnapshot`). The follower *replaces* its state and its log. This is the same path that a new server takes, and it takes a while.

One exception is easy to overlook. A snapshot can arrive late, when the follower already has the snapshot's last entry and more. Then everything after it has to **stay**: the follower has confirmed these entries, and the leader is counting on them. Rule 6 for this message in Figure 13 of the paper says so.

| State | Snapshot at 100 MB/s | ... plus what is written meanwhile (20 MB/s) |
|---:|---:|---:|
| 2 GB | 20 s | 25 s |
| 8 GB | 80 s | 100 s |
| 100 GB | 1,000 s | **21 minutes** |
| 1,000 GB | 10,000 s | 3.5 hours |

The right column is `state / (100 − 20)`. During the transfer, new entries accumulate, and during their transfer, some more. If the others write as fast as the new one can read, it **never** catches up.

Two consequences. First: during this time, the cluster has one server less than planned. With three, a second failure stops everything. Second: the transfer competes with normal work for disk and network, on the *leader* of all places. Limit it, and don't let two servers catch up at once.

This is why large systems don't put a terabyte into one Raft group, but [many small ones](./07-consensus-in-production.md#many-small-groups).

## Changing the list of members

The proof in [Chapter 4](./04-raft-safety.md) needs one thing: two majorities share a server. That is true for majorities of *the same* list. `memberlab` checks all pairs of an old and a new one:

| Change | | Pairs without a common server |
|---|---|---:|
| add one | `{1 2 3}` → `{1 2 3 4}` | **0** of 12 |
| remove one | `{1 2 3 4 5}` → `{1 2 3 4}` | **0** of 40 |
| add two | `{1 2 3}` → `{1 2 3 4 5}` | 3 of 30 |
| remove two | `{1 2 3 4 5}` → `{1 2 3}` | 3 of 30 |
| **replace one** of three | `{1 2 3}` → `{1 2 4}` | 2 of 9 |
| replace one of five | `{1 2 3 4 5}` → `{1 2 3 4 6}` | 6 of 100 |

Replacing is *two* changes: remove and add. That is why the engineer had a problem.

From this follows the simplest safe method: **change one server at a time.** Then two neighboring lists always have a common server.

The list itself is an entry in the log. It counts for a server **from the moment that it is in its log**, not only once it is committed. That sounds careless, but a server can't know when an entry is committed, and the proof only needs neighboring lists to overlap.

### The error in the dissertation

This method is in Ongaro's dissertation, with a proof on paper. About a year later, on 10 July 2015, the author wrote to the mailing list that it had an error. `memberlab` finds it, with four servers, in six steps:

```text
1. S1 becomes the leader of term 1, with the votes of S1 S3 S4
2. S1 appends a new list to its log: {1 2 3}  (removes 4, nobody has it yet)
3. S2 becomes the leader of term 2, with the votes of S2 S3 S4
4. S1 becomes the leader of term 3, with the votes of S1 S3
   ← majority of ITS list {1 2 3}
5. S2 appends a new list to its log: {1 2 4}  (removes 3)
6. S2 becomes the leader of term 3, with the votes of S2 S4
   ← majority of ITS list {1 2 4}
   → term 3 has two leaders
```

Each of the two changed only one server. But they started from the same old list, *without knowing about each other*. `{1 2 3}` and `{1 2 4}` aren't neighbors. They are the replacement from the table above.

The remedy is one line: **a leader may only change the list after it has committed an entry of its own term.** Then it knows that no older, unknown change can come back. With the empty entry at the beginning of each term, this costs almost nothing. With this rule, the search goes through 950,035 situations and finds nothing.

It is the same principle as in the trap of Chapter 4. A new leader doesn't know the past until something of its own is committed.

### Several at once: joint consensus

The original paper describes the general method. In between, there is a transitional list "old *and* new". During this time, every decision needs **two** majorities: one of the old list, one of the new one.

```mermaid
flowchart LR
    A["old list<br/>{1 2 3}"] --> B["transition<br/>majority of {1 2 3}<br/>AND majority of {1 2 4}"] --> C["new list<br/>{1 2 4}"]
```

It allows any change in one go, and a replacement never passes through a state with four or two servers. etcd's library supports both. CockroachDB uses joint consensus, because its ranges move all the time.

## Replacing a server in practice

**First without a vote.** A new server with an empty disk that counts immediately makes the cluster *less* safe: four members, three are needed, and one of them can't confirm anything for the next 20 minutes. So it first joins as a **learner**. It gets everything and doesn't vote. When it has caught up, it becomes a full member. etcd refuses the promotion as long as the learner has less than 90% of the leader's log **[Implementation detail: etcd 3.7]**.

**Dead server: remove first, then add.** Three members, one is dead:

| Order | In between | If the new one doesn't start |
|---|---|---|
| add, then remove | 4 members, 3 needed, **2 alive** plus the new one | no majority any more, and no way back |
| **remove, then add** | 2 members, 2 needed, 2 alive | everything goes on |

A typing error in the new server's address is enough for the first line. etcd's documentation warns about exactly this.

**A new server needs a new name.** A server that has lost its disk has forgotten its votes and confirmations. If it returns with its old ID, it breaks its promises. It is a new server that happens to have the same address.

**Whoever has been removed doesn't know it.** It gets no more heartbeats, loses patience, and asks for votes with ever higher terms. Pre-vote alone isn't enough here, because its log may be good enough. Servers also refuse as long as they have heard from a leader within the last election timeout **[Implementation detail: `CheckQuorum` in etcd-io/raft]**.

## When the majority is gone

Two of three servers are lost for good. The third has all the data and isn't allowed to do anything. No protocol can help here, because the third can't know whether the others are dead or only cut off.

Only a person can decide that. All systems have a command for it: start a new cluster from this server's data or from a backup. It means:

- What the two others had confirmed and this one didn't have is **lost**.
- If the two others weren't dead after all, there are now two clusters. Make sure that they can't come back, *before* you run the command.
- It must be a new cluster with a new ID, so that old servers can't join by accident.

Practice this once with a copy, before you need it. Until you've done it, your recovery time is unknown.

## What breaks this design?

- **The list comes from the configuration management.** It changes files, not a log. The members must be changed with the cluster's own command.
- **A deployment that replaces machines** ("cattle, not pets"). Three new machines in three minutes, each with an empty disk. After the second one, the majority has amnesia.
- **Automatic replacement of slow servers.** With a slow network, all are slow. Limit it to one at a time, and to a rate.
- **Snapshots that are never read.** Restore one regularly, and compare a checksum.
- **An even number, permanently.** Four members survive as much as three. As an intermediate state, it is fine.
- **Five servers in two data centers.** Three here, two there: if the first one fails, there is no majority. You need a third location, if only for one vote.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/memberlab      # 20 seconds, no server needed
```

Draw the six steps of the dissertation's error, with the logs of all four servers after each step. At which step does the new rule intervene? Then calculate for a system that you know: how large is the state, how fast is the disk, and how long is one server missing after a replacement?

## Exercises

1. **By hand.** Five servers, two are to be replaced by two new ones. Write down the sequence of lists with single changes. How many servers are needed at each step, and which step is the most dangerous one?
2. **Calculation.** 400 GB, 150 MB/s for reading, 60 MB/s of new writes. How long does the new server take? What if you limit the transfer to 50 MB/s, so as not to disturb the leader?
3. **Design.** A cluster in Kubernetes: `StatefulSet` with three replicas and local disks. A node fails for good. What happens automatically, what must not happen automatically, and what does the operator have to do, in which order?
4. **Runbook.** Write the instructions for "two of three etcd servers are gone for good". Begin with the question that has to be answered before the first command.

## Common misconceptions

- **"A change of the members is configuration."** It is an entry in the log, with the same rules as the data, and one more.
- **"Replacing one server is one change."** It is two.
- **"More servers during the replacement make it safer."** A fourth one without data makes it less safe.
- **"Raft has a proof, so it's correct."** The proof on paper for this part overlooked a case for a year. A proof belongs to exactly the version that was proven.

## Interview perspective

"How do you replace a server in a Raft cluster?" separates those who have read the paper from those who have operated one. Say: first as a learner without a vote, wait until it has caught up, then make it a member, one change at a time. With a dead server, remove it first, and explain why with a number: four members, three needed, two alive. If you are asked for the reason behind "one at a time", draw `{1 3}` and `{2 4}`.

## Solution to the prediction

Adding or removing *one* is safe. Adding two and replacing one aren't, no matter whether it is one of three (2 of 9 pairs) or one of five (6 of 100).

**21 minutes.** 100 GB at 100 MB/s are 1,000 seconds, but in this time another 20 GB arrive, and so on. It is 100 GB / 80 MB/s = 1,250 seconds. All that time, the cluster has one server less.

## Summary

Snapshots end the log. They contain the state, the last index with its term, the members, and the sessions. A server that falls too far behind gets the whole snapshot, and with large states this takes hours, in which one server is missing. Changing the members is dangerous because majorities of different lists don't have to overlap. One at a time is safe if the leader has first committed something of its own term, or several at once with a transition that needs both majorities. New servers first join without a vote, dead ones are removed first. If the majority is lost, only a person can decide, and that costs data.

## Further reading

- [Consensus: Bridging Theory and Practice](https://web.stanford.edu/~ouster/cgi-bin/papers/OngaroPhD.pdf) — Diego Ongaro, 2014 (type: dissertation). Chapter 4 on members, chapter 5 on snapshots.
- [Bug in single-server membership changes](https://groups.google.com/g/raft-dev/c/t4xj6dJTP6E/m/d2D9LrWRza8J) — Diego Ongaro, 2015 (type: mailing list). The author describes an error in the proof. A model of how to do it.
- [etcd learner design](https://etcd.io/docs/v3.7/learning/design-learner/) — etcd documentation (type: design document). What goes wrong when you add a member, with pictures.
