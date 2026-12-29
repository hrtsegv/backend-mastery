---
title: "A reader needs a version and a lifetime"
sidebar_label: Concurrency in the engine
description: "Separate page latches from logical isolation, and coordinate immutable read views, sequence visibility and reclamation without a use-after-retirement gap."
---

# A reader needs a version and a lifetime

A read loads the current file-set pointer. Compaction swaps that pointer and deletes an old file. The reader then opens the old filename and fails. Every pointer access was atomic, and the race detector reports nothing.

Publication answers which version a reader should use. Reclamation answers how long that version's resources remain usable. [Go's memory model](../04-go-runtime/08-atomics-and-the-memory-model.md) and [concurrency patterns](../05-go-concurrency/05-synchronization-strategy.md) are prerequisites; this chapter applies them to engine resources that garbage collection does not manage.

:::tip[Predict first]
Does `atomic.Pointer` keep an SSTable file alive after its Go descriptor object is reachable? If a reader increments a reference count after loading the pointer, can deletion already have happened between those two actions?
:::

## The gap between loading and pinning

This is the opening bug as code. Every access to shared memory is atomic:

```go
// FLAWED: do not copy
func (e *engine) acquire() *version {
    v := e.current.Load() // (1) learn which version to use
    v.refs.Add(1)         // (2) tell the engine that we are using it
    return v
}
```

Between (1) and (2), the compactor can publish a new version, see that the old one has `refs == 0`, and delete its files. The reader then pins a version that is already gone. No memory was raced on, so the race detector has nothing to report.

The fix is to make choosing and pinning a single step. From `projects/labs/07-storage-engines/versionlab`:

```go
func (e *engine) acquire() *version {
    e.mu.Lock()
    defer e.mu.Unlock()
    e.current.refs++ // choose and pin under one lock
    return e.current
}

func (e *engine) reclaim() int {
    e.mu.Lock()
    defer e.mu.Unlock()
    n := 0
    live := e.versions[:0]
    for _, v := range e.versions {
        if v.retired && v.refs == 0 {
            n++ // replaced, and nobody is using it: its files may go
        } else {
            live = append(live, v)
        }
    }
    clear(e.versions[len(live):])
    e.versions = live
    return n
}
```

The mutex is held for a few instructions and never during I/O. `reclaim` takes the same lock, so it can never see a version that has been chosen but not yet counted.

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

## The buffer pool: the same problem for pages

An engine that updates pages in place cannot leave caching to the kernel, for the reasons in [Chapter 2](./02-durability-protocols.md). It keeps its own **buffer pool**: a fixed number of page-sized slots called frames, and a table that says which page is in which frame. Each frame needs four pieces of state:

| State | Question it answers |
|---|---|
| Page number | Which page is this? |
| **Pin count** | Is anyone using this frame? It must not be reused while the count is above zero. |
| **Latch** (shared or exclusive) | May I read or change the bytes right now? |
| Dirty flag and log position | Must it be written before reuse, and which log record must be durable first? |

The pin and the latch are this chapter's two ideas again. The pin controls **lifetime** and the latch controls **access**. **[Implementation detail — PostgreSQL 18]** Its [buffer manager notes](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/storage/buffer/README) make the same split. A pin may be held for a long time, for example while a scan works through a page. A content lock should be held only briefly, and you must hold a pin before you may take one.

A read goes like this:

1. Look the page up in the table, under the table's lock. If it is there, pin the frame, release the lock, and take the latch.
2. If it is not there, choose a frame to evict. It must be unpinned. If it is dirty, write it out first, and **before that make the log durable up to the frame's log position**. This is the WAL rule from [Chapter 3](./03-write-ahead-log.md), enforced at the one place where a page can leave memory.
3. Enter the new page in the table *before* reading it from disk, marked as loading. A second reader who wants the same page then finds the entry and waits, instead of loading a second copy into another frame. Two copies of one page would mean lost updates.

Choosing the victim is a caching problem with a twist: one large scan can push out everything useful. **[Implementation detail]** PostgreSQL 18 uses a clock sweep and gives large scans a small ring of frames to recycle. [InnoDB in MySQL 8.4](https://dev.mysql.com/doc/refman/8.4/en/innodb-buffer-pool.html) puts newly read pages in the middle of its LRU list rather than at the front, so a page must be used again to earn a long stay.

The hottest frame is the root page, which every lookup touches. Even a shared latch writes to memory to count its readers, so many cores contend for one cache line ([Module 04](../04-go-runtime/02-memory-layout.md) measured the effect). Copy-on-write engines avoid this, because their readers take no page latches at all.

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

1. **Debugging.** Someone fixes the flawed `acquire` by loading the pointer again after the increment and retrying if it changed. Draw the interleavings. Is the result safe if `reclaim` checks the count and deletes files without a lock? What if file numbers can be reused?
2. **Implementation.** Extend `versionlab` with two readers, three publications and a backup pin. Test that only generations with no remaining dependencies are reclaimed.
3. **Design.** Define read-view acquisition while a batch is durable in the WAL but only partly installed in the memtable. Which sequence may a reader receive?
4. **Performance.** Measure metadata-lock wait time separately from table read time. State the evidence needed before replacing the simple mutex with an epoch scheme.

## Common misconceptions

- **"The race detector is clean, so it is correct."** It checks memory accesses. Deleting a file that someone is about to open is not a memory access.
- **"The garbage collector handles lifetime."** It keeps the Go object alive. It knows nothing about the file or page that the object describes.
- **"A latch and a lock are the same thing."** A latch protects bytes for microseconds, and the engine takes it for its own use. A transaction lock protects a logical row for as long as the transaction runs.
- **"Snapshots are free."** Holding one is. What it prevents the engine from deleting is not.

## Interview perspective

"How do readers avoid blocking writers in a storage engine?" A weak answer says "MVCC" and stops. A strong answer separates three things: how a reader chooses its version, how it keeps that version alive, and when the engine may delete it. Then it names the cost, which is that one forgotten reader can hold disk space indefinitely. Expect to be asked how you would find that reader in production.

## Solution to the prediction

**No.** `atomic.Pointer` keeps the Go object reachable, so the garbage collector will not free the descriptor. The SSTable file belongs to the engine, which can delete it at any time. The descriptor then describes a file that no longer exists.

**Yes, the deletion can already have happened.** Between loading the pointer and incrementing the count, the count is still zero, and zero is exactly what tells the compactor that the file is free to go. Choosing a version and pinning it must be one indivisible step.

## Summary

Race freedom, logical visibility and resource lifetime are separate obligations. Pin a coherent view before leaving the selection boundary, preserve its data through I/O, and reclaim only after every reader/recovery dependency ends.

## Further reading

- [LevelDB 1.23 skip list](https://github.com/google/leveldb/blob/1.23/db/skiplist.h) — Google (type: source). Read the concurrency/lifetime contract before the insertion algorithm.
- [bbolt transaction source](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go) — etcd (type: source). Trace transaction lifetime alongside the page publication studied in Chapter 5.
