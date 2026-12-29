---
title: "Numbers every backend engineer should know"
description: The latency and throughput ladder from a CPU cache to a cross-region round trip, measured on your own machine, and what each rung means for the systems you design.
---

# Numbers every backend engineer should know

A team adds a cache in front of a computation to make an endpoint faster. The endpoint gets slower. The computation took 40 µs; the cache lookup is a round trip to a Redis node in another availability zone, which costs 600 µs. Nobody ran the numbers, because nobody had them.

Every design decision is, underneath, an arithmetic claim: that one path is faster than another, that a resource will not saturate, that a round trip is affordable. You cannot make those claims — or catch other people's wrong ones — without a working table of how long things take. This chapter gives you that table, then has you measure it on your own hardware, because the numbers you measure yourself are the ones you will trust and remember.

:::tip[Predict first]
Order these from fastest to slowest, and estimate the ratio between the fastest and the slowest: (a) an uncontended `sync.Mutex` lock and unlock, (b) a system call, (c) a random read from main memory, (d) a goroutine switch, (e) a TCP round trip over loopback, (f) a 4 KiB write followed by `fsync` on a laptop SSD, (g) a network round trip within one datacenter. Write it down.
:::

## The ladder

These are orders of magnitude, not specifications. Every one is an **[Approximation]** that varies by a factor of two or three across hardware, and some (memory, `fsync`, network) vary by ten. The point is not the digits; it is the *rungs* — which things live on the same rung, and how many rungs apart two things are.

| Operation | Typical (2020s hardware) | Rung |
|---|---|---|
| L1 cache hit | ~1 ns | 1 ns |
| Branch mispredict | ~3–5 ns | |
| L2 cache hit | ~4 ns | |
| L3 cache hit | ~10–20 ns | 10 ns |
| Uncontended atomic increment | ~5–10 ns | |
| Uncontended mutex lock + unlock | ~20–25 ns | |
| Main memory (DRAM) random access, TLB hit | ~80–120 ns | 100 ns |
| Main memory random access, TLB miss | ~200–300 ns | |
| Goroutine switch | ~150–350 ns | |
| System call (trivial) | ~200–600 ns | |
| Compress 1 KB (LZ4/Snappy) | ~1–3 µs | 1 µs |
| Thread context switch (OS) | ~1–5 µs | |
| Send 1 KB over 10 Gbps | ~1 µs (serialization only) | |
| TCP round trip over loopback | ~10–50 µs | 10 µs |
| NVMe SSD random 4 KiB read | ~20–100 µs | |
| Sequential read of 1 MB from DRAM | ~50–200 µs (one core) | 100 µs |
| Round trip within a datacenter / availability zone | ~100–500 µs | |
| `fsync` on a datacenter SSD with power-loss protection | ~50–200 µs | |
| Round trip across availability zones | ~0.5–2 ms | 1 ms |
| `fsync` on a consumer SSD or cloud block device | ~0.5–5 ms | |
| Sequential read of 1 MB from NVMe SSD | ~0.3–1 ms | |
| Cloud block storage (e.g. EBS gp3) random read | ~0.5–2 ms | |
| HDD seek | ~4–10 ms | 10 ms |
| Round trip US East ↔ US West | ~60–80 ms | 100 ms |
| Round trip Europe ↔ US East | ~80–100 ms | |
| Round trip Europe ↔ Southeast Asia | ~150–250 ms | |

Three things to notice before we measure anything.

First, **the ladder spans eight orders of magnitude** — from 1 ns to 100 ms. A design that confuses two rungs is not slightly wrong; it is wrong by a factor of a thousand. That is the difference between a request that takes 1 ms and one that takes 1 s.

Second, **the big gaps are where the design decisions live.** Memory to SSD is ~1000×. Memory to a network round trip is ~1000–5000×. Same-datacenter to cross-region is ~500×. Every cache, every batch, every connection pool, and every "keep it in one region" decision is an attempt to stay on the lower rung.

Third, **the numbers are converging in some places and diverging in others.** SSDs closed most of the gap between disk and network; NVMe random reads are now on the same rung as a datacenter round trip. Meanwhile CPU speed stopped improving much a decade ago while memory latency barely moved, so the cost of a cache miss *in CPU cycles* has grown. These trends are why "put it on local NVMe" became a serious alternative to "put it in a distributed cache", and why memory layout matters more than it did in 2005.

## Measured on one machine

Here is the ladder measured on a laptop with an Intel i7-11850H (8 cores, 24 MB L3), 32 GB of RAM, Windows 11, Go 1.26. (The measurements of Modules 01 to 05 come from this machine, or from a Linux container on it. From Module 06 on, it is a Ryzen 7 5800U with Ubuntu. Each chapter says so.) The program is `projects/labs/01-foundations/ladder`; run it on yours:

```bash
cd projects/labs && go run ./01-foundations/ladder
```

```
operation                                              per op
---------                                              ------
time.Now()                                             6.6 ns
atomic.Int64.Add (uncontended)                         8.6 ns
sync.Mutex Lock+Unlock (uncontended)                  22.8 ns
goroutine switch (unbuffered chan ping-pong)         344.8 ns
syscall: write(1 byte) to the null device            411.5 ns
memory: dependent loads, 16 KiB (L1)                   1.6 ns
memory: dependent loads, 1 MiB (L2/L3)                 9.7 ns
memory: dependent loads, 32 MiB (DRAM)               234.0 ns
memory: dependent loads, 256 MiB (DRAM + TLB misses)     294.9 ns
memory: sequential sum, 256 MiB (5.7 GB/s)             1.4 ns
TCP round trip on loopback (1 byte each way)         47.41 µs
disk: 4 KiB write + fsync (temp file)               807.62 µs
```

Read it against the table. The mutex, atomic, and cache numbers land where the table says. The goroutine switch and syscall are on the 100 ns–1 µs rung as expected (a goroutine switch on Linux is typically faster, ~150–200 ns; Windows scheduling and timers are slower). Loopback TCP is ~47 µs here — on Linux it is usually 10–20 µs. The `fsync` at 0.8 ms is a consumer NVMe drive without power-loss protection going through Windows' `FlushFileBuffers`; the same call on a datacenter drive with a capacitor-backed cache is ten times faster, and on a cloud block device it is often slower.

The line that should surprise you is **DRAM random access: 234 ns**, more than twice the "100 ns" everyone quotes. The 32 MiB working set exceeds the 24 MB L3, so every load goes to DRAM — but it also exceeds what the TLB can map with 4 KiB pages (the L2 TLB on this CPU covers a few megabytes), so most loads also pay a page-table walk. The 256 MiB run is worse still. **The folklore number assumes the address translation is cached; for a large hash table or a big heap it usually is not.** This is not a curiosity: a pointer-chasing data structure (linked list, tree, hash map with chaining, a `map[string]*T` full of pointers) over a working set of a few hundred megabytes runs at roughly 3–4 million dependent accesses per second *per core*, not 10 million. Huge pages exist to fix exactly this, and Module 02 covers them.

The sequential sum is the opposite lesson: 1.4 ns per 8-byte element, 5.7 GB/s on one core, because independent loads let the hardware prefetcher and out-of-order execution overlap hundreds of memory accesses. **Latency and bandwidth are different numbers**; the ladder above is latency. A linear scan through 100 MB costs ~20 ms on one core; a random walk through it costs ~3 s. [Module 16](../16-performance/07-cache-locality.md) builds on this when it discusses data layout.

### How the measurement works

The full program is short and worth reading; this is the core of the memory measurement, which is the only part that needs care:

```go
// benchPointerChase walks a random cyclic permutation of a slice: each load
// depends on the previous one, so the CPU cannot overlap them. The time per
// step is the latency of wherever the working set lives.
func benchPointerChase(bytes int) float64 {
	n := bytes / 8
	next := make([]int64, n)
	perm := rand.Perm(n) // random cycle: perm[i] -> perm[i+1] -> ... -> perm[0]
	for i := range n {
		next[perm[i]] = int64(perm[(i+1)%n])
	}
	runtime.GC()
	const steps = 20_000_000
	idx := int64(0)
	start := time.Now()
	for range steps {
		idx = next[idx]
	}
	sink += idx // keep the result alive so the loop cannot be optimized away
	return perOp(time.Since(start), steps)
}
```

Two details matter. The walk follows a *random cycle*, so the next address is unpredictable and every load must wait for the previous one to finish — that is what makes it measure latency rather than bandwidth. And the final `idx` is stored to a package-level variable; without that, a compiler is entitled to notice the loop computes nothing observable and delete it. The chapter on the lab returns to this trap.

The rest of the program is the same pattern: a tight loop, a fixed count, a sink. It is deliberately *not* a benchmark in the `testing.B` sense — no warm-up, no repetitions, no statistics. It is a measurement to get the rung right, and for that purpose it is fine. When you need to compare two implementations that differ by 10%, you need the tools from the lab chapter; when you need to know whether something costs 100 ns or 100 µs, this is enough.

## Throughput numbers

Latency tells you how long one thing takes. Capacity questions need throughput, and the two are linked by Little's Law (next chapter but one). A second table, also **[Approximation]**, all for a single machine unless stated:

| Resource | Rough capacity | Notes |
|---|---|---|
| One CPU core | ~10⁹ simple operations/s | A "simple operation" is an add; a hash-map lookup that misses cache is ~100–300 of them |
| One core, DRAM sequential | ~5–20 GB/s | Whole socket, all channels: 50–200 GB/s |
| 1 / 10 / 25 / 100 Gbps NIC | 125 MB/s / 1.25 GB/s / 3.1 GB/s / 12.5 GB/s | Divide by message size for messages/s; 10 Gbps ≈ 1.2 M × 1 KB messages/s, before protocol overhead |
| NVMe SSD, random 4 KiB reads | 300k–1M IOPS | With enough parallelism (queue depth); one at a time you get 1/latency ≈ 10–50k |
| NVMe SSD, sequential | 2–7 GB/s | |
| HDD | 100–200 IOPS; 150–250 MB/s sequential | Random I/O on spinning disks is where most "the database is slow" stories come from |
| Cloud block volume (gp3-class) | 3,000 IOPS / 125 MB/s baseline, provisionable higher | Check the provider's current numbers; they change |
| `fsync`-bound durable commits, one disk, one at a time | ~1,000/s (1 ms fsync) to ~10,000/s (100 µs fsync) | Group commit batches many commits per fsync; Module 07 |
| Go `net/http`, trivial handler | ~50–150k req/s on 8 cores | Real handlers: hundreds to a few thousand req/s per core, dominated by what they call |
| PostgreSQL, indexed point reads | ~10–50k QPS | Writes: bounded by fsync and lock behavior; ~5–20k TPS is common |
| Redis, simple GET/SET | ~100k ops/s per instance; ~1M pipelined | Single-threaded command execution |
| Kafka broker | hundreds of MB/s in and out | Bounded by disk sequential bandwidth and network, not by message count |

Use these as sanity checks, not as design inputs. A design that needs 200k durable writes per second on one PostgreSQL primary with one disk is not going to work, and you should know that from the table before anyone builds a prototype.

## What the numbers mean for design

The ladder turns into design rules once you take ratios.

**Round trips dominate almost everything.** A request handler that makes 20 sequential database calls at 500 µs each spends 10 ms waiting on the network — more than most handlers spend computing. The fixes (batching, pipelining, joins instead of N+1, caching in-process) all reduce *count of round trips*, which is why they work so well. A rule that holds surprisingly often: **a request's latency is its sequential round-trip count times the per-hop RTT, plus noise.**

**Connection setup is expensive because it is round trips.** TCP is one RTT; TLS 1.3 is one more (TLS 1.2 was two) — **[Guaranteed]** by the protocols, ignoring 0-RTT modes. A fresh HTTPS connection across a region costs ~200 ms before the first byte of the request is sent; within a datacenter it costs ~1 ms. Connection pooling exists because of this table. Module 03 traces the whole path.

**`fsync` sets the ceiling on durable writes.** If each committed transaction must reach disk before acknowledging, and `fsync` costs 1 ms, one disk delivers ~1,000 commits per second, serially. Every database that does better batches many commits into one `fsync` (group commit). This single number explains most of what you will learn about write-ahead logs in Module 07.

**Memory is a thousand times closer than anything else.** A cache hit in process memory costs ~100 ns; the same lookup in a distributed cache costs ~500 µs — 5,000× more, plus serialization. An in-process cache of 100 MB in front of a distributed cache is often the largest single latency improvement available, and it is cheap. It is also the beginning of a consistency problem, which is Module 09's subject.

**A goroutine is cheap relative to I/O and expensive relative to a function call.** At ~300 ns per switch, a goroutine-per-request model costs nothing next to a 500 µs network call. But a design that passes each item of a hot loop through a channel to another goroutine pays ~300–700 ns per item, against ~25 ns for a mutex-protected batch: a channel-heavy pipeline processing 10 million items per second needs three to seven cores for the hand-offs alone. Module 05 makes this concrete.

**Cross-region is a different world.** At ~100 ms per round trip, a synchronous cross-region write caps a single client at ~10 sequential operations per second and adds 100 ms to every one of them. Any design that needs strong consistency across regions is choosing to pay that; any design that does not pay it is choosing eventual consistency, whether or not it says so. Module 12 is about that choice.

## Common misconceptions

- **"Memory access is 100 ns."** For a small working set with a warm TLB, yes. For a large heap with 4 KiB pages, 200–300 ns is typical, as measured above. Plan with the larger number for anything bigger than the L3 cache.
- **"Loopback is free."** It is 10–50 µs per round trip and a full trip through the kernel's network stack on both sides. A sidecar or a local proxy adds this to every call. It is about 10× cheaper than a datacenter hop, and about 10,000× more expensive than a function call.
- **"SSDs made random I/O free."** They made it ~100× cheaper than HDD; it is still ~500× more expensive than memory and on the same rung as a network round trip. Database engines still care about sequential access, for bandwidth and for write amplification (Module 07).
- **"Goroutines are free."** Each starts with a 2 KiB stack (which grows), costs a few hundred nanoseconds to switch, and adds scheduler work. A million goroutines is 2 GB of stacks before they do anything. Cheap, not free.
- **"`fsync` means the data is on the disk."** It means the OS has asked the drive to make it durable. Some drives lie, some filesystems have had bugs, and some cloud volumes have their own semantics. Module 07 takes this apart; for now, treat `fsync` as "as durable as this hardware can promise", and measure what it costs.

