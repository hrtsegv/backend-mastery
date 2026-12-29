---
title: "Latency is a distribution"
description: Why the mean hides what users experience, what percentiles actually measure, how fan-out turns a backend's p99 into everyone's p50, and why you cannot average percentiles.
---

# Latency is a distribution

The dashboard says mean latency is 9.7 ms. Support says the product is slow. Both are right. Two percent of requests take 200 ms because they miss a cache and hit a cold path, and every page load makes ten backend calls, so one page load in five includes one of those requests. The mean is 9.7 ms. The product is slow.

A latency is not a number; it is a distribution, and the shape of the distribution — not its average — is what users, SLOs, and incidents are about. This chapter teaches you to think in distributions: what percentiles mean, why the mean misleads, how fan-out amplifies the tail, why percentiles cannot be averaged, and where the tail comes from. Modules 15 and 16 build the measurement and diagnosis on top.

:::tip[Predict first]
A backend's p99 latency is 200 ms. (1) A page load calls ten instances of that backend in parallel and waits for all of them. What fraction of page loads take longer than 200 ms? (2) A user's session makes 50 requests over ten minutes. What is the probability the user experiences at least one request over 200 ms? (3) Ten instances of a service report their own p99s. Can you compute the fleet's p99 from those ten numbers? Write down answers before reading on.
:::

## Why the mean lies

Request latencies in real services are almost never symmetric. They are a *mixture*: a large population of fast requests (the hot path — cache hit, indexed query, small response) and a small population of slow ones (cache miss, cold code path, lock contention, garbage-collection pause, retry, slow dependency). The mixture has a long right tail, and the arithmetic mean is dragged toward it.

The experiment below generates one million requests from such a mixture: 98% log-normally distributed around 5 ms, 2% around 200 ms.

```
One backend, 1,000,000 requests (ms):
  mean    9.7   p50    5.0   p90    8.1   p99  197.2   p99.9  455.2   max 1517.2
```

The mean is 9.7 ms. No user experiences 9.7 ms: most of them get about 5 ms, and one in fifty waits for around 200 ms, some of those much longer. The mean is a *weighted sum that no request produced*. It is still useful — Little's Law works with means, capacity planning works with means — but it answers the question "how much total time is being spent", not "what is it like to use this".

The median (p50) says what the typical request looks like: 5 ms. It says nothing about the tail. A change that makes the slow 2% ten times slower does not move the median at all.

**Percentiles** describe the distribution at chosen points. The p99 is the latency that 99% of requests beat — equivalently, the latency of the slowest 1%. Which percentile matters depends on the question:

| Percentile | What it tells you | Use it for |
|---|---|---|
| p50 | The typical request | Detecting broad regressions; capacity reasoning |
| p90 / p95 | The experience of the unlucky tenth or twentieth | Most product-level SLOs |
| p99 | The slowest 1% — which, with fan-out, is most users (below) | Backend SLOs; the number to alert on |
| p99.9 | 1 in 1,000 — at 10k req/s, that is ten requests per second | High-volume services; catching GC and lock pathologies |
| max | The single worst request | Detecting hangs and timeouts; too noisy to alert on |

Choose two or three and watch them together. A rising p99 with a flat p50 is a tail problem (contention, GC, a slow dependency on a rare path); a rising p50 is a broad one (saturation, a slow query on the hot path). The pair diagnoses; either alone does not.

## The tail at scale

Here is why the p99 is not "the 1% we can ignore".

A request that fans out to *N* backends in parallel and waits for all of them is as slow as the slowest. If each backend independently has a 1% chance of exceeding its p99, the probability that *at least one* of the N does is:

> **P(slow) = 1 − 0.99ᴺ**

| N | P(at least one backend slower than its p99) |
|---|---|
| 1 | 1% |
| 2 | 2% |
| 10 | 9.6% |
| 50 | 39.5% |
| 100 | 63.4% |

