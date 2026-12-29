---
title: "The scheduler"
description: GMP, run queues and work stealing, the fairness mechanisms that stop one goroutine starving the rest, asynchronous preemption, the syscall hand-off, and how to read schedtrace and an execution trace.
---

# The scheduler

A latency-sensitive goroutine that wants to run every millisecond is starved for 34 milliseconds at a time, because the process has more CPU-bound goroutines than it has cores. A service's p99 doubles after a deploy that added a background worker doing tight-loop work. A goroutine that does a blocking file read takes a thread with it, and a service that does many of them finds itself with a thousand threads (Module 02's Chapter 1).

Module 02 covered the kernel's scheduler and what it does to threads. This chapter is the *Go* scheduler that sits on top: what it schedules, how it distributes work, what it does to be fair, and where its fairness runs out. Chapters 3 and 4 explained where your data lives; this one explains when your code runs.

:::tip[Predict first]
A program with `GOMAXPROCS=16` runs a goroutine that sleeps 1 ms in a loop and measures the gap between wake-ups. What is the p99 gap with (a) no other goroutines, (b) 15 CPU-bound goroutines spinning in a tight loop with no function calls, (c) 64 such goroutines? Then: how does the runtime stop a goroutine that never makes a function call from running forever?
:::

## G, M, P

Three entities, and every scheduler behaviour follows from how they combine:

- **G** — a goroutine: a stack (Chapter 3), a program counter, and scheduling state. Cheap, many.
- **M** — a machine, i.e. an OS thread. The kernel schedules these (Module 02's Chapter 1). Expensive, few.
- **P** — a processor: a scheduling *context* holding a run queue and the caches needed to run Go code. There are exactly `GOMAXPROCS` of them.

**To run Go code, an M must hold a P, and it runs the Gs from that P's queue.** That is the whole model, and it is **[Implementation detail]** throughout — the language specification says nothing about how goroutines are scheduled, only that they run concurrently. `GOMAXPROCS` bounds the number of Ps, hence the number of goroutines running Go code simultaneously — but *not* the number of Ms, because a thread blocked in a syscall has given up its P and does not count (Module 02's measurement: 500 goroutines in blocking syscalls produced 507 threads).

Why the P exists at all: it makes work distribution and per-core caching possible without a global lock. Each P owns a local run queue and a memory-allocator cache (`mcache`), so the common path — take a goroutine off my own queue, allocate from my own cache — touches no shared state. The design document (Dmitry Vyukov, 2012) is short and worth reading; it is the direct answer to "why not just Gs and Ms".

## Run queues and work stealing

Each P has a **local run queue** — a fixed 256-entry ring buffer (`runq [256]guintptr`, verified in `runtime2.go`) — plus a one-slot **`runnext`** for the goroutine that should run next. There is also one **global run queue**, shared and lock-protected. Every number in this section — 256, the 61st tick, 10 ms, 20 µs — is an **[Implementation detail]** of Go 1.26: the *mechanisms* are stable across releases, the constants are not, and none of them is promised by the language.

When a P needs work, `findRunnable` looks in this order (`runtime/proc.go`):

