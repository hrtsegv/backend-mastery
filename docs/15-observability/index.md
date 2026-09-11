---
title: "15 · Observability"
description: Observability as an engineering discipline — structured logging, metrics and cardinality, tracing and context propagation, OpenTelemetry in Go, SLO-based alerting, debugging distributed systems, and the cost of all of it at scale.
---

# 15 · Observability

<span class="status status--planned">planned</span> · Stage 5 · Size M · Prerequisites: [06](../06-go-production/index.md), [14](../14-messaging/index.md) (recommended)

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

## Planned chapters

1. **Observability as a discipline** — questions at 3 a.m., known and unknown unknowns, the three-pillars critique, wide events.
2. **Structured logging** — schema, correlation, sampling, levels, PII, cost; `slog` in production; log pipelines.
3. **Metrics** — types, labels and cardinality, histograms and percentiles, RED/USE/golden signals, Prometheus model, PromQL essentials, recording rules; what to measure in a Go service (including runtime metrics).
4. **Tracing** — spans, propagation, sampling, exemplars, OTel architecture, trace-based debugging; costs.
5. **OpenTelemetry in Go** — instrumentation strategy, semantic conventions, auto vs. manual, exporters and the Collector, testing instrumentation.
6. **Dashboards and alerting** — SLO burn-rate alerts, symptom vs. cause, alert fatigue, runbooks, dashboard design.
7. **Debugging distributed systems** — the method: symptom → subsystem → mechanism; correlating signals; continuous profiling; exemplar-driven investigation.
8. **Observability at scale** — cardinality budgets, sampling, retention, high-cardinality stores, cost models, build vs. buy.
9. **Checkpoint.**

## Projects

**Instrumentation pass.** Every project from P2.1 onward gets structured logs, RED metrics with bounded cardinality, and OpenTelemetry traces with propagation across service and queue boundaries; a local Collector + Prometheus + Grafana + Jaeger/Tempo stack in Docker Compose; one dashboard and one burn-rate alert per project. The metrics ingestion system (**P4.1**) is designed here and built in Module 22.

## Source expedition

The OpenTelemetry Go SDK's context propagation and span processor pipeline; Prometheus's histogram implementation. Question: "where exactly is the trace id carried across a goroutine boundary, and what breaks it?"

## Interview perspective

"How would you debug this?" and "how would you know if this was working?" are asked everywhere. Strong answers name the specific signals and the order of investigation, and mention cardinality and sampling costs; weak answers say "add logging and monitoring".

## Checkpoint

Theme: a distributed failure presented as raw evidence — traces, metrics, logs from several services — with the bug findable only by correlating them. Find it, explain what signal would have alerted earlier, and write the alert.
