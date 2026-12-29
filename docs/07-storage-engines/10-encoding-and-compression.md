---
title: "Layout changes which bytes the engine must touch"
sidebar_label: Encoding and compression
description: "Measure fixed and variable encodings, prefix compression and row/column organization while preserving comparators, bounded decoding and block-level access."
---

# Layout changes which bytes the engine must touch

Compressing a whole table makes it small, but one point lookup now inflates hundreds of megabytes. Replacing fixed-width keys with varints reduces file size and silently changes bytewise ordering. A smaller file has become a slower or incorrect index.

Encoding is part of the access method: it determines where values can be found, what can be compared without decoding, and which bytes must be fetched and decompressed together.

:::tip[Predict first]
Three integer columns are an increasing identifier, a repeated tenant number and a four-valued status. Will compressing row order and column order produce the same size? Does the smallest uncompressed representation necessarily produce the smallest compressed result?
:::

## Encode the workload, not just a value

A varint stores seven bits per byte, lowest bits first. The top bit of each byte says whether another byte follows. Take 300, which is `10 0101100` in binary:

```text
low seven bits    0101100   more follows, so set the top bit   1010 1100 = ac
remaining bits         10   last byte, top bit clear           0000 0010 = 02

300 → ac 02     two bytes instead of eight
```

