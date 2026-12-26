---
title: "15,392 of 20,000 spans were lost, and nobody was told"
sidebar_label: OpenTelemetry in Go
description: "How the pieces of OpenTelemetry fit together, a setup that compiles, and four ways in which the SDK loses or falsifies data without an error: a full queue, an end without Shutdown, buckets for the wrong unit, and a limit on series. Plus how to test instrumentation."
---

# 15,392 of 20,000 spans were lost, and nobody was told

*This story is constructed. The numbers are measured below.*

During a load peak, the network to the collector becomes slow. The service doesn't notice: no error in the log, no slower answers. That's how it should be, because telemetry must never harm the service.

The next day, the team studies the traces of the peak. There are few of them, and in many, parts are missing. From this, the team concludes that `orders` didn't call `payments` at all for minutes. They search for this bug for two days. It doesn't exist. The spans were thrown away.

:::tip[Predict first]
A service creates 20,000 spans in two seconds. The SDK's queue holds 2,048, and it sends batches of 512. Sending a batch takes 500 ms. How many spans arrive, if everything is properly shut down at the end? Second question: you record durations in *seconds* in an OpenTelemetry histogram, and don't configure anything else. All requests take 20 to 300 ms. Which p99 do you see?
:::

## The pieces

OpenTelemetry isn't a database and has no interface. It's an agreement about *how data is produced and transported*, with code for it:

```mermaid
flowchart LR
    subgraph P[your process]
        L[libraries and your code] -->|API| S[SDK: sampling, queue, batches]
    end
    S -->|OTLP| C[Collector:<br/>receive, change, distribute]
    C --> T[(traces)]
    C --> M[(metrics)]
    C --> G[(logs)]
```

- **API**: `tracer.Start`, `span.End`, `counter.Add`. Without an SDK, these calls do nothing. So a library may use the API without forcing anything on its users.
- **SDK**: decides what's recorded, collects it, and sends it. Only `main` knows it.
- **OTLP**: the protocol, over gRPC or HTTP.
- **Collector**: a separate process that receives, filters, changes and forwards.
- **Semantic conventions**: agreed names for attributes. They're the least visible part, and maybe the most valuable: a dashboard for `http.server.request.duration` works for every service in every language.

In Go, traces, metrics and logs are all declared stable (**[Implementation detail]**, 1.47).

### Do you need the Collector?

A service can send directly to the storage. That's fine for a start. The Collector is worth it as soon as you want one of these: changing the vendor without deploying the services, keeping keys for the storage out of the services, removing secrets in one place, tail sampling, or buffering an outage of the storage.

There are two places for it, and often both are used. As an **agent**, it runs on each machine: the way is short, and the service gets rid of its data quickly. As a **gateway**, a few run centrally: that's where the rules are. It's one more system that can fail, so watch it like any other: it exports its own metrics, such as refused and failed spans.

## A setup that works

This function belongs in `main`, before everything else:

```go
func setupTracing(ctx context.Context, version string) (shutdown func(context.Context) error, err error) {
	exporter, err := otlptracegrpc.New(ctx) // the address comes from OTEL_EXPORTER_OTLP_ENDPOINT
	if err != nil {
		return nil, err
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless( // who sends this?
		semconv.ServiceName("orders"), semconv.ServiceVersion(version)))
	if err != nil {
		return nil, err
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithBatcher(exporter),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(0.1))),
	)
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.TraceContext{}) // without this line, nothing is passed on
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { slog.Warn("telemetry", "err", err) }))
	return provider.Shutdown, nil
}
```

And at the two edges of the service:

```go
srv := &http.Server{Handler: otelhttp.NewHandler(mux, "orders")}                 // in
client := &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport)} // out
```

Five lines are easy to forget, and none of them causes an error: the service name (otherwise it's `unknown_service`), the propagator, `ParentBased`, the error handler, and the call of `shutdown`.

If the handler wraps a `http.ServeMux`, the span is automatically called like the pattern, `POST /orders/{id}`. (**[Implementation detail]**, `otelhttp` 0.72: the attribute `http.route` is *not* on the span in that case, because the route is only known after the mux.)

## Four silent losses

`otellab` shows them with the real SDK.

### 1. The queue is full

`WithBatcher` puts each finished span into a queue. A goroutine takes batches of 512 from it and sends one after the other. If the queue (2,048) is full, the span is dropped, so that your request doesn't have to wait:

| Sending a batch takes | Arrived, of 20,000 | Lost |
|---|---:|---:|
| 5 ms | 20,000 | 0 |
| 100 ms | 12,800 | **7,200** |
| 500 ms | 4,608 | **15,392** |
| 500 ms, queue for 20,000 | 20,000 | 0 |
| 500 ms, `WithBlocking()` | 20,000 | 0, but the work took **18 s instead of 2** |

It's [Little's law](../01-engineering-foundations/04-littles-law-and-queues.md) again: 512 spans per batch ÷ 0.1 s = 5,120 per second at most, and 10,000 were created. A larger queue helps against a *peak*, and not against a permanent lack of speed. `WithBlocking` turns a problem of observability into an outage. Don't use it in a service.

