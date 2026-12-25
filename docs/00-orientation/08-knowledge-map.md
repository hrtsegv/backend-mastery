---
title: Knowledge Map
description: A living record of what has been learned, what is in progress, what depends on what, which projects are done, which skills are demonstrated, and where the weak spots are.
---

# Knowledge Map

This document evolves with the curriculum. It is updated at the end of every module, every project, and every checkpoint. It is the learner's side of the [Roadmap](./01-roadmap.md): the roadmap says what is taught; this says what has been *learned*.

**Last updated:** 2026-09-18 (structure: Modules 01–03 concept lists expanded; learner status untouched).

## Legend

| Mark | Meaning |
|---|---|
| ⚪ | **Baseline** — assumed known from professional experience; established quickly, not taught from scratch |
| ⬜ | **Not started** |
| 🟡 | **In progress** — module being studied or project being built |
| 🟢 | **Learned** — module checkpoint attempted and reviewed; can explain and apply |
| 🔴 | **Weak** — a checkpoint, project, or predict-first exercise exposed a gap; needs revisiting |
| ⭐ | **Demonstrated** — used in a project or assessment with evidence in the repository |

## Milestones

| Milestone | Status | Evidence |
|---|---|---|
| M0 Foundation established | 🟢 | Repository, site, `AGENTS.md`, roadmap (this iteration) |
| M1 Trace a request through kernel and network | ⬜ | |
| M2 Predict the Go runtime; correct concurrent code | ⬜ | |
| M3 Durability and query execution understood | ⬜ | |
| M4 Replicated, consensus-backed service built | ⬜ | |
| M5 See, diagnose, harden, verify | ⬜ | |
| M6 Design and operate at scale | ⬜ | |
| M7 Graduation | ⬜ | |

## Assumed baseline

From professional experience (several years of production Go), these are treated as known and are *not* taught from scratch. Each is revisited at depth where it matters; if a predict-first exercise shows the baseline is shakier than assumed, it moves to 🔴 here.

⚪ HTTP, REST, JSON · ⚪ SQL and relational modeling basics · ⚪ CRUD service structure · ⚪ authn/authz basics · ⚪ microservices in practice · ⚪ Docker · ⚪ basic Kubernetes · ⚪ gRPC usage · ⚪ message queues in practice · ⚪ caching in practice (Redis) · ⚪ NoSQL usage · ⚪ goroutines/channels basics · ⚪ TCP/IP basics · ⚪ Linux basics · ⚪ Git · ⚪ CI/CD basics · ⚪ writing and debugging production Go services · ⚪ API design in practice · ⚪ code review practice

## Modules and concepts

Concept lists are the *key* concepts per module, not exhaustive ones; they are expanded when the module is written.

### Stage 1

**01 Engineering Foundations** — ⬜ *(written; see the [module page](../01-engineering-foundations/index.md))*
⬜ the ten questions · ⬜ claim tags · ⬜ the latency ladder (measured) · ⬜ latency vs. bandwidth, TLB effects · ⬜ estimation method and constants · ⬜ peak factors, error propagation, dominant assumption · ⬜ Little's Law · ⬜ utilization and the 1/(1−ρ) curve · ⬜ variance and multi-server effects · ⬜ open vs. closed systems · ⬜ saturation and metastability (intro) · ⬜ percentiles and why the mean lies · ⬜ fan-out amplification (1−0.99ᴺ) · ⬜ why percentiles cannot be averaged · ⬜ sources of tail latency · ⬜ the timeout ambiguity · ⬜ idempotency before locks · ⬜ leases and fencing tokens (intro) · ⬜ the failure table · ⬜ constraints → options → costs → decision · ⬜ decision records and revisit triggers · ⬜ cargo-cult taxonomy · ⬜ the code-reading method · ⬜ `sync.Once` and `singleflight` internals · ⬜ experiment hygiene and `benchstat` · ⬜ lab setup

