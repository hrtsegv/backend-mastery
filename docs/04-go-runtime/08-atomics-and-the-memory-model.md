---
title: "Atomics and the memory model"
description: What Go guarantees about a racy program, why Go's atomics are sequentially consistent and what that costs, the happens-before edges you actually rely on, the race detector's price, and the lock-free patterns worth using.
---

# Atomics and the memory model

A code reviewer says "that's a benign race, it's just a bool". A service passes every test for six months and then corrupts state once a week on a new ARM-based instance type. A team enables `-race` in production to catch a rare bug and the service falls over.

All three are the same gap: not knowing what the language actually promises about concurrent memory access. This chapter fills it. It is the most specification-driven chapter in the module — the claims here are **[Guaranteed]** in the strong sense, quoted from the memory model — and it is the one whose rules you will apply most often, because every concurrent program depends on them whether the author knew it or not.

Chapters 6 and 7 gave you the primitives. This chapter says what using them *means*, and what happens when you don't.

:::tip[Predict first]
Eight goroutines each increment a plain `int` two hundred thousand times, without synchronization. The answer should be 1,600,000. What do you actually get — roughly right, half, or something else? Then: the same eight goroutines spin on `for !stop {}` reading a plain `bool` that another goroutine sets. Does the loop exit? And if it does, what have you learned?
:::

## What Go guarantees about a racy program

Go's memory model is deliberately *less* permissive than C++'s, and the difference matters when you reason about real bugs. The specification says:

> An implementation may always react to a data race by reporting the race and terminating the program. Otherwise, each read of a single-word-sized or sub-word-sized memory location must observe a value actually written to that location (perhaps by a concurrent executing goroutine) and not yet overwritten.

And explicitly:

> observation of acausal and "out of thin air" writes is disallowed.

The document positions Go as "more like Java or JavaScript… and less like C and C++, where the meaning of any program with a race is entirely undefined."

So: a racy read of a word-sized value in Go yields *some* value that was really written — not garbage, not a value invented by the optimizer. That is a real guarantee and it is why racy Go programs tend to produce plausible-but-wrong results rather than immediate crashes.

Now the part people skip. **This is not permission to race.** Three things remain true:

1. Anything larger than a machine word can **tear**. A `struct`, a slice header (24 bytes, Chapter 2), an interface value (16 bytes), a `string` header (16 bytes) — none of these are written atomically. A racy read of a slice header can produce a pointer from one write and a length from another, and then you are indexing memory you do not own.
2. The compiler is still allowed to reorder, fold, and cache ordinary reads and writes, as long as the goroutine itself can't tell the difference. It doesn't have to think of what other goroutines see. (Go does forbid it some tricks that C compilers use, such as inventing a write that the program doesn't have.)
3. "Observe some written value" says nothing about **which** one, or **when**. The next section is what happens when that bites.

## Lost updates: the race that always reproduces

`x++` is three operations: load, add, store. Two goroutines interleaving them lose one of the increments. Measured, from `projects/labs/04-go-runtime/memlab` (8 goroutines × 200,000 increments):

```
want            1600000
plain int        631324   (60.5% of the increments were lost)
atomic.Int64    1600000
```

**Sixty percent lost.** Not a subtle corruption, not a rare tail event — the majority of the work simply disappeared, on the first run, every run. Every increment is a full cache-line round trip, so the window between load and store is enormous in CPU terms and collisions are the common case rather than the rare one.

This is the race that is easy to demonstrate. The next one is the one that matters.

## The race you cannot demonstrate

The other half of `memlab` spins on a plain `bool`:

```go
var stop bool                 // written by one goroutine, read by another

go func() {
    for !stop {               // a data race
    }
    close(done)
}()
time.Sleep(50 * time.Millisecond)
stop = true
```

Folklore says the compiler hoists the load out of the loop and the program hangs. Measured on Go 1.26/amd64: **it does not hang**. Disassembling (Chapter 1's technique) shows why — the loop is two instructions and the load is inside it:

```
CMPB  main.stop(SB), $0     ; load from memory and compare
JEQ   <back to the CMPB>
```

The compiler kept the load. So the folklore demo fails, and a reader who stops here concludes the race is benign. That conclusion is wrong, and understanding why is the point of the chapter:

- Keeping the load is an **[Implementation detail]** of this compiler on this architecture. Nothing in the specification requires it. The memory model has nearly this program as an example and says about its loop: *"there is no guarantee that the write to `done` will ever be observed by `main`, since there are no synchronization events between the two threads. The loop in `main` is not guaranteed to finish."*
- On amd64 the hardware is strongly ordered (TSO), so the *other* writes around the flag are visible in program order anyway. On arm64 they are not. The same code on Graviton or Apple silicon can observe `stop == true` while the data the writer prepared beforehand is still invisible. This is the "worked for six months, then failed on a new instance type" story, and it is not hypothetical.
- The test suite cannot find it. `TestRacyFlagRead` in the lab produces the correct answer every time on amd64.

The general rule, and it is the most valuable sentence in this chapter: **on amd64 you cannot test your way to confidence about races, because the hardware hides most of them.** You need the tool in the next section.

## The race detector, and what it costs

`go test -race` instruments every memory access and maintains vector clocks per memory word, reporting any pair of accesses with no happens-before edge between them. Run against the lab's deliberately racy tests (in the Linux container — `-race` requires cgo, and this Windows machine has no C toolchain):

```
WARNING: DATA RACE
Read at 0x00c0001121f8 by goroutine 11:
  ...memlab.TestRacyCounter.func1()
      /w/labs/04-go-runtime/memlab/memlab_test.go:28 +0x37

Previous write at 0x00c0001121f8 by goroutine 10:
  ...memlab.TestRacyCounter.func1()
      /w/labs/04-go-runtime/memlab/memlab_test.go:28 +0x49
...
--- FAIL: TestRacyFlagRead (0.00s)
    testing.go:1712: race detected during execution of test
```

Note *which* tests failed: both — including `TestRacyFlagRead`, the one that produces a correct answer every time it runs. **The detector finds races by construction, not by observing bad outcomes**, which is exactly what makes it worth its price.

And the price is real. Measured in the lab container, same benchmarks with and without `-race`:

| Benchmark | plain | `-race` | factor |
|---|---|---|---|
| `UncontendedAtomic` | 11.2 ns | 134 ns | **12×** |
| `UncontendedMutex` | 16.9 ns | 454 ns | **27×** |
| `ContendedMutex` | 70.5 ns | 536 ns | **7.6×** |

Between 8× and 27× on synchronization-heavy code, plus roughly 5–10× memory **[Approximation]** — which is why `-race` is a test-time and canary-time tool, not a production setting. Two important limits on what it gives you:

- It has **no false positives**: a reported race is a real race. Fix it.
- It has **false negatives**: it only sees accesses that actually execute. A race on a path your tests never take is invisible. So `-race` in CI over a good test suite is necessary and not sufficient; running it against a load generator, or on a single canary instance, finds what unit tests miss.

## Happens-before: the edges you actually use

The memory model defines everything in terms of *synchronized before* (happens-before) edges. You do not need the formalism day to day; you need to know which operations create an edge. These are all **[Guaranteed]**:

| Operation | Edge |
|---|---|
| `Mutex.Unlock` → later `Lock` | the *n*th `Unlock` is synchronized before the *m*th `Lock` for `n < m` |
| Channel send → receive completion | "A send on a channel is synchronized before the completion of the corresponding receive" |
| Receive from unbuffered → send completion | "A receive from an unbuffered channel is synchronized before the completion of the corresponding send" |
| Buffered channel, capacity C | "the *k*th receive is synchronized before the completion of the *k*+*C*th send" |
| `close` → a receive that returns zero | close is synchronized before that receive |
| `Once.Do` completion → every later `Do` return | `f` has finished before any `Do` returns |
| `WaitGroup.Wait` | returns after all the `Done` calls it waited for |
| Any atomic | see below |

Two of these repay a second look. The **buffered-channel rule** is Chapter 6's backpressure written as a memory guarantee: with capacity C, send number *k+C* cannot complete until receive number *k* has happened — the buffer is exactly C sends of slack and not one more. And the **unbuffered rule running backwards** (receive synchronized before the *completion* of the send) is what makes an unbuffered channel a rendezvous rather than a queue: the sender learns that the receiver arrived.

Everything else — a plain read and a plain write to the same variable from two goroutines — has **no edge**, and is a race.

## Go's atomics are sequentially consistent

The specification is unambiguous:

> All the atomic operations executed in a program behave as though executed in some sequentially consistent order. The preceding definition has the same semantics as C++'s sequentially consistent atomics and Java's `volatile` variables.

This is a significant language design decision and worth classifying properly: it is a **trade-off**, chosen deliberately. C, C++, and Rust let you request `relaxed`, `acquire`, `release`, or `seq_cst` ordering per operation; Go gives you only the strongest. You lose some performance on weakly-ordered hardware (arm64 must emit stronger barriers than an acquire-load would need). You gain that **every** `atomic` operation in Go publishes what was written before it and takes part in one global order, so the publication pattern below is correct without any annotation, and so the class of bug where someone picks `relaxed` because it benchmarked faster cannot exist.

The practical consequence: `atomic.Pointer[T].Store(p)` publishes everything the writer wrote to `*p` beforehand. A reader that observes the new pointer is guaranteed to observe those writes. That single property is the foundation of every lock-free read-mostly structure in Go.

Use the typed wrappers — `atomic.Int64`, `atomic.Bool`, `atomic.Pointer[T]`, `atomic.Value` — not the bare `atomic.AddInt64(&x, 1)` functions. The wrappers are the same cost, they make the atomicity visible at the declaration rather than at each call site, and they cannot be accidentally mixed with a non-atomic access to the same field. `atomic.Int64` also carries `align64`, which removes the 64-bit-alignment footgun that the function forms have on 32-bit platforms.

## The pattern worth memorizing: atomic pointer swap

Read-mostly shared state — configuration, a routing table, a feature-flag set, a compiled ruleset — is the case where lock-free actually pays, and it has one shape:

```go
type Server struct{ cfg atomic.Pointer[Config] }

func (s *Server) Config() *Config     { return s.cfg.Load() }
func (s *Server) SetConfig(c *Config) { s.cfg.Store(c) }
```

The rule that makes it correct: **replace the whole value, never mutate the pointed-to one.** The moment anything writes `s.Config().Retries = 5`, the race is back, and now it is a race the detector will find but reviewers will not.

Measured (`memlab`, Ryzen 7 5800U with 8 cores and 16 threads, Linux, Go 1.26.6, on battery, `RunParallel`, median of 5):

```
ConfigAtomicPointer-16     0.14 ns
ConfigLocalCopy-16         0.13 ns     // no sharing at all — the ceiling
ConfigRWMutex-16             48 ns
ConfigMutex-16               72 ns
ConfigSharedSink-16         6.7 ns     // a broken benchmark, see below
```

These are nanoseconds for all 16 goroutines together, so 0.14 means about 2 ns per read on each of them. The atomic-pointer read costs **almost the same as not sharing the data at all**, and it's about **340× faster than `RWMutex` and 500× faster than `Mutex`** under this load. The reason is Chapter 2's cache coherence read in the positive direction: a cache line that every core only *reads* stays in the Shared state on all of them and never bounces. Reading shared data is free; *writing* it is what costs — and `RLock` writes (Chapter 7).

One honest caveat about the measurement itself: the first version of this lab reported 2.29 ns for the atomic pointer and 2.20 ns for the local copy, and this chapter said "18 to 26× faster than a lock". Both numbers were wrong in the same way. Each goroutine assigned what it had read to one package-level variable, so that the compiler couldn't remove the read. Now all 16 goroutines *wrote* to one cache line in every iteration, and the benchmark measured that write. `ConfigSharedSink` keeps the mistake: the same load, 50 times the cost. It is this chapter's lesson inside its own benchmark: reading shared data is free, writing it is not. Chapter 11 has it in the list.

## What breaks this design

The atomic-pointer pattern is not free of sharp edges:

- **Multiple writers need more than `Store`.** Two writers doing read-modify-publish will lose one update. Use `CompareAndSwap` in a retry loop, or serialize writers with a mutex (writers are rare; that mutex is uncontended).
- **It gives you no atomicity across two pointers.** If a request must see a consistent view of `cfg` *and* `routes`, put them in one struct behind one pointer. Two atomics are two independent observations.
- **Readers can hold a stale pointer arbitrarily long.** A goroutine that loads `cfg` at the start of a slow request uses the old config for its whole duration — usually what you want, occasionally not, and never automatic.
- **The old value stays alive while any reader holds it**, which is correct (the GC handles it, Chapter 4) but means a rapid swap cycle keeps several generations live at once.

## Experiment

```bash
cd projects/labs
go run ./04-go-runtime/memlab                 # all three cases
go build -gcflags=-S ./04-go-runtime/memlab 2>&1 | grep -B2 -A2 'main.stop'

go test -run '^$' -bench Config -benchtime 3s -count 10 ./04-go-runtime/memlab/

# the detector needs cgo; on this machine that means the container
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go test -race ./04-go-runtime/memlab/
```

Predict, then measure:

1. In the `lost` case, reduce the goroutine count from 8 to 2. Does the lost fraction fall proportionally, or faster? Explain using cache-line transfer time versus the load-add-store window.
2. Replace `atomic.Pointer[Config]` in the `config` case with a plain `*Config`. Does the program behave differently on this machine? Does `-race` agree? What does the gap between those two answers tell you?
3. Add a `ConfigAtomicValue` benchmark using `atomic.Value` instead of `atomic.Pointer[Config]` and compare. Why might the typed version be faster? (Sum into a local variable, as the others do.)
4. Write a benchmark where 15 goroutines read an `atomic.Int64` and one writes it in a loop. Compare with 16 readers and no writer. This is the difference between a Shared cache line and one being invalidated — predict the factor first.

## Exercises

1. **Diagnose.** A service running happily on x86 for a year starts corrupting a cached object roughly weekly after being moved to arm64 instances. Nothing else changed. Give the most likely class of bug, the mechanism, and exactly how you would confirm it.
2. **Reasoning.** Explain why a racy read of an `int64` in Go cannot produce a value that was never written, but a racy read of a `[]byte` can produce a slice that was never valid. Name the sizes involved.
3. **Review.** Here is a "fix" applied to a race report. What is still wrong?

   ```go
   type Cache struct{ m atomic.Pointer[map[string]string] }

   func (c *Cache) Get(k string) string { return (*c.m.Load())[k] }
   func (c *Cache) Set(k, v string)     { (*c.m.Load())[k] = v }
   ```

4. **Design.** You need a counter read on every request and incremented on every request, at 200,000 requests per second across 32 cores. Give two designs, estimate the cost of each using this module's numbers, and say which you would ship and why.
5. **Reading.** Read the "Synchronization" section of the Go memory model. Write down, from the document, the exact guarantee for `sync.Once` and explain why the "incorrect implementation" in `sync/once.go`'s comment violates it.

## Common misconceptions

- **"It's just a bool, the race is benign."** There is no such thing as a benign race in the specification. This one happens to work on amd64 with this compiler; it is not portable, not stable across releases, and not testable.
- **"Racy programs in Go are undefined behaviour."** Not in the C++ sense. Word-sized reads observe a real written value and out-of-thin-air values are disallowed — *but* the implementation is also permitted to report the race and terminate, and anything wider than a word can tear.
- **"`-race` in production would be safer."** 8–27× on synchronization-heavy code, plus several times the memory. It is a test, canary, and load-test tool.
- **"`-race` proves my code is race-free."** It proves the paths you executed are race-free. No false positives, plenty of false negatives.
- **"Atomics are faster than mutexes."** An *uncontended* mutex is ~20 ns and an atomic is ~11 ns — the same order. Atomics win when readers don't write to shared memory at all, as in the pointer swap above (hundreds of times under load), not because the instruction is cheap.
- **"I should use relaxed atomics for speed."** Go does not have them. Every `sync/atomic` operation is sequentially consistent, by design.
- **"`atomic.Pointer` makes the pointed-to value safe."** It makes the *pointer* safe. Mutating the pointed-to value reintroduces the race immediately.

## Interview perspective

This is the area where senior candidates separate themselves, because the questions have precise answers. "Is this a data race?" on a code sample. "What does Go guarantee about a racy read?" — the word-sized answer, plus tearing for wider values, is a strong signal. "How would you share configuration that is read constantly and written rarely?" should produce the atomic-pointer swap with the replace-don't-mutate rule, not `RWMutex`. "Why does this bug only appear on ARM?" tests whether someone knows that memory ordering is a hardware property their x86 testing hid. And knowing the race detector's cost and its false-negative behaviour shows you have actually operated it.

## Solution to the prediction

Eight goroutines × 200,000 plain increments returned **631,324 of 1,600,000 — 60.5% of the increments lost**, reproducibly, because `x++` is a load-add-store and the window between them is a full cache-line round trip. The `atomic.Int64` version returned exactly 1,600,000. The spin loop on a plain `bool` **does exit** on Go 1.26/amd64: disassembly shows `CMPB main.stop(SB), $0` *inside* the loop, so the compiler re-reads memory every iteration. What you have learned from that is not that the race is fine — it is that the program worked for a reason you did not choose, that is not required by the specification, that will not hold on arm64 for the writes *around* the flag, and that no amount of testing on this machine would have told you. The race detector flagged both cases, including the one that always produces the correct answer.

## Summary

- Go's memory model is stricter than C++'s: a racy read of a word-sized location observes some really-written value, and out-of-thin-air values are disallowed — but an implementation may also just terminate, and anything wider than a word can tear.
- Lost updates reproduce trivially (60% lost, measured); ordering bugs reproduce almost never on amd64, which is exactly why `-race` exists.
- `-race` has no false positives and many false negatives, and costs 8–27× CPU on synchronization-heavy code: CI, load tests, and canaries — never production.
- Happens-before edges come from mutexes, channel operations (including the k/k+C buffered rule and `close`), `Once`, `WaitGroup`, and atomics. Everything else is a race.
- Go's atomics are sequentially consistent by specification — no relaxed/acquire/release choice, deliberately.
- `atomic.Pointer[T]` swap is the read-mostly pattern: measured within a tenth of unshared data and hundreds of times faster than `RWMutex`/`Mutex` with 16 readers — valid only if you replace the whole value instead of mutating it.

## Further reading

- [The Go Memory Model](https://go.dev/ref/mem) — go.dev/ref/mem (specification). Short, precise, and the source of every quoted guarantee above. Read it once properly; it pays for itself.
- [Data Race Detector](https://go.dev/doc/articles/race_detector) — go.dev (documentation). How ThreadSanitizer's vector clocks work, and the explicit statement of its false-negative behaviour.
- [`sync/atomic`](https://pkg.go.dev/sync/atomic) package documentation and [`internal/sync`](https://github.com/golang/go/tree/go1.26.6/src/internal/sync) source (source/docs). The typed wrappers, `align64`, and why the function forms have an alignment requirement the types do not.
