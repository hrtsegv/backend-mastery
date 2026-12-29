---
title: "A rule in the schema holds when the code has a bug"
sidebar_label: Schema design
description: "Model data from its rules and access patterns: random versus time-ordered keys measured, constraints that hold under concurrency, normalization, JSONB costs, and states that cannot be represented."
---

# A rule in the schema holds when the code has a bug

A booking service checks that a room is free before it inserts a booking. There are tests, and the check is correct. After a year, 40 rooms have been booked twice. Some came from two requests at the same moment. Some came from an import script that did not contain the check. A few came from a support tool that another team wrote.

Code protects a rule in one place and at one moment. The database sees every write from everyone. **A rule in the schema is the only one that nobody can forget.** This chapter is about deciding what to put there, and about a few choices that are cheap on the first day and expensive later.

:::tip[Predict first]
A table already holds 5 million rows. You insert 500,000 more, once with sequential `bigint` keys and once with random UUIDs. By what factor do the time and the WAL volume differ? And if you increment a counter that sits inside a 4 KB JSON document, how much goes to the log, compared with a counter in its own column?
:::

## Start with the questions

Before you draw tables, write down two lists:

1. **Rules** that must always hold. "An order has at least one item." "A customer has at most one active subscription." "Balances are never negative."
2. **Access patterns.** Which questions will be asked, how often, and how fast must the answer be? "The ten latest orders of a customer: 500 per second, 10 ms." "Sales per region: once a day, minutes are fine."

The rules shape the tables. The access patterns shape the indexes and, sometimes, deliberate copies. Starting with the tables means that you discover both lists in production.

**Normalization** serves the first list. The idea is to store each fact once. If a customer's address is copied into every order, a change has to reach all copies, and one day it will not. So begin normalized.

**Denormalization** serves the second list. You store a copy, because joining or summing at read time is too slow. It is a cache, with all the duties of one: who updates it, and what happens when that fails? Update the copy in the *same transaction* as the original where you can.

Not every copy is denormalization. The price on an order line is the price *at that time*, which is a fact of its own. If you replace it with a reference to the product, last year's invoices will change with today's prices.

## Choosing a key

The usual candidates are a sequential `bigint` and a UUID. **[Implementation detail — PostgreSQL 18]** There are two kinds of UUID: `gen_random_uuid()` makes version 4, which is random, and `uuidv7()`, new in version 18, begins with a timestamp, so that later values are larger.

The lab inserts 500,000 rows into a table with 5 million:

| Key | Time | Index size | Leaf fill | WAL |
|---|---:|---:|---:|---:|
| `bigint`, sequential | 1.4 s | 118 MB | 90% | 81 MB |
| UUID v7 | 3.0 s | 165 MB | 90% | 90 MB |
| UUID v4 | **7.1 s** | 189 MB | 79% | **241 MB** |

A B-tree is sorted. Increasing keys always go to the last page, which is in memory. Random keys go everywhere: nearly every insert changes a different page, each of them is [logged in full](./08-wal-and-recovery.md) after a checkpoint, and pages split in the middle and stay partly empty. That is the threefold WAL. (Sizes and WAL are the same in every run. The time for v4 depends on what the disk is doing: two later runs took 4.0 s and 5.5 s.) The gap widens once the index no longer fits in the cache, because then each insert also has to *read* a page.

Reads feel it too. The latest rows are what people usually look at. With ordered keys, their index entries are on a few neighboring pages, and with random keys on thousands.

| | `bigint` | UUID v7 | UUID v4 |
|---|---|---|---|
| Size | 8 B | 16 B | 16 B |
| Can be created without the database | No | Yes | Yes |
| Reveals | How many rows there are | When the row was created | Nothing |

**[Common practice]** Use `bigint` for tables inside one database. Use UUID v7 when clients or several systems create keys. Use v4 where the creation time must not be visible, such as in public links. Never use `int` for a key that grows. It ends at 2.1 billion, and changing the type later [rewrites the table](./13-operations.md). [Module 20](../20-system-design/04-unique-ids.md) compares eight ways to make a key when many machines do it at the same time.

The key is also copied into every foreign key and every index on those. Eight additional bytes on a parent with ten children per row are 88 bytes and not 8.

