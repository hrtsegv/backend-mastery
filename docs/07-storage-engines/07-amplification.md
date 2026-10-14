---
title: "Choose the work you can afford to amplify"
description: "Compare B-tree and LSM costs using explicit measurement boundaries, sustained workloads and a budget for read, write and space amplification."
---

# Choose the work you can afford to amplify

Two engines pass a ten-second ingestion test. One maintains its page organization immediately; the other finishes with minutes of compaction debt. Reporting only foreground throughput makes the second look cheaper while leaving most of its bill unpaid.

This chapter is the decision method for [B-trees](./05-btrees.md) versus [LSM-trees](./06-lsm-trees.md). The answer depends on the workload and the boundary at which you count work.

## Predict first

Both merge policies in the lab finish with one sorted run after 64 flushes. Must they have the same write cost? If one writes fewer bytes, must it also use less peak space and perform fewer point-read probes throughout the run?

## Define the denominators

| Metric | Example definition | Common ambiguity |
|---|---|---|
| Engine write amplification | WAL + table + compaction output bytes / accepted logical bytes | Excluding WAL or metadata without saying so |
| Compaction read amplification | Compaction input bytes / accepted logical bytes | Confusing it with foreground read cost |
| Foreground read amplification | Storage bytes fetched / useful bytes returned, or separately candidate probes/query | Calling both ratios “read amplification” |
| Space amplification | Retained physical engine bytes / current live logical bytes | Omitting snapshots, obsolete files or temporary outputs |

**[Approximation]** These definitions are a measurement convention for your report, not universal engine metric names. Include separate counters when comparing incompatible published definitions. A negative lookup returns zero useful value bytes, so a byte ratio has a zero denominator; report probes/query and bytes/query instead.

For a deletion-heavy workload, live bytes can approach zero while retained history remains large. State that condition rather than reporting a tidy finite space ratio. Compression changes numerator and denominator interpretations: compressed bytes written per uncompressed byte can be below one without making maintenance free.

## Two merge policies, one final shape

From `projects/labs/`:

```bash
go run ./07-storage-engines/amplab
```

Actual deterministic model output, Go 1.26.6:

```text
eager=true  logical=64000 table-writes=2143000 compaction-reads=2079000 write-amp=33.48 final-runs=1 peak-runs=1
eager=false logical=64000 table-writes=448000 compaction-reads=384000 write-amp=7.00 final-runs=1 peak-runs=6
```

**[Implementation detail — amplab]** There are 64 batches of 1,000 unique equal-size records. Both policies first write each incoming sorted run. The eager policy then rewrites its entire existing run on every arrival. The other merges equal-size runs like binary carries. Reads and writes count records, exclude WAL/metadata/compression, and do not perform I/O. Peak run count is sampled after a flush and its merges complete; it excludes temporary coexistence of input/output runs.

The arithmetic is inspectable. In the binary policy, each of 64,000 records is written once on flush and once at each of six merge sizes: `7 × 64,000 = 448,000`. In the eager policy, old records are repeatedly revisited, producing 2,143,000 table writes. Its lower steady run count buys less candidate overlap at a much larger rewrite cost.

Neither policy is a faithful leveled RocksDB or B-tree implementation. In particular, production leveling rewrites overlapping file ranges rather than the entire database on every flush. The model demonstrates deferred organization, not a 4.8× product comparison. At flush 63, the binary strategy has several runs; ending at the special 64 boundary hides this transient read cost unless you record the whole trajectory.

## Compare mechanisms under a workload

| Workload pressure | B+ tree considerations | LSM considerations |
|---|---|---|
| Small random updates | Page rewrite locality, dirty coalescing, WAL or COW paths | Append/flush followed by overlap-dependent rewriting |
| Point misses | Tree navigation, cached upper pages | Bounds, filters, overlapping L0 and later-level candidates |
| Long ordered scans | Leaf/page order and physical locality | Merge width, version suppression and tombstones |
| Large values | Overflow/value separation and page utilization | Repeated value copying during compaction; possible value separation |
| Long snapshots | Old pages retained in a COW design | Old versions/files and deletion markers retained |
| Tight capacity | Fragmentation, freelist and COW generations | Temporary compaction output and obsolete/version retention |

