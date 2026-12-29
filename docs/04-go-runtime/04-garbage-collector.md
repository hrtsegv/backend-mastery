---
title: "The garbage collector"
description: Tri-colour concurrent marking, write barriers, and the pacer — what actually determines how often the GC runs (allocation rate, not heap size), what GOGC and GOMEMLIMIT trade, how to read a gctrace line, and when the GC is really your problem.
---

# The garbage collector

A service spends 35% of its CPU in the garbage collector and the team's first move is to raise `GOGC`, which works until the container is OOM-killed. Another service has a stable 5 MB live heap and runs 130 garbage collections per second; the team hunts for a memory leak that does not exist. A third sets `GOMEMLIMIT` to its container limit to "prevent OOM kills" and the service becomes 40% slower under load with no kills and no explanation.

Module 02's Chapter 2 measured the GC from outside — what the kernel sees, why RSS is roughly twice the live heap at `GOGC=100`. This chapter is the inside: how the collector works, what the pacer is actually solving for, and the distinction that resolves all three stories — **GC frequency is driven by allocation *rate*, not by live heap size**, and the two knobs trade different things.

:::tip[Predict first]
A program holds 100 MiB of live data and allocates garbage at a steady rate. (1) If you double the *allocation rate* and keep the live heap the same, what happens to the number of GC cycles per second? (2) If you double the *live heap* and keep the allocation rate the same, what happens? (3) `GOGC=400` versus the default: how many times fewer collections, and at what cost? Write down three answers.
:::

## What the collector is

Go's GC is a **concurrent, tri-colour, mark-and-sweep** collector with a **non-moving** heap. Unpacking that, because each word is load-bearing:

- **Mark and sweep**: find everything reachable from the roots (globals, stacks, registers), then reclaim everything else. It does not copy or compact, which is why Go can hand out interior pointers and interoperate with C, and why the heap can fragment (in practice the size-class allocator keeps this mild).
- **Tri-colour**: objects are conceptually white (not yet seen), grey (seen, children not yet scanned), or black (seen, children scanned). Marking starts by greying the roots and proceeds until no grey objects remain; whatever is still white is garbage. The invariant that makes this safe concurrently is that **a black object must never point to a white object** without that white object being greyed.
- **Concurrent**: marking runs *while your program runs*, on dedicated GC worker goroutines that target ~25% of `GOMAXPROCS`. This is what keeps pauses short.
- **Non-generational**: Go does not have a young/old generation split. (Escape analysis, Chapter 3, is the compensating mechanism — many short-lived objects never reach the heap at all.)

**How the marking is ordered changed in Go 1.26.** The colours describe *what* must be marked, not the order. The classic order follows pointers object by object, so the marker jumps around memory and misses cache constantly. Go 1.26 turns on the **Green Tea** collector by default. When it finds a pointer it marks the object and queues the whole *span* it lives in (an 8 KiB run of same-size objects). By the time that span is scanned, more of its objects have usually been marked, and they are scanned together. The marking rules, the write barrier, the pacer and both knobs below are unchanged; only the memory-access pattern is different, and only for objects of 16 to 512 bytes; larger ones are still marked the classic way. **[Implementation detail]** Go 1.26.6 on 64-bit: `GreenTeaGC` is on in `internal/buildcfg/exp.go`, and the header comment of `runtime/mgcmark_greenteagc.go` explains the design in a page. `GOEXPERIMENT=nogreenteagc` at build time restores the old order.

