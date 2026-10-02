# Curriculum Status

The authoring-side tracker: which modules exist, in what state, and what comes next. Update at the end of every session. The learner-side tracker is `docs/00-orientation/08-knowledge-map.md`.

**Last updated:** 2026-10-02 · **Iteration:** 6 (Module 06, in progress — see *In progress*)

## Status values

| Status | Meaning |
|---|---|
| planned | Landing page with outcomes and a tentative chapter list; no chapters |
| drafting | Chapters being written; module not yet coherent end to end |
| draft | All chapters, projects, and checkpoint written; not yet reviewed |
| reviewed | Reviewed for technical accuracy, difficulty, prerequisites, navigation; issues fixed |
| stable | Reviewed and used; only maintenance changes expected |

## Modules

| # | Module | Status | Chapters | Projects | Checkpoint | Notes |
|---|---|---|---|---|---|---|
| 00 | Orientation | reviewed | 10/10 | — | — | Roadmap, dependency graph, projects, milestones, capstone, graduation, challenges, knowledge map, checklist |
| 01 | Engineering Foundations | draft | 10/10 | 5 experiments in `projects/labs/01-foundations` | yes | Self-review checklist run 2026-09-12; promote to *reviewed* once the learner has worked through it |
| 02 | Operating Systems | draft | 12/12 | 25 Linux experiments in `projects/labs/02-operating-systems` + lab image `projects/labs/linux` | yes | Self-review run 2026-09-12; every number measured in the lab container; promote to *reviewed* once the learner has worked through it |
| 03 | Networking | draft | 14 + 3 project pages + checkpoint | P1.1 P1.2 P1.3 specified; `projects/{tcpserver,httpserver,connpool}` scaffolded; 11 experiments in `projects/labs/03-networking` | yes | Self-review run 2026-09-18; every number measured in the lab container with `tc netem`; promote to *reviewed* once the learner has worked through it |
| 04 | Go Runtime | draft | 12/12 | 10 measured experiments in `projects/labs/04-go-runtime` (the Go Runtime Lab) | yes | Self-review run 2026-09-19; every number measured on the authoring machine, `-race` and detector-overhead figures in the Linux container; promote to *reviewed* once the learner has worked through it |
| 05 | Go Concurrency | draft | 12 + 2 project pages + checkpoint | P1.4 P1.5 specified; `projects/{workerpool,ratelimit}` scaffolded; 12 experiments in `projects/labs/05-go-concurrency` | yes | Self-review run 2026-09-30; timing experiments run in the Linux container (Windows `time.Now()` steps ~0.5 ms); promote to *reviewed* once the learner has worked through it |
| 06 | Go Production Engineering | planned | 0/15 | P2.1 | no | **In progress (iteration 6)** — one lab written, no chapters yet; see *In progress* below |
| 07 | Storage Engines | planned | 0/11 | P2.2 P2.3 P2.4 | no | |
| 08 | Databases | planned | 0/15 | — | no | |
| 09 | Caching | planned | 0/9 | P1.6 P2.5 | no | |
| 10 | Scalability & Load | planned | 0/11 | (P2.5) | no | |
| 11 | Distributed Foundations | planned | 0/11 | P2.6 | no | |
| 12 | Replication & Consistency | planned | 0/11 | P3.1 | no | |
| 13 | Consensus & Coordination | planned | 0/12 | P3.2 P3.3 P3.4 | no | |
| 14 | Messaging | planned | 0/12 | P2.7 P3.5 | no | |
| 15 | Observability | planned | 0/9 | pass | no | |
| 16 | Performance Engineering | planned | 0/12 | pass | no | |
| 17 | Reliability Engineering | planned | 0/11 | pass | no | |
| 18 | Testing & Verification | planned | 0/12 | P3.6 | no | |
| 19 | Security | planned | 0/11 | pass on P4.2 | no | |
| 20 | System Design | planned | 0/24 | designs | no | |
| 21 | Production Engineering | planned | 0/12 | pass | no | |
| 22 | Advanced Projects & Capstone | planned | 0/4+ | P4.1 P4.2 P4.3 | defense | |
| 23 | Expert Practice | planned | 0/9 | — | graduation | |

Chapter counts are the tentative counts from each module's landing page; they change as modules are written.

## Grand checkpoints

