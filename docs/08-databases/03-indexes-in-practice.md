---
title: "The right columns in the wrong order make a slow index"
sidebar_label: Indexes in practice
description: "Design PostgreSQL indexes from queries: column order, partial and covering indexes, GIN and BRIN, index-only scans that depend on VACUUM, skip scan, and what each index costs every write."
---

# The right columns in the wrong order make a slow index

A page shows a customer's latest ten orders. The query filters on `customer_id` and sorts by `created_at`, so a developer creates an index on both columns: `(created_at, customer_id)`. `EXPLAIN` confirms that the index is used. The query still reads 1,684 pages to return ten rows. With the two columns swapped it reads 13.

"Is the index used?" is the wrong question. The right one is: **how many entries and pages does it have to look at for each row it returns?** [Module 07](../07-storage-engines/04-indexing.md) covered how indexes work inside. This chapter is about choosing them.

:::tip[Predict first]
A table has 2 million rows, and 90% of them have `status = 'done'`. There is an index on `status`. Will PostgreSQL use it for `WHERE status = 'done'`? For the 0.5% that are `'pending'`? And if you add five more indexes to a table that has one, how much slower do inserts get: 2×, 5×, or more?
:::

## An index is a sorted list

Picture the index on `(customer_id, created_at)` as a sorted list of pairs:

```text
(4241, 2026-08-03) → row address
(4242, 2026-01-09) → row address    ┐
(4242, 2026-03-17) → row address    │ customer 4242: one block of entries,
(4242, 2026-07-30) → row address    ┘ already sorted by date
(4243, 2026-02-11) → row address
```

To find the latest ten orders of customer 4242, go to the end of that customer's block and walk backward ten steps. Now sort the same pairs by date first. Customer 4242's entries are scattered over the whole list, and the only way to find them is to walk backward through *everybody's* orders until ten of them match.

The lab runs the query against 2 million orders of 50,000 customers, who have 40 orders each on average:

| Index | What happens | Pages | Time |
|---|---|---:|---:|
| `(customer_id)` | Fetches all 40 orders, then sorts them | 43 | 0.26 ms |
| `(customer_id, created_at)` | Reads the ten it needs, in order | **13** | **0.04 ms** |
| `(created_at, customer_id)` | Walks past everyone's orders | 1,684 | 12.3 ms |

The rule that follows covers most multi-column indexes:

> **Columns compared with `=` first, then the column you sort by or compare with a range.**

After the first range or sort column, later columns can still filter entries, but they no longer narrow down where to look. An index on `(customer_id, created_at)` also serves any query on `customer_id` alone, so a separate index on `customer_id` is usually redundant.

