---
title: "All defers removed, and 13 nanoseconds saved"
sidebar_label: A measured catalog
description: "Twenty optimizations that are often recommended for Go, measured on Go 1.26: what each one brings, when it brings nothing, and how often a request has to pass through it before anybody notices 1%. Sorted into three groups: always, only with a profile, and never."
---

# All defers removed, and 13 nanoseconds saved

*This story is constructed. The numbers are measured below.*

A pull request with 112 changed files: "Removed `defer` from all hot paths, because `defer` is slow." It was once true. Until Go 1.13, a `defer` cost about 30 ns or more. The author has the article from that time.

A request passes 14 of these places. At 0.9 ns each, that's 13 ns out of 1,000,000. In return, there are now 112 files in which a `return` in the middle leaves a lock closed.

The advice was right when it was given. That's the problem with catalogs of tricks. This one therefore contains the measurement, the version, and the condition under which each entry is *wrong*. And it can be repeated with one command.

:::tip[Predict first]
Put these in order, by how much CPU they save each time: pass a pointer instead of a struct with 24 bytes; `strconv.Itoa` instead of `fmt.Sprintf("%d")`; create a map for 1,000 entries with its size; don't compile a regular expression each time; `slices.Sort` instead of `sort.Slice` for 1,000 numbers. By which factor do the first and the last place differ?
:::

## How to read the table

The factor ("3 times as fast") is the number that everybody quotes, and it's useless on its own. What counts is the **absolute gain × how often it happens**. So the last column translates: a request needs 1 ms of CPU. **How many times must it pass this place for the change to save 1%** (10 µs)?

**[Implementation detail]** All numbers are from Go 1.26.6 on a Ryzen 7 5800U.

### The size is known

| Before → after | Time | Memory | For 1% |
|---|---:|---:|---:|
| Slice of 1,000 numbers: `append` → `make([]int, 0, n)` | 3.2 → 1.5 µs | 25 → 8 KB | 6 times |
| Map with 1,000 entries → `make(map[int]int, n)` | 70 → 21 µs | 73 → 36 KB | **once is 5%** |

*Not if* you only guess the size, and usually far too high: then the unused memory costs more than the growing.

### Strings

| Before → after | Time | Allocations | For 1% |
|---|---:|---:|---:|
| 100 words: `s += w` → `strings.Builder` | 5.7 → 0.6 µs | 99 → 7 | twice |
| **3 parts**: `a + ":" + b` → `strings.Builder` | 29 → **40 ns** | 1 → 2 | *slower* |
| 3 parts: `fmt.Sprintf` → `a + ":" + b` | 104 → 29 ns | 3 → 1 | 130 times |
| Number: `fmt.Sprintf("%d")` → `strconv.Itoa` | 63 → 20 ns | 2 → 1 | 230 times |
| `strings.Split` → `strings.SplitSeq`, 100 parts | 0.90 → 0.69 µs | 1 → 0 | 48 times |

The `Builder` is for loops. In a single expression, the compiler knows all the parts and allocates once, with the right size.

### Do it once

| Before → after | Time | For 1% |
|---|---:|---:|
| `regexp.MustCompile` in the function → as a global variable | 3,215 → 105 ns | **3 times** |
| Regular expression → a loop by hand | 105 → 5 ns | 100 times |
| `time.Now()` for each element → once before the loop | 43 → 0.7 ns | 240 times |

The first line is the most frequent real finding in this chapter: 55 allocations, for something that never changes. The same applies to templates, `http.Client`s, and prepared statements.

### The right structure

| Before → after | Time | For 1% |
|---|---:|---:|
| Find one of 5 strings: slice → map | 9.0 → 9.6 ns | *no difference* |
| … of 20 | 17 → 11 ns | 1,500 times |
| … of 500 | 476 → 11 ns | 22 times |
| `sort.Slice` → `slices.Sort`, 1,000 numbers | 30 → 11 µs | **once is 2%** |

