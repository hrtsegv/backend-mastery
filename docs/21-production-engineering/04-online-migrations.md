---
title: "A perfect migration, and three wrong orders"
sidebar_label: Online migrations
description: "Seven ways to move a column while a shop stays open. Two of them stop the customers, three leave wrong rows behind without any error, and one of those is the recipe that everybody uses. The complete plan in eight steps, with the way back for each one."
---

# A perfect migration, and three wrong orders

*This story is constructed. The effect is measured below, and I found it by accident.*

The column `amount` is too small and has a bad name. It should become `amount_cents`, as a `bigint`. The team does everything right. The new version writes both columns. It's rolled out to all instances. Only then does a job fill in the old rows, in small pieces, with the condition that everybody uses: `WHERE amount_cents IS NULL`.

No lock, no failed request, no error in the log. The next release reads the new column.

Three weeks later, the accountants ask about an order. It says €59.24, and the customer paid €68.54. They find two more. **Three orders out of 800,000, and nobody can say what happened.**

:::tip[Predict first]
(a) Which rows did the job miss? Think of what happened to them *during the rollout*. (b) A colleague doesn't fill in the rows in SQL. Their program reads 5,000 rows, calculates, and writes them back, because the conversion is complicated. How many of 800,000 rows are wrong afterwards, with 450 changes per second? (c) The complete plan has eight steps. How many of them can you take back?
:::

