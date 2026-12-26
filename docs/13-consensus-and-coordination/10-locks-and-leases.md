---
title: "Two clients hold the lock, and both are right"
sidebar_label: Locks and leases
description: "A real etcd gives a lock to B while A still believes it has it. Fencing tokens, and why checking them only on writes still loses 369 updates. Redlock in six kinds of trouble, 100 clients that all wake up at once, and how to build a lock service."
---

# Two clients hold the lock, and both are right

A job recalculates a file: read it, calculate for a few seconds, write it. So that two workers don't do it at the same time, it takes a lock with a TTL of 10 seconds. This is etcd, not a home-made solution. The team has also done the reading and uses a fencing token. The storage refuses writes with an old one.

Nevertheless, a change is missing once a week. The log of the storage shows no refused writes and no error. Every write had a token that was valid.

:::tip[Predict first]
A worker reads a file with token 33 and stands still. Its lock expires. A second one gets token 34 and reads the same file. Now the first one wakes up and writes with 33. Does a storage that compares tokens refuse this write? Second question: 100 clients are waiting for a lock and all watch it. It is released, and the next one takes it, and so on. How many requests does this cost in total: 500, 1,000 or 4,500?
:::

## Why a lock has an expiry time

A lock in one process has an owner that lives as long as the lock. In a distributed system, the owner can die, and nobody will release it. So a lock has a time limit, a **lease**. After it, somebody else may have it.

With this, the lock has given up its main promise. The owner can stand still for longer than the lease lasts, and doesn't notice. Garbage collection, a virtual machine being moved, a slow disk, a laptop that is closed. `locklab` shows it on a real etcd:

```text
0.0 s  A has the lock, token 143410
2.2 s  B has the lock, token 143412
4.0 s  A wakes up. It believes that it still has the lock, and writes
```

etcd did everything right. A's lease was 2 seconds long and wasn't renewed. A did everything right too, as far as it could know. **No lock service can prevent this**, because it doesn't control what A does. Jepsen's report on etcd says it bluntly: "etcd locks are fundamentally unsafe." That is meant for every lock with a time limit.

"Then A must check directly before writing whether it still has the lock." That makes the window smaller. A can stand still *between* the check and the write.

## The protected resource must check

Only the storage sees both writes. So it has to decide. The lock service gives a number to every new owner that only grows, and the storage refuses smaller ones. This **fencing token** was introduced in [Module 11](../11-distributed-foundations/08-partitions-and-split-brain.md) and examined in [Module 12](../12-replication-and-consistency/09-leader-election-without-consensus.md). In etcd, it is the revision at which the lock was acquired. In ZooKeeper, it is the number of the sequential node, in Consul the `LockIndex`, and in Chubby it is called a *sequencer*.

The three possibilities, once more on the real etcd:

```text
the storage compares tokens. Accepted: false. Content: "written by B"
the data is in etcd itself, "if I am the owner, then put". Accepted: false
a plain put to etcd, without the condition. Accepted: true
```

The third line is a common error. The data is in the same system as the lock, and still it isn't protected, because nobody has asked for it.

### Checking only the writes isn't enough

And now the team from the beginning. Their storage compares tokens:

```mermaid
sequenceDiagram
    participant A as A (token 33)
    participant S as Storage
    participant B as B (token 34)
    A->>S: read: version 7
    Note over A: stands still. The lease expires
    B->>S: read: version 7
    Note over S: has seen no token above 33 yet
    A->>S: write with 33
    S-->>A: ok, version 8
    B->>S: write with 34, based on version 7
    S-->>B: ok, version 9
    Note over S: A's change is lost
```

A's write is *old*, but the storage can't know this. The new owner has only read so far, and reads carry no token. `redlocklab` counts it. Five clients, 200 simulated hours, and every 5 minutes on average, one stands still for up to 20 seconds:

| Storage | Lost updates |
|---|---:|
| accepts everything | 2,578 |
| compares the tokens of **writes** | **369** |
| compares the tokens of **reads and writes** | **0** |

So: either the reads carry the token too, and the storage remembers it. Or the new owner first writes something with its token before it reads. Or the write has a condition: "only if it is still version 7". The latter needs *no lock at all* to be correct.

That is worth a second thought. **If the storage can do compare-and-set, then it protects itself.** The lock then only saves work.

## What the storage can do

| The resource | Protection |
|---|---|
| PostgreSQL | a column `token`, `UPDATE ... WHERE token <= $1`, or a `version` |
| etcd | a transaction with the condition that the lock's key still exists |
| S3 | `If-Match` with the ETag, `If-None-Match` for new objects |
| your own service | remember the highest token per resource, on disk |
| an external API without conditions | **nothing**. Only an ID that makes repeating harmless |
| a printer, a robot arm, a mail | nothing |

