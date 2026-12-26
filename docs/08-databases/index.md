---
title: "08 · Databases"
description: How a relational database actually works, with PostgreSQL as the anchor — the query pipeline, physical layout, indexes, the planner, MVCC, isolation, locking, WAL and recovery, replication, pooling, modeling, partitioning — then NoSQL through access patterns.
---

# 08 · Databases

<span class="status status--draft">draft</span> · Stage 3 · Size L · Prerequisites: [07](../07-storage-engines/index.md)

## Why this module exists

A query that ran in 5 ms for a year now takes 4 seconds; nothing changed except the data. Two transactions that each look correct together produce an impossible state. Disk usage doubles although rows were deleted. A read replica returns a value the user just changed. A migration adds a column and takes the service down for ten minutes. The connection pool is set to 500 "to be safe" and the database is slower than with 50.

Everyone uses databases; few can explain what one *does*. The anchor question of this module is: **what happens internally when you execute a SQL query?** By the end you will be able to walk the whole path, predict the planner, reason about MVCC and isolation precisely, and explain replication and its anomalies — and then apply the same access-pattern reasoning to NoSQL systems.

## You should be able to

- Walk through a query's life: connection, parse, plan, execute, buffers, log. Say where the time goes at each stage, and why a small query is mostly a round trip.
- Explain PostgreSQL's physical layout (pages, line pointers, row versions, TOAST, fillfactor), what an `UPDATE` does to it, and when an update can leave the indexes alone.
- Design indexes from queries: column order, partial, covering and expression indexes, GIN and BRIN. Estimate the entries read per row returned, and the cost for each write.
- Read `EXPLAIN (ANALYZE, BUFFERS)`, compute a simple cost by hand, name the join methods and when each wins, and find the step where a wrong row estimate ruined the plan, including generic plans.
- Explain MVCC: transaction IDs, snapshots, the visibility rule, dead rows, `VACUUM`, the horizon that an old transaction holds, freezing and wraparound.
- Name the anomaly that would break a given rule, say which isolation level or constraint prevents it, and write a correct retry loop.
- Explain lock queues and why a waiting `ALTER TABLE` blocks reads. Avoid deadlocks, and build a job queue with `SKIP LOCKED` while knowing its limits.
- Say what `COMMIT` guarantees under each `synchronous_commit` setting, explain the checkpoint's effect on log volume, and restore a database to a point in time.
- Explain streaming and logical replication, give users their own writes back, and describe how a failover loses data or produces two primaries, and what prevents it.
- Size connection pools for all instances together, from a measurement, and list what PgBouncer's transaction mode breaks.
- Model data from rules and access patterns, choose keys with reasons, and express rules as constraints that hold under concurrency.
- Decide between partitioning, sharding and neither. Choose a shard key, and add a shard without moving everything.
- Find a problem from `pg_stat_*` views, alert on what comes *before* an outage, and change a large table without stopping the service.
- Design for key-value, wide-column, document and graph stores from access patterns, explain quorums, last-write-wins and tombstones, and choose between PostgreSQL and DynamoDB by constraints.

## Chapters

1. [Your 0.3 ms query spends 0.02 ms finding the row](./01-executing-a-query.md) — the whole path once, with the cost of each step, round trips and commits.
2. [An UPDATE writes a new row and leaves the old one behind](./02-physical-layout.md) — pages, padding, row versions, HOT updates, fillfactor and TOAST.
3. [The right columns in the wrong order make a slow index](./03-indexes-in-practice.md) — column order, partial and covering indexes, index types and what they cost a write.
4. [A bad plan is usually a bad row count](./04-the-planner.md) — the cost formula by hand, joins measured, and five ways an estimate goes wrong.
5. [One idle transaction can slow a table it no longer reads](./05-mvcc.md) — snapshots, visibility, `VACUUM`, the horizon and wraparound.
6. [Two correct transactions can break a rule together](./06-isolation-levels.md) — anomalies tested at each level, serializable, retries and how to choose.
7. [A migration that takes 10 ms can stop a service for a minute](./07-locking.md) — lock queues, deadlocks, job queues and advisory locks.
8. [Committed means the log is on disk, not the table](./08-wal-and-recovery.md) — checkpoints, full pages, a crash with lost commits, and point-in-time recovery.
9. [A replica is the past, and failover makes it the present](./09-replication-and-failover.md) — stale reads, synchronous commits, conflicts, slots, split brain and logical replication.
10. [More connections move the queue into the database](./10-connection-pooling.md) — what a connection costs, the throughput curve, and PgBouncer.
11. [A rule in the schema holds when the code has a bug](./11-schema-design.md) — keys, constraints, normalization and JSONB.
12. [Partitioning helps you delete; sharding helps you write](./12-partitioning-and-sharding.md) — pruning, shard keys, resharding and asking every shard.
13. [Most database outages are visible an hour earlier](./13-operations.md) — finding the cause, what to alert on, and safe schema changes.
14. [NoSQL moves the join from the query to the write](./14-nosql-access-patterns.md) — partition keys, quorums, timestamps, tombstones, and the choice.
15. [Checkpoint](./15-checkpoint.md) — one outage with three causes, five shorter problems, and a rubric.

