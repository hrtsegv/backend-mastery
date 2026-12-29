---
title: "A migration that takes 10 ms can stop a service for a minute"
sidebar_label: Locking
description: "PostgreSQL table and row locks, how a waiting ALTER TABLE blocks every reader behind it, deadlocks and lock order, job queues with SKIP LOCKED, and advisory locks."
---

# A migration that takes 10 ms can stop a service for a minute

A deployment runs `ALTER TABLE orders ADD COLUMN note text`. The change takes a few milliseconds, and it was tested. In production, every request that touches `orders` hangs, including those that only read. The connection pool fills up, and health checks fail. A minute later everything recovers by itself.

The migration never held its lock during that minute. It was only *waiting* for it. That was enough.

:::tip[Predict first]
A report reads the table for 6 seconds. One second in, the `ALTER TABLE` arrives. How long does a read by primary key take if it arrives at second two? Neither the report nor the read conflicts with the other. Separately: 32 workers take jobs from a table with `SELECT ... FOR UPDATE LIMIT 1`. How much more do they get done than one worker?
:::

## Table locks

Every statement locks the tables it uses, and keeps those locks until its transaction ends. There are eight modes. Four explain nearly everything in practice:

| Mode | Taken by | Blocks |
|---|---|---|
| `ACCESS SHARE` | `SELECT` | Only `ACCESS EXCLUSIVE` |
| `ROW EXCLUSIVE` | `INSERT`, `UPDATE`, `DELETE` | Index builds and schema changes |
| `SHARE UPDATE EXCLUSIVE` | `VACUUM`, `CREATE INDEX CONCURRENTLY` | Itself and schema changes. Reads and writes continue |
| `ACCESS EXCLUSIVE` | Most `ALTER TABLE`, `DROP`, `TRUNCATE`, `VACUUM FULL` | **Everything**, including `SELECT` |

Reads and writes do not conflict with each other at this level, however many there are. Trouble starts with the last line.

## The queue

When a lock is not available, the request joins a queue. **[Implementation detail — PostgreSQL 18]** A new request is granted at once only if it conflicts with no lock that is held *and no request that is already waiting* ([lock manager notes](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/storage/lmgr/README)). Without the second half, a steady stream of readers would keep an `ALTER TABLE` waiting forever.

But that rule has a consequence:

```mermaid
flowchart LR
    R["Report: SELECT, 6 s<br/>holds ACCESS SHARE"] --- A["ALTER TABLE<br/>waits for the report"]
    A --- S1["SELECT<br/>waits for ALTER"]
    A --- S2["SELECT<br/>waits for ALTER"]
    A --- S3["INSERT<br/>waits for ALTER"]
```

The readers could run next to the report without a problem. They wait because the `ALTER TABLE` is ahead of them. The lab `locklab` shows it from outside at second 2.5:

```text
 1 x report      wait=Timeout  blocked by 0 session(s)
 1 x ALTER TABLE wait=Lock     blocked by 1 session(s)
50 x read        wait=Lock     blocked by 1 session(s)
```

All 50 connections of the pool are waiting, so the service is down. This is the slowest read that began in each second:

| Second | 0 | 1 | 2 | 3 | 4 | 5 | 6 |
|---|---:|---:|---:|---:|---:|---:|---:|
| Plain `ALTER TABLE` | 2 ms | **5,053 ms** | 4,075 ms | 3,080 ms | 2,080 ms | 1,084 ms | 85 ms |
| With `lock_timeout = 200ms` | 2 ms | 198 ms | 198 ms | 199 ms | 199 ms | 198 ms | 19 ms |

The migration alone would have taken a few milliseconds. **How long it hurts depends on the oldest transaction that has touched the table**, and that may be a backup, a report, or a forgotten session in someone's SQL client.

The second line shows the fix. Give up quickly, let the readers through, and try again:

```sql
SET lock_timeout = '200ms';
ALTER TABLE orders ADD COLUMN note text;   -- on error 55P03, wait a second and repeat
```

In the lab, the sixth attempt succeeded, right after the report had finished. No read ever waited longer than 200 ms. **[Common practice]** Every migration tool should set `lock_timeout` and retry. [Chapter 13](./13-operations.md) lists which schema changes also need a lot of time *after* they have the lock.

## Row locks

`UPDATE` and `DELETE` lock the rows they change, until the transaction ends. Others who want to change the same row wait. **Readers do not**, because they use an older version ([Chapter 5](./05-mvcc.md)).

PostgreSQL stores row locks in the row header (`xmax`), not in memory. So there is no limit to how many rows you can lock, and no "lock escalation" from rows to the whole table. The price is that locking a row writes to its page. `SELECT ... FOR UPDATE` on a million rows is a large write.

You can choose how strongly to lock:

| Clause | Use it when |
|---|---|
| `FOR UPDATE` | You will delete the row or change its key |
| `FOR NO KEY UPDATE` | You will change other columns. This is what a normal `UPDATE` takes |
| `FOR SHARE` | You need the row to stay as it is, and others may need the same |
| `FOR KEY SHARE` | You need the row to keep existing. Foreign-key checks take this |

The difference matters with foreign keys. Inserting an order checks that its customer exists and takes `FOR KEY SHARE` on the customer. `FOR UPDATE` on that customer blocks the insert, and `FOR NO KEY UPDATE` does not. If you lock parent rows by hand, the weaker form is usually the one you want.

## Deadlocks

Two transfers run at the same time. One moves money from account 1 to 2, the other from 2 to 1. Each locks its first row and then waits for the other's:

```text
[2 1]: 40P01 deadlock detected after 1.001s
[1 2]: committed after waiting 1s
```

Neither can ever continue, so PostgreSQL ends one of them. It does not check right away, because checking is expensive and most waits end by themselves. **[Implementation detail — PostgreSQL 18]** A session looks for a deadlock only after it has waited for `deadlock_timeout`, which is one second by default. So each deadlock costs a second, and during that second, both transactions keep all their other locks.

The cure is to take locks in the same order everywhere:

```sql
-- Lock both accounts, always the lower id first
SELECT id FROM accounts WHERE id IN ($1, $2) ORDER BY id FOR UPDATE;
```

Deadlocks often hide in batches. `UPDATE ... WHERE id = ANY($1)` locks rows in whatever order the plan finds them. Two batches that upsert the same keys in a different order can deadlock as well. Sort the keys before you send them. And because you will not find every case, retry on `40P01`, using the same helper as for [serialization failures](./06-isolation-levels.md).

## Job queues: locking on purpose

A table can serve as a job queue, and for many systems that is enough. The job can be written in the same transaction as the data it belongs to. Either both exist or neither does, and no separate queue can offer that by itself.

The obvious way to take a job is `SELECT ... WHERE state = 'ready' ORDER BY id LIMIT 1 FOR UPDATE`. But every worker finds the *same* first job, and all but one wait for it. `SKIP LOCKED` tells PostgreSQL to pass over rows that are locked by others:

```sql
SELECT id, payload FROM jobs
WHERE state = 'ready' ORDER BY id LIMIT 10
FOR UPDATE SKIP LOCKED;
```

In the lab `queuelab`, each job takes 2 ms of work while its lock is held:

| How jobs are taken | 1 worker | 8 workers | 32 workers |
|---|---:|---:|---:|
| `FOR UPDATE` | 220/s | 243/s | **252/s** |
| `FOR UPDATE SKIP LOCKED` | 217/s | 1,688/s | **5,779/s** |
| `SKIP LOCKED`, 10 jobs at a time | 433/s | 3,387/s | **11,553/s** |

With plain `FOR UPDATE`, 32 workers do the work of one. With `SKIP LOCKED` they are 27 times faster. Taking ten jobs at a time doubles it again, because four round trips and a commit are shared by ten jobs.

The design has limits that you should know before you choose it:

