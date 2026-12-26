---
title: "867 orders that nobody ever heard of"
sidebar_label: Outbox and CDC
description: "Changing the database and publishing an event are two steps, and a crash fits between them. An outbox solves that, but reading it is harder than it looks: five ways to read, one that loses events, two that change the order, and what a forgotten reader costs the database."
---

# 867 orders that nobody ever heard of

*This story is constructed. The number is measured below.*

An order service writes the order into its database and then publishes an event. One day, the broker doesn't answer for a minute. The orders are in the database, the events don't exist, and the warehouse knows nothing.

The team does it properly now. The event goes into a table `outbox`, in the same transaction as the order. A small program reads the table and publishes what is new. It remembers the highest ID that it has seen:

```sql
SELECT * FROM outbox WHERE id > $last ORDER BY id;
```

All tests are green. In production, one event out of 25 is missing. The rows are in the table, they have an ID, they're committed. The program has just never seen them.

:::tip[Predict first]
How can the query above skip a row, although every row has a higher ID than the previous one and nothing is ever deleted? Second question: somebody suggests four instances of the reader with `FOR UPDATE SKIP LOCKED`. Nothing gets lost then. What else goes wrong?
:::

## Two systems, one crash

Without an outbox there are two orders of the steps, and both are wrong:

| | Crash between the steps |
|---|---|
| Commit first, then publish | the order exists, **no event** |
| Publish first, then commit | an event for an order that **doesn't exist** |

`defer`, `recover` or a retry don't help, because after a crash there's nobody left who could retry. This is called the **dual write** problem. It appears wherever a program changes two systems: database and broker, database and cache, database and search index.