## Constraints that work under concurrency

[Chapter 6](./06-isolation-levels.md) showed why check-then-insert fails: another transaction can do the same at the same moment. Constraints do not have this problem. They are checked against *all* transactions, including uncommitted ones, by waiting if necessary. They hold at every isolation level.

**At most one active subscription per customer.** A plain `UNIQUE` would also forbid several cancelled ones. A partial unique index says exactly what is meant:

```sql
CREATE UNIQUE INDEX one_active ON subscriptions (customer) WHERE state = 'active';
```
```text
ERROR:  duplicate key value violates unique constraint "one_active"
```

**No double booking.** An *exclusion constraint* generalizes uniqueness from "equal" to any comparison. Here two rows may not have the same room and overlapping times:

```sql
CREATE TABLE bookings (
  room   int,
  during tstzrange,
  EXCLUDE USING gist (room WITH =, during WITH &&)   -- needs the btree_gist extension
);
```
```text
ERROR:  conflicting key value violates exclusion constraint
        "bookings_room_during_excl"
DETAIL:  Key (room, during)
           =(1, ["2026-03-01 10:30:00+00","2026-03-01 11:30:00+00"))
         conflicts with existing key (room, during)
           =(1, ["2026-03-01 10:00:00+00","2026-03-01 11:00:00+00")).
```

A booking from 11:00 to 12:00 is accepted, because the ranges are half-open: `[10:00, 11:00)` contains 10:00 but not 11:00. This is the opening story, solved in one line, for the service, the import script and the support tool. PostgreSQL 18 can also write it as a key: `PRIMARY KEY (room, during WITHOUT OVERLAPS)`. This fits if people book *this* room. A hotel usually sells *a* room, and then [counting is better](../20-system-design/19-booking.md).

**Values that make sense.** `CHECK (amount > 0)`, `CHECK (ends_at > starts_at)`, `NOT NULL`. They cost almost nothing per row. An invalid value is rejected where it is created, instead of failing three services later.

**References that exist.** A foreign key makes sure that no order belongs to a customer who does not exist. It costs a lookup and a [row lock](./07-locking.md) per insert. Remember to create an index on the referencing column.

Your code still has to handle the error. Translate `23505` (unique) and `23P01` (exclusion) into a sensible answer, such as HTTP 409. The check in the application is still useful, as a friendly message. The constraint is what guarantees the rule.

## Leave no room for impossible states

Consider a payment with the columns `status`, `paid_at`, `failure_reason` and `refunded_at`. The table allows a payment that has failed, was paid and has been refunded without a date. Every reader has to be prepared for that.

Say which combinations exist:

```sql
CREATE TABLE payments (
  id             bigint PRIMARY KEY,
  status         text NOT NULL CHECK (status IN ('pending', 'paid', 'failed')),
  paid_at        timestamptz,
  failure_reason text,
  CHECK ((status = 'paid')   = (paid_at IS NOT NULL)),
  CHECK ((status = 'failed') = (failure_reason IS NOT NULL))
);
```

Now a paid payment always has a date, and only a paid one does. This is the same principle as in Go, where you would design types so that invalid values cannot be built.

Avoid the enum type for a list that changes often. You can add a value, but PostgreSQL cannot remove one. A `CHECK` or a small lookup table is easier to change.

## JSONB: flexible, with a bill

A `jsonb` column holds any document. It is a good choice for data whose shape you do not control: payloads from other systems, settings, attributes that differ for each product. It has an operator for almost everything, and a [GIN index](./03-indexes-in-practice.md) makes it searchable.

The price shows when you write. A `jsonb` value is one value. Changing a key replaces the whole document. The lab increments a counter 2,000 times, with a document of about 4 KB in each row:

| Where the counter is | WAL per update |
|---|---:|
| Its own `int` column, next to the document | 214 B |
| A key inside the document | **9,478 B** |

That is 44 times as much. The document in the first case has been [moved out of the row](./02-physical-layout.md) and is not touched when another column changes. In the second case it has to be read, changed, compressed again and written.

There are other costs:

- **No types and no constraints** inside, unless you write `CHECK` expressions. A misspelled key is not an error.
- **[No statistics](./04-the-planner.md)** about the values inside. The planner guesses.
- **Key names are repeated** in every row.

