---
title: "The acknowledgment belongs after the log"
sidebar_label: The write-ahead log
description: "Design framed log records, group commit and conservative prefix recovery, including short writes, torn tails, segment rotation and uncertain outcomes."
---

# The acknowledgment belongs after the log

A service updates its in-memory map, returns success, then appends the change to a file. The latency graph is excellent. A crash between the reply and the append loses acknowledged state. Moving the append earlier still leaves a hole if success means only that the kernel accepted the bytes.

A write-ahead log is a **production pattern** for establishing a durable history before the state it protects is made persistent or acknowledged. It does not supply transaction isolation, replication or corruption repair by itself.

:::tip[Predict first]
Three requests join a batch. All three records are written and the sync succeeds. The process crashes after replying to only the first request. How many records may recovery replay? Can the other two callers safely retry without an operation identifier?
:::

## State the invariants before the API

For this module's single-writer, redo-only log:

1. Durable success implies a complete, recoverable record at its returned sequence number.
2. Recovered records form an ordered prefix under the specified tail-recovery policy.
3. A record may be present even when its caller never received success.
4. A failed write/sync makes the writer unhealthy; later calls must not receive durable success until explicit recovery.
5. Old log segments become removable only after a durable checkpoint makes their contents unnecessary for every retained recovery/snapshot requirement.

**[Guaranteed — the proposed project contract]** These are obligations of the implementation you will build, conditional on the storage model in [Chapter 2](./02-durability-protocols.md). A log API that returns success before synchronization must use a different, explicit durability policy. A periodic “sync every second” policy provides a target interval, not a hard maximum loss window when the process or device stalls.

For an in-place page engine, the classic WAL rule is that the log covering a page change must be durable before the changed page can become durable. For our LSM project, immutable tables replace in-place pages, but manifest publication and log reclamation still depend on durable state. The reason to log is not that append magically persists; it is that an ordered redo stream is easier to recover than many unrelated overwrites.

## A record is not a line of JSON

A useful framing design includes format version, bounded length, sequence, type, payload and a checksum covering interpretation-critical fields. Explicitly choose byte order. Validate lengths before allocating, and validate the checksum before applying an operation.

The runnable codec lab deliberately uses a smaller format:

```text
length: uint32 little-endian
checksum: uint32 CRC32C over length bytes and payload
payload: exactly length bytes, maximum 1 MiB
```

Here is the record `beta` as it sits in the file, 12 bytes in total:

```text
04 00 00 00   99 b0 11 11   62 65 74 61
length = 4    CRC32C        b  e  t  a
```

And here is the reader, from `projects/labs/07-storage-engines/wallab`. The order of the checks is the point:

```go
for valid < len(b) {
    remaining := b[valid:]
    if len(remaining) < 8 {
        return records, valid, io.ErrUnexpectedEOF // not even a whole header
    }
    n := binary.LittleEndian.Uint32(remaining)
    if n > maxPayload {
        return records, valid, errCorrupt // refuse before trusting n for anything
    }
    if uint64(n)+8 > uint64(len(remaining)) {
        return records, valid, io.ErrUnexpectedEOF // the payload was cut short
    }
    h := crc32.New(table)
    h.Write(remaining[:4]) // the checksum covers the length too
    h.Write(remaining[8 : 8+int(n)])
    if h.Sum32() != binary.LittleEndian.Uint32(remaining[4:]) {
        return records, valid, errCorrupt
    }
    valid += 8 + int(n) // only now is this record part of history
    records++
}
```

It returns two different errors because they mean different things. `ErrUnexpectedEOF` says the file ends in the middle of a record, which is what an interrupted append looks like. `errCorrupt` says the bytes are all there and they are wrong. `valid` is the offset just after the last record that passed every check, so it is the only safe place to resume writing.

