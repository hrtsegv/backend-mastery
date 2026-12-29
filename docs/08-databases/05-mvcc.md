---
title: "One idle transaction can slow a table it no longer reads"
sidebar_label: MVCC
description: "Transactions and MVCC in PostgreSQL: row versions, snapshots and the visibility rule, what VACUUM can and cannot remove, bloat measured under an old snapshot, freezing and wraparound."
---

# One idle transaction can slow a table it no longer reads

An analyst prepares a report from several queries, and they should all see the same data. So the analyst types `BEGIN ISOLATION LEVEL REPEATABLE READ`, runs the first query and goes to lunch. The connection sits there doing nothing. It uses no CPU and holds no row locks. Meanwhile a 200-row table of counters, which the service updates 4,000 times a second, grows from 24 kB to 2.6 MB. Reading one row from it takes six times as long as before. Autovacuum runs over the table again and again and removes nothing.

Nobody waits for a lock, and no query is wrong. The cause is a promise that PostgreSQL made to the analyst's transaction and has to keep.

:::tip[Predict first]
You delete half the rows of a 115 MB table and commit. How large is the file now? And after `VACUUM`? In the lunch story, why does the analyst's transaction affect a table that it read once and will never read again?
:::

## Versions instead of locks

Readers and writers want the same rows. One solution is to make them wait for each other. PostgreSQL does something else: it keeps **several versions** of a row and lets each query see the right one. This is multi-version concurrency control, or **MVCC**. Readers never block writers, and writers never block readers.

[Chapter 2](./02-physical-layout.md) showed how versions are stored. Every transaction that writes gets a number, its **transaction ID** or `xid`. Each row version records two of them: `xmin`, the transaction that created it, and `xmax`, the transaction that deleted or replaced it.

Here is one account after an insert, two updates, and a delete that was rolled back:

```text
what a query sees:
 xmin | xmax | ctid  | id | balance
------+------+-------+----+---------
  869 |  870 | (0,3) |  1 |      80

what the page holds:
 lp | t_xmin | t_xmax | t_ctid | xmin_committed | xmax_committed | xmax_invalid
----+--------+--------+--------+----------------+----------------+--------------
  1 |    867 |    868 | (0,2)  | t              | t              | f
  2 |    868 |    869 | (0,3)  | t              | t              | f
  3 |    869 |    870 | (0,3)  | t              | f              | t
```

Read it as a history. Transaction 867 created the row. 868 replaced it, and 869 replaced that version. Then 870 tried to delete it and rolled back. PostgreSQL did not undo anything when 870 rolled back. The number 870 is still there. Only a note says that it does not count.

That is why a `ROLLBACK` in PostgreSQL is instant, however much the transaction had written. It also means that a rolled-back insert of a million rows leaves a million dead rows behind.

## Which version may I see?

A **snapshot** answers that question. It records which transactions had finished at one moment. It holds three things: the lowest ID that was still running, the next ID to be assigned, and the list of those running in between.

Take a snapshot at a moment when 105 and 108 are running and the next ID is 110:

```text
             finished          │ 105 ✗  106 ✓  107 ✓  108 ✗  109 ✓ │   not started yet
───────────────────────────────┴───────────────────────────────────┴──────────────────→ xid
```

A version is **visible** if its creator counts as committed in this snapshot and its deleter does not. A committed transaction 108 still does not count for this snapshot, no matter how much later you look.

The function that decides this is `HeapTupleSatisfiesMVCC`. Without the special cases, it comes down to this:

```c
// Simplified from heapam_visibility.c, PostgreSQL 18
if (!xmin_is_committed) return false;            // the creator rolled back or crashed
if (XidInMVCCSnapshot(xmin, snapshot)) return false; // the creator was still running for us
if (xmax_is_invalid) return true;                // nobody deleted it
if (XidInMVCCSnapshot(xmax, snapshot)) return true;  // the deleter was still running for us
return !TransactionIdDidCommit(xmax);            // deleted, if the deleter committed
```

**[Guaranteed]** This is where the promise "you never see uncommitted data" is kept. It is checked row by row, during every read. There is no moment when changes are "published". A commit marks one transaction as committed, and from then on new snapshots judge all its rows differently at once.

**Reads can write.** Finding out whether a transaction committed needs a lookup. PostgreSQL saves the answer in the row header, in the `xmin_committed` and `xmax_committed` flags above, which are called hint bits. So the first `SELECT` after a large load may modify every page that it reads. If you ever see a read-only query with `dirtied=` in its plan, this is why.

## VACUUM: what it frees, and for whom

Old versions become garbage once no snapshot can see them. `VACUUM` removes them:

1. It scans the table for dead versions, skipping pages that the visibility map marks as clean.
2. It removes the entries in every index that point to them.
3. It marks the space as free, for new rows **in the same table**.
4. It updates the visibility map, which [index-only scans](./03-indexes-in-practice.md) need.

What it does not do is make the file smaller, except when the last pages happen to be empty. The lab shows this:

| Step | File size | Live rows | Dead rows | Free space |
|---|---:|---:|---:|---:|
| Loaded | 115 MB | 500,000 | 0 | 1.8% |
| Deleted half | 115 MB | 250,000 | 250,000 | 1.8% |
| `VACUUM` | 115 MB | 250,000 | 0 | **50.0%** |
| Inserted 250,000 again | 115 MB | 500,000 | 0 | 1.8% |
| Deleted a quarter, `VACUUM FULL` | 86 MB | 375,000 | 0 | 1.8% |

After a deletion the space is reused and not returned. That is usually what you want, because the table will need it again. Space above what a table normally needs is called **bloat**. `VACUUM FULL` returns it by writing a new copy of the table, and it locks out *all* access while doing so, including reads. For a large table in production, use the `pg_repack` extension instead, which copies the table online.

## The horizon

`VACUUM` may only remove what *no* snapshot can see. So it looks for the oldest snapshot that is still in use anywhere in the database. This is the **horizon**, and every version that was still alive for that snapshot has to stay.

Now the lunch story makes sense. The analyst's snapshot was taken at 12:00. For every row in the database, the version that was current at 12:00 must be kept, because the analyst's transaction *could* read it. PostgreSQL does not know which tables it will read next. And `VACUUM` works with a single line in time: it keeps not only the 12:00 version, but every version that died after 12:00.

The lab `bloatlab` runs four clients that update 200 counters while one `REPEATABLE READ` transaction sits idle:

| Phase (12 s each) | Updates/s | Dead rows | Table size | Read one row |
|---|---:|---:|---:|---:|
| Normal | 3,859 | 10 | 24 kB | 0.27 ms |
| One idle transaction open | 2,758 | 33,367 | 1,480 kB | 1.12 ms |
| Still open | 2,122 | 59,105 | 2,592 kB | **1.61 ms** |
| Transaction closed | 2,611 | 465 | 2,592 kB | 0.53 ms |

Autovacuum was awake the whole time. It could only do its work in the first and last phases. After 24 seconds there were 300 dead versions for each live row, and a lookup by primary key had to step over them. After the transaction ended, cleanup took seconds, but the file kept its size.

Several things can hold back the horizon. All of them belong on a dashboard:

| What | How to find it |
|---|---|
| A long query, or an idle transaction that keeps a snapshot or has written something | `pg_stat_activity`: oldest `backend_xmin`, `backend_xid` or `xact_start` |
| A replication slot that nobody reads | `pg_replication_slots`: `xmin`, `catalog_xmin` |
| A long query on a replica with `hot_standby_feedback = on` | `pg_stat_replication.backend_xmin` |
| A forgotten two-phase transaction | `pg_prepared_xacts` |

```sql
SELECT pid, state, now() - xact_start AS open_for,
       age(backend_xmin) AS xids_held, left(query, 60) AS last_query
FROM pg_stat_activity
WHERE backend_xmin IS NOT NULL OR state LIKE 'idle in transaction%'
ORDER BY xact_start LIMIT 10;
```

In your own code, the usual cause is a transaction that has written something and then does something slow: an HTTP call, a message sent to a queue, or a loop that waits for a user. **Never wait for anything outside the database while a transaction is open.** As a safety net, set `idle_in_transaction_session_timeout` for application roles, for example to 30 seconds. PostgreSQL then ends such sessions by itself.

## When autovacuum falls behind

