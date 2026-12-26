---
title: "The same million numbers, 1,500 times slower"
sidebar_label: Memory layout and the processor
description: "One sum over a million orders takes 0.09 ms or 142 ms, depending on where the numbers are. Measured with hardware counters: columns and rows, pointers and lists, wrong guesses at an if, why eight cores aren't faster than four, and SIMD in Go 1.26. And when a backend should care."
---

# The same million numbers, 1,500 times slower

Add up one number from each of a million orders. The calculation is always the same: a million additions. Only the place where the numbers are is different. On one computer, with one core:

| Where the amounts are | Time | Per order |
|---|---:|---:|
| In an array of their own, 8 at a time (SIMD) | 0.095 ms | 0.09 ns |
| In an array of their own | 0.40 ms | 0.4 ns |
| In rows of 128 bytes, one after the other | 5.2 ms | 5.0 ns |
| Behind pointers, in random order | 8.1 ms | 7.7 ns |
| **In a linked list, in random order** | **142 ms** | **135 ns** |

If you count the operations, all of them are O(n), and all of them are the same. That isn't what the processor sees.

:::tip[Predict first]
The last two lines both jump to random places in memory, once per order, and in both, an entry has 128 bytes. Why does the list take 17 times as long? And: you count the orders over 500, once in random and once in sorted amounts. It's the same loop and the same result. How large is the difference?
:::

## What the processor sees

[Module 04](../04-go-runtime/02-memory-layout.md) introduced cache lines: memory arrives in pieces of 64 bytes. This chapter counts them. `perf stat` reads counters that are built into the processor (**[Implementation detail]**, a Ryzen 7 5800U). Per order:

| | Cycles | Instructions | Instructions per cycle | L2 misses |
|---|---:|---:|---:|---:|
| Array, SIMD | 0.32 | 2.1 | 6.6 | 0.001 |
| Array | 1.5 | 6 | 4.1 | 0.001 |
| Rows | 22 | 13 | 0.6 | **1.0** |
| Pointers, shuffled | 33 | 6 | 0.2 | **1.3** |
| List, shuffled | **588** | 5 | **0.01** | **1.4** |

Three things can be read from it.

**1. Bytes that you don't need cost as much as those that you do.** In the array, 16 amounts share a line. In rows of 128 bytes, each amount needs a line of its own, and 60 of its 64 bytes are carried for nothing. A million lines instead of 65,536.

**2. If the processor knows what comes next, a miss costs little.** The array has practically no misses, although it's 4 MB large and the L2 cache has only 512 KB. The hardware recognizes the pattern and fetches the lines in advance.

**3. A miss is only expensive if somebody has to wait for it.** This is the answer to the first prediction. Shuffled pointers and the list miss about equally often. But with an array of pointers, the processor can see the next ten addresses, and it fetches them all at the same time. In a list, the next address is *in* the item that hasn't arrived yet. So it's one after the other, with 588 cycles for each.

So the number of misses alone tells you little. **Instructions per cycle** is the better first look: above 2, the processor calculates. Well below 1, it waits for memory, and a cleverer calculation won't help.

A CPU profile can't show you the difference. It says "nearly everything in `sum`" in both cases, because a processor that's waiting for memory counts as busy ([Chapter 4](./04-cpu-profiling.md)).

### Rows or columns?

An array of structures (rows) and a structure of arrays (columns) contain the same data:

```go
type Order struct {       // rows: []Order
	ID     int64
	Amount int32
	Status uint8
	Name, Street, City, Note string
	// …
}

type Orders struct {      // columns
    ID     []int64
    Amount []int32
    Status []uint8
    // …
}
```

- **One field of many records** (sums, filters, scans): columns, here by a factor of 13. This is why analytical databases store columns.
- **All the fields of one record** (show an order): rows. One place, and one or two lines.
- **In between:** divide the structure into a hot and a cold part. The three fields that every search needs in one array, everything else behind an index.

The price of columns: deleting and sorting must be done in all arrays, and nobody can pass on a pointer to "the order".

## The if that nobody can guess

```go
for _, a := range amounts {
    if a >= 500 {
        count++
        sum += int64(a) * 3
    }
}
```

| | Time | Cycles per number | Wrong guesses |
|---|---:|---:|---:|
| Amounts in random order | 3.33 ms | 13.9 | 0.50 |
| The same amounts, sorted | 0.54 ms | 2.1 | 0.00 |
| Random, without an `if` | 0.92 ms | 3.5 | 0.00 |

