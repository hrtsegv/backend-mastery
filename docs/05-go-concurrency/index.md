---
title: "05 · Go Concurrency"
description: Reasoning about concurrent Go programs — ownership, cancellation, bounded concurrency, backpressure, contention, deadlocks, races, time, graceful shutdown, and testing all of it.
---

# 05 · Go Concurrency

<span class="status status--draft">draft</span> · Stage 2 · Size L · Prerequisites: [04](../04-go-runtime/index.md); recommended: [03](../03-networking/index.md)

## Why this module exists

A worker pool "handles" a burst by spawning a goroutine per item; memory climbs to 8 GB and the OOM killer ends the incident. A pipeline stage stops consuming and every stage before it silently fills its channel buffer and stalls. A `context` is cancelled and three goroutines keep running, holding a database connection each, until the pool is empty. Shutdown takes four minutes because components stop in the wrong order. A test passes a thousand times locally and fails once a week in CI.

Goroutines and channels make concurrency easy to *write*. This module is about making it easy to *reason about*: who owns each goroutine, what bounds concurrency, where backpressure accumulates, what the memory model does and does not promise, and how to test any of it.

## You should be able to

- For every goroutine in a program, answer: who starts it, who stops it, who waits for it, and what happens to its resources on cancellation.
- Propagate cancellation and deadlines correctly through `context`, and name the leak patterns the race detector will never find.
- Bound concurrency with semaphores, worker pools, and `errgroup`; explain when an unbounded goroutine spawn is a bug and when it is fine.
- Build pipelines with fan-out and fan-in that propagate errors, respect cancellation, and exert backpressure; explain where pressure accumulates and what a buffered channel actually buys.
- Choose between mutex, channel, and atomic for a given problem with a justification based on the memory model and measured contention.
- Diagnose lock contention, false sharing, and RWMutex misuse; apply striping and sharding.
- Find and prevent deadlocks (lock ordering, runtime detection limits), livelocks, and starvation.
- Recognize subtly racy patterns (double-checked locking, publish-without-synchronization, map iteration during write, closing channels from the wrong side) and fix them.
- Use timers and tickers correctly, inject clocks for tests, and explain what changed in `time.After` semantics in recent Go versions (**[Implementation detail]**).
- Implement graceful shutdown: signal handling, draining, component ordering, bounded shutdown time.
- Explain structured concurrency, approximate it in Go, and say what Go lacks.
- Write tests that expose races and ordering bugs deterministically, including with `testing/synctest`.

## Chapters

Module 04 covered the mechanisms — what a channel, a mutex, an atomic, and `context` are and cost. This module is the layer above: how to structure programs from them. It does not re-measure the primitives; it links back to Module 04 for their costs.

1. [Every goroutine needs an owner](01-goroutine-ownership.md) — the four questions, eight leak shapes, what a leak retains (632 MiB for 10,000 goroutines holding 64 KiB), and Go 1.26's reachability-based leak profile finding six of the eight.
2. [Cancellation reaches only what listens](02-cancellation-in-practice.md) — six of thirteen common blocking operations never return on cancel (measured on Linux and Windows), the workaround for each, and "cancel stops waiting, not work".
3. [Unbounded is a capacity plan of infinity](03-bounded-concurrency.md) — same throughput and p99 either way, 15× the memory unbounded; `min(W, C) / S` from Little's Law; semaphores, worker pools, `errgroup.SetLimit`, weighted semaphores.
4. [Pipelines: stages, errors, order](04-pipelines.md) — ~600 ns per stage per item against 13–32 ns batched, the stage template that stops upstream on error, backpressure, and the order–memory–throughput trade-off under stragglers.
5. [Choose the strategy before the primitive](05-synchronization-strategy.md) — confine, make immutable, transfer, then synchronize; monitor vs owner goroutine vs copy-on-write vs confinement at 99% and 50% reads.
6. [Never hold a lock across a wait](06-lock-scope-and-contention.md) — 15.6× throughput from a fetch inside a lock, the thundering herd the fix creates, `singleflight` with a detached context, sharding, and how each problem shows in the profiles.
7. [The runtime will not find your deadlock](07-deadlocks-livelocks-starvation.md) — lock ordering, recursive `RLock`, the detector silenced by a sleeping goroutine, a listener, or cgo; livelock as synchronized retry; why `RWMutex` does not starve writers.
8. [Racy patterns, and what catches each](08-racy-patterns.md) — concurrent maps (the runtime, fatally), shared appends, double-checked locking, check-then-act that passes `-race`, loop variables selected by `go.mod`, and what `go vet` finds.
9. [Time is a concurrency primitive](09-time.md) — tickers drop ticks and keep one (so a slow refresher never rests), the Go 1.23 timer change measured against the old behaviour, wall versus monotonic clocks, and testing time with an injected clock or `synctest`.
10. [Graceful shutdown is an ordering problem](10-graceful-shutdown.md) — what `http.Server.Shutdown` does and omits, four shutdown sequences measured under load, reverse dependency order, and per-phase budgets.
11. [Structured concurrency: no goroutine outlives its scope](11-structured-concurrency.md) — bare `go` vs `WaitGroup` vs `errgroup`, `errgroup` read in full, panics not propagated by design, programs that panic and still exit with status 0, and a structured `main`.
12. [Testing concurrent code without flakes](12-testing-concurrent-code.md) — why sleep-based tests flake, `synctest.Wait`, test seams that force interleavings, leak checks that do not fool themselves, and a stress strategy.
13. [Project P1.4 · Worker pool and pipeline](13-project-worker-pool.md)
14. [Project P1.5 · Rate limiter](14-project-rate-limiter.md)
15. [Checkpoint](15-checkpoint.md) — six flawed implementations, attempt-first.