1. Every 61st scheduler tick, check the **global queue first** (`pp.schedtick%61 == 0` — verified in the source). This is a fairness valve: without it, two goroutines endlessly respawning each other on a local queue could starve the global queue forever.
2. The P's own **`runnext`**, then its **local queue**.
3. The **global queue**.
4. The **netpoller** (Module 02's Chapter 6) — any goroutines whose I/O is ready.
5. **Steal** from another P's local queue, visiting Ps in a *randomized* order (`stealOrder`), taking half of the victim's queue.
6. If all fails, park the M.

Work stealing is why you do not have to think about load balancing: an idle P takes half of a busy P's backlog. `runnext` is why a goroutine that wakes another (a channel hand-off, Chapter 6) tends to run it immediately on the same P — good for cache locality, and the reason channel ping-pong between two goroutines is faster than it would be if they bounced across cores.

`GODEBUG=schedtrace=500` prints this state twice a second:

```
SCHED 7587ms: gomaxprocs=16 idleprocs=0 threads=19 spinningthreads=0
  needspinning=1 idlethreads=2 runqueue=29
  [ 2 2 1 1 1 2 1 1 1 1 1 1 1 1 1 1 ]
  schedticks=[ 173 208 205 225 225 225 200 225 … ]
```

(It's one long line; I broke it and cut the last list. This one is from the lab below, with 64 spinning goroutines, on Linux with Go 1.26.6.)

`runqueue=29` is the global queue's depth; the first bracketed list is each P's local queue depth; `schedticks` counts how often each P has picked a goroutine; `idleprocs` is Ps with nothing to do; `threads` is Ms. Add it up: 29 + 19 waiting + 16 running = 64, the spinners. A persistently non-empty global queue with `idleprocs=0` means more runnable goroutines than Ps — the CPU is oversubscribed, and everything waits its turn.

## Fairness, and where it runs out

The scheduler has three fairness mechanisms, and knowing them explains the measurement below.

**Cooperative preemption at function calls.** Every function prologue checks whether the goroutine has been asked to yield. Because almost all Go code calls functions frequently, this covers most cases at essentially no cost.

**Asynchronous preemption** (Go 1.14+), for the case cooperative preemption cannot reach: a goroutine in a tight loop with no function calls, no allocation, and no channel operations. `sysmon` — a dedicated thread that runs outside the P system — notices a goroutine that has been running for more than **10 ms** (`forcePreemptNS = 10 * 1000 * 1000`, verified in `proc.go`) and sends its thread a `SIGURG`; the signal handler suspends the goroutine at a safe point. The language specification promises none of this: not the 10 ms, not the signal, and not even that the other goroutines get a turn. It's all **[Implementation detail]**, and before Go 1.14 it didn't exist. This is the answer to the second prediction, and it is the mechanism Module 02's Chapter 9 measured as 204 `SIGURG` signals per second of spinning.

**The 61st-tick global-queue check**, above.

Now what those mechanisms do and do not buy. Measured, from `projects/labs/04-go-runtime/schedlab` — a goroutine sleeping 1 ms in a loop, alongside N goroutines spinning in a tight loop:

```
GOMAXPROCS=16
  0 CPU-bound goroutines + 1 heartbeat: p50   1.75ms  p99   2.20ms  max   5.05ms
 15 CPU-bound goroutines + 1 heartbeat: p50   1.53ms  p99  12.05ms  max  45.60ms
 64 CPU-bound goroutines + 1 heartbeat: p50  33.81ms  p99 185.43ms  max 185.43ms
```

With 15 spinners on 16 Ps, the heartbeat still finds a free P most of the time: p50 barely moves, but the p99 is five times the baseline and the max reaches 46 ms — it sometimes has to wait for a preemption. With **64 spinners on 16 Ps — four times oversubscribed — the p50 is 34 ms**: the heartbeat is now just one of 65 runnable goroutines, and preemption only guarantees it *a* turn, not a *prompt* turn. Asynchronous preemption prevents starvation; it does not provide low latency.

Two things about the numbers themselves, both of which are Module 01's Chapter 5 in miniature. The baseline p50 of 1.75 ms for a 1 ms sleep is the platform's timer granularity — Windows timers are coarser than Linux's, so read the *excess* over baseline, not the absolute. And a second run of the same program on the same machine reproduced the p50s within 4% (1.68 / 1.56 / 32.61 ms), while the p99s of the two loaded rows differed by 2–3× (12.05 / 5.93 ms and 185 / 74 ms). The last row shows why: at 34 ms per gap, three seconds give about 90 samples, so its "p99" is simply the largest one. **Medians are stable; tails are not.** One run's p99 is an anecdote — which is why the claim here is about the shape (flat, then a tail, then collapse) and not about any single tail number.

The same program on Linux (Ryzen 7 5800U, 16 Ps, Go 1.26.6) has the same shape with smaller numbers, because the timers are finer:

```
  0 CPU-bound goroutines + 1 heartbeat: p50   1.11ms  p99   1.51ms  max   2.09ms
 15 CPU-bound goroutines + 1 heartbeat: p50   1.06ms  p99    3.6ms  max   7.52ms
 64 CPU-bound goroutines + 1 heartbeat: p50   20.2ms  p99  40.38ms  max  40.42ms
```

The practical consequence, and it is Module 02's CPU-quota lesson from the other side: **keep runnable goroutines near `GOMAXPROCS`.** A background job doing tight-loop work in the same process as a latency-sensitive service will hurt it, and no amount of `GOMAXPROCS` tuning fixes oversubscription — bounded worker pools (Module 05) do.

## Syscalls, the netpoller, and timers

Three integrations that make the scheduler's behaviour coherent with the rest of the runtime:

**Blocking syscalls.** On entering a syscall the goroutine's P is marked as *in syscall*. `sysmon` runs `retake` and, once the P has been in the syscall for more than one sysmon tick (**at least 20 µs**, per the comment in `proc.go`), hands it off to another M so Go code keeps running; the original thread stays blocked in the kernel until the call returns, then must reacquire a P. There is a deliberate exception worth knowing: if the P's run queue is empty *and* a spinning or idle P is already available, `retake` leaves it alone for up to 10 ms — handing off a P nobody needs would only cost a thread wake-up. This is Module 02's measured result (500 blocking calls → 507 threads) with the mechanism named.

**Network I/O** does not block a thread at all: the netpoller (Module 02's Chapter 6) parks the goroutine, and `findRunnable` step 4 picks it up when the descriptor is ready. That is why 5,000 idle connections cost 11 threads, not 5,000.

**Timers** are per-P heaps checked by the scheduler, so `time.Sleep` and `time.After` park a goroutine without any thread waiting. `findRunnable`'s netpoll call takes the time until the next timer as its timeout, which is why timers, network readiness, and idle waiting are one mechanism (Module 02, Chapter 6).

## `GOMAXPROCS` in containers

Since Go 1.25, the runtime derives `GOMAXPROCS` from the cgroup CPU quota when one is set (`runtime/cgroup_linux.go` exists in the source tree), rounding up with a floor of 2, and re-reads it periodically — **[Implementation detail]**, and one that changed behaviour for every containerized Go service that upgraded. Module 02's Chapter 10 measured what happens when it does not match: 16 threads against a 2-CPU quota produced a p99 of 90 ms and throttling in every period, versus 1.6 ms when matched. The rule stands: **make `GOMAXPROCS` match the CPU you actually have**, and on Go 1.25+ that mostly happens by itself — unless a stale `GOMAXPROCS` environment variable overrides it.

## Reading an execution trace

`runtime/trace` is the tool that shows scheduling rather than aggregating it. Capture and open:

```bash
go run ./04-go-runtime/schedlab -trace /tmp/trace.out
go tool trace /tmp/trace.out
```

The views that matter, and what each answers:

- **Goroutine analysis** — per-goroutine time split into *executing*, *runnable* (ready but waiting for a P — this is scheduler latency), *syscall*, *GC assist*, and blocked-on-what. A goroutine with large "runnable" time is being starved; large "GC assist" is Chapter 4's assist.
- **Scheduler latency profile** — the distribution of time between a goroutine becoming runnable and actually running. This is the number behind the heartbeat measurement above.
- **Syscall blocking profile** — which calls are blocking threads.
- The **timeline** — Ps as rows, goroutines as spans, with GC phases marked. Expensive to read but unambiguous.

Use the trace when a *latency* question needs answering ("why did this request take 40 ms when its work is 2 ms?"); use a CPU profile (Chapter 11) when a *throughput* question does ("where is the CPU going?"). Confusing the two is the most common tooling mistake in Go performance work.

## Experiment

The claim under test: *preemption prevents starvation but not latency; oversubscription is what hurts.*

```bash
cd projects/labs
go run ./04-go-runtime/schedlab
GOMAXPROCS=2 go run ./04-go-runtime/schedlab
GODEBUG=schedtrace=500 go run ./04-go-runtime/schedlab 2>&1 | grep SCHED
go run ./04-go-runtime/schedlab -trace /tmp/trace.out && go tool trace /tmp/trace.out
```

Predict, then look:

1. Add a function call inside the spinner's inner loop (so cooperative preemption applies). Does the heartbeat's p99 improve at 64 spinners? What does that tell you about which preemption mechanism was doing the work?
2. In `schedtrace` output during the 64-spinner phase, what are `runqueue` and the per-P queue depths? Relate them to the p50 you measured.
3. Open the execution trace and find the heartbeat goroutine. How much of its time is "runnable" versus "executing" in each phase?
4. Run with `GOMAXPROCS=1`. What happens to the heartbeat with even one spinner, and why does 10 ms appear in the numbers?

## Exercises

1. **Debugging.** A service's p99 doubled after a deploy that added a background metrics-aggregation goroutine doing a tight computation loop. CPU utilization rose only slightly. Explain the mechanism, the trace view that confirms it, and two fixes.
2. **Reasoning.** Explain why `GOMAXPROCS` bounds the number of goroutines running Go code but not the number of OS threads, and give the two situations that create threads beyond `GOMAXPROCS`.
3. **Estimation.** A request handler does 2 ms of CPU work. The service runs 200 concurrent requests on `GOMAXPROCS=8`. Using Module 01's queueing reasoning, estimate the scheduler latency a request sees before it starts running, and the resulting p50 latency.
4. **Reading.** In `runtime/proc.go`, read `findRunnable` and list its sources of work in order. Find the `schedtick%61` check and explain, in one paragraph, the starvation it prevents.

## Common misconceptions

- **"`GOMAXPROCS` limits threads."** It limits Ps — goroutines running Go code. Threads blocked in syscalls are additional (Module 02: 507 threads at `GOMAXPROCS=16`).
- **"Goroutines are preempted fairly, so latency is fine."** Preemption prevents *starvation*; at 4× oversubscription the measured p50 was 34 ms. Fairness is not latency.
- **"A tight loop with no function calls hangs the scheduler."** True before Go 1.14; since then `sysmon` signals the thread after 10 ms (asynchronous preemption).
- **"Work stealing means I don't need bounded concurrency."** Stealing balances work across Ps; it does not reduce the number of runnable goroutines, which is what determines waiting.
- **"Use a CPU profile to find latency problems."** A CPU profile shows where CPU goes; scheduler latency is time *not* running. The execution trace is the tool.

## Interview perspective

Scheduler questions are a Go-shop staple: "explain GMP" (and why P exists — per-core queues and caches without a global lock), "what happens on a blocking syscall?" (P handed off by `sysmon` after ~20 µs, thread stays blocked, thread count grows), "how does Go preempt a tight loop?" (asynchronous preemption via `SIGURG` after 10 ms), "your latency-sensitive goroutine is starved — why?" (oversubscription; preemption guarantees a turn, not a prompt one). Strong answers distinguish throughput tools from latency tools.

## Solution to the prediction

(a) With no competition, the p99 gap is ~2.2 ms for a 1 ms sleep (the platform's timer granularity). (b) With 15 spinners on 16 Ps, p50 barely moves (1.53 ms) but p99 rises to **12 ms** and the max to 46 ms — the heartbeat usually finds a free P and occasionally waits for a preemption. (c) With 64 spinners — 4× oversubscribed — **p50 is 33.8 ms and p99 is 185 ms**: the heartbeat is one of 65 runnable goroutines and must wait its turn. A goroutine that never makes a function call is stopped by **asynchronous preemption**: `sysmon` sees it has run for more than 10 ms and sends `SIGURG` to its thread, whose handler suspends the goroutine at a safe point.

## Summary

- G (goroutine), M (thread), P (scheduling context, `GOMAXPROCS` of them); an M must hold a P to run Go code, which is why `GOMAXPROCS` bounds running goroutines but not threads.
- Each P has a 256-entry local run queue plus a `runnext` slot; `findRunnable` checks the global queue every 61st tick, then `runnext`/local, global, netpoller, then steals half from a randomly chosen P.
- Fairness comes from cooperative preemption at function calls, asynchronous preemption via `SIGURG` after 10 ms, and the 61st-tick rule — which prevent starvation but not latency: measured p50 of 34 ms at 4× oversubscription.
- Blocking syscalls have their P retaken by `sysmon` (~20 µs) so the thread blocks alone; network I/O and timers park goroutines with no thread at all.
- `GOMAXPROCS` is derived from the cgroup quota on Go 1.25+; `schedtrace` shows queue depths and idle Ps, and the execution trace shows per-goroutine *runnable* time — the scheduler-latency number a CPU profile cannot give you.

## Further reading

- [Scalable Go Scheduler Design Doc](https://docs.google.com/document/d/1TTj4T2JO42uD5ID9e89oa0sLKhJYD0Y_kqxDv3I3XMw/edit) — Dmitry Vyukov (design doc, 2012). Why P exists and what it solved; short, and the origin of the model in this chapter.
- [Go's work-stealing scheduler](https://rakyll.org/scheduler/) and [Proposal: Non-cooperative goroutine preemption](https://github.com/golang/proposal/blob/master/design/24543-non-cooperative-preemption.md) — Go design documents (docs). The stealing algorithm and the 1.14 asynchronous-preemption design, including why signals were chosen.
- [`runtime/proc.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/proc.go) — the Go source (source). `schedule`, `findRunnable`, `stealWork`, `sysmon`, and `retake`; the module's source expedition, and readable once you have this chapter's vocabulary.
