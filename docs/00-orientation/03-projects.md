---
title: Projects
description: The catalogue of implementation projects, from deep fundamentals to the capstone, with what each one teaches and what it builds on.
---

# Projects

This curriculum is practical. Reading about a WAL teaches you what a WAL is; building one and crashing it teaches you what durability means. Every project below exists because it teaches something that cannot be learned as well by reading.

Projects are introduced *inside* the module whose theory makes them meaningful, not in a separate "projects" section. This page is the catalogue.

## Ground rules

Every project page in the curriculum answers six questions before any code:

1. **Why are we building this?**
2. **What concepts does it teach?**
3. **What are we deliberately NOT implementing?**
4. **What assumptions are we making?**
5. **What would break at larger scale?**
6. **How could we evolve it?**

Every project also has a **definition of done**, which always includes: tests (including at least one test that injects a failure), a benchmark or measurement that supports a stated claim, instrumentation once module 15 has been reached, and a short write-up in the style of a design note. "It runs" is not done.

Projects are not built to be big. They are built to be *correct at the boundaries* — shutdown, cancellation, crash, partition, overload — because that is where the learning is.

## Code layout

Project code lives in `projects/` in the repository, separated from the curriculum text in `docs/`:

```
projects/
  README.md          conventions (module layout, testing, benchmarking, Go version)
  go.work            Go workspace tying the project modules together (created with the first project)
  tcpserver/         P1.1
  httpserver/        P1.2
  connpool/          P1.3
  ...
```

Each project is its own Go module so that dependencies stay isolated; the workspace makes cross-project reuse (the WAL under `minikv` and under Raft) work without publishing anything. See `projects/README.md`.

## Catalogue

### Level 1 — Deep fundamentals

Small programs that force you to confront what the standard library normally hides.

| ID | Project | Module | Teaches | Builds on |
|---|---|---|---|---|
| P1.1 | [**TCP server**](../03-networking/15-project-tcp-server.md) from `net.Conn` | 03 | Connection lifecycle, framing, read/write deadlines, half-close, RST vs. FIN, backlog, connection limits, observing with `ss`/`tcpdump` | — |
| P1.2 | [**HTTP/1.1 server**](../03-networking/16-project-http-server.md) on top of P1.1 | 03 | Request framing, keep-alive, chunked encoding, pipelining hazards, header limits, why `net/http` makes the choices it makes | P1.1 |
| P1.3 | [**Connection pool**](../03-networking/17-project-connection-pool.md) | 03 | Bounded resources, wait queues and fairness, idle reaping, health checking, leak detection, pool sizing from Little's Law | P1.1 |
| P1.4 | [**Worker pool & pipeline**](../05-go-concurrency/13-project-worker-pool.md) | 05 | Bounded concurrency, cancellation, error propagation, backpressure, ordered vs. unordered results, graceful shutdown | — |
| P1.5 | [**Rate limiter**](../05-go-concurrency/14-project-rate-limiter.md) | 05 | Token bucket, sliding window, leaky bucket; atomics vs. mutex under contention; burst semantics; clock injection for tests | — |
| P1.6 | [**In-memory cache**](../09-caching/10-project-in-memory-cache.md) | 09 | Sharded maps, TTL, LRU and TinyLFU, single-flight, deletion during a load, memory bounding, GC pressure of caches | — |
| Lab | **Go Runtime Lab** (experiments, not a project) | 04 | Escape analysis, GC pacing, scheduler traces, contention profiles — each experiment is a claim plus a measurement | — |

### Level 2 — Backend infrastructure

Components that real infrastructure is made of. From here on, projects persist state and get reused.

| ID | Project | Module | Teaches | Builds on |
|---|---|---|---|---|
| P2.1 | [**Config & feature-flag service**](../06-go-production/15-project-config-service.md) | 06 | A complete production-grade Go service: API and package design, versioned config, watch/long-poll vs. streaming, client SDK with local caching and fallback, staged rollout semantics, instrumentation baseline | P1.4 |
| P2.2 | [**Write-ahead log**](../07-storage-engines/11-project-wal.md) | 07 | Segments, framing, checksums, explicit durability and bounded group commit, conservative tail recovery, checkpoint-driven reclamation | — |
| P2.3 | [**LSM-tree KV store** (`minikv`)](../07-storage-engines/12-project-minikv.md) | 07 | Atomic batches, SSTables, Bloom filters, multi-level compaction, snapshots, range scans, measured amplification, recovery via P2.2 | P2.2 |
| P2.4 | [**COW B+ tree**](../07-storage-engines/13-project-btree.md) (recommended, optional) | 07 | Pages, splits/merges, root publication, reader-safe reuse and matched-workload comparison with minikv | — |
| P2.5 | [**Distributed cache**](../09-caching/11-project-distributed-cache.md) | 09 + 10 | Consistent hashing with virtual nodes, client-side sharding, replication factor, leases, hot-key mitigation, node join/leave and rebalancing | P1.6, P1.3 |
| P2.6 | [**Service discovery & failure detection**](../11-distributed-foundations/11-project-service-discovery.md) | 11 | Registry, heartbeats, phi-accrual failure detection, watch API, client-side load balancing, the false-positive cost | — |
| P2.7 | [**Durable job queue**](../14-messaging/14-project-job-queue.md) | 14 | At-least-once delivery, visibility timeouts, retries with backoff, dead-letter queues, per-key ordering, consumer groups as an extension; one implementation on P2.2, one on PostgreSQL `SKIP LOCKED` | P2.2 |

