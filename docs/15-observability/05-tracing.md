---
title: "One order, one trace, and six ways to lose the thread"
sidebar_label: Tracing
description: "What a trace consists of, how its ID gets from one service to the next, and six ordinary lines of Go that tear it apart. How to read a waterfall: the critical path, gaps, and why the longest span often doesn't matter."
---

# One order, one trace, and six ways to lose the thread

*This story is constructed. The numbers are measured below.*

A company introduces tracing. All twelve services get the library, the interface is running, and the demo looks great. Three weeks later, a real problem: orders sometimes take four seconds. The team opens the slowest trace. It has a span from the gateway, one from `orders`, and then nothing. Below it, there are thousands of traces that begin in `payments` and belong to nobody.

Somewhere between the two, one line of code forgot to pass something on. Nobody had noticed, because nothing fails when a trace breaks.

:::tip[Predict first]
What does each of these do to the trace of an order: (a) `http.NewRequest` instead of `http.NewRequestWithContext`; (b) `go sendReceipt(r.Context())` in a handler that then returns; (c) `go sendReceipt(context.Background())`? Second question: a request takes 83 ms. In it, `payments` (70 ms) and `stock` (32 ms) are called at the same time. You make `stock` twice as fast. How much faster is the request?
:::

## A trace is a tree of small records

A **span** is a record of one piece of work: a name, a start, an end, attributes, and three IDs.

```text
trace_id        4bf92f3577b34da6a3ce929d0e0e4736  the same in all spans
span_id         00f067aa0ba902b7                  this span
parent_span_id  b7ad6b7169203331                  who called me. Empty: root
```

There's no "trace" anywhere as an object. Each service sends its spans independently, at a different time, and the storage puts together what has the same `trace_id`. It builds the tree from the parent IDs. That has consequences:

- Nobody knows when a trace is complete.
- If a span is missing (the process has crashed, the queue was full), its children are orphans. The tree has a hole, and no error message.
- If a service starts a *new* trace ID, there are two trees that know nothing about each other.

### How the ID travels

Between services, it's in an HTTP header that the W3C has standardized (**[Guaranteed]**, [Trace Context](https://www.w3.org/TR/trace-context/)):

```text
traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01
             version       trace_id                parent span      flags
                                                      (01 = is being recorded)
```

Inside a Go process, it's in the `context.Context`, and *nowhere else*. Go has no variables that belong to a goroutine, so nothing happens automatically. So the thread is only as strong as the weakest function that doesn't pass on its `ctx`.

```mermaid
sequenceDiagram
    participant G as gateway
    participant O as orders
    participant Q as queue
    participant M as mailer
    Note over G: new trace_id, in ctx
    G->>O: HTTP, header traceparent
    Note over O: header → ctx
    O->>Q: message, traceparent in its headers
    Note over O: ctx ends with the request
    Q->>M: message
    Note over M: headers → new ctx
```

At each boundary, somebody has to write the context into a carrier (**inject**), and somebody has to read it out (**extract**). For HTTP and gRPC, ready-made libraries do it. For a queue, a table of jobs or a file, it's you.

## Six ways to break it

`tracelab` sends one order through three services and a queue. If everything is right, it's one trace with 14 spans. Then it's broken in different ways:

| What's in the code | Traces | Spans in the customer's trace |
|---|---:|---:|
| Everything right | **1** | **14** of 14 |
| A client without instrumentation (`http.DefaultClient`) | 2 | 11 of 13 |
| `http.NewRequest` instead of `…WithContext` | 2 | 11 |
| A proxy that drops headers it doesn't know | 2 | **3** |
| `go receipt(context.Background())` | 2 | 13 |
| `go receipt(r.Context())` | 1 | 14, **but the receipt was aborted** |
| A message without headers | 2 | 12 |

The proxy does the greatest damage, although it isn't in your code. It cuts off everything behind it.

### The goroutine that outlives the request

The two lines with `receipt` are the most frequent case in Go. After the answer, the handler wants to do something else in the background:

- With `context.Background()`, the work is done, but its span is alone.
- With `r.Context()`, the trace is right, and the *work* is aborted: `net/http` cancels the context as soon as the handler returns (**[Guaranteed]**). In the lab, the span ends with `context canceled`. So the trace is complete and the receipt is missing.

What you want is the content of the context without its end. Go has had that since 1.21:

```go
// keeps the trace, loses cancellation and deadline
ctx := context.WithoutCancel(r.Context())
go func() {
    // so it needs a limit of its own
    ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
    defer cancel()
    sendReceipt(ctx)
}()
```

