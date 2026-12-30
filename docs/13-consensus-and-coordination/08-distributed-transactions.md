---
title: "The coordinator is gone, and row 1 stays locked"
sidebar_label: Distributed transactions
description: "Two-phase commit on a real PostgreSQL: locks that survive a restart, VACUUM that can't clean up, and two people who repair it in two directions. How a decision in one place solves it, what Percolator, Spanner and Calvin do, and what each design costs in round trips."
---

# The coordinator is gone, and row 1 stays locked

An order has to be marked as paid in one database, and the money has to be debited in another. A service coordinates this with two-phase commit. Both databases have answered "ready". Then a node of the Kubernetes cluster is drained, and the service is gone.

Next morning, one customer can't pay. Their row is locked. By whom? By nobody: there is no connection and no process. Somebody restarts PostgreSQL. The row is still locked. The table grows, because `VACUUM` can no longer remove anything.

:::tip[Predict first]
A transaction was prepared with `PREPARE TRANSACTION`, and the client is gone. What happens to its locks: are they released when the connection ends, after a timeout, after a restart of the server, or never? Second question: a transaction touches two shards on two continents (94 ms round trip), each with three copies (12 ms). How long does the client wait with two-phase commit?
:::

## All or nothing, in two places

In one database, atomicity is simple. One entry in the write-ahead log decides ([Module 08](../08-databases/08-wal-and-recovery.md)). With two databases, there are two logs. Between writing the first and the second entry, anything can happen.

Two-phase commit (2PC) divides it:

```mermaid
sequenceDiagram
    participant C as Coordinator
    participant A as Database A
    participant B as Database B
    C->>A: prepare
    C->>B: prepare
    Note over A,B: everything on disk, locks held.<br/>From now on, "no" isn't possible any more
    A-->>C: ready
    B-->>C: ready
    Note over C: writes "commit" to ITS disk.<br/>This is the moment of the decision
    C->>A: commit
    C->>B: commit
```

"Ready" is a strong promise: *I can commit, no matter what happens, and I will wait until you tell me.* Between "ready" and the answer, the database is **in doubt**. It mustn't commit, because the other one might have refused. It mustn't roll back, because the coordinator might have already decided.

## In a real PostgreSQL

`preparelab` does exactly this, with two databases of PostgreSQL 18.7. The coordinator dies after both have been prepared:

```text
someone reads         balance 100
someone writes        error: canceling statement due to lock timeout
VACUUM reports        tuples: 0 removed, 20000 remain,
                      10000 are dead but not yet removable
```

After a restart of the server:

```text
still there           order-1 orders, order-1 payments
someone writes        error: canceling statement due to lock timeout
```