- **The order is no longer strict.** Job 7 can finish before job 3. `SKIP LOCKED` deliberately shows an [inconsistent view](https://www.postgresql.org/docs/18/sql-select.html), which is right for queues and wrong for nearly everything else.
- **The work happens inside a transaction.** If the worker crashes, the lock disappears and the job is available again. That is elegant for jobs of milliseconds. For jobs of minutes, it holds back `VACUUM` for the whole database. For those, use a **lease** instead: in a short transaction, set `state = 'running'` and `lease_until = now() + interval '5 minutes'`, and commit. Do the work without a transaction. Another process returns expired jobs.
- **A lease means that a job can run twice.** A slow worker may still be working when its lease expires. So jobs have to be *idempotent*: running one twice must have the same effect as running it once. Module 14 and its project [P2.7](../14-messaging/14-project-job-queue.md) build this in full.

## Advisory locks

Sometimes there is no row to lock. "Only one instance may run the nightly job" is an example. An advisory lock is a lock on a number that you choose:

```sql
SELECT pg_try_advisory_xact_lock(hashtext('nightly-report'));  -- true: you have it until the transaction ends
```

PostgreSQL attaches no meaning to the number, so all programs have to agree on it. There are two forms. Prefer the one with `xact`, which is released with the transaction. The session form lasts until you release it or disconnect. With a pooler in transaction mode, it goes wrong silently: [Chapter 10](./10-connection-pooling.md) shows a lock that its owner can no longer release.

An advisory lock is a tool for efficiency. If the connection breaks, the lock is gone, while your program may still be running. When two at once would do damage, you need more than this. Module 12 explains why with fencing tokens.

## Finding out who blocks whom

```sql
SELECT a.pid, a.state, now() - a.xact_start AS transaction_open, a.wait_event_type,
       pg_blocking_pids(a.pid) AS blocked_by, left(a.query, 60) AS query
FROM pg_stat_activity a
WHERE cardinality(pg_blocking_pids(a.pid)) > 0
   OR a.pid IN (SELECT unnest(pg_blocking_pids(pid)) FROM pg_stat_activity)
ORDER BY a.xact_start;
```

Follow `blocked_by` until you reach a session that nobody blocks. That is the cause, and often it is `idle in transaction`. `pg_cancel_backend(pid)` ends its query, and `pg_terminate_backend(pid)` ends the session. An idle session has no query to cancel, so only the second one works.

Also turn on `log_lock_waits`. PostgreSQL then logs every wait longer than `deadlock_timeout`, with the holder's process ID. That lets you investigate after it is over.

## What breaks this design?

- **The pool turns a local problem into an outage.** Requests that wait for a lock keep their connection. When all connections wait, requests for *other* tables fail as well. A `statement_timeout` for application roles limits this.
- **One hot row.** Every checkout updates the same counter row, so checkouts run one after another. If the lock is held for 2 ms, the limit is 500 per second, no matter how large the server is. Make the transaction shorter and update the hot row *last*, or split the counter into several rows and add them up when reading.
- **Queue tables at high volume** create dead rows as fast as jobs. At 5,000 jobs per second, that is 18 million an hour. One long transaction, and taking a job becomes slow.

## Experiment

```bash
cd projects/labs
go run ./08-databases/locklab      # 15 seconds
go run ./08-databases/queuelab     # 35 seconds
```

PostgreSQL 18.7 in Docker, Go 1.26.6, Ryzen 7 5800U. In `queuelab`, change `work` from 2 ms to 0 and predict which of the three methods gains the most.

## Exercises

1. **Debugging.** At 14:00 all requests hang. `pg_stat_activity` shows 90 sessions waiting for locks, one `ALTER TABLE` that is also waiting, and one session that has been `idle in transaction` since 13:20. Which one do you end, and why is the `ALTER TABLE` the second-best choice?
2. **Implementation.** Write a Go function that runs a schema change with `lock_timeout`, retries with jitter, and gives up after a number of attempts. Test it against `locklab`'s report.
3. **Design.** A ticket shop sells 10,000 numbered seats in one minute. Compare `FOR UPDATE` on the seat, `SKIP LOCKED` over free seats, and a unique constraint on `(event, seat)`.
4. **Estimation.** A transaction updates a global counter first and then does 8 ms of other work. What is the maximum rate? And if you move the update to the end, just before a commit that takes 1 ms?

## Common misconceptions

- **"A fast `ALTER TABLE` is safe."** The time it runs does not matter if it has to wait first.
- **"Reads are never blocked in PostgreSQL."** Not by writes. By schema changes they are, and by schema changes that are only waiting.
- **"A deadlock means that the database is broken."** Two parts of your code disagree about the order of locks.
- **"`SKIP LOCKED` makes any query faster."** It leaves out rows. Use it only where any available row will do.

## Interview perspective

"How would you add a column to a large, busy table?" The weak answer says that adding a nullable column is instant. That is true and beside the point. A strong answer brings up the lock queue, sets `lock_timeout`, retries, and checks for long transactions first. "Would you build a job queue in PostgreSQL?" is another favorite. Say when yes (transactional enqueue, moderate volume) and what ends it (dead rows, long jobs, very high rates).

## Solution to the prediction

**About four seconds.** The read waits for the `ALTER TABLE`, which waits for the report.

**Thirty-two workers do no better than one**: 252 jobs per second against 220. They all queue for the same first row.

## Summary

Locks are held until the transaction ends, and requests wait in line. A waiting `ALTER TABLE` therefore blocks everyone behind it, so give migrations a `lock_timeout` and retries. Take row locks in a fixed order, and retry deadlocks. Use `SKIP LOCKED` to spread jobs over workers, and leases when jobs are long. When things hang, follow `pg_blocking_pids` to the session at the front.

## Further reading

- [Explicit Locking](https://www.postgresql.org/docs/18/explicit-locking.html) — PostgreSQL 18 (type: documentation). The full table of which lock conflicts with which.
- [Lock manager README](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/storage/lmgr/README) — PostgreSQL 18 (type: source notes). The queue, and how the deadlock detector may reorder it instead of ending a transaction.
- [What is SKIP LOCKED for in PostgreSQL 9.5?](https://web.archive.org/web/20190415104617/https://blog.2ndquadrant.com/what-is-select-skip-locked-for-in-postgresql-9-5/) — Craig Ringer (type: article). The reasoning behind the feature, and the mistakes in queues that were built without it.
