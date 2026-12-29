---
title: "Instrumentation is cheap; the wrong instrumentation is expensive"
sidebar_label: Observability baseline
description: The whole baseline measured at 1.88 µs and 9 allocations per request (~1.9% of a core at 10k rps), why an unsampled span still costs 278 ns, why a disabled log line still pays for its arguments, ~250 bytes per metric series, and the p50 that falls to 1.6 ms during an outage.
---

# Instrumentation is cheap; the wrong instrumentation is expensive

Three incidents from the same service. A `customer_id` label is added to the request histogram "for debugging" and the metrics backend runs out of memory a week later. A forgotten debug log line builds its message with a `fmt.Sprintf` of the request body and costs 9 allocations per request for a string that is discarded, because the level filter runs *after* the arguments are built. And during a real outage the latency dashboard shows the p50 improving, so the alert never fires — Chapter 1's measured failure, arriving a second time.

None of those is caused by instrumentation being expensive. This chapter measures what the baseline actually costs, so that the budget argument is settled, and then spends the rest of its length on the three ways instrumentation is got wrong: evaluated-but-discarded work, unbounded cardinality, and aggregates that average outcomes together.

:::tip[Predict first]
(1) A `slog.Info` call on a logger whose level is `Warn` — so nothing is written. Predict its cost in ns and allocations. Then predict the same call when one argument is `fmt.Sprintf("%+v", someStruct)`.

(2) An OpenTelemetry span that is **not** sampled. Predict its cost relative to a sampled one.

(3) The full baseline for one request — a server span, three child spans at 1% sampling, one structured log line, three metric observations. Predict µs and allocations, then what percentage of one core that is at 10,000 requests/s.

(4) A request histogram labelled `method, path, status` gains a `customer_id` label with 10,000 distinct values. Predict the memory.
:::

## The baseline costs 1.9% of a core

`projects/labs/06-go-production/obslab`, six rounds through `benchstat`, machine as in Chapter 1:

| benchmark | sec/op | allocs/op |
|---|---|---|
| `SlogDisabled` | **10.72n** ± 2% | 0 |
| `SlogDisabledWithEnabledCheck` | **4.420n** ± 1% | 0 |
| `SlogDisabledExpensiveArg` | **675.9n** ± 1% | **9** |
| `SlogLogAttrs` (typed) | 745.4n ± 3% | 0 |
| `SlogWithPrebound` | 802.1n ± 3% | 0 |
| `SlogText` | 889.5n ± 3% | 0 |
| `SlogJSON` | 1.011µ ± 126% | 0 |
| `SlogInlineConstants` | 1.070µ ± 1% | 1 |
| `SlogAnyStruct` | 1.180µ ± 1% | 4 |
| `SpanNeverSample` | **278.4n** ± 27% | **3** |
| `SpanRatio1Percent` | 282.1n ± 6% | 3 |
| `SpanAlwaysSample` | 562.2n ± 41% | 4 |
| `SpanNested` (1 + 3 children, sampled) | 2.279µ ± 14% | 14 |
| **`FullBaseline`** (4 spans at 1%, 1 log, 3 metrics) | **1.879µ** ± 6% | **9** |

`SlogJSON` at ±126% and the two `AlwaysSample` rows at ±27–41% cannot support precise ratios; the sub-±6% rows can.

**The whole baseline is 1.88 µs and 9 allocations per request.** At 10,000 requests/s that is 18.8 ms of CPU per second — **about 1.9% of one core** on a 16-core machine. There is no capacity argument against instrumenting a service. Every remaining decision in this chapter is about correctness and cost *elsewhere* — memory in the metrics backend, bytes in the log pipeline, and whether the numbers mean anything.

## Three ways to pay for nothing

**A disabled log line is nearly free; its arguments are not.** 10.72 ns disabled, 4.42 ns behind an explicit `Enabled` check — both allocation-free, so leaving `Debug` calls in production code costs nothing measurable. But:

```
SlogDisabledExpensiveArg   675.9n   9 allocs
```

That call logs nothing. The `fmt.Sprintf` runs anyway, because Go evaluates arguments before the call, and `slog` can only discard the result afterwards. **[Guaranteed]** by the language, not a `slog` limitation. So the rule is specific:

