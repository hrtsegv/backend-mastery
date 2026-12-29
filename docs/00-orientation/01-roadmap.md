---
title: Roadmap
description: The complete curriculum architecture — seven stages, twenty-three modules, with outcomes, projects, and checkpoints for each.
---

# Roadmap

This is the complete plan for the curriculum. It is the reference for *what exists, in what order, and why*. Each module's landing page carries the detailed chapter plan; this page carries the architecture.

The plan is intentionally large. It will be built **one module at a time**, reviewed, and revised. Chapter lists on module pages are tentative until the module is written.

## Design principles behind the ordering

1. **Foundations before internals, internals before distribution.** You cannot reason about the Go scheduler without OS threads, about a WAL without the page cache and `fsync`, or about Raft without a durable log. Modules are ordered so each one has the vocabulary it needs already in place.
2. **Go tooling early, performance discipline later.** `pprof`, benchmarks, the race detector, and the tracer are introduced with the Go runtime (Stage 2) so every later project can be measured. The *discipline* of performance engineering — methodology, tail latency, load testing — is a Stage 5 module once there are real systems to apply it to.
3. **Distributed systems as a four-module arc.** Foundations (partial failure, time, delivery semantics) → replication and consistency models → consensus and coordination → messaging as the applied module. Messaging is placed *after* consensus deliberately: Kafka's ISR, controller, and consumer-group coordination are consensus problems in disguise.
4. **Observability before performance and reliability.** You cannot diagnose or harden what you cannot see. Stage 5 runs See → Diagnose → Withstand → Verify.
5. **Projects appear when theory makes them meaningful,** and later projects reuse earlier ones (the LSM store becomes the state machine under Raft; the WAL becomes the broker's log; the failure detector feeds service discovery).
6. **Failure first.** Modules open with a concrete failure and derive the mechanism from it.

## Stage overview

```mermaid
flowchart LR
  S1[Stage 1<br/>Foundations<br/>01 · 02 · 03] --> S2[Stage 2<br/>Advanced Go<br/>04 · 05 · 06]
  S2 --> S3[Stage 3<br/>Systems engineering<br/>07 · 08 · 09 · 10]
  S3 --> S4[Stage 4<br/>Distributed systems<br/>11 · 12 · 13 · 14]
  S4 --> S5[Stage 5<br/>Perf & reliability<br/>15 · 16 · 17 · 18]
  S5 --> S6[Stage 6<br/>Large-scale architecture<br/>19 · 20 · 21]
  S6 --> S7[Stage 7<br/>Expert judgment<br/>22 · 23]
```

Sizing below is a rough estimate of focused hours (reading, experiments, projects, checkpoints). Treat it as an **[Approximation]** with wide error bars; the projects dominate.

| Size | Rough hours |
|---|---|
| S | 10–20 |
| M | 20–40 |
| L | 40–70 |
| XL | 70–120 |
| Capstone | 150–300 |

Total: on the order of 900–1300 hours. At 10 focused hours per week that is roughly two years; at 20, roughly one. This is a multi-year program by design.

---

## Stage 1 — Strong backend foundations

Goal: establish the reasoning tools (numbers, estimation, queueing, failure-first thinking) and the two layers every backend service sits on — the operating system and the network — at the depth needed to read a stack trace, a packet capture, or a `strace` log and know what is going on.

### 01 · Engineering Foundations — *S*

How to think, before what to think about. The question framework, latency numbers, estimation, Little's Law, latency distributions, failure-first reasoning, trade-off reasoning, reading large codebases, and how to run an experiment honestly.

By the end you should be able to:
- Estimate QPS, storage, bandwidth, and memory for a described system within an order of magnitude, and state your assumptions.
- Apply Little's Law to relate concurrency, throughput, and latency, and explain why latency explodes near saturation.
- Explain why averages hide problems and what p99/p99.9 actually represent.
- Ask the question framework automatically about any mechanism.
- Write a one-page trade-off analysis (constraints → options → costs → decision).
- Set up and use the lab environment: run a benchmark, capture a profile, capture packets.

Projects: none; five runnable experiments in `projects/labs/01-foundations` (latency ladder, queue simulator, tail-latency generator, benchmark walkthrough, race demo). Checkpoint: six parts — estimation with a twist, an overloaded service, averaged percentiles, a failure-safe upload flow, a caching decision record, and investigation order.

### 02 · Operating Systems for Backend Engineers — *M*

Enough OS to be a very strong backend engineer: processes, threads, scheduling, virtual memory, file descriptors, syscalls, sockets from the kernel side, I/O multiplexing (`epoll`, `io_uring`), the page cache and `fsync`, filesystems, signals, namespaces, cgroups — and, in every chapter, *how this shows up in a Go service in a container*.

By the end you should be able to:
- Explain what a Go service is doing at the syscall level when it serves a request, and observe it with `strace`.
- Explain RSS vs. virtual memory, page faults, and why a container gets OOM-killed even though "the heap is small".
- Explain CFS bandwidth throttling and its interaction with `GOMAXPROCS`.
- Explain `epoll` (level vs. edge triggered) and how Go's netpoller uses it.
- Explain what `fsync` does and does not guarantee, and the path from `write()` to durable bytes.
- Diagnose fd exhaustion, `TIME_WAIT` accumulation, and throttling from `/proc` and standard tools.

Projects: none; twenty-five Linux experiments in `projects/labs/02-operating-systems` (run in WSL2 or the lab container `projects/labs/linux`), every result measured and pasted into the chapters. Checkpoint: six incidents — a container killed with a small heap, a 90 ms latency floor from CPU throttling, descriptor exhaustion behind a passing health check, a full accept queue after deploy, "we call fsync" on an ephemeral volume, and reading a syscall profile.

### 03 · Networking — *L*

The complete path of a request from a Go service to another service and back: DNS, IP, TCP (state machine, flow and congestion control, retransmission), UDP, TLS, HTTP/1.1, HTTP/2, HTTP/3 and QUIC, connection management and pooling, proxies and load balancers, service discovery — and the taxonomy of "connection refused / reset / timed out".

By the end you should be able to:
- Trace, hop by hop, what happens when a Go service makes an HTTP request, including every timeout involved.
- Explain the TCP handshake, teardown, `TIME_WAIT`, RST vs. FIN, and diagnose half-open connections.
- Explain flow control vs. congestion control and reason about bandwidth-delay product and head-of-line blocking.
- Explain HTTP/2 multiplexing, HPACK, and why HTTP/3 exists.
- Configure `net/http` `Transport` and `Server` timeouts correctly and explain what each one protects against.
- Diagnose connection exhaustion, ephemeral-port exhaustion, and connection storms with `ss`, `tcpdump`, and metrics.

Projects: **P1.1** TCP server from `net.Conn`; **P1.2** HTTP/1.1 server on top of it (with a "what `net/http` does that mine does not" write-up as the deliverable); **P1.3** bounded connection pool. Eleven experiments in `projects/labs/03-networking`, several shaping loopback with `tc netem`. Source reading: `net/http` `Transport` connection pooling and `Server` timeouts. Checkpoint: six incidents — p99 pinned at the client timeout, 40 Mbps on a 10 Gbps link, POSTs failing after idle periods, 504s the backend never logged, replicas that receive no traffic, and reading a capture.

---

## Stage 2 — Advanced backend engineering (Go)

Goal: understand the Go runtime well enough to predict its behavior, write concurrent code that is correct under load and shutdown, and build a service that is genuinely production-grade — with measurement tools in hand for everything that follows.

### 04 · Go Runtime — *L*

What the compiler and runtime actually do: memory layout, slices/maps/strings/interfaces internals, escape analysis and stack growth, the garbage collector (tri-color, write barriers, pacing, `GOGC`/`GOMEMLIMIT`), the scheduler (GMP, work stealing, preemption, syscalls, netpoller), channels and `sync` internals, atomics and the memory model, generics implementation, `context` internals — plus the measurement toolkit: benchmarks, `pprof`, `runtime/trace`, race detector, compiler diagnostics.

By the end you should be able to:
- Predict whether a value escapes to the heap and verify with `-gcflags=-m`.
- Read a GC trace and explain what the pacer is doing and how `GOMEMLIMIT` changes it.
- Explain the GMP model, including what happens on a blocking syscall and on network I/O.
- Explain what `Mutex` starvation mode is and when `RWMutex` is slower than `Mutex`.
- State what the Go memory model guarantees for atomics and channels, and identify code that relies on unguaranteed ordering.
- Capture and read CPU, heap, allocation, block, mutex, and goroutine profiles and an execution trace.

Projects: the **Go Runtime Lab** — a series of measured experiments. Source reading: `runtime/proc.go` (`schedule`, `findRunnable`), `runtime/chan.go`, `sync/mutex.go`. Checkpoint: predict-then-diagnose GC and scheduler scenarios.

### 05 · Go Concurrency — *L*

Reasoning about concurrent programs: goroutine lifecycle and ownership, cancellation and deadlines, bounded concurrency, pipelines and fan-in/fan-out, backpressure, synchronization choices, contention, deadlocks/livelocks/starvation, races and the memory model in practice, time in concurrent programs, graceful shutdown, structured concurrency, and testing concurrent code.

By the end you should be able to:
- Answer "who starts it, who stops it, who waits for it" for every goroutine in a program.
- Design bounded, cancellable, backpressured pipelines and explain where pressure accumulates.
- Choose between mutex, channel, and atomic with a justification grounded in the memory model and contention behavior.
- Find deadlocks and goroutine leaks systematically, not by luck.
- Implement graceful shutdown with correct ordering and bounded time.
- Write tests that reliably expose races and ordering bugs.

Projects: **P1.4** worker pool & pipeline; **P1.5** rate limiter (token bucket, sliding window; contention benchmarks). Checkpoint: diagnose several deliberately flawed concurrent implementations.

### 06 · Go Production Engineering — *L*

What separates code that works from software that can safely run in production, in Go: package and API design, error design, configuration, `net/http` and gRPC internals and practice, serialization costs, connection and resource management (`database/sql` internals), client-side resilience (timeouts, retries with budgets, circuit breakers, hedging), an observability baseline (`slog`, metrics, OpenTelemetry), testing in Go (table tests, fakes, integration tests, fuzzing), dependency and supply-chain hygiene, build and release.

By the end you should be able to:
- Structure a Go service so dependency direction, package boundaries, and error boundaries are deliberate.
- Explain how gRPC maps onto HTTP/2 and choose between REST and gRPC on constraints.
- Size and tune `database/sql` and HTTP transport pools from measured numbers.
- Implement retry with backoff, jitter, and budgets, and explain when retries make outages worse.
- Instrument a service with structured logs, RED metrics, and traces as a baseline.
- Design a test suite that gives confidence without mocking frameworks.

Projects: **P2.1** config & feature-flag service (a complete service with a client SDK, versioning, watch semantics). Source reading: `database/sql` pool, `net/http` server timeouts, `grpc-go` transport. Checkpoint: code review of a flawed service.

---

## Stage 3 — Systems engineering

Goal: understand how bytes become durable, how databases execute queries and keep invariants, when caching helps and when it hurts, and how to reason quantitatively about load — the single-node systems knowledge that distributed systems are built from.

### 07 · Storage Engines — *XL*

Storage from first principles: disk and SSD physics, I/O paths, `fsync` and what durability really means, append-only logs and the WAL, hash indexes, B-trees, LSM-trees and SSTables, compaction, Bloom filters, checksums and crash consistency, latches and concurrency inside engines, encoding and compression. Then build one.

By the end you should be able to:
- Explain read, write, and space amplification and place B-trees and LSM-trees on that triangle for a given workload.
- Explain what a torn write is, why checksums exist, and how a WAL recovers after a crash.
- Explain group commit and the trade-off between `fsync` frequency and durability.
- Explain leveled vs. tiered compaction and predict their I/O behavior.
- Implement a crash-safe write-ahead log and a simplified LSM-tree with Bloom filters and compaction.
- Reason about a storage engine's behavior under a described workload with numbers.

Projects: [**P2.2 WAL**](../07-storage-engines/11-project-wal.md), [**P2.3 minikv**](../07-storage-engines/12-project-minikv.md), and [**P2.4 COW B+ tree**](../07-storage-engines/13-project-btree.md) (recommended, optional). Eight runnable labs distinguish real I/O/codec measurements from explicit work and persistence models. Source reading: bbolt v1.4.3's commit path and LevelDB 1.23's skip-list concurrency contract. [Checkpoint](../07-storage-engines/14-checkpoint.md): six incidents covering durability, amplification, deletion/version retention, root/lifetime ordering, backups and byte-format contracts.

### 08 · Databases — *L*

How a relational database actually works, with PostgreSQL as the anchor: the query pipeline, physical layout, indexes in practice, the planner and `EXPLAIN`, MVCC, isolation levels and their anomalies, locking, WAL/checkpoints/recovery, replication and failover, connection pooling, schema and data modeling, partitioning and sharding, operational realities (bloat, vacuum, long transactions). Then NoSQL through access patterns: key-value, document, wide-column, graph — and the PostgreSQL-vs-DynamoDB decision.

By the end you should be able to:
- Walk through what happens internally when a SQL query executes, from parse to page.
- Read `EXPLAIN ANALYZE`, explain why the planner chose a plan, and explain why it was wrong.
- Explain MVCC visibility, why bloat happens, and what vacuum and wraparound are.
- Name the anomaly a given isolation level permits and choose an isolation level from requirements.
- Explain replication lag anomalies and design reads accordingly.
- Explain how a failover loses data or produces two primaries, and what prevents it.
- Size connection pools for a whole fleet, and change a large table without stopping the service.
- Model data for a wide-column or key-value store from access patterns, and justify SQL vs. NoSQL for a case.

Projects: none new (the durable job queue in 14 uses `SELECT ... FOR UPDATE SKIP LOCKED`). Source reading: PostgreSQL MVCC visibility (`HeapTupleSatisfiesMVCC`) or the lock manager; `pgx` pool. Checkpoint: slow query + lock contention + replication lag incident.

### 09 · Caching — *M*

Why caching exists (locality, working sets, hit-ratio economics), cache placement, cache-aside/read-through/write-through/write-back and their consistency implications, invalidation as the fundamental problem, eviction (LRU, LFU, ARC, W-TinyLFU, sampled), failure modes (stampedes, hot keys, thundering herds, negative caching, cache warming, load-bearing caches), distributed caches (Redis and Memcached internals), and when caching makes a system worse.

By the end you should be able to:
- Compute the latency and load impact of a cache from a hit ratio, and the hit ratio from request rate and TTL; explain why the last few percent matter most.
- Explain the race between a database write and a cache set, and prevent it with leases or versions.
- Say for each strategy when a write is finished and what a crash loses.
- Choose an eviction policy from workload shape and explain W-TinyLFU's admission idea.
- Design against stampedes and hot keys (single-flight, probabilistic early expiry, old values, local tiers), and explain why more shards do not help.
- Explain why a system can stay down after a load-bearing cache restarts cold, and design for it.
- Explain what Redis's single command thread, persistence options and failover mean for your data.
- Argue when *not* to cache.

Projects: [**P1.6** in-memory cache](../09-caching/10-project-in-memory-cache.md) (sharded, TTL, eviction, single-flight, memory-bounded); [**P2.5** distributed cache](../09-caching/11-project-distributed-cache.md) (membership changes are completed with 10). Source reading: `singleflight`; otter; Redis eviction sampling. Checkpoint: cache stampede during deploy; hot key incident.

### 10 · Scalability & Load — *M*

Reasoning quantitatively about load: queueing theory for engineers (utilization vs. latency, the knee, variance), capacity planning, bottleneck analysis (USE, Amdahl, Universal Scalability Law), horizontal vs. vertical scaling, partitioning and sharding, consistent and rendezvous hashing, load balancing algorithms, backpressure and flow control, rate limiting and admission control, load shedding, metastable failures and retry storms.

By the end you should be able to:
- Predict how latency changes as utilization goes from 50% to 90%, and how variance and the number of servers change the answer.
- Produce a capacity plan from requirements with headroom and growth, and defend it.
- Find the bottleneck in a described system and explain why adding instances will not help.
- Choose a shard key by the share of its hottest value, and explain the resharding consequences.
- Explain consistent hashing with virtual nodes and bounded loads, know the alternatives, and change a group of nodes under load.
- Design backpressure, distributed rate limits, admission control and load shedding so a system degrades instead of collapsing.
- Calculate the hidden capacity of a system with retries, and bring it back from a metastable failure.

Projects: the [distributed cache](../09-caching/11-project-distributed-cache.md) (**P2.5**) is finished here. Design exercise: a distributed rate limiter at three scales. Checkpoint: capacity planning; "the system will not recover after the outage" (metastability) scenario.

---

## Stage 4 — Distributed systems

Goal: design distributed systems from principles rather than copied patterns — partial failure, time, ordering, replication, consistency models, consensus, coordination, and asynchronous messaging — and build the core mechanisms yourself.

### 11 · Distributed Systems Foundations — *M*

What is different when there is more than one machine: partial failure, failure models, timeouts as the only failure detector, physical and logical time (Lamport, vector clocks, HLC), causality, delivery semantics and the exactly-once myth, retries and idempotency as a distributed protocol, failure detection and membership (heartbeats, phi-accrual, SWIM), partitions and split brain, CAP/PACELC as stated versus as misquoted, designing for partial failure end to end.

By the end you should be able to:
- Give a call its third result, "unknown", and carry it through code, data model and user interface.
- Explain why you cannot distinguish a slow node from a dead one and what that forces on every design.
- Say which uses of a clock are safe across machines, and what hybrid clocks and commit wait add.
- Order events with Lamport and vector clocks and explain what each can and cannot tell you.
- Explain why exactly-once delivery is impossible and what "effectively once" requires.
- Design an idempotent operation and a deduplication window with explicit bounds.
- Design retries, deadlines and keys for a whole chain of services as one protocol.
- Explain phi-accrual failure detection, SWIM and the cost of false positives.
- Explain why heartbeats and majorities of heartbeats produce two leaders, and what votes, terms and fencing change.
- State what CAP actually says and why PACELC is the more useful framing.

Projects: [**P2.6**](../11-distributed-foundations/11-project-service-discovery.md) service discovery with health checking and failure detection. Checkpoint: duplicate side effects; a cluster whose failure detector does the damage; clock-ordering exercise; review of a leader lock.

### 12 · Replication & Consistency — *L*

Why replicate and what it costs; single-leader, multi-leader, leaderless topologies; sync/async/semi-sync; replication-lag anomalies; a precise consistency-model taxonomy (linearizability, sequential, causal, eventual, session guarantees); linearizability in depth and how it is tested; isolation vs. consistency (serializability vs. linearizability vs. strict serializability); quorums, sloppy quorums, hinted handoff, read repair, anti-entropy; conflict resolution (LWW, version vectors, CRDTs); leader election without consensus and why it is not enough; geo-replication; choosing strong vs. eventual.

By the end you should be able to:
- Place a system on the consistency-model map and say what a client can observe.
- Explain why quorum reads and writes alone do not give linearizability.
- Say which confirmed writes a failover can lose, from the way they were confirmed and the servers that it asks.
- Name the four session guarantees and implement them with positions.
- Explain the difference between serializability and linearizability, and what strict serializability adds.
- Check a small history for linearizability by hand and with a checker.
- Explain why a lease-based leader without fencing loses data, with a timeline, and when even a fencing token repeats.
- Choose a merge rule for concurrent changes, and name the rules that no merge can keep.
- Choose a replication strategy from durability, latency, and consistency requirements.

Projects: [**P3.1**](../12-replication-and-consistency/12-project-replicated-kv.md) replicated KV store (asynchronous, one follower, all followers) with a linearizability checker. Source reading: etcd's linearizable read path; a Jepsen analysis. Checkpoint: classify histories; a failover that loses confirmed orders; complaints about a quorum store; review of a replica router.

### 13 · Consensus & Coordination — *XL*

Agreement under failure: why 2PC is not consensus; safety vs. liveness; FLP; Paxos conceptually; Raft in depth (election, log replication, commit index, safety argument, persistence, snapshots, membership changes, read paths, pre-vote, client sessions); running consensus in production (etcd/ZooKeeper/Consul, multi-Raft); distributed transactions (2PC, Percolator, Spanner, Calvin); sagas; distributed locks and leases (fencing, Redlock critique); coordinators and single-writer patterns; exactly-once effects with consensus available.

By the end you should be able to:
- Explain Raft's safety argument and identify which of several proposed "optimizations" break it.
- Explain what must be persisted before responding, and why, in a consensus implementation.
- Explain linearizable reads under Raft (ReadIndex vs. lease reads) and the clock assumption in the latter.
- Explain why a distributed lock needs fencing tokens and design a lock service that provides them.
- Compare 2PC, sagas, and consensus-based transactions on failure behavior.
- Judge from the logs of several servers whether a state is normal or proves an error.
- Design a saga with its six protections, and say which promises it can't keep.
- Decide for a single writer between an overlap and a gap, and bound either.
- Implement Raft and make it pass a deterministic simulation test suite.

Projects: [**P3.2**](../13-consensus-and-coordination/13-project-raft.md) Raft, with a finished simulator; [**P3.3**](../13-consensus-and-coordination/14-project-lock-service.md) distributed lock/lease service on Raft; [**P3.4**](../13-consensus-and-coordination/15-project-scheduler.md) distributed scheduler. Source reading: `etcd/raft` step functions; `hashicorp/raft`. Checkpoint: nine states of a cluster; a lock with two owners; stuck transactions and broken sagas; review of Raft code.

### 14 · Messaging & Event-Driven Systems — *L*

Why asynchronous, and what it costs; queues vs. streams vs. pub/sub; log-based brokers in depth (segments, sparse index, batches, retention, compaction); replication in the broker (ISR, `acks`, high watermark, epochs, confirmed vs. on disk); idempotent producers, transactions and their boundary; consumers (groups, positions, keys, parallel work); rebalancing; retries, dead letters and order; lag, retention and backpressure; the dual-write problem, transactional outbox, CDC and inbox; event sourcing and CQRS; event schema evolution; stream processing (state, windows, watermarks, checkpoints, reprocessing).

By the end you should be able to:
- Explain what Kafka's "exactly-once" actually covers and what the application must still do.
- Say what a broker's confirmation means, and which settings of topic and producer make it true.
- Explain how partitions bound parallelism and ordering, and design keys accordingly.
- Say in order what happens when a consumer dies in the middle of a batch.
- Explain a consumer-group rebalance and why it is an outage in disguise.
- Design retry, DLQ, and ordering handling without losing or reordering messages silently.
- Explain the dual-write problem and implement the outbox pattern correctly.
- Compute results by event time, and prove that crashes don't change them.
- Decide between Kafka, NATS, RabbitMQ, and SQS mental models from constraints.

Projects: **P2.7** durable job queue; **P3.5** event processing system. Source reading: Kafka log segments/index; NATS JetStream; a Go consumer-group implementation. Checkpoint: duplicate and missing payments; rebalancing storm; a dead letter queue that destroys the order.

---

## Stage 5 — Performance and reliability

Goal: see what a system is doing, diagnose where time goes, make it withstand failure, and verify that it does — in that order.

### 15 · Observability — *M*

Observability as a discipline: what questions must be answerable at 3 a.m.; structured logging (schema, sampling, cost, correlation IDs); metrics (types, cardinality, histograms, RED/USE/golden signals, Prometheus model, PromQL essentials); tracing (spans, context propagation, sampling, OpenTelemetry architecture); OpenTelemetry in Go; dashboards and SLO-based alerting; debugging distributed systems with correlated signals and continuous profiling; observability at scale and its cost.

By the end you should be able to:
- Instrument a Go service with OpenTelemetry so a request can be followed across services, goroutines and queues, and test that it can.
- Design a metric set with bounded cardinality and explain what a cardinality explosion costs.
- Choose histogram buckets and explain what a percentile computed from them means.
- Choose between head and tail sampling and calculate with what is left.
- Write burn-rate alerts from an SLO, test them, and explain why symptom-based alerting beats cause-based.
- Debug a distributed failure from logs, metrics, traces and profiles with a systematic search-narrowing method.
- Calculate what observing a system costs, and say which data to give up first.

Projects: [instrumentation pass](../15-observability/11-project-instrumentation-pass.md) over all prior projects from P2.1 on, with a design for P4.1. Checkpoint: slow bookings although every service is fast; five alert rules; a bill.

### 16 · Performance Engineering — *L*

Diagnosis over blind optimization: methodology; load testing done right (open vs. closed models, coordinated omission); tail latency, fan-out math, hedging and its costs; CPU profiling and PGO; allocations, bytes and GC pressure; contention and scheduler latency; CPU cache locality and memory layout; I/O, zero-copy and compression; round trips to databases and services; performance regression testing; a measured catalog of Go optimization patterns.

By the end you should be able to:
- Run a performance investigation as a sequence of measured hypotheses and write it up with before/after numbers, the noise, and what did not work.
- Explain coordinated omission, design a load test that does not suffer from it, and check the load generator itself.
- Explain why p99 at the edge is worse than p99 of any single backend, with the fan-out formula.
- Find and fix allocation hot spots, lock contention, and scheduler latency using the Go toolchain.
- Explain when copying, compression, memory layout or round trips — not the calculation — is the bottleneck, and predict the throughput of a contended row from its round trips.
- Set performance budgets and gate regressions in CI with a known rate of false alarms.

Projects: [performance pass](../16-performance/12-project-performance-pass.md) over five prior projects with written reports. Checkpoint: the p99 incident without a deployment; "optimize this service", judged by the method.

### 17 · Reliability Engineering — *M*

Reliability as a measurable property: what an indicator sees and what it doesn't, error budgets as a decision, SLAs; failure domains, shared fate and circles at startup; timeouts and retries over a whole call graph; bulkheads, circuit breakers and what may be missing; health checks (and how they take down production); cascading failures and starting again from zero; backups that have been restored, repairs without data loss; losing a region; chaos experiments; incidents and blameless postmortems; the operability review.

By the end you should be able to:
- Define SLIs and SLOs for a service, name what they don't see, and write an error-budget policy that doesn't make things worse.
- Find what fails together in a design, and calculate what another copy is worth.
- Calculate the longest wait and the largest number of calls of a call chain, and repair it from the user inwards.
- Design health checks, limits and breakers that do not cause cascading failure, and get a system out of one.
- Prove that a backup can be restored, and choose a strategy for the loss of a region by its costs.
- Run a chaos experiment with a hypothesis, a bounded blast radius and an abort condition.
- Run an incident and write a postmortem that produces real action items.

Projects: [reliability pass](../17-reliability/13-project-reliability-pass.md) over the job queue, the replicated KV store and Raft: promises, limits, experiments with predictions, runbooks, a proven restore. Checkpoint: an incident that doesn't end by itself; a decision about a release with an empty error budget.

### 18 · Testing & Verification — *L*

Testing as buying confidence: which test finds which error at which price, and what the pyramid assumes; hidden inputs and design for testability; real dependencies, what a rollback hides, and fakes that lie; contracts between services; property-based and model-based testing with shortening; fuzzing that gets past the checksum; a scheduler of your own for races in memory and in the database; a power failure at every write; deterministic simulation from one seed; faults, load and fast checks for histories; soak and load tests with a yes or no answer; flaky tests.

By the end you should be able to:
- Choose the test level that gives the most confidence per unit of cost for a given risk, and prove that a test can turn red.
- Keep a fake honest, and check an agreement between two services by schema and by contract.
- Write a model-based property test that finds a real bug in a stateful component, and shorten what it finds.
- Force the order of steps, and let the power fail at every write, twice.
- Build a deterministic simulation harness (simulated network, disk, clock) and run a consensus implementation under it.
- Choose faults and load for a history check, check it for linearizability, and interpret the result.
- Explain why a test is flaky from first principles, find it with the right lever, and fix the cause, not the symptom.

Projects: [**P3.6** deterministic simulation harness](../18-testing/13-project-simulation-harness.md) for Raft, the WAL and `minikv`, with linearizability checks for the replicated KV. Checkpoint: "this test is flaky — why?"; a story from a simulator; a history judged by hand; tests for a described system; a pipeline that takes 40 minutes.

---

## Stage 6 — Large-scale architecture

Goal: design and operate systems at scale under real constraints — including adversarial ones.

### 19 · Security — *M*

Security as reasoning about ways: threat models with a price for each step; sessions, JWT and OAuth/OIDC with PKCE; service identity (mTLS, SPIFFE, renewal); authorization models, row-level security and generated tests for missing checks; secrets, key changes and envelope encryption; cryptography for engineers; ten kinds of injection; SSRF; differences between parsers; replay, abuse and expensive requests; the supply chain; audit logs, alarms and the first hour after a leak.

By the end you should be able to:
- Threat-model a service on one page: what's worth protecting, who starts where, the cheapest ways, and which control takes a step away.
- Check a token so that only the right ones get in, choose between sessions and tokens, and explain each parameter of an OAuth login.
- Design identity and authorization for a multi-service system, and find missing permission checks with generated tests.
- Recognize SSRF, injection, smuggling and replay opportunities in a design or code review, and test the defense by carrying out the attack.
- Change a key without a refused request, explain envelope encryption, and say where a secret still is in memory.
- Pin dependencies by checksum, build an audit log that answers questions, and get the first hour after a leaked key right.

Projects: the [hardening pass](../19-security/14-project-hardening-pass.md) over P2.1, P1.2 and P2.7; its requirements page feeds the API gateway (**P4.2**). Checkpoint: two serious flaws in a design; a code review with ten ways in; the log of a stolen key; four calculations; a promise to a customer.

### 20 · System Design — *XL*

The design method (requirements → scale → constraints → bottlenecks → architecture → alternatives → failure modes → consistency → scalability → observability → operational complexity → justification, then *what breaks this?* and *evolve to 10×/100×*); building blocks with numbers; nineteen case studies in three parts: small data that everybody needs (URL shortener, unique IDs, rate limiter, feature flags, service discovery, lock service), more data than one machine can hold (distributed cache, message log, metrics ingestion, log aggregation, event processing, object storage, search), and systems that act on people and money (notifications, job scheduler, chat, booking, payments, API gateway); a decision catalog with the number at which each decision flips (function or server, a database per request or your own, cache or not, asking again or an open connection, collecting or a copy for each reader, reading through logs or an index, table or queue, one machine or a cluster, buying or running it yourself, one region or two); the design interview, with a program that interrupts you.

By the end you should be able to:
- Run the design method on an unfamiliar problem in 45 minutes, with numbers, and defend the result.
- Identify the bottleneck and the consistency requirement of a system before proposing components.
- Estimate with CPU time per operation whether one machine is enough, and calculate a monthly bill at three sizes.
- Decide how much agreement a problem needs: none, roughly the same number, a copy that's a little old, or exactly one.
- Calculate what the weight of data does to a design: how long a repair takes, what traffic between zones costs, and whether the work belongs to the writer or to the reader.
- Find the point after which nothing can be taken back (a message, a payout, a promised room), and put the checks in front of it.
- Treat "unknown" as a third answer next to yes and no, and design the comparison that ends it.
- Design the way of a change through a system: how it's checked, how far it reaches at first, and how it goes back.
- Give each decision in the catalog the number that flips it, and write that number into the record and the monitoring.
- Attack your own design: name its failure modes, scaling limit, and operational cost.
- Evolve a design across three orders of magnitude of scale.

Projects: none new; designs feed **P4.1**, **P4.2**, and the capstone. Checkpoint: eight statements; two timed designs at three scales (the exam results of a country at 8:00, prices that change on the shelf and at the register); an attack on a finished design; a move that has only one attempt; five calculations.

### 21 · Production Engineering — *M*

Getting changes into production and back out: readiness as questions that a program can ask; deployment strategies against kinds of faults, canaries as arithmetic, and what Kubernetes does of it; compatibility in two releases with an N−1 test; online schema changes under load; configuration and flags as releases of their own; stopping, from the load balancer to the connection pool; what can be taken back, and until when; certificates, passwords and images; the signals of an autoscaler and the bill at ten times the load; where data and backups really are, the reserve for a region, runbooks that can be started twice; repeated work, on-call turns and ownership.

By the end you should be able to:
- Plan a schema change for a large PostgreSQL table without a pause, with a condition and a way back for each step.
- Draw the full timing diagram of a graceful shutdown from load balancer to database pool.
- Calculate how large and how long a canary has to be, and say what it has to be compared with.
- Change a message or a stored format in two releases, and prove with an N−1 test that old and new can work next to each other.
- Say for each moment of a change what can still be taken back.
- Write a production-readiness review that asks for proof, and a runbook that can be started a second time.
- Choose the signal of an autoscaler by what it can't see, and estimate a bill at ten times the load.
- Recognize when a team can no longer free itself from repeated work, and choose what to automate first.

Projects: the [deployment pass](../21-production-engineering/12-project-deployment-pass.md) over P2.1 and P3.1. They get images, a small cluster, a change of format, a schema change on 20 million rows and a canary of their own; then ten bad releases try to get past it. Checkpoint: eight statements; a release that the canary let through; a complete plan for a schema change; ten mistakes in a deployment; four calculations; the wish for a freeze in December.

---

## Stage 7 — Expert-level engineering judgment

Goal: integrate everything into substantial systems and into the habits of judgment that distinguish senior and staff-level engineers.

### 22 · Advanced Projects & Capstone — *Capstone*

The Level 4 projects — **P4.1** [metrics database](../22-advanced-projects/02-project-metrics-database.md), **P4.2** [API gateway](../22-advanced-projects/07-project-api-gateway.md) — and the [Capstone](./05-capstone.md), **P4.3** [`sluice`](../22-advanced-projects/12-project-sluice.md): a distributed, replicated, partitioned event streaming platform with a real application on top, built in phases with design docs, ADRs, runbooks, load and chaos reports, and a retrospective written to be defended in a serious interview.

By the end of its first part (documents and P4.1) you should be able to:
- Keep a project of months in one piece: a thin version first, the riskiest part next, and one page with the numbers that several parts share.
- Write a decision record with numbers and the condition under which you'd change your mind, and find contradictions in a design with a calculator.
- Bring data from memory and log into a block so that no crash loses it and no reader sees a gap.
- Say what a question about a time window means, and which parts of an answer can be calculated separately.
- Decide whether two copies need agreement, and calculate how long a system needs to catch up after an outage.

By the end of its second part (P4.2) you should be able to:
- Say for each failed request whether a service may have seen it, and repeat only what may be repeated.
- Put checks and limits in an order that hits an attacker and not an office, and say who pays when that's no longer possible.
- Replace the configuration of a running program so that each request sees one version, and find out what a change would do to customers who come twice a day.
- Calculate what quiet connections cost, and stop a server without starting a crowd.

By the end of its third part (first half of the capstone) you should be able to:
- Say every promise of a replicated log as an order between two numbers, and name who may move each of them.
- Choose between a majority and a list with numbers, and say who might lead next at any moment.
- Replace a dead or sleeping leader without a clock, and explain why a quick restart needs a new epoch.
- Follow a repetition from the producer to the result, and say at each step who recognizes it and for how long.
- Check the rules of a protocol in a small world completely, and its program in a large one at random, and say what each of them can't see.

By the end of its fourth part (second half of the capstone) you should be able to:
- Follow one request through a program that's waiting, until the parts add up, and improve the part that counts.
- Say which kind of accident can find which kind of error, and take the power away from a program without pulling a plug.
- Make sure that the other side is who it says it is, and restart every machine of a cluster while nobody notices.
- Introduce a new format in two steps, and say until when there's a way back.
- Defend a design for an hour: claim, evidence, and price.

### 23 · Expert Practice — *L*

Engineering judgment: evaluating code and designs (coupling, cohesion, dependency direction, abstraction timing, when *not* to use patterns, technical debt as a model, API stability); code review as a skill with flawed-PR exercises; design review and ADRs; the index of source-code expeditions (Go runtime, `net/http`, `grpc-go`, PostgreSQL, Redis, Kafka, NATS, etcd); grand multi-domain checkpoints; interview synthesis across system design, debugging, concurrency, databases, networking, distributed systems, and performance; the graduation review; a curated reading list for continuing.

By the end you should be able to:
- Review a PR or a design and find what matters, and explain it to its author constructively.
- Write and defend an ADR to engineers and to non-engineers.
- Read an unfamiliar large codebase and produce a written analysis of a subsystem in a bounded time.
- Pass the [graduation assessments](./06-graduation.md).

---

## Traversal notes

- **Default path:** numeric order. It is the path with no forward references.
- **If you need distributed systems sooner:** 01 → 03 (through TCP) → 05 → 07 (through WAL) → 11 → 12 → 13. You will backfill 02, 04, 06, 08, 09, 10 afterwards; expect some forward references to be uncomfortable.
- **If you need interview readiness sooner:** 01 → 10 → 11 → 12 → 20 in read-only mode, then return to build projects. Reading without building produces weak answers; treat this as triage, not a path.
- **Do not skip 01.** It is short and every later module assumes its vocabulary (the question framework, claim tags, Little's Law, the lab).

## How this roadmap changes

The roadmap is revised after each module is written and reviewed. Chapter lists on module pages move from "planned" to "written"; outcomes get sharpened when a module's checkpoint reveals what actually matters; new prerequisites discovered during writing are added to the [Dependency Graph](./02-dependency-graph.md). The [Knowledge Map](./08-knowledge-map.md) tracks the learner's side of the same story.
