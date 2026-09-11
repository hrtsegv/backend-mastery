---
title: "16 · Performance Engineering"
description: Diagnosis over blind optimization — methodology, latency distributions and tail latency, CPU/memory/contention profiling, cache locality, syscalls and serialization, database and network bottlenecks, load testing done right, regression testing, and a measured catalog of Go optimizations.
---

# 16 · Performance Engineering

<span class="status status--planned">planned</span> · Stage 5 · Size L · Prerequisites: [04](../04-go-runtime/index.md), [10](../10-scalability/index.md), [15](../15-observability/index.md)

## Why this module exists

An engineer spends a week making a function 40% faster; the service's latency does not change, because that function was 2% of the request. A load test reports a p99 of 30 ms; production sees 900 ms, because the load tool waited for slow responses instead of sending at the intended rate. A service's p99 is dominated by one in fifty requests that fan out to twenty backends. "The database is slow" turns out to be a connection pool of eight and forty goroutines waiting for it.

Performance engineering is diagnosis. This module teaches the methodology — measure, hypothesize, change one thing, measure again — and the mechanisms behind the usual culprits in Go services: allocation and GC, contention, scheduler latency, cache misses, syscalls, serialization, round trips, and queueing. It ends with a measured performance pass over your own projects.

## You should be able to

- Run an investigation as a sequence of measured hypotheses and write it up with before/after numbers, error bars, and a statement of what did not improve.
- Explain latency distributions and tail latency; explain coordinated omission and why most load tests are wrong; use HDR histograms; explain the tail-at-scale fan-out formula and mitigations (hedging, tied requests, backup requests).
- Profile CPU with `pprof`, read flame graphs, account for inlining and sampling, and identify the common Go CPU sinks.
- Profile memory and allocations, distinguish heap-in-use from allocation rate, reduce allocations with justified techniques (`sync.Pool`, buffer reuse, avoiding escapes, arenas where applicable), and tune `GOGC`/`GOMEMLIMIT` with measurements.
- Diagnose contention (block and mutex profiles), scheduler latency (`runtime/trace`), and goroutine explosion; apply striping, batching, and bounded concurrency.
- Explain CPU cache locality, struct layout, SoA vs. AoS, false sharing, and prefetch-friendly access; explain what "vectorization" means and where Go can and cannot exploit it.
- Quantify syscall overhead, buffering, zero-copy paths (`sendfile`, `splice`), JSON vs. protobuf cost, and compression trade-offs.
- Diagnose network and database bottlenecks: round trips, N+1, pool sizing, batching and pipelining, prepared statements.
- Design a load test correctly (open vs. closed workload, ramp, warm-up, realistic data, coordinated-omission-free tooling) and interpret its results.
- Set performance budgets and gate regressions in CI with `benchstat` and p99 tracking.

## Planned chapters

1. **Methodology** — define, measure, hypothesize, profile, change one thing, measure; USE/RED as starting points; the "which 2% matters" problem; writing a performance report.
2. **Latency distributions and tail latency** — percentiles, HDR histograms, coordinated omission, tail at scale, hedged and tied requests, when to give up on a request.
3. **CPU profiling** — `pprof` internals (sampling, signals), flame graphs, inlining effects, common sinks (serialization, maps, interfaces, reflection, logging).
4. **Memory and allocations** — heap vs. alloc profiles, GC pressure, escape analysis in practice, `sync.Pool` and its GC interaction, arenas, `GOMEMLIMIT` tuning; measured.
5. **Contention and scheduling** — block/mutex profiles, striping, batching, scheduler latency in traces, goroutine count as a cost.
6. **Cache locality and layout** — struct layout, SoA vs. AoS, false sharing, branch prediction, SIMD in Go (compiler and assembly), measured.
7. **Syscalls, I/O, and serialization** — syscall overhead, buffering, zero-copy, JSON/protobuf/msgpack costs, compression trade-offs; measured.
8. **Network and database bottlenecks** — round-trip accounting, N+1, pool sizing, batching, pipelining, prepared statements, connection reuse.
9. **Load testing done right** — open vs. closed models, tools (`k6`, `vegeta`, `oha`, `wrk2`), ramp and warm-up, realistic data, reading results, reproducing production shape.
10. **Regression testing** — benchmark CI, `benchstat`, p99 tracking, budgets, catching regressions before release.
11. **A measured catalog of Go optimizations** — each with a benchmark, the mechanism, and the condition under which it does not help.
12. **Checkpoint.**

## Projects

**Performance pass.** Investigations on P1.3 (connection pool), P1.6 (in-memory cache), P2.3 (`minikv`), P2.7 (job queue), and P3.1 (replicated KV): for each, a hypothesis, a profile, a change, a measurement, and a short report. Expect at least one hypothesis to be wrong; that is part of the deliverable.

## Source expedition

`runtime/pprof` and how CPU sampling works; `encoding/json`'s encoder to see where allocations come from. Question: "what exactly is being sampled, and what does the profile therefore miss?"

## Interview perspective

"The service is slow — what do you do?" is answered well by method (measure, locate, mechanism, fix, verify) and badly by a list of optimizations. Expect follow-ups on percentiles, load-testing validity, and GC.

## Checkpoint

Theme: the p99 incident — a service whose p99 went from 80 ms to 2 s with no deploy, presented with metrics, traces, profiles, and a trace of the runtime. Investigate in order, explain the mechanism, fix, and prove the fix with a correct load test. Followed by an "optimize this service" exercise judged on methodology, not just speedup.