## Experiments

This module uses a real PostgreSQL 18.7 with a replica and PgBouncer, started with Docker Compose. Setup, commands and running times are in `projects/labs/08-databases/README.md`.

| Experiment | What it shows |
|---|---|
| `querypath` | 22 µs of 301 µs are spent on the lookup; 1,000 inserts take 849 ms or 5 ms |
| `sql/02` to `sql/05` | Row layout, index design, plan choices and versions, read from the database itself |
| `bloatlab` | A 200-row table grows a hundredfold while one transaction sits idle |
| `isolab` | Which anomaly happens at which level, and what protection costs under contention |
| `locklab`, `queuelab` | 50 readers blocked by a waiting migration; 252 or 11,553 jobs per second |
| `crash.sh`, `pitr.sh` | 781 confirmed commits lost with `synchronous_commit = off`; a dropped table restored |
| `replicalab`, `replication.sh`, `failover.sh` | 99.7% stale reads, a full history of a split brain, and what logical replication leaves out |
| `connlab`, `pool.sh` | The throughput curve, and session state leaking through PgBouncer |
| `shardlab` | 88.9% or 11.1% of the keys move when a shard is added |
| `cassandra.sh` | Rejected queries, a lost update by timestamp, and a read that fails on tombstones |

**Why PostgreSQL 18 and not 19?** Version 19 was released in November 2026. Version 18 has had a year of fixes, is what most managed services run, and matches the documentation that Module 07 cites. Claims that depend on the version name it. Measurements were made with Go 1.26.6 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U and a WDC PC SN530 SSD, with the database in Docker on the same machine.

**The laptop ran mostly on battery.** A second series on mains power was faster and led to the same conclusions, but some factors changed. Most affected is whatever consists of many round trips:

| | In the chapters | On mains power |
|---|---:|---:|
| Lookup by primary key: total, and execution alone | 301 µs, 22 µs | 71 µs, 11 µs |
| 1,000 inserts: a commit for each, one transaction, one statement | 849, 331, 5.3 ms | 581, 63, 2.9 ms |
| Commits per second with 1 and 16 clients | 1,235 and 12,695 | 1,702 and 17,587 |
| Jobs per second with 32 workers: `FOR UPDATE`, `SKIP LOCKED` | 252 and 5,779 | 341 and 8,035 |
| Opening a connection, and `SELECT 1` on an open one | 11.1 and 0.34 ms | 4.4 and 0.05 ms |
| Reads per second with 64 and 256 connections | 237,729 and 129,963 | 244,035 and 155,996 |

## Projects

No new project. The durable job queue ([**P2.7**](../14-messaging/14-project-job-queue.md), Module 14) has a PostgreSQL implementation that builds on [Chapter 7](./07-locking.md), and the capstone uses a transactional outbox.

## Source expedition

Read [`HeapTupleSatisfiesMVCC`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/access/heap/heapam_visibility.c) in PostgreSQL 18 and answer: *where is it enforced that a reader never sees an uncommitted row?* [Chapter 5](./05-mvcc.md#source-expedition) has the questions. Two shorter ones: `choose_custom_plan` in [`plancache.c`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/utils/cache/plancache.c) (the rule about five executions), and `Acquire` in [pgx's pool](https://github.com/jackc/pgx/tree/v5.13.0/pgxpool).

## Interview perspective

Database questions separate candidates sharply: "what isolation level would you use for this and why?", "why is this query slow?", "what happens when your primary dies?". Strong answers name anomalies and mechanisms; weak answers say "add an index" or "use serializable".

## Checkpoint

[One outage with three connected causes](./15-checkpoint.md): a plan that flipped, a lock queue behind a long transaction, and stale reads from a replica, with the evidence that you would have in production. Five shorter problems follow on isolation, failover, pool sizing, indexing and the choice of a database. Budget 120 minutes, and write down your answers before you open the solutions. Only the learner records mastery.
