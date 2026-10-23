---
title: "Project P2.4 · A copy-on-write B+ tree"
sidebar_label: "Project: B+ tree (optional)"
description: "Build an optional page-based ordered store with durable root publication and pinned readers, then compare its physical work with minikv under matched contracts."
---

# Project P2.4 · A copy-on-write B+ tree

**Module:** 07 · Storage Engines · **Level:** 2 · **Builds on:** [B-tree protocols](./05-btrees.md), [P2.3's contracts](./12-project-minikv.md) · **Recommended, optional** · **Code:** `projects/btree/`

## Why are we building this?

A one-key update succeeds, but recovery selects a root whose leaf was overwritten for a newer transaction. The lookup algorithm was correct; the page lifecycle was not. Build a small alternative to `minikv` so you can prove that lifecycle and compare copied tree paths with compaction output under the same workload and persistence contract.

## What concepts does it teach?

Page layout, byte-based splitting, balanced navigation, copy-on-write paths, root generations, safe page reuse and snapshot lifetime. It also teaches how much work “update one value” performs under different locality and batching patterns.

## What are we deliberately NOT implementing?

No SQL, secondary indexes, concurrent writers, in-place-page WAL protocol or production-grade mmap machinery. Use explicit `ReadAt`/`WriteAt` initially. Start without leaf sibling links; a cursor tied to one root navigates with a parent stack, avoiding unversioned links crossing COW generations.

## What assumptions are we making?

The same local Linux sync assumptions as [P2.2](./11-project-wal.md). One process and one writer own the file. Keys/comparator and batch/snapshot semantics match [P2.3](./12-project-minikv.md) so the comparison is meaningful. Pages and metadata are checksummed and bounded; ordinary page writes are not assumed atomic.

The crash model permits partial or reordered persistence of unsynced writes, but previously durable bytes outside the writes' ranges remain intact. Put metadata slots on separate reserved pages and constrain each metadata write to its own slot. Arbitrary later corruption of durable storage is a separate case; two slots and checksums cannot prove that no acknowledged generation was lost.

## What would break at larger scale?

Tiny random updates copy paths and modify allocation state; poor occupancy inflates space. Long snapshots pin old pages. At 10× update rate, commit barriers or allocator work can dominate. At 100× data, tree/cache locality and restore time become constraints. A grow-only file is a useful milestone, not the completed reclamation design.

## How could we evolve it?

Add a measured page cache, bulk loading, overflow values, prefix-truncated separators or finer-grained concurrency. An in-place-plus-WAL variant is a later comparison exercise, not a shortcut that inherits COW's proof.

## Specification

Expose an adapter with P2.3's `Write`, `Snapshot`, ordered `Get`/`Scan`, `Checkpoint` and `Close` semantics, plus tree-specific `Stats` as listed under Measurement. One batch is atomic and durable on successful write. If batching several caller requests into one root commit, preserve each request's ordering and unknown-outcome rules and record the policy in measurements. Persist the highest included batch sequence as well as the root generation; they need not advance at the same rate when requests share a commit. Resume batch sequence allocation above that recovered boundary.

Choose a page size, maximum key/value sizes and an oversized-value policy before coding. A slotted page is one reasonable design: format/type/generation/identity header, cell offsets, encoded cells and checksum. Branch separators and child page IDs must partition the key space; leaves contain ordered key/value entries. Split by encoded bytes, not key count. Empty trees and root collapse after deletion have explicit representations.

### Creation and open

Distinguish creating a new database from opening an existing one. Initialize the empty tree, allocation state and metadata, sync the file, then make its pathname durable before acknowledging writes. **[Guaranteed — Linux API boundary]** File sync alone does not guarantee persistence of the containing directory entry; [directory synchronization is separate](https://man7.org/linux/man-pages/man2/fsync.2.html). Include any newly created parent-directory entries in this publication protocol. An existing empty, truncated or invalid file is an initialization/corruption error, never permission to silently create a replacement database.

### Root commit protocol

**[Guaranteed — required project invariant under the declared crash model]** A root made recoverable by successful commit refers only to durable, structurally valid pages, and no page needed by a possible recovery root or live reader is reused.

Reserve two fixed metadata pages with generation, visible batch sequence, root ID, allocation bound, persistent freelist root if used, page size, format/database identity and checksum:

1. Build modified paths as new pages; keep the previous committed roots intact.
2. Write all new data and allocator pages, checking short writes and errors.
3. Sync the file so those dependencies are durable.
4. Write the inactive metadata slot with the next generation and root.
5. Sync again, then publish the root to new readers and acknowledge the batch.

Recovery validates both metadata slots and selects the highest valid generation. Bound page IDs and offsets before reading, and validate its reachable tree and allocator state before serving requests. If that selected metadata is valid but a dependency is missing or corrupt, return corruption; silently trying an older tree could discard acknowledged writes. Falling back when an interrupted metadata write leaves its slot invalid is allowed under the declared crash model. If neither slot is valid, return corruption. A checksum detects many partial writes; it is not a guarantee against arbitrary coordinated corruption or later damage to an acknowledged root.

A complete new metadata slot may persist before the second sync returns or before its reply is delivered. Recovery may therefore include an unacknowledged batch; it must preserve all acknowledged history under the crash model. After a write/sync error, poison the writer and require explicit recovery rather than reuse pages on the assumption that the failed batch is absent.

After a process-only crash without a preceding I/O error, readable metadata may still be in the kernel's volatile cache. Recovery must validate and synchronize the selected state before accepting writes or reclaiming pages based on that selection. Following an I/O error, another successful sync alone does not establish repair; use the separate [error-recovery discipline](./02-durability-protocols.md).

Both root slots matter for reclamation. Conservatively retain every page reachable from either valid slot as well as reader/checkpoint pins; reclaim only after those dependencies disappear. A more aggressive design needs a written proof of which root recovery can still select. Persist the allocator's state atomically with root publication; a stale freelist must not offer a live page for reuse.

In particular, a page used only by the older slot is still protected while the transaction replacing that slot writes its new pages. Under this conservative policy, make it eligible for a later transaction only after the replacement commit is durable and its last reader/checkpoint pin ends. Include allocator pages themselves in the protected reachability sets.

### Checkpoint publication

**[Guaranteed — required project contract]** A checkpoint restores the captured sequence even if writers commit and reuse other pages during the copy. Capture and pin one root, sequence and allocation bound together. Copy its protected pages to a separate file and generate destination metadata and allocator state for that captured view; every root the destination can select must have all its dependencies. Do not copy the changing live metadata slots, or hard-link the live database file: later in-place slot writes and page reuse would change that same file.

Validate the destination, sync its contents, and publish its completed name/descriptor with the required directory barriers. Until publication it remains an incomplete artifact. A simpler first implementation may pause writers throughout the copy, with that stall included in measurements. [bbolt v1.4.3's `Tx.WriteTo`](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) is a source-reading example of generating metadata from a pinned transaction; the project's durable destination-publication contract still needs its own protocol.

### Guarantees and tests

| Guarantee | Named test |
|---|---|
| Search/scan matches an independent ordered map through inserts/deletes | `TestTree_ReferenceOperations` |
| Every reachable tree is balanced and pages route correctly | `TestTree_CheckInvariantsAfterEveryMutation` |
| Variable-length split respects byte capacity | `TestSplit_ByteOccupancy` |
| Creation persists content and pathname before success | `TestCreate_AllCrashCuts` |
| Every modeled commit cut preserves acknowledged history; uncertain batches may survive | `TestCommit_AllCrashCuts` |
| Grouped batches retain their logical sequence boundary across reopen | `TestCommit_GroupedSequencesAfterReopen` |
| Recovery selects valid metadata without hiding damaged dependencies | `TestOpen_MetadataSelection`, `TestOpen_RejectCorruptSelectedRoot` |
| Damaged page/identity is rejected | `TestRead_RejectCorruptPage` |
| A pinned reader retains its exact generation | `TestSnapshot_ConcurrentRootChange` |
| No live/recovery-root page can be reused, including during slot replacement | `TestFreeList_ReachabilityAndPins` |
| Failed write/sync blocks later durable success | `TestCommit_PoisonedAfterError` |
| Checkpoint restores its declared view during writes/reuse and interrupted publication | `TestCheckpoint_RestoreReference`, `TestCheckpoint_AllCrashCuts` |

## Design

Before implementation, document page offsets, checksum coverage, separator equality, root exceptions, split/merge occupancy and the complete commit timeline in `DESIGN.md`. Mark every page that a reader can reach in a diagram for two successive generations. Show which become retired and which still have root-slot or reader dependencies.

Use one writer and short metadata locking for reader selection/pinning. Reads may perform I/O outside the selection lock while their generation remains pinned. Do not infer that an old page may be overwritten because its Go object is still reachable. Start with append-only allocation, then introduce reuse only after a reachability checker can identify every protected page.

## Build guide

1. **Page codec.** Bounded encode/decode with corrupted length/offset/checksum tests. Keep raw file I/O separate from ordering logic.
2. **Balanced in-memory page graph.** Implement search, byte-based split and root growth; verify invariants after every operation against a reference map.
3. **Persistent COW insertion.** Establish durable database creation, then append new paths and publish two-slot metadata with the two sync phases. Inject short writes and crash cuts before adding deletion.
4. **Cursor and snapshots.** Traverse with a parent stack tied to one pinned root. Test scans while new roots are committed.
5. **Deletion and occupancy.** Implement a stated redistribution/merge policy and root collapse. Stress variable keys and repeated insert/delete cycles.
6. **Reclamation and allocator persistence.** Add generation-safe reuse, including both metadata roots and all readers. Reopen after interrupted reclamation and compare the reachable/free sets.
7. **Checkpoint and comparison.** Build a checkpoint from its captured root and restore independently while the source advances through commits and page reuse. Run the same workload generator/contracts as `minikv`; include locality, batch-size and held-snapshot sweeps.

## Testing

Use a small key domain to force repeated splits, merges and page reuse. At every step check key order, separator ranges, equal leaf depth, page capacity and no cycles or duplicate child ownership within one tree. Sharing immutable pages between different roots is expected. A protected-reachable/free intersection is a failure even if current reads still pass.

Fault-inject page, metadata, namespace and sync operations with an independent admitted/acknowledged-history oracle. Include complete metadata persistence before acknowledgment, a torn inactive slot, a valid newest slot with a corrupt child, and a crash during reopen/recovery. Use temporary files for process-level integration. From `projects/btree/`:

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
- [ ] Durable creation and recovery distinguish interrupted writes from damaged selected-root dependencies
- [ ] Short writes, corruption, sync errors and crash/recovery cuts covered
- [ ] Deletion, merges and root collapse work after reopen
- [ ] Pinned snapshots and both recovery roots survive reclamation
- [ ] Race/vet clean; checkpoint restores independently
- [ ] `REPORT.md` includes physical work and a matched comparison with `minikv`

## Interview perspective

Explain a leaf split all the way to durable acknowledgment, then show why the old reader remains valid. Use your batch-locality measurements to challenge an overly broad claim about B-tree write amplification.

## Further reading

- [Transaction commit and snapshot copy](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) — etcd, bbolt v1.4.3 (type: source). Compare `Commit`, `writeMeta` and `WriteTo` with your root and checkpoint protocols.
- [fsync(2)](https://man7.org/linux/man-pages/man2/fsync.2.html) — Linux man-pages (type: docs). Separate file-content persistence from namespace publication.
