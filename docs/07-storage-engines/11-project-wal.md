---
title: "Project P2.2 · A recoverable write-ahead log"
sidebar_label: "Project: write-ahead log"
description: "Build a segmented, checksummed Go log with explicit durability modes, bounded group commit, conservative recovery and fault-injected lifecycle tests."
---

# Project P2.2 · A recoverable write-ahead log

**Module:** 07 · Storage Engines · **Level:** 2 · **Builds on:** [framing and commit](./03-write-ahead-log.md) · **Code:** `projects/wal/`

## Why are we building this?

A durable append is the foundation reused by the LSM store, job queue, replicated history and capstone. You need to be able to identify its exact acknowledgment boundary and explain recovery at every interrupted step. A wrapper around `os.WriteFile` does not expose those decisions.

## What concepts does it teach?

- Framing, bounded decoding, checksums, sequence identity and prefix recovery.
- Bounded ownership, cancellation after admission, group commit and uncertain outcomes.
- Segment creation, sealing, rotation, prefix reclamation and directory persistence.
- Fault injection with a history oracle, plus durability-aware measurement.

## What are we deliberately NOT implementing?

No replication, transaction isolation, network protocol or general repair of corrupt history. One process owns the directory and one coordinator orders appends. Each logical record is atomic to recovery; a multi-operation transaction must be encoded as one record by its caller.

## What assumptions are we making?

Target Go 1.26.6 and a local Linux filesystem supporting the [sync/rename contract](./02-durability-protocols.md). Successful synchronization is honored by the storage stack. Do not claim survival of losing the device. Readers use the log API; external modification of an open directory is unsupported. Record and queue sizes have hard configured bounds.

## What would break at larger scale?

A single writer limits ordering throughput; retained segments limit space and recovery time. At 10× request rate, queueing can dominate sync latency. At 100× retained bytes, replay can exceed restart objectives. Measure those thresholds rather than replacing the single writer preemptively.

## How could we evolve it?

Add sparse sequence indexes, checkpoints, value separation or partitioned logs. Replication must later distinguish appended, locally durable and committed positions. Preserve the log's local contract before adding a distributed one.

## Specification

Expose a small Go API; these are interface fragments, not a complete implementation:

```go
type Position struct {
    Sequence uint64
    Segment  uint64
    Offset   int64
}

type Record struct {
    Position Position
    Payload  []byte
}

type Log interface {
    Append(context.Context, []byte) (Position, error)
    Sync(context.Context) (Position, error)
    Replay(func(Record) error) error
    DiscardBefore(sequence uint64) error
    Close(context.Context) error
}
```

`Open(dir, Options)` validates the format and recovers before accepting appends. Return typed/classifiable errors for corrupt history, unhealthy writer, closed log, record too large and admission overload. Define payload ownership: the API copies accepted payloads, and a replay callback may not retain borrowed bytes unless it copies them.

Modes are fixed per open instance:

| Mode | Append success means | Sync behavior |
|---|---|---|
| Sync each append | Complete record and required namespace state durable | Usually no additional pending work |
| Group commit | Same durable promise, shared barrier | Barrier for earlier admitted work |
| Buffered / periodic | Complete frame written through the file API, with application buffers flushed; **not durable success** | Establishes durable high-water position for earlier admitted work |

Periodic synchronization is best effort under stalls; do not advertise a hard loss-window bound. `Close` stops admission, drains admitted work within its budget, performs final synchronization on successful close and releases resources. On timeout/error, report uncertainty and require recovery. No goroutine may survive a completed close.

`DiscardBefore` removes only whole segments strictly below a safe boundary. The caller must first durably establish a checkpoint that covers that history and release any readers depending on it. Document this precondition; a bare sequence number cannot prove an external checkpoint exists. The operation must be idempotent across partial deletion and restart and must not reuse old segment identifiers.

### Guarantees

**[Guaranteed — project contract, conditional on the stated storage assumptions]**

| Guarantee | Required test/evidence |
|---|---|
| Successful durable append survives modeled crash | `TestDurableAppend_AllCrashCuts` with independent acknowledged-history oracle |
| Records recover in sequence order without invented gaps | `TestReplay_SequenceAndIdentity` |
| Incomplete active tail from an interrupted append is reported and repaired at a verified boundary | `TestRecovery_EveryTailCut`, including sync of repair before append |
| Invalid checksum, oversize length, sequence error or sealed-segment damage is corruption | `TestRecovery_RejectCorruption` |
| Sync/write failure prevents later durable success | `TestWriter_PoisonedAfterIOError` |
| Accepted payload cannot race with caller reuse | `TestAppend_CopiesAcceptedPayload` under `-race` |
| Queue bytes, batch bytes and wait time are bounded by policy | `TestAdmission_ByteBound`, `TestBatch_TimerAndSize` using an injected clock |
| Rotation/reclamation can be interrupted safely | `TestRotate_AllCrashCuts`, `TestDiscard_RetryAfterCrash` |

