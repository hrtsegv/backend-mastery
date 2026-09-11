---
title: "08 · Databases"
description: How a relational database actually works, with PostgreSQL as the anchor — the query pipeline, physical layout, indexes, the planner, MVCC, isolation, locking, WAL and recovery, replication, pooling, modeling, partitioning — then NoSQL through access patterns.
---

# 08 · Databases

<span class="status status--planned">planned</span> · Stage 3 · Size L · Prerequisites: [07](../07-storage-engines/index.md)

## Why this module exists

A query that ran in 5 ms for a year now takes 4 seconds; nothing changed except the data. Two transactions that each look correct together produce an impossible state. Disk usage doubles although rows were deleted. A read replica returns a value the user just changed. A migration adds a column and takes the service down for ten minutes. The connection pool is set to 500 "to be safe" and the database is slower than with 50.

Everyone uses databases; few can explain what one *does*. The anchor question of this module is: **what happens internally when you execute a SQL query?** By the end you will be able to walk the whole path, predict the planner, reason about MVCC and isolation precisely, and explain replication and its anomalies — and then apply the same access-pattern reasoning to NoSQL systems.

## You should be able to

- Walk through a query's life: parse → rewrite → plan → execute → buffer manager → storage, and where time is spent at each stage.
- Explain PostgreSQL's physical layout (heap files, pages, tuples, TOAST, fill factor) and what an `UPDATE` actually does to it.
- Choose and design indexes (B-tree, hash, GIN, GiST, BRIN; partial, covering, expression) and explain when an index makes things worse.
- Read `EXPLAIN (ANALYZE, BUFFERS)`, explain the planner's cost model and statistics, name the join algorithms and when each wins, and diagnose why a plan went wrong.
- Explain MVCC: transaction ids, visibility rules, snapshots, tuple versions, bloat, vacuum, freezing, wraparound.
- Name the anomalies (dirty read, non-repeatable read, phantom, lost update, write skew) each isolation level permits; explain PostgreSQL's Read Committed, Repeatable Read (snapshot isolation), and Serializable (SSI); choose from requirements.
- Explain locking: row and table locks, lock queues and their cascade, deadlock detection, advisory locks, `SELECT ... FOR UPDATE` and `SKIP LOCKED` patterns.
- Explain WAL, checkpoints, crash recovery, and durability settings (`synchronous_commit`, `fsync`, `full_page_writes`).
- Explain streaming and logical replication, synchronous vs. asynchronous, lag and its anomalies, failover, split-brain risk, and what tools like Patroni do.
- Explain why PostgreSQL connections are expensive, what PgBouncer's modes change, and size a pool from measurements.
- Model relational data from access patterns; choose keys (UUIDv7 vs. bigserial) with reasons; express invariants as constraints.
- Explain partitioning and sharding: when, shard-key choice, resharding pain, cross-shard queries, what Citus/Vitess-style systems do.
- Recognize operational problems (bloat, long transactions, lock-heavy DDL, vacuum falling behind) from `pg_stat_*` views.
- Model data for key-value, document, wide-column, and graph stores from access patterns; explain Dynamo-style partitioning/replication/consistency at the level needed for Module 12; make the PostgreSQL-vs-DynamoDB decision from constraints.

## Planned chapters

1. **What happens when you execute a query** — the anchor walk-through, end to end, with a diagram.
2. **Physical layout** — heap, pages, line pointers, tuples, TOAST, fill factor, HOT updates; what a row costs.
3. **Indexes in practice** — types, covering and index-only scans, partial and expression indexes, bloat, when indexes hurt.
4. **The planner** — statistics, cost model, scan and join methods, reading `EXPLAIN ANALYZE`, why plans go wrong (stale stats, correlation, parameter sniffing), plan stability.
5. **Transactions and MVCC** — xids, snapshots, visibility, versions, bloat, vacuum, freezing, wraparound; what "autovacuum is behind" means.
6. **Isolation levels** — the anomalies, PostgreSQL's implementations, SSI, write skew demonstrated, choosing.
7. **Locking** — lock modes, queues, deadlock detection, advisory locks, `FOR UPDATE`/`SKIP LOCKED`, job queues in SQL.
8. **WAL, checkpoints, recovery** — the log, checkpoints and their I/O signature, full-page writes, durability settings, PITR.
9. **Replication and failover** — streaming and logical replication, sync vs. async, lag anomalies, read-replica routing, failover and split brain, replication slots.
10. **Connection pooling** — process-per-connection cost, PgBouncer modes and their gotchas (prepared statements, session state), pool-size math.
11. **Schema design and data modeling** — normalization by access pattern, keys, constraints as invariants, JSONB trade-offs.
12. **Partitioning and sharding** — declarative partitioning, shard keys, resharding, cross-shard queries, distributed SQL systems.
13. **Operational realities** — bloat, long transactions, lock-safe DDL preview (deepened in Module 21), monitoring with `pg_stat_*`.
14. **NoSQL through access patterns** — key-value, document, wide-column (Cassandra/DynamoDB model: partition keys, single-table design), graph; partitioning, replication, and consistency at the data-model level; failure behavior; SQL vs. NoSQL and PostgreSQL vs. DynamoDB decisions.
15. **Checkpoint.**

## Projects

No new project. Experiments throughout: write-skew demonstration, planner misestimates, lock-queue cascades, replication lag measured with a real replica in Docker, `SKIP LOCKED` queue throughput. The durable job queue (**P2.7**, Module 14) has a PostgreSQL implementation that uses this module's material.

## Source expedition

PostgreSQL: `heapam_visibility.c` (`HeapTupleSatisfiesMVCC`) — the visibility rules in code; or the lock manager's deadlock detector. Also `pgx`'s connection pool. Question: "where is the invariant enforced that a reader never sees an uncommitted row?"

## Interview perspective

Database questions separate candidates sharply: "what isolation level would you use for this and why?", "why is this query slow?", "what happens when your primary dies?". Strong answers name anomalies and mechanisms; weak answers say "add an index" or "use serializable".

## Checkpoint

Theme: one incident with three intertwined causes — a query whose plan flipped, a lock queue behind a long-running transaction, and stale reads from a lagging replica — with `EXPLAIN`, `pg_stat_activity`, and replication-lag evidence provided. Untangle it, explain each mechanism, and propose the fix and the alerts.
