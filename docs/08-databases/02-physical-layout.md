---
title: "An UPDATE writes a new row and leaves the old one behind"
sidebar_label: Physical layout
description: "How PostgreSQL stores rows: pages, line pointers, tuple headers, alignment and TOAST, and why heap-only updates and fillfactor decide what an UPDATE costs."
---

# An UPDATE writes a new row and leaves the old one behind

A `sessions` table has 100,000 rows, and that number never changes. Each request updates one row's `last_seen_at`. Someone adds an index on `last_seen_at` for an admin page. Within a day the table's indexes have grown several times over, and the disk is writing far more than before. No rows were added. One index on one column changed what every update does.

To see why, you need to know what a row looks like on disk. PostgreSQL's layout is simple enough to read with a query, and most of its operational surprises follow from it.

:::tip[Predict first]
A table has the columns `(a boolean, b bigint, c boolean, d bigint, e int, f bigint)`. The values add up to 30 bytes. How many bytes does each row take on disk? If you only change the *order* of the columns, how much smaller can a million-row table get?
:::

## A page, from the outside in

A PostgreSQL table is a **heap**: a file made of 8 KB pages, with rows in no particular order. "Heap" here just means "a pile". It has nothing to do with the heap data structure. **[Implementation detail — PostgreSQL 18]** Each page looks like this:

```text
┌──────────────┬────────────────────────┬───────────────┬───────────────────────┐
│ header, 24 B │ line pointers, 4 B each│  free space   │ rows ("tuples")       │
│              │ [1] [2] [3] ...     →  │               │ ← ... (3) (2) (1)     │
└──────────────┴────────────────────────┴───────────────┴───────────────────────┘
```

Line pointers grow from the front and rows grow from the back. When they meet, the page is full. This is the slotted page from [Module 07](../07-storage-engines/05-btrees.md).

A row's address is its **ctid**: the page number and the line pointer number, such as `(0,3)`. Indexes store ctids. Because an index entry points at a line pointer and not at a byte offset, PostgreSQL can move rows around inside a page without touching any index.

Each row starts with a 23-byte header. The parts that matter for this module are:

| Field | Meaning |
|---|---|
| `t_xmin` | The transaction that created this version |
| `t_xmax` | The transaction that deleted or replaced it, or 0 |
| `t_ctid` | The address of the next version, or of itself if there is none |
| `t_infomask`, `t_infomask2` | Flags, for example "the creating transaction is known to have committed" |

So a row carries its own history. [Chapter 5](./05-mvcc.md) uses these fields to decide which version a query may see. This chapter only asks what they cost.

## Where the padding goes

Values are **aligned**: an 8-byte integer must start at a multiple of 8, a 4-byte integer at a multiple of 4. PostgreSQL stores columns in the order you declared them and fills the gaps with padding.

For the columns in the prediction, `a` takes 1 byte, and then 7 bytes are wasted so that `b` can start at a multiple of 8. The same happens after `c`. After `e` another 4 are wasted. The 30 bytes of values become 48.

```text
a.......bbbbbbbbc.......ddddddddeeee....ffffffff     48 bytes, 18 of them padding
bbbbbbbbddddddddffffffffeeeeac                       30 bytes
```

Now add the header, which is rounded up to 24, round the total up to a multiple of 8, and add the 4-byte line pointer:

```text
24 + 48      = 72         + 4 = 76 bytes per row
24 + 30 = 54 → 56         + 4 = 60 bytes per row
```

`sql/02-layout.sql` loads a million rows into each version:

```text
 relname | pages | size  | rows_per_page | bytes_per_row
---------+-------+-------+---------------+---------------
 loose   |  9346 | 73 MB |           107 |          76.6
 tight   |  7353 | 57 MB |           136 |          60.2
```

That is 21% smaller for the same data. Every scan reads fewer pages, and the cache holds more rows. **[Common practice]** Put fixed-width 8-byte columns first, then 4-byte ones, then booleans, then text. It is free when you create a table and expensive to change later, so do it when a table will be large and otherwise ignore it.

The more important lesson is the overhead. A narrow row costs 28 bytes before it holds anything. A table of `(user_id int, tag_id int)` pairs is 78% overhead.

## What an UPDATE really does

PostgreSQL never changes a row in place. Here is one page before and after an `UPDATE` of row 1, read with the `pageinspect` extension:

```text
before:
 lp | lp_off | lp_len | has_xmax | t_ctid
----+--------+--------+----------+--------
  1 |   8152 |     36 | f        | (0,1)
  2 |   8112 |     36 | f        | (0,2)

after UPDATE t SET n = 11 WHERE id = 1:
 lp | lp_off | lp_len | has_xmax | t_ctid | hot_updated | heap_only
----+--------+--------+----------+--------+-------------+-----------
  1 |   8152 |     36 | t        | (0,3)  | t           | f
  2 |   8112 |     36 | f        | (0,2)  | f           | f
  3 |   8072 |     36 | f        | (0,3)  | f           | t
```

A third row appeared. The old version is still there. It is now marked as replaced (`has_xmax`), and it points to its successor. This is what lets another transaction keep reading the old value without any lock. It also means that every update produces garbage, which `VACUUM` or a later visit to the page must clean up.

An `UPDATE` therefore has two costs that a program changing a value in memory does not have:

1. **The new version is written whole.** Changing one integer in a 2 KB row writes another 2 KB row.
2. **Indexes point at versions.** If the row has moved to a new address, every index needs a new entry, including those on columns that did not change.

The second cost is the serious one, and PostgreSQL has a way around it.

## Heap-only tuples

Look at the flags in the output above. The old version is `hot_updated` and the new one is `heap_only`. HOT means *heap-only tuple*: the new version has **no index entries of its own**. The indexes still point to line pointer 1. A reader who arrives there follows `t_ctid` to line pointer 3.

