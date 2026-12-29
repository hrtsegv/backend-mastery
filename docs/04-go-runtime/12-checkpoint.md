---
title: "Checkpoint · Go Runtime"
sidebar_label: Checkpoint
description: Six incidents that test the GC pacer, escape analysis, scheduler latency, lock contention, the memory model, and context — attempt each before opening its solution.
---

# Checkpoint · Go Runtime

This checkpoint tests the module's capabilities: reading a GC trace and knowing which knob moves which number, predicting allocation from code, distinguishing scheduler latency from CPU cost, diagnosing contention from a profile and quantifying the fix, spotting an ordering bug that your test machine will never reproduce, and reasoning about `context`'s real costs.

Attempt every part in `notes/04-go-runtime/checkpoint.md` before opening a solution. Budget about three hours. Every part asks for a **prediction with a magnitude**, not just a direction — "GC CPU will fall" is not an answer, "GC CPU will fall from 30% to roughly 8% because the allocation rate drops by 4×" is. Where the evidence is ambiguous, say what you would collect next and what each outcome would rule out.

## Part 1 — the live data didn't change, and p99 is eight times higher

:::warning[Attempt first]
A JSON API keeps a large index of small linked objects in memory. It runs in a container with 4 CPUs and 8 GB, with `GOMAXPROCS=4`, `GOGC=100` and no `GOMEMLIMIT`. In three months the traffic grew by 40%, and the request bodies doubled. The index is as big as before.

| | three months ago | today |
|---|---|---|
| requests per second | 8,000 | 11,000 |
| JSON body | 3 KB | 6.5 KB |
| p50 | 3.1 ms | 3.4 ms |
| p99 | 21 ms | **160 ms** |
| CPU in use | 37% | 80% |
| GC share of the CPU | 8.5% | 16% |
| allocated | 222 MB/s | 649 MB/s |
| memory from the OS | 1.1 GB | 1.6 GB |

One line of `GODEBUG=gctrace=1` from today:

```
gc 16 @8.762s 13%: 0.10+392+0.036 ms clock, 0.43+267/392/0+0.14 ms cpu,
    1191->1398->700 MB, 1399 MB goal, 0 MB stacks, 0 MB globals, 4 P
```

A request decodes its body into a `map[string]any` and then waits 2 ms for the database. The team says: "The live heap didn't change and the GC takes 16%, that's normal. It must be the database."

(1) Read the trace line: what is the live heap, what triggered the cycle, what are 267, 392 and 0, and for how long was the program really stopped? (2) How often does a cycle run, and for which share of the time is the collector marking? Use it to explain a p99 of 160 ms next to a p50 of 3.4 ms. (3) The team proposes `GOGC=400`. Predict GC CPU, memory and p99, with numbers. (4) Four more candidates: decode into structs, 6 CPUs, both together, and an index with a tenth of the live heap. Rank them by p99, and say what you would ship first.
:::

<details>
<summary>Solution</summary>

The evidence is real: `projects/labs/04-go-runtime/loadlab` on a Ryzen 7 5800U, Linux, Go 1.26.6, with the load generator in the same process. You can repeat every row below.

**(1) Reading the line.** `1191->1398->700 MB` is heap at start, heap at end, and **live heap: 700 MB**. The goal of 1,399 MB is twice the 700 MB that the previous cycle found, so the trigger was simply the pacer. It started at 1,191 already, so that marking would be finished about when the goal is reached. The clock group has two pauses, 0.10 and 0.036 ms, around **392 ms of concurrent marking**. The program was stopped for 0.14 ms. In the CPU group, 267 ms is **assist**, 392 ms is background marking (one P of four for the whole phase, the 25% target), and idle Ps gave nothing, because there were none.

**(2) The arithmetic.** A cycle needs the heap to grow from 700 to about 1,400 MB. At 649 MB/s that takes 1.1 s, so there are 0.9 cycles per second (measured: 0.87). Of those 1.1 s, 0.39 s are marking: **about 35% of the time**.

