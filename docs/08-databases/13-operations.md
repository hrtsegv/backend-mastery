---
title: "Most database outages are visible an hour earlier"
sidebar_label: Operations
description: "Operate PostgreSQL from its own views: find the queries that use the time, the sessions that block others, and the warnings to alert on; then change schemas on large tables without stopping the service."
---

# Most database outages are visible an hour earlier

At 03:10 a database stops accepting writes, because its disk is full. The graphs show that `pg_wal` had been growing steadily since 19:40 on the evening before. That was when somebody deleted a test replica and left its replication slot behind. PostgreSQL had reported it the whole time, in a view that nobody was looking at.

The previous chapters each explained one mechanism. This one puts them together as an operator sees them: what to watch, what to look at first when something is wrong, and how to change a large table while it is in use.

:::tip[Predict first]
One query takes 1.9 seconds, and another takes 0.01 milliseconds. Which of them uses more of your database? Then: on a table with 3 million rows, which of these is slow: adding a nullable column, adding a column with the default 7, or adding a column with the default `clock_timestamp()`?
:::

## Where does the time go?

The extension `pg_stat_statements` adds up every query, with the parameters removed. It is the most valuable extension there is, and it should be on everywhere:

```sql
SELECT calls, round(total_exec_time) AS total_ms,
       round(mean_exec_time::numeric, 3) AS mean_ms,
       round((100 * total_exec_time
              / sum(total_exec_time) OVER ())::numeric, 1) AS pct,
       left(query, 62) AS query
FROM pg_stat_statements ORDER BY total_exec_time DESC LIMIT 10;
```

From the lab, while a slow report and a fast lookup were running side by side:

```text
  calls  | total_ms | mean_ms  | pct  |                         query
---------+----------+----------+------+--------------------------------------------------------
 1521356 |    14465 |    0.010 | 65.5 | SELECT abalance FROM pgbench_accounts WHERE aid = $1
       4 |     7612 | 1903.083 | 34.5 | SELECT count(*) FROM pgbench_accounts a JOIN ...
```

The slow query log would only have shown the second. **Sort by total time and not by mean time.** The first query cannot be made faster. It can be made *less frequent*, with a cache, a batch, or by removing an [N+1](./01-executing-a-query.md). That is often the larger gain.

The view does not include time spent waiting for a connection or for the network, and it averages over everything since the last reset. So collect it regularly and look at the differences.

## What is happening right now?

`pg_stat_activity` has one row for each session. When something is wrong, ask these questions in this order:

**1. What are the sessions waiting for?**

```sql
SELECT state, wait_event_type, wait_event, count(*), max(now() - xact_start) AS longest_transaction
FROM pg_stat_activity WHERE backend_type = 'client backend' GROUP BY 1, 2, 3 ORDER BY 4 DESC;
```

| What you see | What it means | Go to |
|---|---|---|
| Many `active`, no wait event | They are using the CPU: too many, or bad plans | [Planner](./04-the-planner.md), [pooling](./10-connection-pooling.md) |
| `Lock` | They wait for each other | [Locking](./07-locking.md): find the one in front |
| `IO` / `DataFileRead` | Data does not fit in memory, or a plan reads too much | [Indexes](./03-indexes-in-practice.md) |
| `LWLock` / `WALWrite`, `IO` / `WalSync` | They wait for the log's disk | [WAL](./08-wal-and-recovery.md) |
| `idle in transaction` | The *application* is slow while holding a transaction open | [MVCC](./05-mvcc.md) |

**2. Who is in front?** Use the query with `pg_blocking_pids` from [Chapter 7](./07-locking.md).

**3. What changed?** Look for a deployment, a new plan, a job, or a missing `ANALYZE` after a load.

If you restart the database first, you lose the answers to all three questions, and you begin again with an empty cache.

## What to alert on

These are the warnings that would have been in time. The limits are starting points:

| Signal | Query | Warn at | Because |
|---|---|---|---|
| Oldest transaction | `max(now() - xact_start)` in `pg_stat_activity` | 5 min | [Bloat](./05-mvcc.md), lock queues |
| WAL kept by slots | `pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)` in `pg_replication_slots` | 10 GB | [Full disk](./09-replication-and-failover.md) |
| Inactive slot | `NOT active` | 10 min | The same, earlier |
| Replication lag | bytes and seconds, or a heartbeat row | 30 s | Stale reads, data loss on failover |
| Transaction ID age | `max(age(datfrozenxid))` in `pg_database` | 500 million | [Wraparound](./05-mvcc.md) |
| Dead rows | `n_dead_tup`, relative to `n_live_tup` | 20% on large tables | Autovacuum is behind |
| Connections | `count(*)` against `max_connections` | 80% | The next deployment is refused |
| Failed archiving | `failed_count` in `pg_stat_archiver` | Any | [No recovery](./08-wal-and-recovery.md), full disk |
| Free disk space | | 25%, and *days until full* | Everything stops |