**[Guaranteed — unsigned base-128 varint representation]** Small integers use fewer bytes, while a `uint64` can require ten bytes rather than the fixed eight. The trade-off includes branch/decode work and random access: a byte offset cannot identify the 100th variable-width value without an index or scanning from a checkpoint. In Go, distinguish truncated input from overflow using the documented [`binary.Uvarint`](https://pkg.go.dev/encoding/binary#Uvarint) result.

**[Guaranteed — ordering distinction]** A varint is not an order-preserving substitute for a fixed big-endian key. For example, 255 encodes with a larger first byte than 256 in unsigned varint form. The [persisted comparator](./04-indexing.md) must either decode numeric keys or use an order-preserving key encoding. Storage efficiency cannot silently change logical ordering.

Sorted integers can use delta encoding; sorted strings can share prefixes. Repeated values may benefit from run-length or dictionary encoding. Those mechanisms need restart positions, bounds and versioned interpretation rules. A decoder that trusts a corrupted run length or dictionary index can allocate unbounded memory or access outside a block.

## Prefix compression needs restart points

For neighboring sorted keys, store shared-prefix length, suffix length and suffix bytes. Four neighbouring keys from the lab:

| Key | Shared with the previous key | New bytes | Stored |
|---|---|---|---|
| `tenant/0001/event/00000000` | 0 (restart point) | 26 | the whole key |
| `tenant/0001/event/00000001` | 25 | 1 | `1` |
| `tenant/0001/event/00000002` | 25 | 1 | `2` |
| `tenant/0001/event/00000010` | 24 | 2 | `10` |

With one byte for each length, that is 38 bytes instead of 108. The price appears when you want the fourth key alone. Its stored bytes are `10`, which mean nothing without the third key, which needs the second, which needs the first.

To seek without decoding every earlier key, periodically emit a full restart key and keep restart offsets. Search restart keys, then decode forward within the selected interval.

**[Approximation]** Longer intervals reduce full-key overhead while increasing work per seek and the amount of context damaged by a malformed record. The interval is a **trade-off**, not a magic constant. Prefix bytes do not include all costs: count restart-offset arrays, block headers, checksums and indexes too.

The lab uses one-byte lengths because its fixed generated keys and shared prefixes are shorter than 128 bytes. A general format needs explicit bounded length encoding. The representation is educational, not LevelDB-compatible.

## Measure the layout experiment

From `projects/labs/`:

```bash
go run ./07-storage-engines/encodinglab
```

Measured on 2026-10-14, Go 1.26.6, Ubuntu 24.04 / Ryzen 7 5800U, one timed run per layout, standard-library DEFLATE `BestSpeed`:

```text
fixed rows    raw=2400000 compressed=305234 encode=  22.14ms decode=  16.78ms
fixed columns raw=2400000 compressed=162940 encode=  13.08ms decode=  13.90ms
varint rows   raw= 483488 compressed=195643 encode=   8.65ms decode=   6.56ms
keys: length-prefixed=2700000 prefix-encoded=465800 restart-interval=16 (offset array excluded)
```

**[Implementation detail — encodinglab]** There are 100,000 rows with `id=i`, `tenant=i/1000`, `status=i%4`. Fixed layouts use three little-endian 64-bit values; the varint layout uses the same values row-wise. Every compressed output is fully decoded and byte-compared with its input, with a bounded reader. Timing includes codec setup and allocations and is illustrative, not a stable benchmark. The input is strongly correlated by design.

Fixed columns compress to fewer bytes than varint rows even though their raw input is almost five times larger. Layout exposes repetition to the codec. This says nothing universal about random or already-compressed values: change the generator, keep the workload description, and rerun before recommending a layout.

The prefix result excludes 6,250 restart offsets. Four-byte offsets would add 25,000 bytes, making 490,800 bytes before other metadata, rather than 465,800. Reporting only suffix bytes would overstate the saving. Add an actual seek decoder as an exercise; the present lab counts bytes, not seek cost.

Why do columns compress so much better? Look at three rows in both layouts:

```text
rows:      id tenant status | id tenant status | id tenant status
           500  0  0        | 501  0  1        | 502  0  2

columns:   500 501 502 …    | 0 0 0 …          | 0 1 2 …
```

In the row layout, three kinds of value take turns, so the compressor rarely sees a long repeat. In the column layout, a thousand equal tenant numbers sit next to each other, and the status column repeats the same four values for its whole length.

## Compress blocks that match the read unit

Whole-file compression maximizes shared history but makes independent access expensive unless the codec/format provides seekability. Block compression limits decompression work and corruption scope. Small blocks cost more headers and lose cross-block redundancy; large blocks read/decode more irrelevant data per point request.

**[Common practice]** Store each block's compression identifier, compressed length, bounded uncompressed length and integrity metadata. Validate before allocation and verify the appropriate bytes before using decoded data. If the cache holds decoded blocks, compare its footprint with the alternative of compressed blocks plus repeated decode CPU.

**[Implementation detail — Go's `compress/flate` API]** Finalizing the writer matters; successful `Write` alone does not complete a stream. The lab checks `Close` and verifies round trips. Its [`flate` codec](https://pkg.go.dev/compress/flate) is a convenient standard-library demonstration, not a recommendation that every engine use DEFLATE.

**[Approximation]** If raw transfer is 100 MB at 200 MB/s, transfer alone costs 0.5 s. If compression produces 25 MB and decoding the same data takes 0.2 s, a non-overlapped path costs about 0.325 s before fixed costs. If the input was already in memory, the transfer saving might vanish while decode cost remains. State the cache and overlap assumptions before claiming compression improves latency.

## Row versus column is an access choice

A row layout keeps fields needed together close together. A column layout lets an analytical scan skip unrelated fields and apply encoding to homogeneous values. Fetching one full row from many independent columns can require several lookups/decompressions. Updating a few fields can create different write/rewrite costs in each layout.

For a query summing one 8-byte field across ten million rows with twenty such fields, the raw projected field contains 80 MB while full fixed rows contain 1.6 GB. That 20× ratio is a byte-layout calculation, not a promised 20× latency improvement. Indexes, filtering, compression, cache and CPU change the result. The later metrics project will reuse this reasoning; a general analytical engine is outside `minikv`'s scope.

## What breaks this design?

At 10× cardinality, dictionaries can outgrow the saving they provide. At 100× block size, decompression p99 and scratch-buffer memory can dominate point reads. A poisoned uncompressed-length field can exhaust memory unless validated against a hard format limit.

Format evolution must preserve old-file readability or explicitly migrate it. Persist a version and codec identifier; reject unknown mandatory features. Do not interpret old bytes using a newer comparator just because the decoder still returns values. Compression, integrity and ordering form one format contract.

## Exercises

1. **Implementation.** Add prefix-key seek decoding with a restart index. Test malformed shared lengths, invalid restart offsets and keys before/after every boundary.
2. **Performance.** Change the lab to random tenant/status values, then repeated versus high-entropy payloads. Report bytes and several timed runs; explain which conclusion survives.
3. **Design.** Choose block size and cache representation for 95% point hits versus long projected scans. Name the measurement that would change the choice.
4. **Failure injection.** Feed a decoder an enormous declared output length and a tiny compressed input. Prove that memory and CPU work are bounded by your contract, not merely by trusted test data.

## Common misconceptions

- **"Smaller is faster."** Only if the time saved reading exceeds the time spent decoding, and data that is already in memory saves no reading.
- **"The smallest encoding compresses best."** In the lab, varint rows started out five times smaller than fixed columns and ended up larger.
- **"Varints are fine for keys."** They do not sort in numeric order.
- **"Compress the whole file for the best ratio."** Then reading one record means decompressing everything before it.
- **"Columnar is the modern choice."** It suits scans over a few fields. Fetching or updating whole rows gets more expensive.

## Interview perspective

"How would you store a billion events so that queries stay cheap?" A weak answer names a format. A strong answer asks which fields queries read and filter on, picks row or column layout from that, sorts so that similar values become neighbours, and sizes compressed blocks to match the typical read. A good follow-up is "what does a point lookup cost in your design?", which tests whether you noticed that the block, not the record, is the unit you read.

## Solution to the prediction

**No, the order matters a great deal.** The same 2,400,000 bytes compress to **305,234** as rows and **162,940** as columns, because columns put similar values next to each other.

**The smallest input does not give the smallest output.** Varint rows are by far the smallest before compression, 483,488 bytes, but they compress to 195,643, which is more than the fixed columns need. The varints had already removed some of the redundancy, and the row order hid most of the rest from the compressor.

## Summary

Layout controls locality, comparability and decode work. Measure complete representations, including restart/index overhead, and choose compression boundaries from access patterns. Smaller bytes are useful only when the engine can still locate and interpret them correctly.

## Further reading

- [`encoding/binary`](https://pkg.go.dev/encoding/binary) — Go (type: docs). Exact varint decoding results and overflow/truncation semantics.
- [`compress/flate`](https://pkg.go.dev/compress/flate) — Go (type: docs). Stream lifecycle and codec behavior used by the experiment.
- [LevelDB table format](https://github.com/google/leveldb/blob/main/doc/table_format.md) — Google (type: docs). Relate block-level access and metadata to the ordered-table design.