With the last two, no lock helps to be certain. You can make the probability small (a long lease, a wait before the takeover), and plan what happens if it goes wrong.

A wait of this kind exists ready-made. Consul doesn't give a lock to anybody else for 15 seconds after its session has ended (*lock-delay*), an idea from Chubby. The paper calls it imperfect, but it protects unmodified servers from everyday problems.

## Redlock

Redis' documentation describes a method without consensus. Five independent servers, no replication. A client asks all of them to store its name with a time limit. If a majority agrees, and this took less time than the TTL, it has the lock. `redlocklab` compares it with a lock service with consensus, in six kinds of trouble:

| Every 5 minutes on average | Redlock: two owners | Consensus: two owners |
|---|---:|---:|
| nothing | 0 | 0 |
| a server restarts and has forgotten its keys | **137** | 0 |
| the same, but it waits for one TTL before it answers | 0 | 0 |
| a server's clock jumps ahead by 10 s | **137** | 0 |
| a client stands still for up to 20 s | 4,155 | **3,988** |
| an answer takes up to 20 s | 11 | 17 |

The number of acquired locks is about 234,000 in each case.

Three observations.

**Redlock has two problems of its own**, and both need a server that "forgets". A lock was on servers 1, 2 and 3. Server 3 restarts empty, and then 3, 4 and 5 are a majority for somebody else. It is the same amnesia as with [votes in Raft](./04-raft-safety.md#what-must-be-on-disk-and-when). The documentation knows this and recommends persistence, or a wait after each restart, which works. It also says that Redis measures the expiry time with a clock that can jump.

**The biggest problem is the same for both.** A client that stands still holds an expired lock with *any* service. Consensus doesn't help here.

**The remedy is missing in Redlock.** It produces a random value, not a number that grows. There is nothing for the storage to compare. The documentation has said for some time that you should implement fencing tokens, but Redlock itself doesn't provide any.

The discussion between Martin Kleppmann and Salvatore Sanfilippo from 2016 is worth reading, both sides. Before you take a side, decide what you need the lock for.

| Purpose | If it fails | Use |
|---|---|---|
| **Efficiency**: don't do the same work twice | double the cost, nothing else | *one* Redis with `SET NX PX`. Simple and fast |
| **Correctness**: otherwise data gets lost | damage | a condition or a token at the resource. The lock comes from a service with consensus, or from the same database |

Redlock sits in between. It is too complicated for the first, and not enough for the second.

## 100 clients want one lock

The obvious way to wait: watch the key, and try again when it disappears. With 100 waiting clients, all of them wake up, all try, and one gets it. Then 99 wake up. The ZooKeeper documentation calls this the *herd effect*. On the real etcd, each client gives the lock back immediately:

| Clients | Everybody watches the lock | Each watches the one before |
|---:|---:|---:|
| 10 | 64 requests, 276 ms | 48 requests, 118 ms |
| 50 | 1,284 requests, 1,796 ms | 248 requests, 212 ms |
| 100 | **4,518** requests, 3,611 ms | **498** requests, 349 ms |

On the left, it grows with the square of the clients. On the right, each creates its own key, and watches only the one directly before it. When that one disappears, exactly *one* client wakes up. The queue is fair as well: whoever came first gets it first. This is how etcd's `concurrency.Mutex` works, and ZooKeeper's recipe.

A detail that is easy to get wrong: if the one before me disappears, it may have *given up* and not had the lock at all. So look again who is before me now, and only take the lock if there is nobody.

## Building a lock service

This is project [P3.3](./14-project-lock-service.md). The state machine on top of Raft has five commands:

| Command | Effect |
|---|---|
| `OpenSession(ttl)` | a session with an ID |
| `KeepAlive(session)` | extends it |
| `Acquire(session, name)` | the lock, if it's free, and a token: the **index of this entry in the log** |
| `Release(session, name)` | only by the owner |
| `Expire(session)` | ends a session, and releases all its locks |

Four decisions make it correct.

**1. The token is the log index.** It is unique, it only grows, and it survives every change of leader. You get it for free.

**2. Who decides that a session has expired?** Not each server for itself. Their clocks differ, and one would release the lock while another one still sees it. The *leader* decides, and writes `Expire` into the log. Then all of them do it at the same position. This is the determinism from [Chapter 1](./01-the-consensus-problem.md#from-one-decision-to-a-log).

**3. What happens at a change of leader?** The new leader doesn't know when the sessions were last extended, if `KeepAlive` doesn't go through the log (it would be a write per client every few seconds). So it gives *all* of them a full TTL again. A lease may last longer than promised. It must never be shorter.

**4. The client counts more strictly than the server.** The client's lease begins when it **sends** the renewal, and it stops working some time before the end. The server's begins when it receives it. This is the same rule as with [leases for reads](./06-raft-clients-and-reads.md#leases-borrowed-time): each side makes the mistake that hurts only itself.

How long should a TTL be? A short one frees the lock quickly after a crash. A long one survives pauses. 10 to 30 seconds with a renewal after a third of the time is common **[Common practice]**. And the work that is protected should be *much* shorter, or be divided into steps.

## What breaks this design?

- **`defer lock.Unlock()` and nothing else.** What does the code do when the session ends *during* the work? In Go: a context that is canceled when the session is lost, and checked before each step.
- **Release without checking the owner.** A's lock has expired, B has it, and A calls `DEL lock`. Now C gets it as well. Release only if it's still your value.
- **The token isn't passed on.** The lock service returns it, and the library throws it away.
- **A lock for a whole hour.** Nobody can tell whether the owner is working or hanging. Better: short leases with renewal, and progress that is stored.
- **A lock around something that can protect itself.** A unique index doesn't need a lock service.
- **The lock service is down.** Do you stop working, or continue without a lock? For efficiency: continue. For correctness: stop.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/redlocklab      # 11 seconds, no server needed
(cd 13-consensus-and-coordination && docker compose up -d --wait e1 e2 e3)
go run ./13-consensus-and-coordination/locklab         # 9 seconds
(cd 13-consensus-and-coordination && docker compose down -v)
```

Change `redlocklab`: the client checks directly before writing whether its lock is still valid, by its own clock. The pause can then only hit it in the last moment. Predict how many of the 2,578 lost updates remain if the pause comes at a random point in the work.

## Exercises

1. **By hand.** Redlock with five servers, TTL 10 s. A client gets confirmations from 1, 2 and 3 after 0.1, 0.2 and 6 s. How long is its lock valid? What if it was 1, 2, 3 and 4 after 0.1, 0.2, 9.95 and 0.3 s?
2. **Code review.** `ok := rdb.SetNX(ctx, key, "1", 30*time.Second); defer rdb.Del(ctx, key)`. Name three errors, and give a sequence of events for each.
3. **Design.** A job writes a report to S3, and only one version per day may exist. Do you need a lock? Write it with a condition, and say what a second worker sees.
4. **Design.** 5,000 clients hold sessions with a TTL of 10 s. How many renewals per second are there? Through the log or not? What happens in the first ten seconds after a change of leader?

## Common misconceptions

- **"A lock guarantees that I'm alone."** It guarantees that the lock *service* has only one owner in its list.
- **"With consensus, the lock is safe."** 3,988 times there were two owners.
- **"With a fencing token, nothing can happen."** Only if reads are checked too, or writes are conditional.
- **"Redlock is broken, so Redis is useless for locks."** For saving work, one Redis is ideal.

## Interview perspective

"Implement a distributed lock" is a trap, and the interviewer wants to see whether you notice. Ask first: efficiency or correctness? Then explain why there *must* be an expiry time, and why there can therefore be two owners. The solution isn't in the lock service, but in the resource: a token or a condition. If you then add that the token must be compared on reads as well, or that compare-and-set at the storage makes the lock unnecessary, you go deeper than most articles on the subject. Criticize Redlock precisely: servers that forget, clocks that jump, and no number that grows.

## Solution to the prediction

No, it doesn't refuse it. It hasn't seen any token above 33, because the second worker has only *read* so far. Afterwards, the second one overwrites this change. In the simulation, this happens 369 times, although the storage checks every write.

**4,518** requests. All wake up each time. If each only watches the one before it, there are 498.

## Summary

A distributed lock needs an expiry time, because its owner can die. So there can be two owners as soon as one stands still, with every lock service. Safety comes from the protected resource: it compares fencing tokens, on reads and writes, or it accepts changes only with a condition. Redlock additionally depends on servers that don't forget and clocks that don't jump, and provides no token. To save work, one Redis is enough. For correctness, take a service with consensus and a check at the resource. In a lock service, the token is the log index, only the leader lets sessions expire, and it does so through the log. The client always believes that its lease is shorter than the server does.

## Further reading

- [How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html) — Martin Kleppmann, 2016 (type: article). Efficiency or correctness, and the criticism of Redlock.
- [Is Redlock safe?](http://antirez.com/news/101) — Salvatore Sanfilippo, 2016 (type: article). The answer. Read both and decide for yourself.
- [Distributed Locks with Redis](https://redis.io/docs/latest/develop/clients/patterns/distributed-locks/) — Redis documentation (type: documentation). The method, with its assumptions about restarts and clocks.
- [Jepsen: etcd 3.4.3](https://jepsen.io/analyses/etcd-3.4.3) — Kyle Kingsbury, 2020 (type: analysis). The section on locks, with a measurement of lost updates.
- [The Chubby lock service](https://research.google.com/archive/chubby-osdi06.pdf) — Mike Burrows, 2006 (type: paper). Section 2.4 on sequencers and lock-delay.