What happens in that time? The requests need 80% − 16% = 64% of four CPUs, about 2.6 Ps. During marking the collector has one P, and assist takes another 267 ÷ 392 = 0.7. That leaves 2.3 Ps. **For 390 ms more work arrives than can be done**, a queue grows, and it drains only after the phase. The runtime's own metric agrees: `/sched/latencies` says that goroutines waited up to 100 ms for a P at p99. On top of that come the requests that are made to assist.

Half of the requests never meet a mark phase, so p50 is fine. The worst 1% of all requests are the worst 3% of those that arrive during one.

And three months ago? The same 700 MB, and a phase of about the same length. But the requests needed 1.1 Ps then, and three were free. **The collector didn't get slower. The spare CPU that used to hide it is gone.**

**(3) `GOGC=400`.** The goal becomes 5 × 700 MB = 3.5 GB, so a cycle needs 2.8 GB of new garbage instead of 0.7: four times fewer cycles. GC CPU falls from 16% to about 4%, and memory rises to about 3.5 GB. Measured: 4.8% and 3.4 GB.

The p99 doesn't move: **158 to 180 ms**. Each phase still marks 700 MB and still has too little CPU. It now comes every 4.3 seconds instead of every 1.1, but that is still 9% of the time, and p99 looks at the worst 1%. If you predicted an improvement of the p99 in proportion to the GC share, you made the mistake this part is about.

**(4) Measured:**

| Change | GC CPU | p99 | memory | CPU in use |
|---|---|---|---|---|
| nothing | 16% | 160 ms | 1.6 GB | 80% |
| `GOGC=400` | 4.8% | 160–180 ms | 3.4 GB | 74% |
| decode into structs | 4.2% | 100–110 ms | 1.2 GB | 74% |
| 6 CPUs | 12.5% | 40 ms | 1.4 GB | 59% |
| 6 CPUs and structs | 2.9% | **9.9 ms** | 1.1 GB | 54% |
| a tenth of the live heap | 16.2% | **20 ms** | 0.17 GB | 78% |

The last row is the one to remember. The GC takes the same 16% as today, there are ten times as many cycles, and the p99 is eight times lower, because one phase lasts 39 ms instead of 392. **The GC share tells you what the collector costs. The p99 follows the length of one mark phase and the CPU that is missing during it.**

In which order would I ship?

1. **Decode into structs.** A few lines, and it cuts the allocation from 649 to 132 MB/s. An `alloc_space` profile (Chapter 11) shows the place; `inuse_space` would show the index, which isn't the problem.
2. **More CPU**, as a decision about headroom: a service with a big live heap must be able to live on less than three quarters of its CPUs, because it regularly has to.
3. **Shorter mark phases**, if the p99 has to be good at high load: an index with fewer pointers (offsets into one large byte slice, slices of structs instead of linked nodes). That's the biggest change to the code, so it comes third.
4. **`GOMEMLIMIT` of about 6 to 7 GB** as a backstop in any case. `GOGC` only after that, and only to save CPU.

**What a weak answer misses.** Blaming the pauses (0.14 ms — read the numbers). Taking the GC share as the verdict on latency. Promising a better p99 from `GOGC`. "The live heap didn't change, so the heap isn't it."

</details>

## Part 2 — "it only uses local variables"

:::warning[Attempt first]
This function is 6% of a service's CPU and 22% of its allocation volume.

```go
// FLAWED: do not copy
type Row struct {
    ID    int64
    Name  string
    Tags  []string
}

func (s *Store) Summarize(rows []Row) map[string]int {
    counts := make(map[string]int)
    for _, r := range rows {
        buf := make([]byte, 0, 64)
        buf = append(buf, r.Name...)
        buf = append(buf, ':')
        buf = strconv.AppendInt(buf, r.ID, 10)
        counts[string(buf)]++
        s.log.Debug("summarized", "id", r.ID, "name", r.Name)
    }
    return counts
}
```

The reviewer points at `make([]byte, 0, 64)` in the loop: "one allocation per row, move it out." `go build -gcflags='-m'` (Go 1.26.6) says:

```
./store.go:17:16: make(map[string]int) escapes to heap
./store.go:19:14: make([]byte, 0, 64) does not escape
./store.go:23:17: string(buf) escapes to heap
./store.go:24:14: ... argument does not escape
./store.go:24:29: "id" escapes to heap
./store.go:24:36: r.ID escapes to heap
./store.go:24:41: "name" escapes to heap
./store.go:24:50: r.Name escapes to heap
```

(1) Is the reviewer right? (2) Five of these lines are inside the loop and say "escapes to heap". Which of them cost an allocation per row at run time, which cost nothing, and why? (3) Which allocations does `-m` not show at all? (4) `Debug` is switched off in production. Does that remove the cost of the log line? (5) Predict the allocations for 1,000 rows, rewrite the function, and predict again. Do you need the string key at all?
:::

<details>
<summary>Solution</summary>

**(1) No.** `does not escape`, and 64 is a constant, so the buffer is on the stack (Chapter 3). Moving it out of the loop saves nothing. The compiler answered that question for free, before anybody wrote a benchmark.

**(2) Three cost something.**

- `string(buf)` — **one allocation per row.** The compiler can skip the copy when a converted string is only used to *look something up* (`v := counts[string(buf)]`). `counts[string(buf)]++` may also insert, so the runtime needs a real string that it can keep. It is made in every iteration, also when the key is already there.
- `r.ID` — one allocation of 8 bytes. `Debug` takes `...any`, so the number is boxed (Chapter 9), and it's above 255.
- `r.Name` — one allocation of 16 bytes, for the string header behind the interface.
- `"id"` and `"name"` cost **nothing**. They are constants, and the compiler put the boxed values into the binary. "Escapes to heap" is what the analysis decided; it isn't a promise that memory is allocated.

**(3) The growth of the map.** `-m` shows allocations that *your* expressions make. What the runtime allocates later, when a map or a slice grows, doesn't appear.

**(4) No.** The arguments are boxed at the call, before `Debug` looks at the level and returns. Two allocations per row for a line that nobody sees. `slog`'s `Enabled` exists for that, or `LogAttrs` with typed attributes.

**(5) About 3 per row.** Measured with 1,000 rows (Ryzen 7 5800U, Go 1.26.6):

| | allocations, 1,000 different keys | the same with 100 different keys | time (1,000 keys) |
|---|---|---|---|
| as written | 3,022 | 3,011 | 310 µs |
| no boxing, look up before inserting | 1,007 | 107 | 215 µs |
| **struct key** | **5** | **5** | **76 µs** |

The middle row checks `Enabled` once before the loop. It keeps `at map[string]int` with positions in a slice of counters, and looks up first:

```go
if n, ok := at[string(buf)]; ok {   // a lookup: no copy
    counts[n]++
} else {
    at[string(buf)] = len(counts)   // a copy, once per new key
    counts = append(counts, 1)
}
```

It works, and it's more code than the problem deserves. The last row asks why there is a string at all:

```go
type key struct {
    name string
    id   int64
}

func (s *Store) Summarize(rows []Row) map[key]int {
    counts := make(map[key]int, len(rows))
    for i := range rows {
        counts[key{rows[i].Name, rows[i].ID}]++
    }
    return counts
}
```

A struct whose fields can be compared is a fine map key. Nothing is formatted and nothing is copied. If a caller needs the text, build it there.

**What a weak answer misses.** Repeating the reviewer's guess although the output contradicts it. Counting every "escapes" as an allocation. Believing a disabled log line costs nothing. Making the string cheaper instead of asking whether it's needed.

</details>

## Part 3 — p99 is 30 times higher, CPU rose by 3 points

:::warning[Attempt first]
A service with `GOMAXPROCS=4` answers 11,000 requests per second. A request needs 200 µs of CPU and nothing else. A deploy adds a background job: every two seconds it recomputes a table in a tight numeric loop, without any function calls. "We made it parallel, so it's done quickly": four goroutines, 100 ms of CPU each.

