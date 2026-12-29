---
title: Dependency Graph
description: Which modules and concepts depend on which — what must come first, what can be reordered, and the threads that run through the whole curriculum.
---

# Dependency Graph

Two views: **module-level** prerequisites (what to read before what) and **concept threads** (ideas that are introduced in one module and deepened in several later ones). The numeric order in the sidebar is a valid topological order of the module graph; the graph tells you which reorderings are safe.

## Module dependencies

Solid edges are hard prerequisites: the later module uses the earlier module's vocabulary or artifacts without re-explaining them. Dotted edges are strong recommendations: the later module is understandable without the earlier one, but noticeably shallower.

Module 01 is a prerequisite of *everything* and is omitted from the diagram for legibility.

```mermaid
flowchart TB
  subgraph S1[Stage 1 · Foundations]
    M02[02 Operating Systems]
    M03[03 Networking]
  end
  subgraph S2[Stage 2 · Advanced Go]
    M04[04 Go Runtime]
    M05[05 Go Concurrency]
    M06[06 Go Production]
  end
  subgraph S3[Stage 3 · Systems]
    M07[07 Storage Engines]
    M08[08 Databases]
    M09[09 Caching]
    M10[10 Scalability & Load]
  end
  subgraph S4[Stage 4 · Distributed]
    M11[11 Distributed Foundations]
    M12[12 Replication & Consistency]
    M13[13 Consensus & Coordination]
    M14[14 Messaging]
  end
  subgraph S5[Stage 5 · Perf & Reliability]
    M15[15 Observability]
    M16[16 Performance]
    M17[17 Reliability]
    M18[18 Testing]
  end
  subgraph S6[Stage 6 · Architecture]
    M19[19 Security]
    M20[20 System Design]
    M21[21 Production Engineering]
  end
  subgraph S7[Stage 7 · Expert]
    M22[22 Advanced Projects & Capstone]
    M23[23 Expert Practice]
  end

  M02 --> M03
  M02 --> M04
  M02 --> M07
  M03 --> M06
  M03 --> M11
  M04 --> M05
  M03 -.-> M05
  M04 --> M16
  M05 --> M06
  M05 --> M07
  M06 --> M07
  M06 --> M15
  M06 --> M09
  M06 --> M19
  M06 -.-> M17
  M06 --> M21
  M07 --> M08
  M08 -.-> M09
  M08 -.-> M16
  M08 -.-> M17
  M07 --> M13
  M07 --> M14
  M08 --> M12
  M08 --> M21
  M05 --> M10
  M09 -.-> M10
  M09 --> M20
  M08 --> M11
  M10 --> M11
  M10 -.-> M15
  M10 --> M16
  M10 --> M17
  M11 --> M12
  M11 --> M14
  M11 -.-> M15
  M11 --> M17
  M12 --> M13
  M13 --> M14
  M13 --> M18
  M14 --> M20
  M10 -.-> M20
  M15 -.-> M20
  M17 -.-> M20
  M14 -.-> M15
  M15 --> M16
  M15 --> M17
  M16 --> M22
  M17 --> M18
  M05 -.-> M18
  M06 -.-> M18
  M12 -.-> M18
  M17 --> M21
  M10 -.-> M21
  M18 -.-> M21
  M18 --> M22
  M03 -.-> M19
  M08 -.-> M19
  M11 -.-> M19
  M17 -.-> M19
  M19 --> M20
  M19 -.-> M21
  M20 --> M22
  M21 --> M22
  M07 --> M22
  M15 --> M22
  M19 --> M22
  M22 --> M23
```

### Reading the graph

