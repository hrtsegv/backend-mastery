---
title: "The measurement toolkit"
description: Benchmarks that do not lie, every profile type and what it answers, the execution trace, GODEBUG knobs, and the six ways this module's own measurements went wrong before they were caught.
---

# The measurement toolkit

Every previous chapter in this module made claims with numbers attached. This chapter is how those numbers were produced, and — more usefully — the six occasions when a measurement for this module was **wrong**. Five were caught before they became a claim. The sixth stood in Chapter 8 for a while. Every one of them is a mistake you will make.

The discipline this chapter teaches is not "use `pprof`". It is: *know what question you are asking, choose the instrument that answers that question, and distrust your first result.*

:::tip[Predict first]
You benchmark `any(42)` in a loop and see 0 allocs/op. You benchmark `make([]byte, 4096)` in a loop and see 0 allocs/op. You benchmark a function at 1.1 ns/op on Monday and 3.4 ns/op on Tuesday, on the same machine with the same code. Which of these three results is real? What is wrong with the other two?
:::

## Benchmarks that do not lie

### Use `b.Loop()`

Since Go 1.24, write this:

```go
func BenchmarkThing(b *testing.B) {
    setup()
    for b.Loop() {
        sink = thing(input)
    }
}
```

not `for i := 0; i < b.N; i++`. `b.Loop` does three things the old form does not, and the documentation is explicit about them: it resets the timer on first call (so setup is free) and stops it when it returns false (so cleanup is free), and **it keeps arguments, results, and assigned variables inside the loop alive**, implemented as a compiler transformation wrapping them in `runtime.KeepAlive`. That last one removes an entire class of benchmark that measured nothing because the compiler deleted the work. Note the constraint: it applies only to statements syntactically inside the braces, and the condition must be written exactly `b.Loop()`.

You still need `b.ReportAllocs()` (or `-benchmem`) to see allocations. And `b.RunParallel` has no such protection: there you keep the results alive yourself. Add them up in a local variable of each goroutine and publish the sum once, after the loop. Don't assign them to a shared package variable in the loop (the last row of the table below shows why).

### Never trust one run: `benchstat`

A single `go test -bench` number is an anecdote. Run `-count 6` or more and feed it to `benchstat`, which reports the median and a variation band:

```bash
go test -run '^$' -bench . -benchmem -count 6 ./pkg/ > new.txt
benchstat new.txt
benchstat old.txt new.txt      # A/B, with a significance test
```

Read the ± column before the value. Anything above about ±10% means the number is not ready to be quoted, and the fix is usually a longer `-benchtime`, not more counts. A concrete case from Chapter 7: `ContendedRWMutexRead` first measured **43.80 ns ± 142%** — unusable. At `-benchtime 2s -count 8` it became **43.80 ns ± 2%**. Same value, entirely different confidence.

### The noise floor

A benchmark measuring 1–3 ns is measuring a handful of cycles, and the loop machinery is a meaningful fraction of it. Chapter 1's dispatch comparison originally reported `Concrete-16` at **1.149 ns**; a repeat run on the same machine and the same code gave **3.352 ns**. Neither number was wrong; both were meaningless.

The fix is to **do the work many times per iteration** and compare totals. Chapter 9's dispatch numbers sum 1,024 elements per iteration, which puts the measurement in microseconds where it is stable to ±1–3%, and the ratios reproduce across runs. If your benchmark is below ~10 ns, batch it.

### Know which machine you are on

This module's machine is a laptop, and it moves between two clock regimes about 2.5–3× apart depending on power and thermals. The same benchmark, same binary, same day:

```
fast regime:      atomic.Int64.Add  7.2 ns   Mutex Lock+Unlock  20.5 ns
throttled regime: atomic.Int64.Add 21.4 ns   Mutex Lock+Unlock  43.5 ns
```

Every absolute number in this module would be wrong by 3× if quoted from the wrong regime. Two defences, and you want both:

1. **State claims as ratios measured within one run.** Ratios survived both regimes to within a few percent everywhere in this module.
2. **Record a reference measurement with every session.** `projects/labs/01-foundations/ladder` prints a latency ladder; the atomic-add line tells you which regime you are in before you start.

On a server, the equivalent checks are CPU frequency scaling governor, whether you are sharing a host, and — from Module 02 — whether a cgroup quota is throttling you.

