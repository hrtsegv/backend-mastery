---
title: "Memory layout"
description: What Go's values actually look like in memory — struct alignment and padding, the slice/string/interface headers, map internals, and the false sharing that makes two independent counters 3.7× slower.
---

# Memory layout

A service holds 40 million small structs in memory and uses 40% more RAM than the arithmetic says it should. A worker pool with one counter per worker runs slower as workers are added, even though the counters are independent and never contend. A `map[string][]byte` with ten million entries consumes several times the size of its keys and values. A slice passed to a function is modified by it, and the caller sees some of the changes but not others.

All four are layout: how Go arranges values in memory, what a "slice" or "interface" actually is at the machine level, and what the CPU's cache lines do to values that sit next to each other. Chapter 1 covered what the compiler decides; this chapter is what the data looks like once it has decided, because the size and arrangement of your data determines allocation rate (Chapter 4), cache behaviour ([Module 16](../16-performance/07-cache-locality.md)), and — in the false-sharing case — whether concurrency helps at all.

:::tip[Predict first]
A struct with fields in the order `bool, int64, bool, int64, bool` — how many bytes on a 64-bit machine? The same five fields reordered largest-first — how many? Then: two `atomic.Int64` counters, incremented by two goroutines that never touch each other's counter. How much slower is that than the same two counters separated by 56 bytes of padding — the same, 1.5×, or more?
:::

## Alignment and padding

A CPU reads memory most efficiently when a value's address is a multiple of its size: an `int64` at an address divisible by 8, an `int32` at one divisible by 4. Go guarantees this by **aligning** each field, inserting **padding** bytes where necessary, and rounding the struct's total size up to a multiple of its largest field's alignment (so that the alignment still holds in an array of them).

Measured, from `projects/labs/04-go-runtime/layout`:

```
Bad:    size=40  align=8  offsets A=0 B=8 C=16 D=24 E=32
Good:   size=24  align=8  offsets B=0 D=8 A=16 C=17 E=18
```

`Bad` is `bool, int64, bool, int64, bool`. Field `A` (a 1-byte bool) sits at offset 0; `B` (an int64) must be 8-aligned, so **7 bytes of padding** follow `A`; `C` at 16, then 7 more padding bytes before `D` at 24; `E` at 32, then 7 bytes of tail padding to round the total to 40. Three bools and two int64s — 19 bytes of data — occupy **40 bytes**.

`Good` is the same five fields, largest first: the two int64s at 0 and 8, then the three bools packed into 16, 17, 18, and 5 bytes of tail padding. **24 bytes** — a 40% reduction, for a reordering that changes nothing about the program's behaviour.

The rule: **order struct fields from largest alignment to smallest**. It costs nothing, and at scale it is free memory — 40 million of `Bad` is 1.6 GB; of `Good`, 960 MB. (Go deliberately does *not* reorder fields for you: the layout is part of the type's contract, which `unsafe` and cgo depend on.) `unsafe.Sizeof`, `unsafe.Alignof`, and `unsafe.Offsetof` report all of it, and the `fieldalignment` analyzer in `golang.org/x/tools` finds the offenders automatically (it isn't part of the standard `go vet`).