A good rule: **what you filter by, join on, or update on its own should be a column.** The rest may live in the document. You can start with JSONB and extract a column later, for example with a generated column.

## A few defaults worth having

- Use `timestamptz` for points in time. `timestamp` without a zone does not say *which* 10 o'clock it means.
- Use `numeric`, or an integer number of cents, for money. Floating-point numbers cannot represent 0.10 exactly.
- Use `text` with a `CHECK` on the length instead of `varchar(n)`. Both are stored the same way, and the check is easier to change.
- Think twice about "soft delete" with a `deleted_at` column. Every query needs the condition, unique constraints need to become partial, and foreign keys no longer mean that the row is really there. A separate history table is often simpler.

## What breaks this design?

- **Rules across shards.** Unique and foreign keys work within one database. After [sharding](./12-partitioning-and-sharding.md), a rule that covers several shards is back in your code. Choose the shard key so that the important ones stay local.
- **Constraints on existing tables.** Adding one checks all rows while holding a lock. `NOT VALID` followed by `VALIDATE` [avoids that](./13-operations.md).
- **Denormalized counters under load.** `orders_count` in the customer row turns independent inserts into a [queue for one row](./07-locking.md).
- **At 100× the rows**, the choice of the key dominates. Moving from random to ordered keys then means rewriting every table that refers to them.

## Experiment

```bash
cd projects/labs/08-databases
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/11-schema.sql     # about a minute
```

PostgreSQL 18.7 in Docker with 128 MB of `shared_buffers`, Ryzen 7 5800U, WDC SN530. The errors in part 2 are intended.

## Exercises

1. **Design.** Model a parking garage: numbered spaces, reservations for time ranges, and vehicles that can be in only one space at a time. Express every rule that you can as a constraint. Which ones remain?
2. **Debugging.** Users can register twice with the same address, `Ada@example.com` and `ada@example.com`, although `email` is unique. Give two fixes, and explain how to introduce one when duplicates already exist.
3. **Estimation.** A table with 1 billion rows has a v4 UUID key and three child tables with five rows per parent each. Estimate the bytes for keys in tables and indexes, and compare with `bigint`.
4. **Implementation.** Write a Go test in which 50 goroutines try to book the same room for overlapping times. Run it against check-then-insert, and then against the exclusion constraint.

## Common misconceptions

- **"We validate that in the service, so the database does not have to."** This is true until there is a second service, a script or a race.
- **"Constraints are slow."** A `CHECK` costs nanoseconds. A wrong row costs days.
- **"UUIDs are bad for performance."** Random ones are. Ordered ones cost some space.
- **"JSONB means that I need no schema."** You still have one. It is spread over all the code that reads the documents.

## Interview perspective

"Design the schema for a booking system" is a test of order. Weak answers start with tables. Strong answers ask for the rules and the queries first, then show which rules the schema enforces and which it cannot. "How do you prevent double booking?" separates candidates quickly. "I check first" is wrong, "serializable" is right, and an exclusion constraint is right and simpler.

## Solution to the prediction

**Three to five times slower, and three times the WAL**: 7.1 s against 1.4 s in the run above, and 241 MB against 81 MB, on an index that still fit in memory for the most part.

**The counter inside the document** writes 9,478 bytes per increment instead of 214.

## Summary

Collect rules and access patterns before tables. Store each fact once, and treat each copy as a cache. Prefer keys that grow, and avoid random ones unless you need to hide something. Put the rules into constraints, which hold for every writer and at every isolation level. Use JSONB for shapes that you do not control, and use columns for what you filter or update.

## Further reading

- [Constraints](https://www.postgresql.org/docs/18/ddl-constraints.html) and [Range Types](https://www.postgresql.org/docs/18/rangetypes.html) — PostgreSQL 18 (type: documentation). What the database can enforce for you is more than most people use.
- [RFC 9562](https://www.rfc-editor.org/rfc/rfc9562) — IETF (type: standard). UUID versions. Section 6.2 covers order within one millisecond.
- [Don't Do This](https://wiki.postgresql.org/wiki/Don%27t_Do_This) — PostgreSQL wiki (type: list). Short explanations of types and features to avoid.