These are causal considerations, not rankings. For example, the earlier dirty-leaf model shows why a B-tree batch with locality can coalesce many updates. A large-value LSM can reduce copying by logging values separately, but then must garbage-collect value locations and publish relocations safely. Moving work creates a new protocol to maintain.

**[Approximation]** The [RUM conjecture](https://research.ibm.com/publications/designing-access-methods-the-rum-conjecture) frames trade-offs among read cost, update cost and memory/storage overhead. It is a design framework, not a theorem that forbids improving a poorly engineered implementation along all dimensions. Compression, a better layout or fixing redundant work can improve several measured numbers until another constraint binds.

## What breaks this design?

Use the second part of `amplab` to expose debt:

```text
budget model: ingress=20 MiB/s work=160 MiB/s capacity=100 MiB/s debt-after-60s=3600 MiB
budget model: ingress=20 MiB/s work=160 MiB/s capacity=200 MiB/s debt-after-60s=0 MiB
```

**[Approximation]** This is a fluid queue with fixed amplification and service rate. Real work varies with overlap, versions, compression and the foreground load competing for the device. Zero debt in the model does not prove good p99, and increasing parallelism does not increase a saturated device's capacity.

At 10× load, an apparently favorable design can hit its maintenance limit. At 100× data, the same buffer size yields more levels or cache misses. Set a revisit trigger: sustained debt growth, Level-0 count, oldest-snapshot age, free-space floor or foreground latency under compaction. A design choice without such a trigger is difficult to operate honestly.

## Design the comparison before implementing the projects

Use the same generated key/value stream, comparator, atomic batch sizes, sync policy, cache budget and snapshot workload for `minikv` and the optional B-tree. Include point hits, point misses, bounded ranges, overwrite-heavy traffic and deletes. Distinguish ingest from drain time, and run long enough to observe repeated maintenance cycles.

Record admitted/completed operations, durable acknowledgment latency, WAL/table/compaction bytes, current live bytes, all retained files, peak temporary bytes, memory and recovery time. Report both loaded steady operation and final maintenance drain. A benchmark that disables sync for only one implementation cannot answer which durable engine is faster.

## Exercises

1. **Estimation.** A device sustains 600 MiB/s of the measured mixed workload. Foreground reads consume 120 MiB/s, and the engine needs 12 bytes of total storage traffic per ingress byte. Reserve 20% of device capacity. What ingress budget remains?
2. **Performance.** Modify `amplab` to print after every flush and stop at 63, 64 and 65. Explain why the selected endpoint affects the comparison.
3. **Design.** Write a one-page decision for 99% point reads with occasional 1 GiB scans versus 90% overwrites of a small hot key range. Name one measurement that could reverse each decision.
4. **Reflection.** Which unpaid work did your last performance report omit?

## Summary

Compare the complete work lifecycle at identical contracts and named boundaries. Read, update and space costs move between components and over time. A sustained budget and a revisit trigger are more useful than “B-trees for reads, LSMs for writes.”

## Further reading

- [Designing Access Methods: The RUM Conjecture](https://research.ibm.com/publications/designing-access-methods-the-rum-conjecture) — Athanassoulis et al., EDBT 2016 (type: paper). A framework for reasoning about the costs an access method exchanges.
- [Universal Compaction](https://github.com/facebook/rocksdb/wiki/Universal-Compaction) — RocksDB (type: docs). Compare policy goals and temporary-space implications with leveling.
- [Aligning compaction output file boundaries](https://rocksdb.org/blog/2022/10/31/align-compaction-output-file.html) — RocksDB (type: blog). A concrete example of reducing overlap cost without replacing the whole index family.