Do not do this everywhere. It matters when a struct is allocated in large numbers; for a config struct instantiated once, readability wins. That is the trade-off, and "order fields by size" applied blindly to every struct in a codebase is cargo-culting (Module 01's taxonomy).

## The headers: what a slice, string, and interface really are

Several Go types that look like single values are small structs — "headers" — and knowing their size explains a lot of memory arithmetic:

```
slice header=24  string header=16  interface=16  map(ptr)=8
```

- **A slice is 24 bytes**: a pointer to the backing array, a length, and a capacity. Passing a slice by value copies those 24 bytes — *not* the elements. That is why a function can modify `s[i]` and the caller sees it (same backing array), but `append` inside the function may or may not be visible (if it grew, the callee's header points at a new array and the caller's does not). That is the fourth opening puzzle, and it is a header question, not a semantics question.
- **A string is 16 bytes**: a pointer and a length. Strings are immutable, so they can share backing arrays freely — `s[2:5]` allocates nothing.
- **An interface is 16 bytes**: a pointer to the *itab* (the type descriptor plus the method table; for `any`, which has no methods, directly the type descriptor) and a pointer to the data. This is why boxing a value into an interface must put it somewhere the data word can point to — Chapter 9's allocation.
- **A map is 8 bytes** — it is a pointer to the runtime's map structure. So is a channel, and a function value.

The arithmetic consequence: `[]string` of n elements costs 24 (header) + n × 16 bytes of headers, *plus* the bytes of the strings themselves. Ten million short strings is 160 MB of headers before a single character. A `map[string][]byte` is worse still: map overhead, plus 16 bytes per key header, plus 24 per value header, plus the data, plus the map's own load-factor slack — which is the third opening story and why "the map is bigger than the data" is normal, not a bug.

## Maps

Go's map is a hash table. Since Go 1.24 the implementation is a **Swiss table** (**[Implementation detail]** — before that it was a bucket-chain design; the observable semantics are identical and neither is in the spec). What is worth knowing as a user:

- **Iteration order is unspecified**, and the specification says it isn't guaranteed to be the same from one iteration to the next — **[Guaranteed]**. The runtime goes further and starts every iteration at a random place, so that no program comes to depend on an order by accident (**[Implementation detail]**).
- **Maps do not shrink** (**[Implementation detail]**). Deleting every entry from a large map leaves the allocated tables in place; the memory is reclaimed only when the map itself becomes garbage. A long-lived map used as a cache with high churn is a memory leak in slow motion — the fix is to periodically rebuild it into a fresh map, which is a real production pattern.
- **Map values are not addressable**: you cannot take `&m[k]`, and you cannot assign to a field of a struct value in a map (`m[k].field = x` does not compile). Store pointers, or read-modify-write the whole value.
- **Pre-size with `make(map[K]V, n)`** when you know n: it avoids repeated growth and rehashing, which for a large map is a real cost.

## Slices and `append`

A slice's growth policy is the other thing worth knowing precisely, because it is where surprise allocations come from. `append` beyond capacity calls `runtime.growslice`, which allocates a new, larger backing array and copies. The growth factor is roughly 2× for small slices and tapers toward 1.25× for large ones (**[Implementation detail]**; the exact thresholds have changed several times). Two consequences:

- **Pre-size when you know the size**: `make([]T, 0, n)` turns n appends from ~log₂(n) allocations-and-copies into one allocation. This is the single most common easy allocation win in Go code.
- **Aliasing bugs.** `b := a[:2]` shares a backing array with `a`; `append(b, x)` writes into `a[2]` if capacity allows — modifying `a` through `b`. The three-index slice `a[:2:2]` caps the capacity so `append` is forced to copy, which is how you hand out a slice safely.

## False sharing: the one that makes concurrency slower

Now the second opening story, and the most surprising measurement in this chapter.

The CPU does not fetch bytes; it fetches **cache lines**, 64 bytes at a time (**[Implementation detail]** of the hardware; 64 is near-universal on x86-64 and arm64). A cache line is also the unit of *coherence*: when one core writes to a line, every other core's copy of that line is invalidated, and the next core to touch it must re-fetch it. If two cores repeatedly write to *different variables that happen to share a line*, they invalidate each other's cache on every write, even though the variables are logically independent. That is **false sharing**.

Measured — two `atomic.Int64` counters incremented by two goroutines, first adjacent in one struct, then separated by 56 bytes of padding so each occupies its own line:

```
FalseSharing-16    25.04n ± 8%
Padded-16           6.702n ± 3%
```

**3.7× slower**, for two counters that never contend logically. The padding version costs 112 extra bytes and is nearly four times faster. (Windows 11, Go 1.26, i7-11850H, `GOMAXPROCS=16`, `benchstat` over `-count 6`; a repeat run on a different day gave 25.44 ns and 6.99 ns — this is a stable, reproducible effect, not a fluke of one run.)

This is why per-worker counters, sharded locks (Chapter 7), and per-P caches in the runtime itself are padded to cache-line boundaries, and why the fix for "adding workers made it slower" is often padding rather than a different algorithm. The idiom:

```go
type shard struct {
    v atomic.Int64
    _ [56]byte      // pad to a 64-byte cache line
}
```

Do not pad reflexively — it wastes memory and only matters for values written concurrently by different cores. The signature that says you need it: a concurrent benchmark that gets *slower* as you add goroutines, with no lock in sight.

## What the GC sees

One more layout property matters, and Chapter 4 depends on it: the garbage collector must know which words in a value are **pointers**. The compiler emits this metadata per type, and the allocator records it per object. Two consequences:

- **Pointer-free types are cheaper to collect.** A `[]byte` contains no pointers, so the GC does not scan its contents at all — it only tracks the slice header. A `[]*T` of the same size must be scanned word by word. This is why replacing a `map[string]*Item` with indices into a `[]Item` can dramatically reduce GC time for very large data structures: fewer pointers to trace (Chapter 4 measures the effect).
- **The `noscan` size classes**: the allocator separates objects with pointers from those without, so pointer-free allocations skip scanning entirely.

## Experiment

The claim under test: *field order changes size by 40%; headers are bigger than they look; false sharing costs 3.7×.*

```bash
cd projects/labs
go test ./04-go-runtime/layout -run TestSizes -v
go test ./04-go-runtime/layout -run '^$' -bench 'Sharing|Padded' -count 8
```

Predict, then look:

1. Add a `[3]bool` and an `int32` to `Bad` and `Good` and predict both sizes before running `TestSizes`. Check with `unsafe.Offsetof` where the padding went.
2. Change the padding in `Padded` from 56 bytes to 8, 24, and 120. At what padding does the benchmark reach the fast number? What does that tell you about the cache line size on your CPU?
3. Write a benchmark that appends 10,000 elements to a slice with and without `make([]T, 0, 10000)`. Compare allocations per operation — how many did the un-sized version do, and does the count match the growth factor?
4. Build a `map[int]int` with 1 million entries, delete all of them, and compare `runtime.ReadMemStats` before and after. Does the memory come back?

## Exercises

1. **Estimation.** A service holds 20 million records of `struct{ ID int64; Name string; Active bool; Score float64; Tag string }`. Compute the size per record as written, and reordered optimally. What is the fleet-wide difference at 20 million, and what else (beyond the struct) does the `string` field cost?
2. **Debugging.** A worker pool's throughput *decreases* from 4 to 8 workers. There are no locks and no shared state except a per-worker `stats` struct in a slice indexed by worker ID. Name the mechanism, the confirming measurement, and the fix.
3. **Reasoning.** A function takes a `[]int`, appends to it, and the caller sometimes sees the appended element and sometimes does not. Explain with the slice header, and give the small change at the call site that makes the behaviour deterministic.
4. **Reading.** Use `unsafe.Sizeof` on five structs from a codebase you work on. Run `fieldalignment` over the package. Report the total bytes that field reordering would save and whether any of those structs is allocated in bulk.

## Common misconceptions

- **"Struct size is the sum of its fields."** Alignment padding can add 50%+; measured 40 vs. 24 bytes for the same five fields.
- **"Passing a slice copies the data."** It copies a 24-byte header; the elements are shared. `append` may or may not break the sharing, which is the aliasing bug.
- **"Deleting map entries frees memory."** Maps do not shrink; rebuild into a fresh map if churn is high.
- **"Independent variables can't contend."** Two variables in one cache line invalidate each other's caches on every write — 3.7× measured.
- **"Padding structs is good practice."** It matters only for values written concurrently from different cores; elsewhere it wastes memory.

## Interview perspective

Layout questions probe whether you can reason about memory rather than recite syntax: "how big is this struct and why?" (alignment and padding), "what does passing a slice cost?" (24-byte header, shared array, the `append` aliasing trap), "your concurrent counter got slower with more cores — why?" (false sharing, with the cache-line mechanism and the padding fix). The false-sharing question in particular is a reliable separator, because it requires knowing that the hardware's unit of coherence is not the variable.

## Solution to the prediction

`bool, int64, bool, int64, bool` is **40 bytes** (7 bytes of padding after each bool that precedes an int64, plus 7 bytes of tail padding). Reordered largest-first it is **24 bytes** — a 40% reduction. Two adjacent `atomic.Int64` counters incremented by two goroutines run **3.7× slower** (25.0 ns vs. 6.7 ns) than the same counters padded onto separate 64-byte cache lines, because each core's write invalidates the other's copy of the shared line — false sharing, despite the counters being logically independent.

## Summary

- Fields are aligned and padded; ordering largest-first shrank a five-field struct from 40 to 24 bytes. `unsafe.Sizeof`/`Offsetof` and the `fieldalignment` analyzer show it.
- Slices are 24-byte headers (pointer, len, cap), strings 16, interfaces 16 (itab + data), maps/channels/funcs 8 (a pointer) — so collections of them cost far more than their data.
- Maps are Swiss tables since Go 1.24 (**[Implementation detail]**), iterate in an unspecified order (**[Guaranteed]**), never shrink, and have non-addressable values; pre-size them.
- `append` grows by ~2× tapering to ~1.25×; pre-sizing turns log-many allocations into one; slice aliasing is a header consequence, fixed with a three-index slice.
- Two variables sharing a 64-byte cache line invalidate each other on every write — 3.7× measured; pad values written concurrently by different cores, and only those.
- The GC scans only pointer-containing words, so pointer-free layouts are cheaper to collect (Chapter 4).

## Further reading

- [Go Data Structures](https://research.swtch.com/godata) and [Go Data Structures: Interfaces](https://research.swtch.com/interfaces) — Russ Cox (blog, 2009). The canonical description of the slice, string, and interface headers; old but still exactly right about the layouts.
- [What Every Programmer Should Know About Memory](https://www.akkadia.org/drepper/cpumemory.pdf) — Ulrich Drepper (paper, 2007), sections 3 and 6. Cache lines, coherence, and false sharing from the hardware's side; the mechanism behind this chapter's 3.7×.
- [`unsafe` package documentation and `golang.org/x/tools/go/analysis/passes/fieldalignment`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/fieldalignment) (docs). `Sizeof`/`Alignof`/`Offsetof` and the analyzer that finds badly ordered structs automatically.