> **Never build a value inside a log call.** Pass typed attributes (`slog.String`, `slog.Int`) and let the handler decide. When an argument is genuinely expensive, guard it with `Logger.Enabled` or make the type a `slog.LogValuer` so the work happens only if the record is written.

**Typed attributes and pre-bound context are free; convenience is not.** `LogAttrs` with typed attrs is **745 ns and zero allocations**. The same information with constant fields repeated inline is 1.070 µs and 1 allocation; binding them once with `With` brings it to 802 ns and zero. Handing `slog` a struct — `"order", someStruct` — costs 1.180 µs and **4 allocations**, because the handler reflects over it. The shape that follows:

```go
// Once, at startup: the fields on every line.
log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})).
    With("service", "orders", "version", buildinfo.Version)

// Per request, in middleware: the fields for this request, bound once.
reqLog := log.With("request_id", id, "route", route)
ctx := withLogger(ctx, reqLog)   // your own helper: inner layers log with the same fields

// At the boundary (Chapter 4: handled exactly once), typed and allocation-free.
reqLog.LogAttrs(ctx, slog.LevelInfo, "request complete",
    slog.String("method", r.Method), slog.Int("status", status),
    slog.Int64("ms", took.Milliseconds()), slog.String("outcome", outcome))
```

**An unsampled span is not free.** This is the measurement that most often surprises people:

```
SpanNeverSample     278.4n   3 allocs
SpanRatio1Percent   282.1n   3 allocs
SpanAlwaysSample    562.2n   4 allocs
```

Dropping from 100% to 1% sampling halves the per-span CPU and saves one allocation — it does **not** approach zero. The context propagation, the span object, and the attribute slice are built regardless; sampling decides whether the span is *recorded and exported*. **[Implementation detail]** OpenTelemetry-Go SDK v1.47. So sampling is a decision about **backend cost and storage**, not about your service's CPU, and the honest way to reduce per-request tracing cost is fewer spans, not a lower sample rate. Four spans per request (2.28 µs sampled) is a reasonable budget; a span per function call is not.

## Cardinality is memory that never shrinks

Every metrics library keeps a counter and a histogram per label combination. `obslab` builds that structure and measures it:

```
  label set                              series    heap growth bytes/series
  method, path, status                        3         0.0 MiB            0
  + customer_id (100 values)                300         0.1 MiB          237
  + customer_id (10,000)                  30000         7.4 MiB          258
  + request_id (100,000)                 300000        70.6 MiB          247
```

**~250 bytes per series**, linear, and it is held for the lifetime of the process (and far longer in the backend, which stores every series it has ever seen). The arithmetic that matters is multiplicative: a label's cardinality multiplies *every other label's*. Three statuses × 10,000 customers is 30,000 series from one innocent-looking addition, and in a real backend that is multiplied again by instance count. Prometheus also counts differently: every bucket of a classic histogram is a series there, plus `_sum` and `_count`, so these 30,000 combinations are about 480,000 series.

The rules that follow are mechanical:

- **Labels must have a small, bounded, enumerable set of values.** Method, route *template*, status class, outcome, dependency name. That is most of what a service needs.
- **Never label with an identifier.** Customer id, request id, trace id, session id, raw URL, error *message*. Those belong in logs and traces, which are designed for unbounded values and are searchable.
- **Use the route template, not the path.** `/orders/{id}` is one series; `/orders/1`, `/orders/2`, … is unbounded, and it is the most common accidental cardinality bomb because it arrives automatically from an unprepared middleware.
- **Bucket deliberately.** The thirteen histogram buckets here are most of the per-series cost; a histogram with 50 buckets is 4× the memory of one with 12 for precision nobody reads.

## RED, split by outcome

The service-level metrics worth having are **rate, errors, duration** per route — and the word that does the work is *per outcome*. `obslab` reproduces Chapter 1's trap arithmetically, with a 1–2 ms failure path and a 40–60 ms success path:

```
  failure rate          p50 all    p99 all     p50 ok     p99 ok
  0                 %     50.0ms     59.8ms     50.0ms     59.8ms
  10                %     49.0ms     59.8ms     50.1ms     59.8ms
  50                %      2.0ms     59.6ms     50.0ms     59.8ms
  80                %      1.6ms     59.0ms     49.9ms     59.8ms
```

