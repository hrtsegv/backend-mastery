---
title: "A reader needs a version and a lifetime"
description: "Separate page latches from logical isolation, and coordinate immutable read views, sequence visibility and reclamation without a use-after-retirement gap."
---

# A reader needs a version and a lifetime

A read loads the current file-set pointer. Compaction swaps that pointer and deletes an old file. The reader then opens the old filename and fails. Every pointer access was atomic, and the race detector reports nothing.

Publication answers which version a reader should use. Reclamation answers how long that version's resources remain usable. [Go's memory model](../04-go-runtime/08-atomics-and-the-memory-model.md) and [concurrency patterns](../05-go-concurrency/05-synchronization-strategy.md) are prerequisites; this chapter applies them to engine resources that garbage collection does not manage.

## Predict first

Does `atomic.Pointer` keep an SSTable file alive after its Go descriptor object is reachable? If a reader increments a reference count after loading the pointer, can deletion already have happened between those two actions?

## Physical safety and logical visibility differ

**[Common practice]** A *latch* protects a short-lived physical invariant such as a page's slots during modification. A transaction lock or visibility rule protects a logical operation over time. Terminology varies by engine, so explain what is protected and for how long.

Two individually race-free page reads can still observe incompatible generations. Locking a page does not make a multi-key batch atomic. Conversely, selecting a logical snapshot sequence does not prevent a referenced file from being removed.

For a simple single-writer engine, write the obligations explicitly:

| Object | Owner / protection | Publication boundary | Reclamation condition |
|---|---|---|---|
| Mutable memtable | Writer coordinator plus read synchronization | Entire batch installed; visible sequence advanced | Frozen and replaced, with readers handled |
| Immutable memtable | Immutable records, pinned view | Published with its WAL/sequence relationship | No reader or flush/recovery requirement |
| SSTable file set | Version manager | One committed membership transition | No pinned version or recovery/backup dependency |
| WAL queue buffers | Writer owns accepted copies | Admission transfers/copies ownership | Writer done; caller cancellation alone is insufficient |

**[Guaranteed — proposed project invariant]** Acquiring a read view atomically selects the visible sequence, memtable set and file-set version needed for that sequence, while pinning their lifetime. Do this under a short metadata mutex initially. A load-then-pin sequence is insufficient unless an additional hazard/epoch protocol closes the gap.

## Run a forced lifetime interleaving

From `projects/labs/`:

```bash
go run ./07-storage-engines/versionlab
go test -race ./07-storage-engines/versionlab
```

Actual deterministic output, Go 1.26.6:

```text
held view=1:old current=2:new reclaimed-while-pinned=0
reclaimed-after-release=1
```

**[Implementation detail — versionlab]** A short manager mutex protects selection and reference increments. A reader retains an immutable generation while a writer publishes another. Cleanup counts a retired generation only after its references reach zero. The test uses a channel to force publication before reclamation checks; it does not sleep and hope to hit the race. The model does not open files or implement a durable engine.

The Go pointer keeps the object reachable, but a file unlink/reuse decision belongs to the engine. Closing a mapped region or reusing a disk page can invalidate the resource while its wrapper remains alive. GC is not a filesystem lifetime manager.

For real reads, pin under the metadata lock, release that lock, perform I/O, then release the pin. When publishing a new version, retire the old one and enqueue cleanup only when every relevant pin is gone. Include iterator, checkpoint and backup references, not only point reads. Define `Close` behavior: reject new operations, wait with a bound for readers, and report leaks rather than silently invalidating them.

## Lock-free readers still require a writer protocol

**[Implementation detail — LevelDB 1.23 skip list]** Its [source contract](https://github.com/google/leveldb/blob/1.23/db/skiplist.h) requires external synchronization for writes, while readers can traverse safely under its publication and allocation-lifetime assumptions. “A skip list supports concurrent reads” does not imply arbitrary concurrent writers or immediate node reclamation.

A Go memtable can begin with a single writer and an `RWMutex`, then progress to immutable structures when profiles justify the complexity. If publishing nodes through atomics, initialize everything readers can reach before publication and never mutate supposedly immutable fields afterward. For an arena, keep the whole arena alive while any reader can retain its nodes.

## MVCC is version selection, not the whole transaction system

**[Guaranteed — this module's snapshot rule]** A read at sequence `S` selects the newest version whose sequence is at most `S`; a selected tombstone means absent. It uses one sequence for the whole read view. This gives a stable historical view in the proposed engine, but does not by itself provide serializable multi-writer transactions or enforce application constraints. Module 08 will develop those distinctions.

Compaction must preserve versions needed by snapshots. A safe conservative rule retains every version newer than the oldest live snapshot and the newest version at/below that snapshot. This can over-retain when there are few actual snapshot sequences. Optimize only after tests specify what each live reader can observe.

A snapshot may pin a large fraction of historical data even while holding little Go memory. Track oldest snapshot age/sequence, pinned file bytes and pending-reclaim bytes. Memory-only leak dashboards will miss this capacity leak.

## What breaks this design?

At 10× readers, one metadata mutex may contend, but first keep I/O and callbacks outside it. At 100× versions, linear scans of all pinned generations may become expensive; use a measured epoch/refcount design if needed. Those changes must retain the atomic selection-plus-pin invariant.

For compaction, select and pin inputs under the lock, perform expensive reads/writes outside it, then validate that the planned membership change is still compatible before installing it. Conflicting work can be retried or serialized; temporary output can become an orphan. Installing results against a stale version without validation is a logical race.

For B-tree page latching, define one acquisition order and a split/restart protocol. Holding an ancestor while waiting indefinitely on a child can deadlock or block the tree. The optional project deliberately starts with one writer and immutable reader roots so persistence and reclamation can be verified before adding fine-grained write concurrency.

## Exercises

1. **Debugging.** Draw the load-pointer / increment-refcount / delete-file interleaving. Explain why an atomic count alone does not close the selection gap.
2. **Implementation.** Extend `versionlab` with two readers, three publications and a backup pin. Test that only generations with no remaining dependencies are reclaimed.
3. **Design.** Define read-view acquisition while a batch is durable in the WAL but only partly installed in the memtable. Which sequence may a reader receive?
4. **Performance.** Measure metadata-lock wait time separately from table read time. State the evidence needed before replacing the simple mutex with an epoch scheme.

## Summary

Race freedom, logical visibility and resource lifetime are separate obligations. Pin a coherent view before leaving the selection boundary, preserve its data through I/O, and reclaim only after every reader/recovery dependency ends.

## Further reading

- [LevelDB 1.23 skip list](https://github.com/google/leveldb/blob/1.23/db/skiplist.h) — Google (type: source). Read the concurrency/lifetime contract before the insertion algorithm.
- [bbolt transaction source](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) — etcd (type: source). Trace transaction lifetime alongside the page publication studied in Chapter 5.