Except for the last, all of these come from views in PostgreSQL itself. Exporters for Prometheus deliver most of them ready to use.

## Changing a table in use

Two questions decide whether a schema change is safe:

1. **Which lock does it take?** Nearly all `ALTER TABLE` commands take `ACCESS EXCLUSIVE`, which blocks even reads.
2. **How long does it hold it?** If only the catalog changes, for milliseconds. If the table has to be checked or rewritten, for as long as that takes.

The lab runs ten changes on 3 million rows:

| Statement | Time | Rewrites the table | Lock |
|---|---:|:---:|---|
| `ADD COLUMN a int` | 10 ms | | `ACCESS EXCLUSIVE` |
| `ADD COLUMN b int NOT NULL DEFAULT 7` | 8 ms | | `ACCESS EXCLUSIVE` |
| `ADD COLUMN c ... DEFAULT clock_timestamp()` | **5,723 ms** | yes | `ACCESS EXCLUSIVE` |
| `ALTER COLUMN n TYPE bigint` | **8,265 ms** | yes | `ACCESS EXCLUSIVE` |
| `ADD CHECK (n >= 0)` | 732 ms | | `ACCESS EXCLUSIVE` |
| `ADD CHECK (n >= 0) NOT VALID` | 0.4 ms | | `ACCESS EXCLUSIVE` |
| `VALIDATE CONSTRAINT` | 241 ms | | `SHARE UPDATE EXCLUSIVE` |
| `ALTER COLUMN id SET NOT NULL` | 237 ms | | `ACCESS EXCLUSIVE` |
| `CREATE INDEX` | 1,586 ms | | `SHARE`: blocks writes |
| `DROP COLUMN` | 0.6 ms | | `ACCESS EXCLUSIVE` |

This table is small. At 300 million rows, multiply the slow ones by a hundred: the type change then blocks everything for **14 minutes**. The fast ones stay fast.

