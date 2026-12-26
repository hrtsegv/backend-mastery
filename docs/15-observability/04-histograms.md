---
title: "All requests take 275 ms, and the dashboard says 497"
sidebar_label: Histograms
description: "A percentile from a histogram is a guess inside a bucket. How large the error is with default buckets, with a bound at the promise, and with native histograms, measured on four distributions. And why the p99 of a quiet service jumps around although nothing changes."
---

# All requests take 275 ms, and the dashboard says 497

*This story is constructed. The numbers are measured below.*

A team has promised: 95% of all requests are answered within 300 ms. The dashboard shows a p95 of 488 ms, for weeks. The team optimizes: a cache, an index, a faster serialization. Nothing changes, the value stays at 488.

Then somebody writes the individual times to a file. The slowest request of the day took 295 ms. The promise was never broken. The dashboard was wrong the whole time, by exactly the same amount.

:::tip[Predict first]
All requests take between 255 and 295 ms. A histogram has bounds at 250 and 500 ms. Which p50 and which p99 does Prometheus calculate? What share of the requests lies below 300 ms, according to the histogram? Second question: a service always has the same distribution, with a p99 of 257 ms. You calculate the p99 of each minute from 100 requests. In which range do the values lie?
:::

## A percentile is a guess inside a bucket

[Module 01](../01-engineering-foundations/05-latency-is-a-distribution.md#you-cannot-average-percentiles) showed why percentiles can't be averaged, and why distributions are stored instead. A classic histogram does that with a few counters: how many requests took at most 5 ms, at most 10 ms, and so on up to 10 s. These counters can be added across instances, and that's the whole trick.

The price: which values lie *inside* a bucket is no longer known. `histogram_quantile` finds the bucket in which the percentile must lie, and then assumes that the values are evenly spread within it. If all 1,000 requests are between 250 and 500 ms, the 500th is presumed to be in the middle, at 375 ms.

`histlab` puts a million values each into real histograms and compares. In the case of the story:

| | p50 | p95 | p99 | Under 300 ms |
|---|---:|---:|---:|---:|
| **The truth** | 275 ms | 293 ms | 295 ms | **100%** |
| Default buckets (…, 250, 500, …) | 375 ms | 488 ms | 498 ms | **20%** |
| With a bound at 300 ms | 250 ms | 295 ms | 299 ms | **100%** |
| Native histogram | 275 ms | 295 ms | 297 ms | 100% |

The error can be as large as the bucket. Between 250 and 500 ms, that's a factor of 2. And it's *constant*: the service can become faster or slower within the bucket, and the p99 stays at 498. The chart then looks reassuringly calm.

The last column is even more important than the percentiles. The promise was "under 300 ms", and there's no bound at 300. So the question can't be answered. Prometheus guesses 20%.

### Three other shapes

| Distribution | | p50 | p95 | p99 |
|---|---|---:|---:|---:|
| **Typical**: median 40 ms, long tail | truth | 40 | 150 | 257 |
| | default | 42 | **199** | 273 |
| | native | 40 | 150 | 257 |
| **Two paths**: 98% cache (5 ms), 2% database (700 ms) | truth | 5.0 | 8.8 | 700 |
| | default | 5.1 | 9.8 | 750 |
| | native | 5.0 | 8.8 | 699 |
| **Timeouts**: 97% take 80 ms, 3% stop after 30 s | truth | 81 | 147 | **30,000** |
| | default | 82 | **236** | **10,000** |
| | native | 81 | 148 | 31,086 |

Look at the last one. The highest bound is 10 s. What lies above it is in the bucket "infinite", and there's nothing to interpolate. Prometheus then returns the last finite bound (**[Guaranteed]**, it's documented). **A p99 that stands still at exactly 10 s doesn't mean 10 s. It means "somewhere above".** If you see a perfectly horizontal line at a round number, check the bounds first.

## Choose the bounds by the question

Twelve classic buckets can't describe a distribution from 1 ms to 30 s precisely. They don't have to. They have to answer *your* questions:

1. **One bound exactly at every promise.** If you've promised 300 ms, there has to be one at 0.3. Then the share is counted, not estimated:

   ```promql
   sum(rate(http_request_duration_seconds_bucket{le="0.3"}[5m]))
     / sum(rate(http_request_duration_seconds_count[5m]))
   ```

   This is the best metric for an alert ([Chapter 8](./08-slo-alerting.md)), and it needs no percentile at all.
