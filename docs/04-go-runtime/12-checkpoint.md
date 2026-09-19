---
title: "Checkpoint · Go Runtime"
sidebar_label: Checkpoint
description: Six incidents that test the GC pacer, escape analysis, scheduler latency, lock contention, the memory model, and context — attempt each before opening its solution.
---

# Checkpoint · Go Runtime

This checkpoint tests the module's capabilities: reading a GC trace and knowing which knob moves which number, predicting allocation from code, distinguishing scheduler latency from CPU cost, diagnosing contention from a profile and quantifying the fix, spotting an ordering bug that your test machine will never reproduce, and reasoning about `context`'s real costs.

Attempt every part in `notes/04-go-runtime/checkpoint.md` before opening a solution. Budget about three hours. Every part asks for a **prediction with a magnitude**, not just a direction — "GC CPU will fall" is not an answer, "GC CPU will fall from 31% to roughly 8% because the allocation rate drops by 4×" is. Where the evidence is ambiguous, say what you would collect next and what each outcome would rule out.

## Part 1 — p99 spikes every two minutes, GC CPU climbing

:::warning[Attempt first]
A JSON API serves 8,000 requests/second. p50 is 4 ms and stable; p99 is 9 ms most of the time but spikes to **180 ms** roughly every two minutes. GC CPU share has risen from 8% to 31% over three months while request rate grew 40% and the live data set barely changed.

`GODEBUG=gctrace=1`, one line from a spike:

```
gc 1482 @891.204s 31%: 0.21+412+0.18 ms clock, 3.4+1840/411/0+2.9 ms cpu,
    4021->4198->2010 MB, 4020 MB goal, 0 MB stacks, 0 MB globals, 16 P
```

The service runs with `GOGC=100`, no `GOMEMLIMIT`, on a 4-CPU / 8 GB container with `GOMAXPROCS=4`.

(1) Read the trace line: what is the live heap, what triggered this cycle, and what is the 1840 number? (2) Explain the two-minute periodicity and the 180 ms spikes — name the mechanism that makes a *request* slow, not just the GC. (3) The team proposes `GOGC=400`. Predict the effect on GC CPU, on RSS, and on the p99 spikes, with numbers. (4) Give the fix you would actually ship, in priority order, with the measurement that justifies each.
:::

<details>
<summary>Solution</summary>

**(1) Reading the line.** Format (Chapter 4): `4021->4198->2010 MB` is heap-at-start → heap-at-end → **live heap after the cycle: 2,010 MB**. `4020 MB goal` is the pacer's target, and it matches `2 × live` at `GOGC=100` — so the previous cycle's live heap was also ~2 GB and the trigger was simply *reaching the goal*. The clock phases are `0.21+412+0.18 ms`: two sub-millisecond stop-the-world pauses around a **412 ms concurrent mark phase**. The CPU line `3.4+1840/411/0+2.9 ms` splits mark CPU into **assist/background/idle**: **1,840 ms of mark-assist CPU** against 411 ms of dedicated background marking. Assist exceeding background marking by 4× is the diagnostic — the pacer could not keep up and started charging allocating goroutines for the shortfall.

**(2) The periodicity and the spikes.** Live heap ~2 GB, goal ~4 GB, so each cycle needs ~2 GB of *new* allocation to trigger. At the observed cadence that is one cycle every ~120 s, which gives an allocation rate of roughly **17 MB/s**. The two minutes is not a timer; it is `2 GB ÷ allocation rate`. **GC frequency is driven by allocation rate, not by live heap** (Chapter 4) — which is exactly why request growth raised GC CPU while the data set did not change.

The 180 ms *request* spike is **mark assist**. A goroutine that allocates during marking is charged proportional debt and must do marking work before its allocation returns (Chapter 4). It is not a pause — the STW pauses here are 0.21 ms and 0.18 ms, three orders of magnitude too small to explain it — it is the allocating request doing the collector's work inline. That is why the spike hits the *allocation-heavy* requests specifically and why it is invisible in a CPU profile as anything but "more CPU".

**(3) `GOGC=400` — predicted effects.** The goal becomes `live × 5` ≈ 10 GB against a live heap of 2 GB. Cycles need 8 GB of new allocation instead of 2 GB, so they run **4× less often**: GC CPU should fall from ~31% toward **~8%**, and assist pressure with it, so the spikes should largely disappear.

And the service will be **OOM-killed**. The container has 8 GB; a 10 GB heap goal is not reachable. Worse, `GOGC` has no idea the limit exists — the pacer will happily target past it, and the kernel OOM killer arrives before the collector does (Module 02). This is the failure mode `GOMEMLIMIT` was introduced to prevent.

**(4) What I would ship, in order.**