At a fan-out of 100 — not exotic for a search, a feed, or a page assembled from many services — **the backend's p99 is the aggregate's p50.** Nearly two-thirds of requests experience what was supposed to be the rare case. The experiment measures exactly this:

```
Fan-out to N backends in parallel (response = slowest of N), 200,000 requests:
     N      p50      p99    p99.9   P(at least one backend > its own p99)
     1     5.0    197.8    445.3   measured 1.0%   theory 1-0.99^N = 1.0%
     2     6.1    276.8    534.6   measured 2.0%   theory 1-0.99^N = 2.0%
    10     9.0    454.2    723.0   measured 9.7%   theory 1-0.99^N = 9.6%
    50   156.9    637.2    936.3   measured 40.2%   theory 1-0.99^N = 39.5%
   100   243.6    718.6   1034.7   measured 64.2%   theory 1-0.99^N = 63.4%
```

At N = 100, the median response is 244 ms — worse than the single backend's p99 of 198 ms. The p99 of the fan-out is 719 ms, and it is made entirely of the backend's p99.9 and beyond.

The same arithmetic applies **across time instead of across backends.** A user session of 50 requests hits the p99 at least once with probability 1 − 0.99⁵⁰ ≈ 40%. Two in five users see the "rare" slow request in every session. A p99 SLO is, from the user's point of view, close to a p60 SLO.

Three consequences for design:

**The tail is a per-backend obligation.** For a 10-way fan-out to keep 99% of its responses under 200 ms, each backend needs 0.999¹⁰ ≈ 0.99 — a **p99.9** under 200 ms, not a p99. Each layer of fan-out demands roughly one more nine from the layer below.

**Reduce fan-out where you can, and hedge where you cannot.** Hedged requests (send the same request to a second replica after the first has been slow for, say, the p95 delay; take whichever answers first) cut the tail dramatically at a small cost in extra load; tied requests and backup requests refine this. [Module 16](../16-performance/03-tail-latency.md) covers the techniques and their costs.

**Variance at the backend is the root cause.** Every technique that reduces the *spread* of backend latency — bounding queue depth, avoiding lock contention, tuning GC, making the slow path less slow — pays off multiplied by the fan-out. A backend team that reduces its p99.9 from 450 ms to 100 ms has improved the p50 of a 100-way caller by more than any optimization the caller could make itself.

## You cannot average percentiles

Ten instances each report a p99. The fleet's p99 is not the average of those ten, nor the max, nor any function of them. Percentiles are not additive, not averageable, and not mergeable — a percentile is a property of a *whole population*, and ten summaries of ten sub-populations do not determine it.

The experiment makes one of ten instances six times slower (a bad host, a noisy neighbour, a full disk) and compares:

```
Ten instances, one degraded (all its latencies x6), equal traffic:
  mean of the ten instance p99s:  298.4 ms
  true fleet p99 (merged data):   214.0 ms
  true fleet p99.9:              1196.2 ms
```

The averaged p99s overestimate the fleet p99 by 40% here; with a different mix they underestimate. Neither is right, and the error's direction is unpredictable. Notice what the true distribution shows and the average hides: the fleet **p99.9 is 1.2 seconds** — the degraded instance owns the top of the tail, and the average of p99s erased it.

The same trap in time: averaging per-minute p99s over an hour does not give the hourly p99. A two-minute incident with a 5 s p99 is diluted into fifty-eight quiet minutes and disappears.

The way out is to **never store percentiles; store distributions.** Histograms with fixed buckets (Prometheus classic histograms) can be summed across instances and over time, then queried for any percentile at read time. Mergeable sketches (HDR histogram, t-digest, DDSketch) do the same with bounded error and less space. [Module 15](../15-observability/04-histograms.md) covers choosing buckets — with one caveat worth knowing now: a percentile computed from buckets is only known to lie *within* a bucket. Prometheus's `histogram_quantile` interpolates linearly inside the bucket (**[Implementation detail]**), so a p99 that falls in the 100–250 ms bucket may be reported as any value in that range; put bucket boundaries at the latencies your SLOs care about, or use native (exponential) histograms.

