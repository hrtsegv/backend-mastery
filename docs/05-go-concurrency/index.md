---
title: "05 · Go Concurrency"
description: Reasoning about concurrent Go programs — ownership, cancellation, bounded concurrency, backpressure, contention, deadlocks, races, time, graceful shutdown, and testing all of it.
---

# 05 · Go Concurrency

<span class="status status--planned">planned</span> · Stage 2 · Size L · Prerequisites: [04](../04-go-runtime/index.md)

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

## Planned chapters

1. **Concurrency vs. parallelism, and what Go's model gives you** — goroutine lifecycle and ownership; the three questions; the goroutine-per-request model and its limits.
2. **Cancellation and deadlines** — `context` done right: propagation, deadlines, values (sparingly), cancellation in libraries; the goroutine leak taxonomy and how to detect leaks in tests (`goleak`).
3. **Bounded concurrency** — semaphores, worker pools, `errgroup.SetLimit`; sizing with Little's Law; why "unbounded" is a capacity plan of infinity.
4. **Pipelines, fan-out, fan-in** — stage design, ordered vs. unordered results, error propagation, closing channels correctly, backpressure through channels, where buffering helps and where it hides problems.
5. **Synchronization choices** — mutex vs. channel vs. atomic; "share memory by communicating" as a guideline, not a law; cost comparison with measurements.
6. **Contention** — measuring with block and mutex profiles; false sharing; striping and sharding; RWMutex pitfalls; lock-free basics and why you probably should not.
7. **Deadlocks, livelocks, starvation** — lock ordering, detecting with the runtime and with `pprof`, timeouts as a smell, livelock in retry loops, starvation under RWMutex and unfair scheduling.
8. **Races in practice** — the memory model applied: patterns that are subtly wrong, why "it works on my machine" is expected, race detector strategy and its blind spots.
9. **Time** — timers, tickers, `time.After` and its history, clock injection, monotonic vs. wall time, testing time-dependent code.
10. **Graceful shutdown** — `signal.NotifyContext`, draining servers, ordering component shutdown (accept → in-flight → workers → outbound → storage), bounded time, what to do when the bound is exceeded.
11. **Structured concurrency** — what it is, `errgroup` and scoped lifetimes, what Go lacks and how to compensate.
12. **Testing concurrent code** — deterministic scheduling tricks, stress tests, `-race`, `testing/synctest` for time-dependent and goroutine-heavy code, property tests over interleavings.
13. **Checkpoint.**

## Projects

- **P1.4 — Worker pool & pipeline.** Bounded concurrency, cancellation, error propagation, ordered results option, backpressure, graceful shutdown; tests with leak detection and `synctest`; benchmarks under contention.
- **P1.5 — Rate limiter.** Token bucket, sliding window log/counter, leaky bucket; burst semantics; atomics vs. mutex under contention with measurements; clock injection; a comparison table of the algorithms' memory and accuracy.

## Source expedition

`golang.org/x/sync/errgroup` and `semaphore` — small, idiomatic, and instructive; then `net/http`'s `Server.Shutdown` to see a production graceful-shutdown implementation.

## Interview perspective

Concurrency questions at Go shops are usually "here is code, what is wrong with it" or "design a bounded, cancellable X". Strong answers state ownership and bounds first; weak answers reach for a channel and hope. Follow-ups probe shutdown and what happens under cancellation mid-operation.

## Checkpoint

Theme: several deliberately flawed implementations (a leaking worker pool, a pipeline that deadlocks on error, a racy cache, a shutdown that hangs). Diagnose each, explain the mechanism, fix it, and write the test that would have caught it.