1. **Set `GOMEMLIMIT` first**, today, regardless of anything else: about **6 GiB** on an 8 GB container — leaving headroom for stacks, the runtime's own memory, and non-Go RSS. It is a *soft* limit: the GC runs more aggressively as the total approaches it, converting an OOM kill into degraded latency, which is the trade you want. Measure: RSS ceiling, and GC CPU share as a guard against death-spiralling.
2. **Reduce the allocation rate** — this is the actual fix, because every other change trades one resource for another while this removes the work. Take an **`alloc_space`** profile (Chapter 11: *not* `inuse_space`; the question is rate, not live size). In a JSON API the usual top entries are decoding into fresh maps and `[]any`, `[]byte`↔`string` conversions, and `...any` boxing in log calls (Chapter 9). Expected wins: decode into typed structs rather than `map[string]any`, `sync.Pool` the response buffers (Chapter 7 measured 22 ns versus 1.5 µs for a 4 KiB heap buffer), and make hot-path logging conditional. Measure: allocation bytes/second before and after, then GC cycles per minute.
3. **Only then raise `GOGC`**, modestly — 200, with `GOMEMLIMIT` as the backstop — and re-measure. With `GOMEMLIMIT` set, `GOGC=off` plus the limit is also a legitimate configuration for a service whose live heap is stable, and it is worth benchmarking.
4. **Add the metrics that would have caught this**: `/gc/heap/allocs:bytes` rate, `/cpu/classes/gc/total:cpu-seconds` as a share, and GC cycles per minute, from `runtime/metrics` (Chapter 11).

**What a weak answer misses.** Blaming stop-the-world pauses (0.21 ms — read the numbers). Reaching for `GOGC` without checking the container limit. Taking an `inuse_space` profile to diagnose a rate problem. Concluding "the heap is too big" when the live heap never changed.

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

`go build -gcflags='-m'` reports, among other lines:

```
./store.go:12:14: make([]byte, 0, 64) escapes to heap
./store.go:17:37: r.ID escapes to heap
./store.go:17:50: r.Name escapes to heap
```

(1) For each of the three reported escapes, say *why* it escapes. (2) One of the three is not what it appears — identify the allocation in this loop that `-m` does **not** report, and say what it costs. (3) Rewrite the function. Predict the allocation count per row before and after. (4) `s.log.Debug` is disabled in production. Does that remove its cost? Justify with a mechanism.
:::

<details>
<summary>Solution</summary>

**(1) The three escapes.**

- `make([]byte, 0, 64)` escapes because `string(buf)` in a map-index expression does not always get the compiler's no-copy optimization, and because the slice's backing array is captured by the conversion's analysis; once the compiler cannot prove the bytes die in the frame, the 64-byte array goes to the heap (Chapter 3). One heap allocation per row.
- `r.ID` and `r.Name` escape because they are passed as `...any` to `Debug`. Boxing puts the value behind a pointer (Chapter 9), and a variadic `...any` parameter's contents are assumed to outlive the call. `r.ID` is an `int64` outside 0..255, so it allocates 8 bytes via `convT64`; `r.Name` is a string header, so `convTstring` allocates 16.

**(2) The unreported one.** `counts[string(buf)]++` — the **map growth** and, more importantly, the **string allocation for the key when the entry is new**. `-m` reports escapes, not every allocation; `runtime.mapassign_faststr` and `growslice`/`mapgrow` do not appear in escape analysis at all. The `string(buf)` conversion in a map *lookup* position is optimized to avoid the copy, but in an *assignment* position (`counts[string(buf)]++` creates the entry) the key must be a real, owned string, so it is copied to the heap. Cost: one allocation of `len(Name)+1+digits` bytes per **new** key, plus map growth reallocations. The fix for the growth half is `make(map[string]int, len(rows))`.

**(3) The rewrite.**

```go
func (s *Store) Summarize(rows []Row) map[string]int {
    counts := make(map[string]int, len(rows))   // pre-size: no growth reallocation
    buf := make([]byte, 0, 64)                  // hoisted: one allocation for the whole call
    for _, r := range rows {
        buf = buf[:0]
        buf = append(buf, r.Name...)
        buf = append(buf, ':')
        buf = strconv.AppendInt(buf, r.ID, 10)
        counts[string(buf)]++                   // still allocates for a NEW key; unavoidable
        if s.log.Enabled(context.Background(), slog.LevelDebug) {
            s.log.Debug("summarized", "id", r.ID, "name", r.Name)
        }
    }
    return counts
}
```

Per row, before: 1 (buffer) + 1 (`r.ID` box) + 1 (`r.Name` box) + 1 (key, when new) + amortized map growth ≈ **4**. After: **1 when the key is new, 0 when it is not**, plus one buffer and one map for the whole call. On a repeated-key workload this is close to a 4× reduction in allocation count and more in bytes.