**[Implementation detail — PostgreSQL 18]** Autovacuum visits a table when its number of dead rows [exceeds](https://www.postgresql.org/docs/18/routine-vacuuming.html)

```text
min(100,000,000,  50 + 0.2 × number of rows)
```

For a table of 1,000 rows, that is 250 dead rows. For one with 200 million rows, it is 40 million. By then the cleanup takes a long time, and the garbage builds up in every index as well. So set a lower factor for large, busy tables:

```sql
ALTER TABLE orders SET (autovacuum_vacuum_scale_factor = 0.01);
```

Autovacuum also slows itself down on purpose, so that it does not disturb queries. With three workers by default, a few huge tables can occupy all of them while a small busy table waits. "Autovacuum is behind" means that garbage is created faster than it is removed. Then **do not turn it off or make it gentler**, although that is what people do when they see it using the disk. Let it run more often, and give it more I/O budget.

If dead rows do not go down even though autovacuum keeps running, tuning does not help. Something is holding the horizon.

## Running out of transaction IDs

Transaction IDs have 32 bits, so there are about 4 billion, and they are reused in a circle. At any time, about 2 billion count as past and 2 billion as future. A row whose `xmin` became more than 2 billion transactions old would suddenly appear to be from the future, and it would vanish.

To prevent that, `VACUUM` **freezes** old rows: it marks them as visible to everyone, whatever the ID says. The age of a table is the distance to its oldest row that is not frozen:

```text
table_age_after_1000_transactions = 1002
table_age_after_freeze            = 0
```

**[Implementation detail — PostgreSQL 18]** The defences come in stages. At an age of 200 million, autovacuum processes the table even if autovacuum is disabled. At 1.6 billion, it drops all politeness and runs at full speed. When 40 million IDs are left, warnings appear in the log. When 3 million are left, PostgreSQL refuses every transaction that would write.

How long does that take? At 5,000 writing transactions per second, 200 million pass in 11 hours, and 2 billion in under 5 days. So a busy database that cannot freeze for a week, for example because of an abandoned replication slot, stops accepting writes. Watch the age and alert long before that:

```sql
SELECT datname, age(datfrozenxid) FROM pg_database ORDER BY 2 DESC;
```

## What breaks this design?

- **Mixing long reports with a busy workload.** An hour-long report on the primary holds the horizon for an hour, for every table. Run it on a replica, and know that [this moves the conflict](./09-replication-and-failover.md) without removing it.
- **Queues in tables.** Rows live for a second and die. Everything depends on quick cleanup, so a queue table is the first victim of a long transaction.
- **At 10× the update rate**, the same idle transaction does the damage in a tenth of the time. The acceptable length of a transaction shrinks as traffic grows.
- **Frequent large rollbacks and failed inserts** also create dead rows. `INSERT` with a duplicate key writes the row first and then finds the conflict. `ON CONFLICT DO NOTHING` checks first.

## Experiment

```bash
cd projects/labs/08-databases
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/05-mvcc.sql
cd .. && go run ./08-databases/bloatlab      # 50 seconds
```

Numbers: PostgreSQL 18.7 in Docker, Go 1.26.6, Ryzen 7 5800U, WDC SN530. In `bloatlab`, change `pgx.RepeatableRead` to `pgx.ReadCommitted`, predict the result, and run it again. The difference is explained in the [next chapter](./06-isolation-levels.md).

## Source expedition

Open [`heapam_visibility.c`](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/access/heap/heapam_visibility.c) and read `HeapTupleSatisfiesMVCC`, ignoring the branches marked "pre-9.0". Answer these:

1. Where exactly is a row of an uncommitted transaction rejected?
2. How does a transaction see its own uncommitted changes? Which field stops an `INSERT ... SELECT` from reading the rows that it has just inserted?
3. The comment at the top says that the order of two checks is essential: "is it in progress?" must come before "did it commit?". Describe what goes wrong the other way around.

## Exercises

1. **Debugging.** `n_dead_tup` stays at 80 million although autovacuum finishes a run every few minutes. Write the three queries you would run, in order.
2. **Estimation.** Your database runs 2,000 writing transactions per second. How long after freezing stops working do you reach 200 million, and 2 billion? Where do you put the alert?
3. **Implementation.** Write a Go test helper that fails if a transaction stays open longer than 100 ms. Use it to find a transaction in one of your services with a network call inside.
4. **Design.** A nightly job deletes 50 million old rows from a table with 200 million. Compare one large `DELETE`, batches of 10,000, and [partitioning](./12-partitioning-and-sharding.md). Consider locks, WAL, bloat and replicas.

## Common misconceptions

- **"VACUUM gives disk space back."** It makes the space reusable for the same table.
- **"A read-only transaction is harmless."** Its snapshot keeps every version that dies after it, in the whole database.
- **"`READ COMMITTED` cannot hold back `VACUUM`."** Between statements it holds no snapshot, so an *idle* one is mostly harmless. A single long query is not. And if the transaction has written something, its own `xid` holds back the horizon until it ends.
- **"Autovacuum is slowing us down, so we turned it off."** The garbage still accumulates, and the wraparound protection starts anyway, at the worst time.

## Interview perspective

"How does PostgreSQL let readers and writers work at the same time, and what does it cost?" A good answer explains versions and snapshots. A strong answer describes the cost: garbage, `VACUUM`, and the horizon that a single forgotten transaction can hold for everybody. A common follow-up is "a table with 1,000 rows is 5 GB, so what happened?"

## Solution to the prediction

**115 MB, and still 115 MB after `VACUUM`.** The deletion only marks rows. `VACUUM` makes half the file reusable but does not shrink it.

**The analyst's transaction** has a snapshot, and PostgreSQL has to assume that it may read any table with it. So no version that died after the snapshot was taken can be removed, anywhere.

## Summary

Every write creates a version, and a snapshot decides which versions you see. `VACUUM` removes versions that nobody can see any more, and the oldest snapshot in the database decides what that means. Keep transactions short, alert on the oldest one, let autovacuum run often on busy tables, and watch the age of transaction IDs.

## Further reading

- [Routine Vacuuming](https://www.postgresql.org/docs/18/routine-vacuuming.html) — PostgreSQL 18 (type: documentation). The most useful chapter of the manual for operating a database.
- [An Empirical Evaluation of In-Memory Multi-Version Concurrency Control](https://www.vldb.org/pvldb/vol10/p781-Wu.pdf) — Wu et al., VLDB 2017 (type: paper). Compares the design choices: where versions are stored and who cleans them up.
- [Transaction ID Wraparound in Postgres](https://blog.sentry.io/transaction-id-wraparound-in-postgres/) — Sentry (type: postmortem). How a real service stopped accepting writes, and how long the recovery took.