The undifferentiated p50 falls from 50 ms to **1.6 ms** as the failure rate rises to 80%: past 50% failures the median request *is* a failure, so the "latency" metric reports the cost of failing. The success-only percentiles stay flat at 50 ms / 59.8 ms throughout and tell the truth. Note also that p99 barely moves in either column — so a dashboard watching p50 and p99 alone shows a service getting *faster* during an outage.

Hence the minimum shape, which is three metrics and not thirty:

```go
// Rate and errors: one counter, with outcome as a label (bounded: ok, client_error,
// server_error, throttled, timeout, cancelled -- Chapter 4's taxonomy).
requests := counter("http_requests_total", "route", "method", "outcome")

// Duration: a histogram with the SAME labels, so every percentile can be filtered
// by outcome. This is the line that prevents the table above.
duration := histogram("http_request_duration_seconds", "route", "method", "outcome")

// Saturation: the bounds from Chapters 1, 6 and 9, as gauges -- in-flight requests,
// pool InUse/Idle/WaitCount, queue depth. These are what say *why*.
```

Three further points that earn their place:

- **Count cancellations separately.** Chapter 7 measured that a server cannot distinguish a client cancellation from a client deadline expiry — both arrive as `context.Canceled`. Folding them into `server_error` inflates your error rate with other people's timeouts; folding them into `ok` hides your own latency problem. Give them their own outcome value.
- **Alert on the `Internal` ratio, not the error rate** (Chapter 4). Client errors rise when a caller deploys a bug; `Internal` rising is always yours.
- **Export `db.Stats()` and in-flight counts.** Chapter 9's table turns `InUse` pinned at maximum with a climbing `WaitCount` into a named diagnosis, and it is ten lines of gauge.

## Traces, logs and metrics answer different questions

The division of labour is worth stating once, because treating them as three formats for the same data is what produces expensive, useless telemetry:

- **Metrics** answer *is something wrong, and how much* — cheap, aggregated, bounded cardinality, retained for a long time. They cannot tell you about one request.
- **Traces** answer *where did this request's time go, across services* — per-request, unbounded attribute values, sampled. They are the only tool for the question "which of three concurrent dependency calls was slow", which no error chain can answer (Chapter 4).
- **Logs** answer *what exactly happened to this one request* — unbounded, expensive per byte, retained briefly. One line per request at the boundary, plus genuine events.

The thing that makes all three usable together is the **trace id in every log line and on every error path**, which is why the request-scoped logger above is bound in middleware rather than passed around. `slog`'s `...Context` methods exist for exactly this: a handler can pull the span context out and add `trace_id` automatically, and then one id moves between the three systems.

**[Common practice]** OpenTelemetry is the sane default for traces and increasingly for metrics, because it decouples instrumentation from backend. The cost is a non-trivial dependency tree and a collector to operate; a service that only needs metrics is well served by a Prometheus client alone. [Module 15](../15-observability/index.md) takes up the discipline — sampling strategies, exemplars, SLOs, and what to do with all of this during an incident. This chapter's claim is narrower: **a service that ships without RED-per-outcome, a request-scoped structured log line, and trace propagation is not finished**, and it costs 1.9% of a core to fix.

## What breaks this design?

- **1.88 µs is the in-process cost only.** It excludes serializing and shipping the data: log bytes (one 400-byte line per request at 10,000 rps is 345 GB/day), span export, and the collector's own CPU. The in-process budget is never the constraint; the pipeline is.
- **Sampling defeats the question you most want to ask.** A 1% sample almost never contains the slow request someone is asking about. Tail-based sampling in a collector fixes it and moves the decision — and the memory — out of your process.
- **Cardinality is a shared fate.** One service's bad label can exhaust a metrics backend other teams depend on. This is an argument for enforcing label sets in a wrapper rather than trusting review.
- **Structured logging makes greppable text unparseable.** JSON logs need a query tool; during an incident on a new system, `grep` on a human-readable line is sometimes faster. The usual resolution is JSON in production and text locally, which means two code paths through the handler and a difference you can accidentally rely on.
- **Metrics with the same labels do not make a trace.** The temptation to add enough labels to reconstruct a single request is how cardinality incidents start. If the question is about one request, the answer is a trace.
- **Instrumentation code is untested code.** A middleware that records the wrong status, or a label computed from a path before routing, is a silent wrong number — worse than no number. Assert on recorded metrics in tests (Chapter 12).