| | before | after |
|---|---|---|
| p50 | 300 µs | 300 µs |
| p99 | 1.8 ms | **52 ms** |
| p99.9 | 2.3 ms | 76 ms |
| CPU in use | 63% | 66% |
| goroutines waited for a P, p99 | 1.3 ms | 50 ms |

A CPU profile shows the job with a few percent of the samples, and nothing else changed.

(1) Explain the mechanism. Why is the CPU profile nearly useless here? (2) The loop calls no functions. What stops it from running forever, and what does that mechanism promise and not promise? (3) Two proposals: call `runtime.Gosched()` every 100 µs in the loop, or do the same work on *one* goroutine, 400 ms instead of 4 × 100. Predict the p99 for both. (4) To save money, somebody then sets `GOMAXPROCS=3`. Predict the p99 for the better of the two. (5) Which single number decides whether a background job may live in this process?
:::

<details>
<summary>Solution</summary>

The evidence is from the same lab: `loadlab -case hog`.

**(1) The mechanism: for a moment, there aren't enough Ps.** The requests need 11,000 × 200 µs = 2.2 Ps, and with the runtime's own work and the load generator 2.5 (63% of 4). While the job runs, its four goroutines want four more. That's 6.5 Ps of demand for 4, a queue grows, and it drains only after the job. The queue is what the requests see: 50 ms in the state *runnable*, ready but without a P (Chapter 5).

The profile is nearly useless because **waiting produces no samples**. It shows who used the CPU, and the job really uses little: 400 ms every two seconds is a fifth of one CPU. On average there is plenty of room. The averages are what the dashboard shows, and the damage happens in less than a tenth of the time.

**(2) Asynchronous preemption.** `sysmon` sees a goroutine that has run for more than 10 ms and sends its thread a `SIGURG`; the handler stops the goroutine at a safe point (Chapter 5). It gives everybody else *a* turn. It doesn't give them a *prompt* turn, and it can't make a fifth CPU.

**(3) `Gosched` hardly helps. One goroutine solves it.**

| Setup | p99 |
|---|---|
| no job | 1.8 ms |
| four goroutines, 100 ms each | 52 ms |
| the same with `Gosched` every 100 µs | 38 ms |
| **one goroutine, 400 ms** | **1.8 ms** |
| one goroutine, `GOMAXPROCS=3` | 43 ms |

Yielding makes the job polite, and politeness isn't the problem. The four goroutines go to the back of the queue, get their next turn a little later, and still want 400 ms of CPU *now*. The demand is the same 6.5 Ps.

One goroutine can never use more than one P. Demand: 2.5 + 1 = 3.5 of 4. No queue. The job takes four times as long, and nobody waits for it.

**(4) With `GOMAXPROCS=3` it's back: 43 ms.** 2.5 + 1 = 3.5, and there are 3. Without the job, three Ps would be enough for the requests, so a load test without the job will say that the change is safe.

**(5) The number is the CPU the requests need, in Ps, at peak: here 2.5.** The rule: `GOMAXPROCS` − goroutines of the job must be larger than that, with some room. If it isn't, there are three ways, from small to large:

1. **Fewer goroutines for the job.** One constant. If even one is too many, let it *sleep* between small pieces, not yield: a job that works 2 ms and sleeps 8 uses a fifth of a P.
2. **Its own process with its own CPU quota**, which publishes the finished table. The service loads it and swaps it in with an `atomic.Pointer` (Chapter 8).
3. **More CPU for the service.** It works, and you pay for four Ps that are needed for 100 ms.

What doesn't work is reserving a core inside the process. Go can't tie a goroutine to a core; `runtime.LockOSThread` ties it to a *thread*, and that thread needs a P from the same pool.

Whatever you choose, check it with `/sched/latencies:seconds` or an execution trace, and not with CPU utilization: that moved by 3 points in the bad case.

**What a weak answer misses.** Trusting the CPU profile. "There are 34% idle, so CPU can't be it." Treating "preemption exists" as "latency is fine". Parallelism as a value of its own: here it was the bug.

