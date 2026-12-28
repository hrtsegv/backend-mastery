---
title: "Project: Instrumentation pass"
sidebar_label: "Project: Instrumentation pass"
description: "Makes your own projects observable: events, metrics and traces across process and queue boundaries, one promise with a tested alert and one dashboard per service. And then a colleague breaks them, and you have to find it without reading the code."
---

# Project: Instrumentation pass

**Module:** 15 · Observability · **Level:** 2 · **Builds on:** every project from P2.1 that you've built · **Code:** in the projects themselves, plus `projects/telemetry/`

This project has no number, because it creates no new system. It changes those you have. If you've built only two or three of them so far, that's enough: take these, and return to this page with each further one.

## Why are we building this?

You know your projects from the inside. When one of them is slow, you know where to look, because you wrote it last month. In a year, or for a colleague, that's no longer true.

So the measure for this project isn't "there are metrics". It's a test: **somebody builds a fault into your system, and you find it within 15 minutes using only the outputs, without opening the code.** Most first attempts fail it. That's the point where instrumentation begins to be useful.

## What concepts does it teach?

- **Choosing.** You can measure a hundred things. Which ten answer the questions that are really asked?
- **Passing on context where no library helps**: through a job in a table, a record in a log, a goroutine in the background.
- **Libraries without a dependency.** `wal` and `minikv` are used by others. How do they become observable without forcing OpenTelemetry on everybody?
- **Bounded cardinality as a property that a test checks**, and not as a good intention.
- **A promise in numbers**, with an alert that has been seen to fire.
- **The price.** What does the instrumentation cost per request, and what does it cost per month?

## What are we deliberately NOT implementing?

- **No storage of our own.** Prometheus, Jaeger and Grafana come from the compose file of the labs. Your own metrics database is P4.1.
- **No complete coverage.** A span for every function would be a failed project.
- **No log pipeline.** JSON on `stdout` is enough. Loki or a similar system is an extension.
- **No on-call system.** The alert is visible in Prometheus. Nobody gets a phone call.

## What assumptions are we making?

- Everything runs on one computer, so the clocks agree. With several machines, spans would shift by milliseconds.
- There's little traffic, so all traces can be kept. The sampling is configured nevertheless, and can be switched on.
- The outputs are for a team that you belong to. Data about people is left out from the start, and not filtered out later.

## What would break at larger scale?

- **100% of the traces**: with a thousand requests per second, that's already several hundred GB per day.
- **One Prometheus**: enough for some millions of series. `minikv` with a label per SSTable would get there on its own.
- **One Collector**: it's a single point through which all traces flow. With tail sampling, you can't simply put a second one next to it ([Chapter 6](./06-sampling.md)).
- **Dashboards by hand**: with 5 services it works, and with 200 they have to be generated.

## How could we evolve it?

- Module 16 uses the metrics and profiles for the [performance pass](../16-performance/12-project-performance-pass.md).
- [Module 17](../17-reliability/13-project-reliability-pass.md) adds error budgets as a basis for decisions, chaos experiments, and runbooks that somebody has practised with.
- [P4.1](../22-advanced-projects/02-project-metrics-database.md) replaces Prometheus with your own metrics database, and your projects are its first customers.

---

## Specification

### Every service

| | Required |
|---|---|
| **Events** | one per request or job, JSON, with the fields from [Chapter 2](./02-structured-logging.md): time, service, version, instance, route, outcome, duration, `trace_id`, and those of the business |
| **Metrics** | requests by route and outcome as a histogram; each call to others by target and outcome, *per attempt*; every limit with its waiting time; Go's runtime; `build_info` |
| **Traces** | in and out; a parent or a link across every queue; `Shutdown` in the right place |
| **A promise** | one sentence, one number, one period |
| **An alert** | fast and slow burn rate plus missing data, with tests in `promtool` |
| **A dashboard** | at most eight panels, each title a question |
| **A runbook** | at most one page per alert |

### Every library (`wal`, `minikv`, `btree`)

No import of Prometheus or OpenTelemetry. Instead, a small interface or a struct with functions, whose zero value does nothing:

```go
// Observer sees what the log does. All functions may be nil. They're called on the
// path of writing, so they must be fast and must not block.
type Observer struct {
	Synced  func(d time.Duration, records, bytes int) // one group commit
	Rolled  func(segment uint64)
	Damaged func(segment uint64, offset int64, err error)
}
```

The service that uses the library connects the functions with its metrics. `net/http/httptrace` does the same in the standard library.

### What matters in which project

The general part is the same everywhere. This table is about the values that are special:

