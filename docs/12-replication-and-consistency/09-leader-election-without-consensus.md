---
title: "Two locks with the same number"
sidebar_label: Leader election without consensus
description: "Fencing tokens protect against an old leader, until the service that hands them out fails over itself and hands out the same number twice. And even a leader that is alone in office can delete confirmed writes: the longest log loses data in 4% of the runs. What is left to do without consensus, and what isn't."
---

# Two locks with the same number

The team has read [Module 11](../11-distributed-foundations/08-partitions-and-split-brain.md) and done everything right. The leader holds a lock in Redis, the lock has an expiry time, and each new holder gets a number from `INCR`. The storage refuses every write with a number that is too old. Two leaders are therefore harmless.

One night, the Redis server fails, and its replica takes over. In the morning, two instances have written to the same rows, alternately, for minutes. The storage has checked every number. Both instances had number 34.

:::tip[Predict first]
A lock service copies its state to a replica *after* it has answered. It fails and the replica takes over. In how many of the possible sequences are there two holders afterwards, and in how many of those do they have *different* numbers? Second question: five servers copy a log, and a write is confirmed when three have it. After each failure, the server with the *longest* log among three takes over. Can confirmed writes get lost?
:::

## What we have, and what it is based on

A short reminder of how one leader is protected:

1. A **lock service** gives the leadership to one server, for a limited time.
2. Each time, it hands out a **number that only grows**.
3. The **storage** refuses numbers that are smaller than the highest one it has seen.

This is correct if two assumptions hold. The number really only grows, and a new leader has all the data that was confirmed under the old one. This chapter shows what happens if either one isn't true.

## Hole 1: the lock service is a server too

It must not be a single point of failure, so it gets a replica. With that, everything from [Chapter 2](./02-topologies-and-failover.md) applies to *it*. `electlab` goes through all orders of eight events: A gets the lock, the state is copied, the replica takes over, B gets the lock, and both write twice.

| | Orders | Two holders | With the **same** number | An old write is accepted after a new one |
|---|---:|---:|---:|---:|
| Answer first, then copy | 105 | 84 | **84** | **52** |
| Copy first, then answer | 105 | 0 | 0 | 0 |

There are never two holders with *different* numbers. If the replica doesn't know about A's lock, then it doesn't know about A's number either, and it hands out the same one again. **The protection fails exactly in the case in which it is needed.**

