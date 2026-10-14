---
title: "A B-tree is a page update protocol"
description: "Derive fanout, splits and page rewrite costs, then compare WAL-backed in-place changes with copy-on-write root publication."
---

# A B-tree is a page update protocol

The tree has only four levels, yet one tiny update writes tens of kilobytes. Another update splits a leaf, then its parent, then creates a new root. A reader concurrent with the split must still find the key exactly once.

The classroom search algorithm explains only part of a storage engine. This chapter connects the ordered-index idea to page layout, persistence and safe navigation.

## Predict first

Suppose 1,000 updates each change one 100-byte value. Do they dirty 1,000 pages? How does the answer change when all keys fall in eight leaves, and the engine commits the whole batch together?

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

When a leaf lacks space, build two leaves and a separator that directs equality consistently. Insert that separator and the new child into the parent. If the parent overflows, propagate the split upward; only a root split increases height.

```mermaid
flowchart TD
  R[Branch separator: 50] --> L[Leaf keys 10 20 30]
  R --> H[Leaf keys 50 60 70]
```

For variable-size entries, split by bytes and honor an explicit oversized-value policy. Splitting by key count can leave one page overflowing. Deletion may redistribute entries or merge siblings; delayed merging can reduce churn at the cost of space. Define a legal minimum occupancy and the root exception for your implementation.

**[Common practice]** Fill factor is a **trade-off** between present density and space for future updates. A right-growing workload, random inserts and repeated updates have different split patterns. An append-friendly bulk builder can produce a different page layout from individual inserts even when the final keys match.

## Two persistence strategies

| Strategy | What changes | Commit proof | Main cost |
|---|---|---|---|
| In-place pages plus WAL | Existing dirty pages | Redo information durable before affected pages can persist; recovery repairs according to its page protocol | WAL plus page writes, torn-page handling, writeback coordination |
| Copy-on-write | New pages on changed paths | Referenced new pages durable before a new root becomes durable | Path rewrites, root publication, delayed reclamation |

Neither eliminates [Chapter 2's ordering dependencies](./02-durability-protocols.md). WAL alone does not protect a torn page unless the recovery scheme has enough information to repair it. Copy-on-write alone does not protect a torn root pointer.

**[Implementation detail — bbolt v1.4.3, synchronization enabled]** The commit path writes dirty pages before publishing metadata, with synchronization separating the data and metadata phases. Its metadata generation and validation rules let recovery choose a committed root. Read [`Tx.Commit`, `write` and `writeMeta`](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) together; looking only at tree insertion misses the persistence proof. Do not infer those guarantees when disabling synchronization.

For the optional project, use two fixed metadata pages. Each includes format/database identity, generation, root page, allocation bound and checksum. A commit writes new pages, syncs them, writes the inactive metadata slot with the next generation, then syncs again. Recovery validates both slots and selects the highest valid generation. This is a **project design**, with explicit assumptions about torn writes and checksum detection, not a universal proof against arbitrary device corruption.

Never overwrite pages reachable from either root that recovery might select, or from any live reader. Never reuse a freed page merely because the latest root no longer references it. The freelist is persistent state too: a bad free decision can corrupt a much later transaction.

## Count the dirty working set

The `indexlab` from [Chapter 4](./04-indexing.md) prints:

```text
page model: random=false updates=1000 dirty-leaves=8/782
page model: random=true  updates=1000 dirty-leaves=572/782
```

**[Implementation detail — deterministic model, Go 1.26.6]** It maps 100,000 integer key positions into abstract leaves of 128 entries and counts distinct leaves selected by a 1,000-update batch. It does not implement splits, a buffer cache, branch rewrites or disk writes. It exposes why “one page per update” is often the wrong denominator: repeated changes can share one dirty page within a batch.

**[Approximation]** If each distinct leaf required one 4 KiB rewrite, those leaf-only costs would be 32 KiB and 2,288 KiB. WAL, branches, allocation metadata and synchronization are additional. A single update per durable transaction loses much of the coalescing benefit; measure batching policies with equal durability semantics.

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

## Interview perspective

Explain why B-trees remain shallow, then name the bytes an update writes. Strong answers distinguish logical height, cache misses, dirty-page coalescing and the persistence strategy. The follow-up to expect is “what happens halfway through a split?”

## Summary

Fanout makes the search path short; page lifecycle makes it correct. Splits, commit publication and reclamation are one system. Workload locality and transaction batching determine page rewrite cost.

## Further reading

- [bbolt v1.4.3 transaction source](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) — etcd (type: source). Follow dirty pages through commit and metadata publication.
- [B-tree implementation](https://www.postgresql.org/docs/16/btree-implementation.html) — PostgreSQL 16 (type: docs). Compare a different concurrency and maintenance design with the same index family.