A final trap, for later: load generators that wait for a slow response before sending the next request *under-sample the slow period* — while the server is stalled, no new requests are issued, so the stall is recorded once instead of many times. The measured percentiles are optimistic, sometimes wildly. This is **coordinated omission**, and [Module 16](../16-performance/02-load-testing.md#the-generator-that-waits-politely) shows how to load-test without it.

## Where the tail comes from

The tail is not noise. It has causes, and each has a signature and a module:

| Cause | Signature | Where it is covered |
|---|---|---|
| Queueing at high utilization | p99 rises before p50; correlates with load | This module (previous chapter); Module 10 |
| Garbage-collection pauses | periodic p99 spikes; correlates with allocation rate | Module 04 |
| Lock contention | p99 rises with concurrency, not load; block-profile shows it | Modules 04, 05, [16](../16-performance/06-contention-and-scheduling.md) |
| Cache misses (in-process, distributed, database buffer) | bimodal distribution; miss rate predicts tail | Modules 08, 09 |
| Rare code paths | bimodal; specific inputs; trace shows a different span tree | [Module 15](../15-observability/05-tracing.md) |
| Retries and timeouts | tail at multiples of the timeout; p99 ≈ timeout | Modules 06, 17 |
| TCP retransmission | spikes at ~200 ms or more (minimum retransmission timeouts) | Module 03 |
| Scheduler and CPU throttling | periodic stalls under container CPU limits | Modules 02, 04 |
| Noisy neighbours, disk stalls | one instance's tail, not the fleet's | Modules 02, 07, 17 |
| Fan-out amplification | aggregate p50 ≈ backend p99 | This chapter; [Module 16](../16-performance/03-tail-latency.md) |

When you see a tail, the first question is *which of these is it*, and the first tool is to look at the distribution's shape: bimodal points to a rare path or a miss; periodic points to GC or a scheduler; load-correlated points to queueing; concurrency-correlated points to contention; instance-specific points to hardware or neighbours.

## Experiment

The claim under test: *the mean hides a 2% slow path that dominates the user experience; fan-out multiplies it exactly as the formula says; averaging percentiles gives a wrong answer.*

```bash
cd projects/labs && go run ./01-foundations/tail
```

The program (`projects/labs/01-foundations/tail`) draws from the mixture, computes the statistics, simulates fan-out, and compares averaged percentiles with merged ones. The distribution itself is two lines:

```go
// sample draws one latency in milliseconds from the mixture.
func sample(rng *rand.Rand) float64 {
	if rng.Float64() < 0.02 {
		return lognormal(rng, 200, 0.5) // the slow path: ~2% of requests
	}
	return lognormal(rng, 5, 0.35) // the hot path
}
```

Before changing anything, predict; then:

1. Set the slow-path probability to 0.2% and to 20%. How do the mean, p50, and p99 move? At what probability does the p99 stop reflecting the slow path at all?
2. Add a third mode — 0.1% of requests at 2 s (a timeout). Which percentile detects it? What does it do to a 100-way fan-out?
3. Make the fan-out wait for the *fastest 9 of 10* backends instead of all 10 (the shape of a "return partial results" design). How much of the tail does that remove?

## Exercises

1. **Estimation.** A search page fans out to 40 shards. Product wants 95% of searches under 300 ms. What per-shard percentile must be under 300 ms? What if 2 of the 40 shards can be dropped (partial results)?
2. **Debugging.** After a deploy, a service's mean latency fell 30% and its p99 doubled. Name three kinds of change that produce exactly that signature, and say what evidence would distinguish them.
3. **Design.** A team proposes an alert on "average latency over 5 minutes above 50 ms". Explain, with the numbers from this chapter, what incidents it will miss. Propose a better alert and say what data it requires.
4. **Reasoning.** Two services have identical p50 and p99. One has a p99.9 of 300 ms; the other, 3 s. Which do you want as a dependency, and what does it cost the caller if it chooses wrong? Assume a 20-way fan-out.
5. **Reflection.** Look at how your team's dashboards compute fleet-wide percentiles. Are they merging histograms, or averaging per-instance percentiles? If the latter, find one incident that the averaging would have hidden.

## Common misconceptions

- **"The p99 only affects 1% of requests."** It affects 1 − 0.99ᴺ of *responses* for an N-way fan-out and 1 − 0.99ᴹ of *sessions* of M requests. At N = 100 or M = 50, that is most of them.
- **"If the mean is fine, the system is fine."** The mean is dominated by the fast majority; the tail can grow tenfold before the mean visibly moves.
- **"You can average p99s across instances or minutes."** You cannot; store histograms or sketches and compute percentiles from the merged distribution.
- **"The max is noise."** The max is noisy *as an alert*, but a max that sits exactly at a timeout value is a signal: something is hanging until the deadline.
- **"Tail latency is a performance problem."** It is usually a *design* problem — fan-out, retries, contention, unbounded queues — and the fix is usually structural, not an optimization.

## Interview perspective

Interviewers probe distributions to see whether you design for users or for dashboards. Strong answers use percentiles by default, apply the fan-out formula when a design has parallel calls ("with 20 backends we need each one's p99.9 under the budget"), and know that percentiles must be computed from merged histograms. Weak answers say "we'll monitor average latency" or set a per-backend p99 equal to the end-to-end target. Follow-ups: "how would you reduce the tail?" (hedging, reducing fan-out, bounding queues, fixing variance at the source), "what do you alert on?" (percentiles from histograms; burn rates in [Module 15](../15-observability/08-slo-alerting.md)), and "what's wrong with this load test?" (coordinated omission, closed-loop generators).

## Solution to the prediction

(1) 1 − 0.99¹⁰ = **9.6%** of page loads exceed 200 ms — ten times the backend's own rate. (2) 1 − 0.99⁵⁰ ≈ **39.5%** of users see at least one slow request per session. (3) **No.** Ten per-instance p99s do not determine the fleet p99; you need the merged distribution — a summed histogram or a mergeable sketch. If you answered "average them", the experiment above shows the answer being wrong by 40% and hiding a 1.2-second p99.9.

## Summary

- Latency is a mixture with a long right tail; the mean is a weighted sum no user experiences; the median ignores the tail.
- Percentiles describe the distribution at chosen points; watch p50 and p99 together, and p99.9 at high volume.
- Fan-out and repeated requests amplify the tail: 1 − 0.99ᴺ; at N = 100 the backend's p99 is the user's p50; each fan-out layer demands another nine from the layer below.
- Percentiles cannot be averaged across instances or time; store histograms or sketches and compute at read time; mind bucket resolution and coordinated omission.
- The tail has causes — queueing, GC, contention, misses, rare paths, retries, retransmits, throttling, neighbours — each with a signature and a module.

## Further reading

- *The Tail at Scale* — Jeffrey Dean and Luiz André Barroso, Communications of the ACM (paper, 2013). The definitive short paper on fan-out amplification and the techniques that tame it (hedged and tied requests, micro-partitions, selective replication). Read it now; [Module 16](../16-performance/03-tail-latency.md) revisits it.
- [How NOT to Measure Latency](https://www.youtube.com/watch?v=lJ8ydIuPFeU) — Gil Tene (talk, various years; slides and video online). Coordinated omission, why percentile "averages" are meaningless, and the origin of HdrHistogram. Abrasive and correct.
- *Metrics, tracing, and logging* and the histogram sections of the Prometheus documentation (docs). How classic and native histograms represent distributions and what `histogram_quantile` actually computes; needed for [Module 15](../15-observability/04-histograms.md).