2. **One above your longest timeout.** Otherwise you can't distinguish "slow" from "stopped".
3. **A few around the normal value**, so that you notice when it shifts.
4. The rest roughly by a factor of 2.

Different services need different bounds. The default of the Go client (5 ms to 10 s) is made for "a network service in general". The comment in its source code says itself that you'll most likely have to define your own.

If you change bounds later, the old and new series don't fit together, and for some time the percentiles are nonsense. So think it over once at the beginning.

## Native histograms

A **native histogram** doesn't have fixed bounds. Its buckets grow by a constant factor, for example 9%, over the entire range, and only those that aren't empty are stored. In Go, one field is enough:

```go
prometheus.NewHistogramVec(prometheus.HistogramOpts{
    Name:                           "http_request_duration_seconds",
    NativeHistogramBucketFactor:    1.1, // each bucket at most 10% wider than the one before
    NativeHistogramMaxBucketNumber: 160, // if there are more, make them coarser
}, []string{"route", "outcome"})
```

With a factor of 1.1, there are 8 buckets between 1 and 2, and 8 between 2 and 4. So the bounds are at most 9% apart, and a percentile can't be further off than that, no matter where the values lie. In the tables, the largest error is 4%, and that's for the timeouts, whose values all sit at one point.

| | Classic, 12 buckets | Native, factor 1.1 |
|---|---|---|
| Error | up to the width of the bucket, a factor of 2 to 2.5 | at most 9% |
| Range | from the first to the last bound | unlimited |
| Series per combination of labels | 14 | **1** |
| Buckets used in the four cases | 12 | 2 to 85 |
| Choose bounds? | yes, in advance | no |
| Share under exactly 300 ms | exact, if there's a bound | estimated, but closely |

One native histogram is one series with a larger sample. Since memory depends mostly on the number of series, it's usually cheaper *and* more precise.

**[Implementation detail]** They've been stable since Prometheus 3.8, but scraping them has to be switched on: `scrape_native_histograms: true`. Their documentation now recommends them over classic ones wherever possible. OpenTelemetry has the same idea under the name *exponential histogram*.

For a change, you can send both. `client_golang` allows `Buckets` and the factor at the same time, and the lab stack is configured like that. Keep the classic bound at your promise until all alerts have moved.

## How many requests does a p99 need?

A quiet service, 100 requests per minute. The p99 jumps between 150 and 340 ms, and somebody writes a ticket each time. Has anything changed?

`histlab` draws from *the same* distribution again and again (median 40 ms, true p99 of 257 ms) and calculates an exact p99 for each window:

| Requests per window | 5% of the windows are below | In the middle | 5% are above |
|---:|---:|---:|---:|
| 20 | 94 ms | 175 ms | 393 ms |
| 100 | **154 ms** | 219 ms | **341 ms** |
| 1,000 | 220 ms | 253 ms | 295 ms |
| 10,000 | 245 ms | 257 ms | 271 ms |

With 100 requests, the p99 is practically the slowest or second slowest request, and so a matter of luck. From one minute to the next, it can double without anything having happened. With 20 requests, it's always the maximum, and on average it's far too low.

**[Approximation]** A percentile needs at least 10 values *above* it to be stable: 1,000 requests per window for p99, and 10,000 for p99.9. If you don't have them, make the window longer, or use a lower percentile, or count the share of requests over the limit across a longer time. Splitting by route, instance and outcome divides the requests too: 10,000 per minute over 20 routes and 25 instances are 20 per window.

## What the clock measures

The number in the histogram depends on where the clock starts:

- **In the handler**: without waiting for a goroutine, a middleware or the TLS handshake. The most flattering value.
- **In the outermost middleware**: better, but without the time in the accept queue ([Module 02](../02-operating-systems/05-sockets-from-the-kernel-side.md)).
- **At the load balancer or the caller**: with network and waiting. Closest to what the customer experiences.
- **In the browser or app**: the truth, with radio, DNS and rendering.

Alert on the outermost value you control, and use the inner ones for the search. If the caller measures 800 ms and the called service 20 ms, both are right, and the problem is in between.

