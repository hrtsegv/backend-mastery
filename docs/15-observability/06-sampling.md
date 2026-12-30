---
title: "We kept 1% of the traces, and 2 of 333 errors"
sidebar_label: Sampling
description: "Which traces to keep. Deciding at the start is cheap and misses what is rare. Deciding at the end keeps every error, but needs memory, patience and all spans in one place. Six strategies compared, and how to calculate with what is left."
---

# We kept 1% of the traces, and 2 of 333 errors

*This story is constructed. The numbers are measured below.*

Tracing everything was too expensive, so the team set the sampling rate to 1%. The bill became a hundred times smaller. Since then, whenever somebody searches for the trace of a failed order, it isn't there. After a month, nobody searches any more.

The rate wasn't the mistake. The mistake was to let *chance* decide what's interesting.

:::tip[Predict first]
300,000 requests in ten minutes, 0.11% of them with an error, 1% slow. You keep 1% of the traces at random. How many of the 333 errors do you have? Second question: five services each decide *for themselves* with 1% whether to record their part of a request. How many complete traces are there?
:::

## Deciding at the start

With **head sampling**, the first service decides as soon as the request arrives. The decision travels along in the header `traceparent` (the last two digits, `01` or `00`), and all others follow it. In Go:

```go
sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(0.01)))
```

`ParentBased` is the essential word: if there's already a decision, respect it. `TraceIDRatioBased` calculates from the trace ID, and not with a random number, so that each service with the same rate would come to the same result.

It costs almost nothing, needs no additional servers, and has one flaw that can't be repaired: **at the start, nobody knows how the request will end.**

`samplelab` simulates ten minutes with 500 requests per second and five services:

| | Traces kept | Errors (of 333) | Slow ones (of 3,047) | Broken traces | GB per day |
|---|---:|---:|---:|---:|---:|
| Everything | 300,000 | 333 | 3,047 | 0 | 288 |
| **Head**, 1%, decided once | 2,988 | **2** | 23 | 0 | 2.9 |
| Each service for itself, 1% | 14,701 | 17 | 157 | **14,701** | 2.9 |

The third row happens if `ParentBased` is forgotten. The same amount of data, but all of it is worthless: every single trace consists of a fragment. The chance that all five services choose the same request is 0.01⁵.

How likely is it that at least one example of a fault is in the sample?

| The fault happens | 1% | 5% | 20% |
|---:|---:|---:|---:|
| 1 time | 1% | 5% | 20% |
| 10 times | 10% | 40% | 89% |
| 100 times | 63% | 99% | 100% |
| 500 times | 99% | 100% | 100% |

So head sampling is fine for questions about *frequent* things: which call is slow in general? For rare ones, it's a lottery.

## Deciding at the end

With **tail sampling**, all services record everything and send it to a collector. It waits until the trace is probably finished, looks at it, and *then* decides: errors always, slow ones always, a small part of the rest.

| | Traces kept | Errors | Slow ones | Broken traces | GB per day |
|---|---:|---:|---:|---:|---:|
| **Tail**, waits 10 s | 4,766 | **333** | **2,985** | 0 | 4.6 |
| … waits only 2 s | 2,999 | 332 | **1,218** | 0 | 2.9 |
| … 3 collectors, spans distributed at random | 4,766 | 333 | 2,985 | **3,264** | 2.9 |

For 1.6 times the data of the 1% sample, you have *all* errors. In return, three new problems come up.

**1. How long to wait?** Nobody says when a trace is finished ([Chapter 5](./05-tracing.md)). The collector just waits for a fixed time. What takes longer isn't there yet when it decides. With 2 seconds, of all things the slowest requests are missing: only 1,218 of 3,047. Even with 10 seconds, 62 are missing, those that run for up to a minute. So the waiting time must be longer than your longest normal timeout.

**2. Where do all the spans go?** In the meantime, everything is held in memory: requests per second × spans × bytes × waiting time. With 500 requests per second, 20 spans and 333 bytes each, that's at least 33 MB for 10 seconds. With 50,000 requests per second, 3.3 GB. If the memory isn't sufficient, the oldest traces are thrown away early, and during an incident, when everything takes longer, this happens first.

