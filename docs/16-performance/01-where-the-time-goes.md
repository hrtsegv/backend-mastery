---
title: "40% faster, and nobody noticed"
sidebar_label: Where the time goes
description: "Four parts of a request become 40% faster, one at a time. Two of them change nothing at all, one only helps under load, and one shortens the wait. Which part is worth it, how to calculate that before the work, and what a report has to contain so that others can believe it."
---

# 40% faster, and nobody noticed

*This story is constructed. The numbers are measured below.*

A week of work. The function that checks the signature of a request is now 40% faster. The benchmark is clean, `benchstat` says p = 0.000, the review is full of praise. After the deployment, the team looks at the dashboard. Then it looks for the button that enlarges the scale.

The function had taken 0.3 of 20 milliseconds.

:::tip[Predict first]
A request checks a signature (0.3 ms of CPU), then asks two services at the same time (9 ms and 14 ms of waiting), and then renders the answer (5 ms of CPU). You may make *one* of the four parts 40% faster. What does each of them bring for the median, with little load? And does the order change if the server is at 86% of its CPU?
:::

## Four times 40%

`sharelab` does exactly this experiment, on a server with two cores:

| 40% faster | 40/s: p50 | p99 | CPU | 320/s: p50 | p99 | CPU |
|---|---:|---:|---:|---:|---:|---:|
| *(as it was)* | 20.9 ms | 23.3 ms | 11% | 36.0 ms | 85 ms | 86% |
| **Signature**: 0.3 → 0.2 ms CPU | 20.7 | 23.0 | 11% | 35.5 | 104 | 84% |
| **Prices**: 9.0 → 5.4 ms waiting | 20.8 | 23.2 | 11% | 33.9 | 77 | 87% |
| **Stock**: 14.0 → 8.4 ms waiting | **16.4** | **20.5** | 13% | 31.2 | 71 | 87% |
| **Render**: 5.0 → 3.0 ms CPU | 19.2 | 21.7 | **8%** | **19.8** | **61** | **57%** |

Four things are in this table.

