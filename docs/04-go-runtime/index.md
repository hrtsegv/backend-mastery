---
title: "04 · Go Runtime"
description: What the compiler and runtime actually do — memory layout, escape analysis, the garbage collector, the scheduler, channels and sync internals, the memory model — and the tools to observe all of it.
---

# 04 · Go Runtime

<span class="status status--planned">planned</span> · Stage 2 · Size L · Prerequisites: [01](../01-engineering-foundations/index.md), [02](../02-operating-systems/index.md)

## Why this module exists

A service spends 35% of its CPU in the garbage collector. Another has p99 spikes every two minutes that nobody can correlate with traffic. A third gets slower when `GOMAXPROCS` is *raised*. A benchmark shows a function allocating on every call although "it only uses local variables". A hot loop over a slice of structs is four times slower than expected because of the struct's field order.

Every one of these is a runtime behavior with a mechanism you can learn, predict, and measure. This module is not a Go syntax course; it is about being able to say what the runtime will do with your code before you run it — and having the tools to check.

## You should be able to

- Describe the compiler pipeline at the level needed to read `-gcflags=-m` and `-S` output; predict inlining decisions and their effect.
- Explain the memory layout of structs, slices, strings, maps (Swiss tables), interfaces, and pointers; explain padding, alignment, and false sharing; reorder a struct to shrink it.
- Predict whether a value escapes to the heap, explain why, and verify it.
- Explain contiguous stacks, stack growth and copying, and their costs.
- Explain the GC: tri-color marking, write barriers, the pacer, `GOGC`, `GOMEMLIMIT`, mark assist, and the latency signature of each; read a GC trace; tune it with a measured justification.
- Explain the scheduler: G, M, P; local and global run queues; work stealing; cooperative and asynchronous preemption; what happens on a blocking syscall vs. network I/O; `GOMAXPROCS` in a container; read an execution trace.
- Explain how channels and `select` are implemented and what that implies for performance and fairness.
- Explain `sync.Mutex` (spinning, normal and starvation modes), `RWMutex` and its writer-starvation behavior, `WaitGroup`, `Once`, `Cond`, `Pool`, and the runtime semaphore underneath.
- State what the Go memory model guarantees for atomics, channels, and mutexes; identify code that assumes ordering the model does not give.
- Explain how generics are implemented (GC-shape stenciling with dictionaries) and when they cost performance; explain interface dispatch cost and reflection cost.
- Explain how `context` is implemented and what cancellation propagation costs.
- Capture and read every profile type and an execution trace; write benchmarks that do not lie.

## Planned chapters

1. **The compiler and the runtime** — pipeline overview, SSA, inlining, `-gcflags` diagnostics, reading assembly for a hot function.
2. **Memory layout** — structs, alignment, padding, false sharing; slices (header, growth policy, aliasing bugs); strings; maps (Swiss tables since Go 1.24 — **[Implementation detail]** flagged as such); interfaces (itab, boxing); pointers and GC metadata.
3. **Stack vs. heap** — escape analysis rules and their surprises; contiguous stacks, growth, copying; the cost of a goroutine.
4. **The garbage collector** — tri-color mark and sweep, write barriers, the pacer, `GOGC` and `GOMEMLIMIT`, assist, sweeping; reading `GODEBUG=gctrace=1`; tuning experiments with measurements; when allocation rate, not heap size, is the problem.
5. **The scheduler** — GMP, run queues, work stealing, `sysmon`, preemption, syscall handoff, netpoller integration, timers; `GOMAXPROCS` in containers; reading `runtime/trace`.
6. **Channels and select** — `hchan`, `sudog`, wait queues, buffered vs. unbuffered semantics from the implementation, `select` fairness and cost.
7. **`sync` internals** — Mutex modes, RWMutex, WaitGroup, Once, Cond, Pool (and its GC interaction), `semacquire`.
8. **Atomics and the memory model** — happens-before, what `sync/atomic` guarantees (sequentially consistent), what channels and mutexes guarantee, why data races are undefined enough to matter, common wrong "lock-free" patterns.
9. **Interfaces, generics, reflection, unsafe** — dispatch cost, generics implementation and its performance cliff, when reflection and `unsafe` are justified.
10. **`context`** — implementation, cancellation trees, values, costs; misuse patterns.
11. **The measurement toolkit** — `testing.B`, `benchstat`, `pprof` (CPU, heap, allocs, block, mutex, goroutine), `runtime/trace`, race detector, `GODEBUG` knobs; the discipline of a trustworthy benchmark.
12. **Checkpoint.**

## Projects and experiments

**The Go Runtime Lab** — a series of small, measured experiments, each stated as a prediction first:

- Predict escapes in ten functions; verify; explain the surprises.
- Reorder a struct and measure the throughput change in a hot loop.
- Watch the pacer respond to `GOGC` and `GOMEMLIMIT` under a fixed allocation rate.
- Produce scheduler latency on purpose (tight loops, blocking syscalls) and see it in a trace.
- Measure `Mutex` vs. `RWMutex` vs. atomic vs. sharded under increasing contention.
- Trigger `Mutex` starvation mode and observe it.

## Source expedition

`runtime/proc.go` — `schedule`, `findRunnable`, `execute`, and the syscall entry/exit handoff; `runtime/chan.go` — `chansend`/`chanrecv`; `sync/mutex.go` — the two modes. The questions: "where does a goroutine wait, and who wakes it?" and "what exactly is starvation mode protecting against?".

## Interview perspective

Go-heavy companies ask about the scheduler, GC, and memory model directly ("what happens when a goroutine blocks on a syscall?", "how would you reduce GC pressure?", "is this code racy?"). Strong answers describe mechanisms and cite what they measured; weak answers recite that "goroutines are cheap".

## Checkpoint

Theme: a service with periodic p99 spikes, a rising CPU share in GC, and a runtime trace and heap profile provided. Predict the cause before looking at the profiles, then diagnose from them, then propose and justify the fix with a benchmark.