[Module 13](../13-consensus-and-coordination/12-exactly-once-effects.md#outside-the-crash-between-two-steps) has gone through every moment of a crash. The result: write the *intention* into the same database, in the same transaction, and carry it out afterwards. The rest of this chapter is about this "afterwards".

```sql
BEGIN;
UPDATE orders SET status = 'paid', version = version + 1 WHERE id = 4711;
INSERT INTO outbox (order_id, version, type, payload)
VALUES (4711, 7, 'order.paid', '…');
COMMIT;
```

## The gap

`outboxlab` shows in PostgreSQL what happens in the story:

```text
A has inserted id 1, B id 2. B has committed:     WHERE id > 0 returns [2]
Now A has committed too:                          WHERE id > 2 returns []
rows in the table: 2
```

The numbers are given out when the row is **inserted**. The rows become visible when the transaction **commits**. These are two different orders. **[Guaranteed]** A sequence never waits for a transaction and never takes a number back ([documentation](https://www.postgresql.org/docs/18/functions-sequence.html)). So there are gaps, and nobody can tell whether a gap is a transaction that is still running, or one that was rolled back.

A timestamp instead of an ID has the same problem, and clocks on top of it.

It hardly shows in a test, because there's only one client. With 16 clients for six seconds:

| The reader ... | Events | Missing | Wrong order | p50 | p99 |
|---|---:|---:|---:|---:|---:|
| remembers the highest ID | 21,046 | **867** | 0 | 3.7 ms | 7.8 ms |
| deletes what it has read, 1 worker | 20,935 | 0 | 0 | 5.5 ms | 26.5 ms |
| deletes what it has read, 4 workers, `SKIP LOCKED` | 20,362 | 0 | **104** | 4.3 ms | 25.2 ms |
| reads only below the oldest open transaction | 20,589 | 0 | **37** | 19.1 ms | 48.3 ms |
| reads the database's log (logical decoding) | 19,914 | 0 | 0 | 1.2 ms | 21.2 ms |

(The clients open transactions that change one or two orders. 2% of them take up to 40 ms longer. "Wrong order" counts events that arrive after a later event of the same order. PostgreSQL 18.7, reader every 5 ms, the times include the wait for the commit.)

Go through it line by line.

### Deleting instead of remembering

The second line doesn't remember a position. It asks "what is there?", publishes it, and deletes it. A row that becomes visible late is just there next time. That's the simplest correct solution. For most services it's enough.

```sql
BEGIN;
SELECT … FROM outbox ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED;
-- publish, wait for the broker's confirmation
DELETE FROM outbox WHERE id = ANY($1);
COMMIT;
```

If the reader crashes before the commit, the rows are still there, and the events are sent a second time. That's "at least once", as always. The receiver needs the ID.

Is the order right? For events of the *same order*, yes. The `UPDATE` of the order holds a lock on its row until the commit. So the second transaction can only write its event when the first one is visible. For this, the change and the event must be in the same transaction *and* touch the same row. An event without such a row has no defined order.

**The costs** are in the table itself: every event is an insert and a delete. PostgreSQL must clean up the dead rows ([Module 8](../08-databases/05-mvcc.md)). If the cleanup falls behind, for example because of one long transaction, the reader wades through dead rows and gets slower and slower.

### Several readers

`SKIP LOCKED` lets four workers read at the same time, and none gets the row of another. It's faster, and the order is lost: worker 1 gets version 6 of an order, worker 2 version 7, and worker 2 is faster.

If one reader isn't enough, divide *by key*: worker *i* takes the rows with `hash(order_id) % 4 = i`. Each order then has exactly one worker. In most cases one reader with larger batches is enough, though: it's the broker that takes the time, not the query.

And several *instances* for availability? One works, the others wait. An advisory lock is enough for this ([Module 8](../08-databases/07-locking.md#advisory-locks)).

### Below the oldest open transaction

If you want to keep the rows and only remember a position, you need a limit below which nothing can appear any more. PostgreSQL knows it: the number of the oldest transaction that is still running.

```sql
SELECT … FROM outbox
WHERE (tx, id) > ($1, $2)
  AND tx < pg_snapshot_xmin(pg_current_snapshot())
ORDER BY tx, id;
```

`tx` is a column with `DEFAULT pg_current_xact_id()`. This trick is recommended often, and it really loses nothing. But it has two weaknesses:

- **37 events in the wrong order.** Transactions get their number when they *begin* to write, not when they lock a certain row. Transaction 100 changes order A, then transaction 101 changes order B and commits, and then 100 changes B as well. Its event for B is the *later* one, and has the *smaller* transaction number. No sorting by `tx` can repair that.
- **One open transaction stops everything.** Somebody has written something in a console and gone to lunch. For the reader, time stands still. This applies to *any* writing transaction in the server, not only to those with orders.

If your receivers check a version, the first weakness doesn't matter. Otherwise it does.

### Reading the log

The database already has a list of all changes in the right order: its write-ahead log ([Module 7](../07-storage-engines/03-write-ahead-log.md)). **Logical decoding** translates it back into rows. **[Guaranteed]** Transactions come [in the order of their commits](https://www.postgresql.org/docs/18/logicaldecoding-output-plugin.html), and only those that were committed.

This is **change data capture**, CDC. In the experiment it's the fastest and correct in both columns. Nobody asks every 5 ms whether there is something new, and nobody needs an index on the outbox.

The position is kept by the database, in a **replication slot**. The reader regularly reports how far it has got. After a crash, it gets everything again since the last report. The documentation says explicitly that a slot can [send changes again after a crash](https://www.postgresql.org/docs/18/logicaldecoding-explanation.html) and that the clients must be able to deal with it. So here too: at least once.

You can delete the row in the outbox right away, even in the same transaction. The insert is in the log anyway. Or do entirely without the table: `pg_logical_emit_message(true, 'outbox', '…')` writes a message only into the log, as a part of the transaction.

## The bill for the slot

The database must not throw away any log that the reader hasn't confirmed. If the reader is switched off, the log grows. Part 3 of the experiment writes into a *completely different* table in the meantime:

| | Kept for the reader |
|---|---:|
| At the start | 17 kB |
| 200,000 rows in another table, and a checkpoint | 209 MB |
| 400,000 rows | 417 MB |
| 600,000 rows | **625 MB** |

The reader is only interested in the outbox, but the log contains everything. At 10 MB of log per second, that's 864 GB a day. **Then the disk is full, and the database stops**: the harmless little program that publishes events has switched off the shop.

There are three measures, and you need all of them:

1. **An alarm** on the size: `pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)`.
2. **A limit**: `max_slot_wal_keep_size`. **[Implementation detail]** The default in PostgreSQL 18 is −1, no limit. With a limit, the slot becomes *invalid* if the reader is too far behind, and events are lost. That's a decision: rather lose events than the database? Usually yes, but then you need a plan for how to get them back. New in version 18 is `idle_replication_slot_timeout`, which does the same after a certain time.
3. **Delete slots that nobody uses any more.** Most of them come from tests.

There is a second trap in the other direction: the outbox is quiet, but the rest of the database writes a lot. The reader has nothing to confirm, because nothing arrives for it. So it must confirm progress even without events. Debezium has a [setting for heartbeats](https://debezium.io/documentation/reference/stable/connectors/postgresql.html) for this.

## CDC on the tables themselves?

If the log contains every change anyway, why an outbox at all? Tools such as Debezium can turn *every* table into a stream: each `INSERT`, `UPDATE` and `DELETE` becomes an event with the old and new values.

| | Outbox | CDC of the tables |
|---|---|---|
| Content | what the team has decided to say | what is in the columns |
| Meaning | "order was paid" | "column `status` changed from 2 to 3" |
| Change in the program | needed | none |
| Schema | a contract ([Chapter 12](./12-schema-evolution.md)) | every migration changes it |
| Several tables at once | one event | several events that belong together, but in different topics |
| Suits | communication between services | search index, cache, data warehouse, moving to another database |

The rule: **CDC on tables within your own responsibility, an outbox to the outside.** Whoever publishes tables makes their internal structure public, and never gets rid of it again.

Four details for tables, all of which have caused trouble:

- **The beginning.** The log only goes back a few hours. First comes a complete copy, then the log from exactly this point. Debezium does this, and it takes hours for a large table.
- **Old values.** With `UPDATE` and `DELETE`, PostgreSQL by default only sends the key of the old row. If you need everything, `REPLICA IDENTITY FULL`, and more log.
- **Changes to the schema** aren't in the stream. **[Guaranteed]** `ALTER TABLE` [isn't replicated](https://www.postgresql.org/docs/18/logical-replication-restrictions.html).
- **A failover.** The slot belongs to one server. Since version 17, PostgreSQL can copy it to the standby, if you switch it on. If you don't, it's gone after the failover, and everything in between is missing.

## On the other side: the inbox

The receiver gets events at least once and has the same problem the other way round: change its own database, *and* confirm the event. The solution is the mirror image:

```sql
BEGIN;
INSERT INTO inbox (event_id) VALUES ($1)
ON CONFLICT DO NOTHING;                      -- 0 rows: already done
UPDATE stock SET reserved = reserved + 1 WHERE sku = $2;
COMMIT;
-- only now confirm it to the broker
```

If you have a version per object, you don't need the table: `UPDATE … SET version = 7 WHERE id = $1 AND version = 6`. It recognizes repetitions, and gaps too.

Outbox, broker, inbox: with these three, every order leads to exactly one reservation. Not because anything was delivered exactly once, but because nothing gets lost and nothing counts twice.

## What breaks this design?

- **The reader is down, and nobody notices.** The orders go on, nothing fails. The most important metric is the **age of the oldest row** in the outbox.
- **The payload is created when reading.** The reader joins the outbox with the table `orders` and sends the *present* state. If an order has been changed twice, the same state is sent twice, and one step is missing. Write the content when the event happens.
- **Published without a key.** The reader has the right order, sends without a partition key, and the broker distributes it. All the work was for nothing ([Chapter 6](./06-consumers.md)).
- **The producer sends several requests at once** without idempotence, and they overtake each other ([Chapter 5](./05-producers-and-transactions.md)).
- **An event that is too large for the broker.** It fails forever, and all those behind it wait ([Chapter 8](./08-retries-and-dead-letters.md)).
- **An import of 5 million rows** creates 5 million events in one transaction. The reader gets all of them at the moment of the commit.

## Experiment

```bash
cd projects/labs/14-messaging && docker compose up -d --wait postgres && cd ..
go run ./14-messaging/outboxlab      # 45 seconds
```

Then try to repair the first reader: it remembers the highest ID, but always starts again 1,000 IDs earlier and ignores what it knows. Which number does "missing" have now? For which transaction does it still go wrong? And how do you find out how large the distance must be?

## Exercises

1. **By hand.** Transactions A, B and C get the IDs 1, 2, 3 and commit in the order C, A. B is rolled back. The reader asks after every commit. What does it see with "remembers the highest ID", what with "deletes"?
2. **Code review.** `tx.Commit(); go publisher.Publish(event)`. The author says: "The publisher retries ten times." In which situations is the event still missing? List three.
3. **Design.** 3,000 orders per second, events within a second, the order per customer must be right. One reader with deletion, or logical decoding? What do you measure before you decide?
4. **Production.** Look for slots: `SELECT slot_name, active, pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)) FROM pg_replication_slots`. Does each one have an owner? What happens in your system when this number reaches the free space of the disk?

## Common misconceptions

- **"IDs are ascending, so I can continue at the last one."** They're *given out* in ascending order. They become visible in a different one.
- **"The outbox gives exactly-once."** It gives at least once, and nothing gets lost. Repetitions are recognized by the receiver.
- **"CDC is just a better outbox."** It's a better way to *read*. What you publish is a different question.
- **"A replication slot costs nothing."** As long as somebody reads.

## Interview perspective

"How do you update the database and publish an event?" Most candidates know the outbox. The follow-up question is "and how do you read it?". If you say that `id > last` skips rows, and why, you stand out. Then give a clear recommendation: one reader that deletes, for moderate load, and logical decoding for more, with an alarm on the slot. Say on your own initiative that the receiver still needs the ID. Whoever only draws the table has solved half of the problem.

## Solution to the prediction

Two transactions run at the same time. The first gets ID 1, the second ID 2, and the second commits first. The reader sees 2 and remembers it. When 1 becomes visible, the reader is already past it. In the experiment, this hit 867 of 21,046 events, about 4%.

The order. Two workers have two events of the same order in their hands at the same time, and the later one can be published first. In the experiment, this happened to 104 events.

## Summary

Changing the database and publishing an event are two steps, and a crash fits between them. An outbox makes one step of it: the event is a row in the same transaction. When reading, IDs mislead, because they are given out at the insert and rows become visible at the commit. A reader that remembers the highest ID loses events. One that publishes and deletes is correct and simple. Several at once lose the order. A limit at the oldest open transaction loses nothing, but doesn't keep the order per object either. Logical decoding delivers everything in the order of the commits, and quickly. In exchange, a slot whose reader is missing keeps the log until the disk is full. The receiver does the same in mirror image: ID and effect in one transaction.

## Further reading

- [Logical decoding concepts](https://www.postgresql.org/docs/18/logicaldecoding-explanation.html) — PostgreSQL (type: documentation). Slots, what they promise and what they cost. Read the warnings.
- [Pattern: Transactional outbox](https://microservices.io/patterns/data/transactional-outbox.html) — Chris Richardson (type: pattern description). The pattern in short form, with its relatives.
- [Outbox Event Router](https://debezium.io/documentation/reference/stable/transformations/outbox-event-router.html) — Debezium (type: documentation). A finished implementation. Look at which column becomes the key.