An admitted append may persist despite cancellation or a lost reply. Do not promise absence on error. For the failure oracle, preserve the full admitted history and all observed durable successes, then require recovered state to satisfy the ordered-prefix and acknowledgment obligations.

Tail repair assumes an intact durable prefix followed by an interrupted append. Arbitrary loss/corruption of already durable bytes is a separate fault model: an apparently incomplete suffix or clean boundary can conceal lost history. Document this limitation explicitly. An extension promising detection of missing acknowledged tails must persist independent committed-end evidence and include its cost and crash protocol; checksum framing alone does not provide it.

## Design

Write `DESIGN.md` first: on-disk fields and byte order, checksum coverage, maximum lengths, sequence assignment, active/sealed-segment detection, error taxonomy, cancellation boundary, queue ownership and lifecycle diagrams. Include a table of every sync and what dependency it establishes.

One writer owns file offsets and sequence order. A bounded admission queue transfers copied payloads. In group mode, gather a bounded batch, flush application buffers, sync, then release durable results. A sync failure poisons the instance; no retry loop converts uncertainty into success. Keep callbacks outside engine locks.

New segment names and headers must be durable before a durable record depends on them. Rotation happens between records. Recovery scans segments according to committed lifecycle metadata and identity, not an arbitrary lexical list that treats missing segments as empty. Prefix reclamation means replay may begin above sequence 1; distinguish that valid base from an unexplained gap.

## Build guide

1. **Codec and parser.** Implement bounded records with length, sequence, type and checksum coverage. Enumerate truncation boundaries and corrupt metadata before adding files. Use the chapter lab as an example, not the finished format.
2. **One segment.** Append, synchronize and reopen. Inject short writes, no-progress writes, errors after a prefix and sync failures. Measure sync-each latency and syscall count.
3. **Lifecycle.** Add directory identity, segment headers, rotation/sealing and recovery. Inject a crash at each namespace/content transition; inspect what recovery accepts and why.
4. **Group commit and bounded admission.** Inject the batching clock. Test low load, bursts, overload, caller cancellation and shutdown while a batch is pending. Record caller latency, queue bytes and batch-size distribution.
5. **Checkpoint-driven reclamation.** Add safe whole-segment discard and idempotent interrupted cleanup. A pinned reader must either hold its segment or be prohibited by an explicit API contract.
6. **Process recovery.** Run the implementation in a child process, interrupt selected boundaries and reopen in another process. Keep this evidence distinct from the fake disk's power-loss model.

## Testing

Inject a narrow file/directory abstraction supporting read, write, sync, truncate, rename, unlink and directory sync as required by your design. Its crash model must distinguish volatile content, persistent content and namespace state. Include spontaneous persistence of unsynced writes and partial/reordered writes where your model allows them; a fake that persists only on sync is too strong in one direction and too weak in another.

Fuzz the parser, but retain exhaustive short-prefix and length-boundary tests. Test recovery interrupted while repairing a tail. Integration tests use temporary directories and never mutate user data. Run from `projects/wal/`:

```bash
go test -race ./...
go vet ./...
go test -run '^$' -bench . -benchmem
```

## Measurement

In `REPORT.md`, record machine, filesystem/mount, effective Go version and cache/durability policy. Compare sync each, group sizes/timers and buffered append **as distinct contracts**. Report admitted and durable records/s, caller p50/p99, sync distribution, queued bytes, actual batch sizes, WAL bytes per logical byte and restart time versus retained log size. Include overload and one injected storage failure; successful-path averages are insufficient.

## Definition of done

- [ ] Format, invariants, cancellation and error outcomes specified in `DESIGN.md`
- [ ] Every guarantee above has a named passing test; fault history is independently checked
- [ ] Parser fuzzing plus exhaustive tail and corruption cases
- [ ] Race and vet checks clean; no goroutine/file leaks after close
- [ ] Rotation, tail repair and cleanup survive interrupted recovery
- [ ] Measurements in `REPORT.md` preserve durability and environment labels
- [ ] No unsupported claim that a process kill or fake disk proves real power-loss survival

## Interview perspective

Demonstrate a crash cut that used to lose data, the invariant that caught it, and the measured cost of the fix. Explain why a caller can receive an error while its record later appears. Those are the questions the log's name alone cannot answer.