[Module 8](../08-databases/13-operations.md#changing-a-table-in-use) showed which statement takes which lock, and how to split up the expensive ones. This chapter adds what happens around them: two versions of your program, customers who change rows while you convert them, and the end, when something is deleted.

## Seven ways

`miglab` runs a shop on a real PostgreSQL 18.7: 800,000 orders and 1,000 requests per second, with ten instances that get the new version one after the other. Whoever waits longer than a second sees an error.

| Way | Failed | p99 | Takes | Wrong rows |
|---|---:|---:|---:|---:|
| Change the type of the column | **497** | 1 s | 1.5 s | – |
| New column, everything in one `UPDATE` | **164** | 1 s | 7.0 s | 0 |
| In pieces, *while* the rollout is running | 0 | 33 ms | 6.3 s | **11** |
| After it: a program reads and writes back | 0 | 22 ms | 11.6 s | **127** |
| After it: in pieces, if `IS NULL` | 0 | 28 ms | 8.8 s | **3** |
| After it: in pieces, if it *differs* | 0 | 27 ms | 8.8 s | 0 |
| A trigger first, then in pieces | 0 | 32 ms | 7.0 s | 0 |

The first two hurt at once, and that's an advantage: you notice. The type change locks the table for one and a half seconds. With 800 million rows, that would be 25 minutes. The single `UPDATE` doesn't lock the table, but every row that it has touched stays locked until the end, and the busy ones are among them.

**The three in the middle are the dangerous ones. Everything's green, and the data is wrong.** And it depends on chance how wrong it is. The table shows one of five runs. Together, the five had 11 to 24 wrong rows in the third line, 111 to 148 in the fourth, and 0 to 3 in the fifth. *Zero* means that a rehearsal can look perfect.

**While the rollout is running,** some old instances are still there. They only know `amount`. If one of them changes a row that has already been converted, the new column keeps the old value.

**The program that reads and writes back** works with values that are a few milliseconds old. A customer changes the order in between, and the program overwrites the new value with the previous one. That's a lost update ([Module 8](../08-databases/06-isolation-levels.md)). If your conversion needs code, write back with a condition: `… WHERE id = $1 AND amount = $2`, with the value that you've read. If no row was hit, read again.

**And the usual recipe?** Here's what happens to one of the three rows:

| | `amount` | `amount_cents` |
|---|---:|---:|
| Before the rollout | 4000 | empty |
| During the rollout, a *new* instance writes both | 5924 | 5924 |
| A second later, an *old* instance changes the order | **6854** | 5924 |
| The rollout is finished. The job asks: is it empty? | 6854 | **5924** |

It isn't empty, so the job skips it. The condition asks whether somebody has *already been here*, and not whether it's *right*. The correct question is just as short:

```sql
UPDATE orders SET amount_cents = amount
WHERE id > $1 AND id <= $1 + 5000
  AND amount_cents IS DISTINCT FROM amount;
```

I didn't know this before I wrote the lab. The first version had `IS NULL`, it reported between one and three wrong rows, and I was looking for the bug in the lab. It's [Chapter 3](./03-compatibility.md) in a new form: for a while, the old version works with rows that the new one has written.

### Your code, or a trigger?

The last two lines are both right. They differ in who keeps the columns equal:

| | The new version writes both | A trigger |
|---|---|---|
| Catches | what goes through the new version | **every** writer: old instances, scripts, people |
| The filling-in can begin | after the *last* old instance is gone | at once |
| The rule is | in your code, with tests | in the database, where nobody looks |
| Costs | a release | a little time for each write |

If only one program writes to the table, take your code. If there are several, or if you can't say for sure, take the trigger, and put the date of its removal into its name.

## The complete plan

These are all the steps, measured in one run. The program doesn't stop for a moment:

| | Step | Takes | The way back |
|---|---|---:|---|
| 1 | `ADD COLUMN amount_cents` | 2 ms | drop it |
| 2 | Release: writes both, **reads the old one** | | the release before |
| 3 | Fill in, in pieces, whatever differs | 6.6 s | stop, and continue later |
| 4 | Compare all rows. Every day, for a week | 77 ms | |
| 5 | Release: **reads the new one**, still writes both | | the release before |
| 6 | `NOT NULL` for the new one (`NOT VALID`, then `VALIDATE`), and not for the old one any more | 2 + 108 + 3 ms | the other way round |
| 7 | Release: only the new one | | the release before |
| 8 | `DROP COLUMN amount` | 2 ms | **none** |

Not one of the requests failed. The p99 was between 2 and 5 ms, and 31 ms in step 3.

Four places in this plan are often forgotten:

- **Step 4 is a step.** Comparing is cheap, and it's the only thing that would have found the three orders. Let it run every day until you delete the old column.
- **Step 5 writes both, although nobody reads the old one any more.** The previous release reads it, though, and you want to be able to go back.
- **Step 6 comes *after* step 5.** It's tempting to set `NOT NULL` right after the filling-in. But the original release doesn't know the new column. From then on, it couldn't create any orders, and your way back would be gone. [Chapter 7](./07-rollbacks.md) tries every way back at every moment. And if the old column stayed mandatory, the first order in step 7 would be refused.
- **Between 7 and 8, there's at least one other release, and a week in which the column has a different name.** `RENAME COLUMN amount TO amount_unused` takes a few milliseconds. Whoever still needs it gets an error, and you can take it back just as fast. After `DROP`, only the backup helps ([Chapter 7](./07-rollbacks.md)).

A plan like this takes two or three weeks, with three releases. Most of that is waiting, and none of it is outage.

### Step 1 can already hurt

`miglab -part star` adds a column while the program runs `SELECT * FROM orders WHERE id = $1`. The result: 24 connections, **24 errors**:

```text
ERROR: cached plan must not change result type (SQLSTATE 0A000)
```

The driver has prepared the query on every connection, and PostgreSQL refuses to give a [prepared query](https://www.postgresql.org/docs/18/sql-prepare.html) a different set of columns. Each connection fails once and then prepares it again. **[Implementation detail, PostgreSQL 18 and pgx 5.13]** With a pool of 20 connections on 40 instances, that's 800 errors because of a harmless column. With named columns, it's none. That's one more reason to never write `SELECT *` in a program.

## How fast may the job be?

In the lab, 800,000 rows took 6.6 seconds. 2 billion would take four and a half hours at the same speed. But the speed isn't what you should aim for. Three things set the pace:

- **Row locks.** Each piece locks its rows until it's finished. With 5,000 rows, that's about 30 ms, and that's the p99 that customers saw. Smaller pieces hurt less and take longer.
- **Replicas.** The job wrote 215 MB of WAL for a table of 61 MB, and every replica has to read all of it. Look at the lag after each piece, and wait if it's growing.
- **Space.** PostgreSQL leaves the old version of each row behind. The table grew from 61 to 128 MB, and it stays that way: the space is reused, but not given back. With 2 billion rows, check the disk *before* you start.

And write down the last ID after each piece. A job that takes five hours will be interrupted.

## What a machine can check

There are good tools that read a migration before it runs. [Squawk](https://squawkhq.com/docs/rules) and [strong_migrations](https://github.com/ankane/strong_migrations) know rules such as: an index without `CONCURRENTLY`, a constraint without `NOT VALID`, a missing `lock_timeout`, a renamed column. Put one of them into your CI. It takes an afternoon.

But they only read the *text*. You can also ask the database itself. `miglab -check` runs a statement on a copy with 200,000 rows, in a transaction, and then looks at which locks it holds and whether the table has a new file on the disk:

```text
ALTER TABLE orders ALTER COLUMN note SET NOT NULL
  lock:       AccessExclusiveLock, blocks reading and writing
  rewritten:  false
  rows read:  200000 of 200000
  time:       17.2ms, so with 100 million rows about 9s
```

This works for every statement, including those that no rule knows. The trick is 40 lines long: `pg_locks`, `pg_relation_filenode`, `pg_stat_xact_user_tables`.

What does neither of them see? What *else* is happening in the database. The payment company GoCardless once added foreign keys to a few new tables. The tables were **empty**, so there was nothing to check, and the statement was fast. But a foreign key also needs a lock on the table that it *points to*, and that was one of the busiest. A long query was just reading it. The migration waited for the query, everybody else waited for the migration, and [the API was down for 15 seconds](https://gocardless.com/blog/zero-downtime-postgres-migrations-the-hard-parts). (Today's PostgreSQL takes a [weaker lock](https://www.postgresql.org/docs/18/sql-altertable.html#SQL-ALTERTABLE-DESC-ADD-TABLE-CONSTRAINT) there. Reads continue, writes still wait.)

So a check has two halves. The machine looks at what the statement does. And for everything that could be in its way, there's `lock_timeout` and trying again, *for every statement, even if the table is empty*. The [queue behind a waiting `ALTER TABLE`](../08-databases/07-locking.md#the-queue) is in Module 8.

## If the data moves to another database

Everything so far had one advantage: both columns are in the same row, and one statement changes both. If you move to a *different* database, that's gone. "We'll simply write to both for a while" is the most common plan, and `miglab -part two` tries it: 64 writers, 200 rows, 40,000 changes, and the new database is 1 to 5 ms away.

No write failed. At the end, **6 to 12 of the 200 rows** were different.

Two customers change the same row at almost the same time. In the old database, the 5 arrives first and then the 7. In the new one, it's the other way round, because the network was faster this time. Now one says 7 and the other 5, and nothing will ever fix it. And that's without a single crash. If a process dies between the two writes, one of them is missing.

That's why writing twice is a trap. There's a better way: **only one database is written to, and the other one follows.** It reads the changes from the first one's log, in their order, and none gets lost ([CDC in Module 14](../14-messaging/10-outbox-and-cdc.md)). Then the plan is the same as above: copy, follow, compare, switch the reads, switch the writes. The moment at which the writes switch over needs a short pause of a few seconds, or a flag that all instances see. And plan the way back beforehand: from that moment on, the *old* database has to follow the new one.

## What breaks this design?

- **The migration runs when the program starts.** 40 instances start at the same time and all want to migrate. One gets the lock, the health check kills it after 30 seconds, and the next one begins from the start. Migrations are a step of their own in the pipeline, before the release.
- **Nobody finishes it.** After step 5, everything works, and the next project begins. Two years later, new colleagues ask which of the two columns is the right one. Step 8 gets a date on the day of step 1.
- **The rule exists twice.** The job converts in SQL and the program in Go, and they round differently. Step 4 finds that.
- **Somebody else reads the column.** A report, a view, the export for the analysts. That's what the week with the other name is for.
- **The backup is from last week.** It doesn't have the new column, and today's program doesn't start with it. A restore test includes the migrations since then.

## Experiment

```bash
cd projects/labs
# 80 seconds, needs Docker
go run ./21-production-engineering/miglab
# 15 seconds
go run ./21-production-engineering/miglab -part plan
# what does this statement lock?
go run ./21-production-engineering/miglab \
  -check "CREATE INDEX ON orders (customer)"
```

1. Set `batch` to 500 and then to 50,000. What happens to the p99, and what to the duration? Which one would you take at night, and which one during the day?
2. In `copyBack`, add the condition `AND o.amount = v.amount`. How many rows are wrong now? What's missing in the end, and how do you find it?
3. Use `-check` for `ALTER TABLE orders ADD COLUMN x uuid DEFAULT gen_random_uuid()`. Predict first. Then plan it so that nobody waits.

## Exercises

1. **Plan.** A table with 2 billion rows gets a mandatory column `region`. For old rows, it's calculated from the postal code, by code in Go. Write down the steps, the order of the releases, the way back for each step, and what's compared.
2. **Calculation.** The same table: pieces of 5,000 rows, 40 ms of work and a pause of 60 ms. How many days? Each row is 180 bytes long. By how much does the table grow, and how much WAL is that if you calculate with the ratio from the lab?
3. **Incident.** The migration "add an index" has been running for 40 minutes, and all writes have been waiting since then. You're on call. What do you look at, what do you do, and what do you check afterwards? What if it had been `CREATE INDEX CONCURRENTLY`?
4. **Decision.** Trigger, or both columns in the code? For (a) a table to which one service writes, (b) a table to which three services and a nightly script write, (c) a table with 20,000 writes per second.

## Common misconceptions

- **"The table is empty, so nothing can happen."** A lock doesn't depend on the number of rows, and a foreign key locks two tables.
- **"No errors, so the migration has worked."** Three of the seven ways had no errors and wrong data. Only a comparison shows it.
- **"We write to both databases, so they're the same."** Only if all writes arrive in the same order, and nobody guarantees that.
- **"We can always go back."** Up to step 7. After that, the old values only exist in the backup.

## Interview perspective

"How do you change the type of a column in a table with a billion rows?" A weak answer names a tool. A strong one goes through the releases: add, write both, wait for the last old instance, fill in, *compare*, read the new one, stop writing the old one, delete. For each step, it says what the way back is. If you want to go beyond that, mention the row that a new instance wrote and an old one changed afterwards, and the condition `IS DISTINCT FROM`. If the question is about two databases, say right away that you wouldn't write twice, and why: the order.

## Solution to the prediction

(a) Those that were **first written by a new instance and then by an old one** during the rollout. They weren't empty any more, but wrong. (b) **127** in the run above. (c) **Seven.** Only the last one is final. But it's always just *one* release back. After step 7, the old column falls behind, and the release from step 2 would show old values.

## Summary

The loud mistakes in a migration are locks, and the quiet ones are wrong rows. During the rollout, old instances change rows that new ones have written, so don't ask whether the new column is empty, but whether it differs. Read and write in one statement, or check whether the value is still the same. Compare every day, keep the old column up to date as long as you want to go back, and rename it before you delete it. And if the data moves to another database, let one follow the other instead of writing twice.

## Further reading

- [Zero-downtime Postgres migrations: the hard parts](https://gocardless.com/blog/zero-downtime-postgres-migrations-the-hard-parts) — GoCardless (type: article). The 15 seconds, with the search for the reason.
- [Online migrations at scale](https://stripe.com/blog/online-migrations) — Stripe (type: article). Hundreds of millions of subscriptions in four phases, and how reads are compared in production.
- [Avoiding downtime in migrations](https://docs.gitlab.com/development/database/avoiding_downtime_in_migrations/) — GitLab (type: guide). The rules of a company whose customers install every release themselves.
- [pgroll](https://github.com/xataio/pgroll) (type: tool). Two versions of a schema at the same time, with views and triggers in both directions. Read the examples even if you don't use it.
