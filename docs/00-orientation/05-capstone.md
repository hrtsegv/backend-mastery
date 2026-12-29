---
title: Capstone
description: The proposed final project — a distributed, replicated, partitioned event streaming platform with a real application on top — and why it was chosen.
---

# Capstone: a distributed event streaming platform

**Working name:** `sluice` (a channel that controls the flow of water; rename freely).

The capstone is a durable, partitioned, replicated commit-log service — the family of systems Kafka, Redpanda, NATS JetStream, and Pulsar belong to — with a realistic application built on top of it. It is built in phases over the last part of the curriculum and is the artifact you will be able to discuss in depth in a serious backend or system-design interview.

This page is the proposal. The specification is [Project P4.3](../22-advanced-projects/12-project-sluice.md) in Module 22, with two finished test benches, one in virtual time and one for real processes, and a page for each phase. The [last one](../22-advanced-projects/24-sluice-defense.md) is the defense. Where the two differ, the specification counts: for example, it begins with only one level of confirmation, the strictest, and leaves `acks=0` and `acks=1` as an extension.

## Why this system

The capstone must integrate most of the curriculum without being an artificial mash-up. A streaming platform does that naturally because every part of it *is* a curriculum topic:

| Curriculum area | Where it appears in the capstone |
|---|---|
| Networking (03) | A binary client protocol with framing, batching, connection management, and a gRPC/HTTP admin API |
| Go runtime & concurrency (04, 05) | Per-connection and per-partition goroutine models, backpressure from disk to socket, zero-allocation hot paths, graceful shutdown of a stateful node |
| Go production engineering (06) | Package design for a multi-binary system, configuration, client SDK design, error taxonomy |
| Storage engines (07) | Segmented, indexed, checksummed log files; `fsync` policy; retention and compaction; recovery |
| Databases (08) | The application layer uses PostgreSQL with a transactional outbox and CDC into the platform |
| Caching (09) | Metadata caching in clients; hot-partition mitigation |
| Scalability (10) | Partitioning, partition assignment and rebalancing, consistent hashing for producers, admission control on ingest |
| Distributed foundations (11) | Failure detection between brokers; idempotent producers with sequence numbers; dedup windows |
| Replication & consistency (12) | Per-partition leader/follower replication with an in-sync-replica set; what "acknowledged" means at each `acks` level |
| Consensus & coordination (13) | A Raft-backed controller for cluster metadata, partition leadership, and consumer-group membership; leases and fencing for partition leaders |
| Messaging (14) | Consumer groups, offsets, rebalancing, retention, compaction, delivery guarantees end to end, DLQ semantics in the application |
| Observability (15) | Full OpenTelemetry instrumentation; broker, partition, and consumer-lag metrics; traces across producer → broker → consumer |
| Performance (16) | Throughput and tail-latency work with measured reports: batching, `sendfile`, page-cache behavior, GC tuning under sustained load |
| Reliability (17) | Broker failure, leader failover, partition unavailability, disk-full behavior; chaos experiments; runbooks |
| Testing (18) | Deterministic simulation of the controller and replication protocol; Jepsen-style checks on ordering and durability guarantees; property tests on the log format |
| Security (19) | mTLS between brokers and clients; ACLs on topics; secrets and certificate rotation |
| System design (20) | The design doc, the alternatives considered, and the "what breaks this" analysis |
| Production engineering (21) | Multi-broker deployment (Compose, then Kubernetes), rolling upgrades with wire-format compatibility, a zero-downtime protocol change |

