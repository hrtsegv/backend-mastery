---
title: "Project P2.4 · A copy-on-write B+ tree"
sidebar_label: "Project: B+ tree (optional)"
description: "Build an optional page-based ordered store with durable root publication and pinned readers, then compare its physical work with minikv under matched contracts."
---

# Project P2.4 · A copy-on-write B+ tree

**Module:** 07 · Storage Engines · **Level:** 2 · **Recommended, optional** · **Code:** `projects/btree/`

## Why are we building this?

An LSM-versus-B-tree argument becomes much better when you have accounted for both compaction output and copied tree paths. Build a small alternative engine so the comparison rests on your workload and persistence protocol rather than slogans.

## What concepts does it teach?

Page layout, byte-based splitting, balanced navigation, copy-on-write paths, root generations, safe page reuse and snapshot lifetime. It also teaches how much work “update one value” performs under different locality and batching patterns.

## What are we deliberately NOT implementing?

No SQL, secondary indexes, concurrent writers, in-place-page WAL protocol or production-grade mmap machinery. Use explicit `ReadAt`/`WriteAt` initially. Start without leaf sibling links; a cursor tied to one root navigates with a parent stack, avoiding unversioned links crossing COW generations.

## What assumptions are we making?

The same local Linux sync assumptions as [P2.2](./11-project-wal.md). One process and one writer own the file. Keys/comparator and batch/snapshot semantics match [P2.3](./12-project-minikv.md) so the comparison is meaningful. Pages and metadata are checksummed and bounded; ordinary page writes are not assumed atomic.

## What would break at larger scale?

Tiny random updates copy paths and modify allocation state; poor occupancy inflates space. Long snapshots pin old pages. At 10× update rate, commit barriers or allocator work can dominate. At 100× data, tree/cache locality and restore time become constraints. A grow-only file is a useful milestone, not the completed reclamation design.

## How could we evolve it?

Add a measured page cache, bulk loading, overflow values, prefix-truncated separators or finer-grained concurrency. An in-place-plus-WAL variant is a later comparison exercise, not a shortcut that inherits COW's proof.

## Specification

Expose an adapter with P2.3's `Write`, `Snapshot`, ordered `Get`/`Scan`, `Stats`, `Checkpoint` and `Close` semantics. One batch is atomic and durable on successful write. If batching several caller requests into one root commit, preserve each request's ordering and unknown-outcome rules and record the policy in measurements.

Choose a page size, maximum key/value sizes and an oversized-value policy before coding. A slotted page is one reasonable design: format/type/generation/identity header, cell offsets, encoded cells and checksum. Branch separators and child page IDs must partition the key space; leaves contain ordered key/value entries. Split by encoded bytes, not key count. Empty trees and root collapse after deletion have explicit representations.

### Root commit protocol

**[Guaranteed — required project invariant under the declared crash model]** A root made recoverable by successful commit refers only to durable, structurally valid pages, and no page needed by a possible recovery root or live reader is reused.

Reserve two fixed metadata slots with generation, root ID, allocation bound, persistent freelist root if used, format/database identity and checksum:

1. Build modified paths as new pages; keep the previous committed roots intact.
2. Write all new data and allocator pages, checking short writes and errors.
3. Sync the file so those dependencies are durable.
4. Write the inactive metadata slot with the next generation and root.
5. Sync again, then publish the root to new readers and acknowledge the batch.

Recovery validates both slots and selects the highest valid generation, then checks referenced structure according to the open policy. A checksum detects many partial metadata writes; it is not a guarantee against arbitrary coordinated corruption. If neither root is valid, return corruption, not a new empty database.

Both root slots matter for reclamation. Conservatively retain every page reachable from either valid slot as well as reader/checkpoint pins; reclaim only after those dependencies disappear. A more aggressive design needs a written proof of which root recovery can still select. Persist the allocator's state atomically with root publication; a stale freelist must not offer a live page for reuse.

### Guarantees and tests