What really helps: a Collector nearby (sending takes less than 5 ms), fewer spans, and **knowing about it**. The SDK can count its own losses. In 1.47, that's still experimental and has to be switched on:

```text
OTEL_GO_X_OBSERVABILITY=true

otel.sdk.processor.span.processed{error.type="queue_full"}   2440      (really lost in the lab: 2,440)
```

An alert on this value would have saved the team in the story two days.

### 2. The end without `Shutdown`

A program creates 300 spans in one second and ends:

| | Arrived |
|---|---:|
| `os.Exit`, `log.Fatal`, a panic or `SIGKILL` | **0** of 300 |
| with `Shutdown` | 300 of 300 |

By default, the queue is sent when 512 spans are together or after 5 seconds. What's in it at the end is gone. That hits short programs (cron jobs, tools), and in services exactly the moment you're most interested in: the seconds before the crash.

`Shutdown` belongs at the very end of the [orderly shutdown](../05-go-concurrency/10-graceful-shutdown.md), after the last request, and with a time limit of its own. And `log.Fatal` anywhere in the code skips every `defer`. Against `SIGKILL`, nothing helps. So the last words of a process belong on `stderr`, and not only into a trace.

### 3. Seconds in buckets for milliseconds

| A histogram in seconds, requests take 20 to 300 ms | p50 | p99 |
|---|---:|---:|
| The truth | 160 ms | 297 ms |
| Without configured bounds | **2,500 ms** | **4,950 ms** |
| With the bounds of the HTTP convention | 159 ms | 486 ms |

The default bounds are 0, 5, 10, 25, 50 and so on. That was made for milliseconds. The conventions, though, demand seconds. So every value lands between 0 and 5, and [the estimate](./04-histograms.md) becomes nonsense. Libraries such as `otelhttp` bring suitable bounds with them. For your own histograms, you have to say it:

```go
meter.Float64Histogram("payment.duration", metric.WithUnit("s"),
	metric.WithExplicitBucketBoundaries(.005, .01, .025, .05, .1, .25, .3, .5, 1, 2.5, 5, 10))
```

(Or you switch to exponential histograms with a view.)

### 4. More than 2,000 series

A counter with 10,000 different customers, one order each. **2,000 series are left.** One of them has the attribute `otel.metric.overflow=true` and has counted 8,001 orders. The total is right, and the distribution is wrong: the first 1,999 customers have their own series, and all others share one.

This limit protects the memory of your service, and it's a good thing. You only have to know it: an alarm on `otel_metric_overflow="true"` tells you that somebody has added a label that doesn't belong there.

## What to instrument by hand

| | Comes from |
|---|---|
| HTTP and gRPC, in and out | ready-made libraries: `otelhttp`, `otelgrpc` |
| Database, cache, broker | usually ready-made too, as a wrapper around the driver |
| Queues of your own, goroutines in the background | **you** ([Chapter 5](./05-tracing.md)) |
| What the business is about: customer, amount, number of items, decision | **you** |

The last row is the one that makes the difference during an incident. No library knows that this order had 59 items. Often you don't need a new span for it, but only one line that puts the attribute on the one that's already running:

```go
trace.SpanFromContext(ctx).SetAttributes(attribute.Int("order.items", len(items)))
```

### And without any code?

With eBPF, a separate process can watch the network calls and functions of a Go program from outside. OpenTelemetry's [eBPF instrumentation](https://opentelemetry.io/docs/zero-code/obi/) produces spans and RED metrics in this way, without a new build. That's excellent for foreign programs, and for a first overview of 40 services. What it can't know is what's in the last row of the table. And it needs extended rights on the machine.

**[Common practice]** Libraries at the edges, a few attributes by hand, and eBPF for whatever you can't change.

## Instrumentation is code, so test it

If a metric is wrong, no customer complains and no test fails. You find out during an incident. The SDK has tools for tests that need no server:

```go
rec := tracetest.NewSpanRecorder()
tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)).Tracer("test")

orders := &orders{tracer: tracer, charge: func(context.Context, int) error { return errDeclined }}
orders.place(ctx, 3, 1250)

spans := rec.Ended() // exactly one? The right status? The right attributes?
```

Three things are worth a test, and `otellab/order_test.go` shows all three:

1. **Every path ends the span.** A `return` before `span.End()` means: the span never arrives. Nothing warns you. (`defer span.End()` directly after `Start` prevents it.)
2. **The status says the right thing.** A declined card is an answer. A refused connection is an error.
3. **The context is passed on.** The test catches the `ctx` that the called function gets, and compares the span ID.

This only works if the tracer is passed in, and not fetched from the global `otel.Tracer(...)` deep in the code. It's the same argument as for [every other dependency](../06-go-production/02-package-design.md).

## What breaks this design?

- **The Collector is down.** Traces are lost after the queue has filled. That's intended. But do your *alarms* depend on the same way? Metrics that Prometheus fetches directly survive it.
- **Conventions change.** Names of attributes were renamed in the past (`http.method` became `http.request.method`). Then a dashboard is empty after a library update. Pin the versions, and treat an update like a change to an interface.
- **Versions that don't fit.** API, SDK, exporter and the contrib libraries have different numbers. Update them all together. `resource.Merge` reports an error if the schemas contradict each other, which is why the setup above uses `NewSchemaless`.
- **Secrets in attributes.** Everything from [Chapter 2](./02-structured-logging.md#what-must-never-be-in-it) applies here too. URLs with a token in the query are the classic.
- **Attributes of any length.** By default, a span has at most 128 attributes, but their *length* isn't limited. One SQL statement with 5,000 parameters makes one span larger than a hundred others.

## Experiment

```bash
cd projects/labs
go run ./15-observability/otellab       # 25 seconds, no server needed
go test ./15-observability/otellab
```

1. Calculate first: from which duration of a batch does the SDK lose spans at 10,000 per second? Check it with two values just below and just above.
2. Break `order.go` in three ways: remove `defer`, pass on the old `ctx`, and mark a declined card as an error. Does the test find each of them?
3. Write a test for *metrics*: with `sdkmetric.NewManualReader`, check that a failed payment increases the counter with the right `outcome` by exactly one.

## Exercises

1. **Calculation.** 3,000 requests per second and instance, 8 spans each, 10% sampling. How many spans per second go through the queue? How long may a batch take? How many seconds of a Collector outage does the queue bridge?
2. **Code review.** `tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))` in a service with 500 requests per second. What happens to the latency? When is `WithSyncer` right?
3. **Design.** 30 services, three languages, one storage vendor today and maybe another one next year. Draw where Collectors stand, and which rules are in which. What happens during an outage of each part?
4. **Debugging.** All spans of a service arrive, but each is a root. It has worked before. Name four possible causes, and the fastest test for each.

## Common misconceptions

- **"If something were lost, there would be an error."** Losing silently is the design.
- **"OpenTelemetry replaces Prometheus or Jaeger."** It fills them.
- **"Automatic instrumentation is enough."** It knows HTTP, and not your business.
- **"The SDK's defaults are right for us."** They're right for few spans, a Collector nearby, and milliseconds.

## Interview perspective

OpenTelemetry questions are quickly about architecture: "Why a Collector?" Give reasons in the form of changes that become easy (another vendor, removing a secret, tail sampling), and not "because it's recommended". Then the sentence that shows operating experience: "Telemetry has to lose data when it's overloaded, and I want to see how much." If you're asked how you introduced it, mention the order: edges first, then propagation through queues, then business attributes, and tests for what's written by hand.

## Solution to the prediction

4,608 spans arrive. In two seconds, four batches are sent, and at the end the one that's being prepared and what's still in the queue: 4 × 512 + 512 + 2,048. The other 15,392 were dropped.

And the p99 is almost 5 seconds, because all values lie in the first bucket from 0 to 5.

## Summary

OpenTelemetry separates producing data from storing it: API for libraries, SDK in `main`, OTLP on the wire, Collector for the rules, and agreed names for everything. The SDK is built so that it never harms your service, and therefore it's silent when it loses something: with a full queue, at an end without `Shutdown`, and beyond 2,000 series. So watch the losses, shut down in the right order, and set the bounds of histograms explicitly. Libraries cover the edges. The attributes that solve incidents come from you, and tests keep them right.

## Further reading

- [Collector architecture](https://opentelemetry.io/docs/collector/architecture/) — OpenTelemetry (type: documentation). Pipelines, agent and gateway.
- [HTTP semantic conventions](https://opentelemetry.io/docs/specs/semconv/http/) — OpenTelemetry (type: specification). Names, units, bounds, and when a status code is an error.
- [`batch_span_processor.go`](https://github.com/open-telemetry/opentelemetry-go/blob/v1.47.0/sdk/trace/batch_span_processor.go) — OpenTelemetry (type: source code). 400 lines that explain the first table of this chapter.