[Module 05](../05-go-concurrency/10-graceful-shutdown.md) adds what's still missing: somebody has to wait for this goroutine during shutdown.

### Through a queue: parent or link?

A message is processed later, maybe a second, maybe an hour. There are two ways to connect it:

- As a **child**: the processing appears in the same trace. Easy to read, and right for single messages that are processed soon.
- With a **link**: the processing gets a trace of its own, and its span refers to the trace of the sender.

If a consumer takes 100 messages and processes them together, there's no choice: a span can have only one parent, but many links. OpenTelemetry's [conventions for messaging](https://opentelemetry.io/docs/specs/semconv/messaging/messaging-spans/) therefore recommend links by default, and allow the parent for single messages. In the lab, the last variant shows it: two traces, 12 and 2 spans, and a link.

A trace that is open for an hour also has a practical problem: tail sampling has decided long ago ([Chapter 6](./06-sampling.md)). My recommendation: a parent for short queues inside one team, and links for batches, retries and everything that may wait for longer than a minute.

## Reading a waterfall

The order from the lab, as a waterfall. The stars mark what the customer waited for:

```text
                                      start   length  waited here
* shop POST /buy                     0.0 ms  83.0 ms       0.1 ms  ████████████████████
*   call /orders                     0.1 ms  82.9 ms       1.0 ms  ████████████████████
*     orders POST /orders            0.8 ms  81.9 ms       0.3 ms  ████████████████████
*       orders db insert             0.8 ms  10.3 ms      10.3 ms  ██
*       call /charge                11.3 ms  71.3 ms       1.1 ms    █████████████████
*         payments POST /charge     11.9 ms  70.2 ms       0.1 ms    █████████████████
*           payments bank           12.0 ms  70.0 ms      70.0 ms    █████████████████
        call /reserve               11.3 ms  31.9 ms                 ███████
          stock POST /reserve       12.0 ms  30.6 ms                 ███████
            stock db                12.0 ms  30.3 ms                  ███████
*       orders send message         82.6 ms   0.0 ms       0.0 ms                      █
          worker process order      82.9 ms  25.7 ms                                   ██████
            worker reserve parcel   82.9 ms  25.5 ms                                   ██████
    shop write receipt              83.1 ms  40.9 ms                                   ██████████
```

All spans together last 654 ms, and the customer waited 83. So the length of a span says little. What matters is the **critical path**: go backwards from the end, and at each moment ask which child ended last. Only what lies on it is worth optimizing. If `stock` becomes twice as fast, the customer gains **nothing**. If the bank becomes twice as fast, they gain 35 ms. And if it becomes ten times as fast, they gain only about 39 ms, because then `stock` is the slower one and becomes the critical path.

The column "waited here" is the time on the critical path in which no child was running. For the leaves, it's the work itself. Jaeger 2 marks the critical path with a black line in the bars.

### Five shapes to recognize

| What you see | What it probably is |
|---|---|
| A **staircase** of many short, equal spans | one call per item, one after the other (N+1). Do them together or in one query |
| A **gap** without a child | work without a span: a lock, a full pool, garbage collection, a loop. The trace says *where*, not *why* |
| The **caller's span is much longer** than that of the called | lost in between: DNS, connection setup, the pool, the network, a queue in front of the service |
| The **same call twice**, the first exactly as long as a timeout | a retry. The order succeeds, and no error rate shows it |
| A child that **starts before its parent** | clocks that differ. Each machine writes its own time ([Module 11](../11-distributed-foundations/03-time.md)) |

The third row is a reason to have two spans for each call: one in the client and one in the server. If you only have one of them, you can't see the space between.

## Which spans, which attributes?

One span per function isn't a trace but a slow profiler. [Module 06](../06-go-production/11-observability-baseline.md) measured the price per span. Give a span to:

- each incoming request and each message,
- each call that leaves the process: HTTP, gRPC, database, cache, queue,
- a step of your own if it's long *and* you'd otherwise see a gap.

The name must be constant, like a route template: `POST /orders/{id}`, and not `POST /orders/4711`. Everything that varies belongs in attributes. There you may use customer, order, number of items, version and flags. Unlike with metrics, different values don't cost anything extra. Use the [agreed names](https://opentelemetry.io/docs/specs/semconv/) where they exist (`http.request.method`, `db.system.name`), so that tools and other teams understand them.

Set the status to *error* if **your** service couldn't do its job. A 404 or a declined card isn't an error of the server. If everything is red, nobody looks at red any more.

**Baggage** is a second header, with your own values that travel through all services, for example `tenant=acme`. It's practical and has two traps: it's also sent to *foreign* services unless you stop it at the border, and each hop pays for the bytes.

### At the border of the system

Should you accept a `traceparent` from outside? A stranger could then choose your trace IDs, or force you to record everything by setting the flag. **[Common practice]** At the edge, begin a new trace and link to the foreign one. Only accept it from services that you operate yourself.

## What breaks this design?

- **Nobody notices when a trace breaks.** Measure it: the share of traces whose root isn't one of your entry points. If it rises after a deployment, somebody has forgotten a `ctx`.
- **The propagator isn't set.** In Go, the global default does *nothing* (**[Implementation detail]**, documented). `otel.SetTextMapPropagator(propagation.TraceContext{})` is missing in many first attempts, and then each service has beautiful traces of its own.
- **Asynchronous chains.** With five topics, one behind the other, one trace becomes six with links. The question "where's my order?" is then better answered by the business ID.
- **Traces show only what was recorded.** With 1% sampling, the trace that the customer is asking about is missing in 99 of 100 cases.

## Experiment

```bash
cd projects/labs
go run ./15-observability/tracelab      # 3 seconds, no server needed
```

1. Change the bank to 20 ms. First draw the new critical path on paper.
2. Add a seventh way to break it: a channel to a pool of workers that gets only the order number. Repair it without storing a `ctx` in a struct for long. What do you put into the channel?
3. Where exactly is the trace ID carried? Read `trace.ContextWithSpan` and `trace.SpanFromContext` in the source (12 lines). What does `SpanFromContext(context.Background())` return, and why is that dangerous?

## Exercises

1. **Debugging.** A trace: `gateway` 900 ms, in it a client span to `orders` 890 ms, in it the server span of `orders` 40 ms, at the end of the 890. What are the candidates for the 850 ms? Which metric decides between them?
2. **Code review.** `ctx, span := tracer.Start(ctx, "charge "+orderID)`, then `if err != nil { return err }`, and at the end of the function `span.End()`. Find three mistakes.
3. **Design.** An order passes through three topics and is retried up to four times. Draw the traces and links. How does somebody get from the last failed attempt to the original request?
4. **Reasoning.** Why can't the critical path simply be "always the longest child"? Construct an example with three children.

## Common misconceptions

- **"We've installed the library, so we have tracing."** You have spans. The connection is made by each line that passes on `ctx`.
- **"The longest span is the problem."** Only if it lies on the critical path.
- **"The trace shows the cause."** It shows the place. For the cause you often need a log line, a profile or a metric.
- **"A trace is like a stack trace."** That one is complete. A trace has only what somebody instrumented and nobody threw away.

## Interview perspective

"How does distributed tracing work?" Explain three things: the record with its three IDs, the header at each boundary, and the storage that assembles the tree afterwards. Then the point that distinguishes experience from reading: what happens at a boundary without HTTP? Mention queues, goroutines that outlive the request, and proxies. If you're shown a waterfall, don't point at the longest bar. Say: "First I look for the critical path", and then name the shapes: staircase, gap, repetition, difference between caller and called.

## Solution to the prediction

(a) The call to the other service starts a new trace. Three spans are missing in the order's. (b) The trace is complete, but the receipt is aborted, because the context ends with the handler. (c) The receipt is written, but in a trace of its own.

The request doesn't become faster at all. `stock` runs beside `payments`, and the customer waits for the slower one.

## Summary

A trace is assembled afterwards from independent records that share an ID. In Go, this ID lives only in the `context`, and at each boundary somebody has to write it into a header and read it again. One forgotten `ctx`, a client without instrumentation or a strict proxy tears the trace apart, without any error. For work after the response, use `context.WithoutCancel` and a deadline of its own, and for batches and long queues links instead of parents. When reading, look for the critical path and for shapes: staircases, gaps, repetitions, and differences between caller and called. The trace tells you where. Why is the next question.

## Further reading

- [Dapper, a large-scale distributed systems tracing infrastructure](https://research.google/pubs/dapper-a-large-scale-distributed-systems-tracing-infrastructure/) — Sigelman et al., Google (type: paper). The origin of spans, propagation and sampling. Still the best introduction.
- [Trace Context](https://www.w3.org/TR/trace-context/) — W3C (type: specification). The header, and what an intermediary may change.
- [Semantic conventions for messaging spans](https://opentelemetry.io/docs/specs/semconv/messaging/messaging-spans/) — OpenTelemetry (type: specification). Links or parents, with drawings for single messages and batches.