**(4) Disabled logging is not free.** The arguments are evaluated and **boxed at the call site**, before `Debug` decides to discard them. That is 2 allocations per row regardless of level — which is why `-m` flagged them. The guard above prevents the boxing by preventing the call; `slog`'s `Enabled` check exists for exactly this. The general rule (Chapter 9): a variadic `...any` API boxes at the caller, so level checks must happen before the call, not inside it.

**What a weak answer misses.** Treating `-m` output as a complete allocation list. Assuming `string(buf)` is always free. Believing a disabled log line costs nothing.

</details>

## Part 3 — p99 doubled, CPU barely moved

:::warning[Attempt first]
A latency-sensitive service (`GOMAXPROCS=16`) deploys a change that adds a background goroutine recomputing an in-memory index in a tight numeric loop with no function calls. After the deploy, p50 is unchanged at 1.9 ms, p99 goes from 6 ms to 41 ms, and host CPU utilization rises from 62% to 71%.

A CPU profile shows the new function at 8% and nothing else changed. An execution trace shows request goroutines spending a mean of 19 ms in the **runnable** state.

(1) Explain the mechanism. Why is the CPU profile nearly useless here? (2) The background loop has no function calls — what stops it running forever, and what does that mechanism guarantee and not guarantee? (3) Predict what happens to p99 if the team sets `GOMAXPROCS=15` and pins the background work to the spare core. (4) Give three fixes ordered by how much they change the system, and the number you would use to choose between them.
:::

<details>
<summary>Solution</summary>

**(1) The mechanism: oversubscription.** The background goroutine is CPU-bound and never blocks, so it occupies a P continuously. Request goroutines now compete for the remaining Ps, and time spent *waiting for a P* is scheduler latency — exactly the 19 ms "runnable" in the trace (Chapter 5). The CPU profile is nearly useless because **waiting produces no CPU samples**: the profile can only show where CPU went, and the problem is time spent not running. This is the throughput-instrument-for-a-latency-question mistake from Chapter 11.

CPU utilization rose only 9 points because one goroutine can consume at most one core out of sixteen (~6%) — the damage is wildly out of proportion to the CPU it uses, which is the counterintuitive part and the reason this class of regression survives review.

**(2) Asynchronous preemption.** A loop with no function calls cannot be preempted cooperatively (there is no function prologue to check the flag). `sysmon` notices the goroutine has run for more than `forcePreemptNS = 10 ms` and sends `SIGURG` to its thread; the handler suspends it at a safe point (Chapter 5). What that **guarantees** is no starvation: every runnable goroutine eventually gets a turn. What it does **not** guarantee is a *prompt* turn — Chapter 5 measured a heartbeat goroutine's p50 going from 1.5 ms to 34 ms at 4× oversubscription. Preemption is a liveness property, not a latency property.

**(3) `GOMAXPROCS=15` plus pinning: this does not work and makes things worse.** Go has no goroutine-to-core pinning; `runtime.LockOSThread` pins a goroutine to a *thread*, not to a core, and that thread still needs a P from the same pool of 15. Reducing `GOMAXPROCS` to 15 removes a P from the request path while the background goroutine still takes one of the remaining 15 — strictly worse. Getting real isolation requires OS-level CPU affinity on a dedicated thread, or a separate process, or a separate host; the honest answer is that in-process isolation of CPU-bound background work is not something the Go runtime offers.

**(4) Three fixes, ordered.**

1. **Make the background loop yield and bound its rate** — the smallest change. Add work in chunks with a `time.Sleep` or a ticker between them, so it consumes a fraction of a P instead of all of one. Choose the fraction from the measured p99 budget.
2. **Move it off the request path entirely** — a separate process or a batch job that publishes the index, which the service picks up with an `atomic.Pointer` swap (Chapter 8: 2.3 ns reads, no lock). This is the design I would ship if the index is recomputed on a schedule.
3. **Give it its own capacity** — a sidecar or a dedicated instance class, with the request service's `GOMAXPROCS` matched to its own quota (Chapter 5, Module 02).

**The number that chooses between them:** the fraction of a core the background work actually needs, measured as CPU-seconds per recomputation × recomputations per second. Under ~10% of one P, fix 1 is enough. Above that, the work deserves its own capacity and fix 2 or 3 is honest. The verification metric in every case is the **scheduler-latency distribution from the execution trace**, not CPU utilization.

**What a weak answer misses.** Trusting the CPU profile. Proposing `GOMAXPROCS` tuning as isolation. Treating "preemption exists" as "latency is fine".

</details>

## Part 4 — a profile, and a number to beat