**[Implementation detail — wallab]** This format has no persistent format header, sequence or record type because the experiment isolates framing. It is not the full project's file format and is not compatible with LevelDB. In contrast, [LevelDB's documented log format](https://github.com/google/leveldb/blob/main/doc/log_format.md) has block boundaries and fragment types, giving its reader structural recovery points. A format is part of the recovery algorithm, not a serialization afterthought.

Bounded length matters even when files are “trusted”: corruption can turn a small length into gigabytes. Use checked arithmetic before calculating offsets. A CRC is useful for accidental damage; it is not authentication and does not prove the record belongs to this database or sequence. Those properties need identity and ordering checks.

## Recovery must classify damage

From `projects/labs/`:

```bash
go run ./07-storage-engines/wallab
go test -race ./07-storage-engines/wallab
```

Actual output, Go 1.26.6 on the Linux authoring machine:

```text
cut=12 records=0 valid-bytes= 0 error=unexpected EOF
cut=13 records=1 valid-bytes=13 error=<nil>
cut=25 records=2 valid-bytes=25 error=<nil>
cut=37 records=2 valid-bytes=25 error=unexpected EOF
cut=38 records=3 valid-bytes=38 error=<nil>
middle corruption: records=0 valid-bytes=0 error=corrupt frame
```

**[Implementation detail — this codec experiment]** The strings `alpha`, `beta`, `gamma` occupy 13, 12 and 13 framed bytes. So the records start at offsets 0, 13 and 25. Cutting at byte 37 leaves 12 bytes from offset 25 onwards, but that header says `length = 5`, which needs 13. The scan reports two records and `valid-bytes=25`. A checksum failure stops scanning even though later bytes look valid. The tests enumerate every truncated prefix and flip every payload byte in another frame; the fuzz target checks that arbitrary input cannot produce an invalid recovered offset.

For the project, use a conservative policy:

| Observation | Recovery decision |
|---|---|
| Clean end at record boundary | Accept the prefix |
| Incomplete final frame in active segment | Report discarded tail; truncate to last verified boundary, sync before reusing |
| Invalid checksum, sequence or oversize length | Corruption error; preserve evidence, do not silently discard history |
| Any structural damage in a sealed segment | Corruption error |

This policy sacrifices automatic recovery of some torn tails with checksum damage to avoid silently treating established history as disposable. A different policy is possible, but needs additional evidence distinguishing an uncommitted tail from corruption. “Stop at the first bad byte and return success” can lose acknowledged writes while keeping the process apparently healthy.

**[Approximation — recovery fault model]** Accepting an incomplete active suffix assumes an interrupted append after an intact durable prefix. Latent corruption or external truncation can imitate that suffix, including removal exactly at a record boundary. Framing alone cannot prove those bytes were unacknowledged. Detecting arbitrary loss of an acknowledged tail needs independent committed-end evidence with its own durable publication protocol, or a stricter refusal to repair incomplete tails. Keep append-crash recovery tests separate from destructive-corruption tests; do not promise that CRCs detect missing history with no remaining evidence.

## Group commit pays once, acknowledges many

One writer owns record ordering and offsets. It collects a bounded batch by byte count, request count or a short timer, writes complete frames, synchronizes once, and releases the batch's waiters only after success.

```mermaid
sequenceDiagram
  participant C as Callers
  participant W as Single writer
  participant F as Log file
  C->>W: bounded requests
  W->>F: complete frames in sequence order
  W->>F: Sync
  F-->>W: success
  W-->>C: durable results for this batch
```

The `iolab` from Chapter 1 also measures this cost without implementing a queue:

```text
sync batch=  1 syncs=256 elapsed=  313.87 ms records/s=      816
sync batch= 16 syncs= 16 elapsed=   21.29 ms records/s=    12025
sync batch=256 syncs=  1 elapsed=    6.29 ms records/s=    40686
```

**[Implementation detail — one measured ext4 run, same machine as Chapter 1]** All trials write 256 × 4 KiB and include their final sync. They do not measure queueing or caller p99. A single batch of 256 is about 50× faster here, but its first caller would have to wait for the group to form in a real service. Measure that delay rather than quoting the throughput ratio as a free optimization.

**You often do not need a timer.** While one sync is running, new requests queue up. If the writer simply takes everything that is waiting as soon as the previous sync finishes, the batch size adjusts itself to the load. **[Approximation]** Each sync above took 313.87 / 256 ≈ 1.2 ms. At 20,000 requests/s, about 25 requests arrive during each one, so batches settle around 25. A request waits on average for half of the current sync and then for its own, about 1.8 ms. At 100 requests/s almost every batch holds one request, and nobody waits for company that is not coming. All of this assumes *one* file: with a thousand of them, the same loop is sixty times slower, as [the capstone](../22-advanced-projects/14-sluice-log.md#one-sync-and-how-many-files) measures.

A timer makes batches larger still, at a price you will work out in Exercise 3. **[Implementation detail — PostgreSQL 18]** Its [`commit_delay`](https://www.postgresql.org/docs/18/runtime-config-wal.html) is such a timer, and it defaults to zero.

In Go, `bufio.Writer.Flush` and `os.File.Sync` protect different boundaries: application-buffer bytes must reach the file before the file is synced. Check both errors. A generic injected writer may return short writes; loop over the unwritten suffix, detect no progress, and never acknowledge partially written records. Do not retry a whole frame blindly after writing its prefix.

Cancellation needs a defined admission point. Before admission, a cancelled caller can receive a definite rejection. After admission, the writer may complete the append even if the caller leaves. Reusing the caller's buffer after cancellation is unsafe unless the writer copied it or ownership transfer was explicit. Bound queued bytes, not only request count.

## Rotation and reclamation are part of correctness

Rotate between complete records. Durably establish the new segment's header and name before acknowledging records that depend on it. Seal old segments with an explicit format rule; keep recovery's idea of the active segment consistent with its namespace metadata. A crash during rotation must not create a sequence gap disguised as a fresh database.

For reclamation, persist a checkpoint or manifest showing what has replaced the log, then retire obsolete segments. Deletion is cleanup; the correctness proof must remain valid if the deletion fails or the old filename reappears after a crash. Never reuse identifiers in a way that lets an old file masquerade as new history.

## What breaks this design?

At 10× load, the single writer can become a queue rather than an I/O bottleneck. Budget batch waiting, queued bytes and rejection. At 100× log size, recovery time and disk space dominate; checkpoints and bounded retention become necessary. A single hot log remains a serial ordering point, so sharding changes the ordering contract as well as throughput.

Group commit does not make a multi-record logical transaction atomic unless recovery can recognize the whole transaction. For this module, encode one atomic write batch as one checksummed logical record. Later replication must also distinguish locally appended, locally durable and replicated/committed positions.

## Exercises

1. **Implementation.** Add sequence numbers to the lab's checksum coverage. Reject duplicates and gaps according to a written contract.
2. **Failure injection.** For each byte boundary in a three-record append, simulate a short write followed by an error. Which callers may receive success? Which records may recovery expose?
3. **Estimation.** At 20,000 requests/s, a 2 ms batch timer collects about how many requests if arrivals are uniform? What is the low-load latency penalty? What changes during a burst?
4. **Design.** Separate “append accepted,” “durable,” and “reply delivered” on a timeline. Define an idempotency strategy for a retry after an uncertain outcome.

## Common misconceptions

- **"A WAL doubles the work, so it slows writes down."** It adds bytes but replaces many scattered durable writes with one sequential stream that many requests can share. In the table above, sharing is worth 15–50×.
- **"Group commit weakens durability."** Nobody is told "success" before the shared sync completes. It trades a little latency, not safety. Acknowledging before the sync is a different policy.
- **"An error means my record is not in the log."** It may well be. Only recovery can say.
- **"Recovery should skip a bad record and keep going."** Later records may depend on the missing one. Skipping it invents a history that never happened.

## Interview perspective

Be able to place acknowledgment on the timeline and explain why recovery can contain unacknowledged operations. “We use a WAL” is not an answer to when data becomes durable, which corruption is tolerated, or when old log files may be deleted.

## Solution to the prediction

**Recovery replays all three.** The sync succeeded, so all three records are durable. Whether a reply was delivered is not recorded in the log, and recovery cannot know.

**The other two callers cannot retry blindly.** They saw a broken connection, which looks the same whether the record was lost or saved. Here it was saved, so a plain retry applies the operation twice. A retry is safe only if it carries an operation identifier that the engine can recognize as already applied.

## Summary

A WAL is an ordered recovery protocol with a framing format and an acknowledgment boundary. Group commit amortizes barriers; it does not weaken durable success when implemented correctly. Recovery policy and segment lifecycle belong in the API contract.

## Further reading

- [LevelDB log format](https://github.com/google/leveldb/blob/main/doc/log_format.md) — Google (type: docs). A concrete alternative to arbitrary resynchronization after corrupt bytes.
- [Atomic Commit](https://www.sqlite.org/atomiccommit.html) — SQLite (type: docs). Contrast redo logging with a rollback-journal protocol; mechanisms differ even when the durable-commit goal is shared.
