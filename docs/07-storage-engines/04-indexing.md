---
title: "An index buys fewer reads with more state"
sidebar_label: Indexing
description: "Compare hash and ordered indexes by cardinality, range work, memory footprint and the rules needed to rebuild or replace them."
---

# An index buys fewer reads with more state

The append-only file can ingest quickly, but finding one customer's latest value scans 400 GB. Adding a map fixes point reads until the keys themselves no longer fit in memory. A request for the next hundred keys then reveals that a hash index has no useful order.

An index is a **useful abstraction** only when its maintenance and storage costs buy the access pattern you need. Derive that trade-off before choosing a tree.

:::tip[Predict first]
A 1 TB dataset contains 10 million large values in one workload and 10 billion tiny values in another. Can the same in-memory hash index support both just because the data sizes are equal? What changes if almost every query is a prefix range?
:::

## The log plus a key directory

For a single-writer log, maintain `key -> (file identifier, offset, length, sequence)`. Append a new value, then change the pointer for that key. A delete appends a tombstone; dropping the pointer without recording the deletion would resurrect the value on reconstruction.

Four writes make it concrete. The log only grows; the directory in memory always points at the newest record for each key:

| Append to the log | Offset | Key directory afterwards |
|---|---|---|
| `alice = 10` | 0 | alice → 0 |
| `bob = 7` | 100 | alice → 0, bob → 100 |
| `alice = 12` | 200 | alice → **200**, bob → 100 |
| delete `bob` (a tombstone) | 300 | alice → 200 |

Reading `alice` is one memory lookup and one disk read at offset 200. The records at 0 and 100 are now garbage, and a later merge can drop them.

Restart loses the directory, so the engine replays the log from the start. This is where the tombstone earns its place. Without the record at offset 300, replay would find `bob = 7` at offset 100 and nothing to contradict it, and bob would be back.