**02 Operating Systems** — ⬜ *(written; see the [module page](../02-operating-systems/index.md))*
⬜ tasks, threads, thread groups · ⬜ weight-based scheduling (CFS/EEVDF), nice → weight · ⬜ context-switch cost (direct, indirect, cross-CPU, VM) · ⬜ voluntary vs. involuntary switches · ⬜ blocking syscalls pin threads; `sysmon` retakes the P; the 10,000-thread limit · ⬜ pages, faults, TLB, huge pages · ⬜ reserve vs. touch vs. release; what RSS is made of · ⬜ heap goal (`GOGC`), `GOMEMLIMIT` and the GC CPU cost · ⬜ overcommit and the OOM killer · ⬜ descriptor → description → inode; `dup` and shared offsets · ⬜ `RLIMIT_NOFILE`, `EMFILE`, `CLOSE_WAIT`, finalizer intermittency · ⬜ the syscall boundary, KPTI, vDSO · ⬜ `entersyscall`/`exitsyscall`, `RawSyscall` · ⬜ reading `strace -c` of a Go server · ⬜ batching, `sendfile`/`splice`, `io_uring` (concept) · ⬜ SYN queue vs. accept queue, backlog overflow, SYN retries · ⬜ socket memory and autotuning · ⬜ `TIME_WAIT`, ephemeral ports, `tcp_tw_reuse` · ⬜ options Go sets (`TCP_NODELAY`, keep-alive, `SO_REUSEADDR`) · ⬜ select/poll/epoll; level vs. edge · ⬜ the netpoller: `EPOLLET` registration, drain to `EAGAIN`, `eventfd` wake-ups · ⬜ readiness vs. completion; files block threads · ⬜ page cache hits/misses, readahead, dirty pages, writeback throttling · ⬜ the four buffers; `fsync`/`fdatasync`/`O_DIRECT`/`O_SYNC` · ⬜ directory fsync; `fsync` errors; tmpfs · ⬜ inodes, names, links; unlink-while-open · ⬜ atomic `rename`; torn writes; `O_APPEND`, `O_EXCL` · ⬜ journals and crash consistency · ⬜ ext4, xfs, tmpfs, overlayfs copy-up, 9p · ⬜ signal dispositions; the Go runtime's contract · ⬜ graceful shutdown within the grace period · ⬜ the shell-wrapper trap; exec form · ⬜ PID 1: signal rule, exit code 2, zombie reaping · ⬜ `SIGPIPE` on sockets vs. stdout; `SIGURG` preemption · ⬜ namespaces, capabilities, seccomp · ⬜ `cpu.weight` vs. `cpu.max`; throttling arithmetic · ⬜ `GOMAXPROCS` from the quota (Go 1.25+) · ⬜ `memory.max`, anon vs. file, swap, the kill · ⬜ `pids.max` aborting the runtime · ⬜ Kubernetes requests/limits mapping · ⬜ USE per resource; PSI · ⬜ `vmstat`, `top`, `iostat`, `ss`, `pidstat`, `/proc` files, `wchan` · ⬜ `perf`, eBPF, the 60-second checklist

**03 Networking** — ⬜ *(written; see the [module page](../03-networking/index.md))*
⬜ the full request path and every timeout on it · ⬜ aggregate vs. per-stage timeouts · ⬜ IP's non-guarantees; routing; blackholes · ⬜ MTU, PMTUD black holes, overlay MTUs · ⬜ NAT: idle-mapping expiry, source rewriting, connection limits · ⬜ TCP handshake and SYN options (MSS, SACK, wscale, TS) · ⬜ the state machine; the four endings · ⬜ `CLOSE_WAIT` (our bug) vs. `TIME_WAIT` (the closer's cost) · ⬜ RST vs. FIN; half-open; why a successful write proves nothing · ⬜ keep-alive (Go's 15 s vs. the kernel's 2 h) · ⬜ rwnd/cwnd and `min(window)/RTT` · ⬜ bandwidth-delay product; window scaling; autotuning · ⬜ slow start, congestion avoidance, CUBIC vs. BBR · ⬜ loss collapse at high RTT (`1/(RTT·√loss)`) · ⬜ fast retransmit, SACK, RTO tail spikes · ⬜ Nagle + delayed ACK · ⬜ head-of-line blocking (TCP level) · ⬜ what UDP omits; when it is right · ⬜ QUIC: user-space transport, independent streams, integrated handshake, migration · ⬜ DNS resolution path, TTLs, negative caching · ⬜ Go does not cache lookups; resolver selection (`GODEBUG=netdns`) · ⬜ DNS as service discovery; `ndots` and search domains · ⬜ TLS handshake cost in RTT and CPU; 1.2 vs 1.3 · ⬜ resumption saves CPU not an RTT; 0-RTT and replay · ⬜ certificate verification: chain, expiry, hostname, intermediates · ⬜ `InsecureSkipVerify` removes authentication · ⬜ ALPN; mTLS and rotation · ⬜ HTTP/1.1 framing: Content-Length, chunked, close-delimited · ⬜ keep-alive; why pipelining died · ⬜ `net/http` Server timeouts (none by default) and `MaxHeaderBytes` · ⬜ `Transport` pool defaults (`MaxIdleConnsPerHost=2`, `IdleConnTimeout=90s`) · ⬜ HTTP/2 streams, multiplexing, HPACK, flow control · ⬜ server push (deprecated); gRPC as HTTP/2 · ⬜ HTTP/2 moves HOL blocking to TCP; HTTP/3 removes it · ⬜ HTTP/3: edge vs. internal decision · ⬜ pool sizing by Little's Law · ⬜ the idle-timeout mismatch: silent churn and the POST race · ⬜ retryability of reused connections · ⬜ connection storms; warming; jitter · ⬜ connection reuse rate as the key metric · ⬜ L4 vs. L7; only L7 can retry · ⬜ the gRPC/L4 balancing problem · ⬜ the timeout stack and orphaned work; deadline propagation · ⬜ health checks, readiness, draining order · ⬜ `X-Forwarded-For`/PROXY protocol; TLS termination; proxy buffering · ⬜ discovery: DNS vs. registry vs. sidecar · ⬜ client- vs. server-side balancing · ⬜ the propagation window (connection lifetime dominates) · ⬜ discovery as a failure detector · ⬜ the refused/reset/dial-timeout/post-connect-timeout taxonomy and retry safety · ⬜ tool order; reading a capture; what to export