## Experiment

The claim under test: *the ladder is real on your hardware, and the ratios between rungs hold.*

1. Run `go run ./01-foundations/ladder` from `projects/labs`. Record the output in your notes, with the machine (CPU, memory, OS).
2. Before running again, predict how each line changes in a second environment on the same machine: in a container if you work on Linux, in WSL2 if you work on Windows. Then run it there. In a container, almost nothing changes except the lines that touch files: a temp file on `overlay` or `tmpfs` is not the same as one on your disk. In WSL2, loopback TCP and the goroutine switch usually improve noticeably, and `fsync` depends on where the file lives (a `/mnt/c` path goes through the Windows filesystem bridge and is very slow).
3. Change one variable: run the pointer chase with 8 MiB and 128 MiB added to the list. Predict the numbers first. What does the shape of the curve tell you about the sizes of L2, L3, and the TLB reach on your CPU?
4. Start a PostgreSQL container (the lab chapter shows how) and time a trivial `SELECT 1` round trip from a Go program with `pgx`, one query at a time. Where on the ladder does it land, and how much of it is the loopback TCP cost you already measured?

## Exercises

1. **Estimation.** A handler does: one cache lookup (same-zone Redis), on miss one database query (same-zone PostgreSQL, indexed), then serializes a 2 KB JSON response. With a 90% cache hit rate, estimate the mean latency and the p99, stating your assumptions for each rung. Then estimate them again with the Redis node moved to another availability zone.
2. **Estimation.** A service must persist 20,000 events per second durably. One `fsync` on the target disk costs 800 µs. Is one disk, one `fsync` per event, feasible? What batching would make it feasible, and what does batching do to the latency of an individual event?
3. **Design.** Your team proposes replacing an in-process LRU cache (hit ~200 ns) with a shared Redis cluster so instances stay consistent. Using the ladder, quantify what each cached read now costs, and state what hit rate and request volume would make the change acceptable — or not.
4. **Reflection.** Which two rungs of the ladder had you mentally placed adjacent when they are actually a thousand apart? Write down a decision you have seen (or made) that this explains.

## Interview perspective

Interviewers rarely ask "how long does a memory access take" directly. They ask "how would you make this faster?" or "will this design handle 10× load?" and listen for whether your answer contains numbers. A candidate who says "we'd cache it" is guessing; one who says "the DB round trip is ~500 µs and we do six of them sequentially, so batching them into one saves ~2.5 ms of a 4 ms budget — caching would help less than that" is reasoning. Know the ladder to within a factor of three, say your assumptions out loud, and never state a number you cannot defend with a rung.

Common traps: quoting cloud-provider marketing numbers as latency (they are usually bandwidth or IOPS under ideal parallelism); forgetting that TLS and TCP are round trips; treating `fsync` as free; treating loopback as free.

## Summary

- Eight orders of magnitude separate an L1 hit from a cross-region round trip; the design decisions live in the big gaps between rungs.
- Measured on real hardware: random DRAM access is 200–300 ns with TLB misses, not 100 ns; loopback is tens of microseconds; `fsync` on a laptop is close to a millisecond.
- Latency and bandwidth are different numbers; sequential access is hundreds of times faster than random access per byte.
- Round trips dominate request latency; `fsync` bounds durable writes; memory is a thousand times closer than anything else; cross-region is a different regime.
- Measure on your own hardware and keep the results; they are the numbers you will actually trust.

## Further reading

- [Latency Numbers Every Programmer Should Know](https://www.norvig.com/21-days.html#answers) — Jeff Dean, popularized by Peter Norvig (reference, ~2012). The original table; useful for the ratios, dated for the absolute values. Compare it to your own measurements.
- [What Every Programmer Should Know About Memory](https://www.akkadia.org/drepper/cpumemory.pdf) — Ulrich Drepper (paper, 2007). Long and partly dated, but sections 3 and 4 remain the clearest explanation of why the memory numbers above are what they are, including the TLB.
- [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), 2nd ed. — Brendan Gregg (book). Chapter 2 ("Methodologies") has a latency table with the scaled-to-human-time version that makes the ratios visceral; the rest of the book is the reference for Module 16.