- **02 → 04 / 07 / 03:** the Go scheduler is built on OS threads and `epoll`; storage engines are built on the page cache and `fsync`; sockets are file descriptors with kernel buffers. Skipping 02 makes all three modules hand-wavy.
- **03 ⇢ 05:** graceful shutdown (05) starts where the load balancer's drain sequence (03) ends, and in-process cancellation (05) is the inside of the cross-service deadline propagation 03 describes. 05 is readable without 03, but the shutdown chapter's numbers only make sense with the drain in front of them.
- **06 → 07:** storage projects use the production API/error boundaries, ownership, bounded resources and failure-testing discipline from 06. A durable engine must distinguish absent from corrupt, unknown outcomes from definite rejection, and successful startup from verified recovery.
- **07 → 13 / 14:** Raft requires a durable log with well-defined persistence points; Kafka *is* a partitioned, replicated log. Both modules assume you have built a WAL.
- **08 → 12:** isolation levels and consistency models are constantly confused; module 12 assumes you already know what serializability, snapshot isolation, and write skew are.
- **05 → 10:** bounded channels, semaphores and backpressure in one process (05) are the small version of the queues, limits and refusals of 10.
- **10 → 11:** partitioning, consistent hashing, and backpressure are introduced on a single node's worth of reasoning before they get distributed.
- **13 → 14:** consumer-group coordination, partition leadership, and the ISR are coordination problems; messaging is placed after consensus for that reason.
- **15 → 16 → 17 → 18:** see, diagnose, withstand, verify. Observability comes first because the other three consume its signals.
- **10 ⇢ 15, 11 ⇢ 15:** the incidents of 15 are pools, queues and retries. It uses Little's Law and saturation (10) and retries with unknown outcomes (11) without explaining them again. Its first eight chapters are readable after 06.
- **08 ⇢ 16:** the round-trip chapter of 16 is about queries and row locks, and uses batches, pipelining and hot rows from 08 without explaining them again. The rest of 16 is readable without it.
- **05 ⇢ 18, 06 ⇢ 18, 12 ⇢ 18:** `synctest`, table tests, a first fuzz target (05, 06) and histories with a checker (12) are used in 18 and not explained again. Its first four chapters are readable after 06 and 08.
- **08 ⇢ 19, 11 ⇢ 19, 17 ⇢ 19:** row-level security needs indexes and connection pools (08), signed messages build on idempotency keys (11), and the first hour after a leak uses the roles and the timeline of 17. Its chapters on tokens, injection and SSRF are readable after 06.
- **19 → 20:** every system-design case study includes a security section; the threat-modeling vocabulary must already exist.
- **10 ⇢ 20:** the first six case studies continue chapters of 10 (limits, subsets, trees of relays), 11 and 13 at a larger size, and link to their measurements instead of repeating them. 11 and 13 are required anyway, through 14.
- **15 ⇢ 20:** the case studies on metrics and logs use the compression, the cardinality and the wide log lines of 15 without explaining them again. The other modules that Part 2 of 20 builds on (07, 09 and 14) are required anyway.
- **17 ⇢ 20:** the case studies on jobs, payments and the gateway use its promises, time limits, bulkheads and failure domains, and the catalog takes the price of a second region from it. The rest of Part 3 builds on 08, 11 and 13, which are required anyway.
- **08 → 21, 17 → 21:** the online schema change of 21 uses the locks, the MVCC snapshots and the first version of *expand and contract* from 08. Its canaries, regions and runbooks continue the error budgets and the failure domains of 17.
- **10 ⇢ 21, 18 ⇢ 21, 19 ⇢ 21:** single chapters of 21 go on where these stop: autoscaling after 10, the test with two versions after the contracts of 18, a new password and certificates after the key change of 19. They link to it and are readable without it.
- **07 → 22, 15 → 22:** the metrics database of 22 is built from the log, the checksums and the merging of 07 and the encoder of 15, and it answers the questions about counters that 15 has asked.
- **19 → 22:** the gateway of 22 begins with the page of requirements from the hardening pass, and refuses what two parsers would read differently.
- **13 → 22, 14 → 22** (required anyway, through 20): the controllers of the capstone are the Raft from 13, its epochs are the fencing tokens from there, and its log, groups and delivery build what 14 has explained and measured with Kafka.
- **08 ⇢ 09:** a cache is a replica without a protocol. Invalidation (09) uses commits, replica lag and the outbox from 08, and the question "can the database refill the cache?" needs 08's throughput curve.

### Safe reorderings

- 09 (Caching) can be read any time after 06. It then takes a few things on trust that 08 explains: stale replicas, connection pools, and fixed hash slots.
- 15 (Observability) can be pulled forward to right after 06 if you want instrumentation earlier; the baseline chapter in 06 is designed to make that unnecessary.
- 19 (Security) can be read any time after 06 for the authn/authz material; the chapter on service identity needs 03, and the one on incidents gains from 17.
- 08's NoSQL chapter can be read after 12 instead of before; the Dynamo-style material is deeper once quorums are understood.

## Project dependencies

Later projects reuse earlier ones. Build order matters more than reading order here.

