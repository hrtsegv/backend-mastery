---
title: "15 · Observability"
description: Observability as an engineering discipline — structured logging, metrics and cardinality, tracing and context propagation, OpenTelemetry in Go, SLO-based alerting, debugging distributed systems, and the cost of all of it at scale.
---

# 15 · Observability

<span class="status status--draft">draft</span> · Stage 5 · Size M · Prerequisites: [06](../06-go-production/index.md); recommended: [10](../10-scalability/index.md), [11](../11-distributed-foundations/index.md), [14](../14-messaging/index.md)

## Why this module exists

The dashboard is green and customers are failing. A metric with a `user_id` label has just cost the company its metrics cluster. An alert fires every night at 3 a.m. and everyone has learned to ignore it. A request touches nine services and nobody can say which one added the 800 ms. The logs say "error processing request" four thousand times a minute with no request id. The p99 on the dashboard is an average of p99s.

Observability is not three products. It is the discipline of designing a system so that any question about its behavior — including questions nobody thought to ask — can be answered from its outputs, at a cost that scales. This module teaches that discipline, has you apply it to every project built so far, and sets up the diagnosis work of the next two modules.

## You should be able to

- Distinguish monitoring from observability (known-unknowns vs. unknown-unknowns) and design outputs for the questions that must be answerable during an incident.
- Design structured logs with a schema, correlation ids, sampling, levels that mean something, PII discipline, and a cost model; use `slog` well.
- Design a metric set: types, label design with bounded cardinality, histograms (classic buckets vs. native/sparse), RED/USE/golden signals, the Prometheus data model, essential PromQL, recording rules; explain what a percentile computed from histogram buckets does and does not mean, and why percentiles cannot be averaged.
- Instrument with tracing: spans, attributes, context propagation (W3C `traceparent`), head vs. tail sampling, exemplars linking metrics to traces; explain the OpenTelemetry SDK/Collector architecture and deploy it.
- Instrument a Go service and its clients with OpenTelemetry so a request is followable across services, queues, and databases.
- Write SLO-based (burn-rate) alerts and explain why symptom-based alerting beats cause-based; design dashboards that answer questions rather than display data; write runbooks.
- Debug a distributed failure from correlated logs, metrics, and traces with a systematic search-narrowing method; use continuous profiling in production.
- Estimate and control observability cost at scale: sampling, retention, cardinality budgets, build vs. buy.

## Chapters

1. [70% of their payments failed, and every dashboard was green](./01-questions-nobody-prepared.md) — known and unknown questions, wide events, and why more labels aren't the answer.
2. [The log collector hung, and so did the shop](./02-structured-logging.md) — one event per request, what happens when the reader is slow, what must never be in it, selecting.
3. [Five errors, and an increase of zero](./03-metrics-and-cardinality.md) — what Prometheus stores, four ways from a right counter to a wrong number, and the price of a label.
4. [All requests take 275 ms, and the dashboard says 497](./04-histograms.md) — percentiles from buckets, bounds at the promise, native histograms, and how many requests a p99 needs.
5. [One order, one trace, and six ways to lose the thread](./05-tracing.md) — context across processes, goroutines and queues, the critical path.
6. [We kept 1% of the traces, and 2 of 333 errors](./06-sampling.md) — deciding at the start or at the end, weights, exemplars.
7. [15,392 of 20,000 spans were lost, and nobody was told](./07-opentelemetry-in-go.md) — SDK and Collector, four silent losses, tests for instrumentation.
8. [36 alarms in six hours, and everybody had muted the channel](./08-slo-alerting.md) — symptoms, budgets, burn rates, tests for rules, runbooks and dashboards.
9. [Four hours, five theories, and one slow instance](./09-debugging-distributed-systems.md) — a method, one solved incident and three for you, flight recorder, profiles with labels.
10. [$256,000 a month for six log lines](./10-observability-at-scale.md) — what everything costs, why a sample takes 1.3 bytes, budgets, retention, build or buy.
11. [Project: Instrumentation pass](./11-project-instrumentation-pass.md)
12. [Checkpoint](./12-checkpoint.md) — eight observations, slow bookings although everybody is fast, five alert rules, a bill, six decisions, and a rubric.