A processor begins an instruction before the previous ones are finished. At an `if`, it has to guess how things will go on. If the guess is wrong, it throws away what it has begun. From the table: (13.9 − 2.1) / 0.5 = **24 cycles for each wrong guess**. In this time, it could have done about 100 instructions.

Usually the guesses are right in over 95% of the cases, because most conditions have a habit: `err != nil` is almost never true. It's only expensive if the *data* is random, and the loop is short.

The third row calculates both cases and picks one with a bit operation. Do that only in loops that you've measured, because nobody likes reading it:

```go
keep := int64(^((a - 500) >> 31)) // all ones if a >= 500, otherwise 0
count -= keep
sum += int64(a) * 3 & keep
```

## Eight cores, and not faster than four

The same sum, divided among several goroutines:

| Goroutines | Rows (134 MB) | Columns (4 MB, 16 times) |
|---:|---:|---:|
| 1 | 4.8 ms | 8.9 ms |
| 2 | 3.1 ms | 4.6 ms |
| 4 | **2.5 ms** | 2.9 ms |
| 8 | **2.3 ms** | 1.7 ms |

The columns become faster with each core: 5.3 times with eight. The rows are only twice as fast, and from four to eight there's hardly more than noise. The reason isn't in the cores: 67 MB of lines in 2.3 ms are 29 GB/s, and this laptop's memory hardly delivers more. All the cores share *one* connection to it.

It's a bottleneck like every other ([Module 10](../10-scalability/03-bottleneck-analysis.md)), only that no usual tool shows it. `top` reports eight cores at 100%. If a calculation doesn't become faster with more cores, and there's no lock in sight, look at the instructions per cycle.

The same applies to other programs on the machine. A neighbor that scans large amounts of memory slows you down, although it has its own cores.

## SIMD, and what Go does by itself

SIMD instructions calculate with 8 or 16 numbers at once. In C, compilers often translate loops into them. **[Implementation detail]** The Go compiler (1.26) doesn't: your loop adds one number at a time.

But you already use SIMD: `bytes.IndexByte`, `bytes.Equal`, copying, checksums and encryption are written in assembly in the standard library. The practical rule: **use these functions instead of your own loop over bytes.**

Go 1.26 has an experimental package. The same sum, with 8 numbers per register:

```go
//go:build goexperiment.simd && amd64

for ; i+32 <= len(list); i += 32 {
    a = a.Add(archsimd.LoadInt32x8Slice(list[i:]))
    b = b.Add(archsimd.LoadInt32x8Slice(list[i+8:]))
    c = c.Add(archsimd.LoadInt32x8Slice(list[i+16:]))
    d = d.Add(archsimd.LoadInt32x8Slice(list[i+24:]))
}
```

0.095 instead of 0.40 ms: **4 times as fast.** You need `GOEXPERIMENT=simd`, it only works on one architecture, there's no promise of compatibility, and you must check yourself whether the processor can do it. It pays off for a few people with a few loops: vector search, compression, analytics.

Note the order. From rows to columns gave a factor of 13, and SIMD another 4. **SIMD without columns would bring hardly anything**, because the processor would only wait faster.

## Finding one of many

4,096 orders by their ID, from a million:

| | Per search |
|---|---:|
| The ID is the position in the array | 2.6 ns |
| `map[int64]int32` | 17 ns |
| Binary search in the rows | 565 ns |

Binary search needs 20 steps, and each of them is a jump to somewhere else *and* an `if` that can't be guessed. The map calculates one place and looks there. (The benchmark asks for the same 4,096 IDs again and again, so the map's entries are in the cache. With a million different ones, it would be slower, and so would the others.)

If you need order, use a structure with wide nodes, like the B-tree in [Module 07](../07-storage-engines/05-btrees.md). It's the same idea as on a disk: few, large steps.

## When should a backend care?

Be honest here. A request that asks a database once takes a millisecond, and in that time the processor could wait for memory 7,000 times. In a usual handler, the arrangement of a struct is irrelevant.

It matters if you have *millions of things in memory*:

- an index, a cache, a graph, a list of rules or prices that is searched for each request,
- a scan, an aggregation, an import,
- a storage engine, a parser, a queue.

And there it also counts for the garbage collector. It follows every pointer, and it's a program that walks through a shuffled list ([Chapter 5](./05-memory-and-allocations.md)). A `[]Order` without pointers is one object. A `[]*Order` is a million.

## What breaks this design?