**[Implementation detail — Bitcask's published design]** Bitcask uses an in-memory key directory over append-only data files, with later merging of obsolete records. This makes key cardinality a memory constraint even when values remain on disk. See the [original design](https://raw.githubusercontent.com/basho/bitcask/develop/doc/bitcask-intro.pdf). The mechanism is more important than adopting its file format.

**[Approximation]** Assume each live index entry costs a 24-byte key, 24 bytes of location/version metadata, and 32 bytes of container/allocator overhead. Then 100 million keys require about 8 GB before headroom or temporary rebuild state. Those are explicit planning assumptions, not Go map layout guarantees. Measure heap use and allocation behavior for your representation.

The index is derived state if the log is authoritative. On startup, replay valid records and keep the newest pointer for each key. Hint files/checkpoints reduce startup time but introduce a validation problem: their identity and covered log position must match the authoritative files. A fast stale index is wrong, not approximately correct.

## Order changes the unit of work

A dense ordered index stores one entry per record or key. A sparse index stores selected fence keys and block locations for an already sorted file. Search the fences, read a candidate data block and search within it. Sparse indexing works because the file itself carries the missing order.

A small example, with four records per block and one fence for each block's first key:

```text
fences:   [10 → block 0]     [50 → block 1]     [90 → block 2]
blocks:    10 20 30 40        50 60 70 80        90 95 97 99

find 70:  the last fence not greater than 70 is 50, so read block 1 and find it
find 65:  the same block; 65 is not between 60 and 70, so it does not exist
find 5:   smaller than every fence, so it does not exist; no block is read
```

Three index entries cover twelve records. That works only because the file is sorted: knowing where a block starts and where the next one starts tells you everything that can be inside it.

For first-key fences, use the greatest fence not greater than the target. If the target is below the first fence, it is absent; if above the last, search the last block subject to its maximum key. Define boundaries, duplicate handling and the comparator once. “Find the nearest fence” is not a specification.

```mermaid
flowchart TD
  Q[Target key] --> I[Search in-memory fence index]
  I --> B[Choose candidate block]
  B --> R[Read and verify block]
  R --> S[Search sorted entries]
  S --> V[Matching value or absent]
```

For a range, find its lower bound once, then advance in order. A hash index may require scanning every key and sorting matches. A sorted immutable file supports cheap ordered access but updates require another structure or a rewrite. A mutable tree buys incremental updates by maintaining order continuously.

## Count work before timing it

From `projects/labs/`:

```bash
go run ./07-storage-engines/indexlab
```

Actual deterministic output under Go 1.26.6:

```text
dense entries=100000 sparse entries=391 point comparisons=42
range results=100 hash-scan keys=100000 ordered comparisons+results=117
```

The first search in the lab is the fence rule from above. `sort.Search` finds the first fence that is *too big*, and the block before it is the only candidate:

```go
b := sort.Search(len(fences), func(i int) bool {
    comparisons++
    return fences[i] > target
}) - 1 // -1 means the target is below the first fence: absent
```

The 42 comparisons are 9 to search 391 fences (2⁹ = 512) and 33 to walk through the chosen block. The 117 are 17 to find where the range starts (2¹⁷ = 131,072) and 100 results read in order.

**[Implementation detail — this model]** There are 100,000 sorted even integer keys, one first-key fence per 256 keys, and a fixed query. The 42 comparisons include fence binary search and a linear scan in the selected block. The range counter counts lower-bound comparisons plus returned entries, excluding its final termination check. The hash-scan number is the full-key enumeration required by this simple alternative, not measured hash-map runtime. Nothing here measures a disk read.

The result exposes a structural advantage: ordering reduces the candidate set. It does not establish that a particular Go map is 855× slower. A real index also needs block checksums, bounds validation, I/O, decompression and a cache policy.

Change the fence interval to 16, 64 and 1024. Predict index entry count and within-block work first. Then replace linear search within the block with binary search and explain why fewer comparisons may still require the same bytes from storage.

## The comparator is part of the persisted format

**[Guaranteed — byte ordering]** Lexicographic comparison of fixed-width unsigned integers encoded big-endian follows numeric order. Little-endian encoding does not generally preserve that order. For example, as two-byte values:

| Value | Big-endian | Little-endian |
|---|---|---|
| 255 | `00 ff` | `ff 00` |
| 256 | `01 00` | `00 01` |

A bytewise comparison looks at the first byte first. Big-endian puts 255 before 256. Little-endian puts 256 first, so a range scan over little-endian keys returns the wrong records without any error.

Signed values and floating point need additional order-preserving transformations; default integer serialization is not sufficient.

Composite keys need unambiguous boundaries. Naively concatenating tenant and item strings makes `("ab","c")` collide with `("a","bc")`. Length prefixes remove ambiguity but do not automatically provide the desired range order. Specify escaping/terminators, byte comparison, and the exact interpretation of prefix bounds. Changing collation or normalization after writing files can invalidate an index without changing a single stored byte.

For versioned records, distinguish user-key order from internal-key order. A useful internal order is user key ascending, sequence descending, then type. An iterator groups versions of a user key and selects the newest visible version; it must not return the oldest just because it is encountered in a different run.

## What breaks this design?

At 10× key cardinality, a key directory can exceed RAM while the values still fit on disk. At 100×, reconstruction time and cached index pages matter as much as point-read complexity. Sparse immutable indexes reduce memory but require sorted output and replacement publication. Mutable trees reduce reconstruction work but add page update and concurrency protocols.

Compaction moves values, so a reader must not use a pointer into a reclaimed file. Atomically swapping a location in a map is not enough if the reader already copied the old location. Index membership, file lifetime and the reader's view must agree.

## Exercises

1. **Estimation.** At the stated 80-byte assumption, budget index memory for 10 million, 100 million and one billion keys. Include an old and new index during rebuild.
2. **Implementation.** Write table tests for empty files, queries below/above the fence range, exact fence matches, missing odd keys and a partially filled final block.
3. **Design.** Specify a byte encoding for `(tenantID, timestamp, eventID)` that supports a tenant's time range. Demonstrate its ordering with adversarial byte values.
4. **Debugging.** A hint file points to sequence 900 while the recovered log ends at 850. Decide whether to ignore, rebuild or trust it, and explain what evidence your decision uses.

## Common misconceptions

- **"More data needs a bigger index."** More *keys* do. A terabyte of 100 KB values needs a thousandth of the directory that a terabyte of 100-byte values needs.
- **"An index needs an entry for every record."** Not if the file is sorted. One entry per block is enough.
- **"A hash index is always the fastest for point reads."** Only while it fits in memory. Once lookups in the index itself miss the cache, every read costs extra random I/O.
- **"The index is just an optimization, so a stale one is only slow."** A stale index returns old values or reports that existing keys are missing.

## Interview perspective

For “why not keep a map of every key?”, quantify cardinality and entry footprint, then discuss ranges and restart cost. For “why a sparse index?”, explain which ordering in the underlying data makes it correct.

## Solution to the prediction

**No: the number of keys decides, not the number of bytes.** At the chapter's assumed 80 bytes per entry, 10 million keys need about 0.8 GB, which fits on most servers. Ten billion keys need about **800 GB** of memory for the same 1 TB of data. The values average 100 KB in the first case and 100 bytes in the second.

**If almost every query is a prefix range, a hash index is the wrong structure at any size.** Hashing scatters neighbouring keys, so finding everything with a given prefix means examining every key. You need sorted data, and then a sparse index is enough to find where the range starts.

## Summary

Indexes exchange maintenance and memory for a smaller candidate set. Hashing optimizes equality, order enables ranges, and sparse indexes depend on sorted data. Comparator and file-lifetime rules are correctness requirements.

## Further reading

- [Bitcask: A Log-Structured Hash Table](https://raw.githubusercontent.com/basho/bitcask/develop/doc/bitcask-intro.pdf) — Basho (type: paper). Follow a point lookup and then account for the key directory.
- [LevelDB table format](https://github.com/google/leveldb/blob/main/doc/table_format.md) — Google (type: docs). Concrete block handles, ordered data and an index/footer structure; compare with your own format rather than copying it blindly.
