---
title: "A B-tree is a page update protocol"
sidebar_label: B-trees
description: "Derive fanout, splits and page rewrite costs, then compare WAL-backed in-place changes with copy-on-write root publication."
---

# A B-tree is a page update protocol

The tree has only four levels, yet one tiny update writes tens of kilobytes. Another update splits a leaf, then its parent, then creates a new root. A reader concurrent with the split must still find the key exactly once.

The classroom search algorithm explains only part of a storage engine. This chapter connects the ordered-index idea to page layout, persistence and safe navigation.

:::tip[Predict first]
Suppose 1,000 updates each change one 100-byte value. Do they dirty 1,000 pages? How does the answer change when all keys fall in eight leaves, and the engine commits the whole batch together?
:::

## What is in a page

A B-tree engine reads and writes the file in fixed-size **pages**: 4 KiB in bbolt on most Linux machines, 8 KiB in PostgreSQL and 16 KiB in InnoDB by default. **Leaf** pages hold the records. **Branch** pages hold keys and the page numbers of their children. A page that has changed in memory but not yet on disk is **dirty**.

Records vary in size and must stay in key order, so most engines use a **slotted page**:

```text
+--------+-------------------+----------------+--------------------------+
| header | slots: s0 s1 s2 → |   free space   | ← records: r1   r0   r2  |
+--------+-------------------+----------------+--------------------------+
           s0 = offset and length of the smallest key, s1 the next, ...
```

The slots are small and fixed-size, and only they are kept in key order. Inserting a record writes its bytes anywhere in the free space and shifts a few slots. The records themselves do not move, and binary search works on the slots.

## Derive fanout from bytes

**[Approximation]** For a 4 KiB branch page with a 64-byte header and 24 bytes per separator/child entry, capacity is `floor((4096-64)/24) = 168`. Real formats may have a special first child, slot arrays, variable-length separators and overflow storage; compute their exact layout rather than treating 168 as a B-tree constant.

If leaves hold 128 records and internal pages have fanout 168, 100 million records need:

```text
leaf pages:             ceil(100,000,000 / 128) = 781,250
parents of leaves:      ceil(781,250 / 168)     =   4,651
next branch level:      ceil(4,651 / 168)       =      28
root:                   ceil(28 / 168)         =       1
```

That is four page levels, not necessarily four physical reads per lookup. The root and upper branches may be cached. Conversely, a leaf holding a pointer to an external value adds another access. Larger pages improve fanout and sequential efficiency while transferring more irrelevant data per small point read.

**[Guaranteed — B+ tree invariants in this design]** Leaves are at the same depth; separators route every key into the correct child range; entries inside each page follow the persisted comparator. In a B+ tree, values reside in leaves, while branches route searches. The “plus” matters when discussing range traversal.

## Splits move the boundary, not only the bytes

When a leaf has no room, build two leaves and give the parent a separator key that says which one to follow. Here a leaf holds at most four keys, and we insert 25:

```text
before    P3 (branch):  [ ... | 50 | ... ]
          P7 (leaf):    10 20 30 40          full

after     P3 (branch):  [ ... | 25 | 50 | ... ]
          P7 (leaf):    10 20                keys below 25
          P9 (leaf):    25 30 40             keys from 25 up to 50
```

The separator must treat equality the same way everywhere. Here 25 means "25 and above go right". If a reader sent 25 to the left, the key would exist and never be found.

One insert changed three pages: P7, the new P9, and P3. If P3 is full as well, it splits too, and so on upwards. Only a split of the root makes the tree taller, which is why every leaf stays at the same depth.

**Now crash halfway.** Suppose P7 reached the disk and P9 and P3 did not. The tree is intact in shape, and keys 30 and 40 are gone. Nothing in P7 shows that they ever existed.

Careful ordering can rescue this one case. Make P9 durable first, then P3, then P7, and the tree is correct at every point in between: until P3 changes, P9 is invisible, and afterwards the old copies of 30 and 40 in P7 can no longer be reached. But that costs a sync between each pair of writes, it fails if any single page write is torn, and it cannot make two inserts in one transaction appear together. So engines use a general mechanism that makes a whole group of page changes take effect at once. The next section compares the two in use.

For variable-size entries, split by bytes and honor an explicit oversized-value policy. Splitting by key count can leave one page overflowing.

**Merging is the reverse.** When deletions leave a leaf nearly empty, move its records into a sibling, remove the separator from the parent, and free the page. The parent may become too empty in turn, so merges also travel upwards, and a root with one child is replaced by that child. Real engines are lazy about this, because a page that is emptying today is often refilled tomorrow. **[Implementation detail — PostgreSQL 18]** Its B-tree removes a page only when the page is [completely empty](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/access/nbtree/README), accepting wasted space to keep concurrency simple. Define a legal minimum occupancy, and the exception for the root, in your own implementation.