### Level 3 — Distributed systems

The core mechanisms of distributed systems, built and broken.

| ID | Project | Module | Teaches | Builds on |
|---|---|---|---|---|
| P3.1 | [**Replicated KV store**](../12-replication-and-consistency/12-project-replicated-kv.md) | 12 | Leader/follower log shipping; async → sync → quorum; replication lag; failover and lost writes; a linearizability checker that proves what each mode does and does not guarantee | P2.3, P2.6 |
| P3.2 | [**Raft**](../13-consensus-and-coordination/13-project-raft.md) | 13 | Leader election, log replication, commit index, persistence rules, snapshots, linearizable reads (ReadIndex), pre-vote; passes a deterministic simulation suite | P3.1, P2.2 |
| P3.3 | [**Distributed lock & lease service**](../13-consensus-and-coordination/14-project-lock-service.md) | 13 | Leases, sessions, fencing tokens; a demonstration of the data loss that occurs without fencing | P3.2 |
| P3.4 | [**Distributed scheduler**](../13-consensus-and-coordination/15-project-scheduler.md) | 13 | Leader-elected single writer, lease-bounded execution, at-least-once with idempotent jobs, partitioned assignment, cron semantics under failure | P3.2, P3.3 |
| P3.5 | [**Event processing system**](../14-messaging/15-project-event-processing.md) | 14 | Partitioned consumers, checkpointing, idempotent sinks, windowed aggregation, rebalancing, reprocessing | P2.7 |
| P3.6 | [**Deterministic simulation harness**](../18-testing/13-project-simulation-harness.md) | 18 | Simulated network, disk, and clock from one plan; Raft, WAL and `minikv` running in it together; ten planted errors that it has to find; finds shortened and kept as regression tests | P3.2, P2.2, P2.3, P3.1 |

### Level 4 — Production-grade systems

Multi-component systems built to be operated, not just to run.

| ID | Project | Module | Teaches | Builds on |
|---|---|---|---|---|
| P4.1 | **[Metrics database](../22-advanced-projects/02-project-metrics-database.md)** (ingestion and queries) | 22 | High-write-rate ingestion, batching, time-series compression, retention, query engine basics, cardinality handling, and operating it with its own metrics | P2.2, P2.3 |
| P4.2 | **[API gateway](../22-advanced-projects/07-project-api-gateway.md)** | 22 (with 19) | Routing, authn/authz, distributed rate limiting, circuit breaking, retry budgets, connection management at scale, observability, hardening | P1.2, P1.5 |
| P4.3 | **[Capstone: sluice](../22-advanced-projects/12-project-sluice.md)** (distributed event streaming platform) | 22 | Everything. The proposal is in [Capstone](./05-capstone.md). | P2.2, P2.5, P3.2, P3.5, P4.1, P4.2 |

### Cross-cutting passes

Some modules do not introduce a new project; they revisit existing ones with a new lens. These passes are as important as the projects themselves — they are how a component becomes production-grade.

| Pass | Module | Applied to |
|---|---|---|
| [**Instrumentation pass**](../15-observability/11-project-instrumentation-pass.md) — logs, metrics, traces via OpenTelemetry | 15 | Every project from P2.1 onward |
| [**Performance pass**](../16-performance/12-project-performance-pass.md) — predict, profile, change one thing, measure; written report | 16 | P1.3, P1.6, P2.3, P2.7, P3.1 |
| [**Reliability pass**](../17-reliability/13-project-reliability-pass.md) — promises, limits, experiments with predictions, runbooks, a proven restore | 17 | P2.7, P3.1, P3.2 |
| [**Hardening pass**](../19-security/14-project-hardening-pass.md) — a threat model, every attack tried against your own code, and a page of requirements for the gateway | 19 | P2.1, P1.2, P2.7 |
| [**Deployment pass**](../21-production-engineering/12-project-deployment-pass.md) — images, a small cluster, a change of format, a schema change under load, a canary of your own against ten bad releases | 21 | P2.1, P3.1 |

## How projects are sized

A Level 1 project is a few hundred lines and a few evenings. A Level 2 project is one to two thousand lines and a few weeks of evenings. Level 3 projects are larger and their difficulty is in correctness, not volume: Raft is not long, but making it pass a simulation suite is. The capstone is a multi-month effort by design.

Do not gold-plate. The extensions section of each project page lists what to do if you want to go further; the definition of done is the goal.