Why does a default of 7 cost nothing and `clock_timestamp()` so much? **[Guaranteed]** [A constant default](https://www.postgresql.org/docs/18/sql-altertable.html) is stored once in the catalog and filled in when a row is read. `clock_timestamp()` is *volatile*, so each row needs its own value, and every row must be written.

### The safe versions

**Every change:** set `lock_timeout` and retry, as in [Chapter 7](./07-locking.md). Even a change of 0.4 ms has to get its lock first.

**A constraint.** Split it into a fast part with the strong lock, and a slow part with a weak one:

```sql
-- new rows are checked from now on
ALTER TABLE t ADD CONSTRAINT n_ok CHECK (n >= 0) NOT VALID;
-- checks old rows; reads and writes continue
ALTER TABLE t VALIDATE CONSTRAINT n_ok;
```

Foreign keys work the same way. Since PostgreSQL 18, `NOT NULL` can also be added as `NOT VALID`.

**An index.** `CREATE INDEX CONCURRENTLY` does not block writes. It took 2.9 s in the lab instead of 1.6 s, because it reads the table twice. It cannot run inside a transaction, it [waits for older transactions](https://www.postgresql.org/docs/18/sql-createindex.html) to end, and it can fail halfway:

```text
ERROR:  could not create unique index "i3"
DETAIL:  Key (n)=(232) is duplicated.

 index | valid |  size
-------+-------+---------
 i2    | t     | 20 MB
 i3    | f     | 0 bytes
```

Index `i3` still exists. No query uses it, but writes may still have to maintain it. Check `pg_index.indisvalid` after each build, drop invalid ones, and try again. Migration tools that only look at the name with `IF NOT EXISTS` will take the broken index for a finished one.

**A type change, or any other rewrite.** Do it in steps that can each be undone, also called *expand and contract*:

1. Add a new column. This is instant.
2. Deploy code that writes both columns.
3. Fill in the old rows, in batches of a few thousand, with a pause in between.
4. Deploy code that reads the new column.
5. Stop writing the old column, and drop it later.

This takes days instead of minutes, and nobody notices. [Module 21](../21-production-engineering/04-online-migrations.md) develops it into a complete migration process, including the order of deployments and the way back for each step.

### Filling in rows

`UPDATE t SET new = old` on 300 million rows is one transaction that runs for hours. It holds its locks and the [horizon](./05-mvcc.md) the whole time, creates 300 million dead rows, and floods the replicas. In batches, by key:

```sql
UPDATE t SET new_n = n
WHERE id > $1 AND id <= $1 + 5000 AND new_n IS DISTINCT FROM n;
```

Commit after each batch. Watch the replication lag, and wait when it grows. The condition allows you to stop and start again at any time. You'll often see `new_n IS NULL` in this place. That misses rows that an old and a new version of your program have both changed during the rollout, and [Module 21](../21-production-engineering/04-online-migrations.md) measures how many.

## Dealing with bloat

Compare a table's size with what its rows need. `pgstattuple_approx('t')` gives an estimate without reading everything. Then:

1. **Find the cause first**: a long transaction, a slot, or autovacuum settings that do not suit the table. Otherwise the bloat comes back.
2. If the free space will be used again, do nothing.
3. If you need the space, use `pg_repack`, which builds a new copy while the table is in use and needs the strong lock only briefly. `VACUUM FULL` blocks everything until it is done.
4. For indexes, use `REINDEX INDEX CONCURRENTLY`.

## What breaks this design?

- **Averages hide the problem.** A query with a mean of 5 ms can take 2 s for one customer. `pg_stat_statements` also has the minimum, maximum and standard deviation. With `auto_explain`, you get the plan of exactly the slow execution.
- **A migration that is safe on its own** becomes dangerous together with a backup, a report, or a second migration. Before you start, check for long transactions.
- **At 100× the size**, all maintenance takes 100 times longer: index builds, `VACUUM`, validation, restores. At some point it no longer fits into a night. That is the best reason for [partitions](./12-partitioning-and-sharding.md).

## Experiment

```bash
cd projects/labs/08-databases
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/13-ops.sql      # 30 seconds
```

PostgreSQL 18.7 in Docker, Ryzen 7 5800U, WDC SN530. Then combine it with `locklab`: start a transaction in one terminal that reads the table and stays open. Run the 0.4 ms statement in a second, and a `SELECT` in a third.

## Exercises

1. **Production.** Write the alert for "the oldest transaction is older than 5 minutes", including its runbook. Who is called, what do they look at first, and when may they end the session?
2. **Debugging.** The CPU of the database rose from 30% to 90% within a week, with no deployment and the same traffic. Which three queries do you run, and what would each result tell you?
3. **Design.** `orders.id` is an `int` and will reach its maximum in four months. The table has 1.9 billion rows, and three other tables refer to it. Plan the change to `bigint`, with every step, its lock and a way back.
4. **Implementation.** Write a Go program that fills in a column in batches. It pauses when the replication lag exceeds 5 seconds, and it can be interrupted and continued.

## Common misconceptions

- **"The slowest query is the most important one."** The one with the largest total is. In the lab it took 0.01 ms.
- **"A restart fixes it."** It removes the symptoms, the evidence and the cache.
- **"`CONCURRENTLY` makes it safe."** It avoids blocking writes. It can still fail and leave an invalid index.
- **"Adding a column with a default rewrites the table."** That was true before version 11. It still is for volatile defaults.

## Interview perspective

"The database is slow. What do you do?" is a question about order. Weak answers name a tool or a setting. A strong answer starts with *what are the sessions waiting for*, and lets the answer decide the next step. "Change this column's type on a table with a billion rows" tests whether you know lock and rewrite, and whether you can describe a plan in which every step can be undone.

## Solution to the prediction

**The 0.01 ms query uses more**: 65% of the time against 35%, because it ran 1.5 million times.

**Only `clock_timestamp()` is slow**: 5.7 s against about 10 ms. A nullable column and a constant default only change the catalog.

## Summary

Look at total time in `pg_stat_statements` and at wait events in `pg_stat_activity`. Alert on the oldest transaction, on slots, on lag, on transaction ID age and on failed archiving, since these come before most outages. For schema changes, ask which lock is taken and for how long. Split slow changes into a fast step with a strong lock and a slow step with a weak one, and always set `lock_timeout`.

## Further reading

- [The Cumulative Statistics System](https://www.postgresql.org/docs/18/monitoring-stats.html) — PostgreSQL 18 (type: documentation). All views and wait events. Skim it once, so that you know what exists.
- [`ALTER TABLE`, Notes](https://www.postgresql.org/docs/18/sql-altertable.html) — PostgreSQL 18 (type: documentation). Which forms rewrite, and which only scan.
- [Safe Operations For High Volume PostgreSQL](https://web.archive.org/web/20240408201539/https://www.braintreepayments.com/blog/safe-operations-for-high-volume-postgresql/) — Braintree (type: article). A checklist from practice, with the same structure of lock and duration.