| Project | The question at 3 a.m. | So measure |
|---|---|---|
| **P2.1** flag service | Do all clients have the current version? | version per client *as a distribution*, age of the oldest; number of open streams |
| **P2.2** WAL | Why does writing take so long? | duration of `fsync` as a histogram, records per group commit |
| **P2.3** `minikv` | Why did the p99 rise after an hour? | debt of the compaction in bytes, stalled writes (count and duration), files in level 0, SSTables read per lookup |
| **P2.5** distributed cache | Is the hit rate worse, or one node? | hits and misses per node, loads that were avoided, share of the hottest key |
| **P2.6** service discovery | Is the node dead, or the network? | suspicions that were wrong, age of the last heartbeat, changes per minute |
| **P2.7** job queue | Do the jobs arrive in time? | **age of the oldest waiting job**, attempts, dead ones, expired leases |
| **P3.1** replicated KV | Can I read old data now? | distance of each replica in time, hints that are waiting, repaired differences |
| **P3.2** Raft | Is there a leader, and is it stable? | term, elections per hour, distance between `commit` and `applied` per node, duration from proposal to commit |
| **P3.3** locks | Who's holding this lock, and for how long? | duration of holding, waiting time, rejected old fencing tokens |
| **P3.4** scheduler | Did tonight's job run? | **delay between planned and actual start**, skipped and double runs |
| **P3.5** event processing | How current is the result? | lag in seconds, delay of the watermark, duration of a checkpoint, events that came too late |

None of these is a label with an unlimited number of values. Keys, job IDs, lock names and customers belong in events and spans.

### Guarantees

