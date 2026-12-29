---
title: "Virtual memory"
description: Pages, page faults, and the TLB; what RSS, virtual size, and "memory usage" actually measure; why a Go heap of 100 MB is 200 MB of resident memory; and what GOGC and GOMEMLIMIT do to the number the kernel sees.
---

# Virtual memory

A service is OOM-killed at its 1 GB container limit. Its heap profile, taken a minute earlier, shows 400 MB. The team doubles the limit; it is killed again at 2 GB a month later. Nobody has asked what the kernel is counting, what the Go runtime is asking the kernel for, or what the gap between "the heap" and "the process" is made of.

Memory is the resource with the most layers of indirection between what your program does and what the machine does: a `make([]byte, n)` becomes a runtime request for address space, which becomes page-table entries, which become physical pages only when touched, which are accounted to the process and to its cgroup, which are reclaimed or swapped or killed under pressure. This chapter walks the layers with measurements at each, so that "memory usage" becomes a question you can answer precisely — and so that the OOM kill in the opening story stops being a mystery.

:::tip[Predict first]
A Go program does `buf := make([]byte, 1<<30)` — one gibibyte — and then does nothing with it. By how much does its resident memory (RSS) grow? Then it writes one byte to every 4 KiB of the slice. Now how much? Roughly how long does the second step take? And: a program keeps 100 MiB of live data and allocates garbage continuously. With default settings, what RSS does the kernel report — 100 MB, 150 MB, 200 MB, 400 MB?
:::

## Pages, page tables, and the TLB

Every address your program uses is **virtual**. The CPU translates it to a physical address through **page tables** maintained by the kernel, one table per address space, mapping fixed-size **pages** — 4 KiB on x86-64 by default — to physical page frames. The translation for a recently used page is cached in the **TLB** (translation lookaside buffer); a miss costs a **page walk** through several levels of table (four on x86-64, five with the largest address spaces), which is itself several dependent memory accesses. Module 01's ladder measured the consequence: a random access over a large working set costs 200–300 ns instead of the 100 ns folklore, because the TLB covers only a few megabytes with 4 KiB pages.

**Huge pages** — 2 MiB on x86-64 — exist to widen that coverage: one TLB entry maps 512× the memory. Linux can back anonymous memory with them automatically (*transparent huge pages*, THP; `/sys/kernel/mm/transparent_hugepage/enabled` is `always`, `madvise`, or `never`), at the cost of memory waste when a large page is sparsely used and latency spikes when the kernel compacts memory to find contiguous 2 MiB regions. Whether a Go heap benefits depends on the workload and the Go version — the runtime's use of `madvise` hints for huge pages has changed several times (**[Implementation detail]**; check the release notes for the version you run before assuming anything). Databases and JVMs care a great deal; for most Go services, the honest answer is "measure with THP on and off".

## Demand paging: reserving is not using

Allocating memory reserves *address space*. Physical pages are assigned on first touch, by a **page fault**: the CPU traps to the kernel, the kernel finds or zeroes a page frame, installs the mapping, and resumes the program. A fault on memory that has never been touched is a **minor fault** (no I/O); a fault that must read the page from disk — a swapped-out page, or a file-backed page not in cache — is a **major fault** and costs a disk read.

Measured, from `projects/labs/02-operating-systems/vmem`:

```
start                                VmSize   1227204 kB   VmRSS      2440 kB   minor faults      263
after make([]byte, 1 GiB)            VmSize   2277764 kB   VmRSS      4156 kB   minor faults      670
    (touching every page took 887.747196ms)
after touching every page            VmSize   2277764 kB   VmRSS   1052820 kB   minor faults   262952
    (touching every page again took 25.14265ms)
after touching every page again      VmSize   2277764 kB   VmRSS   1052888 kB   minor faults   262971
after release + GC + FreeOSMemory    VmSize   2278148 kB   VmRSS      4248 kB   minor faults   263070
```

Read the rows. `make([]byte, 1<<30)` grew the **virtual size** by 1 GiB and the **resident size** by under 2 MiB — the runtime asked the kernel for address space, and the kernel promised it, and nothing was paid. Touching one byte per page produced 262,144 minor faults (1 GiB ÷ 4 KiB), 1 GiB of RSS, and took **888 ms — about 3.4 µs per page**, most of it the kernel zeroing 4 KiB per fault. The second pass over the same pages, now mapped, took 25 ms. And releasing the slice, running the GC, and calling `debug.FreeOSMemory` dropped RSS back to 4 MiB: the runtime told the kernel the pages were no longer needed, and the kernel took them — while the virtual size stayed at 2.2 GiB, because address space is cheap and the runtime keeps it for reuse.

