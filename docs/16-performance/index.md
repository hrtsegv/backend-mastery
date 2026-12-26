---
title: "16 · Performance Engineering"
description: Diagnosis over blind optimization — methodology, load testing done right, tail latency, CPU/memory/contention profiling, memory layout, I/O and compression, round trips, regression testing, and a measured catalog of Go optimizations.
---

# 16 · Performance Engineering

<span class="status status--draft">draft</span> · Stage 5 · Size L · Prerequisites: [04](../04-go-runtime/index.md), [10](../10-scalability/index.md), [15](../15-observability/index.md); recommended: [08](../08-databases/index.md)

## Why this module exists

An engineer spends a week making a function 40% faster; the service's latency does not change, because that function was 2% of the request. A load test reports a p99 of 3 ms; production sees 900 ms, because the load tool waited for slow responses instead of sending at the intended rate. A service's p99 is dominated by one in a hundred answers of twenty backends. "The database is slow" turns out to be a lock that is held during three round trips.

Performance engineering is diagnosis. This module teaches the method — measure, predict, change one thing, measure again — and the mechanisms behind the usual culprits in Go services: allocation and garbage collection, contention, the queue in front of the processor, cache misses, copying, round trips. It ends with a measured performance pass over your own projects.

## You should be able to

- Run an investigation as a sequence of measured hypotheses and write it up with before/after numbers, the noise, and a statement of what did not improve.
- Design a load test correctly (open vs. closed workload, steps, warm-up, realistic data), check the generator itself, and explain coordinated omission.
- Calculate how fan-out multiplies the tail, and choose between hedging, retry budgets, better load balancing and incomplete answers, with their costs under load.
- Profile CPU with `pprof`, state how exact a share is, find out who really pays for garbage, and decide whether PGO is worth it.
- Distinguish allocations from bytes and from memory in use, reduce them in a sensible order, and tune `GOGC`/`GOMEMLIMIT` with measurements.
- Recognize scheduler latency, limit heavy work, choose the size of portions, and read block and mutex profiles.
- Explain memory layout with hardware counters: rows and columns, pointers, branch prediction, memory bandwidth, and what SIMD means in Go.
- Recognize when `sendfile` is lost, and calculate at which speed of the connection compression pays off.
- Predict the effect of round trips on latency and on the throughput of a contended row.
- Set performance budgets, and gate regressions in CI with rules whose false alarms you know.

## Chapters

1. [40% faster, and nobody noticed](./01-where-the-time-goes.md) — shares, the critical path, two budgets, hypotheses that can fail, and a report.
2. [The load test said 3 ms, and the customers waited for a second](./02-load-testing.md) — open and closed, what `wrk`, `oha`, `vegeta` and `k6` really report, realistic data, cold starts.
3. [Every server is fast 99% of the time, and half of the users wait](./03-tail-latency.md) — fan-out, hedging and what it costs under load, budgets, two choices, incomplete answers.
4. [26% in the profile, 59% of the bill](./04-cpu-profiling.md) — samples, the cost of garbage, reading and comparing profiles, PGO.
5. [16 allocations made more garbage than 203](./05-memory-and-allocations.md) — bytes and pieces, more memory instead of more work, dangerous limits, pools, small pieces of large objects.
6. [Four reports, and every request waits](./06-contention-and-scheduling.md) — the queue in front of the processor, five remedies, the size of portions, finding a lock.
7. [The same million numbers, 1,500 times slower](./07-cache-locality.md) — cache lines, rows and columns, wrong guesses, memory bandwidth, SIMD.
8. [The logging middleware made every download seven times as expensive](./08-io-and-compression.md) — `sendfile` and what disables it, streaming, compression as a calculation.
9. [The database moved one millisecond away, and orders fell from 1,308 to 184 per second](./09-round-trips.md) — counting messages, locks across the network, new connections.
10. [Nothing was changed, and the benchmark is 89% faster](./10-regression-testing.md) — false alarms and misses, alternating, counting instead of timing, budgets.
11. [All defers removed, and 13 nanoseconds saved](./11-optimization-catalog.md) — twenty tricks with their gain, their condition, and how often they have to happen.
12. [Project: Performance pass](./12-project-performance-pass.md)
13. [Checkpoint](./13-checkpoint.md) — eight observations, an incident without a deployment, "optimize this service", five comparisons to review, six calculations, and a rubric.

