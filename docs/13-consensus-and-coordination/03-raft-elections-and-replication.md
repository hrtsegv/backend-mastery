---
title: "One leader, one log, 1.2 seconds without either"
sidebar_label: "Raft I: elections and replication"
description: "Terms, votes and an ordered log, followed message by message through etcd's Raft library. What an election timeout costs in both directions, why the first entry of a leader is empty, and how 100 clients share one fsync."
---

# One leader, one log, 1.2 seconds without either

The cluster loses its leader for a bit more than a second whenever a server fails. That annoys somebody, and they reduce the election timeout from 1,000 to 100 ms. In the test, the failover now takes an eighth of a second.

In production, the leader changes several times per hour. Nobody has failed. Each time, a server only stood still for a moment, the others lost patience, and all clients had to look for a new leader.

:::tip[Predict first]
Raft's leader fails. Election timeouts are chosen randomly between 1 and 1.9 s. How long does it take, at the median, until the cluster can confirm something again: 0.5 s, 1.2 s or 2 s? What about a timeout of 100 to 190 ms, if one message takes 45 ms? And: each write needs an `fsync` of 1 ms. How many writes per second does a cluster manage with one client, and how many with 1,000?
:::

## The idea

Raft splits the problem from the last two chapters into parts that you can think about one at a time:

1. **Elect** a leader. At most one per term.
2. The leader **copies** its log to the others.
3. A **safety rule** makes sure that no leader is missing anything that was confirmed.

Everything flows in one direction. Clients talk to the leader, the leader writes to its log, and the others copy it. This chapter is about 1 and 2. [Chapter 4](./04-raft-safety.md) is about 3.

## The state of a server

| | Where | Contains |
|---|---|---|
| `currentTerm` | **disk** | the highest term that it has seen |
| `votedFor` | **disk** | whom it has voted for in this term |
| `log[]` | **disk** | entries: index, term, command |
| `commitIndex` | memory | up to here, everything is final |
| `lastApplied` | memory | up to here, the state machine has executed everything |
| `nextIndex[]`, `matchIndex[]` | memory, only the leader | what each follower gets next, and what it certainly has |

The upper three must be on the disk *before* the server answers a message. The lower ones can be lost, because they can be found out again.

A server is always one of three things:

```mermaid
stateDiagram-v2
    [*] --> Follower
    Follower --> Candidate: heard nothing for too long
    Candidate --> Leader: votes from a majority
    Candidate --> Candidate: nobody has won. New term
    Candidate --> Follower: somebody else leads
    Leader --> Follower: has seen a higher term
```

**The term** is the ballot number of [Chapter 2](./02-paxos.md). It is part of every message. Whoever sees a higher one adopts it immediately and becomes a follower. Whoever gets a message with a lower one refuses it and names its own. With this, old leaders resign as soon as they hear anything new.

## Two messages are enough

**RequestVote**: "I am a candidate in term 8. My log ends with index 41, term 7." A server votes yes if three things hold:

- the term isn't older than its own,
- it hasn't voted for somebody else in this term,
- the candidate's log is at least as new as its own: first compare the last term, then the length ([Module 12](../12-replication-and-consistency/09-leader-election-without-consensus.md) showed why in this order).

**AppendEntries**: "I am the leader in term 8. *After* index 41, term 7, comes this. Everything up to 40 is committed." It serves as a heartbeat too, then it is empty. A follower:

- refuses if the term is old,
- refuses if it doesn't have **exactly this entry** 41 of term 7,
- otherwise appends the new ones, and deletes its own from the first contradiction on,
- raises its `commitIndex`.

If the follower refuses, the leader goes back one step and tries again, until they find the last entry that they have in common.

## Followed message by message

`raftlab` runs etcd's Raft library, version 3.7.0, in virtual time. One way takes 1 ms, writing to the disk takes 2 ms. Three servers start with term 1, S3 is the first to lose patience:

```text
110.1 ms  S3 → S1, S2  would you vote for me in term 2?
                       My log ends with index 1, term 1
111.1 ms  S1, S2 → S3  yes
114.1 ms  S3 → S1, S2  vote for me in term 2
117.1 ms  S1, S2 → S3  yes
118.1 ms  S3 is the LEADER, term 2
118.1 ms  S3 → S1, S2  append after index 1, term 1: [index 2, term 2, empty]
121.1 ms  S1, S2 → S3  I have everything up to index 2
122.1 ms  S3 knows that index 2 is committed
```

Three things are worth a second look.

**It asks twice.** The first question is the *pre-vote*. It changes nothing: nobody writes anything, nobody raises their term. Without it, a server that has been cut off for an hour would come back with a term that's about 2,500 higher, and force a healthy leader to resign. This isn't in the short version of the paper, but it is in Ongaro's dissertation, and etcd uses it.

**The disk takes more time than the network.** S3 decides at 112.1 ms to become a candidate, but the message only leaves at 114.1 ms, once its vote for itself is on the disk. The others need 2 ms for the same reason.