| Guarantee | Named test |
|---|---|
| Search/scan matches an independent ordered map through inserts/deletes | `TestTree_ReferenceOperations` |
| Every reachable tree is balanced and pages route correctly | `TestTree_CheckInvariantsAfterEveryMutation` |
| Variable-length split respects byte capacity | `TestSplit_ByteOccupancy` |
| Root commit survives every modeled cut | `TestCommit_AllCrashCuts` |
| Torn metadata falls back only to a valid committed root | `TestOpen_MetadataSelection` |
| Damaged page/identity is rejected | `TestRead_RejectCorruptPage` |
| A pinned reader retains its exact generation | `TestSnapshot_ConcurrentRootChange` |
| No live/recovery-root page can be reused | `TestFreeList_ReachabilityAndPins` |
| Failed write/sync blocks later durable success | `TestCommit_PoisonedAfterError` |
| Checkpoint restores its declared view | `TestCheckpoint_RestoreReference` |

## Design

Before implementation, document page offsets, checksum coverage, separator equality, root exceptions, split/merge occupancy and the complete commit timeline in `DESIGN.md`. Mark every page that a reader can reach in a diagram for two successive generations. Show which become retired and which still have root-slot or reader dependencies.

Use one writer and short metadata locking for reader selection/pinning. Reads may perform I/O outside the selection lock while their generation remains pinned. Do not infer that an old page may be overwritten because its Go object is still reachable. Start with append-only allocation, then introduce reuse only after a reachability checker can identify every protected page.

## Build guide

1. **Page codec.** Bounded encode/decode with corrupted length/offset/checksum tests. Keep raw file I/O separate from ordering logic.
2. **Balanced in-memory page graph.** Implement search, byte-based split and root growth; verify invariants after every operation against a reference map.
3. **Persistent COW insertion.** Append new paths and publish two-slot metadata with the two sync phases. Inject short writes and crash cuts before adding deletion.
4. **Cursor and snapshots.** Traverse with a parent stack tied to one pinned root. Test scans while new roots are committed.
5. **Deletion and occupancy.** Implement a stated redistribution/merge policy and root collapse. Stress variable keys and repeated insert/delete cycles.
6. **Reclamation and allocator persistence.** Add generation-safe reuse, including both metadata roots and all readers. Reopen after interrupted reclamation and compare the reachable/free sets.
7. **Checkpoint and comparison.** Restore independently and run the same workload generator/contracts as `minikv`. Include locality, batch-size and held-snapshot sweeps.

## Testing

Use a small key domain to force repeated splits, merges and page reuse. At every step check key order, separator ranges, equal leaf depth, page capacity and no multiply allocated page. A reachable/free intersection is a failure even if current reads still pass.

Fault-inject page, metadata and sync operations with a history oracle. Test a crash during reopen/recovery. Use temporary files for process-level integration. From `projects/btree/`:

```bash
go test -race ./...
go vet ./...
go test -run '^$' -bench . -benchmem
```

## Measurement

In `REPORT.md`, record tree height, page occupancy distribution, page reads, copied data/branch/allocator pages, bytes written, commit latency, current/recovery-root/reader-retained bytes and recovery time. Compare batches of 1, 16 and 256, ordered versus random updates, fixed versus variable values and point versus range reads.

Match durability, cache budget, key/value stream, batch semantics and maintenance accounting with `minikv`. Report which work is coalesced within one commit. Do not compare one tree transaction per request with large LSM batches and call the difference an inherent property of the index families.

## Definition of done

- [ ] Page/tree invariants and every guarantee verified by named tests
- [ ] Root publication and page-reuse proof in `DESIGN.md`
- [ ] Short writes, corruption, sync errors and crash/recovery cuts covered
- [ ] Deletion, merges and root collapse work after reopen
- [ ] Pinned snapshots and both recovery roots survive reclamation
- [ ] Race/vet clean; checkpoint restores independently
- [ ] `REPORT.md` includes physical work and a matched comparison with `minikv`

## Interview perspective

Explain a leaf split all the way to durable acknowledgment, then show why the old reader remains valid. Use your batch-locality measurements to challenge an overly broad claim about B-tree write amplification.
