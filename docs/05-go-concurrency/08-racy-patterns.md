---
title: "Racy patterns, and what catches each"
description: The concurrency bugs that recur in Go services — concurrent map access, shared appends, double-checked locking, check-then-act, loop-variable capture, copied locks, misplaced WaitGroup.Add — reproduced and measured, with the tool that catches each one and the class of bug that no tool catches.
---

# Racy patterns, and what catches each

Four incidents from one quarter at one company. A service crashed with `fatal error: concurrent map writes` under a traffic spike after running for months without it. A metrics exporter reported numbers that were consistently a little low, and nobody could say why. A cache that used `sync.Map` "so that it would be thread-safe" lost increments under load. And an old batch job, recompiled after a `go.mod` bump, suddenly started processing every record instead of only the last one — which fixed a bug nobody knew it had.

Module 04's Chapter 8 gave you the memory model and the race detector's mechanism. This chapter is the field guide: the specific patterns that produce these incidents, each reproduced, with the numbers, and — for each — which of your tools catches it: the runtime itself, `go vet`, the race detector, or none of them. The last category is the most important one.

:::tip[Predict first]
(1) Eight goroutines write to one plain `map` without a lock. What happens? (2) Eight goroutines each append 100,000 items to one shared slice without a lock. What length do you get? (3) Eight goroutines each increment a counter in a `sync.Map` 100,000 times with `v, _ := m.Load(k); m.Store(k, v.(int64)+1)`. What is the final value — and does `go test -race` report anything?
:::

## Four tools, four different nets

Before the catalogue, the tools and what each can see, because the most useful thing to know about a racy pattern is which net catches it:

| Tool | Catches | When | Blind to |
|---|---|---|---|
| **The runtime** | concurrent map access (a built-in check in the map implementation) | always, in production | everything else |
| **`go vet`** | copied locks (`copylocks`), `WaitGroup.Add` inside the new goroutine (`waitgroup`), loop-variable capture in older language versions (`loopclosure`) | at build time, free | anything requiring execution |
| **The race detector** | *data races* — two accesses, at least one a write, with no happens-before edge (Module 04, Chapter 8) | only on paths your tests execute, at 8–27× cost | race *conditions* that involve no data race |
| **Nothing** | *race conditions* built from individually-safe operations: check-then-act, read-modify-write across two calls | — | — |

That last row is the one this chapter exists to make vivid.

## Concurrent map access: the runtime catches it, fatally

`projects/labs/05-go-concurrency/racelab`, lab container:

```
map write/write  crashed after 9ms, exit status 2:
                 "fatal error: concurrent map writes"
map read/write   crashed after 6ms, exit status 2:
                 "fatal error: concurrent map read and map write"
```

Go's map implementation keeps a "writing" flag and checks it on every access; if it sees a concurrent writer, it calls `fatal` — **[Implementation detail]**, but a long-standing one. Three properties make this pattern distinctive:

- **It needs no `-race`.** It is always on, in production binaries.
- **It is `fatal`, not `panic`.** It cannot be recovered, by `recover` or by any middleware. The process dies, and every in-flight request with it.
- **It is best-effort.** The check fires only when the two accesses happen to overlap in time. That is why the opening incident appeared "after months": at low concurrency the accesses rarely overlapped, and a spike made it near-certain. Here, with eight goroutines hammering one map, it took 6–9 ms.

The fixes are Chapter 5's: a monitor (a mutex inside the type), sharding (Chapter 6), or `sync.Map` for its two documented use cases (Module 04, Chapter 7) — and see the check-then-act section before reaching for that last one.

## Shared append: the detector catches it, if you run it

```
trial 1: want 800000, got 159451 (80.1% lost)
trial 2: want 800000, got 189288 (76.3% lost)
trial 3: want 800000, got 104572 (86.9% lost)
```

`s = append(s, x)` reads the slice header (pointer, length, capacity — 24 bytes, Module 04, Chapter 2), possibly allocates a new backing array, writes the element, and writes the header back. Two goroutines interleaving that sequence overwrite each other's header: an append is lost, or two appends write the same index, or one goroutine writes into a backing array another has already abandoned. **76–87% lost**, silently, no crash — this is the "metrics are a little low" incident, at an extreme rate. In real code the contention is much lower and the loss is small, which is worse: it looks like a rounding error.

The race detector reports it every time (below). The fix is to not share the slice: each goroutine appends to its own and the results are concatenated afterwards (confinement, Chapter 5), or a mutex around the append, or a channel to a single collector.

## Double-checked locking: correct in intent, racy in fact