### Know your clock's resolution

`testing.B` measures many iterations and divides, so benchmarks are immune to this. Hand-rolled timing is not. On this module's Windows machine, `time.Now()` advances in steps of **~0.5 ms** — measured by spinning on `time.Now()` until it changes (smallest step 506 µs, typical 550–610 µs). Any interval shorter than that reads as **`0s`**, and anything a little longer reads as one step. That is why `ctxlab`'s propagation test printed `0s` for 100 contexts in Chapter 10, and why Module 05's cancellation-latency lab is run in the Linux container, where the same measurement resolves tens of microseconds. Before trusting a hand-timed duration under a few milliseconds, measure the clock's step on that machine; if the result is zero or a round multiple of it, you measured the clock, not the code.

### The six ways this module's own measurements lied

Each of these produced a plausible, wrong number. The last one became a published claim:

| Symptom | Cause | Fix |
|---|---|---|
| Boxing benchmarks showed **0 allocs/op** for every type | The boxed value was a constant, so the compiler had boxed it at build time | Box a variable that is computed in the loop |
| `sync.Pool` looked only **2×** better than allocating | The "allocation" baseline was a 4 KiB buffer that never escaped, so it was stack-allocated (Chapter 3) | Force the baseline to escape — the real factor was **67×** |
| `BoxStruct` reported **7 B/op and 0 allocs/op** | `testing` truncates to integers; the real values were just under 8 and just under 1 | Add a larger case (32-byte struct) where the numbers are unambiguous |
| `ContendedRWMutexRead` at **±142%** | Too-short run for a contended, bimodal workload | `-benchtime 2s -count 8` → ±2% |
| `benchstat` reported "missing iteration count" | `go test … \| tee f \| head` killed the test with SIGPIPE mid-run (Module 02, Chapter 9) | Write to a file, read it separately |
| Reading through an `atomic.Pointer` cost **2.29 ns**, a private copy 2.20 ns, and locks looked only 18–26× worse | All 16 goroutines stored each result in one package-level variable; the benchmark measured that shared write | Sum locally, publish once — **0.14 ns**, and locks are 340–500× worse |

The common thread: **every one of them produced a believable number.** None crashed, none warned. In the last one two numbers were nearly equal, which looked like a nice confirmation ("sharing costs nothing") and was a warning: both rows measured the same wrong thing. The only defence is to ask, of every surprising result, "what would this look like if the benchmark were measuring the wrong thing?" and then check that specific hypothesis.

## The profiles, and what each one answers

Six profile types, each answering a different question. Choosing the wrong one is the most common waste of an afternoon.

| Profile | Question it answers | How to get it |
|---|---|---|
| **CPU** | Where is CPU time going? | `-cpuprofile`, or `/debug/pprof/profile?seconds=30` |
| **Heap** (`inuse_space`) | What is live in memory right now? | `-memprofile`, or `/debug/pprof/heap` |
| **Allocs** (`alloc_space`) | What is *allocating*, cumulatively? | the same profile, `-sample_index=alloc_space` |
| **Block** | What is blocking, and for how long? | `-blockprofile`, needs `runtime.SetBlockProfileRate` |
| **Mutex** | Which locks are contended? | `-mutexprofile`, needs `runtime.SetMutexProfileFraction` |
| **Goroutine** | What are all these goroutines doing? | `/debug/pprof/goroutine?debug=2` |

The distinction that matters most: **heap answers "why is my RSS 4 GB", allocs answers "why is my GC running constantly"** (Chapter 4: frequency is driven by allocation *rate*, not live size). They are the same profile with different sample indices, and people routinely read one while asking the other's question.

Here is a real CPU profile from Chapter 7's contended-mutex benchmark, and it is worth reading line by line because it shows the mechanism rather than just the cost:

```
Duration: 3.73s, Total samples = 13720ms (368.25%)
      flat  flat%   sum%        cum   cum%
    4560ms 33.24% 33.24%     4560ms 33.24%  runtime.procyieldAsm
    2190ms 15.96% 49.20%     7690ms 56.05%  internal/sync.(*Mutex).lockSlow
    1130ms  8.24% 57.43%     1130ms  8.24%  runtime.semasleep
     900ms  6.56% 63.99%     3190ms 23.25%  internal/sync.(*Mutex).Unlock
     840ms  6.12% 70.12%     8530ms 62.17%  internal/sync.(*Mutex).Lock
     840ms  6.12%           …                runtime.semawakeup
```