### Stage 2

**04 Go Runtime** — ⬜ *(written; see the [module page](../04-go-runtime/index.md))*
⬜ compiler pipeline; SSA; what `-gcflags=-m`/`-S` tell you · ⬜ the inlining budget (~80) and what inlining unlocks · ⬜ devirtualization: cost depends on what the compiler can prove · ⬜ struct alignment and padding; reordering to shrink · ⬜ slice/string/interface headers; `append` growth; aliasing bugs · ⬜ maps (Swiss tables, Go 1.24+) · ⬜ cache lines and false sharing; padding to 64 bytes · ⬜ escape analysis rules and their surprises; “does not escape” ≠ “on the stack” · ⬜ contiguous stacks: doubling, copying, pointer adjustment, shrinking · ⬜ the real cost of a goroutine · ⬜ tri-colour concurrent marking; the write barrier and why stacks need one · ⬜ the pacer; allocation **rate** vs live heap as the driver of GC frequency · ⬜ `GOGC` vs `GOMEMLIMIT`: what each trades, and why a container needs the second · ⬜ mark assist: the thing that makes a *request* slow · ⬜ reading a `gctrace` line · ⬜ G, M, P and why P exists · ⬜ 256-entry local run queues, `runnext`, the global queue and the 1-in-61 rule · ⬜ work stealing; spinning threads · ⬜ cooperative vs asynchronous preemption (`SIGURG` after 10 ms) · ⬜ the syscall hand-off (`sysmon`/`retake`) vs netpoller vs timers · ⬜ `GOMAXPROCS` from cgroup quota; oversubscription and scheduler latency · ⬜ reading `schedtrace` and an execution trace · ⬜ `hchan`: a lock, a ring buffer, two wait queues · ⬜ the three paths of a send; the direct stack-to-stack hand-off · ⬜ buffers absorb jitter, not load; backpressure vs memory growth · ⬜ `select`: shuffled poll order (random by specification), address-sorted lock order · ⬜ closed and nil channel semantics, and the idioms that follow · ⬜ `Mutex` as a CAS plus a semaphore; bounded spinning · ⬜ barging and the 1 ms starvation threshold: throughput vs tail latency · ⬜ `RWMutex`: readers write too, so short critical sections gain nothing · ⬜ `sync.Pool`: per-P caches, the victim cache, the two-GC lifetime · ⬜ `Once`, `WaitGroup` (and `WaitGroup.Go`), `Cond`, `sync.Map`'s two use cases · ⬜ sharding beats picking a better lock · ⬜ what the memory model guarantees for a racy read; where tearing starts · ⬜ happens-before edges: mutexes, channels (including k/k+C and `close`), `Once`, atomics · ⬜ Go's atomics are sequentially consistent, by design · ⬜ the `atomic.Pointer` swap; replace, never mutate · ⬜ the race detector: no false positives, many false negatives, 8–27× · ⬜ boxing: when it allocates and when it does not · ⬜ interface dispatch cost isolated from memory layout · ⬜ generics: GC-shape stenciling and the dictionary; where they are free and where they are not · ⬜ reflection's cost and the code-generation alternative · ⬜ `unsafe`: the legal patterns, and never storing a `uintptr` · ⬜ `context`'s four implementations; what deriving costs · ⬜ `Value` as a linear walk; `cancel()` as a synchronous O(children) walk · ⬜ the wrapping rule that decides whether a goroutine leaks · ⬜ `b.Loop`, `benchstat`, the noise floor, and benchmarks that lie · ⬜ every profile type and the question each answers; CPU vs trace · ⬜ `GODEBUG` knobs and `runtime/metrics`