| Stage | Status |
|---|---|
| 1 | not written |
| 2 | not written |
| 3 | not written |
| 4 | not written |
| 5 | not written |
| 6 | not written |
| 7 | graduation assessments defined in `docs/00-orientation/06-graduation.md` |

## In progress

### Iteration 6 · Module 06 · Go Production Engineering

Paused **2026-10-02** at the learner's request (laptop off; resuming the next session). Nothing is half-written in `docs/` — the only new material is one lab, committed. Resume at *Next step* below.

**Plan for the iteration.** The 14 chapters listed on [the module landing page](../docs/06-go-production/index.md), in order, then the project page P2.1 as `docs/06-go-production/15-project-config-service.md`, then `16-checkpoint.md`, then the trackers. One lab per chapter under `projects/labs/06-go-production/`, each committed before the chapter that cites it (`feat(labs): …` then `docs(06): chN — …`), as in iterations 4 and 5.

**Done so far.**

- `projects/labs/06-go-production/prodlab` — the same service twice, with and without eight production defaults, in front of one dependency with a fixed capacity (8 concurrent, 1024-deep queue, then 503), open loop at 250 rps for 12 s, dependency latency 25 ms → 2 s at t=3 s. Run: `go -C projects run ./labs/06-go-production/prodlab`. Measured output (new authoring machine, see below):

  ```
  prodlab: rate=250/s dur=12s dependency 25ms -> 2s at t=3s (capacity 8 concurrent, queue 1024 deep)

  naive:
    sent 2997; 200: 747, 503: 0, 502: 1186, 504: 0, no answer in 1s: 1064
    caller latency p50 26ms, p99 1.001s, max 1.002s
    service in-flight peak: 1033; process goroutines peak: 6159; heap peak: 69 MiB
    dependency: 1811 requests served, 3558 shed, 1034 connections accepted, max concurrent 8
    when the load stopped: 1032 handlers still running, 1024 of them queued at the dependency; drained in 1s
    dependency calls completed for a caller who had already gone: 1064

  hardened:
    sent 2998; 200: 749, 503: 0, 502: 0, 504: 2249, no answer in 1s: 0
    caller latency p50 151ms, p99 320ms, max 323ms
    service in-flight peak: 80; process goroutines peak: 714; heap peak: 45 MiB
    dependency: 749 requests served, 0 shed, 2582 connections accepted, max concurrent 8
    when the load stopped: 0 handlers still running, 0 of them queued at the dependency; drained in 0s
    shed early with 503: 0, retries spent: 333
  ```

  Findings for chapter 1, each pointing at the chapter that owns the fix: **the naive variant's p50 *improved* during the outage** (26 ms — the fast path is now the failure path, an observability trap for chapter 11); 1,064 callers got no answer at all within their own 1 s budget while the hardened variant answered every one of 2,998 (chapter 6, chapter 10); in-flight work reached **1,033 vs. 80**, 6,159 vs. 714 goroutines, 69 vs. 45 MiB — the naive bound is set by the slowest dependency, not by the service (chapter 10); **1,032 handlers were still running after the load stopped**, 1,024 of them queued at a dependency for callers who had all left, and every one of 1,064 completed dependency calls was for nobody (chapters 4, 6, 10); retry amplification sent the overloaded dependency **5,369 requests for 2,997 arrivals, 1.8×** (chapter 10); and two honest counter-findings — the 400 ms deadline bounded in-flight work to 80, *below* the 128 semaphore, so the explicit bound never engaged (Little's Law, Module 01), while the per-attempt timeouts destroyed connection reuse, **2,582 dials vs. 1,034**, because an abandoned request's connection is not returned to the pool (Module 03, chapter 9).

**Next step.** Write `docs/06-go-production/01-production-quality.md` from those numbers: the failure story, a predict-first on the naive variant, what "production quality" is as a list of mechanisms each tied to a failure it prevents, the measured table, the defect taxonomy mapping each observed defect to the chapter that owns it, `## What breaks this design?`, and the module's checklist as its spine. Then continue with chapter 2 (package design).