**3. All spans of a trace must arrive at the *same* collector.** With three of them behind a normal load balancer, each sees a part. One sees the error and keeps its spans, and the other two throw theirs away. Two thirds of the kept traces are broken. The remedy is two layers: the first distributes by trace ID, the second decides.

```mermaid
flowchart LR
    S1[service] --> L1[collector<br/>distributes by trace ID]
    S2[service] --> L1
    S3[service] --> L2[collector<br/>distributes by trace ID]
    L1 --> T1[collector<br/>waits and decides]
    L1 --> T2[collector<br/>waits and decides]
    L2 --> T1
    L2 --> T2
    T1 --> DB[(storage)]
    T2 --> DB
```

And don't forget: the *services* pay in full. They create and send every span, and only the storage becomes smaller.

### With the real one

The lab stack contains a configuration with these rules for the OpenTelemetry Collector:

```yaml
tail_sampling:
  decision_wait: 5s
  policies:
    - { name: errors, type: status_code, status_code: { status_codes: [ERROR] } }
    - { name: slow, type: latency, latency: { threshold_ms: 500 } }
    - name: some-of-the-rest
      type: probabilistic
      probabilistic: { sampling_percentage: 1 }
```

A small shop ran for 45 seconds with one of the incidents from [Chapter 9](./09-debugging-distributed-systems.md). The Collector's own metrics say: 1,748 traces received, **130 kept**. 118 of them because of an error, 112 because they were slow (most were both), and 13 by chance. All traces of the incident were there, and 93% of the data was gone.

## Calculating with a sample

Now somebody draws a chart from the kept traces: "error rate 7%". The truth is 0.11%.

Of course: all errors were kept, but only 0.5% of the others. A selected sample isn't a small copy of reality. Each kept trace has to say *how many it stands for*: 1 for an error, 200 for one of the rest. Then you add up the weights:

| | Count the traces | Add up 1/probability |
|---|---:|---:|
| Head, 1% | 0.07% | 0.07% |
| Tail | **6.99%** | **0.11%** |

The first row is also off, only by chance: two errors instead of the expected three.

The better way is usually a different one. **Calculate rates and percentiles from metrics, which see every request, and use traces for examples.** If metrics are generated from spans (the Collector can do that), it has to happen *before* the sampling.

### Exemplars: from the number to the example

A histogram says that 1% of the requests take over 900 ms. Which ones? An **exemplar** is the trace ID of one request, stored next to its bucket:

```text
http_request_duration_seconds_bucket{le="1"} … # {trace_id="7c7d83a701be26ae…"} 0.858
```

In the chart, it appears as a point, and one click opens the trace. That's the bridge from "how often" to "why". It only works if the trace of the exemplar was also kept. With 1% head sampling, the client library should only take exemplars from sampled requests. With tail sampling, exemplars of slow requests nearly always work, because slow ones are kept, and those of fast ones usually don't.

## What to choose

| Situation | Recommendation |
|---|---|
| Under about 100 requests per second | keep everything. The discussion costs more than the storage |
| Medium, one team | head sampling with 5 to 20%, **plus** a log line for each error with all fields |
| Large, many services | tail sampling: errors, slow ones, every rare route, 0.5 to 1% of the rest |
| Very large | first head sampling to 10%, then tail. The errors are then a sample too, but one of thousands |

Three additions that help every variant:

- **A way to force it.** A header that support or a developer can set, only from inside, so that *this* request is recorded in any case.
- **A minimum per route.** 1% of a route with 40 requests per day is one every two and a half days. In the simulation, 69 requests went to a rare route, and each strategy kept one or two. A policy that keeps at least a few per route and minute solves that.
- **The errors of the callers.** A trace with a declined card isn't worth keeping forever. Don't set the status to error for it.

## What breaks this design?

