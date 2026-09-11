---
title: "07 · Storage Engines"
description: Storage from first principles — disks and SSDs, the I/O path, what durability means, write-ahead logs, B-trees, LSM-trees, compaction, Bloom filters, crash consistency — and building a miniature storage engine.
---

# 07 · Storage Engines

<span class="status status--planned">planned</span> · Stage 3 · Size XL · Prerequisites: [02](../02-operating-systems/index.md), [05](../05-go-concurrency/index.md)

## Why this module exists

A service writes a record, gets a success, and the record is gone after a power failure. A key-value store's write throughput is fine until it is not, because compaction has fallen behind. A database that "writes 10 MB/s" is doing 300 MB/s of disk I/O. An index that is fast for point reads is terrible for range scans, or the other way around.

Storage is where the abstractions are thinnest and the physics is closest. Everything above it — databases, replication logs, message brokers, consensus — inherits its guarantees and its failure modes. This module teaches storage from disks up and then has you build the core structures yourself, because durability is something you understand only after you have lost data you thought was safe.

## You should be able to

- Explain the latency, throughput, and parallelism characteristics of HDDs, SSDs, and NVMe, including erase blocks, the FTL, and device-level write amplification; reason about sequential vs. random I/O with numbers.
- Explain the I/O path from `write()` to the platter/flash, `fsync` vs. `fdatasync`, `O_DIRECT`, `mmap`, and what "durable" means on local disks vs. cloud block storage — and the class of bugs where fsync fails silently (**[Implementation detail]** flagged per filesystem/kernel).
- Explain why append-only logs are the fundamental durability primitive; design a WAL with segments, framing, checksums, group commit, truncation, and recovery from torn writes.
- Explain hash indexes (Bitcask model) and why ordered structures are needed.
- Explain B-trees and B+ trees: pages, fanout, splits and merges, copy-on-write vs. in-place update, and their write and read amplification; explain how PostgreSQL and InnoDB use them.
- Explain LSM-trees: memtable, SSTables, Bloom filters, leveled vs. tiered compaction, the read/write/space amplification triangle; predict the I/O behavior of a given configuration under a given workload.
- Compare B-tree and LSM for a workload with numbers, and explain the RUM conjecture.
- Explain checksums, snapshots, and backup consistency; explain how crash-consistency bugs arise and how to test for them.
- Explain latches vs. locks inside an engine and how concurrency is handled in memtables and page caches.
- Explain encoding, compression, and row vs. column layout and when each matters.

## Planned chapters

1. **The storage hierarchy and its physics** — HDD, SSD, NVMe: latency, IOPS, bandwidth, queue depth, erase blocks, FTL, wear; cloud block storage's very different numbers.
2. **The I/O path revisited** — page cache, direct I/O, `io_uring`, `fsync` semantics, torn writes, what disks lie about, the fsyncgate story and its lesson; a durability test you can run.
3. **Append-only logs and the WAL** — why logging is the durability primitive, segment design, framing and checksums, group commit and the fsync-frequency trade-off, truncation and recovery, log-structured storage in general.
4. **Indexing fundamentals** — hash indexes, Bitcask, the need for order, sparse vs. dense indexes.
5. **B-trees** — pages, fanout, B+ trees, splits/merges, fill factor, copy-on-write vs. in-place, write amplification, how PostgreSQL and InnoDB use them, `bbolt` as a readable example.
6. **LSM-trees** — memtable, flush, SSTable format, Bloom filters, sparse indexes, leveled vs. tiered compaction, compaction debt, read paths, RocksDB/Pebble as examples.
7. **B-tree vs. LSM** — the amplification triangle, the RUM conjecture, workload-driven choice with measurements from your own implementations.
8. **Checksums, snapshots, backups, corruption** — detecting corruption, consistent snapshots, incremental backups, crash-consistency testing with a fault-injecting disk.
9. **Concurrency inside engines** — latches vs. locks, lock-free memtables (skip lists), page-cache concurrency, MVCC from the storage angle (bridge to Module 08).
10. **Encoding and compression** — varints, prefix compression, block compression, row vs. column layout (bridge to the metrics system in Module 22).
11. **Checkpoint.**

## Projects

- **P2.2 — Write-ahead log.** Segmented, checksummed, with configurable fsync policy and group commit, truncation, and recovery that handles torn tails. Tests use a fault-injecting file layer that drops and reorders writes. Benchmarks quantify the cost of each fsync policy.
- **P2.3 — LSM-tree KV store (`minikv`).** Memtable (skip list), SSTables with Bloom filters and sparse index, leveled compaction, range scans, crash recovery via P2.2, a measured amplification report. This store is reused as the state machine under replication and Raft.
- **P2.4 — On-disk B-tree index** (recommended, optional). Page-based, with splits and merges, run on the same workload as `minikv` for a direct amplification comparison.

## Source expedition

`bbolt` (B+tree over `mmap`; small enough to read the core) or Pebble's compaction picker. Question: "what is the invariant this data structure maintains, where is it checked, and what breaks if the process dies between these two writes?"

## Interview perspective

Storage questions probe whether the candidate can reason from the disk up: "why is a random write more expensive than a sequential one on an SSD?", "what does your database do on commit?", "when would you pick an LSM over a B-tree?". Strong answers use amplification arithmetic; weak answers say "LSMs are for writes".

## Checkpoint

Theme: two scenarios — a durability bug (acknowledged writes lost after a crash, with the code and the fsync policy provided) and a performance mystery (30× write amplification on an LSM configuration, with compaction statistics provided). Diagnose both from mechanism, and fix them.