This is how Redis works with a replica: the copy is asynchronous. The command `WAIT` waits for replicas, and its documentation says plainly that this [does not make Redis a strongly consistent store](https://redis.io/docs/latest/commands/wait/), because the failover can still choose a replica that doesn't have the write.

It isn't only Redis. A table `leases` in PostgreSQL with `term = term + 1` has the same hole if the database fails over to an *asynchronous* replica.

### When the lock and the data fail together

There is an elegant exception. Assume that the lock is in the *same database* as the data that it protects, and each write checks the number in the same transaction. After an asynchronous failover, the last seconds are missing. But they are missing for *both*: the lock, the number and the data all return to the same earlier moment. Number 34 is handed out again, and the writes that the first 34 had made are gone, or were made before. The state fits together.

Data was lost, as always with this kind of failover, but nothing was *mixed*. This is a good reason to put the lock next to the data instead of into a separate system.

## Then we make the lock service safe

You wait for the replica before you answer. Then three questions follow:

- What if the replica doesn't answer? Then nobody gets a lock. So we take three servers and wait for one of the other two.
- Who decides that the replica takes over? Another lock service? And who protects that one?
- Which of the two others takes over? The one that has everything. How does it know that?

It is turtles all the way down. Each additional layer has the same problem as the one below. The chain ends only if a group of servers can decide *by itself*, without a layer above, who leads and what has been confirmed. This is called **consensus**, and that is why etcd, ZooKeeper and Consul exist: so that one group solves it properly, and all others can use it as a lock service.

:::note[Five independent Redis servers?]
Redlock avoids the replica. It asks five servers that don't know each other and needs a majority. This removes the failover, but not the assumptions: a server that restarts without having saved its state forgets a lock, and a clock that jumps lets one expire too early. It also doesn't hand out a number that grows, so the storage can't check anything. Martin Kleppmann's [analysis](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html) works out both sequences of events.
:::

## Hole 2: the only leader has the wrong data

Now assume a perfect election. There is only ever one leader, and everybody knows it. Is the data safe?

Five servers copy a log. A write is confirmed when three have it. The leader fails, and three of the others are asked who should take over. `electlab` lets this happen five times in a row, in 50,000 runs, with different rules:

| Rule for the successor | Runs with a loss | Confirmed writes lost |
|---|---:|---:|
| any of the three | 49.2% | 22.2% |
| the one with the **longest log** | **4.0%** | **1.2%** |
| the one with the **newest term in its last entry**, and among those the longest log | **0** | **0** |
| the same rule, but only two are asked | 16.2% | 5.6% |

The last line is the formula from Chapter 2. W = 3 and F = 2 is not more than N = 5. Asking a majority is necessary.

But why does the longest log lose something? It is the obvious rule: whoever has the most is the most complete. A single sequence of events disproves it:

```mermaid
flowchart TB
    subgraph t1 ["Step 1: S1 leads and is cut off. It writes a, b, c only for itself"]
      A1["S1: a¹ b¹ c¹"] ~~~ A2["S2 to S5: empty"]
    end
    subgraph t2 ["Step 2: S2 leads in term 2. d is on three servers: confirmed"]
      B1["S1: a¹ b¹ c¹"] ~~~ B2["S2, S3, S4: d²"] ~~~ B3["S5: empty"]
    end
    subgraph t3 ["Step 3: S2 fails. S1, S3 and S5 are asked. S1 has the longest log"]
      C1["S1: a¹ b¹ c¹ becomes the leader"] ~~~ C2["d is overwritten"]
    end
    t1 --> t2 --> t3
```

S1 has three entries, and none of them was ever confirmed. S3 has only one, and that one counts. **Long isn't the same as new.** An old leader without contact can write as much as it likes.

So each entry needs the number of the term in which it was written. Compare the last term first and then the length. The confirmed entry d is on three servers, at least one of them is among the three that are asked, and its last term is newer than that of S1. In 50,000 runs, not a single confirmed write was lost.

If this looks familiar: these are the same two ideas as before. A majority, so that somebody was there. And a number that only grows, so that you can recognize the newer one. Everything in [Module 13](../13-consensus-and-coordination/index.md) is made of these two.

## What is still missing for consensus

It is tempting to stop here and build it yourself. This is the list of what the rule above assumes silently:

| Assumed | In reality |
|---|---|
| Somebody asks the three servers | two may ask at the same time, and both may believe that they have won |
| Every term number is used once | a server must save its vote on disk *before* it answers, or it votes twice after a restart |
| The new leader sends its log to the others | what about entries of the *old* term that are on three servers only now? Are they confirmed? (No, not simply so. This is the most famous trap in Raft) |
| Five servers, always the same | one is replaced. For a moment, there are two different majorities |
| The log is short | it grows forever, and needs snapshots |

Each line has cost somebody data. That is no reason to be afraid of the subject, but one to do it properly. P3.2 builds it.

## When is a simple lease enough?

Very often. The question is what happens if there are two leaders for ten seconds:

| Task | Two leaders for a moment mean | Enough |
|---|---|---|
| send a daily report | two mails | a lease, however it is stored |
| delete old files | the same work twice | a lease |
| cron jobs with idempotent steps | nothing | a lease |
| the only writer to a table in PostgreSQL | mixed data | a lease **in the same database**, number checked with each write |
| assign tasks to workers | tasks assigned twice | the same, or etcd |
| your own replicated storage | lost data | **consensus** |

The first three use the lock for *efficiency*: it saves work. The next need it for *correctness*. Write into the design which of the two it is. If it is efficiency, even Redis without a replica is fine. If it is correctness, the question is always: *what does the storage check?*

## What breaks this design?

- **The number is generated, not stored.** A timestamp as a token depends on clocks. A random value can't be compared.
- **The storage forgets the highest number.** It was restored from a backup or restarted with an empty memory. Store the number with the data.
- **Two resources, one lock.** The leader writes to a database and to an object store. The database checks the number, the other one can't. So the protection covers only half.
- **The failover of the lock service is never tested.** Everything else has been practiced. Try it: get a lock, fail over immediately, and get it again.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/electlab      # 1 second, no server needed
```

Change the storage check from "smaller than the highest is refused" to "smaller or equal is refused, except from the same holder". Does this help in hole 1? What would the storage have to remember? In the second part, let the rule compare *only* the last term and not the length. Predict whether confirmed writes get lost, and look for the sequence of events.

## Exercises

1. **By hand.** Five logs, with the term of each entry: S1 `1 1 1 1`, S2 `1 2 2`, S3 `1 2`, S4 `1 1 1`, S5 `1 2 2`. The leader S5 fails. S1, S3 and S4 answer. Who takes over? Which entries may have been confirmed, and which of them survive?
2. **Code review.** `token := time.Now().UnixNano()`, then `SET lock token NX PX 30000`, and the storage compares the tokens. Describe two sequences of events in which this fails.
3. **Design.** A team wants to use its PostgreSQL with one asynchronous replica as a lock service for ten other services, which write to S3. What do you say? What would have to change?
4. **Production.** Find a lock in your system. Efficiency or correctness? What does the protected resource check?

## Common misconceptions

- **"With fencing tokens, two leaders are harmless."** If the number is really unique.
- **"The server with the most data takes over."** With the *newest* data. That isn't the same.
- **"We only need a small lock service, not consensus."** A lock service that survives failures *is* consensus.
- **"Redis locks are bad."** For saving work, they are excellent.

## Interview perspective

If you propose a lock with a fencing token, the best follow-up question is: "And what if the lock service fails over?" Say that the number may be handed out twice if its state is copied asynchronously, and that this is why you use etcd or put the lock into the same database as the data. If you are asked how a new leader is chosen in a replicated log, construct the counterexample to "the longest log". Three lines on the board are enough, and you have explained why Raft has terms.

## Solution to the prediction

In 84 of the 105 orders, there are two holders, and in **all 84** they have the same number. There is no case with different numbers, because the replica forgets the lock and the number together.

Yes, the longest log loses confirmed writes, in **4.0%** of the runs. An old leader without contact can have a long log in which nothing is confirmed.

## Summary

A fencing token is only as good as the service that counts. If its state is copied after the answer, a failover hands out the same number twice, and the check at the storage is blind. Exception: if the lock and the data are in the same database, they return to an earlier state together. The new leader of a replicated log must have all confirmed entries. For this, a majority has to be asked, and the newest term decides, not the length. If you follow both thoughts to the end, you arrive at consensus. For everything that only wants to save work, a simple lease is enough.

## Further reading

- [How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html) — Martin Kleppmann, 2016 (type: article). Efficiency or correctness, and the analysis of Redlock.
- [Leader election in distributed systems](https://aws.amazon.com/builders-library/leader-election-in-distributed-systems/) — Marc Brooker, AWS (type: article). When a leader helps, and when it is the problem.
- [In Search of an Understandable Consensus Algorithm](https://raft.github.io/raft.pdf) — Ongaro, Ousterhout, 2014 (type: paper). For now, only section 5.4.1: the rule of this chapter.