</details>

## Part 4 — a profile, and a number to beat

:::warning[Attempt first]
An in-memory cache guarded by one `sync.Mutex` is read and written by 16 goroutines on 16 Ps. Throughput plateaus as cores are added, and p99.9 shows a distinct shelf just above **1 ms**. A CPU profile of the hot benchmark:

```
Duration: 3.73s, Total samples = 13720ms (368.25%)
      flat  flat%   sum%        cum   cum%
    4560ms 33.24% 33.24%     4560ms 33.24%  runtime.procyieldAsm
    2190ms 15.96% 49.20%     7690ms 56.05%  internal/sync.(*Mutex).lockSlow
    1130ms  8.24% 57.43%     1130ms  8.24%  runtime.semasleep
     900ms  6.56% 63.99%     3190ms 23.25%  internal/sync.(*Mutex).Unlock
     840ms  6.12% 70.12%     8530ms 62.17%  internal/sync.(*Mutex).Lock
```

The accompanying mutex profile reports **47.94 s of delay** over the 3.73-second run, attributed almost entirely to `sync.(*Mutex).Unlock`.

(1) Explain `368.25%`, the 47.94 s, and why the delay is attributed to `Unlock`. (2) Explain the 1 ms shelf precisely. (3) `procyieldAsm` is a third of all CPU. What is it, and is it waste? (4) Rank four candidate fixes by expected improvement, with numbers from this module, and say which you would ship for a *read-mostly* cache and which for a *write-heavy* one.
:::

<details>
<summary>Solution</summary>

**(1) Reading the numbers.** `368.25%` means 13.72 CPU-seconds were sampled during 3.73 wall-seconds: CPU profiles measure CPU-seconds across all threads, so a parallel workload exceeds 100% (Chapter 11). Likewise the mutex profile's **47.94 s of delay in a 3.73 s run** is the *sum of waiting time across all 16 goroutines* — it is a total, not an elapsed time, and 47.94 s ÷ 3.73 s ≈ 12.9 means that on average ~13 goroutines were waiting at any instant. Go attributes contention to **`Unlock`** because it records the delay when a holder releases a lock that someone was queued on — looking under `Lock` finds nothing, which is a standard half-hour wasted.

**(2) The 1 ms shelf.** `sync.Mutex` switches to **starvation mode** when a waiter has failed to acquire the lock for more than `starvationThresholdNs = 1e6` — exactly 1 ms (Chapter 7). Below that threshold the mutex runs in normal mode and lets newly arrived goroutines *barge* past woken waiters, because a goroutine already on CPU can take the lock in nanoseconds while waking a queued one costs a ~350 ns hand-off. The shelf in p99.9 is the population of requests that waited out the full barging window before fairness kicked in. Seeing a ~1 ms shelf together with mutex contention in a profile is close to a signature.

**(3) `procyieldAsm` is the PAUSE instruction** — `runtime_doSpin` executing `active_spin_cnt = 30` PAUSE instructions per spin round, up to `active_spin = 4` rounds before parking (Chapter 7). It is *not* pure waste by design: spinning avoids a ~350 ns park-and-wake when the lock is about to be released, and `canSpin` refuses to spin when there is no other P that could release it or when the local run queue has real work. But at 33% of all CPU it is evidence that spinning almost always **fails** here — the lock is held long enough that the spin is a losing bet. That is a signal the contention is structural, not incidental.

**(4) Four fixes, ranked.**

| Fix | Expected effect |
|---|---|
| `RWMutex` | ~**4.3×** on read throughput at 16 Ps (Chapter 7: 188.6 ns → 43.8 ns contended), and still slower than one core alone, because `RLock` and `RUnlock` are two atomic writes to one shared word. At 2 to 4 Ps it was *slower* than the plain mutex. Good only for long read sections. |
| **Shard the lock** (N stripes, cache-line padded) | ~**175×** in Chapter 7's measurement (188.6 ns → 1.08 ns aggregate). Removes the shared cache line; scales with cores. |
| `atomic.Pointer` swap over an immutable snapshot | Reads cost about as much as unshared data, **hundreds of times** less than either lock with 16 readers (Chapter 8) — but writers must replace the whole structure. |
| Remove the sharing (per-P or per-worker state, merged periodically) | Best possible; the ceiling the sharded number is approaching. |