- **A benchmark that's too small.** With 1,000 orders, everything fits into the L1 cache, and all variants are equally fast. Measure with the size that production has.
- **Data that's too tidy.** In a benchmark, objects are often created one after the other, and so they lie next to each other. After a month in production, they don't. That's why the lab shuffles them.
- **Columns for data that changes.** Each insertion touches every array.
- **Padding everywhere.** It helps against false sharing ([Module 04](../04-go-runtime/02-memory-layout.md#false-sharing-the-one-that-makes-concurrency-slower)), and otherwise makes everything larger, which means more lines.

## Experiment

```bash
cd projects/labs
go test ./16-performance/localitylab -run '^$' -bench . -benchtime 300ms          # 10 seconds
GOEXPERIMENT=simd go test ./16-performance/localitylab -run '^$' -bench Sum
```

The counters need a Linux computer and the right to read them. In the lab container, that takes one additional capability and nothing on your own system has to be changed:

```bash
docker build -t bem-lab linux              # contains perf
go test -c -o /tmp/locality.test ./16-performance/localitylab
docker run --rm --cap-add PERFMON -v /tmp/locality.test:/t bem-lab \
  perf stat -e cycles:u,instructions:u,branch-misses:u,cache-misses:u \
  /t -test.run '^$' -test.bench 'SumLinkedList$' -test.benchtime 40x
```

The program first creates its data, and that's counted too. Measure once with `1x` and once with `40x`, and subtract.

1. Make the order 64 instead of 128 bytes large. Which rows of the first table change, and by how much?
2. Create the list in order instead of shuffled. Predict the time first.
3. Change the filter to `a >= 990`. How large are the time and the number of wrong guesses now?
4. Run the sum over rows with 4 goroutines, and at the same time a second copy of the program. What happens to both?

## Exercises

1. **Calculation.** 30 million products, 200 bytes each. A search goes through all of them and needs two fields with 4 bytes each. How many bytes come from memory with rows, and how many with columns? How long does it take at 25 GB/s?
2. **Design.** An in-memory index for sessions: 10 million entries, key 16 bytes, and an expiry time that a cleaner looks at every minute. Design the layout for both kinds of access.
3. **Reading.** `perf stat` shows 0.3 instructions per cycle for a service, and the CPU profile shows 40% in `runtime.scanobject`. What's happening, and what do you try first?
4. **Reasoning.** Why does a hash table with open addressing often beat one with linked lists, although it compares more keys?

## Common misconceptions

- **"O(n) is O(n)."** Here, there's a factor of 1,500 between two of them.
- **"100% CPU means that it calculates."** It can also mean that it waits for memory.
- **"Linked lists are fast at inserting."** Yes, if you're already there. Getting there costs 135 ns per step, if the items are spread across memory.
- **"More cores are always faster."** Not if the memory is the bottleneck.
- **"Go is slow because it has no SIMD."** For most backends, neither is true or important.

## Interview perspective

"Why is an array faster than a linked list?" The weak answer is "cache". The strong one says *why* it's a factor of 350 and not of 10: the lines contain several elements, the hardware fetches them in advance, and in the list each address is only known once the last one has arrived. For systems roles, there's often a follow-up on parallel scans that don't scale. Then say "memory bandwidth" and name the calculation: bytes divided by time.

## Solution to the prediction

Both miss the cache about once per order. In the array of pointers, the processor knows many addresses in advance and fetches them at the same time. In the list, it has to wait for each item to learn the address of the next one.

The random filter takes 3.33 ms and the sorted one 0.54 ms: **6.2 times.** The reason is 0.5 wrong guesses per number, at 24 cycles each.

## Summary

Memory comes in lines of 64 bytes, and it's fast if you use all of the line and the next address is known early. So arrays beat pointers, columns beat rows for scans, and lists lose against everything. An `if` on random data costs about 24 cycles for each wrong guess. Several cores share the bandwidth of the memory. You recognize all of this by the instructions per cycle, and not in a CPU profile. In a usual handler, it doesn't matter. With millions of objects in memory, it's often the largest factor you can find.

## Further reading

- [What Every Programmer Should Know About Memory](https://people.freebsd.org/~lstewart/articles/cpumemory.pdf) — Ulrich Drepper (type: paper). Long and from 2007, and the mechanisms are still right. Read Sections 3 and 6.
- [Data-Oriented Design and C++](https://www.youtube.com/watch?v=rX0ItVEVjHc) — Mike Acton (type: talk). Exaggerated on purpose, and it changes the way you look at structures.
- [Package archsimd](https://pkg.go.dev/simd/archsimd) — Go (type: documentation). Read the introduction with its warnings first.