And: when does it end? If the handler starts to send the body and the time is taken before that, a slow download is missing.

## What breaks this design?

- **Percentiles per instance, then the average.** Module 01 again. Add the buckets, then calculate once.
- **Forgetting `le`.** `sum by (route)` instead of `sum by (route, le)` throws away the bounds, and the result is empty. With native histograms, this mistake no longer exists.
- **Errors and successes in the same histogram.** Fast failures improve the p50 ([Module 06](../06-go-production/11-observability-baseline.md#red-split-by-outcome)). Separate them by `outcome`.
- **Milliseconds in a histogram for seconds**, or the other way round. All values land in one bucket. OpenTelemetry's defaults make this easy ([Chapter 7](./07-opentelemetry-in-go.md)).
- **Percentiles as the only view.** Two paths (cache and database) have two peaks. A p50 and a p99 show neither the gap nor its cause. A heatmap over time does.

## Experiment

```bash
cd projects/labs
go run ./15-observability/histlab      # 5 seconds, no server needed
```

1. Move the narrow distribution to 245–285 ms. Predict the p50 with the default buckets before you run it.
2. Set the factor of the native histogram to 1.5 and to 1.01. How many buckets are used, and how large is the error?
3. Take a distribution from one of your services: write 10,000 durations into a file, and let the lab read it. Which of the three histograms would you use?

## Exercises

1. **Calculation.** Bounds at 100, 200 and 400 ms. In them: 700 requests up to 100 ms, 250 between 100 and 200, and 50 between 200 and 400. What does `histogram_quantile` return for p90, p95 and p99? In which range can the true p99 lie?
2. **Design.** A payment service promises: 99% within 500 ms, and nothing waits for longer than 5 s. It usually takes 60 to 120 ms. Choose at most ten bounds, and justify each.
3. **Debugging.** A p99 chart shows a horizontal line at 2.5 s, for four hours, with small dips. Which two explanations are there? With which query do you tell them apart?
4. **Reasoning.** A colleague suggests: "Let's calculate the p99 per customer, for 5,000 customers." There are 200 requests per second in total. What do you answer, apart from the cardinality?

## Common misconceptions

- **"Prometheus calculates the p99."** It estimates it from counts between bounds.
- **"The p99 is stable, so the service is stable."** Maybe it can't show anything else.
- **"More buckets are better."** Each classic one is a series for every combination of labels. The right bound beats ten more.
- **"The p99 jumped, so something happened."** Count the requests in the window first.

## Interview perspective

"How do you measure latency?" "p99" is the expected word, and not yet an answer. What follows distinguishes candidates: where the clock runs, that buckets are added before a percentile is calculated, that there's a bound at the promise, and how many requests the window contains. A nice trap is the question: "The p99 has been at exactly 10 seconds for an hour. What's going on?" If you answer "the timeout is 10 s, *or* the histogram ends there, and I'd look at the count above the last bound", you've operated one.

## Solution to the prediction

p50 is 375 ms, and p99 is 498 ms, because all values lie in the bucket from 250 to 500 ms, and an even distribution is assumed. By the same assumption, 20% are below 300 ms: (300 − 250) ÷ (500 − 250). In truth, it's 100%.

With 100 requests per minute, 90% of the values lie between 154 and 341 ms, although nothing changes.

## Summary

A percentile from a classic histogram can be wrong by the whole width of a bucket, and it stands still while the service changes. So put a bound exactly at each promise and count the share below it, instead of estimating a percentile. A value that sticks to the highest bound means "above". Native histograms have buckets that grow by a constant factor: an error of at most 9% with a factor of 1.1, no bounds to choose, and one series instead of 14. A p99 needs about 1,000 requests per window, otherwise you're watching chance. And decide consciously where the clock starts.

## Further reading

- [Histograms and summaries](https://prometheus.io/docs/practices/histograms/) — Prometheus (type: documentation). When to use which kind, with calculated examples of the error.
- [Native histograms](https://prometheus.io/docs/specs/native_histograms/) — Prometheus (type: specification). Schemas, interpolation, and how they're stored. Long, but the first third is enough.
- [The tail at scale](https://research.google/pubs/the-tail-at-scale/) — Jeffrey Dean, Luiz André Barroso (type: paper). Why the 99th percentile matters at all when one request asks many servers.
