---
title: "07 · Storage Engines"
description: Storage from first principles — disks and SSDs, the I/O path, what durability means, write-ahead logs, B-trees, LSM-trees, compaction, Bloom filters, crash consistency — and building a miniature storage engine.
---

# 07 · Storage Engines

<span class="status status--draft">draft</span> · Stage 3 · Size XL · Prerequisites: [02](../02-operating-systems/index.md), [05](../05-go-concurrency/index.md), [06](../06-go-production/index.md)

## Why this module exists

A service writes a record, gets a success, and the record is gone after a power failure. A key-value store's write throughput is fine until it is not, because compaction has fallen behind. A database that "writes 10 MB/s" is doing 300 MB/s of disk I/O. An index that is fast for point reads is terrible for range scans, or the other way around.

Storage is where the abstractions are thinnest and the physics is closest. Everything above it — databases, replication logs, message brokers, consensus — inherits its guarantees and its failure modes. This module teaches storage from disks up and then has you build the core structures yourself, because durability is something you understand only after you have lost data you thought was safe.

## You should be able to

- Explain the latency, throughput, and parallelism characteristics of HDDs, SSDs, and NVMe, including erase blocks, the FTL, and device-level write amplification; reason about sequential vs. random I/O with numbers.
- Separate visibility, persistence and acknowledgment; derive file/table/manifest publication order under a declared crash model, and explain why direct or asynchronous I/O does not remove it.
- Explain why append-only logs are the fundamental durability primitive; design a WAL with segments, framing, checksums, group commit, truncation, and recovery from torn writes.
- Explain hash indexes (Bitcask model) and why ordered structures are needed.
- Explain B-trees and B+ trees: pages, fanout, splits and merges, copy-on-write vs. in-place update, and their write and read amplification; explain how PostgreSQL and InnoDB use them.
- Explain LSM-trees: memtable, SSTables, Bloom filters, leveled vs. tiered compaction, the read/write/space amplification triangle; predict the I/O behavior of a given configuration under a given workload.
- Compare B-tree and LSM for a workload with numbers, and explain the RUM conjecture.
- Distinguish checksums, snapshot views, restorable checkpoints and backups; test acknowledged-history invariants and state what process kills, codec tests and persistence models cannot establish.
- Explain latches vs. locks inside an engine and how concurrency is handled in memtables and page caches.
- Explain encoding, compression, and row vs. column layout and when each matters.

## Chapters

1. [Your SSD's bandwidth is not your database's throughput](./01-storage-hierarchy.md) — queue depth, locality, physical budgets and cached-measurement limits.
2. [Durability is an ordering protocol](./02-durability-protocols.md) — file/name dependencies, failure models and counterexamples.
3. [The acknowledgment belongs after the log](./03-write-ahead-log.md) — framing, conservative recovery, batching, cancellation and segment lifecycle.
4. [An index buys fewer reads with more state](./04-indexing.md) — hash directories, sparse fences, ranges and persisted comparators.
5. [A B-tree is a page update protocol](./05-btrees.md) — fanout, splits, COW roots, WAL alternatives and reader-safe reuse.
6. [An LSM-tree postpones work; it does not remove it](./06-lsm-trees.md) — tables, filters, versions, tombstones and compaction debt.
7. [Choose the work you can afford to amplify](./07-amplification.md) — explicit denominators, full-lifecycle comparison and sustained capacity.
8. [Detecting damage is not recovering data](./08-corruption-and-backups.md) — integrity, crash oracles, consistent checkpoints and restoration.
9. [A reader needs a version and a lifetime](./09-engine-concurrency.md) — coherent view acquisition, latches, snapshots and reclamation.
10. [Layout changes which bytes the engine must touch](./10-encoding-and-compression.md) — byte counts, restart points, bounded decoding and row/column choices.
11. [Project P2.2: recoverable WAL](./11-project-wal.md).
12. [Project P2.3: minikv](./12-project-minikv.md).
13. [Project P2.4: COW B+ tree](./13-project-btree.md) — recommended, optional.
14. [Checkpoint](./14-checkpoint.md) — six attempt-first storage incidents with solutions and rubric.

## Experiments

Run from `projects/labs/`; source and commands are in `projects/labs/07-storage-engines/README.md`.

| Lab | What it establishes |
|---|---|
| `iolab` | Real cached reads and sync batching on disposable files; not raw-device or power-cut evidence |
| `crashlab` | Enumerated content/name persistence counterexamples in a stated model |
| `wallab` | Bounded framing, every short-tail cut, payload corruption and parser fuzzing |
| `indexlab` | Candidate/comparison counts and dirty-leaf locality in a page model |
| `bloomlab` | Seeded false-positive counts and no-false-negative insertion tests |
| `amplab` | Logical merge-work counts, run overlap and a fluid debt model |
| `versionlab` | Forced view-publication/reclamation interleaving with explicit pins |
| `encodinglab` | Actual byte counts and illustrative codec timings on correlated data |

Measured runs use Go 1.26.6 on Ubuntu 24.04, Linux 6.8.0-124, Ryzen 7 5800U. File I/O uses ext4 on `/dev/nvme0n1p2`. Model outputs are labeled separately from timings; no real power-cut experiment was performed.

## Projects

- [**P2.2 — Write-ahead log**](./11-project-wal.md). Explicit durability modes, bounded group commit, conservative recovery and segment lifecycle.
- [**P2.3 — minikv**](./12-project-minikv.md). WAL-backed atomic batches, sorted tables, multi-level compaction, snapshots and restorable checkpoints.
- [**P2.4 — COW B+ tree**](./13-project-btree.md) (recommended, optional). Durable creation and root publication, splits/merges, safe page reuse, checkpoints from pinned roots and a matched comparison with `minikv`.

`projects/{wal,minikv,btree}` are learner scaffolds, not completed engines. Start P2.2 before P2.3. Each specification has guarantees, failure tests and required `DESIGN.md`/`REPORT.md` deliverables.

## Source expedition

Follow `Tx.Commit`, `write` and `writeMeta` in [bbolt v1.4.3](https://github.com/etcd-io/bbolt/blob/v1.4.3/tx.go), with synchronization enabled. [Chapter 5](./05-btrees.md#source-expedition) asks you to prove the data-before-root order and reader lifetime. Also inspect [LevelDB 1.23's skip-list contract](https://github.com/google/leveldb/blob/1.23/db/skiplist.h): which write synchronization and allocation lifetime make its concurrent readers safe?

## Interview perspective

Storage questions probe whether the candidate can reason from the disk up: "why is a random write more expensive than a sequential one on an SSD?", "what does your database do on commit?", "when would you pick an LSM over a B-tree?". Strong answers use amplification arithmetic; weak answers say "LSMs are for writes".

## Checkpoint

[Six constructed incidents](./14-checkpoint.md), budgeted at 120 minutes: misplaced sync, unsustainable 30× write amplification, tombstone resurrection, COW lifetime/root ordering, an inconsistent backup and broken encoding/filter contracts. Attempt before opening the solutions. Only the learner records mastery after the checkpoint.