Because the program mutates pointers while marking runs, the tri-colour invariant needs enforcement. That is the **write barrier**: a small piece of code the compiler emits around pointer writes during the mark phase (`runtime.gcWriteBarrier` in Chapter 1's table) which greys the objects involved so nothing reachable is missed. It is off outside marking and on during it, which is why a program's performance profile differs slightly inside a GC cycle.

The **pauses** — the stop-the-world moments — are short and bounded: two of them per cycle (starting marking and terminating it), each typically tens to a few hundred microseconds. Measured across 641 cycles in `projects/labs/04-go-runtime/gclab`:

```
GC cycles:        641  (128.2 per second)
pause total:      57.286ms  (mean 89µs per cycle)
```

**89 µs per cycle, for both pauses together.** Go's GC has not had multi-millisecond stop-the-world pauses since 1.8; if your latency problem is attributed to "GC pauses", measure before believing it — the more likely mechanisms are *assist* (below), scheduler latency (Chapter 5), or simply allocation cost.

## The pacer: what triggers a cycle

A collection starts when the heap reaches a **goal**. With `GOGC=100` (the default), the goal is set so the heap grows to **twice the live heap** measured at the end of the previous cycle: `goal = live × (1 + GOGC/100)`. `GOGC=400` means five times; `GOGC=50` means one and a half. Since Go 1.18 the formula also counts the other things a cycle has to scan, goroutine stacks and global variables: `goal = live + (live + stacks + globals) × GOGC/100`. With 100 MiB of live heap the difference is nothing. With a 10 MiB heap and 100,000 goroutines holding 400 MiB of stacks it's everything: the goal is 420 MiB, not 20.

Confirmed in the trace — 100 MiB live, `GOGC=100`:

```
heap: live≈133 MiB  goal=205 MiB
```

(`live` reads 133 and not 100 because it's what the last cycle *marked*, and that includes everything allocated while marking was running. The goal was set one cycle earlier, from about 102 MiB.)

Now the consequence that resolves the second opening story. The *goal* depends on live heap. But **how often you reach the goal depends on how fast you allocate.** With a fixed 100 MiB live heap and a fixed goal of ~200 MiB, the program must allocate ~100 MiB of garbage to trigger each cycle — so the cycles per second is (allocation rate) ÷ (goal − live). Measured, same 100 MiB live heap, three allocation rates:

```
garbage= 4 KiB/iter:   7030 MiB/s allocated →  71.8 GC/s
garbage= 64 KiB/iter: 10944 MiB/s allocated → 109.1 GC/s
garbage=1024 KiB/iter: 15610 MiB/s allocated → 152.3 GC/s
```

GC frequency tracks the allocation rate, at a constant live heap. **A service doing 130 collections a second does not have a memory leak; it has a high allocation rate** — and the fix is Chapter 3's list (pre-size, stop boxing, reuse buffers), not a hunt for retained objects. This is the single most useful diagnostic distinction in Go performance work: *live heap* determines how much memory you use; *allocation rate* determines how much CPU the GC costs.

## `GOGC` and `GOMEMLIMIT`: two different trades

Measured across settings, same workload (100 MiB live, steady garbage), and the whole trade-off is visible in four rows:

| Setting | GC cycles/s | GC CPU | heap goal | `Sys` (total from OS) |
|---|---|---|---|---|
| `GOGC=50` | 243 | 1.7% | 153 MiB | 381 MiB |
| `GOGC=100` (default) | 129 | 1.3% | 205 MiB | 380 MiB |
| `GOGC=400` | **29** | 0.4% | 509 MiB | 746 MiB |
| `GOMEMLIMIT=150MiB` | **309** | 2.3% | 140 MiB | **228 MiB** |

**`GOGC` trades memory for CPU.** Raising it to 400 cut collections 4.4× (129 → 29/s) and GC CPU 3× — for roughly double the memory (380 → 746 MiB). That is the correct knob when you have memory to spare and the GC is costing CPU, and it is the answer to the first opening story *only if* the container has the headroom — which it did not, hence the OOM kill.

**`GOMEMLIMIT` trades CPU for memory.** It is a *soft limit on the runtime's total memory*: as the heap approaches it, the pacer sets goals more aggressively, collecting more often to stay under. At 150 MiB against a 100 MiB live heap it kept `Sys` at 228 MiB — the smallest footprint in the table — by running **309 collections a second** and spending nearly twice the GC CPU. That is the third opening story exactly: the limit was doing its job, and its job costs CPU. (228 is more than 150, and still the limit wasn't broken. `Sys` counts every byte the runtime ever took from the OS, including memory it has given back; the limit applies to what it still holds, `Sys − HeapReleased`.)

Set too close to the live heap, this becomes a **death spiral**: the collector runs continuously and never recovers space, because there is no garbage to collect — only live data. Go protects against total collapse with a **GC CPU limiter** that caps the collector at roughly 50% of CPU (**[Implementation detail]**), so the program keeps running at half speed rather than stopping. The price is that the limit is *soft*: once the CPU limiter is active, the heap may grow past `GOMEMLIMIT`, and the OOM kill you wanted to prevent can still happen, after a long stretch at half speed. That can be the worse outage of the two.

The operational guidance, which Module 02 stated from outside and this chapter can now justify:

- Set **`GOMEMLIMIT` to ~80–90% of the container limit** as a backstop against OOM kills, leaving room for non-heap memory (goroutine stacks — Chapter 3, cgo, the binary).
- Leave **`GOGC` at its default** unless measurement says otherwise; raise it when GC CPU is high and memory is available; there is also the `GOGC=off` + `GOMEMLIMIT` combination, where the limit alone paces the collector — useful for batch jobs with a known memory budget.
- **Alert on GC CPU fraction** (`/cpu/classes/gc/total:cpu-seconds` via `runtime/metrics`). A limit that is too tight shows up here long before it shows up as an outage.

One caveat the measurements make visible: all the GC CPU fractions above are low (0.4–2.3%), for two reasons. The live heap is a hundred 1 MiB byte slices with no pointers in them, which is almost free to mark; a heap full of small linked objects costs far more. And the workload was single-threaded on a 16-core machine, so the collector had 15 idle cores. Running the same program twice on a Ryzen 7 5800U with Go 1.26.6 gave **0.4% at `GOMAXPROCS=16` and 0.8% at 2**, at the same allocation rate and the same 76 cycles a second: the GC's cost is a share of the CPU you actually have, so a container with 2 CPUs feels GC pressure far more than a benchmark on a workstation. Measure GC cost where it will run.

## Reading a `gctrace` line

`GODEBUG=gctrace=1` prints one line per cycle, and being able to read it is the fastest GC diagnosis there is:

```
gc 235 @2.021s 0%: 0+2.2+0 ms clock, 0+0/0/0+0 ms cpu,
    200->225->125 MB, 204 MB goal, 0 MB stacks, 0 MB globals, 16 P
```

Field by field:

| Field | Meaning |
|---|---|
| `gc 235` | cycle number |
| `@2.021s` | time since program start |
| `0%` | **cumulative** share of CPU spent on GC since start — the number to watch |
| `0+2.2+0 ms clock` | wall-clock: STW sweep-termination + concurrent mark + STW mark-termination |
| `0+0/0/0+0 ms cpu` | CPU time: STW + (assist / background / idle marking) + STW |
| `200->225->125 MB` | heap **at start** → **at end** → **live after** — the third number is the live heap |
| `204 MB goal` | the goal the pacer had set for this cycle |
| `16 P` | `GOMAXPROCS` |

What to look for: the **`0%`** field climbing (GC is costing real CPU); the third heap number (**live**) growing cycle over cycle (a genuine leak, as opposed to a high allocation rate, which shows as frequent cycles with stable live heap); the **assist** figure in the CPU group being non-zero (below); and the goal tracking live × (1+GOGC/100) as expected — if it does not, `GOMEMLIMIT` is binding.

In the trace above, the cycle started at 200 MB, the heap reached 225 MB while marking ran (the program kept allocating), and 125 MB was counted as live. The 204 MB goal was set by the *previous* cycle, which had marked about 102 MB: 102 × 2 = 204. Why 125 and not 100 this time? Objects allocated while marking is in progress are born black, so the 25 MB allocated during this cycle counts as live until the next one. The next goal will be computed from 125.

## Assist: when your goroutines do the GC's work

The first mechanism that turns GC pressure into *latency* rather than throughput cost. If a program allocates faster than the background collector can mark, the runtime makes the *allocating goroutine* do proportional marking work before its allocation is granted — **mark assist**. Your request handler stops handling and marks the heap for a while.

This is why a service with a high allocation rate sees p99 latency spikes that do not correspond to the (89 µs) pauses: the time is assist, charged to whichever goroutine happened to allocate. It appears in the `gctrace` CPU field as the first number in the `0/0/0` group, in the execution trace (Chapter 5) as `MARK ASSIST` spans on your goroutines, and in a CPU profile as `runtime.gcAssistAlloc`. The fix is always the same: allocate less (Chapter 3), or give the collector more headroom (`GOGC`) so it is not perpetually behind.

The second mechanism is plainer and gets less attention. While a cycle marks, a quarter of the Ps belong to the collector. Marking 100 MiB of byte slices takes 2 ms and nobody notices; marking 600 MiB of small linked objects takes several hundred. If the service needs more than three quarters of its CPU in that time, requests queue for the whole phase and the queue drains only after it. So the p99 depends on three things: how long one mark phase is (live heap and pointer density), how much spare CPU there is, and how often it happens (allocation rate). Raising `GOGC` changes only the third. You'll work through a measured case in this module's [checkpoint](12-checkpoint.md).

## When the GC is actually your problem

Given all of the above, a short decision procedure — because "it's the GC" is the most over-diagnosed cause in Go performance work:

1. **Is GC CPU actually high?** Read `/cpu/classes/gc/total:cpu-seconds` or `gctrace`'s cumulative percentage. Under ~5% it is not your problem; above ~20% it certainly is.
2. **Frequent cycles with a flat live heap** → allocation rate. Fix with Chapter 3's list; a heap *profile* (`-alloc_objects`, Chapter 11) names the call site.
3. **Live heap growing cycle over cycle** → a real leak (or a cache without a bound). Use `-inuse_objects` to find what is retained.
4. **Latency spikes rather than throughput loss** → assist, a long mark phase without spare CPU, or scheduler latency (Chapter 5). The execution trace distinguishes them.
5. **Big live heap, high scan cost** → pointer density. A `[]Item` of 10 million items is one object to scan; a `[]*Item` is 10 million. Chapter 2's point, and the reason large caches sometimes restructure to index-based storage.

## Experiment

The claim under test: *allocation rate drives GC frequency at constant live heap; `GOGC` trades memory for CPU; `GOMEMLIMIT` trades CPU for memory.*

```bash
cd projects/labs
go build -o /tmp/gclab ./04-go-runtime/gclab
/tmp/gclab                                   # default
GOGC=400 /tmp/gclab ; GOGC=50 /tmp/gclab     # the memory/CPU trade
GOMEMLIMIT=150MiB /tmp/gclab                 # the CPU/memory trade
/tmp/gclab -garbage 4 ; /tmp/gclab -garbage 1024   # rate drives frequency
GOMAXPROCS=2 /tmp/gclab                      # GC cost as a share of a small CPU budget
GODEBUG=gctrace=1 /tmp/gclab -seconds 2 2>&1 | grep '^gc ' | tail -3
```

Predict, then look:

1. Run with `-live 400 -garbage 64` (four times the live heap, same allocation rate). Predict the GC cycles per second before running. Does quadrupling the live heap quarter the frequency, and why? (The goal grows with live, so more garbage is needed per cycle.)
2. Set `GOMEMLIMIT=110MiB` with `-live 100` — a limit barely above the live heap. What happens to GC CPU and throughput? Find the CPU limiter in action.
3. Run `GOGC=off GOMEMLIMIT=300MiB`. What paces the collector now, and how does the cycle count compare to `GOGC=100`?
4. Take a `gctrace` line from your own service and read every field aloud. Is the live number stable? Is the cumulative percentage climbing?

## Exercises

1. **Debugging.** A service does 200 GC cycles per second with a live heap that has been flat at 5 MB for a week. Is this a leak? Name the metric that settles it, the likely cause, and three fixes in order of leverage.
2. **Estimation.** A service has a 2 GB live heap, `GOGC=100`, and a 6 GB container limit. Compute the heap goal and the expected peak. Choose `GOMEMLIMIT` and justify it. What would you alert on to catch the limit being too tight?
3. **Reasoning.** Explain why raising `GOGC` reduces GC CPU but does not reduce the *cost per cycle*, and why a program with a very high allocation rate and a tiny live heap can still be GC-bound.
4. **Reading.** In `runtime/mgcpacer.go`, find where the heap goal is computed from `GOGC` and the live heap, and where `GOMEMLIMIT` enters. Write a paragraph on what the pacer is solving for.

## Common misconceptions

- **"Frequent GCs mean a memory leak."** They mean a high allocation rate. A leak shows as the *live* heap growing cycle over cycle.
- **"GC pauses cause our latency spikes."** Both pauses of a cycle together took ~89 µs (measured). Latency spikes from GC are usually *assist* — your goroutine doing mark work — or requests queueing for a P while the collector uses a quarter of them.
- **"Raise `GOGC` to fix GC CPU."** It works, and it costs memory proportionally — which is an OOM kill if the container cannot afford it.
- **"`GOMEMLIMIT` prevents OOM kills for free."** It prevents them by spending CPU; set too tight it makes the service GC-bound at up to ~50% of CPU.
- **"GC cost measured on my laptop transfers to production."** GC CPU is a share of available CPU; the same workload cost 0.4% at `GOMAXPROCS=16` and 0.8% at 2.

## Interview perspective

GC questions separate the folklore from the measured: "how does Go's GC work?" (concurrent tri-colour mark-sweep, non-moving, write barriers, ~25% of GOMAXPROCS), "what triggers a collection?" (the heap goal — live × (1+GOGC/100) — reached by allocating), "your service is spending 30% CPU in GC, what do you do?" (allocation rate first, heap profile by `alloc_objects`, then `GOGC` if memory allows), "what does `GOMEMLIMIT` do?" (soft limit paced by more frequent collection — trades CPU for memory). Naming *assist* as the latency mechanism is a strong signal.

## Solution to the prediction

(1) Doubling the **allocation rate** at constant live heap roughly **doubles** the GC cycles per second — measured 71.8 → 152.3 per second as the rate went from 7.0 to 15.6 GiB/s. (2) Doubling the **live heap** at a constant allocation rate *reduces* frequency, because the goal grows with the live heap (goal = live × 2 at `GOGC=100`), so more garbage must accumulate per cycle. (3) `GOGC=400` gave **4.4× fewer collections** (129 → 29/s) and 3× less GC CPU, at roughly **double the memory** (380 → 746 MiB `Sys`).

## Summary

- Concurrent tri-colour mark-and-sweep, non-moving, non-generational; write barriers maintain the invariant during marking; two short stop-the-world pauses per cycle, 89 µs together on average here.
- A cycle triggers when the heap reaches `goal = live × (1 + GOGC/100)`; therefore **allocation rate determines frequency** (measured 71.8 → 152.3 cycles/s across rates at a constant live heap) while **live heap determines footprint**.
- `GOGC` trades memory for CPU (400 → 4.4× fewer cycles for ~2× memory); `GOMEMLIMIT` trades CPU for memory (150 MiB → smallest footprint, 309 cycles/s, 2.3% GC CPU) and is capped by a ~50% GC CPU limiter rather than being allowed to spiral.
- Read `gctrace`: cumulative GC%, the `start->end->live` triple (live is the leak signal), the goal, and the assist figure; assist — your goroutines doing mark work — is a usual cause of GC-attributed latency spikes; a long mark phase without spare CPU is the other.
- GC cost is a share of available CPU: the same workload cost 0.4% at `GOMAXPROCS=16` and 0.8% at 2. Measure where it runs.

## Further reading

- [A Guide to the Go Garbage Collector](https://go.dev/doc/gc-guide) — go.dev/doc/gc-guide (docs). The authoritative explanation of the pacer, `GOGC`, `GOMEMLIMIT`, and the CPU limiter, with interactive diagrams; read it entirely after this chapter.
- [Getting to Go: The Journey of Go's Garbage Collector](https://go.dev/blog/ismmkeynote) — Rick Hudson (talk/article, 2018). How Go got to sub-millisecond pauses and what was traded to do it; the design rationale behind the concurrent non-generational choice.
- [`runtime/mgc.go` and `runtime/mgcpacer.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/mgcpacer.go) — the Go source (source). The mark phases and the pacer's goal computation; the natural expedition after reading the guide.