**The first entry is empty.** A new leader doesn't know which old entries are committed. With an entry of its own term, it finds out. Chapter 4 explains why it isn't allowed to simply count.

Now a write:

```text
170.0 ms  a client sends x=1 to the leader
170.0 ms  S3 → S1, S2  append after index 2, term 2: [index 3, term 2, x=1]
                       (committed up to 2)
173.0 ms  S1, S2 → S3  I have everything up to index 3
174.0 ms  S3 knows that index 3 is committed, and applies it
175.0 ms  S1, S2 know it too, with the next message
```

After 4 ms the client has its answer: one round trip plus one write to a disk. The leader sends the entry to the followers *while* it writes to its own disk. This is allowed, because it only counts itself once it is done **[Implementation detail: etcd-io/raft 3.7]**.

The followers learn about it one message later. That is why a follower is always a little behind, even without any trouble. Reading from it is a question of its own ([Chapter 6](./06-raft-clients-and-reads.md)).

## What does committed mean?

An entry is **committed** when the leader has seen that a majority has it on disk, *in the leader's own term*. From then on:

- it never disappears again,
- it is executed by all servers at this position,
- everything before it is committed too.

"Committed" isn't a property that somebody writes down. It is a fact about several disks, and each server finds out about it a little later. A client that gets no answer therefore doesn't know the result. Its entry may be committed later, even under the next leader.

## How long is nobody there?

The leader crashes. How long does it take until a new one has committed something? 500 runs each:

| Election timeout | One way | p50 | p99 | Worst | Elections | Needless changes per hour |
|---|---:|---:|---:|---:|---:|---:|
| 1 to 1.9 s (etcd's default) | 0.25 ms | **1,213 ms** | 1,849 ms | 1,878 ms | 1.00 | 0.5 |
| the same, five servers | 0.25 ms | 1,059 ms | 1,586 ms | 1,698 ms | 1.00 | 0.5 |
| 100 to 190 ms | 0.25 ms | **128 ms** | 231 ms | 314 ms | 1.01 | **5.0** |
| 5 to 9.5 s | 0.25 ms | 6,039 ms | 9,223 ms | 9,368 ms | 1.00 | 0 |
| 1 to 1.9 s | 45 ms | 1,520 ms | 3,474 ms | 4,559 ms | 1.07 | 0.5 |
| 100 to 190 ms | **45 ms** | 705 ms | 2,922 ms | 3,831 ms | **3.07** | 5.0 |

The last column belongs to a second experiment. Nobody crashes there, but each server stands still every 5 minutes, for 0.3 s on average: a long GC pause, a busy disk, a virtual machine that is moved.

- **The election itself costs almost nothing.** Two round trips. What you wait for is the timeout.
- **A short timeout has a price.** Ten times as many needless changes. Each one is a small outage.
- **The timeout must fit the distance.** With 45 ms one way, one election needs two rounds of 90 ms plus the disk. With a timeout of 100 ms, the next candidate begins before the first one has finished. It takes three attempts on average, and the short timeout gains only half of what it promises.

The paper demands: broadcast time ≪ election timeout ≪ time between failures. etcd recommends an election timeout of at least ten times the round trip **[Common practice]**, with a heartbeat of about one round trip. The defaults are 100 ms for the heartbeat and 1,000 ms for the election **[Implementation detail: etcd 3.7]**.

Why random? If all of them waited for the same time, all would become candidates simultaneously, vote for themselves, and nobody would win. In the paper, with no randomness, elections regularly took longer than 10 seconds. With only 5 ms of it, the median downtime was 287 ms.

:::note[Planned changes are cheap]
If you restart the leader yourself, let it hand over first. It brings a follower up to date and tells it to begin an election *immediately*, without waiting for a timeout. On a real etcd, the gap is 8 to 205 ms long, depending on when the client tries again, instead of 1.2 s ([Chapter 7](./07-consensus-in-production.md)).
:::

## How many writes per second?

One write needs an `fsync`, on a majority. If the disk needs 1 ms on average, you might think: 1,000 per second, and that is it. One way 0.25 ms, three servers:

| Clients | Writes per second | p50 | p99 | Writes per fsync |
|---:|---:|---:|---:|---:|
| 1 | 662 | 1.3 ms | 4.9 ms | 1.0 |
| 10 | 2,922 | 3.1 ms | 8.7 ms | 3.8 |
| 100 | 27,879 | 3.4 ms | 8.1 ms | 35.9 |
| 1,000 | **237,647** | 4.0 ms | 9.2 ms | **313.3** |

While the disk is writing, new commands arrive, and they are written together with the next `fsync`. This is group commit from [Module 07](../07-storage-engines/02-durability-protocols.md), on several machines at once. The leader also doesn't wait for an answer before it sends the next batch.

This model counts only the network and the disk. A real server also needs CPU for each command, and so the last line is an upper limit, not a promise. etcd's documentation shows 44,341 writes per second with 1,000 clients, measured with an old version, and Chapter 7 measures 14,122 with 100 clients on a laptop.

Distance changes the picture:

| Three servers | Clients | Writes per second | p50 |
|---|---:|---:|---:|
| one follower is 50 ms away | 100 | 23,330 | 4.0 ms |
| both followers are 50 ms away | 1 | **10** | 100.3 ms |
| both followers are 50 ms away | 100 | 1,000 | 102.5 ms |

**The leader waits for the fastest majority.** A distant third server costs almost nothing in latency. If two are far away, each write costs a round trip, always. Batches help with the throughput, and nothing helps with the latency.

With five servers, the throughput *falls* a little, from 27,879 to 26,108. More servers make consensus safer, not faster.

## What breaks this design?

- **The election timeout copied from a different network.** Measure the round trip between the servers, at the p99, and multiply by ten.
- **A disk that is shared with others.** One `fsync` takes 2 seconds because a backup is running. The leader can't send heartbeats if it writes to the disk in the same loop, and loses its office.
- **A follower that is slowly falling behind.** Nobody notices, because the majority is fast enough. When one of the two fast ones fails, the cluster waits for the slow one. Monitor `matchIndex` of each follower, not only whether it's alive.
- **Large values.** A 50 MB entry blocks heartbeats and all entries after it.
- **Clients that only know one server.** After an election, that one is a follower. It must refuse or forward, and the client must know all addresses.
- **Two of three servers restarted by the same deployment.** One after the other, and wait until it has caught up.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/raftlab      # 10 seconds, no server needed
```

Compare the trace with Figure 2 in the paper, line by line. Which condition is behind each answer? Then change the scenario "one way 45 ms" to a timeout of 500 to 950 ms. Predict the median and the number of elections first.

## Exercises

1. **By hand.** Five servers, S1 leads in term 4 and fails. S2 and S3 become candidates in term 5 at the same time and both vote for themselves. S4 votes for S2, S5 for S3. What happens now? When does it end?
2. **By hand.** The leader has sent index 10 to S2 and S3 of five servers. Both have it on disk. S2's answer is lost. Is the entry committed? Does the leader know? What if it crashes now?
3. **Calculation.** Three servers, round trips: A–B 2 ms, A–C 40 ms, B–C 41 ms. `fsync` 1 ms. How long does a write take if A leads? If C leads? How can you make sure that C rarely leads?
4. **Design.** A cluster with 100 to 190 ms has five needless changes per hour. The team doesn't want to go back to 1,000 ms. What do you examine first, and what do you suggest?

## Common misconceptions

- **"The leader asks for permission for each write."** It *informs*, and counts the confirmations. It got the permission with the election.
- **"A short timeout is a faster failover, for free."** You pay with needless changes, on days when nothing has failed.
- **"One `fsync` per write limits the throughput."** Only with one client. Batches share it.
- **"Followers can answer requests, so I have three times the capacity."** Not for writes, and for reads only under conditions.

## Interview perspective

"Explain Raft" is best answered with two messages and one number. RequestVote with its three conditions, AppendEntries with its check of the entry before, and the term that decides who is out of date. Draw a write with its times: one round trip and one `fsync`. Then show that you have operated it: the downtime is the election timeout, a shorter one causes needless elections, and the latency is that of the fastest majority.

## Solution to the prediction

**1.2 seconds** at the median. The new leader is the one with the shortest of two random timeouts, and the election itself takes only a few milliseconds. With a timeout of 100 to 190 ms and 45 ms one way, it is **705 ms**, with three elections on average, because the timeout is shorter than an election takes.

One client manages **662** writes per second, 1,000 clients **237,647** in this model. They share an `fsync`: 313 writes each.

## Summary

Raft elects one leader per term, and this one copies its log to the others. A term is a number that only grows, and every message carries it. Votes and entries are on disk before the answer goes out. A new leader begins with an empty entry of its own term. After a failure, the cluster waits for about one election timeout. A shorter one speeds this up and leads to needless changes, and it must be much longer than a round trip. A write costs one round trip to the fastest majority and one `fsync`, which many clients share. More servers survive more, but don't do more.

## Further reading

- [In Search of an Understandable Consensus Algorithm](https://raft.github.io/raft.pdf) — Ongaro, Ousterhout, 2014 (type: paper). Sections 5.1 to 5.3, with Figure 2 printed out next to you.
- [The Raft website](https://raft.github.io/) — (type: visualization). Click a server to stop it, and watch the terms.
- [Tuning](https://etcd.io/docs/v3.7/tuning/) — etcd documentation (type: documentation). Heartbeat, election timeout, and how they depend on distance.
- [etcd-io/raft](https://github.com/etcd-io/raft) — (type: source code). The comment at the beginning of `doc.go` explains the interface that `raftlab` uses.
