---
title: "Project P2.3 · minikv, an LSM engine you can explain"
sidebar_label: "Project: minikv"
description: "Build a durable ordered KV engine with WAL-backed batches, SSTables, Bloom filters, leveled compaction, snapshots and a checked recovery history."
---

# Project P2.3 · minikv, an LSM engine you can explain

**Module:** 07 · Storage Engines · **Level:** 2 · **Builds on:** [P2.2 WAL](./11-project-wal.md) · **Code:** `projects/minikv/`

## Why are we building this?

The engine will become the state machine beneath later replication work. Before distributing it, you must establish that its own writes, read views and cleanup are correct across crashes. The goal is a small engine whose byte movement and failure behavior you can account for.

## What concepts does it teach?

- WAL-backed atomic batches and separate durable/visible sequence boundaries.
- Versioned memtables, sorted tables, bounds/indexes, checksums and Bloom filters.
- Leveled compaction, tombstone retention, reader pins and durable manifest membership.
- Amplification measurement, maintenance backpressure, recovery and consistent checkpoints.

## What are we deliberately NOT implementing?

No SQL, distributed consensus, concurrent multi-writer transactions, serializable isolation, general-purpose query planner or production-equivalent performance. One coordinator orders writes; one compactor initially suffices. Use the earlier WAL project rather than embedding an unrelated log whose guarantees you cannot explain.

## What assumptions are we making?

The local Linux persistence assumptions from P2.2 apply. Keys are nonempty byte strings ordered lexicographically, with declared key/value/batch-size limits checked before admission. Reads distinguish absent from I/O/corruption errors. The directory has one process owner. Persistent formats identify the database, file, comparator, hash/codec and version.

## What would break at larger scale?

L0 overlap increases read candidates; compaction consumes bandwidth and temporary space; snapshots retain old versions/files. At 10× ingestion, bound debt before memory or disk exhaustion. At 100× data, index/filter memory, recovery time and scan merge width matter. Report the limit you actually reach.

## How could we evolve it?

The replicated KV project can apply ordered commands to this engine. Later add value separation, more compaction parallelism, adaptive filters or a block cache after measuring. A network wrapper must not be mistaken for a stronger storage contract.

## Specification

Interface fragments:

```go
type Op struct {
    Key, Value []byte
    Delete     bool
}
type Batch []Op

type View interface {
    Sequence() uint64
    Get(context.Context, []byte) (value []byte, found bool, err error)
    Scan(context.Context, []byte, []byte, func(key, value []byte) error) error
    Close() error
}

type DB interface {
    Write(context.Context, Batch) (sequence uint64, err error)
    Snapshot() (View, error)
    Checkpoint(context.Context, string) error
    Stats() Stats
    Close(context.Context) error
}
```

`Open(dir, Options)` validates/replays before serving. `Write` defaults to durable group commit through P2.2. One batch receives one monotonically increasing sequence; multiple operations on the same key use last-operation-wins within that batch, canonicalized before publication. Readers see either the complete old state or complete new batch state. They never receive an intermediate sequence inside a batch.

`Snapshot` atomically captures visibility and pins needed resources. `Get` returns an owned copy. `Scan` is start-inclusive, end-exclusive, with a nil end meaning unbounded; callback slices are borrowed for that invocation only. Results contain each visible user key once, in comparator order, suppressing tombstones. Callback/cancellation errors stop the scan and do not leak its pins.

`Checkpoint` creates a self-contained, restorable directory at a defined sequence boundary. It must include the required WAL suffix or first flush the selected state, and must not publish an incomplete checkpoint as complete. No full online backup scheduler is required.

### Guarantees