:::warning[Attempt first]
An in-memory cache guarded by one `sync.Mutex` is read and written by all 16 cores. Throughput plateaus as cores are added, and p99.9 shows a distinct shelf just above **1 ms**. A CPU profile of the hot benchmark:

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
| `RWMutex` | ~**4.3×** on read throughput (Chapter 7: 188.6 ns → 43.8 ns contended) — *only if* read critical sections are long enough to overlap. For "read one field" it does nothing, because `RLock` is itself two atomic writes to one shared word. |
| **Shard the lock** (N stripes, cache-line padded) | ~**175×** in Chapter 7's measurement (188.6 ns → 1.08 ns aggregate). Removes the shared cache line; scales with cores. |
| `atomic.Pointer` swap over an immutable snapshot | **2.3 ns** reads, indistinguishable from unshared data (Chapter 8), 26× better than the mutex — but writers must replace the whole structure. |
| Remove the sharing (per-P or per-worker state, merged periodically) | Best possible; the ceiling the sharded number is approaching. |

**Read-mostly cache:** ship the **`atomic.Pointer` snapshot swap** — readers become free, and the replace-don't-mutate rule is easy to enforce in review. If the value set is too large to copy per write, shard and use `RWMutex` per shard.

**Write-heavy cache:** ship **sharding**, with the shard count ≥ the number of cores, keys hashed to shards, and each shard's lock on its own cache line (Chapter 2's 56-byte padding — Chapter 7's experiment 5 shows what removing it costs). `atomic.Pointer` is wrong here because every write would copy the structure.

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

The `ready` flag disappears — a `nil` result *is* "not ready", and callers handle it explicitly rather than spinning. Go's atomics are **sequentially consistent** (Chapter 8), so `Store` publishes everything written to `*c` beforehand, on every architecture. The rule that keeps it correct: **replace the whole `Config`, never mutate the pointed-to one.** Measured cost of the read: 2.3 ns, indistinguishable from unshared data, and 26× cheaper than the `Mutex` alternative.

**(4) Why an arm64 load test is the wrong investment.** It buys probabilistic detection of a bug class that is *definitionally* rare — you would be hoping the window opens during the test. The race detector finds races **by construction**, from the absence of a happens-before edge, whether or not the bad interleaving ever occurs: Chapter 8's lab confirmed it flags even the case that produces the correct answer on every single run.

So: **`go test -race` in CI**, and a `-race` build on one canary instance or in the load-test environment. The cost is **8–27× CPU** on synchronization-heavy code (measured: 11.2 → 134 ns for an uncontended atomic, 16.9 → 454 ns for a mutex) plus several times the memory — which is why it belongs in CI and canaries, not production. Its limitation is worth stating in the same breath: no false positives, but plenty of **false negatives**, since it only sees the paths that execute. Running `-race` over a load generator rather than only unit tests is what closes that gap, and that *is* worth building — just not architecture-specific.

**What a weak answer misses.** "Add a mutex" without noticing the spin loop. Believing x86 correctness transfers. Arguing that atomicity of a pointer store solves an ordering problem. Investing in reproduction rather than detection.

</details>

## Part 6 — 9,000 goroutines for 200 requests

:::warning[Attempt first]
A service handling ~200 concurrent requests reports a steady **9,000 goroutines**, growing slowly over days. A goroutine profile (`/debug/pprof/goroutine?debug=2`) shows most of them in `context.propagateCancel.func1`. Memory grows with the goroutine count.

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

(1) Explain the goroutines precisely — what creates them, and why. (2) Give the one-line fix, and a second, structurally different fix. (3) A colleague says "this is why you should never wrap `context.Context`". Is that right? Justify with a measurement. (4) Separately, the team wants a 100 ms deadline per message in a consumer doing 50,000 messages/second. Estimate the cost of `context.WithTimeout` per message and decide whether it is acceptable.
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

Every handler or client call that derives from the request context spawns one. At 200 concurrent requests × several derivations each, plus any that outlive their request, 9,000 is entirely consistent. The slow growth over days points at derived contexts whose `cancel` is never called, so the watcher goroutine never exits.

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

- Read a `gctrace` line and separate live heap from allocation rate, and name mark assist as the thing that makes a *request* slow.
- Predict allocations from code, know the limits of `-m`, and know that a disabled log line still boxes.
- Distinguish scheduler latency from CPU cost, and reach for a trace rather than a profile when the question is "why did this wait".
- Read a CPU and a mutex profile, explain percentages over 100%, and quantify a contention fix before making it.
- Spot a publication race that your test machine cannot reproduce, and justify the race detector's cost.
- Explain what `context` costs and the exact condition under which wrapping it leaks goroutines.

If several parts were guesses, the chapters to revisit are named in each solution. The next module, [05 · Go Concurrency](../05-go-concurrency/index.md), builds on all of it: the patterns that make these mechanisms safe at scale.