## Projects and experiments

- **[P1.4 — Worker pool and pipeline](13-project-worker-pool.md).** Bounded concurrency, backpressure and rejection, a panic policy, a bounded graceful shutdown that reports abandoned work, and a generic pipeline with first-error cancellation, batching, and ordered fan-out. Code: `projects/workerpool/`.
- **[P1.5 — Rate limiter](14-project-rate-limiter.md).** Token bucket, leaky bucket, fixed window, sliding log, sliding counter; burst semantics; clock injection; mutex versus lock-free under contention; the algorithm comparison table filled from measurement. Code: `projects/ratelimit/`.

**Labs** — twelve measured experiments in `projects/labs/05-go-concurrency/`, most run in the Linux lab container (Windows' `time.Now()` advances in ~0.5 ms steps, and `-race` needs cgo):

| Package | What it measures | Chapter |
|---|---|---|
| `leaklab` | eight leak shapes, what they retain, and the Go 1.26 leak profile | 1 |
| `cancellab` | cancel-to-return latency, or never, for thirteen blocking operations | 2 |
| `boundlab` | unbounded vs bounded against a fixed-capacity downstream; the bound sweep | 3 |
| `pipelab` | per-stage cost and batching; error propagation; ordered fan-out with stragglers | 4 |
| `stratlab` | monitor, owner goroutine, copy-on-write, confinement at two read/write mixes | 5 |
| `scopelab` | a lock held across a fetch; the thundering herd; `singleflight` | 6 |
| `deadlab` | when the deadlock detector fires (and cgo); synchronized retry; `RWMutex` writer wait | 7 |
| `racelab` | concurrent maps, shared appends, check-then-act; `-race` and `go vet` targets in `testdata/` | 8 |
| `timelab` | ticker drops, work longer than the interval, `time.After`, `Reset` and the drain idiom before and after Go 1.23, the monotonic reading, `synctest` | 9 |
| `shutdownlab` | four shutdown sequences under load, phase by phase | 10 |
| `structlab` | bare `go` vs `WaitGroup` vs `errgroup`; first error vs `errors.Join`; panics, and with `-runs 1000` how often they end in a false success | 11 |
| `testlab` | flake rates of sleep-based tests; forced interleavings; leak checks | 12 |

## Source expedition

`golang.org/x/sync/errgroup` (151 lines, including the comment explaining why it does not propagate panics), `semaphore` (FIFO, no barging), and `singleflight` (panic and `Goexit` handling); then `net/http`'s `Server.Shutdown` (closing listeners, `RegisterOnShutdown`, the 1 ms-to-500 ms idle polling) to see a production graceful shutdown and what it leaves to you. Two runtime functions explain whole chapters: `checkdead` in `runtime/proc.go` (why the deadlock detector never fires in a service) and `findGoroutineLeaks` in `runtime/mgc.go` (what the leak profile can prove).

## Interview perspective

Concurrency questions at Go shops are usually "here is code, what is wrong with it" or "design a bounded, cancellable X". Strong answers state ownership and bounds first; weak answers reach for a channel and hope. Follow-ups probe shutdown and what happens under cancellation mid-operation.

## Checkpoint

Six flawed implementations, each attempt-first with a detailed solution: a timeout that leaks its worker (and an estimate that must be reconciled with what is observed); an unbounded batch endpoint; a pipeline that leaks on error and silently truncates on bad input; a cache with three bugs, none of which any tool reports; a shutdown whose context was cancelled before it was created; and a recursive-`RLock` deadlock the runtime never reported. For each: the mechanism, the fix, a test that needs no sleeps, and which tool — if any — would have caught it.