Three consequences:

**Allocating is cheap; first use is not.** A freshly started service that allocates a large buffer pool will pay the page-fault cost on its first requests, not at allocation. "Warm-up" is partly this. Pre-touching memory at startup is a real technique for latency-sensitive services.

**RSS is what you touched, not what you asked for.** Virtual size (`VmSize`, `VIRT` in `top`) is nearly meaningless for a Go program — it includes reserved-but-untouched heap arenas, thread stacks, and mappings the runtime holds in reserve. Resident size (`VmRSS`, `RES`) is what is actually occupying page frames. Neither is "what the program needs"; both are "what the kernel is currently providing".

**RSS goes down only when someone gives pages back.** Freed memory in a Go program is reused by the runtime for the next allocation; it is returned to the kernel by the background **scavenger**, gradually, with `madvise(MADV_DONTNEED)` — after which the pages leave RSS and the next touch faults them in again (**[Implementation detail]**, Go's default on Linux since 1.16; earlier versions used `MADV_FREE`, under which RSS did not visibly shrink until the kernel needed the memory, confusing a generation of dashboards).

## What RSS is made of

`/proc/<pid>/status` reports the totals; `/proc/<pid>/smaps` and its summary `smaps_rollup` break them down by mapping. For a Go service, resident memory is:

| Component | Where it shows | Notes |
|---|---|---|
| Heap arenas: live objects plus GC headroom plus not-yet-scavenged free spans | anonymous mappings | The large one; below |
| Goroutine stacks | anonymous | 2 KiB initial each, grow by copying; 100k goroutines ≈ hundreds of MB |
| Runtime metadata: GC bitmaps, span structures, `mcache`s | anonymous | A few percent of the heap |
| Thread stacks and per-thread structures | anonymous | Small resident, large virtual (Chapter 6 measured ~12 MB of virtual size per thread) |
| The binary's code and read-only data | file-backed, shared | Only the pages executed |
| `mmap`ed files, if any | file-backed | Counted in RSS while resident; also in the page cache |
| C memory from cgo | anonymous | Invisible to Go's heap accounting entirely |

`RSS` counts shared pages fully in every process that maps them; **PSS** (proportional set size, in `smaps_rollup`) divides them among sharers and is the honest number for "how much would be freed if this process died"; **USS** (unique set size) counts only private pages. For a statically linked Go binary running alone, all three are close.

## The Go heap versus the kernel's view

Now the number in the opening story. The Go garbage collector does not run continuously; it runs when the heap reaches a **target**, then lets the heap grow to the next target. With the default `GOGC=100`, the target is *twice the live heap* after the last collection: a program with 100 MiB of live data will grow to ~200 MiB of heap before collecting, repeatedly. Measured — 100 MiB of live data, garbage allocated as fast as possible, sampled every half second:

```
=== GOGC=100 (default) ===
       t  HeapAlloc  HeapInuse    HeapSys        Sys      VmRSS    GCs
    0.5s      201 MB      201 MB      219 MB      225 MB      210 MB     51
    1.0s      188 MB      188 MB      219 MB      225 MB      212 MB    108
    2.0s      131 MB      131 MB      219 MB      225 MB      214 MB    226
    4.5s      198 MB      198 MB      223 MB      229 MB      212 MB    511

=== GOGC=400 ===
    0.5s      344 MB      344 MB      531 MB      538 MB      507 MB     11
    3.0s      487 MB      487 MB      655 MB      663 MB      531 MB     83
    4.5s      359 MB      359 MB      655 MB      663 MB      540 MB    126

=== GOMEMLIMIT=150MiB ===
    0.5s      111 MB      111 MB      163 MB      169 MB      139 MB    118
    2.0s      130 MB      130 MB      171 MB      177 MB      139 MB    568
    4.5s      105 MB      106 MB      171 MB      177 MB      138 MB   1308
```

Read `HeapAlloc` (bytes in live-or-not-yet-collected objects), `HeapInuse` (bytes in spans that hold at least one object), `HeapSys` (address space the runtime has obtained for the heap), and `VmRSS` (what the kernel has resident). With 100 MiB live and `GOGC=100`, **RSS sits at 210 MB** — the heap oscillates between 100 and 200 as garbage accumulates and is collected, and the runtime keeps the whole 200 MiB resident because it will need it again in a few milliseconds. With `GOGC=400`, the target is five times the live heap and **RSS is 530 MB**. In both cases the "heap profile" a developer takes shows ~100 MB of live objects, and the kernel — and the cgroup limit — sees twice or five times that.

That is the opening story: a 400 MB live heap with `GOGC=100` is an 800 MB heap at the top of each cycle, plus stacks, plus metadata, plus whatever cgo allocated, plus — as Chapter 10 shows — page cache that the cgroup also counts. A 1 GB limit was never enough, and doubling it to 2 GB merely moved the problem to the next growth in live data.

`GOMEMLIMIT` changes the contract: it is a **soft limit on the runtime's total memory** (heap, stacks, metadata — everything the runtime manages, but not cgo), and as memory approaches it the collector runs more often to stay under. With `GOMEMLIMIT=150MiB`, **RSS stays near 135–140 MB** — but look at the last column: **1,308 collections in five seconds** against 511 at the default. The limit was met by spending CPU on garbage collection. Set too close to the live heap, the collector would run continuously; the runtime protects against a complete death spiral by capping GC's share of CPU (around 50%, **[Implementation detail]**), which means the program keeps running but at half speed, which is a different kind of outage. Module 04 covers the pacer; the operational rule follows now:

> In a container, set `GOMEMLIMIT` to roughly 80–90% of the memory limit (leaving room for cgo, stacks the runtime does not count against it, and the kernel's own accounting), keep `GOGC` at its default so the collector is not fighting the limit under normal load, and alert on GC CPU share. Go does not set `GOMEMLIMIT` from the cgroup limit by itself (**[Implementation detail]**, verified on Go 1.26 with the `memlimit` experiment: inside a 256 MiB container the runtime reports a limit of `MaxInt64`; it does set `GOMAXPROCS` from the CPU quota since 1.25 — Chapter 10).

## Overcommit and the OOM killer

Because reserving address space is free, the kernel routinely promises more memory than exists — **overcommit**. `vm.overcommit_memory` selects the policy: `0` (heuristic, the default: refuse only absurd requests), `1` (always allow), `2` (strict accounting against RAM plus swap). Under the default, an allocation almost never fails; the failure is deferred to the moment the promise cannot be kept, when a page fault finds no free frame and the kernel cannot reclaim one. Then the **OOM killer** chooses a process — by default the one with the largest resident footprint, adjusted by `/proc/<pid>/oom_score_adj` — and sends it `SIGKILL`. The process gets no chance to react; `dmesg` records the kill; a container's supervisor reports exit code 137.

Two scopes. The **system** OOM killer runs when the whole machine is out; the **cgroup** OOM killer runs when a cgroup hits `memory.max`, and kills within the cgroup — which in a container with one process means the container dies. Chapter 10 measures the cgroup version, including the part where the page cache counts toward the limit but is reclaimed before anything is killed, and the part where swap silently doubles the effective limit.

The design lesson: in a system that overcommits, **"allocation succeeded" means nothing**, and the only defence against being killed is to bound your own footprint — `GOMEMLIMIT`, bounded caches and queues, bounded concurrency — and to observe RSS against the limit rather than the heap profile against nothing.

## Swap, briefly

Swap lets the kernel move anonymous pages to disk under pressure, trading a major fault (a disk read, ~100 µs on SSD, ~10 ms on disk) for freed RAM. For a latency-sensitive service it converts a memory limit into unpredictable latency and is usually disabled — Kubernetes nodes run without swap by default, and `memory.swap.max` in cgroup v2 can be set to zero per container. Watch `vmstat`'s `si`/`so` columns; anything nonzero on a service host is a problem in progress.

## Experiment

The claim under test: *address space is free until touched; RSS is roughly twice the live heap at the default GOGC; GOMEMLIMIT trades CPU for memory.*

```bash
go run ./02-operating-systems/vmem
go build -o /tmp/hr ./02-operating-systems/heapvsrss
/tmp/hr; GOGC=400 /tmp/hr; GOMEMLIMIT=150MiB /tmp/hr; GOGC=off GOMEMLIMIT=150MiB /tmp/hr
docker run --rm --memory=256m ... go run ./02-operating-systems/memlimit   # does the runtime know the cgroup limit?
```

Predict, then change:

1. In `vmem`, touch only every 8 KiB instead of every 4 KiB. How do RSS and the fault count change? Now every 2 MiB. If your kernel has THP set to `always`, the numbers may surprise you; check `AnonHugePages` in `/proc/self/smaps_rollup`.
2. In `heapvsrss`, raise the live set to 500 MiB and run with `GOMEMLIMIT=550MiB`. Watch the GC count. Then `GOMEMLIMIT=520MiB`. At what point does the program become GC-bound, and how would you detect that in production?
3. Run `heapvsrss` under `GODEBUG=gctrace=1` and correlate the trace lines with the RSS samples.
4. Take a real service's `VmRSS`, its Go heap `HeapAlloc` from `/debug/pprof/heap` or runtime metrics, and its `GOGC`. Does the ratio match what this chapter predicts? If RSS is much higher, find out which row of the RSS table above is responsible — `smaps_rollup` will tell you.

## Exercises

1. **Estimation.** A service holds 2 GB of live heap, runs at `GOGC=100`, has 50,000 goroutines with average 8 KiB stacks, and links a C library that allocates 300 MB. Estimate its RSS. What container limit and `GOMEMLIMIT` would you set?
2. **Debugging.** A service's RSS climbs slowly over days while its heap profile is flat. List four candidate causes, ordered by likelihood, and the file or tool that confirms each.
3. **Design.** A cache service wants to use "all available memory" for entries. Design its memory management: what to set, what to bound, what to measure, and what happens at the limit. Include the failure mode of getting it wrong in each direction.
4. **Reasoning.** `debug.FreeOSMemory` dropped RSS from 1 GiB to 4 MiB in the experiment. Why does the runtime not do this eagerly after every collection? What would it cost, using the page-fault numbers measured above?
5. **Reading.** In `runtime/mgcpacer.go`, find how the heap goal is computed from `GOGC` and the live heap, and where `GOMEMLIMIT` enters the calculation. One paragraph on each.

## Common misconceptions

- **"The heap profile shows what the process uses."** It shows live objects at a sample. The process uses roughly twice that at default `GOGC`, plus stacks, metadata, and non-Go memory.
- **"Virtual size matters."** For a Go program it is mostly reservation. Watch RSS, and watch it against the limit.
- **"Freed memory goes back to the OS."** Eventually, gradually, via the scavenger; and it comes back into RSS when reused. A sawtooth RSS is normal; a ratchet is a leak.
- **"`GOMEMLIMIT` prevents OOM kills."** It reduces the runtime's footprint by spending CPU. Set at or below the live heap it makes the service GC-bound; it also does not cover cgo or the page cache the cgroup counts.
- **"Allocation failure is handled by returning an error."** Under overcommit it is handled by the OOM killer, later, with `SIGKILL`.

## Interview perspective

"Your container is being OOM-killed but the heap looks fine — what's going on?" is a question with a precise answer: GC headroom, stacks, metadata, cgo, page cache accounting, and the mismatch between a soft runtime limit and a hard kernel one. Strong candidates name `GOGC`'s doubling and `GOMEMLIMIT`'s CPU cost unprompted and know that RSS is the number that matters. Weak candidates suggest raising the limit.

## Solution to the prediction

After `make` alone: **RSS grows by about 2 MiB** (the runtime's own metadata for the new heap; page tables are not counted in RSS), not 1 GiB. After touching every 4 KiB: **RSS grows by 1 GiB**, in 262,144 minor faults taking **about 0.9 seconds** (~3.4 µs each, dominated by zeroing). With 100 MiB live at default settings: **RSS ≈ 200 MB**, because `GOGC=100` lets the heap double before each collection; `GOGC=400` would make it ~500 MB.

## Summary

- Virtual addresses are translated through page tables cached in the TLB; 4 KiB pages limit TLB reach; huge pages widen it at a cost.
- Allocation reserves address space; first touch faults pages in (~3–4 µs per 4 KiB page); RSS is what was touched; freed pages leave RSS only when the scavenger returns them.
- A Go process's RSS is heap (live × (1 + GOGC/100)) + stacks + metadata + cgo + mapped files; the heap profile shows only the live part.
- `GOMEMLIMIT` bounds the runtime's memory softly by collecting more often; set it at 80–90% of the container limit and watch GC CPU.
- Overcommit means allocation always succeeds and the OOM killer decides later; bound your footprint and observe RSS against the limit.

## Further reading

- [A Guide to the Go Garbage Collector](https://go.dev/doc/gc-guide) — go.dev/doc/gc-guide (docs). The authoritative description of `GOGC`, `GOMEMLIMIT`, the heap goal, and the GC CPU limiter, with interactive diagrams; required before Module 04.
- [What Every Programmer Should Know About Memory](https://www.akkadia.org/drepper/cpumemory.pdf), sections 3–4 — Ulrich Drepper (paper, 2007). Page tables, the TLB, and why huge pages exist.
- [Linux `proc(5)` manual page](https://man7.org/linux/man-pages/man5/proc.5.html), the sections on `/proc/[pid]/status`, `/proc/[pid]/smaps`, and `/proc/[pid]/oom_score_adj` (docs). The definitions of every number this chapter used.