- **An outage.** If 50% of the requests fail, tail sampling keeps 50% of the traffic. Usually it's 1.6%, so that's thirty times as much. The storage breaks down at the worst moment. Every policy needs an upper limit, such as "at most 200 traces with errors per second".
- **Late spans.** The mail is sent 20 minutes later as part of the same trace, and the collector has forgotten the decision. It can remember decisions for a while (`decision_cache`), and links avoid the problem.
- **Different rates in different services** without `ParentBased`. Then the traces have holes that look like errors in the code.
- **Log lines are sampled independently.** Trace kept, logs gone, or the other way round. Decide both from the trace ID.

## Experiment

```bash
cd projects/labs
go run ./15-observability/samplelab      # 2 seconds, no server needed

cd 15-observability
COLLECTOR_CONFIG=collector-tail.yaml docker compose up -d --wait && cd ..
go run ./15-observability/shoplab -incident 3 -for 60s
curl -s 127.0.0.1:58888/metrics | grep tail_sampling_global
```

1. Add a policy to the simulation: 10 traces per minute for each route, whatever happens. How many rare ones are now kept, and how many more GB does it cost?
2. Let 30% of all requests fail for two minutes. What happens to the volume? Introduce an upper limit, and correct the weights so that the calculated error rate is still right.
3. Set `num_traces` in `stack/collector-tail.yaml` to 100, and start the shop again. Which metric of the Collector shows that something is wrong?

## Exercises

1. **Calculation.** 20,000 requests per second, 40 spans each, 333 bytes per span, waiting time of 30 s. How much memory do the collectors need together, at least? How many do you plan if each has 8 GB and one may fail?
2. **Reasoning.** With head sampling of 1%, somebody calculates p99 from the traces. Is it right on average? Is it usable? What about tail sampling with the policy "all slower than 500 ms"?
3. **Design.** A customer calls and gives you the ID from the error page. Which guarantee can you give that the trace exists? Design the sampling so that the answer is "yes, for 7 days".
4. **Debugging.** Since yesterday, 60% of the traces have had no root span. The code hasn't changed, but a second collector was added. Explain.

## Common misconceptions

- **"1% is representative."** For what's frequent. Of 333 errors, two were left.
- **"Tail sampling saves CPU in the service."** On the contrary: the service records everything.
- **"The error rate in the trace tool shows the error rate."** It shows how you've sampled.
- **"More collectors, more throughput."** Only with distribution by trace ID. Otherwise: more holes.

## Interview perspective

"You can't afford to keep all traces. What do you do?" Start with the requirement, and not with the technique: "All errors and all slow ones must be there, and of the rest enough to know what's normal." Then head or tail follows from it, with the price of each. Strong candidates name the three costs of tail sampling without being asked (waiting time, memory, routing by trace ID) and the danger during an outage. The follow-up is often: "Now your dashboard shows an error rate of 7%. Is that right?"

## Solution to the prediction

About three. In the simulation, it was two of 333. And no complete ones: the probability is 0.01⁵, one in ten billion. You store just as much, and have 14,701 fragments.

## Summary

Head sampling is cheap and blind: it keeps what's frequent and loses what's rare. All services have to follow the first decision, otherwise only fragments remain. Tail sampling looks at the finished trace and keeps all errors and slow requests with little storage, but it has to hold everything in memory for a while, has to get all spans of a trace in one place, and needs an upper limit for the day on which everything fails. A selected sample is no longer representative: weight it, or, better, take rates from metrics and let exemplars lead you to an example.

## Further reading

- [Sampling](https://opentelemetry.io/docs/concepts/sampling/) — OpenTelemetry (type: documentation). Both kinds, with their advantages and disadvantages, and when not to sample.
- [Tail sampling processor](https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/v0.167.0/processor/tailsamplingprocessor) — OpenTelemetry (type: documentation). All policies, the limits, and how it's scaled.
- [Scaling the Collector](https://opentelemetry.io/docs/collector/scaling/) — OpenTelemetry (type: documentation). Why this component can't simply be multiplied.