**05 Go Concurrency** — ⬜ *(written; see the [module page](../05-go-concurrency/index.md))*
⬜ the four ownership questions: who starts, stops, waits, and what it holds · ⬜ `go` returns no handle; leaks are the default outcome · ⬜ the eight leak shapes and the buffered-result fix · ⬜ a blocked goroutine is a GC root: what a leak retains · ⬜ finding leaks: counts, the grouped goroutine profile, the Go 1.26 leak profile and its blind spots · ⬜ cancellation reaches only operations that select on it; which blocking operations never return · ⬜ making deaf operations listen: timers, semaphores, `AfterFunc` deadlines · ⬜ cancel stops waiting, not work; cleanup with `WithoutCancel` plus a timeout · ⬜ choosing a CPU-loop check interval from a latency budget · ⬜ throughput = min(W, C) / S; unbounded moves the queue into the heap · ⬜ backpressure and where the queue lives; wait, reject, or wait with a deadline · ⬜ semaphores, worker pools, `errgroup.SetLimit`/`TryGo`, weighted semaphores; bounds multiply across layers · ⬜ per-stage hand-off cost and batching · ⬜ the stage template: close on every path, cancellable sends, first-error cancellation · ⬜ backpressure through a pipeline and measuring it with `len`/`cap` · ⬜ ordered fan-out: memory or throughput, in proportion to tail latency; partition by key · ⬜ confine, make immutable, transfer, then synchronize · ⬜ monitor vs owner goroutine vs copy-on-write vs confinement, and when each wins · ⬜ never hold a lock across a wait; splitting critical sections safely · ⬜ the thundering herd and `singleflight` with a detached context · ⬜ sharding a lock; hot keys · ⬜ reading lock-scope problems in the mutex and block profiles · ⬜ the four deadlock conditions; lock ordering by a stable key · ⬜ recursive `RLock` and why `RWMutex` does not starve writers · ⬜ when the runtime's deadlock detector fires, and why never in a service (timers, netpoller, cgo) · ⬜ livelock as synchronized retry; jitter · ⬜ the four nets: runtime, vet, race detector, and nothing · ⬜ concurrent map access, shared appends, double-checked locking, check-then-act · ⬜ loop-variable semantics selected by `go.mod` · ⬜ tickers drop ticks; the Go 1.23 timer change and `asynctimerchan` · ⬜ wall vs monotonic clock; `Equal` vs `==` · ⬜ what `http.Server.Shutdown` does and omits · ⬜ reverse-dependency shutdown order and per-phase budgets; ending long-lived connections · ⬜ structured concurrency's four guarantees; `errgroup` internals · ⬜ panics are not propagated across goroutines; choosing a panic policy per boundary · ⬜ a structured `main`: components as `Run(ctx) error` in one group · ⬜ why sleep-based tests flake; `synctest.Wait` · ⬜ test seams that force interleavings · ⬜ leak checks by stack, not count; `-race` stress with `-count`, `-cpu`, `-shuffle`