## Experiment

The claims under test: *the full baseline is ~1.88 µs and 9 allocations; a disabled log line is ~11 ns but its arguments still run; an unsampled span still costs ~278 ns and 3 allocations; a series costs ~250 bytes; and an undifferentiated p50 falls during an outage.*

```bash
cd projects
go test -bench . -benchmem -count 6 ./labs/06-go-production/obslab/ | tee /tmp/obs.txt
go run golang.org/x/perf/cmd/benchstat@latest /tmp/obs.txt
go test -run 'TestCardinality|TestAveraged' -v ./labs/06-go-production/obslab/
```

Predict, then measure:

1. Make the expensive argument a `slog.LogValuer` instead of a `fmt.Sprintf`, and re-run `SlogDisabledExpensiveArg`. Predict the allocations first; this is the fix for the one genuinely bad number in the table.
2. Add twelve more attributes to `SlogLogAttrs`. Predict where allocations start, and find the threshold — `slog.Record` holds a small number of attrs inline before spilling to the heap.
3. Raise `SpanNested` from 3 children to 20. Compute the per-request cost at 10,000 rps and decide whether a span per function call is affordable.
4. Change the histogram in `cardinality.go` from 13 buckets to 50 and re-measure bytes per series. Then decide which of your own histograms needs 50.
5. In `TestAveragedLatencyLies`, make the failure path *slower* than the success path (a timeout rather than a shed). Predict what the undifferentiated p50 does now, and which alert fires.
6. Add a middleware that labels by `r.URL.Path` instead of the route template, run it against 10,000 distinct ids, and measure the series count. That is the incident, reproduced in one minute.

## Exercises

1. **Design.** Specify the complete instrumentation for the order service from Chapter 2: metric names, label sets with their bounded value lists, which gauges, one log line per request with its fields, and the span structure. Justify every label as bounded.
2. **Code review.** Name the defect and symptom: `log.Info("req", "body", string(body))`; a histogram labelled `error=err.Error()`; `trace.SpanFromContext(ctx)` used but never propagated to the outbound client; a `Debug` line computing a JSON dump; counting `context.Canceled` as `server_error`; `metrics.Inc(path)` before routing.
3. **Estimation.** 12,000 requests/s, one 500-byte log line each, 30-day retention, plus 4 spans per request at 1% sampling and 500 bytes per span. Compute daily log bytes, daily span bytes, and the series count for `method(5) × route(40) × outcome(6)`. Then say which of the three will cost the most money.
4. **Debugging.** An outage: error rate up 8%, p50 and p99 both *down*, CPU down, the dependency's dashboard clean. Explain what is happening using this chapter's table, and give the one metric change that would have alerted correctly.
5. **Implementation.** Write the metrics middleware: route template (not path), bounded outcome derived from Chapter 4's `ClassOf`, in-flight gauge, and a test asserting the recorded label values for a 200, a 422, a 503 and a cancelled request.
6. **Reasoning.** Sampling reduces span cost by about half, not to zero. Explain why from the measurement, and say what that implies about reducing tracing cost in a service that is already CPU-bound.

## Common misconceptions

- **"Instrumentation is too expensive for a hot path."** The whole baseline is 1.88 µs and 9 allocations — ~1.9% of a core at 10,000 rps. The expensive parts are the pipeline and the backend, not your process.
- **"Leaving `Debug` calls in costs nothing."** The call costs 10.7 ns; its *arguments* cost whatever they cost — measured, 676 ns and 9 allocations for a discarded `Sprintf`.
- **"Sampling at 1% makes tracing nearly free."** It halves per-span CPU and removes one allocation; an unsampled span is still 278 ns and 3 allocations. Sampling is about export and storage.
- **"One more label is harmless."** ~250 bytes per series, multiplied by every other label's cardinality, retained forever: one `customer_id` with 10,000 values cost 30,000 series and 7.4 MiB in-process.
- **"p50 and p99 latency tell you the service is healthy."** Measured: the undifferentiated p50 fell to 1.6 ms at an 80% failure rate while the success-path p50 stayed at 50 ms. Split every duration metric by outcome.
- **"Structured logging is just JSON instead of text."** It is the difference between a field you can aggregate and a string you can grep. `slog`'s typed attributes are also allocation-free, which the `fmt`-formatted equivalent is not.
- **"Metrics, logs and traces are three views of the same data."** They answer different questions at different costs; the thing that unites them is a trace id present in all three.