```go
func getConfig() *config {
    if !cfgInit {                 // unlocked read: a data race with the write below
        cfgMu.Lock()
        if !cfgInit {
            cfg = &config{name: "prod"}
            cfgInit = true
        }
        cfgMu.Unlock()
    }
    return cfg
}
```

The idea is sound — take the lock only on the slow path — and the implementation is a data race: the unlocked read of `cfgInit` has no happens-before edge with the locked write, so a reader can observe `cfgInit == true` and a `cfg` that is not yet visible (Module 04, Chapter 8's publication bug; x86 hides it, arm64 does not). The fix is the standard library's implementation of exactly this pattern:

```go
var cfgOnce = sync.OnceValue(func() *config { return &config{name: "prod"} })
// cfg := cfgOnce()
```

`sync.Once`'s fast path is an atomic load with the right memory ordering (Module 04, Chapter 7). `sync.OnceValue` and `sync.OnceFunc` (Go 1.21) remove the separate variable altogether. **Hand-written double-checked locking in Go is always either a data race or a reimplementation of `sync.Once`.**

## Check-then-act: no tool catches it

The `sync.Map` counter:

```
Load then Store:      119313 of 800000 (85.1% of updates lost)
CompareAndSwap loop:  800000 of 800000 (175454 retries)
```

Every call in `v, _ := m.Load(k); m.Store(k, v.(int64)+1)` is thread-safe. The *sequence* is not: between one goroutine's `Load` and its `Store`, seven others may have stored, and all their increments are overwritten. **85% of updates lost.** This is the third incident, and it is the most dangerous pattern in this chapter, because:

- **There is no data race.** Every memory access goes through `sync.Map`'s own synchronization. The race detector has nothing to report — and in the lab it didn't:

  ```
  === RUN   TestSyncMapCheckThenAct
      racelab_test.go:76: got 10627, want 80000 -- lost updates, and no data race to report
  --- PASS: TestSyncMapCheckThenAct (0.14s)
  ```

  87% of updates lost, **test passes under `-race`**.
- **"Thread-safe" type, unsafe use.** The type's guarantee is per operation; the program's invariant spans two operations. A thread-safe building block does not make a composition of calls atomic.

The general shape — *check a condition, then act on it, as two separate synchronized steps* — appears everywhere: `if !m.Contains(k) { m.Add(k) }` on a concurrent set; "read balance, then write balance"; "`SELECT` then `UPDATE`" in a database without a transaction or a row lock (Module 08 calls this a lost update and gives it a formal treatment); "`os.Stat` then `os.Create`" on a file (a TOCTOU bug). The fixes are always one of three:

1. **Make the compound operation atomic in the primitive**: `LoadOrStore`, `CompareAndSwap`, `Swap`, `atomic.Int64.Add`, `INSERT … ON CONFLICT`, `O_EXCL`.
2. **Retry on conflict**: the CAS loop above — correct, at the cost of 175,454 retries for 800,000 increments under 8-way contention. Optimistic concurrency, which Module 08 revisits for databases.
3. **Hold one lock across the whole compound operation**: a monitor with an `Increment` method, which is usually the simplest.

And the review heuristic: **whenever you see two calls on the same shared object with a decision between them, ask what happens if another goroutine runs between them.**

## Loop-variable capture: fixed by a language change

The fourth incident. `testdata/loopvar121` and `testdata/loopvar122` in the lab are the same program — five goroutines each appending the loop variable `i` of a `for i := 0; i < 5; i++` loop — differing only in the `go` line of their `go.mod`, compiled by the same Go 1.26 toolchain:

```
--- go 1.21 in go.mod:
[5 5 5 5 5]
--- go 1.22 in go.mod:
[0 1 2 3 4]
```

Before Go 1.22 a `for` loop had **one** variable shared by all iterations, so every closure captured the same variable and saw its final value. Since Go 1.22 each iteration has **its own** variable **[Guaranteed]** — for modules whose `go.mod` declares `go 1.22` or later. The semantics are chosen per module by that line, which is why the batch job's behaviour changed on a `go.mod` bump without any code change.

What this means today: in a module at `go 1.22`+, the classic `x := x` copy is unnecessary (harmless, and `go vet` no longer needs to warn). In an older module, or when reading older code, it is still the bug it always was. And a `go.mod` version bump is a semantic change to every loop in the module — almost always a bug *fix*, but one to know about when an old test starts behaving differently.

## Copied locks and misplaced `WaitGroup.Add`: vet catches them

`testdata/vetme` contains both, and `go vet` reports both without running anything:

```
vetme.go:13:9: Inc passes lock by value: vetme.Counter contains sync.Mutex
vetme.go:23:10: WaitGroup.Add called from inside new goroutine
```

- **Copied lock.** A method with a value receiver (`func (c Counter) Inc()`) operates on a *copy* of the struct, including a copy of the mutex. Each call locks its own private mutex and protects nothing; the increment is lost too, because it modifies the copy. Also produced by passing a struct containing a lock by value, ranging over a slice of such structs by value, or returning one. The `noCopy` sentinel in `sync` types exists so that `copylocks` can find these.
- **`WaitGroup.Add` inside the goroutine.** `Wait` can run before any `Add` has happened and return immediately while all the work is still running (Chapter 1, shape 6's cousin). `Add` must happen before `go`, in the goroutine that will `Wait`. `WaitGroup.Go` (Go 1.25) makes the mistake impossible.

`go test` runs a few of `go vet`'s analyzers by itself, and in Go 1.26 **none of these three is among them**. You can test every day and never hear about a copied lock. Run `go vet ./...` as a step of its own in CI. It is the cheapest concurrency tool you have: zero runtime cost and no dependence on test coverage.

## The race detector: strategy, not just a flag

Module 04 measured the detector's cost (8–27×) and stated its guarantees (no false positives; false negatives on any path not executed). The strategy that follows from those two facts:

- **Run `go test -race` in CI on every change.** A detected race is a real bug; treat a report as a failing test.
- **Write tests that exercise concurrency deliberately.** A test that calls a thread-safe type from one goroutine proves nothing to the detector. Spin up the goroutines that production would.
- **Run a `-race` build under realistic load** — a load test, a staging soak, one canary instance — because that is where the interleavings your unit tests do not produce actually happen.
- **Remember the fourth row of the table.** No amount of `-race` finds check-then-act. Only design (atomic compound operations) and review (the "what if someone runs between these two calls?" question) do.

## What breaks this design

The "design" here is your defence in depth, and it has gaps:

- **The runtime's map check is best-effort and fatal.** It finds the race only when accesses overlap, and when it does, it kills the process. It is a last line of defence, not a test.
- **Vet sees only syntactic patterns.** A lock copied through an interface or a reflection call, or a `WaitGroup` passed around and `Add`-ed in a helper, escapes it.
- **The detector sees only executed interleavings.** Coverage of code is not coverage of interleavings.
- **Nothing sees race conditions without data races.** "Thread-safe" components composed without an atomic compound operation lose updates silently and pass every tool.
- **Language-version semantics change under you.** The loop-variable change was deliberate and beneficial; the lesson is that `go.mod`'s `go` line is part of your program's semantics, and bumping it deserves a test run like any other change.

## Experiment

The claims under test: *each pattern fails in a specific, reproducible way; each tool catches a specific subset; check-then-act escapes all of them.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab sh -c '
  go run ./05-go-concurrency/racelab &&
  go test -race -count=1 -v ./05-go-concurrency/racelab'
(cd 05-go-concurrency/racelab/testdata/loopvar121 && GOWORK=off go run .)
(cd 05-go-concurrency/racelab/testdata/loopvar122 && GOWORK=off go run .)
(cd 05-go-concurrency/racelab/testdata/vetme && GOWORK=off go vet ./...)
```

Predict, then measure:

1. Reduce the map-crash scenario to 2 goroutines doing 1,000 writes each. Does the runtime still catch it? Run it 20 times and count. What does that say about relying on this check?
2. Replace the shared slice with per-goroutine slices concatenated at the end. Confirm 800,000 exactly, and compare its speed with a mutex-guarded shared append.
3. Rewrite the `sync.Map` counter with `atomic.Int64` values stored in the map (`LoadOrStore` a `*atomic.Int64` once, then `Add`). How many retries now, and why none?
4. In `loopvar121`, add `i := i` inside the loop and re-run. Then run `go vet` on it (with `GOWORK=off`) with and without that line. Which analyzer reports it?
5. Write a test that exercises the double-checked `getConfig` from a single goroutine. Run it under `-race`. Why is it clean, and what does that tell you about writing concurrency tests?

## Exercises

1. **Classify.** For each of these, say which tool catches it (runtime, vet, detector, none) and give the fix: a `map[string]int` read by handlers and written by a config reloader; `for _, s := range servers { go s.Start() }` where `servers` is `[]Server` with a mutex inside `Server`; `if _, err := os.Stat(p); os.IsNotExist(err) { os.WriteFile(p, …) }` run by two processes; a `sync.Map` used as a set with `if _, ok := m.Load(k); !ok { m.Store(k, struct{}{}); count++ }`.
2. **Diagnose.** A metrics exporter's request count is consistently ~2% below the load balancer's. The counter is `metrics.requests = append(metrics.requests, r)` in a handler, summarized each minute. Explain the loss, say why it is 2% and not 80%, and give the fix.
3. **Review.** What is wrong? (There are two separate problems.)

   ```go
   type Registry struct {
       mu    sync.RWMutex
       conns map[string]*Conn
   }

   func (r Registry) Get(id string) *Conn {
       r.mu.RLock()
       defer r.mu.RUnlock()
       return r.conns[id]
   }

   func (r *Registry) GetOrDial(id string) *Conn {
       if c := r.Get(id); c != nil {
           return c
       }
       c := dial(id)
       r.mu.Lock()
       r.conns[id] = c
       r.mu.Unlock()
       return c
   }
   ```

4. **Reasoning.** Explain precisely why the race detector cannot report the `sync.Map` check-then-act, in terms of what it tracks (Module 04, Chapter 8).
5. **Design.** Write a CI policy for a Go monorepo covering vet, the race detector, and load-test `-race` builds. Say what each stage costs, what it catches, and what class of bug you are explicitly accepting will reach production.

## Common misconceptions

- **"Concurrent map writes will be caught by `-race`."** They are caught by the runtime, without `-race`, as an unrecoverable `fatal` — but only when the accesses happen to overlap.
- **"A thread-safe type makes my code thread-safe."** Per operation. `sync.Map` Load-then-Store lost 85% of updates, measured.
- **"`-race` passing means no races."** It means no *data* races on executed paths. The check-then-act test passed under `-race` while losing 87% of its updates.
- **"Double-checked locking is an optimization."** In Go it is a data race or a reimplementation of `sync.Once`. Use `sync.OnceValue`.
- **"`x := x` inside loops is still needed."** Not in modules at `go 1.22`+; the `go.mod` line selects per-iteration variables.
- **"Value receivers are fine for types with a mutex."** They copy the mutex and protect nothing; `go vet` reports it.
- **"Lost appends would crash."** They mostly vanish silently — 76–87% of them in this lab.

## Interview perspective

"What's wrong with this code?" questions are frequently drawn from this list, and the strongest answers name both the bug *and which tool would catch it*: "concurrent map write — the runtime will crash on it, fatally, but only under concurrency"; "check-then-act on `sync.Map` — no tool will find this; it needs `LoadOrStore` or a lock." Explaining that the race detector finds data races but not race conditions, with an example, is one of the clearest signals of real depth. The Go 1.22 loop-variable change is a common trivia question; the stronger point is that the `go.mod` line selects the semantics.

## Solution to the prediction

(1) The process **crashes** — `fatal error: concurrent map writes`, in 9 ms here, unrecoverable, and without `-race`, because the map implementation checks for concurrent writers itself. (2) Far fewer than 800,000: **104,572–189,288 in three trials, 76–87% of appends lost**, silently, because `append` reads and writes the 24-byte slice header non-atomically. (3) **119,313 of 800,000 — 85% of updates lost** — because each call is safe but the `Load`-then-`Store` sequence is not atomic; and **`go test -race` reports nothing**, because there is no data race: every access goes through `sync.Map`'s own synchronization. The lab's version of that test passed under `-race` while losing 87% of its updates. A `CompareAndSwap` loop gets all 800,000, at the cost of 175,454 retries.

## Summary

- Four nets: the runtime (concurrent map access, fatally, best-effort), `go vet` (copied locks, misplaced `WaitGroup.Add`, old-style loop capture), the race detector (data races on executed paths), and nothing (race conditions made of individually-safe operations).
- Concurrent map access crashes the process with an unrecoverable `fatal` — measured in 6–9 ms under contention; months under light load.
- Shared appends lose items silently (76–87% measured); confine or lock.
- Hand-written double-checked locking is a data race; use `sync.OnceValue`/`sync.Once`.
- Check-then-act on thread-safe types loses updates (85% measured) and passes `-race`. Use atomic compound operations (`LoadOrStore`, `CompareAndSwap`, `Add`) or one lock around the sequence; ask of every pair of calls what happens if another goroutine runs between them.
- Loop variables are per-iteration since Go 1.22, selected by the `go.mod` version: `[5 5 5 5 5]` vs `[0 1 2 3 4]` with the same toolchain.
- Run vet and `-race` in CI, write tests that actually run goroutines concurrently, and run a `-race` build under load.

## Further reading

- [Fixing For Loops in Go 1.22](https://go.dev/blog/loopvar-preview) — The Go Blog (article, 2023). Why the change was made, how it was validated, and how the `go.mod` line gates it.
- [`cmd/vet`](https://pkg.go.dev/cmd/vet) documentation (docs). The analyzer list; `copylocks`, `waitgroup`, and `loopclosure` are the concurrency ones.
- [Data Race Detector](https://go.dev/doc/articles/race_detector) — go.dev (documentation). The report format and the list of "typical data races", several of which are in this chapter.