**06 Go Production Engineering** — ⬜ *(written; see the [module page](../06-go-production/index.md))*
⬜ production quality as bounded waits, attributable outcomes and decided partial-failure behaviour · ⬜ the twelve requirements and the chapter that owns each · ⬜ in-flight work set by the slowest dependency unless bounded (Little's Law both ways) · ⬜ a deadline is itself a concurrency bound · ⬜ work that outlives its caller; context on every outbound call · ⬜ the failure path being cheaper than the success path, and the p50 that improves during an outage · ⬜ an abandoned request costs one connection · ⬜ a package as a dependency boundary; dependencies point inward · ⬜ interfaces declared at the consumer; the six-line fake · ⬜ test link sets and cold build time as the measurable cost of layout · ⬜ the three fixes for an import cycle; why `common`/`util` is not one · ⬜ `internal/` as the only compiler-enforced boundary; `pkg/` as a historical artifact · ⬜ feature-first, layer-inside, checked in CI · ⬜ construction shapes all cost one allocation; choose for change not speed · ⬜ required args positional, optional as options or fields · ⬜ usable zero values; resolve zero at use; zero never means invalid · ⬜ accept interfaces, return concrete types; an exported interface as the most expensive promise · ⬜ where a type parameter pays · ⬜ which API changes break a caller, and the field reorder that silently swaps values · ⬜ v2 as a different import path · ⬜ wrapping costs ~160 ns and ~100 B per layer, charged at creation · ⬜ `errors.Is` is free; inspection is not the expensive half · ⬜ `%w` vs `%v`: identical message, opposite behaviour, no tool catches it · ⬜ sentinel vs typed vs opaque; `Unwrap` as a promise · ⬜ handle once at a boundary; log the chain, return the class · ⬜ an eight-class service taxonomy mapped to HTTP and gRPC; retryability as the caller's contract · ⬜ alert on the `Internal` ratio · ⬜ configuration as input; zero means absent · ⬜ validate every field and cross-field relation before the listener opens; `errors.Join` · ⬜ which output paths leak a secret through which redaction method; the unexported field · ⬜ reload as a validated `atomic.Pointer` swap; `Load()` once per request · ⬜ startup-only vs reloadable fields · ⬜ the four `net/http` server timeouts and the one failure each covers · ⬜ a server timeout bounds the connection, not the work, and tells the handler nothing · ⬜ `WriteTimeout` only bites when writes block; socket buffers hide it · ⬜ `MaxBytesReader` per route; a body read error is a failed request · ⬜ Go 1.22+ routing precedence; ambiguity rejected at registration · ⬜ middleware ordering invariants; forwarding `Flusher`/`Hijacker` · ⬜ `httptest.NewRecorder` vs `NewServer` and what the recorder cannot see · ⬜ protobuf on the wire: tags, varints, omitted zero values, field numbers as identity · ⬜ a gRPC call as an HTTP/2 POST with the status in trailers · ⬜ the deadline as a header, and a server that cannot tell cancellation from expiry · ⬜ streams as a decision about shape, and what they pin · ⬜ keepalive agreement, message size limits, L4 balancing of a multiplexed connection · ⬜ grpc-go does not recover panics · ⬜ decode is where formats differ; encode is close · ⬜ how you call the encoder outweighs which encoder · ⬜ streaming as a memory decision; `RawMessage`; `map[string]any`'s cost · ⬜ `encoding/json`'s two implementations and the jsonv2 engine · ⬜ `MaxOpenConns` = throughput × latency; the pool as the concurrency limit · ⬜ `instances × MaxOpenConns` against the database's limit · ⬜ `MaxIdleConns`'s default churning silently · ⬜ `ConnMaxLifetime` as failover survival, priced in dials, jittered · ⬜ an unclosed `Rows` leaks until its context ends; no finalizer · ⬜ a transaction holds a connection; the `querier` interface that forbids the deadlock · ⬜ `db.Stats()` signatures, and what distinguishes a small pool from a leak · ⬜ judging a policy on caller success, tail latency, dependency load and recovery · ⬜ retries cost the tail; a budget bounds fleet-wide amplification and improves it · ⬜ a breaker as load shedding, and when it is worse than nothing · ⬜ hedging above the tail, never near the median · ⬜ the timeout ambiguity and idempotency keys written with the effect · ⬜ the order: timeouts, classification, budget, retries, then breakers and hedging · ⬜ the whole instrumentation baseline at ~1.9% of a core · ⬜ a disabled log line is free; its arguments are not · ⬜ an unsampled span is not free; sampling is about export · ⬜ cardinality as memory that never shrinks; bounded labels, route templates · ⬜ RED split by outcome; cancellations as their own outcome · ⬜ coverage measures execution, not verification · ⬜ fuzzing finds shape, not scalars; boundary sweeps find scalars · ⬜ tables are thorough only in the dimension enumerated · ⬜ fakes over mocks; state assertions survive refactors · ⬜ golden files as specification; the `-update` hazard · ⬜ integration tests with `Short`, one container per package, transaction isolation · ⬜ MVS as the maximum of the minimums; reproducible without a lock file · ⬜ `go.sum` verifies and fails the build; the checksum transparency log · ⬜ build list vs compiled set; `go mod why -m` · ⬜ `govulncheck` as call-graph analysis, surprising in both directions · ⬜ `-trimpath` plus a pinned toolchain as reproducibility · ⬜ `-s -w` costs your symbols · ⬜ `CGO_ENABLED` deciding static vs dynamic, cross-compilation and DNS · ⬜ `go version -m`, VCS stamps and `vcs.modified` · ⬜ base images at 22×; what `scratch` actually costs

### Stage 3

**07 Storage Engines** — ⬜ *(written; see the [module page](../07-storage-engines/index.md))*
⬜ queue-depth/IOPS/bandwidth budgets and units · ⬜ request size and parallelism on one drive · ⬜ reclamation cost as 1/(1−u) · ⬜ NAND pages, erase blocks, FTL and device amplification · ⬜ cached versus device evidence · ⬜ content/name/root persistence dependencies · ⬜ process crash versus power loss and device loss · ⬜ sync errors and unknown outcomes; why a failed sync is not retryable · ⬜ drives that lie, and plausibility checks · ⬜ the `mmap` trade-off · ⬜ direct/asynchronous I/O without implied durability · ⬜ bounded framing, checksum coverage and sequence identity · ⬜ active-tail versus sealed-history recovery · ⬜ limits of detecting missing acknowledged tails · ⬜ group commit, batches that size themselves, byte-bounded admission and cancellation ownership · ⬜ segment rotation and checkpoint-driven reclamation · ⬜ hash-directory cardinality and restart cost · ⬜ sparse fences, ranges and persisted comparators · ⬜ slotted pages, fanout, byte-based splits/merges · ⬜ distinct pages per commit as the price of an update · ⬜ torn pages: full-page images, doublewrite, copy-on-write · ⬜ COW roots versus in-place/WAL pages · ⬜ root generations versus batch sequences · ⬜ metadata fallback versus corrupt selected-root dependencies · ⬜ PostgreSQL/InnoDB physical index distinctions · ⬜ memtable freeze and manifest publication · ⬜ SSTable blocks/index/footer validation · ⬜ Bloom sizing, stable hashes and tombstone keys · ⬜ L0 overlap, leveled/tiered maintenance and debt bounds · ⬜ tombstone coverage and snapshot retention · ⬜ explicit read/write/space amplification denominators · ⬜ the B-tree/LSM crossover in record size · ⬜ full ingest-and-drain comparison · ⬜ corruption detection versus salvage · ⬜ committed file membership, orphan cleanup and recovery idempotence · ⬜ self-contained checkpoints, backup dependencies and restore tests · ⬜ COW checkpoint metadata and bounded mutable-file copies · ⬜ independent history oracles and crash cuts · ⬜ latches versus logical isolation · ⬜ buffer pool: pins, latches, WAL before eviction, scan resistance · ⬜ coherent view selection/pinning and safe reuse · ⬜ oldest-snapshot/pinned-byte capacity leaks · ⬜ varints and ordering · ⬜ prefix restarts and metadata overhead · ⬜ block compression, bounded decode and row/column access

**08 Databases** — ⬜ *(written; see the [module page](../08-databases/index.md))*
⬜ the query path and the cost of each step · ⬜ round trips and commits dominate small queries; N+1, pipelining, set-based writes · ⬜ prepared statements belong to a connection · ⬜ pages, line pointers, alignment, 28 bytes per row · ⬜ an update writes a new version; HOT and fillfactor · ⬜ TOAST and the price of `SELECT *` · ⬜ equality columns first, then sort or range · ⬜ entries and pages read per row returned · ⬜ partial, covering and expression indexes; GIN, GiST, BRIN · ⬜ index-only scans depend on the visibility map · ⬜ write cost of each index · ⬜ the cost formula by hand; statistics · ⬜ nested loop, hash and merge join · ⬜ finding the first wrong estimate in `EXPLAIN ANALYZE` · ⬜ generic plans and the sixth execution · ⬜ related columns; the `LIMIT` trap · ⬜ snapshots and the visibility rule; hint bits · ⬜ `VACUUM`, bloat and the horizon · ⬜ what holds the horizon · ⬜ freezing and wraparound · ⬜ anomalies per isolation level; lost update and write skew · ⬜ serializable snapshot isolation; why scans cause conflicts · ⬜ retry loops, and errors that arrive at `COMMIT` · ⬜ choosing protection from the rule · ⬜ the lock queue behind a waiting `ALTER TABLE`; `lock_timeout` · ⬜ row lock strengths; deadlocks and lock order · ⬜ `SKIP LOCKED` queues, leases and idempotent jobs · ⬜ advisory locks and their limits · ⬜ group commit; full pages after a checkpoint · ⬜ what `synchronous_commit`, `fsync` and `full_page_writes` put at risk · ⬜ the unknown outcome of a broken commit · ⬜ point-in-time recovery; RPO and RTO · ⬜ stale reads; routing and waiting for an LSN · ⬜ synchronous replication: latency and availability · ⬜ lost writes versus split brain; agreement and fencing · ⬜ replay conflicts; slots that fill the disk · ⬜ logical replication and what it leaves out · ⬜ a connection as a process; the throughput curve · ⬜ pool sizing over all instances · ⬜ what transaction pooling breaks · ⬜ rules and access patterns before tables · ⬜ ordered versus random keys · ⬜ constraints that hold under concurrency; exclusion constraints · ⬜ JSONB write cost · ⬜ partitioning versus sharding; pruning and planning time · ⬜ shard keys and skewed tenants · ⬜ fixed slots versus `hash mod N` · ⬜ scatter-gather tail latency · ⬜ total time in `pg_stat_statements`; wait events · ⬜ alerts that come before an outage · ⬜ schema changes: which lock and for how long · ⬜ `NOT VALID`, `CONCURRENTLY`, expand and contract, backfills · ⬜ partition keys, one table per question, single-table design · ⬜ W + R > N and what it does not promise · ⬜ last-write-wins and clocks · ⬜ tombstones · ⬜ PostgreSQL versus DynamoDB by constraints

**09 Caching** — ⬜
⬜ locality and working sets · ⬜ hit-ratio economics · ⬜ placement tiers · ⬜ cache-aside / read-through / write-through / write-back · ⬜ invalidation and the write/set race · ⬜ eviction: LRU, LFU, ARC, W-TinyLFU · ⬜ stampedes and single-flight · ⬜ hot keys · ⬜ negative caching, warming · ⬜ load-bearing caches · ⬜ Redis and Memcached internals · ⬜ when not to cache

**10 Scalability & Load** — ⬜
⬜ queueing theory, the knee · ⬜ capacity planning · ⬜ USE, Amdahl, USL · ⬜ horizontal vs. vertical · ⬜ partitioning and shard keys · ⬜ consistent and rendezvous hashing · ⬜ load balancing algorithms · ⬜ backpressure and flow control · ⬜ rate limiting and admission control · ⬜ load shedding · ⬜ metastable failures and retry storms

### Stage 4

**11 Distributed Foundations** — ⬜
⬜ partial failure and the fallacies · ⬜ failure models · ⬜ timeouts as failure detectors, FLP intuition · ⬜ physical clocks, drift, monotonic time · ⬜ Lamport clocks, vector clocks, HLC · ⬜ causality · ⬜ delivery semantics, exactly-once myth · ⬜ idempotency and dedup windows · ⬜ retries as a protocol · ⬜ heartbeats, phi-accrual, SWIM · ⬜ partitions and split brain · ⬜ CAP and PACELC, precisely · ⬜ end-to-end argument

**12 Replication & Consistency** — ⬜
⬜ replication topologies · ⬜ sync/async/semi-sync · ⬜ lag anomalies and session guarantees · ⬜ consistency-model taxonomy · ⬜ linearizability and history checking · ⬜ serializability vs. linearizability vs. strict serializability · ⬜ quorums, sloppy quorums, hinted handoff, read repair · ⬜ conflict resolution, LWW, CRDTs · ⬜ leases and fencing · ⬜ geo-replication · ⬜ strong vs. eventual decision

**13 Consensus & Coordination** — ⬜
⬜ consensus problem, safety vs. liveness · ⬜ Paxos conceptually · ⬜ Raft: election, replication, commit, safety · ⬜ persistence rules · ⬜ snapshots and compaction · ⬜ membership changes · ⬜ ReadIndex and lease reads · ⬜ pre-vote, client sessions · ⬜ coordination services in production, multi-Raft · ⬜ 2PC, Percolator, Spanner, Calvin · ⬜ sagas · ⬜ distributed locks, fencing, Redlock critique · ⬜ single-writer patterns · ⬜ exactly-once effects

**14 Messaging** — ⬜
⬜ sync vs. async decision · ⬜ queues vs. streams vs. pub/sub · ⬜ partitions, offsets, segments, retention, compaction · ⬜ ISR replication and acks · ⬜ idempotent producers, transactions · ⬜ consumer groups and rebalancing · ⬜ end-to-end delivery guarantees · ⬜ retries, DLQ, poison messages · ⬜ backpressure in messaging · ⬜ dual writes, outbox, CDC · ⬜ event sourcing, CQRS · ⬜ event schema evolution · ⬜ stream processing: state, windows, watermarks, checkpoints

### Stage 5

**15 Observability** — ⬜
⬜ observability as a discipline · ⬜ structured logging, sampling, correlation · ⬜ metrics types, cardinality, histograms · ⬜ RED, USE, golden signals · ⬜ Prometheus model and PromQL · ⬜ tracing and context propagation · ⬜ sampling strategies · ⬜ OpenTelemetry in Go · ⬜ SLO-based alerting, burn rates · ⬜ debugging distributed systems · ⬜ continuous profiling · ⬜ cost at scale

**16 Performance Engineering** — ⬜
⬜ methodology · ⬜ latency distributions, coordinated omission · ⬜ tail at scale, hedging · ⬜ CPU profiling · ⬜ memory/allocation profiling, GC pressure · ⬜ contention and scheduler latency · ⬜ cache locality and layout · ⬜ syscalls, zero-copy, serialization · ⬜ network and database bottlenecks · ⬜ load testing, open vs. closed · ⬜ regression testing · ⬜ Go optimization catalog

**17 Reliability Engineering** — ⬜
⬜ SLI/SLO/SLA, error budgets · ⬜ availability math · ⬜ failure domains · ⬜ timeouts, retries, deadline propagation · ⬜ circuit breakers, bulkheads, shedding, degradation · ⬜ health checks · ⬜ cascading failure, metastability · ⬜ backups, restore testing, DR · ⬜ chaos engineering · ⬜ incident response, postmortems · ⬜ operability review

**18 Testing & Verification** — ⬜
⬜ test strategy and cost · ⬜ design for testability · ⬜ integration tests · ⬜ contract tests · ⬜ property-based and model-based testing · ⬜ fuzzing · ⬜ concurrency testing · ⬜ deterministic simulation · ⬜ fault injection · ⬜ linearizability checking · ⬜ load and soak tests · ⬜ flakiness

### Stage 6

**19 Security** — ⬜
⬜ threat modeling · ⬜ sessions, JWT, OAuth2, OIDC, PKCE · ⬜ service identity, mTLS, SPIFFE · ⬜ authorization models, policy engines · ⬜ TLS operations · ⬜ secrets and envelope encryption · ⬜ crypto for engineers · ⬜ injection, SSRF, deserialization, smuggling · ⬜ replay, abuse, DoS · ⬜ supply chain · ⬜ security operations

**20 System Design** — ⬜
⬜ the design method · ⬜ building blocks with numbers · ⬜ case studies (19 planned) · ⬜ decision catalog · ⬜ what-breaks-this analysis · ⬜ evolving across scales · ⬜ interview perspective

**21 Production Engineering** — ⬜
⬜ production readiness review · ⬜ rolling, blue/green, canary · ⬜ Kubernetes mechanics · ⬜ backward compatibility, versioning · ⬜ online migrations, expand/contract · ⬜ feature flags, dynamic config · ⬜ graceful shutdown end to end · ⬜ rollback and forward-fix · ⬜ secrets and identity in deployment · ⬜ autoscaling and cost · ⬜ multi-region, DR drills · ⬜ on-call, runbooks, toil

### Stage 7

**22 Advanced Projects & Capstone** — ⬜
⬜ P4.1 metrics system · ⬜ P4.2 API gateway · ⬜ capstone phases 0–10

**23 Expert Practice** — ⬜
⬜ evaluating code and designs · ⬜ code review skill · ⬜ ADRs and design review · ⬜ source expeditions index · ⬜ grand checkpoints · ⬜ interview synthesis · ⬜ graduation assessments

## Concept threads

Position on each cross-cutting thread from the [Dependency Graph](./02-dependency-graph.md).

| Thread | Furthest point reached |
|---|---|
| The write path | ⬜ not started |
| Retries and idempotency | ⬜ not started |
| Time | ⬜ not started |
| Queueing | ⬜ not started |
| Consistency | ⬜ not started |
| Concurrency | ⬜ not started |
| Observability | ⬜ not started |
| Failure | ⬜ not started |
| Estimation | ⬜ not started |
| Reading source | ⬜ not started |

## Projects

| ID | Project | Status | Evidence |
|---|---|---|---|
| P1.1 | TCP server | ⬜ | |
| P1.2 | HTTP/1.1 server | ⬜ | |
| P1.3 | Connection pool | ⬜ | |
| P1.4 | Worker pool & pipeline | ⬜ | |
| P1.5 | Rate limiter | ⬜ | |
| P1.6 | In-memory cache | ⬜ | |
| Lab | Go Runtime Lab | ⬜ | |
| P2.1 | Config & feature-flag service | ⬜ | |
| P2.2 | Write-ahead log | ⬜ | |
| P2.3 | LSM-tree KV store (`minikv`) | ⬜ | |
| P2.4 | On-disk B-tree index | ⬜ | |
| P2.5 | Distributed cache | ⬜ | |
| P2.6 | Service discovery & failure detection | ⬜ | |
| P2.7 | Durable job queue | ⬜ | |
| P3.1 | Replicated KV store | ⬜ | |
| P3.2 | Raft | ⬜ | |
| P3.3 | Distributed lock & lease service | ⬜ | |
| P3.4 | Distributed scheduler | ⬜ | |
| P3.5 | Event processing system | ⬜ | |
| P3.6 | Deterministic simulation harness | ⬜ | |
| P4.1 | Metrics ingestion & query system | ⬜ | |
| P4.2 | API gateway | ⬜ | |
| P4.3 | Capstone | ⬜ | |

## Skills demonstrated

Skills are recorded here only with evidence (a project, report, or assessment in the repository).

*None yet.*

## Weak areas discovered

Filled in when a predict-first exercise, checkpoint, or project exposes a gap. Each entry names the concept, where it was exposed, and what was done about it. Entries are removed only when re-tested.

*None yet.*

## Advanced topics remaining

Topics the curriculum mentions but does not cover in depth, for after graduation. Grows as modules are written.

- Erasure coding and object-storage durability math
- Byzantine fault tolerance
- CRDTs beyond the introduction
- Query optimization internals beyond the planner overview
- Deterministic databases (Calvin) in depth
- `io_uring` in depth
- eBPF-based observability in depth
- Formal specification (TLA+) of the capstone's protocols