- **`368.25%`** — samples exceed wall time because 16 goroutines ran concurrently. CPU profiles measure CPU-seconds, not wall-seconds.
- **`procyieldAsm` at 33%** is the PAUSE instruction — this is Chapter 7's `active_spin_cnt = 30` spinning, a third of all CPU burned waiting.
- **`semasleep` + `semawakeup` at 14%** is the parking and waking when spinning failed.
- **`flat` vs `cum`**: `Lock` is 6% flat but 62% cumulative — it does little itself and calls the expensive things. Sort by `flat` to find the code that burns CPU; read `cum` to find who is responsible for it.

And the mutex profile from the same run:

```
Type: delay
Showing nodes accounting for 47.94s, 100% of 47.94s total
    47.68s 99.46%  sync.(*Mutex).Unlock
```

Two things to notice. **47.94 seconds of delay in a 3.73-second run** — delay is summed across all waiting goroutines, so it exceeds wall time the same way CPU samples do. And the delay is attributed to **`Unlock`**, not `Lock`: Go records contention at the point where a holder releases a lock that someone was waiting for. Looking for your contended lock under `Lock` will not find it.

Useful commands beyond `-top`:

```bash
go tool pprof -top -nodecount=15 cpu.out
go tool pprof -list 'myFunc' cpu.out          # line-by-line inside one function
go tool pprof -peek 'runtime.mallocgc' cpu.out # who calls this
go tool pprof -http=: cpu.out                  # flame graph and call graph in a browser
go tool pprof -base old.out new.out            # the diff — what changed
```

`-base` is the one people forget and the one that answers "did my fix work?" directly.

### In production

`net/http/pprof` exposes all of this over HTTP. Two rules:

- **Never expose it on a public listener.** It hands out heap contents, goroutine stacks, and a CPU-burning endpoint. Put it on a separate internal port.
- **Block and mutex profiling are off by default** and cost something when on. `runtime.SetMutexProfileFraction(100)` (sample 1 in 100 contention events) and `runtime.SetBlockProfileRate(10_000_000)` (1 in ~10 ms of blocking) are usual starting points **[Common practice]** — cheap enough to leave on, informative enough to matter. CPU profiling at the default 100 Hz costs a few percent and is safe to take on demand.

## The execution trace

`runtime/trace` answers what no profile can: *why was this goroutine not running?*

```go
f, _ := os.Create("trace.out")
trace.Start(f)
defer trace.Stop()
```

```bash
go test -trace trace.out ./pkg/
go tool trace trace.out
```

The rule of thumb from Chapter 5, worth repeating because it is the single most common tooling mistake in Go performance work: **a CPU profile answers throughput questions ("where is the CPU going?"); a trace answers latency questions ("why did this 2 ms of work take 40 ms?")**. Time spent *not running* — scheduler latency, GC assist, blocking — is invisible to a CPU profile by construction, because there is no CPU sample to take.