A good place for a break is after Chapter 6. Chapters 1 to 6 are about the signals themselves, and 7 to 10 about working with them.

## Experiments

Three of the labs use real servers: Prometheus, the OpenTelemetry Collector, Jaeger and Grafana, all in one compose file. Commands and running times are in `projects/labs/15-observability/README.md`.

| Experiment | What it shows |
|---|---|
| `widelab` | One fault in a million requests: invisible with 4 labels, found in 3 steps with 1 event per request |
| `sloglab` | A reader that hangs, sampling with weights, the size of a line, secrets |
| `countlab` | Prometheus and four correct counters: 5 errors that are 0, and a rate of 334,124 per second |
| `cardlab` | 100,000 customers and four deployments, and what `sample_limit` does |
| `histlab` | Four distributions in three kinds of histogram, and the noise of a p99 |
| `tracelab` | Six ways to break a trace, and a waterfall with its critical path |
| `samplelab` | Six strategies for 300,000 traces: 2, 17 or 333 of 333 errors |
| `otellab` | Where the SDK loses data without an error. With an example of tests |
| `burnlab` | Six alert rules against six months |
| `shoplab` | **A small shop with four incidents to search for**: dashboard, traces and logs |
| `flightlab` | A slow request, seen from inside the process, and a CPU profile by customer |
| `costlab` | Bytes per span and sample, and what a day of everything costs |
| `trainlab` | The incident of the checkpoint, with repairs. **Gives the solution away** |

The four servers together need about 700 MB of memory. The measured numbers come from Go 1.26.6, OpenTelemetry for Go 1.47, Prometheus 3.17.0, Collector 0.167.0, Jaeger 2.23.0 and Grafana 13.4.1 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U **on battery**. Intervals are much shorter than in production (a scrape every second), so that the labs end quickly.

## Projects

[**Instrumentation pass**](./11-project-instrumentation-pass.md): every project from P2.1 on that you've built gets events, metrics and traces, also through queues; one promise with a tested alert and one dashboard; and an exam in which somebody else builds in a fault. The page also contains the design assignment for the metrics database (**P4.1**), which is built in Module 22.

## Source expedition

One question for three programs: **where exactly is the information lost?**

1. **[`batch_span_processor.go`](https://github.com/open-telemetry/opentelemetry-go/blob/v1.47.0/sdk/trace/batch_span_processor.go)** in the OpenTelemetry SDK for Go. Follow a span from `OnEnd` to the exporter. At which line is it dropped, who counts it, and what happens to spans that end during `Shutdown`? Then read `trace.ContextWithSpan`: where is the trace ID when a goroutine starts another one?
2. **[Prometheus's `quantile.go`](https://github.com/prometheus/prometheus/blob/v3.17.0/promql/quantile.go)**. Find the interpolation inside a bucket for classic and for native histograms. Why is one linear and the other exponential? What happens in the highest bucket, and what if the counters contradict each other?
3. **[The tail sampling processor](https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/v0.167.0/processor/tailsamplingprocessor)** of the Collector. What happens to a span that arrives after the decision? And to the oldest trace, when `num_traces` is reached?

Write half a page: for each of the three, the place in the code, the information that's lost there, and the metric with which you'd notice it in production.

## Interview perspective

"How would you debug this?" and "how would you know if this was working?" are asked everywhere. Strong answers have an order: the symptom with numbers, then the place by dimension and along the path, then the mechanism. They name a specific signal for each step, and mention cardinality and sampling costs without being asked. Weak answers say "add logging and monitoring". Four drawings carry most conversations: a request as a tree of spans with its critical path, a histogram with a bound at the promise, the budget with two burn rates, and the way of a signal from the process through the Collector to the storage, with the places where it may be lost.

## Checkpoint

[Everybody is fast, and the bookings are slow](./12-checkpoint.md): eight observations to judge, an incident that can only be explained by putting metrics, traces, stacks and code together, five alert rules to repair, a bill of $79,300 to cut, and six decisions.