**Read-mostly cache:** ship the **`atomic.Pointer` snapshot swap** — readers become free, and the replace-don't-mutate rule is easy to enforce in review. If the value set is too large to copy per write, shard and use `RWMutex` per shard.

**Write-heavy cache:** ship **sharding**, with the shard count ≥ the number of cores, keys hashed to shards, and each shard's lock on its own cache line (Chapter 2; in Chapter 7's experiment 5 you remove the padding and see what it was worth). `atomic.Pointer` is wrong here because every write would copy the structure.

**The general lesson**, and the most useful sentence in Chapter 7: when a lock is hot, the fix is usually to **stop sharing the data**, not to pick a better lock.

**What a weak answer misses.** Reading 368% or 47.94 s as impossible. Searching for the contention under `Lock`. Proposing `RWMutex` unconditionally. Not connecting the 1 ms shelf to a specific documented constant.

</details>

## Part 5 — six months on x86, one week on ARM

:::warning[Attempt first]
This code has run correctly in production for six months on x86-64. A week after the fleet moved to arm64 instances, requests start occasionally seeing a `Config` with a valid `Timeout` and a zero `Retries`.

```go
// FLAWED: do not copy
type Config struct {
    Timeout time.Duration
    Retries int
}

type Server struct {
    cfg   *Config
    ready bool
}

func (s *Server) Reload(c *Config) {
    s.cfg = c
    s.ready = true
}

func (s *Server) Get() *Config {
    for !s.ready {
    }
    return s.cfg
}
```

The team's test suite passes, including under load, on both architectures. `go test -race` was never run against this path.

(1) Name the bug precisely and explain why x86 hid it. (2) The team argues "it's a pointer write, those are atomic". What does the Go memory model actually guarantee here? (3) Write the fix. (4) The team wants to add a load test on arm64 to catch this class of bug in future. Explain why that is the wrong investment and what to do instead, with a cost figure.
:::

<details>
<summary>Solution</summary>

**(1) The bug: publication without an ordering edge.** `Reload` writes `s.cfg` and then `s.ready`; `Get` reads `s.ready` and then `s.cfg`. There is **no happens-before edge** between the writer and the reader (Chapter 8) — neither a mutex, nor a channel, nor an atomic — so the compiler and the hardware are both free to make the two writes visible in either order. x86-64 is **TSO**: stores become visible in program order, so a reader that sees `ready == true` also sees `cfg`. arm64 is weakly ordered and gives no such guarantee, so a reader can observe `ready == true` while `cfg` still points at the old (or nil) value. Note the symptom is subtler than "old config" — the reader may see a *partially visible* new one.

The spin loop `for !s.ready {}` is a second, independent race, and it also depends on an implementation detail: Chapter 8 measured that Go 1.26/amd64 emits `CMPB main.stop(SB), $0` inside the loop, so the load really is re-read — but nothing in the specification requires that, on any architecture.

**(2) What the memory model actually guarantees.** Go's model is stricter than C++'s: a read of a single-word-or-smaller location "must observe a value actually written to that location… and not yet overwritten", and out-of-thin-air values are disallowed. So the pointer read will yield *some* real pointer. But the guarantee says nothing about **which** write, or **when**, or about the ordering of *other* writes around it — which is precisely what is broken here. "Pointer writes are atomic" is true and irrelevant: the bug is ordering, not tearing. (And note the model also permits an implementation to react to a race by reporting it and terminating the program.)

**(3) The fix.**

```go
type Server struct{ cfg atomic.Pointer[Config] }

func (s *Server) Reload(c *Config) { s.cfg.Store(c) }
func (s *Server) Get() *Config     { return s.cfg.Load() }   // nil until first Reload
```