A good place for a break is after Chapter 6. Chapters 1 to 3 are about the method, 4 to 9 about the usual causes, and 10 and 11 about keeping what you've gained.

## Experiments

Only one lab needs a server (PostgreSQL). Commands and running times are in `projects/labs/16-performance/README.md`.

| Experiment | What it shows |
|---|---|
| `sharelab` | Four parts of a request become 40% faster, one at a time, with little and with much load |
| `loadlab` | A server that stands still for 1 of 10 seconds, and which load tests notice. Then test data and cold starts |
| `taillab` | Fan-out, hedging, retries and load balancing, up to the point where the remedy is the cause (simulation) |
| `proflab` | How exact a share of 5% is, and who pays for garbage |
| `pgolab` | Two programs with and without profile-guided optimization |
| `alloclab` | One JSON answer in six versions, alone and in a server; `GOGC`, `GOMEMLIMIT`, pools, small pieces of large bodies |
| `mixlab` | Short requests next to long calculations, and a million tiny jobs in portions |
| `localitylab` | A sum over a million orders in seven layouts, filters, searches, several cores, SIMD |
| `copylab` | Five ways to send a file, and seven ways to compress an answer (Linux) |
| `rttlab` | A page and an order, with the database at four distances (PostgreSQL) |
| `gatelab` | How often rules for regressions are wrong, on a quiet and on a busy computer |
| `catalog` | The optimizations of Chapter 11, as benchmarks |
| `rulelab` | The incident of the checkpoint, with repairs. **Gives the solution away** |

The measured numbers come from Go 1.26.6, PostgreSQL 18.7, `wrk` 4.1.0, `vegeta` 12.13.0, `oha` 1.17.0 and `k6` 2.4.0 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U with 8 cores and 14 GB of memory, **on mains power**. That's worth a mention: on battery, the same computer runs at half its speed for the first seconds of a load, and [Chapter 10](./10-regression-testing.md) shows what this does to a comparison. The labs warn if they notice it.

## Projects

[**Performance pass**](./12-project-performance-pass.md): investigations of the connection pool (P1.3), the in-memory cache (P1.6), `minikv` (P2.3), the job queue (P2.7) and the replicated KV store (P3.1). For each of them a goal, a prediction, a measurement, one change, a gate in CI and a short report. At least one hypothesis has to turn out wrong; that's part of the deliverable.

## Source expedition

One question for both programs: **what does the number that I see *not* contain?**

1. **The CPU profiler of Go.** Begin with `StartCPUProfile` in [`runtime/pprof/pprof.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/pprof/pprof.go) and read the comment on why it's 100 Hz. Then `setThreadCPUProfiler` in [`runtime/os_linux.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/os_linux.go): which clock does the timer use, and why does the first interruption come at a random time? What follows from this for a goroutine that waits? Then follow the signal to `sigprof` in `runtime/proc.go`. What does it write down if the thread is just collecting garbage?
2. **[`encoding/json`'s encoder](https://github.com/golang/go/blob/go1.26.6/src/encoding/json/encode.go).** Follow `Marshal` for a `map[string]any` and for a struct with the same content. Where are the allocations for the map, and which of them doesn't the struct need? Check your answer with an allocation profile of `alloclab`.

## Interview perspective

"The service is slow — what do you do?" is answered well by method (measure, locate, mechanism, fix, verify) and badly by a list of optimizations. Expect follow-ups on percentiles, on the validity of load tests, and on the garbage collector.

## Checkpoint

The [checkpoint](./13-checkpoint.md) contains an incident without a deployment: the p99 of a service rises from 13 to 535 ms, and the load test of the team finds nothing. You get metrics, a trace and a profile. Find the mechanism, repair it, and prove the repair with a load test that would have found the fault. Then comes an exercise that's judged by the method and not by the speed-up: "optimize this service".
