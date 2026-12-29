---
title: "Serializable, and still yesterday's data"
sidebar_label: Isolation vs. consistency
description: "Two scales that are often confused: isolation is about transactions that run at the same time, consistency about copies. Five histories show that neither implies the other, and a real PostgreSQL primary and its replica disagree about which of two transactions came first."
---

# Serializable, and still yesterday's data

A bank chooses a database with the strongest isolation level, `SERIALIZABLE`. An auditor writes: "This ensures that every query sees the latest state." On the same day, a customer transfers 500 €, gets a confirmation, looks at their account and sees the old balance. The database hasn't violated anything. "The latest state" isn't part of the promise.

The two words sound similar, they are explained in the same conversations, and they come from two different worlds.

:::tip[Predict first]
Is there a history that is serializable although a read returns a value that was replaced long ago? Is there one in which every single row behaves like one copy, and which is still not serializable? And: a transaction T1 has been committed on the primary, and a replica shows it. Can the primary itself *not* show it at this moment, but show a later T2 instead?
:::

## Two scales

| | Isolation | Consistency |
|---|---|---|
| Comes from | databases, since the 1970s | multiprocessors and distributed systems |
| Is about | **transactions** with several operations | single **operations** |
| Question | what happens if they run *at the same time*? | what happens if there are *several copies*? |
| Strongest level | **serializable**: as if they had run one after the other | **linearizable**: as if there were one copy, in real time |
| Says nothing about | *which* order, and whether it fits the clock | several objects together |

Serializable demands *some* order. If the order "your query first, then your transfer" explains all results, then it is fine, although you did it the other way round and have a witness. Linearizable demands the real order, but only for each row alone.