The `ready` flag disappears — a `nil` result *is* "not ready", and callers handle it explicitly rather than spinning. Go's atomics are **sequentially consistent** (Chapter 8), so `Store` publishes everything written to `*c` beforehand, on every architecture. The rule that keeps it correct: **replace the whole `Config`, never mutate the pointed-to one.** The read costs about as much as reading unshared data; a `Mutex` in its place was hundreds of times slower with 16 readers.

**(4) Why an arm64 load test is the wrong investment.** It buys probabilistic detection of a bug class that is *definitionally* rare — you would be hoping the window opens during the test. The race detector finds races **by construction**, from the absence of a happens-before edge, whether or not the bad interleaving ever occurs: Chapter 8's lab confirmed it flags even the case that produces the correct answer on every single run.

So: **`go test -race` in CI**, and a `-race` build on one canary instance or in the load-test environment. The cost is **8–27× CPU** on synchronization-heavy code (measured: 11.2 → 134 ns for an uncontended atomic, 16.9 → 454 ns for a mutex) plus several times the memory — which is why it belongs in CI and canaries, not production. Its limitation is worth stating in the same breath: no false positives, but plenty of **false negatives**, since it only sees the paths that execute. Running `-race` over a load generator rather than only unit tests is what closes that gap, and that *is* worth building — just not architecture-specific.

**What a weak answer misses.** "Add a mutex" without noticing the spin loop. Believing x86 correctness transfers. Arguing that atomicity of a pointer store solves an ordering problem. Investing in reproduction rather than detection.

</details>

## Part 6 — 9,000 goroutines for 200 requests

:::warning[Attempt first]
A service handles about 200 requests at the same time and reports about **9,000 goroutines**. At night, with little traffic, it's a few hundred. A goroutine profile (`/debug/pprof/goroutine?debug=2`) shows nearly 8,000 of them in `context.(*cancelCtx).propagateCancel.func2`.

A request makes 80 calls to other services, one after the other, each with its own timeout:

```go
for _, item := range items {               // 80 of them
    ctx, cancel := context.WithTimeout(r.Context(), time.Second)
    defer cancel()
    s.fetch(ctx, item)
}
```

The service's middleware:

```go
// FLAWED: do not copy
type reqCtx struct {
    parent    context.Context
    RequestID string
}

func (c reqCtx) Deadline() (time.Time, bool) { return c.parent.Deadline() }
func (c reqCtx) Done() <-chan struct{}       { return c.parent.Done() }
func (c reqCtx) Err() error                  { return c.parent.Err() }
func (c reqCtx) Value(key any) any {
    if key == requestIDKey {
        return c.RequestID
    }
    return nil
}

func Middleware(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        ctx := reqCtx{parent: r.Context(), RequestID: newID()}
        next.ServeHTTP(w, r.WithContext(ctx))
    })
}
```

(1) Explain the goroutines precisely — what creates them, why, when they end, and why there are 8,000. (2) Give the one-line fix, and a second, structurally different fix. What is wrong in the loop, also with a correct middleware? (3) A colleague says "this is why you should never wrap `context.Context`". Is that right? Justify with a measurement. (4) Separately, the team wants a 100 ms deadline per message in a consumer doing 50,000 messages/second. Estimate the cost of `context.WithTimeout` per message and decide whether it is acceptable.
:::

<details>
<summary>Solution</summary>

**(1) What creates them.** When you derive a child (`WithCancel`, `WithTimeout`), `propagateCancel` must register the child in the nearest ancestor `*cancelCtx`'s `children` map. It finds that ancestor by asking the parent for an **internal key via `Value()`** (Chapter 10). `reqCtx.Value` returns `nil` for every key it does not recognize instead of delegating to `c.parent`, so the lookup fails. With no way to be notified, `context` falls back to spawning a goroutine per derived context:

```go
go func() {
    select {
    case <-parent.Done():
        child.cancel(false, parent.Err(), Cause(parent))
    case <-child.Done():
    }
}()
```