In the trace UI, the views in order of usefulness: **goroutine analysis** (per-goroutine time split into executing / runnable / syscall / GC assist / blocked), the **scheduler latency profile** (runnable-to-running delay — Chapter 5's measurement), the **syscall blocking profile**, and the timeline last, because it is expensive to read.

Traces are big — tens of MB per second — so capture seconds, not minutes.

## `GODEBUG` and `runtime/metrics`

Zero-instrumentation observability, all **[Implementation detail]** in format but stable enough to rely on operationally:

| Knob | Shows |
|---|---|
| `GODEBUG=gctrace=1` | one line per GC: phases, heap before/after, goal, CPU share (Chapter 4) |
| `GODEBUG=schedtrace=1000` | scheduler state each second: idle Ps, threads, run-queue depths (Chapter 5) |
| `GODEBUG=schedtrace=1000,scheddetail=1` | the same, per-P and per-M — verbose, occasionally essential |
| `GODEBUG=inittrace=1` | package init times, for slow startup |
| `GODEBUG=madvdontneed=1` | changes how memory is returned to the OS (Module 02) |
| `GOGC`, `GOMEMLIMIT` | the two GC knobs (Chapter 4) |
| `GOMAXPROCS` | Ps; derived from the cgroup quota on Go 1.25+ (Chapter 5) |

For programmatic monitoring prefer **`runtime/metrics`** over `runtime.ReadMemStats`: it is the supported, versioned interface, it does not stop the world, and it exposes things `MemStats` does not — `/gc/pauses:seconds` as a histogram, `/sched/latencies:seconds`, `/gc/heap/goal:bytes`, `/cpu/classes/gc/total:cpu-seconds`. The GC lab in Chapter 4 uses exactly these. `ReadMemStats` remains useful for a quick one-off in a test.

## Escape analysis and the compiler as a measuring instrument

Before you benchmark, ask the compiler — it is free and exact:

```bash
go build -gcflags='-m' ./pkg          # escape and inlining decisions
go build -gcflags='-m -m' ./pkg       # with reasons, including inlining cost vs budget
go build -gcflags='-S' ./pkg          # assembly
go tool objdump -s 'main\.hot' ./bin  # one function from a built binary
go build -gcflags='-d=ssa/check_bce/debug=1' ./pkg   # bounds checks not eliminated
```

Chapters 1, 3, and 9 all used these: the devirtualization decision, the escape reasons, the generic instantiation symbols. A `-m` run takes two seconds and answers questions a benchmark answers ambiguously in two minutes.

## A workflow

The order matters, and most wasted effort comes from starting in the middle:

1. **Have a number and a target.** "p99 is 340 ms, we need 100 ms." Without this you are optimizing for a feeling.
2. **Decide whether it is throughput or latency.** CPU/heap profile for the first; trace for the second. Getting this wrong costs the most time.
3. **Measure in production or a faithful load test.** Microbenchmarks answer "is A faster than B", never "is this my bottleneck".
4. **Profile, and read `cum` before `flat`** to find the responsible subsystem, then `flat` to find the code.
5. **Form a mechanism hypothesis** — from Chapters 1–10 — and predict what a fix will change *and by how much*. Writing the prediction down first is what turns a change into an experiment.
6. **Change one thing.** Re-measure with `benchstat old.txt new.txt` or the profile diff (`pprof -base`).
7. **Keep the number.** A `REPORT.md` with before/after and the machine, so the next person does not redo it.

Step 5 is what this whole module has been for. An engineer who can say "this is mutex contention, sharding will cut it by roughly 100× because the cache line stops bouncing" and is then right is doing something categorically different from one who tries things.

## Experiment

```bash
cd projects/labs

# a real profile of a known-contended workload
go test -run '^$' -bench ContendedMutex -benchtime 3s \
  -cpuprofile /tmp/cpu.out -mutexprofile /tmp/mutex.out ./04-go-runtime/synclab/
go tool pprof -top -nodecount=10 /tmp/cpu.out
go tool pprof -top -nodecount=5 /tmp/mutex.out

# the diff workflow
go test -run '^$' -bench 'Contended(Mutex|Sharded)' -count 6 ./04-go-runtime/synclab/ > /tmp/a.txt
benchstat /tmp/a.txt
```

Predict, then measure:

1. Profile `BenchmarkContendedSharded` and compare its CPU profile with `ContendedMutex`'s. Where did `procyieldAsm` go? Does the profile explain the 175× from Chapter 7?
2. Take a heap profile (`inuse_space`) and an allocs profile (`alloc_space`) of the same run of `gclab`. Why do they disagree, and which one would you use to explain a high GC CPU share?
3. Deliberately break a benchmark: box a constant and confirm you get 0 allocs/op. Now box a variable. This is the trap from the table above; produce it on purpose so you recognize it.
4. Run the same benchmark at `-benchtime 100ms`, `1s`, and `5s` with `-count 10`. Plot the ± band against benchtime. Where is the knee?
5. Capture a trace of `schedlab`'s 64-spinner phase and find the heartbeat goroutine's "runnable" time in the goroutine analysis view. Compare with the p50 the program printed.

## Exercises

1. **Diagnose.** A service's CPU profile is flat — no function above 4%. Latency p99 is 10× p50. What do you do next, and why is the CPU profile the wrong instrument?
2. **Review.** What does this benchmark actually measure?

   ```go
   func BenchmarkParse(b *testing.B) {
       data := []byte(`{"a":1}`)
       for b.Loop() {
           var v map[string]int
           json.Unmarshal(data, &v)
       }
   }
   ```

3. **Reasoning.** A mutex profile shows 47 s of delay over a 4 s run. Explain how that is possible and what you would conclude.
4. **Design.** Write the measurement plan for a claim you would defend in a design review: "switching this cache from `RWMutex` to sharded locks will improve p99 by at least 30% at our current load." Say what you measure, in what order, and what result would falsify the claim.
5. **Estimation.** You have a 30-second CPU profile at the default 100 Hz. How many samples is that, and how small a hot spot can you resolve with reasonable confidence? What does that imply about profiling a function that runs for 50 µs per request?

## Common misconceptions

- **"The benchmark says it's faster, so it's faster."** Check ±, check that the compiler did not delete the work, check that the baseline is doing what you think.
- **"`-benchmem` shows 0 allocs, so there are none."** Or the value was a constant, or it was stack-allocated, or the numbers truncated. Three of this module's six measurement failures were exactly this.
- **"A CPU profile will find my latency problem."** Only if the latency is CPU. Waiting produces no samples; use a trace.
- **"The heap profile shows what's allocating."** It shows what is *live*. `alloc_space` shows what allocated.
- **"Mutex contention shows up under `Lock`."** It is attributed to `Unlock`.
- **"More `-count` fixes a noisy benchmark."** Not if the run is too short for the workload's own distribution. Increase `-benchtime` first.
- **"Profiles in production are too risky."** CPU profiling costs a few percent; mutex and block sampling at moderate rates cost little. Not having them when an incident happens costs more.

## Interview perspective

"How would you find out why this service is slow?" is the most common senior systems question there is, and the strong answer is a *procedure*, not a tool list: establish the number and the target, classify it as throughput or latency, pick the matching instrument, form a mechanism hypothesis, predict the size of the fix, change one thing, re-measure. Knowing that the heap and allocs profiles answer different questions, that mutex delay is attributed to `Unlock`, and that a trace is the only way to see time spent not running, are all cheap signals that you have done this for real rather than read about it.

## Solution to the prediction

**`any(42)` at 0 allocs/op is real** — 42 is in the runtime's `staticuint64s` table (Chapter 9), so boxing it genuinely does not allocate. **`make([]byte, 4096)` at 0 allocs/op is a lie**: the buffer never escapes, so it is stack-allocated (Chapter 3), and the benchmark is measuring nothing like the heap allocation you meant to measure — this is the bug that made `sync.Pool` look 2× better instead of 67×. **1.1 ns on Monday and 3.4 ns on Tuesday are both meaningless**: the measurement is at the noise floor *and* the machine changed clock regimes. Batch the work so the measurement lands in microseconds, and quote the ratio rather than the absolute.

## Summary

- Use `b.Loop()`: it times only the loop and keeps the loop body's values alive, killing an entire class of benchmark that measured nothing.
- One run is an anecdote. `-count 6` plus `benchstat`, read the ± before the value, and fix a wide band with `-benchtime` before `-count`.
- Below ~10 ns you are measuring the loop; batch the work. And know which machine state you are in — this module's laptop varies 2.5–3× between clock regimes, which is why every claim here is a ratio.
- Six real measurement failures in this module: a boxed constant, a stack-allocated baseline, integer truncation, too-short contended runs, SIGPIPE truncating a benchmark, and a shared sink. All produced believable numbers.
- CPU for "where is time spent", allocs for "why is the GC busy", heap for "why is RSS large", mutex (attributed to `Unlock`) and block for waiting, goroutine for leaks — and a trace for anything about time spent *not* running.
- `GODEBUG` gives zero-instrumentation views of GC and scheduler; `runtime/metrics` is the supported programmatic interface; `-gcflags=-m` answers escape and inlining questions in two seconds.
- The workflow: number and target → throughput or latency → right instrument → mechanism hypothesis with a predicted magnitude → one change → re-measure → write it down.

## Further reading

- [Profiling Go Programs](https://go.dev/blog/pprof) — The Go Blog (article). The original worked example; dated in its API but the method is exactly right.
- [`runtime/metrics`](https://pkg.go.dev/runtime/metrics) and [`runtime/pprof`](https://pkg.go.dev/runtime/pprof) package documentation (docs). The metric names are stable and versioned; skim the list once so you know what exists.
- [Go execution tracer](https://pkg.go.dev/runtime/trace) documentation and the `go tool trace` UI (docs). Read after Chapter 5; the vocabulary is what makes the views legible.
