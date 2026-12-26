---
title: "16 allocations made more garbage than 203"
sidebar_label: Memory and allocations
description: "One JSON answer written in six ways, measured alone and inside a server. What garbage costs and why bytes count more than allocations, what more memory buys, when a limit makes everything worse, a pool that holds 832 MB, and 36 bytes that keep 64 KB alive."
---

# 16 allocations made more garbage than 203

*This story is constructed. The numbers are measured below.*

An endpoint lists 100 orders and makes 203 allocations for it. A colleague writes the JSON by hand, into one buffer. The benchmark is enthusiastic: 16 allocations instead of 203, and 12 µs instead of 28. After the deployment, the garbage collector works *twice* as much as before, and the CPU per request has hardly changed.

`-benchmem` had shown it, in the column that nobody reads: 45 KB per request instead of 21.

:::tip[Predict first]
A buffer grows from 0 to 10 KB by `append`. How many bytes are allocated in total? Second question: a function takes 126 µs alone. In a server, one request costs 389 µs of CPU. You make the function three times as fast. What do you expect per request, in the server?
:::

## Six ways to write the same answer

[Module 04](../04-go-runtime/03-stack-vs-heap.md) explained when something is allocated, and [its chapter on the collector](../04-go-runtime/04-garbage-collector.md) what sets the pace. This chapter is about an ordinary handler: 100 orders, 10 KB of JSON. `alloclab` measures each version twice. Once alone, in a benchmark, and once in a real server with two cores and 1,500 requests per second. That server has another 100 MB of small objects in memory, as a service with a cache would.

| | Alone | Memory | Allocations | In the server: CPU per request | Of it, collector | p99 |
|---|---:|---:|---:|---:|---:|---:|
| **As found**: a map per line, `fmt.Sprintf` | 126 µs | 92 KB | 2,010 | 389 µs | 72 µs | 2.4 ms |
| **A struct** per line | 39 µs | 34 KB | 210 | 213 µs | 38 µs | 1.5 ms |
| **Known size**, `strconv` instead of `fmt` | 28 µs | 21 KB | 203 | 178 µs | 21 µs | 1.4 ms |
| **By hand**, the buffer grows | 12 µs | **46 KB** | **16** | 172 µs | **44 µs** | 1.5 ms |
| **By hand**, size estimated | 7.8 µs | 12 KB | 1 | 137 µs | 14 µs | 1.3 ms |
| **By hand**, buffer from a pool | 6.9 µs | 0 | 0 | 121 µs | 7 µs | 1.3 ms |

**The first step brings most of it.** From a map to a struct saves 176 µs per request, and the code becomes *simpler*. All the other steps together save another 92 µs, and the last ones make the code harder to read. If you stop after the second or third line, that's usually right.

**The server saves more than the benchmark promised.** The function became 87 µs faster, and the request 176 µs cheaper. The rest is the bill that the benchmark doesn't show: 34 µs of it are the collector. For the remaining 55 µs, there's only a guess: in a server, the function runs with colder caches than in a loop that repeats it 10,000 times, so each saved piece of work was worth more. What's certain is the direction. A benchmark without a live heap makes allocations look cheaper than they are.

**The limit is somewhere else.** Even with zero allocations, 121 µs remain. That's HTTP, the system calls and the network. Whoever optimizes the last 7 µs of the function is working on 6% of the request ([Chapter 1](./01-where-the-time-goes.md)).

## Bytes, not only pieces

The fourth line is the story from above. `append` can't know how long the text will be. So it begins small, and each time the space runs out, it takes a larger piece and copies. All the smaller pieces are garbage. Together, the pieces are several times as large as the result.

How often the collector runs depends on **bytes per second**, and not on the number of allocations:

> time between two collections ≈ free space until the goal / bytes allocated per second

And each collection costs roughly the same, because it depends on what's *alive* (the pointers it has to follow), and not on the garbage. So garbage has two prices: a little time for each allocation, and a share of all the collections, according to its bytes.

| | Look at | Tool |
|---|---|---|
| Time in `mallocgc` | the number of allocations | `alloc_objects` |
| Share of the collector | the bytes | `alloc_space` |
| Memory in use | what's still alive | `inuse_space` |

With the benchmark's columns: `allocs/op` is the first line and `B/op` the second. **Read both.**

## In which order?