If you want both, you need a third word: **strictly serializable**. There is one order of all transactions, and it respects real time. Google calls nearly the same thing [external consistency](https://cloud.google.com/spanner/docs/true-time-external-consistency).

## Neither implies the other

`txnlab` examines five short histories and tries all orders:

| History | Serializable | Every row linearizable | Strictly serializable |
|---|---|---|---|
| 1. T1 writes x = 1. Later, a report reads x = 0 | **yes** | no | no |
| 2. Two doctors go off duty at the same time (write skew) | no | **yes** | no |
| 3. Both add to the same balance (lost update) | no | **yes** | no |
| 4. T3 sees x and not y, T4 sees y and not x (long fork) | no | **yes** | no |
| 5. T1 writes x. Later, T2 writes y. T3 reads y = 1 and x = 0 | **yes** | **yes** | **no** |

**Line 1** is the bank. The order "first the report, then T1" explains everything. A database that always answers with the state of last Monday would be perfectly serializable for reading transactions.

**Lines 2 and 3** are known from [Module 08](../08-databases/06-isolation-levels.md). Each row alone is flawless, with the newest values. The error is in the *combination* of several operations, about which linearizability says nothing.

**Line 5** is the most instructive one. T1 ended before T2 began. T3 runs during all of that and sees the later one, not the earlier. Serializable, because the order T2, T3, T1 explains it. Every row linearizable, because T3 overlaps with both. And still, somebody sees an answer to a comment that "doesn't exist yet". CockroachDB describes exactly this in its documentation and calls it a [causal reverse](https://www.cockroachlabs.com/blog/consistency-model/). It is the price for not waiting for clocks: Spanner excludes it, by [waiting a few milliseconds](../11-distributed-foundations/03-time.md) at each commit.

## The primary and its replica disagree

Now back to a real database. In 2025, Jepsen examined [Amazon RDS for PostgreSQL](https://jepsen.io/analyses/amazon-rds-for-postgresql-17.4) with several availability zones and found history 4 on *healthy* clusters. The cause is in PostgreSQL itself and has been known since 2013. The primary makes a transaction visible when it releases a certain lock in memory. A replica makes it visible when it comes to its place in the log. **These are two orders, and they can be different.**

Normally, this takes luck. `forklab` does it without luck. T1 commits and has to wait for a synchronous replica that doesn't exist. Then T2 commits, with a setting that doesn't wait:

```text
T1 is waiting for its confirmation. Then T2 commits and doesn't wait.
  the replica shows  T1
  the primary shows  T2
```

A reader on the replica says: T1 happened, T2 didn't. A reader on the primary says the opposite. There is no order that explains both. T1 stood in the log first, so the replica applied it first. On the primary, T1 is still waiting and therefore invisible, and T2 has overtaken it.

This also solves the riddle of the [last chapter](./05-linearizability.md). The one bad row of 750 was the same effect: visible on the replica, not yet visible on the primary.

What follows in practice? If all statements go to the primary, none of this concerns you. As soon as you *combine* results from the primary and a replica, or from two replicas, no isolation level applies to the combination, whatever is configured on each of them.

## A commit that can't be canceled

T1 is still waiting. In the lab, its client had set `statement_timeout = 500ms`, and after 1.5 seconds it is waiting nevertheless. So somebody cancels it:

```text
after 1.5 s, T1 is still waiting, in spite of statement_timeout = 500ms.
Somebody cancels it:
  WARNING: canceling wait for synchronous replication due to user request
  detail: The transaction has already committed locally, but might not
          have been replicated to the standby.
  the error that the client of T1 gets: <nil>
  the primary shows  T1 and T2
```

Read the line with `<nil>` twice. **The client gets no error.** Its commit was successful, it says. That the most important property is missing, the copy, is only in a warning, and most drivers throw warnings away. In pgx, you see it only if you set `OnNotice`.

**[Implementation detail — PostgreSQL 18]** Both can be read in the source code. The timeout for statements is switched off before the commit begins (`finish_xact_command` in [`postgres.c`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/tcop/postgres.c)). And a comment in [`syncrep.c`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/replication/syncrep.c) explains the warning: at this point the server can't report an error, because the client would conclude that the transaction had been rolled back. It has already been committed. There is no honest answer in the protocol for "yes, but".

For you, this means two things. A timeout on the client side doesn't undo a commit that is waiting. And if you cancel waiting commits during an incident ("to clear the jam"), you turn synchronous writes into asynchronous ones, one after the other, and every client believes the opposite.

## What is behind the words on the box?

| Offer | What it means | What to ask |
|---|---|---|
| "ACID" | often: `READ COMMITTED` | the default level, and the strongest one |
| "Serializable" | no anomalies between transactions | does it apply to reads from replicas, and does it respect real time? |
| "Snapshot isolation" | all reads come from one moment | *which* moment? How old may it be? |
| "Strongly consistent reads" | usually: linearizable for one key | also for indexes, several keys, after a failover? |
| "External consistency", "strict serializability" | both together | what does the commit wait for? |

PostgreSQL gives an honest answer to the second question. On a replica, the strongest level simply doesn't exist:

```text
ERROR: cannot use serializable mode in a hot standby (SQLSTATE 0A000)
```

## So what do you need?

Two questions are enough, and they are independent:

1. **Does the decision depend on several values, or on read-then-write?** Then you need *isolation*: a transaction with a sufficient level, or a conditional write.
2. **Would an old value be wrong, although nobody writes at the moment?** Then you need *consistency*: read from the leader, or wait for a position.

| Operation | 1 | 2 | Therefore |
|---|---|---|---|
| Book the last seat | yes | yes | a transaction on the primary |
| Monthly report over all accounts | yes: one moment for all | no | a snapshot on a replica |
| Show the own profile after a change | no | yes, for this user | replica with a position |
| Show the number of followers | no | no | anything |

The second line is the good case for a replica. The report needs a state that fits together, and not the newest one. `REPEATABLE READ` on the replica gives exactly that.

## What breaks this design?

- **Two connections in one request.** The framework sends the first query to the primary and the second to a replica. The result is a mixture that has never existed.
- **"Read-only" goes to the replica.** A transaction that checks a condition and then writes elsewhere (sends a mail, calls a service) looks read-only, and decides with old data.
- **The level is set and not used.** `SERIALIZABLE` only protects if *all* participating transactions use it.
- **Two databases.** Each is strictly serializable. Together, they are nothing. [Module 13](../13-consensus-and-coordination/08-distributed-transactions.md) deals with transactions across systems.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/txnlab         # 1 second, no server needed
(cd 08-databases && docker compose up -d --wait primary replica)
go run ./12-replication-and-consistency/forklab        # 3 seconds
(cd 08-databases && docker compose down)
```

In `txnlab`, move T3 of the fifth history so that it begins only after T2 has ended. Predict all three columns. Then construct a history that is serializable and in which a user doesn't see their own transfer.

## Exercises

1. **Classification.** For each, say whether isolation or consistency is missing: (a) two users buy the last ticket; (b) after the deletion, the customer is still in the search; (c) the sum in a report doesn't match the single items; (d) after a failover, an old price is shown.
2. **Analysis.** Your ORM sends all queries outside of transactions to a replica. Describe two errors that you can expect, one of each kind.
3. **Incident.** All commits hang because the only synchronous replica is down. Someone wants to run `pg_cancel_backend` for all waiting connections. What do you say to them, and what do you do instead? (`ALTER SYSTEM SET synchronous_standby_names = ''` has the same effect, but it is a decision, and it is visible.)
4. **Production.** Does your driver log warnings from the server? Find out how you would notice the one from this chapter.

## Common misconceptions

- **"Serializable is the strongest there is."** For transactions that run at the same time, yes. It says nothing about yesterday.
- **"Serializable includes linearizable."** Line 1 is the counterexample, and line 2 is the one for the other direction.
- **"A replica shows the same as the primary, only later."** Nearly. It can show the same transactions in a different order.
- **"Canceled means rolled back."** Not after the commit has been written to the log.

## Interview perspective

This is a popular question, because so many people get it wrong. Say one sentence for each: "Serializable: as if the transactions had run one after the other, in any order. Linearizable: as if there were one copy, in real time, per object. Strictly serializable: both." Then give a counterexample for each direction: the report from the old replica, and write skew. Whoever can give the two counterexamples has understood it.

## Solution to the prediction

Yes to all three. A read-only transaction on a replica that is behind is serializable and old. Write skew is not serializable, although each row behaves perfectly. And a primary may not show T1 while a replica already does, if T1 is still waiting for its confirmation. T2, which didn't wait, is visible there.

## Summary

Isolation describes transactions that run at the same time, consistency describes copies. Serializable permits old data, linearizable permits lost updates across several operations, and only strictly serializable excludes both. A primary and its replica can make transactions visible in different orders, so never combine results from both and call it a snapshot. And a commit that waits for a replica can't be taken back: if you cancel it, it remains, without the copy and without an error.

## Further reading

- [Linearizability versus Serializability](http://www.bailis.org/blog/linearizability-versus-serializability/) — Peter Bailis, 2014 (type: article). One page. Still the clearest text on the subject.
- [Amazon RDS for PostgreSQL 17.4](https://jepsen.io/analyses/amazon-rds-for-postgresql-17.4) — Jepsen, 2025 (type: analysis). The long fork on a real service, and the explanation from the community.
- [CockroachDB's consistency model](https://www.cockroachlabs.com/blog/consistency-model/) — Andrei Matei (type: article). A vendor explains exactly which anomaly remains.