```mermaid
flowchart LR
  P11[P1.1 TCP server] --> P12[P1.2 HTTP/1.1 server]
  P11 --> P13[P1.3 Connection pool]
  P14[P1.4 Worker pool & pipeline] --> P21[P2.1 Config & flag service]
  P15[P1.5 Rate limiter] --> P42[P4.2 API gateway]
  P16[P1.6 In-memory cache] --> P25[P2.5 Distributed cache]
  P13 --> P25
  P22[P2.2 WAL] --> P23[P2.3 LSM KV store]
  P22 --> P27[P2.7 Durable job queue]
  P23 --> P31[P3.1 Replicated KV]
  P26[P2.6 Service discovery] --> P31
  P31 --> P32[P3.2 Raft]
  P22 --> P32
  P32 --> P33[P3.3 Lock / lease service]
  P32 --> P34[P3.4 Distributed scheduler]
  P27 --> P35[P3.5 Event processing]
  P32 --> P36[P3.6 Simulation harness]
  P23 --> P36
  P22 --> P36
  P31 -.-> P36
  P22 --> P41[P4.1 Metrics database]
  P23 --> P41
  P22 --> CAP[P4.3 Capstone]
  P32 --> CAP
  P35 --> CAP
  P25 --> CAP
  P12 --> P42
  P42 --> CAP
  P41 --> CAP
```

## Concept threads

These ideas are never "done" in one module. Each row is a thread you should be able to follow from its first appearance to its most advanced form; the knowledge map tracks your position on each.

| Thread | Path through the curriculum |
|---|---|
| **The write path** — how a byte becomes durable and replicated | 02 page cache & `fsync` → 07 WAL, group commit, torn writes → 08 PostgreSQL WAL & checkpoints → 12 replicating the log → 13 the Raft log and its persistence rules → 14 Kafka's segment log and ISR → 22 the capstone's storage layer |
| **Retries and idempotency** — what happens when an operation is attempted twice | 01 failure-first thinking → 06 client retries, budgets, idempotency keys → 11 delivery semantics, exactly-once myth, dedup windows → 13 outbox and exactly-once *effects* → 14 idempotent consumers → 17 retries over a whole call graph |
| **Time** — clocks, timeouts, ordering | 02 what reading a clock costs → 05 timers, tickers, clock injection → 11 physical vs. logical time, Lamport, vector clocks, HLC → 13 leases and their clock assumptions → 14 watermarks and event time → 17 timeouts and deadline propagation |
| **Queueing** — where work waits and what that costs | 01 Little's Law → 05 bounded channels and backpressure → 10 queueing theory, admission control, metastability → 14 consumer lag, flow control → 16 latency under load, coordinated omission → 17 cascades, short queues, starting from zero |
| **Consistency** — what a reader is allowed to observe | 08 isolation levels and anomalies → 09 cache/database consistency → 12 consistency models, linearizability → 13 linearizable operations via consensus → 14 ordering and event-time consistency → 20 consistency sections in every case study |
| **Concurrency** — sharing state correctly and cheaply | 02 threads, context switches → 04 scheduler, memory model, `sync` internals → 05 patterns, contention, shutdown → 07 latches inside engines → 08 locks and MVCC → 16 contention profiling → 18 choosing the order of steps, races in the database |
| **Observability** — knowing what a system is doing | 01 experiment hygiene → 04 profiling tools → 06 instrumentation baseline → 15 the discipline → 16/17 diagnosis and incident use → 22 instrumenting the capstone |
| **Failure** — what breaks, how, and what to do about it | 01 failure-first thinking → 03 network failure taxonomy → 11 partial failure, failure detection → 12 failover and split brain → 17 failure domains, cascades, restores, chaos experiments, incidents → 18 a power failure at every write, simulation → 21 deploy-time failure → 23 incidents across several systems |
| **Estimation** — reasoning with numbers | 01 numbers and estimation → 07 amplification arithmetic → 09 hit-ratio economics → 10 capacity planning → 16 tail-latency math → 20 every case study opens with scale |
| **Proof** — how you know that something is right | 01 experiments with a prediction → 05 forcing one interleaving → 06 table tests, fuzzing → 07 every crash cut → 12 histories and a checker → 13 all states of a model, a simulator for Raft → 16 regression gates → 18 properties, own schedulers, simulation from one seed → 22 the capstone's harness |
| **Reading source** — learning from real implementations | 01 method → 03 `net/http` → 04 runtime → 06 `database/sql`, `grpc-go` → 07 Pebble/bbolt → 08 PostgreSQL → 09 `singleflight`, Redis, otter → 13 etcd/raft → 14 Kafka, NATS → 23 the full index |

## Maintaining this graph

When a module is written and a prerequisite is discovered that this graph does not show, add the edge here **and** add a "Prerequisites" entry on the module's landing page. When a project changes what it reuses, update the project graph. The graph is part of the curriculum's contract with the reader: it must not lie.