:::note[PostgreSQL 18 can skip over a missing first column]
A query on `id` alone cannot narrow down an index on `(region, id)`, unless there are only a few regions. Then PostgreSQL 18 can look up `id` once for each region, which is called a [skip scan](https://www.postgresql.org/docs/18/indexes-multicolumn.html). In `sql/03b-skipscan.sql`, with 5 regions, it needs 7 searches and 0.26 ms. With 50,000 regions the planner reads the whole table instead, in 57 ms. Treat it as a rescue for occasional queries and not as a reason to ignore column order.
:::

## When the planner is right to ignore your index

An index lookup jumps to a different table page for almost every row. If a query needs a large part of the table, reading all of it in order is cheaper. The lab asks for three values of `status`, which all have an index available:

| Value | Share of rows | Plan | Pages | Time |
|---|---:|---|---:|---:|
| `pending` | 0.5% | Index scan | 8,531 | 29 ms |
| `failed` | 10% | Bitmap scan | 28,721 | 109 ms |
| `done` | 90% | Sequential scan | 28,572 | 167 ms |

A **bitmap scan** is the middle way. It first collects the matching addresses from the index, sorts them by page, and then reads each page once. That avoids visiting the same page again and again.

Look at the middle row again. For 10% of the rows, the query touched *every page of the table*. Matching rows were spread evenly, so each page of about 70 rows had some. Selectivity counts rows, but the cost comes from pages. If the same 10% sat next to each other, a tenth of the pages would do. This is why `created_at` filters are often fast on a table that is filled in time order, and why `status` filters are not.

## Index only what you search for

Only 10,000 of the 2 million orders are pending, and pending orders are the only ones a worker looks for. A **partial index** contains only those:

```sql
CREATE INDEX ix_pending ON orders (created_at) WHERE status = 'pending';
```

It takes 240 kB, against 13 MB for the full index on `status`, and it is only updated when an order becomes or stops being pending. The query must include the condition, so that the planner can prove that the index contains every row it needs. A query with `status = $1` does not prove it when a [generic plan](./04-the-planner.md) is used.

An **expression index** stores a computed value, for example `CREATE INDEX ON users (lower(email))`. It serves `WHERE lower(email) = $1`. Without it, a function around a column hides the column from its index. `WHERE id + 0 = 4242` reads the whole table.

The mistake also exists on the other side of the comparison. An early version of this module's labs contained this line:

```sql
-- FLAWED: do not copy
UPDATE t SET n = n + 1 WHERE id = 1 + (random() * 499999)::int;
```

This looks like a primary-key lookup. But `random()` is *volatile*: it may return something different each time, so PostgreSQL must call it again for every row. That rules out the index, and each "single-row" update scanned 500,000 rows. The script had not finished after two minutes. Computing the value first brought the whole script down to six seconds.

## Answering from the index alone

If the index holds every column that a query needs, PostgreSQL can skip the table. `INCLUDE` adds columns that are stored but not sorted by:

```sql
CREATE INDEX ix_cover ON orders (customer_id) INCLUDE (amount);
```

There is a catch. An index entry does not say whether its row is visible to you, because visibility is stored in the [row header](./02-physical-layout.md). PostgreSQL uses a shortcut: the **visibility map**, with one bit per table page that means "everything here is visible to everybody". `VACUUM` sets the bit, and any change to the page clears it. For pages without the bit, the scan has to visit the table after all. `EXPLAIN` reports those visits as `Heap Fetches`:

| `sum(amount)` over 4,010 orders | Heap fetches | Pages | Time |
|---|---:|---:|---:|
| Right after `VACUUM` | 0 | 15 | 0.4 ms |
| After updating 5% of the table's rows | 4,185 | 4,196 | 44 ms |

Nothing changed in the query, the index or the plan. Only 5% of the *rows* were updated, but they were spread over every page, so every page lost its bit. The query became 100 times slower. An index-only scan is only as good as the last `VACUUM`, so tables that depend on one need autovacuum to run often.

## The other index types

A B-tree is the right answer most of the time. These are the same 2 million orders (a 223 MB table) under different indexes:

| Index | Size | Good for |
|---|---:|---|
| B-tree on `id`, unique values | 43 MB | Equality, ranges, sorting, uniqueness |
| B-tree on `customer_id`, 40 rows each | 14 MB | The same. Equal keys are stored once with a list of addresses |
| Hash on `customer_id` | 65 MB | Equality only. Worth it for long keys such as URLs, because it stores a 4-byte hash |
| BRIN on `created_at` | **24 kB** | Ranges, when the table's physical order follows the column |
| GIN on a `jsonb` column | 15 MB | Values with many parts: `jsonb`, arrays, full-text search |

**BRIN** stores only the minimum and maximum of each group of 128 pages. It is almost free, and it works well for append-only tables with a timestamp. It is useless when values are in random order, because then every group could contain a match.

**GIN** turns the problem around: for each element, it lists the rows that contain it. That makes updates expensive, since one document can add many entries. A search engine is built the same way, and [Module 20](../20-system-design/15-search.md) shows what PostgreSQL's ranking lacks.

**GiST** (not in the table) handles things that overlap, such as time ranges and shapes. [Chapter 11](./11-schema-design.md) uses it to make double bookings impossible.

## Every index is paid for on every write

The lab inserts 200,000 rows into a table that already has a million, with a growing number of indexes. The first index is on a sequential `id`, and the others are on random values:

| Indexes | Time | WAL per row |
|---:|---:|---:|
| 0 | 0.15 s | 88 B |
| 1 | 0.33 s | 155 B |
| 3 | 2.2 s | 509 B |
| 6 | **8.4 s** | 1,040 B |

Going from one index to six made the inserts 26 times slower, not six times. An index on sequential values always appends to its last page, which is in memory. An index on random values touches a different page for almost every row. The more such indexes there are, the more pages have to stay in the cache. [Module 07](../07-storage-engines/07-amplification.md) explained the effect. Here it is in a real database.

Updates have the additional cost from [Chapter 2](./02-physical-layout.md): an index on a column that changes often turns off HOT updates for the whole table.

So find the indexes that earn nothing:

```sql
SELECT relname, indexrelname, idx_scan, pg_size_pretty(pg_relation_size(indexrelid)) AS size
FROM pg_stat_user_indexes ORDER BY idx_scan, pg_relation_size(indexrelid) DESC;
```

Before dropping one, check three things. Does it enforce a `UNIQUE` or primary-key constraint? Is it used on a **replica**, which keeps its own counters? Is it needed for a monthly job that has not run since the counters were last reset?

## What breaks this design?

- **Building an index blocks writes.** Plain `CREATE INDEX` lets others read but not write until it is done. `CREATE INDEX CONCURRENTLY` avoids that, and it can fail and leave an invalid index behind. [Chapter 13](./13-operations.md) has the procedure.
- **Indexes bloat.** After many deletions, index pages stay half empty. `REINDEX INDEX CONCURRENTLY` rebuilds one without blocking writes.
- **Foreign keys have no index by default.** PostgreSQL requires one on the referenced side and does not create one on the referencing side. Deleting a customer then scans the whole orders table to check for references.
- **At 100× the data**, an index that no longer fits in memory changes character. Lookups that cost microseconds now cost a disk read for each level that is not cached. Partial indexes and [partitioning](./12-partitioning-and-sharding.md) keep the busy part small.

## Experiment

```bash
cd projects/labs/08-databases
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/03-indexes.sql     # about a minute
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/03b-skipscan.sql
```

The numbers above are from PostgreSQL 18.7 in Docker with 128 MB of `shared_buffers`, on a Ryzen 7 5800U with a WDC SN530 SSD. Parallel query is turned off to keep the plans easy to compare.

## Exercises

1. **Design.** A ticket system runs these queries: open tickets of a team, newest first; all tickets of a user; tickets whose text contains a word; and the number of tickets closed per day. Propose the smallest set of indexes, and say what each one costs a write.
2. **Debugging.** An index-only scan that took 2 ms at noon takes 300 ms at 18:00, and is fast again the next morning. Explain it, name the number in `EXPLAIN` that proves it, and suggest a fix.
3. **Estimation.** In the `(created_at, customer_id)` case, how many index entries should the scan expect to read before it finds ten orders of one customer? Compare that with the pages the lab counted.
4. **Performance.** Rerun part 5 of the lab with `shared_buffers` at 1 GB. Predict which rows of the table change first.

## Common misconceptions

- **"`EXPLAIN` shows an index scan, so the query is optimized."** The slowest query in the first table used an index.
- **"The most selective column goes first."** The column compared with `=` goes first. How selective it is hardly matters if both are compared with `=`.
- **"One index per column covers everything."** PostgreSQL can combine two indexes with a bitmap, but it cannot get a sorted result that way, and one combined index is nearly always better.
- **"Unused indexes are harmless."** They cost WAL, cache and insert time for every row, and may turn off HOT.

## Interview perspective

"How would you index this query?" The weak answer lists the columns from the `WHERE` clause. The strong answer orders them, says which part of the query each one serves, estimates how many entries will be read per row returned, and asks how often the table is written. Good interviewers continue with: "the index exists and is not used. Why?" You now have four answers: too many rows match, the column is wrapped in a function, the leading column is missing, or the statistics are wrong. The last one is the [next chapter](./04-the-planner.md).

## Solution to the prediction

**For `done`, no.** It would have to visit nearly every page, so reading the table in order is cheaper. **For `pending`, yes.** And going from one index to six made inserts **26 times** slower, because the five new indexes were on random values.

## Summary

Put equality columns first and the sort or range column last. Judge an index by pages read per row returned. Use partial indexes for the small busy part of a table. Remember that index-only scans depend on `VACUUM`. Count the cost of every index on every write, and remove the ones that nobody reads.

## Further reading

- [Multicolumn Indexes](https://www.postgresql.org/docs/18/indexes-multicolumn.html) and [Index-Only Scans](https://www.postgresql.org/docs/18/indexes-index-only-scans.html) — PostgreSQL 18 (type: documentation). Precise about what narrows a scan and what only filters.
- [Use The Index, Luke](https://use-the-index-luke.com/) — Markus Winand (type: online book). The best treatment of column order, with examples for several databases.
- [The Internals of PostgreSQL](https://www.interdb.jp/pg/) — Hironobu Suzuki (type: online book). Chapters 5–7 connect indexes, visibility and HOT.