[Module 04](../04-go-runtime/03-stack-vs-heap.md#reducing-allocations-in-order-of-leverage) has the techniques. The order for a service, from cheap to expensive:

1. **Don't do it.** Is the field needed? Is the list needed 50 times per second, or could it be kept for one?
2. **Types instead of `map[string]any`.** Faster *and* clearer.
3. **State the size**, if you know it: `make([]T, 0, n)`. For text, a rough estimate is enough. A little too much is better than a little too little.
4. **`strconv.Append…` and `time.AppendFormat` instead of `fmt`** in loops. Outside of loops, `fmt` is fine.
5. **Reuse a buffer** within a request, for example across all the lines.
6. **`sync.Pool`** across requests, if the buffers are large and frequent. With the rule from below.
7. **Write your own encoder**, or generate one. From here on you're responsible for escaping, and a mistake there is a security problem.

What's missing in this list: `unsafe`, and *arenas*. **[Implementation detail]** The package `arena` still exists in Go 1.26 behind an experiment, but its proposal is on hold and may change or disappear. Don't build anything on it.

## More memory instead of more work

If you can't reduce the garbage, you can give it more room. The first version again, with different settings:

| | Memory from the OS | Collections | Collector per request | p99 |
|---|---:|---:|---:|---:|
| `GOGC=50` | 174 MB | 3.1/s | 142 µs | 5.1 ms |
| `GOGC=100` (default) | 224 MB | 1.5/s | 72 µs | 7.0 ms |
| `GOGC=200` | 332 MB | 0.7/s | 39 µs | 4.2 ms |
| `GOGC=400` | 500 MB | 0.4/s | 25 µs | 1.9 ms |
| `GOGC=off`, `GOMEMLIMIT=400MiB` | 387 MB | 0.5/s | 31 µs | 2.2 ms |
| `GOGC=100`, `GOMEMLIMIT=130MiB` | 140 MB | **14/s** | **683 µs** | **34.8 ms** |

**[Approximation]** Doubling `GOGC` halves the cost of the collector, for as much additional memory as there are live objects. From 100 to 200, that's 108 MB more for 33 µs less per request. Whether this is a good deal can be calculated. At 1,500 requests per second, 33 µs are 0.05 cores. If you pay for 2 GB per core, that's worth 100 MB. So it's about even here, and with four times as many requests it's clearly worth it.

**The last line is the most dangerous setting in Go.** There are over 100 MB of live objects, and the limit is 130. So there's almost no room for garbage, and the collector runs 14 times per second. It needs twice the CPU of the actual work, and the p99 is five times as high as with the default. The service hasn't crashed, and that's exactly the problem: a memory leak becomes a slow service, and someone looks for the fault in the CPU profile.

So: a limit needs distance. If the live heap reaches two thirds of `GOMEMLIMIT`, you should get a message. The metrics for it are `/gc/heap/live:bytes` and `/gc/gomemlimit:bytes`.

Don't read too much into the other p99 values. With so few collections in the 8 seconds, it's a matter of chance how many requests one of them hits.

### The collector of Go 1.26

**[Implementation detail]** Go 1.26 has a new way of marking small objects ("Green Tea"): it collects objects of the same page and looks at them together, instead of jumping to each one. It's the idea of [Chapter 7](./07-cache-locality.md), applied to the collector itself. The release notes speak of 10 to 40% less effort for programs that use the collector heavily. You get this by updating, without changing anything. That's worth checking before every optimization: **is there a newer version that has already done it?**

## The pool that never forgets

`sync.Pool` lends out buffers. Take a service whose answers have 8 KB, except for one in a thousand, an export with 16 MB. 64 requests at a time:

| | In use after a collection |
|---|---:|
| Every buffer goes back into the pool | **832 MB** |
| Only buffers up to 64 KB go back | 1 MB |

A buffer that has once grown to 16 MB stays that large. It goes back into the pool, and the next request writes 8 KB into it. After a while, 52 of 64 buffers have been hit by an export once. [Module 04](../04-go-runtime/07-sync-internals.md) said that a pool is emptied after two collections. That's right, for objects that *nobody fetches* in this time. Under load, all of them are always on their way.

```go
if cap(*b) <= 64<<10 {
    buffers.Put(b)
}
```

This line belongs to every pool of buffers. The standard library has it too, for example in `fmt`.

## The 36 bytes that keep 64 KB alive

A service reads messages of 64 KB each and remembers the ID of each one, which is 36 characters long:

```go
seen = append(seen, body[a:b])                 // 5,000 messages: 312 MB
seen = append(seen, strings.Clone(body[a:b]))  // 0.3 MB
```

A substring doesn't copy anything. It points into the original, and the collector can only keep or free an object *as a whole*. So 36 bytes keep 64 KB alive.

This is one of the most common "leaks" in Go. The nasty part is the heap profile: it shows where the memory was *allocated*, which is `io.ReadAll` in the HTTP client. Nobody would look for a list of IDs there. If `inuse_space` shows a place whose data should be gone long ago, ask: **who still has a piece of it?** The same applies to slices, to pointers to an element of a large array, and to a closure that uses only one field of a large structure.

**The rule:** whatever lives longer than its request gets a copy of its own.

## What breaks this design?

- **A returned buffer that somebody still reads.** After `Put`, the buffer belongs to somebody else. If a goroutine is still writing it into a log, another customer's data appears there. No optimization is worth that. Only return a buffer if you can see its whole life in one function.
- **Fewer allocations by means of global state.** A shared buffer with a mutex allocates nothing, and all the requests wait for it ([Chapter 6](./06-contention-and-scheduling.md)).
- **The benchmark has constant input.** With known sizes, the compiler may put things on the stack that will be on the heap in production ([Module 04](../04-go-runtime/11-measurement-toolkit.md)).
- **Optimized for the average.** The estimate of 110 bytes per line fits today. If names become longer, the buffer grows again. That's not a disaster, but it should be visible in a benchmark in CI ([Chapter 10](./10-regression-testing.md)).

## Experiment

```bash
cd projects/labs
go run ./16-performance/alloclab      # 50 seconds, no server needed
```

1. Set the ballast to 10 and then to 500 MB. How does "of it, collector" change for the first and the last version? Predict the factor.
2. Build the lab without the new collector and compare: `GOEXPERIMENT=nogreenteagc go run ./16-performance/alloclab`. (This switch is expected to disappear with Go 1.27.)
3. Estimate 10 instead of 110 bytes per line. How many bytes and how many allocations does the fifth version need now?
4. Let the pool keep buffers up to 32 MB. Then let only one in 100,000 requests be an export. How long does it take until the memory is full?

## Exercises

1. **Calculation.** A service has 400 MB of live objects, `GOGC=100`, and allocates 800 MB per second. How often does the collector run? How often after a change that halves the allocations? And how often with `GOGC=200` instead?
2. **Code review.** `func render(w io.Writer, rows []Row) { b := pool.Get().(*bytes.Buffer); defer pool.Put(b); …; go audit(b.Bytes()) }`. Name at least three mistakes.
3. **Debugging.** RSS grows by 1 GB per day. `inuse_space` shows 85% in `json.Unmarshal`, called when the configuration is loaded, once per minute. Form two hypotheses, and say how you decide between them.
4. **Decision.** Version 3 needs 178 µs per request, and version 6 needs 121. The service has 20 instances with 2 cores each. How large must the load be for the difference to save an instance? Would you do it?

## Common misconceptions

- **"Fewer allocations are always better."** 16 pieces with 46 KB cost more than 203 with 21 KB.
- **"The collector stops the program."** Only for a fraction of a millisecond. What you notice is its share of the CPU, and that requests have to help it.
- **"`GOMEMLIMIT` protects against memory problems."** It turns a crash into a slow service. That's better only if somebody notices.
- **"`sync.Pool` is a cache."** It's a box for things that may disappear at any time, and whose size you have to watch.

## Interview perspective

"How do you reduce GC pressure?" Weak answers list techniques, beginning with `sync.Pool`. Strong ones ask first how large the share is, and distinguish the two levers: less garbage (bytes per second), or more room (`GOGC`). Mention that the live heap determines the price of a collection, and the garbage its frequency. If you can also explain why a memory limit close to the live heap makes a service slow without crashing it, that sounds like experience.

## Solution to the prediction

About four and a half times the result: 46 KB for 10 KB of text, in 16 pieces.

In the server, 389 becomes 213 µs. If you had said "389 minus 87, so about 300", you left out what the benchmark doesn't show, above all the collector. If you had said "a third, so 130", you left out everything that isn't in the function.

## Summary

Garbage costs twice: when it's created, and as a share of the collections, in proportion to its bytes. So read `B/op` and `allocs/op`. The first steps (types instead of maps, state the size) bring the most and make the code better. The last ones bring little and have risks. More memory is a legitimate alternative, and a limit close to the live heap the worst of all settings. Pools need an upper limit for what comes back, and whatever survives a request needs its own copy.

## Further reading

- [A Guide to the Go Garbage Collector](https://go.dev/doc/gc-guide) — Go (type: documentation). With a model you can play with: the formula for the costs is there, too.
- [The Green Tea Garbage Collector](https://go.dev/blog/greenteagc) — Michael Knyszek and Austin Clements (type: article). Why marking waits for memory, and what can be done about it.
- [Allocation efficiency in high-performance Go services](https://segment.com/blog/allocation-efficiency-in-high-performance-go-services/) — Achille Roussel and Rick Branson, Segment (type: article). A complete search with real profiles.