**The share limits the gain.** The signature was 1.5% of the time, so even an infinitely fast version would bring 1.5% at most. It's [Amdahl's law](../10-scalability/03-bottleneck-analysis.md#when-adding-stops-helping-amdahl-and-beyond), and it takes one line:

> gain ≤ share of the part. With 40% faster: 0.4 × share

You can calculate that *before* the week of work.

**What isn't on the longest path brings nothing.** The prices took 9 ms, almost half of the request, and they became 3.6 ms faster. But the request waits for the stock anyway, which takes 14 ms. A profile or a list of durations doesn't show that. A trace does: it's the [critical path](../15-observability/05-tracing.md).

**Waiting and calculating are two budgets.** Under low load, the shorter stock query brings the most: 4.5 ms. Under high load, rendering wins by far, although it became only 2 ms faster. The reason: rendering uses the resource that everybody is queueing for. From 86 to 57% utilization, the queue almost disappears ([Module 01](../01-engineering-foundations/04-littles-law-and-queues.md#the-curve)), and *every* request benefits, even in the parts that nobody touched.

**The noise is larger than you think.** Look at the prices at 320 per second: 33.9 instead of 36.0 ms, 6% better? Shortening that call can't change anything there. It's an experiment whose true result is known to be zero, so the 6% are the measuring error of this column. For the p99, the error is even larger: with the *faster* signature, it rose from 85 to 104 ms. Such a row, in which nothing can happen, belongs in every series of measurements (**an A/A test**). Only what's clearly larger than its deviation is a result.

## First the budget, then the profile

So, before you look at any code, write down one request. Two columns, because it's two budgets:

| Part | Time | Of it, CPU | On the critical path? | Gain at most: latency | … CPU |
|---|---:|---:|---|---:|---:|
| Signature | 0.3 ms | 0.3 ms | yes | 1.5% | 6% |
| Prices | 9 ms | 0 | **no** | **0** | 0 |
| Stock | 14 ms | 0 | yes, up to 9 ms | 25% | 0 |
| Render | 5 ms | 5 ms | yes | 25% | **94%** |

The stock query can bring 5 ms at most, and not 14: below 9 ms, the prices become the longest path.

Which column counts depends on the complaint:

| Complaint | Budget | Tool |
|---|---|---|
| "It's slow", at any time of the day | latency | trace, critical path, number of round trips ([Chapter 9](./09-round-trips.md)) |
| "It's slow in the evening" | CPU, or another queue | utilization, CPU per request, profile ([Chapter 4](./04-cpu-profiling.md)) |
| "Sometimes it's slow" | the tail | histogram, single traces, [Chapter 3](./03-tail-latency.md) |
| "It's expensive" | CPU or memory per request | profile of the whole fleet |

**CPU per request** is the most useful number of all, and it's missing on most dashboards: CPU time used, divided by requests. It hardly depends on the load, so you can compare Tuesday with Sunday and version 41 with version 42. And it converts directly into money.

## If it's X, then Y must change by Z

[Module 04](../04-go-runtime/11-measurement-toolkit.md#a-workflow) described the course of an investigation. The hardest step is the fifth: *predict what a repair will change, and by how much.* It sounds like a formality, and it's what makes the difference between measuring and looking around.

> **Hypothesis:** the allocations are what's slow. **If that's right**, then going from 203 to 16 must reduce the share of the collector from 21 to under 5 µs per request.

This one is from [Chapter 5](./05-memory-and-allocations.md), and it was wrong: the share rose to 44. Without the number, somebody would have written: "16 instead of 203 allocations, optimization successful". With it, there was a contradiction that somebody had to explain. The explanation (bytes count, and not pieces) was worth more than the optimization.

**A hypothesis that can't fail isn't one.** "Presumably it's the garbage collector" isn't. "If I turn it off for a minute, the p99 falls below 50 ms" is.

And before you build the repair: is there a cheaper way to ask the same question? Leave the part out completely, answer with a constant, double the number of connections. If the *best imaginable* repair doesn't help, you don't have to build the real one.

## Is it worth it?

Suppose a core costs $30 per month. (An assumption. Use yours.)

> value in 2 years = saved cores × $30 × 24

| | Saved | In 2 years | A week of work costs about |
|---|---:|---:|---:|
| 2 instances with 2 cores each, 30% less CPU | 1.2 cores | $860 | $4,000 |
| 200 instances with 4 cores each, 3% less CPU | 24 cores | $17,000 | $4,000 |

For the small service, a second instance is the better engineering decision. In the large one, 3% pays for a month. **The same change is right in one place and a waste of time in the other**, and the code doesn't tell you which.

Two values are missing in this calculation. Latency can be worth something in itself (people cancel, promises break). And each clever trick costs something for as long as it exists: it has to be understood, tested, and taken into account with each change.

So stop when the goal has been reached. "It could be even faster" is always true.

## A report that others can believe

An example. The measured numbers come from `alloclab` ([Chapter 5](./05-memory-and-allocations.md)). The goal and the predictions are invented, to show where they belong:

> **Listing orders needs less than half the CPU: 389 → 178 µs per request.**
>
> **Setting.** 100 orders, 10 KB of JSON, 1,500 requests/s (open), server with 2 cores, 100 MB of other objects. Go 1.26.6, Ryzen 7 5800U, mains power. Generator on the same computer.
>
> **Where the time went.** Predicted: 60% encoding, 20% collector. Measured: 72 of 389 µs for the collector.
>
> | # | Hypothesis | Before → after | Verdict |
> |---|---|---:|---|
> | 1 | `map[string]any` and `fmt` cause most of the work: a struct halves it | 389 → 213 µs | right, a little less than expected |
> | 2 | Growing slices are the rest: stating the size brings 30 µs | 213 → 178 µs | right |
> | 3 | Fewer allocations relieve the collector: 203 → 16 makes 21 µs into 5 | 21 → **44 µs** | **wrong.** Fewer pieces, but twice the bytes. Taken back |
>
> **What it costs.** One more type. The JSON has the same content, but a different order of the fields. A client that compares text would notice that.
>
> **Not examined.** Lists with more than 100 orders. The first 30 seconds after the start.
>
> **Why we're stopping.** The goal was 200 µs. The next step would be an encoder of our own for 41 µs, and we don't want to maintain that.

Read it as an opponent would. Which questions remain? A good report answers four that are usually missing: *How large is the noise? What didn't work? What does it cost? What do we not know?*

## What breaks this method?

- **The wrong average.** "A request takes 20 ms" can mean that 99% take 5 ms and 1% takes 1.5 s. Then there's no typical request to divide into parts. Look at the distribution first ([Chapter 3](./03-tail-latency.md)).
- **The bottleneck moves.** After rendering is faster, something else is the largest part. Every table of shares is only valid until the next change.
- **Two changes at once.** One brings 20%, the other costs 10%, and you keep both.
- **The number becomes the goal.** Whoever is rewarded for a low p99 finds a way: answer errors quickly, leave out the slow customers, measure at the better place.
- **It's faster, and it's wrong.** A cache that nobody empties brings excellent numbers. The tests come before the benchmark.

## Experiment

```bash
cd projects/labs
go run ./16-performance/sharelab      # 60 seconds, no server needed
```

1. Before you start it: calculate all ten p50 values at 40/s and enter them in a table. Where are you off by more than 0.5 ms?
2. Make the stock 40% faster *and* the prices. How much more does that bring than the stock alone? Calculate first.
3. Start it twice and compare both outputs. Which differences between two rows are larger than the difference between two runs of the same row?
4. Change the number of cores from 2 to 4. Which row is now the best one at 320 per second?

## Exercises

1. **Calculation.** A checkout takes 800 ms: 350 ms payment provider, 200 ms for 40 queries one after the other, 150 ms CPU, 100 ms fraud check (at the same time as the provider). The goal is 500 ms. Which two changes do you make, and what's left?
2. **Hypotheses.** Rewrite these so that they can fail: "The database is overloaded." "Too many goroutines." "The network is slow today."
3. **Code review.** A pull request: "Replaced `fmt.Sprintf` by a `strings.Builder` everywhere (112 files). About 3× faster in the benchmark." What do you answer?
4. **Decision.** Calculate for your own service what 10% less CPU is worth in two years. How many hours of work would that justify?

## Common misconceptions

- **"Faster is faster."** Only on the critical path, or at the bottleneck.
- **"I optimize what's largest in the profile."** The CPU profile doesn't even contain the 14 ms of waiting.
- **"The result is significant, so it matters."** p = 0.000 says that the difference is real, and not that it's large.
- **"If a hypothesis is wrong, the time was wasted."** It's the only time in which you've learned something about the system that you didn't know.

## Interview perspective

"The service is slow. What do you do?" The interviewer waits for you to begin with a solution (cache, index, more machines). Begin with two questions: *slow for whom, and compared with what?* Then the budget for one request, then the largest part on the critical path, then a prediction with a number. If you're asked for an example, tell one in which you were wrong. And say at which point you'd stop.

## Solution to the prediction

At low load, the median was 20.9 ms. Signature: −0.2. Prices: 0, because the stock query runs at the same time and takes longer. Stock: −4.5 (not −5.6, because below 9 ms the prices would become the longer part, and starting and waking up cost a little as well). Render: −1.7.

At 86% of the CPU, the order is reversed. Rendering almost halves the median and lowers the p99 by more than a quarter, because it takes load off the resource that everybody is waiting for. The shorter stock query is hard to distinguish from the noise there.

## Summary

A part that takes 1.5% of the time can bring 1.5% at most, however good the work is. So first the budget of one request, in time *and* in CPU. For latency, only the critical path counts, and under load only the bottleneck. A hypothesis contains a number and can fail. Every series needs a row in which nothing can happen, to show how large the noise is. A report says what didn't work and what the change costs. And whether it was worth it is decided by a multiplication with the number of machines, not by the code.

## Further reading

- *Programming Pearls*, 2nd ed., Column 7: "The Back of the Envelope" — Jon Bentley (type: book). Calculating before building, in ten pages.
- [Methodology](https://www.brendangregg.com/methodology.html) — Brendan Gregg (type: article). A collection of good methods, and of the bad ones that everybody uses, with names.
- [Performance Hints](https://abseil.io/fast/hints.html) — Jeff Dean and Sanjay Ghemawat (type: guide). When you should think about speed early on, with estimates and many real examples.