**Environment change this iteration — affects every number in this module.** This session ran on a **different machine from iterations 1–5**: native Ubuntu 24.04 (kernel 6.8.0-124-generic), **AMD Ryzen 7 5800U, 16 threads, 14 GiB RAM**, not the Windows 11 / i7-11850H machine `CLAUDE.md` describes. Consequences, all verified this session: `GOTOOLCHAIN=auto` downloads and uses **Go 1.26.6** even though the system `go` is 1.23.4; **gcc 13.3 is present, so `-race` runs natively** and no longer needs the Linux container; Docker works without Docker Desktop (`postgres:17-alpine` pulled); the module proxy is reachable (`google.golang.org/grpc` v1.84.0, `google.golang.org/protobuf` v1.36.11 fetched fine), so chapters 7, 8 and 11 can measure real gRPC, protobuf and OpenTelemetry instead of working around them; `encoding/json/v2` builds under `GOEXPERIMENT=jsonv2`, which chapter 8 should measure; and `time.Now()` has no ~0.5 ms step problem, so latency experiments no longer need the container. Module 06's measurements must therefore name **this** machine, and must not be compared against Modules 01–05's absolute numbers. Open question for the learner: whether `CLAUDE.md`'s *Toolchain* and environment sections should be rewritten for this machine or keep describing the Windows one.

## Next up