**[Implementation detail — PostgreSQL 18]** This is possible when [both conditions hold](https://www.postgresql.org/docs/18/storage-hot.html):

- the update changes no column that any index uses (BRIN indexes are exempt, because they only store summaries), and
- the new version fits on **the same page** as the old one.

HOT also makes cleanup cheap. When nobody can see the old version any more, any query that visits the page may remove it on the spot and turn line pointer 1 into a redirect to line pointer 3. No index has to be touched, so there is no need to wait for `VACUUM`.

The second condition is where **fillfactor** comes in. By default PostgreSQL packs pages completely full when it loads them, so the first updates have no room and must go to another page. `fillfactor = 85` leaves 15% of each page free for new versions.

The lab updates every row of a 100,000-row table once, in ten transactions, in four setups. There is an index on `status` in all of them:

| Column updated, fillfactor | HOT updates | Table growth | Index growth | WAL per update |
|---|---:|---:|---:|---:|
| `counter`, 100 | 86.4% | 1984 kB | 112 kB | 397 B |
| `counter`, 85 | 100% | 0 | 0 | 350 B |
| `counter`, 50 | 100% | 0 | 0 | 359 B |
| `status` (indexed), 85 | **0%** | 0 | **3392 kB** | 531 B |

Three things to take from it:

- **An index on an updated column turns HOT off** for that update, and every index on the table then gets a new entry. This is the opening story. `last_seen_at` changes on every request, so indexing it makes every request write to every index.
- **A full page is a small problem that solves itself.** At fillfactor 100, 86% of the updates were still HOT, because the first few moved away and left room for the others.
- **More free space is not better.** Going from 85 to 50 gained nothing here, and it makes every scan read more pages.

Check a real table with one query:

```sql
SELECT relname, n_tup_upd, round(100.0 * n_tup_hot_upd / nullif(n_tup_upd, 0), 1) AS hot_pct
FROM pg_stat_user_tables ORDER BY n_tup_upd DESC LIMIT 10;
```

A table with many updates and a low `hot_pct` is worth a look. Usually one index explains it.

## Values too large for a page

A row cannot span pages. When a row is wider than about 2 KB, PostgreSQL compresses its large values. If that is not enough, it moves them to a separate **TOAST** table and leaves an 18-byte pointer behind. **[Implementation detail — PostgreSQL 18]** Both the trigger and the target are [about 2 KB](https://www.postgresql.org/docs/18/storage-toast.html) by default.

The lab stores 20,000 documents of about 8 KB each:

```text
 main_table | toast_table
------------+-------------
 1328 kB    | 157 MB
```

The main table stays tiny, and that is the point. Compare two scans of all 20,000 rows:

| Query | Pages touched | Time |
|---|---:|---:|
| `max(title)` | 166 | 3.4 ms |
| `max(length(body))` | 80,168 | 398 ms |

The second query fetches every body through the TOAST table's own index. A large value costs nothing until somebody selects it, and then it costs a lot. This is the concrete reason to avoid `SELECT *`: the extra columns may live somewhere else entirely.

An update that leaves the large value alone does not copy it. The new row version reuses the pointer. An update that changes one key inside a large `jsonb` value rewrites the whole value. [Chapter 11](./11-schema-design.md) measures that.

## What breaks this design?

- **Wide rows with hot counters.** A 1.5 KB profile row with a `view_count` column writes 1.5 KB for every view. Move the counter to its own narrow table.
- **Queue tables and other churn.** A table whose rows are inserted, updated and deleted all day consists mostly of dead versions. It stays healthy only while cleanup keeps up, and one old transaction can stop that. [Chapter 5](./05-mvcc.md) shows it happening.
- **One index too many.** Before adding an index, check whether the column is updated often. The price is not only that index. Every update of that column now writes to *all* indexes of the table.
- **At 100× the size**, none of the per-row costs change, but fixes that rewrite the table (reordering columns, lowering fillfactor for existing pages) stop being practical. They need a lock for the whole rewrite, or a tool that copies the table online.

An engine can choose differently. **[Implementation detail — MySQL 8.4]** InnoDB [keeps the row in the primary-key B-tree](https://dev.mysql.com/doc/refman/8.4/en/innodb-index-types.html), [updates it in place](https://dev.mysql.com/doc/refman/8.4/en/innodb-multi-versioning.html) and keeps what is needed to rebuild the old version in an undo log. Its other indexes store the primary key instead of an address, so a row that moves does not disturb them. In exchange, every lookup through another index walks two trees, and long transactions make the undo log grow instead of the table.

## Experiment

```bash
cd projects/labs/08-databases && docker compose up -d --wait primary
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/02-layout.sql
```

The outputs above are from PostgreSQL 18.7 in Docker on a Ryzen 7 5800U with a WDC SN530 SSD. The sizes and percentages should match yours closely. The times will not.

Then change one thing: add an index on `counter` to the first trial and predict both the HOT percentage and the index growth before you run it.

## Exercises

1. **Estimation.** An `events` table has `(id bigint, user_id bigint, kind smallint, created_at timestamptz)`. Compute the bytes per row, rows per page, and the size at 500 million rows. Then check with a million rows.
2. **Debugging.** A table shows `n_tup_upd = 40M` and `n_tup_hot_upd = 0.4M`. It has five indexes. Describe how you would find out which condition fails, and which index is to blame.
3. **Design.** A chat system stores `(message_id, body, reactions jsonb)`, and reactions change constantly in the first minute. Propose a layout and explain what each write costs.
4. **Implementation.** Using `heap_page_items`, update the same row until its page is full. Watch what happens to the line pointers when a later `SELECT` visits the page.

## Common misconceptions

- **"An UPDATE that changes an integer writes four bytes."** It writes a whole new row version, and perhaps an entry in every index.
- **"Deleting rows shrinks the table."** It marks them. The space is reused later, inside the same file.
- **"NULL columns take space."** A NULL takes one bit in a bitmap in the row header. Adding many nullable columns is cheap.
- **"The primary key orders the table."** Not in PostgreSQL. The heap has no order, and the primary key is just another index.

## Interview perspective

"What happens on disk when you run an UPDATE?" A weak answer says that the row is changed. A good answer says that a new version is written and the old one is kept for other readers. A strong answer continues to the indexes: when they need new entries, when HOT avoids that, and what an index on a frequently updated column does to the whole table.

## Solution to the prediction

**About 76 bytes.** The values take 30, padding adds 18, the header 24 and the line pointer 4. With the 8-byte columns first the row takes 60, and the table shrinks from 73 MB to 57 MB, which is **21%**.

## Summary

Rows live in 8 KB pages behind line pointers, each with 28 bytes of overhead. An update writes a complete new version. If no indexed column changed and the page has room, the indexes are left alone. If not, every index grows. Large values move out of the row, and you pay for them only when you read them.

## Further reading

- [Database Page Layout](https://www.postgresql.org/docs/18/storage-page-layout.html) and [TOAST](https://www.postgresql.org/docs/18/storage-toast.html) — PostgreSQL 18 (type: documentation). The exact fields and limits.
- [README.HOT](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/access/heap/README.HOT) — PostgreSQL 18 (type: source notes). Read it for the redirect and pruning cases, with diagrams.
- [Why Uber Engineering Switched from Postgres to MySQL](https://www.uber.com/en-US/blog/postgres-to-mysql-migration/) — Uber (type: article). A real case built on exactly this chapter's costs. Read it critically, because it says little about HOT.