With 500 elements, it's a factor of 40, and it grows with the data. That's the only entry on this page without an upper limit, and so the only one that causes incidents ([Chapter 10](./10-regression-testing.md#growth)).

### Copies and pointers

| Before → after | Time | For 1% |
|---|---:|---:|
| Pass a struct with 24 bytes → a pointer | 1.5 → 1.5 ns | *no difference* |
| Pass one with 512 bytes → a pointer | 8.3 → 1.5 ns | 1,500 times |
| **Return** one with 24 bytes → a pointer | 1.5 → **18 ns** | *12 times slower* |
| `for _, x := range` over 100 structs of 512 bytes → `for i := range` | 816 → 102 ns | 14 times |

A pointer avoids a copy, but the object may have to go to the heap for it ([Module 04](../04-go-runtime/03-stack-vs-heap.md)). A pointer is a decision about *meaning*: may the function change the original, can it be missing? For the speed, it only matters with several hundred bytes.

### Old rumors

| Before → after | Time | For 1% |
|---|---:|---:|
| `defer mu.Unlock()` → at the end by hand | 5.1 → 4.2 ns | 11,000 times |
| `m[string(b)]` → avoid the conversion | 8.1 → 8.3 ns | *no difference* |
| `new` for 24 bytes → `sync.Pool` | 18 → 16 ns | 3,400 times |
| Loop with a hint to avoid bounds checks | 501 → 506 ns | *no difference* |

These four appear in almost every list on the internet. For the second one, the compiler has long recognized that the copy is only needed for the search. The pool brings 3 ns, and in return you must reset each object and never use it afterwards.

## Three groups

**Always, because the code doesn't get worse:** state known sizes. Compile regular expressions once. `Builder` in loops, `+` outside. `strconv` for single numbers. `slices.Sort`. A map, as soon as the number can grow. The index for loops over large structs. That isn't optimization. It's writing decently, and nobody has to justify it.

**Only with a profile that shows the place:** `sync.Pool`. Replacing a regular expression by hand. Reusing buffers across functions. Columns instead of rows. An encoder of your own. Sharded locks. All of these make the code harder to understand or more dangerous. They need the number *before*, the number *after*, and a comment that contains both.

**Not at all:** removing `defer`. Pointers "for speed" with small structs. `unsafe` for conversions between `string` and `[]byte`, as long as no profile demands it. Hints for the compiler that it doesn't need.

And if a comment says "faster than …", it should say in which version somebody measured it.

## Ask the compiler

Many tricks do something by hand that the compiler does anyway. You can look it up instead of guessing:

```bash
go build -gcflags='-m' ./internal/render 2>&1 \
  | grep -E 'escapes|moved to heap|inlin'
# the remaining bounds checks:
go build -gcflags='-d=ssa/check_bce' ./internal/render
```

`-m` says what goes to the heap and what gets inlined ([Module 04](../04-go-runtime/01-compiler-and-runtime.md)). If a small function isn't inlined *and* the profile shows it, that's a reason to take it apart. Not before.

## The large ones aren't in here

Compare the whole catalog with a few lines from the other chapters:

| | Before → after | From |
|---|---:|---|
| 26 queries → 2 messages, database 1.5 ms away | 43 → 3.3 **ms** | [Chapter 9](./09-round-trips.md) |
| Lock of a row taken last, in one message | 184 → 2,843 orders/s | [Chapter 9](./09-round-trips.md#the-repair) |
| Long calculations: at most one at a time | p99 499 → 2.5 ms | [Chapter 6](./06-contention-and-scheduling.md) |
| `sendfile` instead of a wrapper that hides it | 1,323 → 184 ms of CPU per GB | [Chapter 8](./08-io-and-compression.md) |
| Struct instead of `map[string]any` for JSON | 389 → 213 µs per request | [Chapter 5](./05-memory-and-allocations.md) |
| Columns instead of rows for a sum over a million | 5.2 → 0.40 ms | [Chapter 7](./07-cache-locality.md) |

For the 40 ms of the first line, you'd have to remove 43 million `defer`s. **Nearly all large gains come from doing something less often, somewhere else, or not at all**, and nearly none from doing the same thing with other words.

## What breaks this design?

- **The next Go version.** 1.13 → 1.14 made `defer` almost free, 1.24 brought new maps, 1.26 a new collector. Run the catalog again after each major version: 60 seconds.
- **The input isn't constant.** In a benchmark, the branch is always the same and the key always in the cache.
- **The benchmark measures the loop.** Below about 2 ns, you see the measuring device and not the function: "1.5 ns" in the table simply means "nothing".
- **Consistency.** Three ways of joining strings in the same package cost each reader more than the program has ever saved.

## Experiment

```bash
cd projects/labs
# 30 seconds:
go test ./16-performance/catalog -run '^$' -bench . -benchmem \
  -benchtime 100ms -count 6 > /tmp/catalog.txt
benchstat /tmp/catalog.txt
```

1. At which number of elements does the map overtake the slice on your computer? Add 8 and 12. What happens if the keys are numbers instead of strings?
2. Give `strings.Builder` its size with `Grow`. How much is left of the 0.6 µs?
3. Make `small` larger, step by step. From which size on is passing a pointer measurably faster?
4. Take the last "optimization" that you made or read in a review, and add it as a pair, with the case in which it doesn't help.

## Exercises

1. **Calculation.** A service handles 3,000 requests per second with 8 cores at 60%. Each request compiles two regular expressions. How many cores does the repair save? And replacing 20 `Sprintf("%d")` per request?
2. **Code review.** `func (s *Store) Names() []*string`, with the comment "pointers avoid copying". What do you reply? (How large is a `string` value?)
3. **Judgment.** Your colleague has read this page and opens 40 pull requests with "always" entries in old code. What do you say?
4. **Research.** Find an optimization that was right in Go 1.10 and is harmful today. Prove both.

## Common misconceptions

- **"`defer` is slow."** 0.9 ns.
- **"Pointers are faster than values."** For 24 bytes: equally fast when passing, 12 times slower when returning.
- **"`strings.Builder` is always better."** Not for three parts.
- **"Three times as fast!"** Three times what, and how often?

## Interview perspective

If you're asked for "Go optimizations", you can recite a list, or you can say: "Most of them only matter in loops with thousands of passes. Let me show you how I decide." Then the calculation with 1% of a request. That convinces more than knowing the cost of `defer`. If somebody insists on examples: known size, regular expression compiled once, a slice that's being searched, because these three really appear in profiles.

## Solution to the prediction

| | Saves each time |
|---|---:|
| Map with its size | 49 µs |
| `slices.Sort` | 19 µs |
| Regular expression compiled once | 3.1 µs |
| `strconv.Itoa` | 44 ns |
| Pointer instead of 24 bytes | 0 |

Between the first one and `Itoa` alone, there's a factor of 1,100. Compared with the pointer, no factor can be given at all.

## Summary

The value of an optimization is its absolute gain, multiplied by how often a request passes the place. Known sizes, things done once and the right structure pay off, and at the same time make the code clearer: do them always. Pools, hand-written loops and other layouts need a profile and a comment with a number. Removing `defer`, pointers to small structs and hints for the compiler bring nothing. Advice about speed has an expiry date, so keep the benchmark and not the rule. The large gains come from work that's no longer done.

## Further reading

- [Go wiki: Compiler And Runtime Optimizations](https://go.dev/wiki/CompilerOptimizations) — Go (type: documentation). What the compiler already does by itself.
- [Proposal: Low-cost defers through inline code](https://go.googlesource.com/proposal/+/refs/heads/master/design/34481-opencoded-defers.md) — Dan Scales and others (type: design document). How 35 ns became about one.
- [Faster Go maps with Swiss Tables](https://go.dev/blog/swisstable) — Michael Pratt (type: article). A change that made many of the old map tricks superfluous.