**[Common practice]** Fill factor is a **trade-off** between present density and space for future updates. A right-growing workload, random inserts and repeated updates have different split patterns. An append-friendly bulk builder can produce a different page layout from individual inserts even when the final keys match.

## Two persistence strategies

| Strategy | What changes | Commit proof | Main cost |
|---|---|---|---|
| In-place pages plus WAL | Existing dirty pages | Redo information durable before affected pages can persist; recovery repairs according to its page protocol | WAL plus page writes, torn-page handling, writeback coordination |
| Copy-on-write | New pages on changed paths | Referenced new pages durable before a new root becomes durable | Path rewrites, root publication, delayed reclamation |

Applied to the split: with a **WAL**, the engine first makes one log record durable that describes the whole split. After a crash, recovery repeats the split from the log, whichever of the three pages had arrived. With **copy-on-write**, P7 and P3 are never touched. The engine writes new copies of them, a new copy of every page up to the root, and P9, and only then switches the root pointer. A crash before the switch leaves the old tree complete.

Neither eliminates [Chapter 2's ordering dependencies](./02-durability-protocols.md). WAL alone does not protect a torn page unless the recovery scheme has enough information to repair it. Copy-on-write alone does not protect a torn root pointer.

**Torn pages need their own answer.** A 16 KiB page is larger than the unit the device writes atomically, so a power cut can leave the first half new and the second half old. A log record that says "insert 25 into P7" cannot be applied to a page that is half garbage. Two well-known fixes both keep an intact copy somewhere:

- **[Implementation detail — PostgreSQL 18]** The first time a page changes after a checkpoint, the [entire page goes into the WAL](https://www.postgresql.org/docs/18/runtime-config-wal.html) (`full_page_writes`, on by default). Recovery starts from that image. The cost is a burst of extra WAL after each checkpoint.
- **[Implementation detail — InnoDB, MySQL 8.4]** Pages are written first to a [doublewrite area](https://dev.mysql.com/doc/refman/8.4/en/innodb-doublewrite-buffer.html), then to their real location. If the second write tears, recovery uses the copy from the first.

Copy-on-write avoids the problem for ordinary pages, because a torn new page is not reachable from the old root. The root itself still needs protection, which is what the checksum and second slot below are for.

**[Implementation detail — bbolt v1.4.3, synchronization enabled]** The commit path writes dirty pages before publishing metadata, with synchronization separating the data and metadata phases. Its metadata generation and validation rules let recovery choose a committed root. Read [`Tx.Commit`, `write` and `writeMeta`](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) together; looking only at tree insertion misses the persistence proof. Do not infer those guarantees when disabling synchronization.

For the optional project, use two fixed metadata pages. Each includes format/database identity, generation, root page, allocation bound and checksum. A commit writes new pages, syncs them, writes the inactive metadata slot with the next generation, then syncs again. Recovery validates both slots and selects the highest valid generation. This is a **project design**, with explicit assumptions about torn writes and checksum detection, not a universal proof against arbitrary device corruption.

Never overwrite pages reachable from either root that recovery might select, or from any live reader. Never reuse a freed page merely because the latest root no longer references it. The freelist is persistent state too: a bad free decision can corrupt a much later transaction.

## Count the pages a commit writes

How much does one small update cost? Ask a real copy-on-write tree. `bboltlab` loads one million 108-byte records into bbolt with synchronization on, then updates them in three ways. From `projects/labs/`:

```bash
go run ./07-storage-engines/bboltlab -dir /tmp
```

Go 1.26.6, bbolt v1.4.3, Linux 6.8.0-155, ext4 on a WDC SN530:

```text
go1.26.6; 1000000 records of 8+100 bytes; page=4096 depth=4 branch-pages=753 leaf-pages=62499
workload                    commits  pages/commit   KiB/update   write-amp ms/commit
1 random update                 200           7.0        28.00      265.5x      0.65
1000 random updates              20        1556.5         6.23       59.0x     19.30
1000 adjacent updates            20          72.0         0.29        2.7x      1.46
```

**[Implementation detail — bbolt v1.4.3]** The page counts repeat exactly, and match the bytes the kernel saw the process write. The timings vary from run to run.

**The first row is the opening incident.** One 100-byte change wrote **seven pages, 28 KiB**. The tree is four levels deep, so the changed leaf and the three pages above it must be copied. bbolt also rewrites the page that holds the bucket's root pointer, its freelist, and one metadata page. 4 + 1 + 1 + 1 = 7.

**The other rows show what batching buys, and that it depends on locality.** A thousand random updates land on about 990 different leaves out of 62,499 (the expected number for random picks), so nearly every update still pays for a leaf of its own. Only the upper pages are shared. A thousand *adjacent* updates share leaves as well, about 16 records to each, and cost 0.29 KiB per update. That is 96× less than the first row, for the same logical work and the same durability.

So "one page per update" is the wrong unit. The cost is the number of **distinct pages** a commit touches, divided by the updates in it. `indexlab` from [Chapter 4](./04-indexing.md) isolates that effect in a model with 128 records per leaf: 1,000 sequential updates touch 8 leaves of 782, and 1,000 random ones touch 572.

## Source expedition

Pin bbolt v1.4.3 and trace one insert that splits a leaf to durable root publication. Answer:

1. Which nodes become dirty, and when do they obtain page IDs?
2. Which old pages remain reachable to a reader that began before commit?
3. Which sync must complete before metadata is written?
4. What happens if the process dies during metadata write?

**[Implementation detail — PostgreSQL 16]** Its B-tree implementation uses page-level sibling navigation and specialized split/deletion mechanisms; it is not a copy-on-write bbolt tree. The [implementation documentation](https://www.postgresql.org/docs/16/btree-implementation.html) is a concrete example of why “a database uses B-trees” does not specify its concurrency or recovery algorithm. Its [page layout](https://www.postgresql.org/docs/16/storage-page-layout.html) uses an item-identifier array so an entry can retain its slot identity while its bytes move within the page; B-tree pages also carry sibling information.

**[Implementation detail — InnoDB, MySQL 8.4]** Its clustered index stores row data and normally uses the primary key. Secondary index records include the primary-key columns used to locate the clustered row. Thus widening that primary key can enlarge every secondary index, not just one tree. See [clustered and secondary indexes](https://dev.mysql.com/doc/refman/8.4/en/innodb-index-types.html). This is a physical access-path consequence, not a universal rule that every database stores rows in its primary index. InnoDB still needs its own page and transaction recovery contracts; the shared index family does not make formats or commit protocols interchangeable.

## What breaks this design?

At 10× update volume, copy-on-write path and allocator traffic can dominate tiny values. At 100× key count, more branches miss cache and long scans compete with point reads. A long-lived snapshot can hold old pages indefinitely and exhaust capacity even when the current logical dataset is unchanged.

Leaf sibling links complicate copy-on-write: copying one leaf does not update every incoming link from older leaves. A beginner implementation that follows unversioned links can cross generations. Use a cursor with a parent stack tied to one pinned root, or explicitly solve versioned-link traversal. “Leaves are linked” is not enough.

## Exercises

1. **Estimation.** Recalculate height at fanouts 64 and 256, keeping 128 records per leaf. Which internal levels fit in a 32 MiB cache?
2. **Implementation.** Design a slotted page and a split test using variable-length keys where a key-count median fails the byte-capacity constraint.
3. **Failure injection.** Draw every crash cut in the two-metadata-page commit. Explain why the old root is still valid at each cut before successful acknowledgment.
4. **Design.** Specify deletion and page reuse while a snapshot is open. Include the limit that prevents a leaked reader from filling the device silently.

## Common misconceptions

- **"A four-level tree costs four disk reads."** The upper levels are few pages and nearly always in memory. In the database above, 753 branch pages, 3 MB, route to 256 MB of leaves. A lookup usually costs one read.
- **"Updating a row writes a row."** It writes at least a page, plus whatever makes that page recoverable.
- **"Copy-on-write needs no write ordering."** It needs exactly one rule, and that rule is absolute: new pages must be durable before the root that points to them.
- **"Once the new root is live, the old pages are free."** A reader that started earlier may still be walking them, and recovery may still choose the previous root.

## Interview perspective

Explain why B-trees remain shallow, then name the bytes an update writes. Strong answers distinguish logical height, cache misses, dirty-page coalescing and the persistence strategy. The follow-up to expect is “what happens halfway through a split?”

## Solution to the prediction

**It depends on how many different leaves the keys fall in, and on how many commits there are.** Spread at random over a large tree, 1,000 updates touch almost 1,000 leaves: the `bboltlab` run above touched about 990, plus some 560 pages above them. If all the keys fall in eight leaves and the batch commits together, only **eight leaves** and the few pages above them are written. But if each update is its own commit, locality does not help. Every commit copies its path again, 1,000 × 7 pages in bbolt's case.

## Summary

Fanout makes the search path short; page lifecycle makes it correct. Splits, commit publication and reclamation are one system. A commit costs the distinct pages it touches, so locality and batching decide the price of an update: 28 KiB alone, 0.29 KiB in a batch of neighbours.

## Further reading

- [bbolt v1.4.3 transaction source](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) — etcd (type: source). Follow dirty pages through commit and metadata publication.
- [B-tree implementation](https://www.postgresql.org/docs/16/btree-implementation.html) — PostgreSQL 16 (type: docs). Compare a different concurrency and maintenance design with the same index family.
