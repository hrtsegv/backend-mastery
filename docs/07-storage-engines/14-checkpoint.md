---
title: "Checkpoint · What survives, and what does it cost?"
sidebar_label: Checkpoint
description: "Diagnose durability, amplification, tombstone, lifetime, backup and encoding failures from concrete histories and explicit storage contracts."
---

# Checkpoint · What survives, and what does it cost?

Attempt all six parts in `notes/` before opening solutions. Budget 120 minutes. These are **constructed scenarios** with stated assumptions, not new benchmark measurements. Use the module's measured labs only where the prompt asks you to run them.

The checkpoint tests whether you can place the durable boundary, reconstruct allowed history, count maintenance work, preserve snapshot visibility, prevent early reclamation and distinguish compact bytes from correct ordering.

## Part 1 — “The sync succeeded”

:::warning[Attempt first]
The following is a fragment from a single-writer Linux log. The buffer has room for the whole record. The file and its name were established durably at open. The caller receives nil, then the machine loses power.

```go
// FLAWED: do not copy. Fragment; imports and lifecycle omitted.
func appendDurable(f *os.File, b *bufio.Writer, record []byte) error {
    if _, err := b.Write(record); err != nil {
        return err
    }
    if err := f.Sync(); err != nil {
        return err
    }
    return b.Flush()
}
```

The developers say the nil result proves the record survived because both sync and flush succeeded. Explain the failure timeline, repair the ordering, and define behavior after either operation returns an error. Would a repeated successful `kill -9` test settle the power-loss question?
:::

<details>
<summary>Solution</summary>

**Investigation order.** Identify where the bytes were when sync began, before looking at device latency. `b.Write` can keep the entire record in application memory; sync therefore covers earlier file writes. The later flush moves the record into the kernel's path after the barrier. Both successful calls are compatible with losing this record on power failure.

