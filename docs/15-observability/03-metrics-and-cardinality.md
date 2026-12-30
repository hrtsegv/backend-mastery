---
title: "Five errors, and an increase of zero"
sidebar_label: Metrics and cardinality
description: "What Prometheus really stores, and four ways in which a correct counter turns into a wrong number: a series that is born with its first error, a peak between two scrapes, a restart after the sum, and an increase that is an estimate. Then what one label costs, measured."
---

# Five errors, and an increase of zero

*This story is constructed. The numbers are measured below.*

A payment provider changes its interface at night, and five payments fail with a new error, `invalid_currency`. The program counts them correctly. In the alert rule, it says: `increase(payment_errors_total[10m]) > 0`. The alert stays silent.

In the morning, somebody looks at the metric. There it is, with the value 5. The rule is right, the counter is right, and still nobody was called.

:::tip[Predict first]
A label value appears for the first time when the first error occurs. In Prometheus, the series starts with the value 5. What's the increase? Second question: two instances have counters at 1,000,000 and 50,000. The second one restarts and begins at 0 again. A recording rule had already added both, and the chart shows `rate()` of the sum. What does it show?
:::

## What is stored

A time series is a name with labels, and a list of pairs of time and value:

```text
http_requests_total{service="orders", instance="10.0.3.7:8080",
                    route="/orders/{id}", outcome="ok"}
   14:02:00  1204118
   14:02:15  1204733
   14:02:30  1205301
```

**Each different combination of labels is a series of its own.** Prometheus fetches the current values at an interval, typically every 15 to 60 seconds. It doesn't learn about events, only about the state at the moment of the scrape. Most mistakes with metrics come from forgetting that.

There are three types that matter. The type hardly changes the storage, but it says which questions are allowed:

- **Counter**: only rises, or starts at 0 again after a restart. The value itself is meaningless. You always ask for `rate()` or `increase()`.
- **Gauge**: rises and falls, such as queue length or memory. You look at it directly, and never with `rate()`.
- **Histogram**: many counters for one distribution. It has [a chapter of its own](./04-histograms.md).

(The fourth, *summary*, calculates percentiles inside the program. They can't be combined across instances, so you rarely want it.)

## Four correct counters, four wrong numbers

`countlab` lets a real Prometheus scrape two small services every second, and creates four situations.

### 1. Born with the first error

Five errors occur at once. For the label value `prepared`, the program had exported 0 at the start. For `late`, it hadn't:

| | Counter | `increase(…[10s])` |
|---|---:|---:|
| `kind="prepared"` | 5 | 5.16 |
| `kind="late"` | 5 | **0** |

`increase` calculates the difference between the samples in the window. The series `late` starts with 5 and stays at 5, so the difference is 0. Prometheus can't know whether the counter was at 0 before, or whether it only didn't see it.

This hits exactly the errors that never occurred before. The remedy is one line at the start of the program: create all label values that you know, with 0.

```go
for _, kind := range []string{"declined", "timeout", "invalid_currency", "other"} {
    paymentErrors.WithLabelValues(kind) // exists from now on, with 0
}
```

That's also a good reason for a fixed list with `other`, instead of an error text as a label. (Prometheus is working on start times for counters that would solve this. In 3.17, it's still behind experimental flags.)

### 2. Between two scrapes

For 300 ms, 500 requests are in progress at the same time, and 480 of them have to wait. Two metrics watch:

- The gauge `in_flight`: the highest value that Prometheus saw was **20**.
- The counter `waited_total`: `increase` says **512** (in reality 480).

A gauge is a photograph. What happens between two photographs doesn't exist. A counter doesn't forget anything: the event is still in the next sample. So **count events instead of measuring states**, wherever something can be short: requests that waited, refusals, seconds spent waiting. For the pool of `database/sql`, that means `WaitCount` and `WaitDuration`, and not `InUse`.

This is what [Module 01](../01-engineering-foundations/04-littles-law-and-queues.md) meant with "50% utilization": an average over a minute can hide ten seconds at 100%. The counter of waiting time shows it anyway.

### 3. First add, then calculate

The second instance restarts. Its counter goes from 50,000 back to 0. `rate()` recognizes that: if a counter falls, it was a restart, and counting continues from 0. In both cases, there were never more than 200 requests per second:

| Query | Highest value |
|---|---:|
| `sum(rate(lab_requests_total[4s]))` | 200 per second |
| `rate(job:lab_requests:sum[4s])`, added beforehand | **334,124 per second** |

In the second case, `rate` sees the *sum*, which falls from 1,050,000 to 1,000,000. It takes this for a restart, and believes that a million requests have arrived since. An autoscaler that reads this value orders a few hundred machines.

**First `rate`, then `sum`. Always.** The same applies to `max`, `avg` and all other aggregations over counters. In a recording rule, store rates, not sums of counters.

### 4. An increase is an estimate

During the whole experiment, the program counted 5,884 requests. `sum(increase(…))` says 5,761.5. Two reasons:

- What was counted between the last scrape and the restart is **lost**. Nobody ever fetched it.
- `increase` **extrapolates** to the edges of the window, because the samples rarely lie exactly there. So integers become fractions, such as 5.16 errors.

For an alarm or a chart, 2% doesn't matter. For an invoice, it does. Whatever has to be exact is a row in a database.

## What one label costs

The other big mistake with metrics is one label too many. [Module 06](../06-go-production/11-observability-baseline.md#cardinality-is-memory-that-never-shrinks) measured the cost inside the service. `cardlab` measures the other end. A service exports a counter with the label `customer`, with 100,000 values. Then it's deployed four times, and each time the pod gets a new name:

| | Series in memory | Still being sent | Memory of Prometheus |
|---|---:|---:|---:|
| Before | 945 | 0 | 29 MB |
| Label `customer` | 101,013 | 100,000 | 133 MB |
| After deployment 1 | 201,013 | 100,000 | 216 MB |
| After deployment 2 | 301,013 | 100,000 | 297 MB |
| After deployment 3 | 401,013 | 100,000 | 372 MB |
| After deployment 4 | 501,013 | 100,000 | **450 MB** |

About 0.8 KB per series, after garbage collection. (The process needs more: Go's heap grows to about twice that before the next collection.) Each scrape transfers 5.9 MB of text and takes up to 0.8 seconds.

The second column is the actual lesson. The service always sends 100,000 series, but the memory grows with every deployment. A new pod name means **new series**, and the old ones stay in memory until the block is written after about two hours (**[Implementation detail]**, Prometheus 3.17). This is called **churn**. A team that deploys ten times a day pays for ten times as many series as it sees in its queries. The label with many values was the mistake, and `pod` was the multiplier.

The calculation belongs in every code review of a new label:

```text
series = instances × product of the values of all labels × (histogram? about 14 : 1)
```

50 instances, 20 routes, 5 outcomes, as a classic histogram with 12 buckets: 50 × 20 × 5 × 14 = **70,000 series**, for a single metric. And with a label for 100 customers, 7 million.

### A limit, and what it does

`sample_limit` in the scrape configuration protects Prometheus against one bad service. `cardlab` sets it to 1,000, and the service sends 990, then 5,000 series:

| Sent | `up` | Series in Prometheus |
|---:|---:|---:|
| 990 | 1 | 990 |
| 5,000 | **0** | 990 |

The *whole* scrape is refused, not only the surplus. And the 990 aren't current values: they're the **old** ones, frozen. If you switch off a service, its series disappear at once, because Prometheus marks them as ended. After a refused scrape, that mark was missing in the experiment. Then the values stay visible until the lookback of 5 minutes is over, and look healthy. (**[Implementation detail]**, measured for 16 seconds with 3.17.)

So the limit needs an alarm on `up == 0`. Without it, you have exchanged a memory problem for a blind spot.

## Questions that you should be able to ask

Five patterns are enough for most of the work:

```promql
# The share of failures: both sides with rate, then sum, then divide
sum(rate(http_requests_total{outcome="error"}[5m]))
  / sum(rate(http_requests_total[5m]))

# By route: the same grouping on both sides
sum by (route) (rate(http_requests_total{outcome="error"}[5m]))
  / sum by (route) (rate(http_requests_total[5m]))

# Now compared with the same time a week ago
sum(rate(http_requests_total[5m])) / sum(rate(http_requests_total[5m] offset 1w))

# The five worst
topk(5, sum by (route) (rate(http_requests_total{outcome="error"}[5m])))

# Is the metric there at all?
absent(up{job="orders"} == 1)
```

- The window of `rate` must contain at least two samples. **[Common practice]** Take four times the scrape interval or more, so that one missed scrape doesn't leave a gap.
- An average of ratios is wrong: `avg(error_ratio)` over the instances gives an instance with 3 requests the same weight as one with 3,000. Add numerators and denominators separately.
- A query without a result isn't 0. A comparison with "nothing" is never true, so an alarm on a missing series never fires.

A **recording rule** calculates an expression regularly and stores the result as a new series. You need it for two reasons: a dashboard that is opened by 50 people shouldn't add up 70,000 series each time, and alarm and dashboard should show the same number.

## What a Go service should export

Not much. For each service, about 10 names:

| | Metric | Labels |
|---|---|---|
| **From the outside** | duration as a histogram (count and error ratio come with it) | route, outcome |
| **To the outside** | duration of each call, per attempt | target, outcome |
| **Limits** | requests in progress · waits and waiting time for each pool · length and age of each queue | pool, queue |
| **Runtime** | goroutines · heap compared with `GOMEMLIMIT` · CPU share of the garbage collector · open file descriptors | |
| **Version** | `build_info` with the constant value 1 | version |

The second row is the one that's most often missing. The *called* service measures only what reaches it. If the time is lost before that (DNS, a full pool, the network), only the *caller* sees it. If both are there, the difference is the answer: it lies in between.

From the runtime (`runtime/metrics`), one metric deserves more attention than it gets: `/sched/latencies:seconds`, how long goroutines were ready but waited for a processor. If it rises, the machine is full, no matter what the CPU average says ([Module 04](../04-go-runtime/11-measurement-toolkit.md)). The Prometheus client exports it if you ask for it: `collectors.NewGoCollector(collectors.WithGoCollectorRuntimeMetrics(collectors.MetricsScheduler))`.

`build_info` is a trick: the version isn't put on every metric, which would double all series during each deployment. It's one series per instance, and in the query you join it when you need it.

## What breaks this design?

- **Prometheus is a single process.** If one team's label brings it down, all alarms are gone. So limits per target, and a second small Prometheus that watches the first.
- **Pull doesn't fit short programs.** A job of three seconds is over before anybody scrapes it. It has to push its result, for example through the Collector.
- **Names change, dashboards don't.** After renaming a metric, the panel is empty, and nobody notices until the next incident. Search the rules and dashboards in the same pull request.
- **15 seconds.** An autoscaler or a person watching a deployment sees an event after up to one scrape, one evaluation and one window. Below about a minute, metrics aren't a control system.
- **Retention.** Prometheus keeps 15 days by default. The question "was it like this last Christmas?" needs a long-term store with coarser values.

## Experiment

```bash
cd projects/labs/15-observability
docker compose up -d --wait && cd ..
go run ./15-observability/countlab      # 45 seconds
go run ./15-observability/cardlab       # 60 seconds, Prometheus needs up to 1 GB
```

Before you start `countlab`, write down four numbers. Then change the scrape interval in `stack/prometheus.yaml` to 5 s (and restart Prometheus). Which of the four experiments change, and which don't?

While `cardlab` is running, open `http://127.0.0.1:59090/tsdb-status`. This page answers the question "which label is it?" for your real Prometheus too.

## Exercises

1. **Calculation.** 200 pods, 30 routes, 4 methods, 8 status codes, a classic histogram with 14 series. How many series is that at most? Why are there fewer in reality? You deploy 6 times a day, and 2 hours stay in memory. How many series are in memory after two deployments shortly after each other?
2. **Code review.** What's wrong with `rate(queue_length[5m])`, `sum(http_requests_total)`, `avg(rate(errors_total[5m]) / rate(requests_total[5m]))` and `increase(orders_total[1d])` for the daily report?
3. **Design.** The product team wants the error rate per customer, for 30,000 customers. Offer them three ways that don't end in 30,000 series. (One of them: the top 20 only.)
4. **Debugging.** After a deployment, the chart "requests per second" shows a peak of four million for one minute. Nobody else noticed anything. What do you look at first?

## Common misconceptions

- **"The counter shows it, so the alarm sees it."** The alarm sees the difference between samples.
- **"A gauge shows the peak."** It shows the value at the time of the scrape.
- **"Only 100,000 series are active, so that's what we pay for."** You pay for all that have appeared since the last block.
- **"With `sample_limit`, we lose only the surplus."** You lose the target, and keep its last values for a while.

## Interview perspective

"Design the metrics for this service." Count along while you answer: instances × routes × outcomes × buckets. Few candidates do this, and it immediately shows that you've operated such a system. Name both sides of a call, the caller and the called. If you're asked for "metrics per customer", don't just refuse: explain why the metric is the wrong place, and where the answer comes from instead (events, a top list, a log query). A frequent follow-up is `rate(sum(...))` against `sum(rate(...))`. The answer isn't "it's a rule", but what happens at the restart.

## Solution to the prediction

The increase is 0. Only the difference between samples counts, and all samples are 5. The chart shows a peak of hundreds of thousands per second (334,124 in the experiment), because the falling sum looks like the restart of a counter with a million.

## Summary

Prometheus knows only the values at the moments of the scrape. So create all label values with 0 in advance, count events rather than photographing states, calculate `rate` before `sum`, and don't use `increase` where exact numbers are needed. Each combination of labels is a series with about 0.8 KB of memory, and each deployment creates all of them again. Multiply before you add a label. Limits protect the server, but a refused target leaves frozen values, so watch `up`. Export few metrics: requests from outside, calls to others, limits, and the runtime.

## Further reading

- [Instrumentation](https://prometheus.io/docs/practices/instrumentation/) — Prometheus (type: documentation). Among other things: "Avoid missing metrics" and "Do not overuse labels", with numbers.
- [Querying basics](https://prometheus.io/docs/prometheus/latest/querying/basics/) — Prometheus (type: documentation). The section on staleness explains why series disappear or don't.
- [Storage](https://prometheus.io/docs/prometheus/latest/storage/) — Prometheus (type: documentation). Blocks, the write-ahead log, and the formula for disk space.
- [The USE method](https://www.brendangregg.com/usemethod.html) — Brendan Gregg (type: article). A checklist for resources.