**[Guaranteed — project contract under P2.2's storage assumptions]**

| Guarantee | Named verification |
|---|---|
| Durable successful batch survives restart; uncertain later batches may survive | `TestRecovery_AcknowledgedHistory` |
| Atomic batch visibility including repeated keys | `TestBatch_NoPartialView` |
| Stable snapshot through flush/compaction | `TestSnapshot_ConcurrentMaintenance` |
| Ordered, unique, visible scan results | `TestScan_ReferenceHistory` |
| No false-negative filter result for persisted table keys | `TestBloom_RoundTripAndReopen` |
| Committed manifest never references nondurable outputs | `TestFlushAndCompact_AllCrashCuts` |
| Deletes do not resurrect, including partial compaction | `TestTombstone_OlderOutsideInput`, `TestTombstone_OldSnapshot` |
| Referenced files are not reclaimed early | `TestReclaim_PinnedViewAndCheckpoint` |
| Missing/corrupt committed table is an error | `TestOpen_RejectMissingOrCorruptDependency` |
| Recovery and cleanup can be interrupted and retried | `TestRecovery_IdempotentCuts` |
| Checkpoint restores to its declared logical boundary | `TestCheckpoint_RestoreReference` |
| Resource bounds engage before exhaustion | `TestBackpressure_ImmutableAndL0Bounds` |

## Design

Write `DESIGN.md` with four state transitions: durable write publication, flush installation, compaction installation and reclamation. For each, specify the durable root, reader-visible root, pins and error outcome. Include one table of which component owns each goroutine and stops it.

Use internal ordering `(user key ascending, sequence descending, type)`. Retain versions required by all live snapshots. A mutable sorted structure may be lock-protected initially; freezing makes it immutable. Bound the count and bytes of frozen memtables. Choose a target data-block size and a hard maximum for single-entry blocks; explicitly handle values larger than the target instead of overflowing the format.

L0 files may overlap. Require disjoint user-key ranges within every later level; do not split versions of one user key across adjacent files in the same level. Start with bounded L0-to-L1 compaction, then add repeated leveled propagation and size limits so the experiment can reach more than two levels.

The manifest records a complete edit: outputs installed, inputs removed and the covered WAL boundary. Publish it only after output content and names are durable. Publish the corresponding memory version coherently. Retire inputs after membership publication, but unlink only after every reader/checkpoint pin ends. Keep tombstones until both coverage and snapshot conditions permit removal.

`Stats` must include logical bytes accepted, WAL bytes, flush output bytes, compaction input/output bytes, per-level file/byte counts, current live bytes or an explicitly labeled estimate, temporary-output bytes, pending maintenance bytes, pinned/obsolete bytes, oldest snapshot and write stalls. Counters must name their boundaries; do not call host writes “flash writes.”

## Build guide

1. **Reference semantics and memtable.** Use a slow in-memory history model as the oracle. Implement batch canonicalization, sequences and stable views before storage. Force concurrent publication with test barriers.
2. **WAL integration.** Encode one batch per record. Reopen from history and test unknown outcomes after admitted cancellations. Align WAL record bounds with batch bounds.
3. **SSTables.** Implement sorted blocks, checksums, index/footer and bounded readers. Round-trip keys containing arbitrary bytes, boundary-sized records and multiple versions. Only then add persisted Bloom filters and a stable hash identifier.
4. **Flush and manifest.** Implement one frozen table and then a bounded queue. Crash after each content/name/manifest transition. Reject dangling dependencies; ignore/report orphans rather than importing them.
5. **Point/range reads.** Merge across mutable/frozen tables and pinned SSTable versions. Test missing keys, deletes and old snapshots. Report table probes for misses separately from returned bytes.
6. **Leveled compaction.** Implement overlap selection, merge, snapshot-safe retention, atomic installation and delayed reclaim. Add bounded propagation to deeper levels. Test debt and temporary-space admission before tuning.
7. **Checkpoint and sustained load.** Restore a checkpoint independently. Run sustained mixed traffic through repeated flush/compaction cycles and a maintenance drain. Compare with the optional B-tree only at matched contracts.

## Testing

Every durability fault case uses P2.2's fake disk extended to tables, manifest and directory operations. An independent operation history tracks durable successes and possible unacknowledged operations; a recovered delete can supersede an earlier acknowledged put. Compare full ordered contents and snapshot results, not only key count.

Include all byte-boundary truncations on short formats, malformed handles, missing outputs, unknown format identifiers, sync errors, no-progress writes and crashes during recovery. Seed property tests with repeated updates/deletes on a tiny key domain to force collisions in logical histories ([Module 18](../18-testing/05-properties-and-models.md#how-many-keys) measures how much this matters). Add child-process kill/reopen tests as process-crash evidence. Run from `projects/minikv/`:

```bash
go test -race ./...
go vet ./...
go test -run '^$' -bench . -benchmem
```

## Measurement

In `REPORT.md`, describe key/value sizes, entropy, key distribution, live cardinality, overwrite/delete mix, batch size, durability, memory budget, cache state and duration. Test point hits/misses, 100-key ranges, large scans, uniform writes and a hot overwrite set. Include a held snapshot as a separate workload.

Measure caller p50/p99, durable throughput, queue/stall time, recovery time, table probes, WAL/flush/compaction bytes, retained/current/peak temporary bytes and oldest-snapshot age. Report ingestion **and** maintenance drain, over multiple maintenance cycles. State when the engine cannot sustain the offered rate and how admission responds.

## Definition of done

- [ ] API and every guarantee above verified against the independent history model
- [ ] P2.2 durability and error contracts preserved through integration
- [ ] Multi-level compaction, snapshot-safe tombstones and delayed reclamation
- [ ] Corruption rejected explicitly; recovery/cleanup interruption tested
- [ ] Self-contained checkpoint restored and compared at its declared sequence
- [ ] Race/vet clean; bounded goroutines, memory queues, L0 and temporary space
- [ ] `DESIGN.md` records publication and lifetime protocols; `REPORT.md` accounts for the full work lifecycle

## Interview perspective

Explain one write through durable acknowledgment, flush, compaction and eventual reclamation. Then show a deleted-key history that would resurrect under an incorrect compaction rule. A measured amplification budget and a reproducible crash counterexample make this a systems project rather than a map with files.