1. **Module 06 · Go Production Engineering** — *in progress; the resume point is in [In progress](#in-progress) above.* Package and API design, error design, configuration, HTTP services, gRPC internals, serialization, `database/sql` pool internals, client-side resilience (timeouts, retries with jitter, budgets, breakers, hedging), the observability baseline, testing, supply chain, and build/release; project P2.1 (config and feature-flag service), which builds on P1.4. Much of Modules 04–05 lands here in concrete form: the shutdown ordering and panic policy of a real service, `http.Transport` and `database/sql` as pools (Module 03's P1.3 in the standard library), and retries with jitter (Module 05, Chapter 7's livelock measurement).
2. Learner review of Modules 01–05 (work through them; record weak areas in the knowledge map); promote their status to *reviewed*.
3. Add a local search plugin to the site once there is enough content to search.
4. Re-run Module 04's timing-sensitive benchmarks if the authoring machine is ever on stable AC power for a full session, and tighten any absolute figures. The ratios are regime-independent and were verified across both; the absolutes are labelled.

## Session log

Short entries; git history has the details.

- **2026-09-30 · Iteration 5.** Module 05 written in full: 12 chapters (goroutine ownership and leaks, cancellation in practice, bounded concurrency, pipelines, synchronization strategy, lock scope and contention, deadlocks/livelocks/starvation, racy patterns, time, graceful shutdown, structured concurrency, testing concurrent code) + project pages P1.4 (worker pool and pipeline) and P1.5 (rate limiter) + checkpoint (6 flawed implementations with solutions). Restructured the tentative chapter list so the module builds on Module 04's mechanisms rather than re-measuring them. Added 12 lab packages under `projects/labs/05-go-concurrency` (x/sync added to the labs module from the local cache), scaffolded `projects/{workerpool,ratelimit}`, and added a dotted 03 → 05 edge to the dependency graph. Source verified against Go 1.26.6 and x/sync v0.23.0: `checkdead`, `findGoroutineLeaks`/`goroutineLeakGC`, `needsAdd`, `Server.Shutdown` and its 1 ms→500 ms polling, `errgroup` (151 lines, panic rationale), `semaphore.Acquire`, `singleflight`'s panic handling, the map `writing` check, `RWMutex.TryRLock`.

  Notable measured findings folded in: Go 1.26's experimental leak profile found 6 of 8 leak shapes exactly and, by design, missed the global-channel and ticker shapes; 6 of 13 common blocking operations never return on cancellation, and a pipe read with a deadline is interruptible on Linux but not Windows; unbounded spawn gave the same throughput and p99 as bounded but 763 MiB vs ~47 MiB, with the bound sweep flat past W = C; unbuffered pipeline stages cost ~600 ns per item per stage vs 13–32 ns batched; copy-on-write ranked best at 99% reads and worst at 50%; a lock held across a 5 ms fetch cut throughput 15.6×; **the runtime deadlock detector is silenced by a sleeping goroutine, a listener, or a cgo build — and on Linux with a C compiler present, importing `net` alone makes a build cgo** (bisected); jittered retry 10× faster than fixed; `sync.Map` check-then-act lost 87% of updates and passed `-race`; `time.After` in a loop retained 264 MiB under `asynctimerchan=1` vs 0.1 MiB; four shutdown orders measured under load; `errgroup.Wait` returned nil before a panicking task crashed the process in 44 of 200 runs.

  Corrections found by self-review, each before it reached a chapter: a leaked goroutine's 64 KiB buffer was not retained because `_ = buf[0]` was dead code (7 MiB → 632 MiB with `runtime.KeepAlive`); `boundlab` timed bounded strategies from when the producer reached an item, hiding the upstream queue (now from burst arrival); `stratlab` added a contended shared atomic to every read (now a per-goroutine accumulator); the first livelock demo did not livelock (scheduler noise desynchronized it) and was replaced by synchronized retry; the "unwatched ticker" deadlock case was detected, contrary to a reading of `checkdead`, explained by Go 1.23's lazy timer heap; the shutdown lab's worker was too fast to have a backlog, hiding the job loss; `testlab`'s own count-based leak check flaked once in 1,500 `-race` runs (reproduced, then replaced by stack matching and 3,000 clean iterations); checkpoint Part 1's numbers contradicted its own code and was rewritten; a bare `<nil>` in chapter 11 would have broken the MDX build (the checker now exits non-zero). Review pass added claim tags to six chapters and a missing "What breaks this design" to chapter 1.

  Environment: `time.Now()` on the Windows authoring machine advances in ~0.5 ms steps (measured; noted in Module 04, Chapter 11), so latency experiments ran in the Linux container. Docker Desktop had to be started twice.

- **2026-09-19 · Iteration 4.** Module 04 written in full: 12 chapters (compiler/runtime, memory layout, stack vs heap, GC, scheduler, channels and select, `sync` internals, atomics and the memory model, interfaces/generics/reflection/unsafe, `context`, the measurement toolkit) + checkpoint (6 incidents with solutions). Added 5 lab packages this iteration (`memlab`, `ctxlab`, plus batched benchmarks in `dispatch` and fixes to `synclab`) bringing the Go Runtime Lab to 10. Source expeditions verified against the Go 1.26 tree: `runq [256]guintptr` and `runnext`, `forcePreemptNS = 10ms`, `schedtick%61`, `retake`'s ≥20 µs syscall hand-off and its run-queue exception, `sendDirect`'s stack-to-stack copy, `selectgo`'s shuffled `pollorder` and address-sorted `lockorder`, `internal/sync.Mutex`'s `starvationThresholdNs = 1e6` and `active_spin`/`active_spin_cnt`, `poolCleanup`'s victim rotation, `staticuint64s [256]uint64`, `propagateCancel`/`parentCancelCtx`.

  Notable measured findings folded in: `cancel()` is synchronous and O(children) — **169 ms to return** with 100,000 direct children; a sharded padded counter beats a contended mutex by **175×**; `atomic.Pointer` reads are statistically indistinguishable from unshared data (2.29 ns vs 2.20 ns) and 26× a mutex; interface dispatch costs **4.5×** a direct call when isolated from memory layout, while alternating the dynamic type costs **nothing** (a negative result that contradicts the usual branch-prediction story); 60% of 1.6M plain-`int` increments are lost; the race detector costs **8–27×**; generics over value shapes cost **nothing** (0.95×) and the emitted symbols show `go.shape.*uint8` collapsing every pointer type.

  Corrections found by self-review, all of which changed what a chapter teaches: the `sync.Pool` baseline was stack-allocating a 4 KiB buffer, understating the Pool's win as 2× instead of **67×**; the boxing benchmarks were hoisting a loop-invariant conversion and reporting 0 allocs for everything; `ContendedRWMutexRead` at ±142% needed a longer `-benchtime` to become ±2%; Chapter 1's per-call dispatch figures (~1 ns) were at the noise floor and a repeat run contradicted them by 3×, so the section was rebuilt on a 1024-element batched comparison; the `-m` example in Chapter 1 quoted output that did not match the lab and was replaced with the compiler's actual line. Two folklore claims failed to reproduce and are now taught as the reality instead: Go 1.26/amd64 does **not** hoist a racy flag load out of a spin loop (disassembly shows `CMPB` inside the loop), and wrapping `context.Context` by **embedding** costs zero goroutines — only a `Value` method that fails to delegate leaks one per derived context (+1,000 for 1,000, measured).

  Environment: the authoring laptop moves between two clock regimes ~2.5–3× apart (verified against Module 01's ladder: atomic add 7.2 ns vs 21.4 ns). Every module claim is therefore stated as a ratio measured within one run, absolutes are labelled with the machine, and Chapter 11 turns this into the measurement-discipline chapter. `-race` still needs the Linux container (no C toolchain on Windows); Docker Desktop had to be started for the detector runs.

- **2026-09-18 · Iteration 3.** Module 03 written in full: 14 chapters + 3 project pages (P1.1 TCP server, P1.2 HTTP/1.1 server, P1.3 connection pool) + checkpoint (6 incidents with solutions and rubric). Added 11 experiments under `projects/labs/03-networking` and extended the lab image with `tcpdump`/`dig`/`openssl`/`iptables`/`netcat`; `tc netem` (needs `--cap-add NET_ADMIN`) shapes loopback for the latency/loss measurements. Scaffolded `projects/{tcpserver,httpserver,connpool}` modules (go.mod + README pointing at the spec; no implementation — the learner builds them). Notable measured findings folded in: window/RTT reproduces to three figures (64 KiB → 1.3 MB/s, 1 MiB → 20.6 MB/s at 50 ms RTT); 1% loss at 50 ms RTT collapses throughput ~70×; Nagle+delayed-ACK costs ~50 ms/round; `MaxIdleConnsPerHost=2` → 630 dials for 2,000 requests; idle-timeout mismatch produces **silent churn, not errors** (4 requests, 4 dials, no errors) with the POST race as the failure case; HTTP/2 serves 600 requests on 0 new connections vs. 199 for HTTP/1.1; TLS 1.3 resumption saves CPU (3.07→2.68 ms) but **no round trip** (both ~104 ms at 50 ms RTT). Experiment fixes during self-review: `tlsbench` had to read the post-handshake `NewSessionTicket` before resumption would ever show; `h2` needed a warm-up request (a cold h2 burst opens ~200 connections before ALPN consolidates — itself now a teaching point); `pooltrap` reported cumulative rather than per-phase `TIME_WAIT`.

- **2026-09-12 · Iteration 2.** Module 02 written in full: 11 chapters + checkpoint (6 incidents with solutions and rubric). Built a Linux lab image (`projects/labs/linux/Dockerfile`: Go 1.26 + strace/procps/iproute2/sysstat) and 25 Linux-only experiments under `projects/labs/02-operating-systems`; ran every one in the container (Docker Desktop WSL2 VM, kernel 6.18, 16 vCPUs) and pasted the real output. Notable measured findings folded into the chapters: Go 1.26 keeps `/sys/fs/cgroup/cpu.max` open and sets `GOMAXPROCS` from the quota (ceil, min 2); thread switch 2 µs pinned vs. 32 µs unpinned in the VM; `O_DIRECT` 216 µs vs. fsync 1.5 ms; overwrite-in-place gives 98.7% partial reads; PID 1 changes Go's SIGTERM exit code to 2; Docker's default swap doubles `--memory`; a pids limit aborts the runtime. Self-review fixes: pids abort message quoted verbatim; Kubernetes pids-limit wording softened. Ubuntu WSL distro still not installed; Docker Desktop had to be started for this iteration.

- **2026-09-12 · Iteration 1.** Module 01 written in full: 9 chapters + checkpoint (6 parts with solutions and rubric); 5 runnable experiments added under `projects/labs/01-foundations` with `projects/go.work` created; all experiment output in the chapters was measured on the authoring machine (i7-11850H, Windows 11, Go 1.26). Self-review fixes: TIME_WAIT/MSL wording (ch 7), `vegeta` install path (ch 9), error-propagation arithmetic (ch 3). Lab findings recorded in ch 9: no C toolchain on Windows so `-race` needs WSL2; Ubuntu WSL distro not yet installed; Docker daemon was not running (DB and Linux-tool steps documented, not executed).

- **2026-09-11 · Iteration 0.** Curriculum architecture, roadmap, dependency graph, project catalogue, milestones, capstone proposal, graduation criteria, challenge forecast, knowledge map, engineering checklist, 23 module landing pages, Docusaurus site, authoring templates and style guide, `CLAUDE.md`. No chapters written by design.