| Guarantee | Condition | Verified by |
|---|---|---|
| One request or job creates exactly one trace, across all processes | everything is sampled | `TestTrace_OneTree` |
| … also after a retry and through the queue (as a link, if you've chosen that) | | `TestTrace_ThroughQueue` |
| The number of series has an upper bound that you've calculated | 10,000 random routes, customers and errors | `TestCardinality_Bounded` |
| Every known label value exists with 0 from the start | | `TestCounters_StartAtZero` |
| If the Collector is down or slow, the service isn't slower | Collector answers after 10 s, or never | `TestCollectorDown_NoEffect` |
| The last spans and events arrive after `SIGTERM` | within the time limit | `TestShutdown_Flushes` |
| Secrets appear in no output | requests with known secrets in header, URL and body | `TestNoSecrets` |
| The alert fires during an outage and is silent in a healthy month | | `promtool test rules` |

## Design

### A shared package

What all services need belongs in `projects/telemetry/`, a small module of its own: setup and `Shutdown`, the `slog` handler that adds the `trace_id`, middleware for HTTP and gRPC, `build_info`, and names. Not more than 300 lines. Whatever only one service needs stays there.

Resist the temptation to wrap the OpenTelemetry API. A `telemetry.StartSpan` that only calls `tracer.Start` is one more thing to learn, and it takes something away from those who know the original.

### Through the queue (P2.7)

The most interesting case, because no library does it for you:

```mermaid
sequenceDiagram
    participant A as caller
    participant Q as job queue
    participant W as worker
    A->>Q: Enqueue(job, traceparent)
    Note over Q: stored together with the job
    Q-->>W: Lease (attempt 1)
    Note over W: new trace, link to the caller
    W--xW: crashes
    Q-->>W: Lease (attempt 2)
    Note over W: new trace, link to the caller
    W->>Q: Done
```

- `Job` gets a field for headers. This changes the format in the WAL or the table: what about jobs that were stored before the change?
- Parent or link? A job may wait for hours, and is tried several times. Write down your decision in `DESIGN.md`.
- The worker that crashed never sent its span. From which data can you nevertheless tell that attempt 1 existed?

### Traces and Raft

A write in P3.1 or P3.2 leads to calls to other nodes. These run in goroutines that serve *many* requests at once (one `AppendEntries` contains entries of ten clients). So the same question again: one parent, or ten links? And should every heartbeat be a trace? (No. Calculate how many that would be per day with five nodes.)

## Build guide

### Milestone 1: the stack and one service

Start `projects/labs/15-observability/compose.yaml`, and take P2.1. Setup, middleware, one event per request, three metrics. Look at a request in all three places, and follow the `trace_id` from the log line to the trace. Only then go on to the shared package. Whoever begins with the package builds the wrong one.

### Milestone 2: tests

Write `TestTrace_OneTree` and `TestCardinality_Bounded` *before* the second service. A typical first finding: the 404 handler uses the path of the URL as the route, and a scanner on the internet creates 10,000 series in a minute.

### Milestone 3: across processes

P2.7 with a caller and a worker as separate programs. Then kill the worker in the middle of a job. Is the story of this job complete in Jaeger?

### Milestone 4: the libraries

`Observer` for `wal` and `minikv`. Measure with a benchmark what the calls cost if all functions are nil, and what they cost with real metrics. On the path of `Get`, one `time.Now()` more is measurable: there, count every hundredth call, or only in the slow branch.

### Milestone 5: a promise and an alert

Write down one sentence per service, for example: "99% of all jobs in the queue `mails` start within 30 s of their due time, over 30 days." Notice that this isn't an error ratio of requests. How do you measure it? Which event is "bad", and when does it become visible: when the job starts late, or while it's still waiting?

Then rules, tests, runbook. Take `stack/rules.yaml` from the labs as a pattern.

### Milestone 6: the exam

Ask a colleague (or yourself, a week later, with a random generator) to build in one of these faults without saying which: a lock that is held for too long; a retry that hides an error; one node with a slow disk; a leak of goroutines; a client that sends requests of 5 MB; a clock that's 30 s ahead; a queue whose worker silently does nothing.

You get the dashboard, Prometheus, Jaeger and the logs. 15 minutes. Write down in `REPORT.md`: what you looked at in which order, what misled you, and **which signal was missing**. Then add this one, and only this one. After three rounds, you have better instrumentation than any list could give you.

## Testing

- Traces in tests: `tracetest.NewSpanRecorder` ([Chapter 7](./07-opentelemetry-in-go.md#instrumentation-is-code-so-test-it)). For several processes: a small OTLP receiver in the test that collects the spans.
- Metrics in tests: collect once and count the series. `testutil.ToFloat64` from `client_golang` for single values.
- **Failure injection**: the Collector as a TCP server that accepts and never answers. The p99 of the service must not change, and the memory must have a limit.
- Everything with `-race`. Global providers are a frequent source of tests that influence each other, so pass them in.

## Measurement

Record these for two projects in `REPORT.md`:

| | Without | With | Difference |
|---|---:|---:|---:|
| CPU time per request | | | |
| Memory allocations per request | | | |
| p99 at 70% load | | | |
| Series per instance | | calculated: … measured: … | |
| Bytes of events and spans per request | | | |
| Cost per month at 1,000 requests per second | | | |

Predict the first row beforehand, using the numbers from [Module 06](../06-go-production/11-observability-baseline.md). If you're off by more than a factor of 2, find out why.

## Definition of done

- [ ] For each project: the seven rows of the table "Every service", or the reason why one doesn't apply
- [ ] Guarantees verified by the tests named above
- [ ] Libraries without a dependency on a telemetry library
- [ ] One trace followed through at least two processes and a queue, with a screenshot in `REPORT.md`
- [ ] Alert rules with tests: an outage, a slow leak, a healthy month, no data
- [ ] Three rounds of the exam, with the time needed and the signal that was missing
- [ ] The table of measurements is filled in, with machine and Go version
- [ ] `go test -race ./...` and `go vet ./...` without findings in all changed modules
- [ ] `DESIGN.md` of each project: what's measured, what isn't, and why

## A look ahead: the design for P4.1

In [Module 22](../22-advanced-projects/02-project-metrics-database.md), you'll build a metrics database. Its design belongs here, while the questions are fresh. Write two pages before you go on, and put them aside. They'll be wrong in interesting places. (Compare them later with [the case study in Module 20](../20-system-design/11-metrics-ingestion.md), which is twenty times as large. Not before.)

Requirements: 500 instances with 2,000 series each, every 15 s. Queries over the last hour in under 100 ms, over 30 days in under 5 s. After a crash, at most the last few seconds may be missing.

1. How many samples per second is that, how much memory, and how much disk space for 30 days? (Use 1.3 to 3.7 bytes per sample from [Chapter 10](./10-observability-at-scale.md), and about 1 KB of memory per series.)
2. Pull or push? What does each of them do with a target that's down?
3. What's on the disk? Which part of `wal` and `minikv` can you use again, and why is an LSM tree with the key (series, time) a good beginning but not a good end?
4. How do you find all series with `service="orders"` and `outcome="error"` out of a million? (Think of the [GIN index](../08-databases/03-indexes-in-practice.md) of PostgreSQL.)
5. A team delivers 5 million new series within a minute. What happens? What *should* happen?
6. How do you split it across three machines, by series or by time? Which queries become slower?

## Extensions

- **Tail sampling** with two layers of Collectors, and a test that an error is never lost.
- **Exemplars** in your own middleware, and a click from the chart to the trace.
- **A continuous profile**: Pyroscope or Parca next to the stack, with labels for the route.
- **Metrics from events**: count in the Collector, instead of in the service. What do you gain, and what happens when it's overloaded?

## Interview perspective

"How did you make sure that you could operate it?" With this project, you have an answer that few give: not a list of tools, but an exam. "I had faults built in, and measured how long I needed to find them. The first time, it took 40 minutes, because the waiting time for the pool was missing." Be ready for the follow-up questions: how did you prevent the labels from exploding? What did it cost per request? What did you *leave out*, and why?