The goroutine ends when the child is cancelled or the parent is done. In the loop, `defer` runs at the end of the *function*, not of the iteration, so nothing is cancelled before the handler returns. A request collects one goroutine per call, from 0 to 80, on average 40. 200 × 40 = **8,000**. When the request ends, its context is cancelled and they all go, which is why the nights are quiet. (I rebuilt it: 8,895 goroutines under load, 7,933 of them watchers, none after the load stopped.)

Under a parent that lives as long as the process, say the base context of a queue consumer, the same middleware plus a forgotten `cancel` would be a real leak: those goroutines never end.

**(2) The fixes.**

One line — delegate:

```go
func (c reqCtx) Value(key any) any {
    if key == requestIDKey {
        return c.RequestID
    }
    return c.parent.Value(key)     // <-- the fix
}
```

Structurally different — do not implement `Context` at all:

```go
func Middleware(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        ctx := context.WithValue(r.Context(), requestIDKey, newID())
        next.ServeHTTP(w, r.WithContext(ctx))
    })
}
```

The loop is a second bug, and it stays with a correct middleware: 80 contexts with 80 timers live until the handler returns. Put the body of the loop into a function of its own, so that `defer cancel()` runs after every call. With that change alone, the 7,933 watchers in my rebuild became 200.

`context.WithValue` costs 129 ns and 48 bytes (Chapter 10) and cannot get this wrong. Prefer it; a custom `Context` type should be a considered decision, not a convenience.

**(3) Is "never wrap `Context`" right? No — it is too broad, and the measurement says so.** Chapter 10's lab derived 1,000 contexts from three kinds of parent:

```
parent *cancelCtx directly:          +0 goroutines
parent wrapped by embedding:         +0 goroutines
parent wrapped, Value not delegated: +1000 goroutines
```

**Embedding `context.Context` is free**, because `Value` is promoted and delegates. The rule is precise: *if you write a `Value` method, its last line must delegate to the parent.* Repeating the folklore version would rule out a safe and occasionally useful pattern.

**(4) Per-message deadlines at 50,000/s.** `WithTimeout` measured at **1.502 µs, 272 B, 4 allocations** (Chapter 10) — 3× `WithCancel`, because of the `time.Timer` and its registration in a per-P timer heap.

- CPU: 50,000 × 1.5 µs = **75 ms of CPU per second ≈ 7.5% of one core**.
- Allocation: 50,000 × 272 B = **13.6 MB/s**, which at `GOGC=100` with a 200 MB live heap triggers a GC roughly every **15 seconds** on this cost alone (Chapter 4).

Acceptable on a multi-core consumer, but not free, and worth removing if the consumer is CPU-bound. Cheaper designs: derive **one** context per batch of messages rather than per message; or use a single `time.AfterFunc`/deadline per batch with per-message checks of `ctx.Err()` (10 ns, Chapter 10); or set the deadline once at the connection level where the protocol allows it. The measurement that decides it: allocation bytes/second attributable to `context` in an `alloc_space` profile, against the service's total.

**What a weak answer misses.** Diagnosing "a goroutine leak" without naming `propagateCancel`. Fixing it by removing the wrapper without understanding why. Accepting the over-broad rule. Answering (4) with "contexts are cheap" instead of a number.

</details>

## Where you should be now

If you worked through all six, you can:

- Read a `gctrace` line, separate live heap from allocation rate, and explain a p99 by the length of a mark phase and the CPU that's missing during it.
- Predict allocations from code, know what `-m` says and what it doesn't, and know that a disabled log line still boxes.
- Distinguish scheduler latency from CPU cost, and count in Ps whether a background job fits next to the requests.
- Read a CPU and a mutex profile, explain percentages over 100%, and quantify a contention fix before making it.
- Spot a publication race that your test machine cannot reproduce, and justify the race detector's cost.
- Explain what `context` costs and the exact condition under which wrapping it leaks goroutines.

If several parts were guesses, the chapters to revisit are named in each solution. The next module, [05 · Go Concurrency](../05-go-concurrency/index.md), builds on all of it: the patterns that make these mechanisms safe at scale.