It is also a system whose design space is well documented (Kafka's KIPs, the Redpanda and Pulsar architecture papers, the NATS JetStream design), so every decision you make can be compared with what practitioners chose and why.

## What it is

```mermaid
flowchart TB
  subgraph Clients
    P[Producers<br/>idempotent, batched]
    C[Consumers<br/>groups, offsets]
  end
  subgraph Cluster
    CTRL[Controller<br/>Raft-replicated metadata:<br/>topics, partitions, leaders, ISR,<br/>consumer groups]
    subgraph B1[Broker 1]
      L1[(partition A · leader)]
      F2[(partition B · follower)]
    end
    subgraph B2[Broker 2]
      F1[(partition A · follower)]
      L2[(partition B · leader)]
    end
    subgraph B3[Broker 3]
      F1b[(partition A · follower)]
      F2b[(partition B · follower)]
    end
  end
  subgraph App[Application layer]
    PG[(PostgreSQL<br/>orders + outbox)]
    OUT[Outbox relay / CDC]
    MV[Materialized views<br/>idempotent consumers]
  end
  P -->|append| L1
  P -->|append| L2
  L1 -.->|replicate| F1
  L1 -.->|replicate| F1b
  L2 -.->|replicate| F2
  L2 -.->|replicate| F2b
  C -->|fetch| L1
  C -->|fetch| L2
  CTRL <-->|heartbeats, leadership, ISR| B1
  CTRL <-->|heartbeats, leadership, ISR| B2
  CTRL <-->|heartbeats, leadership, ISR| B3
  P -->|metadata| CTRL
  C -->|group membership, offsets| CTRL
  PG --> OUT --> P
  C --> MV
```

**Core guarantees (target):**

- Records appended to a partition are totally ordered within that partition.
- A record acknowledged with `acks=all` is durable on every in-sync replica and survives the loss of any minority of replicas.
- Producers with idempotence enabled do not create duplicates on retry within a session.
- Consumer-group offsets are committed atomically per partition, and a consumer never observes a record before it is committed.
- Cluster metadata changes are linearizable (they go through Raft).

Every one of these will be *tested*, not asserted — with the deterministic simulation harness and with history checking.

## Phases

The capstone is built in phases; each has its own definition of done, design note, and measurements. Phases reuse earlier projects.

| Phase | Deliverable | Reuses |
|---|---|---|
| 0 | **Design doc v1.** Requirements, scale targets, guarantees, non-goals, alternatives considered (Raft-per-partition vs. ISR + controller; pull vs. push consumers; segment format), and the initial "what breaks this". | Module 20 method |
| 1 | **Single-node durable log.** Topics, partitions, segments, sparse index, checksums, retention, recovery; a binary protocol and a Go client with produce/fetch. | P2.2, P1.1 |
| 2 | **Consumers.** Consumer groups, offset storage, fetch with long-poll, per-partition ordering; lag metrics. | P2.7 |
| 3 | **Controller.** Raft-replicated cluster metadata; broker registration and failure detection; partition assignment; leader election per partition with epochs/fencing. | P3.2, P2.6, P3.3 |
| 4 | **Replication.** Per-partition leader/follower replication, ISR management, `acks` semantics, leader failover with no acknowledged-write loss; high-watermark and log truncation on leader change. | P3.1 |
| 5 | **Delivery guarantees.** Idempotent producers (producer id + sequence), dedup on the broker, consumer-side effectively-once via idempotent sinks; documented boundaries of the guarantees. | Module 11, 14 |
| 6 | **Observability & performance.** Full OTel instrumentation; load tests with open-loop generators; throughput and tail-latency reports; batching, zero-copy fetch, GC tuning — each change measured. | Modules 15, 16 |
| 7 | **Chaos & verification.** Broker kills, partitions, disk stalls, clock skew; simulation-tested controller and replication; Jepsen-style ordering/durability checks; runbooks for each failure class. | [P3.6](../18-testing/13-project-simulation-harness.md), Modules [17](../17-reliability/13-project-reliability-pass.md), [18](../18-testing/index.md) |
| 8 | **Security & operations.** mTLS, topic ACLs, certificate rotation; Compose and Kubernetes deployment; rolling upgrade with a wire-format change; capacity model and cost estimate. | Modules 19, 21 |
| 9 | **The application.** An order-processing pipeline: PostgreSQL with a transactional outbox → relay → topics → idempotent consumers building materialized views and sending notifications, with a DLQ and replay. End-to-end traces. | Module 8, 14 |
| 10 | **Retrospective.** Final design doc, ADR index, measured numbers, what would be done differently, and a one-page interview narrative. | Module 23 |

Phases 1–4 are the heart of the system; phases 5–9 are what make it production-grade rather than a demo.

## What is deliberately NOT built

The point is depth on the mechanisms that teach the most, not feature parity with Kafka.

- No transactions across partitions (Kafka's transactional producer). Idempotent producers, yes; cross-partition atomicity, no — it is discussed, its cost is analyzed, and the design leaves room for it.
- No tiered storage, no geo-replication, no quotas beyond simple admission control.
- No schema registry; the application uses protobuf with documented compatibility rules instead.
- No Kafka wire-protocol compatibility. Our own protocol, kept small.
- No stream-processing engine inside the platform; the application layer's consumers are plain Go programs (P3.5 already covers the processing model).

Each exclusion is documented with what it would take to add it and what would have to change.

## Assumptions

- A small cluster (3–5 brokers) in a single region; homogeneous machines; local disks.
- Crash-stop failures with recovery; no Byzantine behavior.
- Clocks are unreliable and are not used for correctness (leases carry explicit safety margins and are documented as such).
- Clients are cooperative but buggy: they retry, they duplicate, they disconnect mid-batch.

## What breaks at larger scale (to be analyzed, not solved)

- Controller metadata size and Raft throughput with 100k partitions.
- Per-partition goroutine and file-descriptor costs; the case for partition multiplexing.
- Rebalancing storms with thousands of consumers.
- Page-cache pollution from lagging consumers reading old segments.
- Cross-datacenter replication latency and the mirror-maker problem.

The final design doc addresses each with the design change it would require. That analysis is a graduation deliverable.

## The interview narrative

By the end you should be able to sustain a 60-minute conversation on this system at the level of: *"why ISR rather than Raft per partition; how the high-watermark prevents a consumer from seeing an unreplicated record; what happens, step by step, when a leader dies mid-batch; why producers need epochs; what we measured when we introduced batching; what broke in chaos testing and what we changed."* That conversation, backed by code and numbers you produced, is the capstone's real output.

## Alternative capstone (if the direction changes)

If the emphasis shifts toward transactional application architecture (payments, booking, ledgers) rather than data infrastructure, an equally serious alternative is a **sharded, transactional key-value database**: Raft-replicated ranges, range splitting, a transactional layer (Percolator-style), secondary indexes, and a SQL-ish front end. It exercises modules 07, 08, 12, 13 harder and 14 less. The choice can be revisited at the end of Stage 4, when the learner's strengths and interests are clearer. The default is the streaming platform.