## Interview perspective

Observability questions reward specificity about *what you record and why*, not tool names. The strongest single move is RED split by outcome, with the reason: an undifferentiated latency percentile improves during an outage because failing is cheaper than succeeding. Being able to state cardinality as an arithmetic constraint — bounded label values only, identifiers go in logs and traces, route template not path — demonstrates having operated a metrics backend rather than read about one. Knowing that an unsampled span still costs real CPU, so sampling is a storage decision, is a good differentiator. Expect "what would you add to an uninstrumented service first", where the answer is one counter and one histogram labelled by route and outcome, in-flight and pool gauges, and one log line per request at the boundary with a trace id — and "how do you keep logs useful at scale", where sampling, level discipline and one-line-per-request beat volume.

## Solution to the prediction

(1) A disabled `slog.Info` is **10.72 ns and zero allocations** (4.42 ns with an explicit `Enabled` check). The same call with a `fmt.Sprintf` argument is **675.9 ns and 9 allocations** — the argument is evaluated whether or not the record is written.

(2) An unsampled span is **278.4 ns and 3 allocations**, against a sampled span's 562.2 ns and 4 — about half, not nearly zero. Sampling governs recording and export, not span creation.

(3) The full baseline is **1.879 µs and 9 allocations**, which at 10,000 requests/s is 18.8 ms of CPU per second — **≈1.9% of one core**.

(4) 10,000 customer ids × 3 statuses = **30,000 series at 7.4 MiB** in-process, ~250 bytes each, held for the life of the process and longer in the backend.

## Summary

- The complete baseline costs 1.88 µs and 9 allocations per request — ~1.9% of a core at 10k rps. There is no capacity argument for shipping uninstrumented.
- A disabled log line is ~11 ns, but Go evaluates its arguments regardless: never build a value inside a log call. Use typed attributes (745 ns, zero allocations), bind constants once with `With`, and never hand `slog` a struct.
- An unsampled span still costs ~278 ns and 3 allocations. Sampling reduces export and storage, not per-request CPU; reduce spans, not the sample rate, to save CPU.
- A metric series costs ~250 bytes and never shrinks, and each label multiplies the others: labels must be bounded and enumerable, identifiers belong in logs and traces, and the route *template* is the label.
- Split every duration metric by outcome. Measured: the undifferentiated p50 fell from 50 ms to 1.6 ms as failures rose to 80%, while the success-path p50 never moved.
- Count cancellations as their own outcome, alert on the `Internal` ratio rather than the error rate, and export the bounds from Chapters 1, 6 and 9 as gauges.
- Metrics say whether something is wrong; traces say where a request's time went; logs say what happened to one request. A trace id in all three is what makes them one system.

## Further reading

- [`log/slog` package documentation](https://pkg.go.dev/log/slog) — Go team (docs). `LogAttrs`, `LogValuer`, `Enabled`, and the handler contract; short, and it explains every number in the slog table.
- [OpenTelemetry Go: sampling and the tracer SDK](https://opentelemetry.io/docs/languages/go/sampling/) — OpenTelemetry (docs). What a sampler decides and when, which is why an unsampled span is not free.
- [The RED Method](https://grafana.com/blog/the-red-method-how-to-instrument-your-services/) — Tom Wilkie, Grafana Labs (blog). Rate, errors, duration as the minimum service-level set, and why it is per-service rather than per-resource.
- [Prometheus: naming and cardinality guidance](https://prometheus.io/docs/practices/naming/) — Prometheus (docs). The bounded-label rule stated by the people who have to store the result.