**Mechanism.** **[Guaranteed — the API boundaries]** [`bufio.Writer.Flush`](https://pkg.go.dev/bufio#Writer.Flush) and [`os.File.Sync`](https://pkg.go.dev/os#File.Sync) are different operations. The required dependency is complete frame write/flush before sync before durable acknowledgment. Check every result and ensure a complete frame; the actual writer must handle its injected short/no-progress writes as well.

**Fix.** Flush first, then synchronize the file, then release durable waiters. If writing or syncing fails, poison the writer and reject later durable appends until explicit recovery. The failed append's outcome is uncertain; do not promise it is absent or retry the whole record blindly after a partial write. Segment creation/rotation additionally needs the namespace protocol, even though the prompt excludes that problem here.

**What a weak answer misses.** “Call sync again” without explaining what it covers is incomplete. Process termination does not remove the kernel page cache; a process-kill test can pass while the power-loss protocol remains wrong. A successful retry after a previous storage error also does not prove the original data was repaired.

**Follow-up.** Three records share one corrected barrier, but only one reply is delivered before a process crash. All three may recover; identify operations so retries can be deduplicated at the appropriate layer.

</details>

## Part 2 — Fast ingestion, growing debt

:::warning[Attempt first]
A completed reference workload ingests 5 GiB of fixed-size logical records. Counters over its complete ingest-and-drain lifecycle show: 5 GiB WAL writes, 5 GiB table flushes, 140 GiB compaction output and 140 GiB compaction input. Ignore metadata and compression for this exercise.

The deployment now offers 20 MiB/s of the same workload. Its device sustains 600 MiB/s of the relevant mixed read/write traffic, while foreground reads consume 80 MiB/s. The team proposes doubling the immutable-memtable limit because Level 0 is growing.

Calculate engine write amplification, compaction-read amplification, required total traffic and the sustainable ingress upper bound without headroom. Explain whether the proposed change fixes the instability and what measurement would make your estimate invalid.
:::

<details>
<summary>Solution</summary>

**Investigation order.** Confirm counter boundaries and that the reference run included drain. Determine whether amplification stays representative under the deployment's key distribution, snapshot retention and data size. Then compare required physical work with the service budget.

**Arithmetic.** Engine write amplification is `(5+5+140)/5 = 30`. Compaction-read amplification is `140/5 = 28`. At 20 MiB/s, required traffic is `20 × (30+28) + 80 = 1,240 MiB/s`. The no-headroom upper bound is `(600-80)/58 ≈ 8.97 MiB/s`, before CPU, IOPS, queueing and other constraints. Count reads and writes together only because the prompt defines a measured mixed-traffic capacity.

**Mechanism.** **[Approximation]** This is a fluid work-budget model. Required maintenance exceeds service capacity, so debt must grow or admission must fall. Doubling buffers increases how long the engine can hide the imbalance; it cannot raise sustained service capacity. More compactor workers may also consume more foreground bandwidth rather than increase the device limit.

**Fix.** Bound debt/L0/temporary space and reduce admission before exhaustion. Investigate overlap, excessive rewriting, snapshots, compression and workload locality; consider a capacity or access-method change using evidence. Reserve headroom rather than operating at the computed upper bound.

**What a weak answer misses.** Reporting compaction output alone as “write amplification 28×” omits WAL and flush. Comparing only ingest latency omits deferred work. The estimate changes if the workload has a different overlap/overwrite pattern, live dataset, cache regime or durability contract.

**Follow-up.** Explain why a lower amplification ratio can still give worse p99 if compaction runs in larger bursts.

</details>

## Part 3 — A deletion becomes an absence becomes a value

:::warning[Attempt first]
The engine has an older value `k -> A` at sequence 5 in L2. A tombstone for `k` at sequence 9 is in L0. A reader holds a snapshot at sequence 7. A compaction consumes the L0 tombstone and unrelated L1 files, sees no older value in its inputs and drops the tombstone. It publishes the resulting file set and deletes its inputs.

What should the snapshot and a current reader see before and after a correct compaction? Explain both retention constraints, design a deterministic test, and state when the tombstone and value could eventually disappear.
:::

<details>
<summary>Solution</summary>

**Investigation order.** List versions by sequence and list which files are inside versus outside the compaction. A local merge result does not establish global absence. Separately list active snapshot sequences.

**Mechanism.** The sequence-7 reader selects value A at sequence 5. A current reader selects the sequence-9 tombstone and sees absent. Dropping the tombstone while L2 still contains A makes a current lookup resurrect it. Dropping A during a later full merge would break the old snapshot while it remains active.

**Fix.** Preserve the delete until no older value outside the replaced coverage can become visible, and preserve historical versions needed by snapshots. **[Guaranteed — project rule]** A safe conservative retention policy keeps versions newer than the oldest snapshot and the newest version at/below it, with an additional coverage proof before removing tombstones.

**Test.** Write A, flush it to a deeper level, open the old snapshot, delete and flush, then force a compaction whose input coverage deliberately excludes the older value. While that snapshot remains open, assert current absence and old-snapshot A before and after maintenance. Release the snapshot before closing the engine; reopen and assert current absence. Then compact complete older coverage, remove A and its tombstone, and reopen again to verify that nothing resurrects. **[Guaranteed — P2.3's view contract]** The original snapshot is a process-local handle; reopening does not recreate it. A persistent historical view needs a separately specified facility, such as a restorable checkpoint.

**What a weak answer misses.** “Keep tombstones for a day” is not a correctness proof for this engine. Wall-clock age says nothing about remaining older files or snapshot requirements. Treating a filter miss as stronger evidence than the manifest/coverage rules is another error.

**Follow-up.** How do you know an old table is not merely outside the selected inputs? Answer with the level/range invariants and committed file-set version.

</details>

## Part 4 — Atomic pointers, missing pages

:::warning[Attempt first]
A COW tree has metadata slot A at generation 10 and slot B at generation 11; both commits were acknowledged. A reader is pinned to generation 10. Generation 11 no longer references page 31, so the allocator reuses page 31 for generation 12 before that reader finishes. Every memory access uses atomics or locks. A different proposed optimization writes and syncs generation-12 metadata before syncing the new data pages.

Explain why the race detector may remain silent, identify both missing protocols, and draw the safe commit and reclamation order. Is it sufficient to retain pages for current readers but ignore the older metadata slot? With correct ordering, which generations may recovery select if the machine crashes after the complete generation-12 metadata write but before its sync or acknowledgment?
:::

<details>
<summary>Solution</summary>

**Mechanism.** Memory synchronization cannot prevent semantic page reuse. The old reader's page ID now names different content. In addition, publishing a durable root before its new dependencies can leave recovery with valid metadata pointing at missing/torn data. These failures need no Go data race.

**Fix.** **[Guaranteed — project invariant]** Write new pages, sync those pages/file, write the inactive metadata slot, sync again, publish the in-memory root and acknowledge. Reclaim only after the design proves a page is unreachable from every root recovery may select and every active reader/checkpoint pin. The project's conservative rule retains both valid metadata roots as well as readers. Page 31 remains protected during generation 12's construction; a later transaction may reuse it only after slot A's replacement is durable and the old reader has released its pin. Updating a freelist atomically with the root is part of the same transaction.

**Recovery boundary.** Under the stated crash model, recovery may select generation 11 or 12 at the added cut: an unsynced metadata write may already have persisted. It must not return generation 10 and lose acknowledged generation-11 history. A checksum-valid generation 12 with a corrupt referenced page is an error, not permission to silently fall back to 11; see the [project's recovery contract](./13-project-btree.md#root-commit-protocol). Arbitrary later damage to previously durable metadata is outside this crash-only guarantee.

**Investigation order.** Inspect root generation/identity/checksum, trace page 31's allocation and retirement history, then compare every live/recovery root's reachable set with the freelist. A nonempty reachable/free intersection is a failure before any visible read corruption occurs.

**What a weak answer misses.** A Go wrapper remaining reachable does not keep its file/mapping/page contents stable. Load-then-increment-reference also has a selection gap unless protected by a shared lock or a proven hazard/epoch scheme.

**Follow-up.** Force “reader selected old root; writer published; cleanup attempted; reader read” using barriers, not `time.Sleep`, and assert that reuse is blocked until the last dependency ends.

</details>

## Part 5 — Individually valid files, invalid backup

:::warning[Attempt first]
A backup job lists all `.sst` files, copies them, then copies the live manifest. Compaction continues throughout; the manifest changes between copies. Every copied file passes its checksum. The restored engine cannot find one table referenced by the manifest. The operator proposes dropping that manifest entry. The backup directory is on the same device as the source.

Design a correct physical checkpoint protocol. Explain what must be pinned, which mutable dependencies matter, how interruption is represented and what this artifact does and does not protect against.
:::

<details>
<summary>Solution</summary>

**Investigation order.** Identify the committed sequence and file-set version the artifact claims to represent. The job did not capture one: a directory listing and a later manifest can describe different generations. Individual checksums cannot establish consistent membership.

**Fix.** **[Guaranteed — project checkpoint contract]** Pin a coherent committed file set and sequence boundary. Flush the selected state or retain the WAL range needed to reconstruct it, through a recorded complete-record end. Copy/link immutable dependencies while pins prevent deletion. Generate metadata for that set, or capture a complete manifest prefix describing it; bound any active WAL/manifest copy to the recorded end rather than copying a moving file through its current EOF. Recovery must stop at the declared sequence, without a partial record or later batch changing the checkpoint's contents.

Validate identity, lengths, checksums and membership. Synchronize destination dependency contents and directory entries before publishing a complete descriptor, then synchronize that descriptor and its namespace publication. [File sync alone does not guarantee persistence of a directory entry](https://man7.org/linux/man-pages/man2/fsync.2.html). Keep the artifact explicitly incomplete until publication; interruption must leave either an ignored incomplete artifact or a complete, independently restorable one.

**Verification.** Restore into a separate empty directory and compare ordered contents at the declared boundary with a reference view. Include interruption and a snapshot held during compaction. Do not “repair” missing dependencies by dropping entries; that can silently lose acknowledged state or reveal older values.

**What a weak answer misses.** A same-device hard-linked checkpoint may help with process bugs or some operational workflows but shares the device's failure domain. Device-loss recovery needs a verified copy elsewhere, retained with all incremental dependencies. Restore duration and required free space belong in the evidence.

</details>

## Part 6 — Smaller bytes, incorrect order

:::warning[Attempt first]
An SSTable developer changes unsigned key encoding to `binary.AppendUvarint`, keeps comparing raw encoded bytes lexicographically and tests only round-trip decoding. Another developer persists a Bloom filter built with a per-process randomized hash seed but does not persist that seed.

Use keys 127, 128, 255 and 256 to construct an ordering counterexample. Explain why the filter can produce false absence after restart. Then run the following from `projects/labs/` and state what the row/column byte counts prove, what the one-run timings do not prove, and which metadata costs the prefix counter excludes. Record the printed toolchain version with your results.

```bash
go run ./07-storage-engines/encodinglab
```
:::

<details>
<summary>Solution</summary>

**Ordering.** **[Guaranteed — unsigned varint encoding]** Encodings are `7f`, `80 01`, `ff 01` and `80 02`, using [Go's base-128 encoder](https://go.dev/src/encoding/binary/varint.go). Raw lexicographic order is 127, 128, 256, 255. Decoding each key successfully does not prove the persisted comparator preserves numeric order. Use an order-preserving encoding or explicitly decode during comparison; version the comparator contract.

**Filter.** **[Guaranteed — construction/query precondition]** The no-false-negative property requires the same bit-position mapping during construction and queries. Different hash positions at reopen can query bits never set by insertion, producing false negatives even for present keys. Persist a stable hash/encoding identifier and necessary seed, or use a deterministic documented hash. Test every inserted key after serialization and a fresh-process reopen, not only in the builder process.

**Experiment.** **[Implementation detail — Go 1.26.6, the module's encoding lab]** The deterministic correlated values show that layout affects compressed byte count; fixed column layout can compress smaller than compact varint row layout. The single timings include setup/allocations and need repeated measurements before a performance claim. Prefix counts exclude the restart-offset array and other block/index overhead; 6,250 four-byte offsets add 25,000 bytes. Compare the [recorded environment and measurement limits](./10-encoding-and-compression.md#measure-the-layout-experiment); exact compressed sizes are observations for the named toolchain, not a cross-version contract.

**What a weak answer misses.** “Bloom filters have no false negatives” assumes a correct unchanged construction/query scheme. “Compression saves I/O” requires the read unit, cache regime and decode cost to match the workload. Round-trip tests alone cover neither ordering nor lifetime nor restart behavior.

</details>

## Rubric

| Capability | Weak | Adequate | Strong |
|---|---|---|---|
| Durable boundaries | Names `fsync` | Orders flush/sync/ack | Includes names, uncertainty, recovery and storage assumptions |
| Amplification | Quotes a ratio | Names numerator/denominator | Accounts for drain, mixed traffic, debt and headroom |
| Version retention | Keeps recent records | Selects by sequence | Proves tombstone coverage and snapshot retention separately |
| Lifetime | Adds atomics | Pins readers | Closes selection gaps and protects recovery roots/allocator state |
| Recovery/backup | Reopens successfully | Validates files | Checks full history and a consistent independently restored boundary |
| Encoding/evidence | Round-trips bytes | Tests order/restart | Bounds decoding and distinguishes models, timings and metadata costs |

## After the checkpoint

Record your own results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md). Add the missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Implement P2.2 before P2.3; take P2.4 if you want the direct index-family comparison. Module 08 will build database transactions and query behavior on these storage contracts.
