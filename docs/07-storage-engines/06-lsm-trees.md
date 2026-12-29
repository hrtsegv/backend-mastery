---
title: "An LSM-tree postpones work; it does not remove it"
sidebar_label: LSM-trees
description: "Trace durable writes through memtables, sorted tables, Bloom filters and manifest commits, then explain tombstones and compaction debt."
---

# An LSM-tree postpones work; it does not remove it

The store handles a write burst at excellent throughput, then stalls while no foreground request is doing much work. Level 0 has filled, readers search too many files, and compaction has run out of spare bandwidth. The benchmark ended before the postponed work arrived.

An LSM-tree exchanges immediate page updates for append, sorted flushes and later merges. The engineering question is whether that work can be serviced continuously under the actual workload.

:::tip[Predict first]
A delete is in a newer SSTable and an older value is in a deeper table. May a compactor drop the delete because it has no value bytes? What if a snapshot from before the delete is still open?
:::

## The parts, in the order a write meets them

| Part | What it is |
|---|---|
| **Memtable** | A sorted structure in memory that holds the newest records. The WAL protects it. |
| **SSTable** | An immutable file of sorted records, produced when a full memtable is flushed. |
| **Level 0 (L0)** | The freshly flushed SSTables. Their key ranges overlap, so a lookup may have to check all of them. |
| **Levels 1, 2, …** | Older data, merged so that the files inside one level do not overlap. Each level is typically 10× larger than the one above. |
| **Compaction** | The background work that merges SSTables, drops records nobody needs, and moves data down. |
| **Tombstone** | A record that says "this key was deleted at sequence N". Files are immutable, so a delete has to be written as a new record. |
| **Manifest** | The durable list of which SSTables make up the database. |

A write therefore costs one log append and one insert in memory. Everything else happens later, and the rest of the chapter is about that "later".

## Follow one write, then one restart

For the proposed engine, serialize writes, assign sequence numbers, append an atomic batch to the [WAL](./03-write-ahead-log.md), satisfy its durability policy, and publish the entire batch into the mutable memtable under the write coordinator. Advance the visible sequence only when the batch is fully installed; a new read view cannot observe half a batch.

When the memtable reaches its byte limit:

1. Freeze it and keep it readable; create a new mutable memtable and associated log boundary.
2. Write its sorted records into one or more immutable SSTables.
3. Make output content and filenames durable.
4. Commit one manifest edit installing the output set and advancing the covered WAL position.
5. Publish the new in-memory file-set version. Retire the frozen table/log only when no recovery or reader requirement needs them.