Everything is as it should be. The database *has promised* to wait, also across a restart. The locks stay **forever**, until somebody decides. The note about `VACUUM` is the hidden damage: one forgotten transaction holds back the cleanup of *all* tables ([Module 08](../08-databases/05-mvcc.md#the-horizon)). PostgreSQL's documentation warns that, in extreme cases, the database could shut down to protect itself from transaction ID wraparound. That is why `max_prepared_transactions` is 0 by default, and why the page says: unless you're writing a transaction manager, you probably shouldn't be using this.

Then two people clean up, each in one database:

```text
order 1               paid
account 1             balance 100
```

One chose "commit", the other "rollback". The order is paid, and nobody has paid. **Without knowing the decision, both choices are guesses.** This is attempt 8 from [Chapter 1](./01-the-consensus-problem.md#eight-attempts), by hand.

### What about three phases?

Three-phase commit adds an intermediate step, so that the participants can continue without a coordinator. It works if you can reliably distinguish a crashed server from a slow one. You can't. After a partition, both sides may decide differently. It is of historical interest.

## The decision needs one place

The problem isn't the two phases. It is that the decision disappears with the coordinator. So write it where it survives.

**The simplest solution** needs no new system: the decision is a row in *one* of the two databases, and it commits together with that one's data.

1. Prepare in the payments database.
2. In the orders database, an ordinary transaction: mark the order as paid **and** insert `'order-2'` into `decisions`. If this commits, the decision is "commit".
3. Commit the prepared transaction.

If somebody finds a prepared transaction later, they look: is there a row in `decisions`? Then commit, otherwise roll back.

```text
the coordinator dies before its decision    → order 2 open, balance 100
the coordinator dies after its decision     → order 2 paid, balance 70
```

Both are consistent, and a program can do it, not a person. One condition: the cleaner must be certain that the old coordinator *can't decide any more*. If it is only slow and commits step 2 after the cleaner has rolled back, everything is broken again. So the cleaner writes something, too: "order-2 is rolled back", with a unique key. Whoever writes first wins.

**The general solution** is to store the decision, and the state of each participant, in consensus groups. Then the coordinator isn't a process but a log. If one server fails, the next one continues. Spanner does this, and the paper says it in one sentence: "Running two-phase commit over Paxos mitigates the availability problems." Gray and Lamport have shown that classic two-phase commit is the special case that tolerates zero failures.

## Percolator: the lock is the pointer

How do you do it if the store only offers atomic changes to *one* row, and there is no coordinator at all? Google built its web index with such a store, and TiKV uses the same method.

- One of the keys is the **primary key**. All other locks point to it.
- Phase 1: lock all keys, and write the new values next to them.
- Phase 2: replace the lock on the primary key with a commit record. **This one atomic step is the decision.**
- Afterwards, clean up the other keys, at leisure.

Whoever finds a lock on another key follows the pointer. Is the primary key committed? Then it completes the job for the dead client. Is it still locked, for too long? Then it *removes the lock of the primary key*, and with that the client can no longer commit.

`commitlab` tries all orders of events with two keys, a client that can die at any moment, and a reader that cleans up:

| Missing rule | Result |
|---|---|
| none | 36 situations, never half a transaction, and nobody waits for a dead client |
| the reader decides without asking the primary key | half a transaction, 6 steps |
| the client commits without checking whether its lock is still there | half a transaction, 6 steps |
| undoing leaves no record | half a transaction, 6 steps |

The second rule is the most important one. The client isn't dead, only slow. It comes back and wants to commit. So "commit" must be a *condition*: only if my lock is still there. It is the same thought as in Raft, where a leader has to ask whether it still is one.

## What it costs

Now the latency. Each design is a sequence of round trips. Let R be the round trip from a leader to its majority, L the one between the two shards, and T the one to a timestamp service. CPU and disk aren't counted.

| Design | Waiting time |
|---|---|
| one shard | R |
| 2PC over two logs | (L + R) for preparing, then R for the decision |
| decision written in parallel | L + R |
| Percolator | T + (L + R) + T + R |
| order first, then execute | half a batch + R + L |

With real distances (Azure's published medians from [Module 12](../12-replication-and-consistency/10-geo-replication.md)):

| | One region: all 1 ms | Copies in 3 European regions: R = 12 | Shards on two continents: R = 12, L = T = 94 |
|---|---:|---:|---:|
| one shard | 1 ms | 12 ms | 12 ms |
| 2PC over two logs | 3 ms | 25 ms | **118 ms** |
| decision written in parallel | 2 ms | 13 ms | 106 ms |
| Percolator | 5 ms | 27 ms | **306 ms** |
| order first (batches of 10 ms) | 7 ms | 18 ms | 111 ms |

And the number that is often more important. How often per second can the *same row* change, if each transaction holds its lock until the decision is there?

| | One region | 3 European regions | Two continents |
|---|---:|---:|---:|
| one shard | 1,000 | 83 | 83 |
| 2PC over two logs | 333 | 40 | **8.5** |
| decision written in parallel | 500 | 77 | 9.4 |
| Percolator | 250 | 39 | 4.7 |
| order first | 2,000 | 2,000 | 21 |

An account that all customers pay into can't be changed more than eight times per second if it lies across an ocean. No faster database will help. **Locks are held for as long as light needs.**

### The ideas behind it

**CockroachDB: write the decision in parallel.** The transaction record gets the state `STAGING` and a list of all writes that are still on their way. It counts as committed as soon as *all of them have arrived*. Whoever wants to know checks the list. This saves the second round trip.

**Spanner: time instead of a question.** Each transaction gets a timestamp from clocks whose error is known, and waits until this error has passed ([Module 11](../11-distributed-foundations/03-time.md)). So a read at time *t* needs no locks, on any copy. Writes over several groups still use 2PC, over Paxos.

**Calvin: agree on the order first.** All servers get the same list of transactions, and execute it deterministically. If everybody knows the order, nobody has to vote on the result, and no lock is held during the agreement. In exchange, the transaction must be known in advance: which rows it touches, and all its code. "Begin, read, think, write" from an application doesn't work.

## Do you need it?

Distributed transactions work, and there are good databases that offer them. Before you build one between *your own* services, ask in this order:

1. **Can both rows be in the same shard?** Orders and their items, everything of one customer. This is the best solution, and [Module 10](../10-scalability/05-partitioning-and-sharding.md) deals with choosing the key.
2. **Is it one database after all?** Two services with two schemas in one PostgreSQL can use one transaction. Perhaps they aren't two services.
3. **May it be inconsistent for a moment**, if it is certain to be completed? Then a [saga](./09-sagas.md) with an [outbox](./12-exactly-once-effects.md).
4. **A database that can do it**: CockroachDB, Spanner, TiDB, YugabyteDB. Then it is their problem, and you pay the round trips.
5. 2PC between databases of different kinds, with XA or `PREPARE TRANSACTION`. Only with a transaction manager that keeps its log safely, and an alert for old prepared transactions.

## What breaks this design?

- **A participant that can't promise.** The e-mail provider doesn't know "prepare". 2PC only works with systems that all take part.
- **Nobody watches `pg_prepared_xacts`.** Alert on anything older than a minute.
- **The coordinator's log is on a local disk** of a container that is deleted.
- **A cleaner that uses a timeout** instead of the decision. See the two people above.
- **All participants must be available.** With five services of 99.9% each, the transaction works 99.5% of the time.
- **Long transactions.** A user looks at the confirmation page for 40 seconds, and the locks of three systems wait.

## Experiment

```bash
cd projects/labs
(cd 13-consensus-and-coordination && docker compose up -d --wait postgres)
# 5 seconds, restarts its own container
go run ./13-consensus-and-coordination/preparelab
# 1 second, no server needed
go run ./13-consensus-and-coordination/commitlab
(cd 13-consensus-and-coordination && docker compose down -v)
```

In `preparelab`, the first part measures the price without distance: 0.87 ms for one database, 1.79 ms for two without protection, 3.38 ms with 2PC. Explain the factors with the number of `fsync`s. Then add your own row to `commitlab`: 2PC in which the *coordinator* is on a third continent.

## Exercises

1. **By hand.** The coordinator has prepared A and B, and written "commit" to its log. It tells A, and dies. B asks A: "what do you know?" May B commit? What if A hasn't heard anything either?
2. **Calculation.** R = 2 ms, L = 30 ms. A popular product is changed in 40% of 100 transactions per second, always together with a row in the other shard. Which designs manage that?
3. **Code review.** A job runs every minute: `SELECT gid FROM pg_prepared_xacts WHERE prepared < now() - interval '5 minutes'`, and then `ROLLBACK PREPARED`. When does this lose money? Repair it.
4. **Design.** Transfer between two accounts in two shards. Describe the solution with a primary key, and then one without a distributed transaction, with a table of transfers in each shard. What does the user see in between?

## Common misconceptions

- **"Two-phase commit is outdated."** It is in Spanner, CockroachDB and TiDB, with a coordinator that can't be lost.
- **"A restart releases the locks."** Not those of prepared transactions. That is their purpose.
- **"It's slow because of the messages."** It limits throughput because of the *locks* that are held during the messages.
- **"With a distributed SQL database, the shards don't matter any more."** The latency table applies to them as well.

## Interview perspective

"How do you keep two databases consistent?" Don't begin with 2PC, but with the question whether both can be in the same place. Then explain 2PC with its weak point: whoever has said "ready" waits, with locks, for a coordinator that might never return. Say the solution in one sentence: the decision must be in one place that survives, a row or a consensus group. If the discussion turns to numbers, calculate the round trips, and mention the throughput of a hot row. Hardly anybody does.

## Solution to the prediction

**Never.** Not when the connection ends, not after a timeout, not after a restart. Only `COMMIT PREPARED` or `ROLLBACK PREPARED` releases them.

The client waits **118 ms**: 94 + 12 to prepare the remote shard, and 12 more to store the decision safely. Percolator with a remote timestamp service needs 306 ms.

## Summary

Two-phase commit makes a change in several databases atomic. Whoever has said "ready" must wait for the decision, with all locks, even across a restart. If the coordinator is lost, only guesses are left. So the decision belongs in one safe place: a row that commits together with the data, a primary key, or a consensus group. Whoever cleans up must first prevent the old client from still deciding. The latency is a sum of round trips, and the locks held in the meantime limit the throughput of each row. The best distributed transaction is the one that you avoid by putting both rows in the same place.

## Further reading

- [Consensus on Transaction Commit](https://www.microsoft.com/en-us/research/uploads/prod/2004/01/twophase-revised.pdf) — Gray, Lamport, 2004 (type: paper). What is missing in 2PC, precisely.
- [Large-scale Incremental Processing Using Distributed Transactions and Notifications](https://research.google.com/pubs/archive/36726.pdf) — Peng, Dabek, 2010 (type: paper). Percolator, with the pseudocode for all steps.
- [Parallel Commits](https://www.cockroachlabs.com/blog/parallel-commits/) — Nathan VanBenschoten, 2019 (type: article). How to save a round trip without giving up safety.
- [Calvin: Fast Distributed Transactions for Partitioned Database Systems](http://cs.yale.edu/homes/thomson/publications/calvin-sigmod12.pdf) — Thomson and others, 2012 (type: paper). First the order, then the work.
- [PREPARE TRANSACTION](https://www.postgresql.org/docs/18/sql-prepare-transaction.html) — PostgreSQL documentation (type: documentation). Read the box with the warning.
