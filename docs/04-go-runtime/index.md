---
title: "04 · Go Runtime"
description: What the compiler and runtime actually do — memory layout, escape analysis, the garbage collector, the scheduler, channels and sync internals, the memory model — and the tools to observe all of it.
---

# 04 · Go Runtime

<span class="status status--draft">draft</span> · Stage 2 · Size L · Prerequisites: [01](../01-engineering-foundations/index.md), [02](../02-operating-systems/index.md)

## Why this module exists

A service spends 35% of its CPU in the garbage collector. Another has a p99 that is 30 times higher since the last deploy, with 3 points more CPU. A third gets slower when `GOMAXPROCS` is *raised*. A benchmark shows a function allocating on every call although "it only uses local variables". A hot loop over a slice of structs is four times slower than expected because of the struct's field order.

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

## Chapters

1. [The compiler and the runtime](01-compiler-and-runtime.md) — the pipeline, the inlining budget and what inlining unlocks, devirtualization measured, reading assembly and the runtime call names that tell you what your code really does.
2. [Memory layout](02-memory-layout.md) — alignment and padding (a 40-byte struct at 24), slice/string/interface headers, Swiss-table maps, `append` growth, and false sharing at 3.7×.
3. [Stack versus heap](03-stack-vs-heap.md) — the escape rules and their surprises, why "does not escape" is not "on the stack", contiguous stacks and what growing one costs, and what a goroutine really costs on Linux and on Windows.
4. [The garbage collector](04-garbage-collector.md) — tri-colour concurrent marking, the Green Tea marking order, write barriers, the pacer, allocation *rate* versus live heap, what `GOGC` and `GOMEMLIMIT` each trade, reading a `gctrace` line, and the two ways a collection makes requests slow.
5. [The scheduler](05-scheduler.md) — G, M and P; 256-entry run queues and `runnext`; work stealing and the 1-in-61 rule; asynchronous preemption at 10 ms; the syscall hand-off; and measured starvation at 4× oversubscription.
6. [Channels and select](06-channels-and-select.md) — `hchan` as a lock plus a queue, the three paths a send can take, why a buffer absorbs jitter rather than load, and what `select` costs and guarantees.
7. [`sync` internals](07-sync-internals.md) — `Mutex` as a CAS plus a semaphore, barging and the 1 ms starvation threshold, why `RWMutex` readers still contend in cache (and lose to a plain mutex on a small machine), `sync.Pool`'s two-GC lifetime, and sharding beating a contended mutex by 175×.
8. [Atomics and the memory model](08-atomics-and-the-memory-model.md) — what Go guarantees for a racy read and where tearing starts, 60% lost updates measured, the race detector's cost and its false negatives, sequentially consistent atomics, and the `atomic.Pointer` swap.
9. [Interfaces, generics, reflection, unsafe](09-interfaces-generics-reflection-unsafe.md) — what boxing allocates, dispatch isolated from memory layout at 4.5×, GC-shape stenciling visible in the emitted symbols, reflection's real price, and the four legal uses of `unsafe`.
10. [`context`](10-context.md) — the four implementations, what deriving costs, `Value` as a linear walk, `cancel()` as a synchronous O(children) walk that blocks for 169 ms at 100,000, and the one wrapping mistake that leaks goroutines.
11. [The measurement toolkit](11-measurement-toolkit.md) — `b.Loop` and `benchstat`, the noise floor, the six ways this module's own measurements lied, every profile type with an annotated example, the execution trace, `GODEBUG` and `runtime/metrics`.
12. [Checkpoint](12-checkpoint.md) — six incidents, attempt-first.

## Projects and experiments

**The Go Runtime Lab** — eleven measured experiments in `projects/labs/04-go-runtime/`, each introduced by a prediction in the chapter that uses it:

| Package | What it measures | Chapter |
|---|---|---|
| `escape` | twelve functions against the escape rules, including the ones that surprise | 3 |
| `layout` | struct padding, and false sharing with and without cache-line padding | 2 |
| `stacks` | goroutine creation, stack depth, and the cost of growth in a fresh goroutine | 3 |
| `gclab` | the pacer under a controlled allocation rate, via `runtime/metrics` | 4 |
| `schedlab` | heartbeat latency against N CPU-bound goroutines; `-trace` for the execution trace | 5 |
| `chanlab` | buffered and unbuffered channels, hand-off cost, `select`, and channel-as-mutex | 6 |
| `synclab` | atomic / `Mutex` / `RWMutex` / sharded / channel, uncontended and contended, plus `sync.Pool` | 7 |
| `memlab` | a racy spin loop, lost updates, the `atomic.Pointer` swap, and tests for `-race` | 8 |
| `dispatch` | concrete / interface / generic / reflective calls, and what boxing allocates | 1, 9 |
| `ctxlab` | deriving cost, `Value` depth, cancellation propagation, and the goroutine-leak condition | 10 |
| `loadlab` | a service under load with a large live heap, or next to a background job: what each change does to the p99 | 12 |

`-race` needs a C toolchain; on a Windows machine without one, run those in the Linux lab container (`projects/labs/linux/Dockerfile`).

## Source expedition

`runtime/proc.go` — `schedule`, `findRunnable`, `stealWork`, `sysmon`/`retake` and the syscall hand-off; `runtime/chan.go` — `chansend`, `send`/`sendDirect`, and `runtime/select.go`'s `selectgo`; `internal/sync/mutex.go` — the two modes (note: in Go 1.26 `sync.Mutex` is a thin wrapper and the implementation lives in `internal/sync`); `context/context.go` — `propagateCancel` and `cancelCtx.cancel`. The questions: "where does a goroutine wait, and who wakes it?" and "what exactly is starvation mode protecting against?".

## Interview perspective

Go-heavy companies ask about the scheduler, GC, and memory model directly ("what happens when a goroutine blocks on a syscall?", "how would you reduce GC pressure?", "is this code racy?"). Strong answers describe mechanisms and cite what they measured; weak answers recite that "goroutines are cheap".

## Checkpoint

Six incidents, each attempt-first with a detailed solution: a service whose p99 went from 21 to 160 ms although its live heap didn't change (read the `gctrace` line, do the arithmetic of the mark phase, predict what `GOGC` changes and what it doesn't); a function where the reviewer blames the wrong allocation; a p99 that is 30 times higher while CPU barely moved; a real contended-mutex profile with a 1 ms shelf in it; code that ran for six months on x86 and broke in a week on arm64; and 9,000 goroutines for 200 concurrent requests.