**[Guaranteed — this project's design]** A crash before manifest commit leaves the old manifest plus WAL sufficient for recovery. A crash afterward leaves referenced durable tables sufficient for the covered prefix. An orphan output is safe to clean up; a manifest referencing a missing table is not. The manifest is authoritative membership state, not a directory listing of everything ending in `.sst`.

```mermaid
flowchart TD
  W[Write batch] --> L[WAL durable]
  L --> M[Mutable memtable]
  M --> I[Immutable memtable]
  I --> T[Durable SSTable outputs]
  T --> V[Durable manifest edit]
  V --> R[Retire covered WAL when safe]
```

**[Common practice]** Use a sorted memtable such as a skip list or balanced tree, or a representation whose flush can sort bounded data. A skip list is not automatically lock-free: its insertion, reader publication and lifetime rules determine that property. Start with a simple lock and bounded ownership; concurrency comes after the persistence proof.

## What an SSTable needs

A useful project format contains sorted data blocks; checksums; an index of separator keys to block handles; key bounds; filter metadata; and a fixed footer locating the index and identifying format/version. Validate offsets against file size before reading or allocating. Data blocks can contain multiple versions and tombstones, ordered by user key ascending and sequence descending.

**[Implementation detail — LevelDB's documented table layout]** Its table format combines sorted data blocks with index/metadata blocks and a fixed footer. Read the [format description](https://github.com/google/leveldb/blob/main/doc/table_format.md) as an example of self-locating metadata, not the required format for `minikv`.

A point lookup checks the pinned view's mutable/frozen memtables and candidate tables for the greatest sequence not newer than its snapshot. Finding a tombstone at that sequence means absent; continue searching only if necessary to determine the winning version. A range iterator merges sorted streams, groups equal user keys, chooses the visible version, and suppresses tombstones. One stream per file gives both memory and comparison costs.

### Trace a lookup by hand

The notation `a@7` means key `a` written at sequence 7:

```text
memtable:        c@9 = "new"
L0, newer file:  a@7 = tombstone
L0, older file:  b@5 = "blue"
L1:              a@3 = "red"     c@2 = "old"
```

| Read | What happens | Result |
|---|---|---|
| `c`, now | The memtable has c@9. Nothing older can win, so stop. | `"new"` |
| `a`, now | Not in the memtable. The newer L0 file has a tombstone at 7. Stop. | absent |
| `a`, from a snapshot at sequence 4 | The tombstone is newer than the snapshot, so ignore it and go on. L1 has a@3. | `"red"` |
| `d`, now | Every place that might hold it must be checked, unless a filter rules it out. | absent |

Two lessons are in this table. The most expensive lookup is the one for a key that **does not exist**, which is why Bloom filters matter. And the tombstone is doing real work: if a compaction merged only the two L0 files and dropped a@7 as "just a delete", the second read would continue to L1 and return `"red"`. The deleted value would be back.

## Levels buy a bound on overlap

**[Common practice]** Level 0 admits overlapping flushed runs. In a leveled design, each later level is kept non-overlapping by user-key range, so a point query needs at most one candidate file per such level before filters and block indexes. Level 0 does not have that bound. Define whether a user key's versions can straddle file boundaries; the project keeps them together within a level to simplify lookup.

Compaction policies differ in *when* they merge, and that choice sets most of the engine's costs:

- **Leveled** compaction keeps one sorted run per level. Moving a file down means rewriting every file it overlaps in the next level. **[Implementation detail — LevelDB 1.23]** Its [notes](https://github.com/google/leveldb/blob/1.23/doc/impl.md) work the example: a 2 MB file overlaps about 12 files below it (10 because the next level is ten times larger, 2 at the edges), so moving 2 MB down one level reads and writes 26 MB.
- **Tiered** compaction lets several runs of similar size pile up in a level, then merges them all into one run of the next level. Each record is written about once per level.

**[Approximation]** With a size ratio of 10 between levels:

| | Leveled | Tiered |
|---|---|---|
| Bytes written per byte moved down one level | up to ~13 | ~1 |
| Runs a point lookup may check per level | 1 | up to 10 |
| Old versions kept in upper levels | up to ~11% of the data (1/10 + 1/100 + …) | up to several times the data under heavy overwrites |
| Temporary space for the largest merge | a few files | up to the size of the whole database |

Leveled pays when writing, and tiered pays when reading and in disk space. **[Implementation detail — RocksDB]** Leveled is its default, and its documentation describes the usual write amplification as "often larger than 10". Its tiered variant is called [universal compaction](https://github.com/facebook/rocksdb/wiki/Universal-Compaction), and the same page warns that a full compaction can temporarily double disk usage. The simplified lab in the next chapter is not a performance model of either.

In both policies, a compaction publishes its new files and removes its old ones in a single manifest edit.

Deleting an input file before publishing durable replacement membership can lose data. Deleting it immediately after publication can break an old reader. Durable membership and reader lifetime are different barriers.

## Bloom filters spend memory to avoid useless reads

For `n` inserted keys, `m` bits and `k` suitably distributed hashes:

```text
false-positive probability ~= (1 - exp(-k*n/m))^k
optimal k ~= (m/n) * ln(2)
```

A filter is a bit array. Inserting a key sets `k` bits chosen by hashing it. A query checks the same `k` bits, and one zero proves the key was never inserted. This is the whole mechanism, from `projects/labs/07-storage-engines/bloomlab`:

```go
func (f *filter) visit(key uint64, add bool) bool {
    h, step := mix(key), mix(key^0xa0761d6478bd642f)|1
    for i := 0; i < f.k; i++ {
        bit := h & f.mask
        word, flag := bit/64, uint64(1)<<(bit%64)
        if add {
            f.words[word] |= flag
        } else if f.words[word]&flag == 0 {
            return false // certainly absent
        }
        h += step
    }
    return true // when querying: every bit was set, perhaps by other keys
}
```

**[Approximation]** The formula assumes hash behavior that a concrete implementation approximates. A correct Bloom filter has no false negatives for inserted keys while its construction, bits and hash/encoding scheme remain intact. A negative answer is useful for point absence, not an arbitrary range. A positive answer only means “check the table.”

From `projects/labs/`:

```bash
go run ./07-storage-engines/bloomlab
go test -race ./07-storage-engines/bloomlab
```

Actual deterministic results, Go 1.26.6, 100,000 inserted integer keys and 100,000 disjoint queries:

```text
bits/key= 5.24 k= 4 false-positive= 8095/100000 (8.0950%) model=8.1135%
bits/key=10.49 k= 7 false-positive=  655/100000 (0.6550%) model=0.6501%
bits/key=20.97 k=15 false-positive=    7/100000 (0.0070%) model=0.0042%
```

**[Implementation detail — bloomlab]** Bit counts round to a power of two; the displayed bits/key are actual allocation, not the requested 4/8/16. Stable mixed integer hashes use double hashing with an odd stride. These are observed false-positive counts over one fixed key population. Seven positives are too few to claim a precise universal probability. Tests independently check every inserted key for false negatives.

**[Approximation]** Ten million indexed keys at ten bits/key cost about 12.5 MB of filter bits before overhead. A filter's value depends on how often it avoids a block read versus the memory it displaces from the data cache. More bits can make a hit-heavy workload worse if they evict useful blocks. Persist the hash/encoding identifier: using a process-randomized hash seed after restart can turn a nominal filter into a source of false absence.

**[Guaranteed — correctness requirement for this table filter]** Insert user keys for tombstones as well as values. Skipping a table whose only entry for a key is a deletion can expose an older value elsewhere. “The table contains no value” is not equivalent to “the table contains no relevant record.”

## Deletes and old versions are constrained by readers

A tombstone can disappear only when no older value outside the compaction inputs can become visible afterward, and no retained snapshot needs the older history it suppresses. “We compacted two files” does not establish either condition. A conservative first implementation retains tombstones until bottommost coverage and snapshot conditions are proven.

For an active oldest snapshot at sequence 40, a key with versions 60, 50 and 30 may need 60 for current readers and 30 for that old snapshot; whether 50 can disappear depends on other live snapshots. A safe simple rule retains all versions newer than the oldest snapshot and the newest version at or below it. This may retain more than necessary, but it avoids inventing a visibility optimization without proof.

## What breaks this design?

Compaction is a queue, and the opening incident is what a full queue looks like. The burst was absorbed by memory and Level 0. When compaction could not empty L0 as fast as flushes filled it, the engine had to slow its writers. **[Implementation detail — LevelDB 1.23]** [Its limits](https://github.com/google/leveldb/blob/1.23/db/dbformat.h) show the stages: compaction starts at 4 L0 files, each write is delayed by 1 ms from 8 files, and writes stop completely at 12.

**[Approximation]** At ingress 20 MiB/s and eight bytes of background work per input byte, maintenance needs 160 MiB/s. If its service capacity is 100 MiB/s, debt grows 60 MiB/s, about 3,600 MiB in a minute. Bigger write buffers postpone the stall; they do not reverse that inequality.

Bound immutable memtables, Level-0 runs, compaction concurrency and temporary bytes. Admission control must engage before memory or disk exhaustion. At 10× scale, wider key overlap and hot ranges can raise amplification; at 100×, multi-level scheduling and resource isolation matter. More compactor goroutines cannot create device bandwidth and may worsen foreground p99.

## Exercises

1. **Implementation.** Build an SSTable reader that rejects overlapping block handles, out-of-file offsets, invalid checksums and unsorted keys. Which validations belong at open versus block read?
2. **Debugging.** Continue the hand trace. The snapshot at sequence 4 closes, and a compaction is being planned. Which files must it include before it may drop `a@7`? Would adding a file in Level 2 whose key range covers `a` change your answer?
3. **Estimation.** For 20 absent candidate tables and filter probability 0.00655, calculate expected false-positive table probes. Does that figure apply to successful lookups or a range scan?
4. **Design.** Specify the policy for a full immutable-memtable queue. Include request cancellation and the durability state of a request admitted before the bound was reached.

## Common misconceptions

- **"LSM writes are cheap."** The *foreground* part is. The full price includes every rewrite during compaction, often ten or more bytes per byte.
- **"Deleting data frees space."** It writes a tombstone, so the database first grows. Space returns when compaction reaches the old value.
- **"Bloom filters speed up reads."** They speed up reads of keys that are *not* in a table. They do nothing for range scans, and little for a key that is found in the first place you look.
- **"If compaction hurts latency, turn it down."** That moves the cost to every read and to disk usage, and eventually to a write stall.

## Interview perspective

Answer “why are LSM writes fast?” with the whole lifecycle: append, buffer, flush, merge and reclaim. Then explain the workload under which maintenance cannot keep up. A tombstone-resurrection example is stronger evidence of understanding than reciting component names.

## Solution to the prediction

**Not because it has no value bytes.** The tombstone is hiding the older value. If the compaction's inputs do not include every deeper table that might hold that key, dropping the tombstone makes the old value visible again. It may go only when nothing older remains beneath it, normally when the compaction reaches the bottom level for that key range.

**With an older snapshot open, both records must stay.** The snapshot has to see the old value, so the value cannot be dropped. Current readers must not see it, so the tombstone cannot be dropped either. Both become removable after the snapshot closes and a compaction covers them together.

## Summary

An LSM separates durable history, mutable visibility and immutable organization. Sorted runs and filters reduce read work; compaction pays for deferred organization. Manifest ordering, version retention and admission bounds keep those mechanisms correct.

## Further reading

- [Leveled Compaction](https://github.com/facebook/rocksdb/wiki/Leveled-Compaction) — RocksDB (type: docs). Range overlap and the cost of maintaining level invariants.
- [RocksDB Bloom Filter](https://github.com/facebook/rocksdb/wiki/RocksDB-Bloom-Filter) — RocksDB (type: docs). Practical memory/CPU/filter trade-offs beyond the textbook probability formula.
- [LevelDB implementation notes](https://github.com/google/leveldb/blob/main/doc/impl.md) — Google (type: docs). Connect log recovery, tables and background maintenance in a concrete engine.
