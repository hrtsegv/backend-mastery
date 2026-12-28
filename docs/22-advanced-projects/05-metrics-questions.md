---
title: "One error happened, and the database says 1.33"
sidebar_label: "P4.1: Questions"
description: "Milestone 4 of the metrics database. Three meanings of 'how many in the last minute', compared with what really happened. Which sums can be calculated in parts and which can't, why two correct blocks give an increase that's 12% too low, and how a question is stopped before it has eaten the memory."
---

# One error happened, and the database says 1.33

*This story is constructed. The numbers are measured below.*

A payment fails. The counter goes from 0 to 1, and the chart shows 1.33 failed payments. "What's a third of a payment?" asks somebody from accounting.

The team explains that it's an estimate. The next day, another payment fails, and the chart shows 0. That's harder to explain.

The counter was right both times. The scrapes were right. The *question* was the problem: "how many in the last minute" has at least three meanings, and nobody had chosen one.

:::tip[Predict first]
A counter is scraped every 15 seconds. You ask for the increase in a window of one minute. (a) How many scrapes lie in the window, and how much time lies between the first and the last? (b) Sixty such windows lie side by side and cover an hour. You add up "last value minus first value" of each. How much of the truth do you get? (c) Three stores each know a third of the series. Which of these can you put together from three answers: sum, maximum, average, median, the five largest?
:::

## Three meanings of an increase

`windowlab` knows every single event and compares:

| One hour, as 60 windows of a minute | Last − first | Extrapolated | From before |
|---|---:|---:|---:|
| 10 per second, all the time | 75.0% | 100.0% | 99.8% |
| 6 errors, each one alone | 75.2% | 100.3% | 99.8% |
| 1,000 at once, in 5 seconds | 74.7% | 99.6% | 100.0% |
| the program restarts | 74.8% | 99.7% | 99.6% |
| 4 scrapes fail | 73.5% | 98.2% | 99.8% |

*(The sum of all windows, in percent of what really happened. Average of 300 hours.)*

**Last − first** loses a quarter. Four scrapes lie in a window of a minute, and between the first and the fourth are only 45 seconds. What happens between two windows belongs to nobody.

**Extrapolated** is what Prometheus does with `increase` by default: it takes the 45 seconds and stretches them to 60. On average, that's very good. For one single error, it isn't:

| The window in which one error happened says | | |
|---|---|---|
| last − first | 0 in 25% of the cases | 1 in 75% |
| extrapolated | 0 in 25% | **1.33** in 75% |
| from before | 0 in 13% | 1 in 87% |

**From before** begins with the last sample *before* the window. So the end of one window is the beginning of the next. Nothing falls between them, nothing is counted twice, and whole numbers stay whole. In the 13%, the error happened after the last scrape of its window. It isn't lost. It's in the next one.

That's the meaning in our specification. Prometheus can do it too (**[Implementation detail]**, 3.17 without a special switch), with the word [`anchored`](https://prometheus.io/docs/prometheus/latest/querying/basics/) behind the window.

Two edges belong to the definition, and both are in `truth.go`:

- **How far back is "before"?** At most five minutes before the window begins. Otherwise a program that was away for a day would deliver its whole day in one minute.
- **What if there's nothing before?** Then the first sample in the window is the beginning. A counter that's *born* with the value 1 shows no increase. You know the cure from [Module 15](../15-observability/03-metrics-and-cardinality.md#1-born-with-the-first-error): export it with 0 before the first error.

And a counter that becomes smaller has restarted. Then the new value counts from 0. What happened between the last scrape and the crash is gone, for every method.

## Which parts can be put together?

A question over two blocks, two stores or twenty machines is calculated in parts. It would be nice to calculate each part where the data is, and to send only the results: for 100,000 series of 40 services, that's 0.115 MB instead of 39 MB. But not everything can be cut:

| Put together from three stores | Wrong by, on average | At worst |
|---|---:|---:|
| sum of the sums | 0% | 0% |
| largest of the largest | 0% | 0% |
| average of the averages | 0.3% | 2.8% |
| the same, for a small service | **16%** | **149%** |
| all sums, divided by all counts | 0% | 0% |
| middle one of the medians | 3% | 16% |
| the top 5 of everybody's top 5 | **11%** | **28%** |

The average of averages is the most dangerous line. With 1,200 series, each store has about 400, and it's nearly right. All tests pass. For a service with five instances, one store has four of them and another has one, and suddenly that one counts as much as the four.

The rule: **send what can be added, and calculate the rest at the end.** Instead of an average, two numbers. Instead of a median, a [histogram](../15-observability/04-histograms.md), whose buckets can be added. For the five largest, there's no such trick if the same series, or parts of the same sum, lie in several stores. If each *group* lies completely in one store, there is.

In P4.1, it's easier: both stores have everything. So `ask` fetches *samples* from both and puts them together (**same series, same time: once**), and then calculates. The 39 MB are the price. Two sums, one from each store, couldn't be put together: if one store has a gap, nobody can see it in its sum.

## The seam between two blocks

A window from 13:59 to 14:01 lies in two blocks. The first idea is to calculate the increase in each block and add them up:

| | Wrong by |
|---|---:|
| increase in block 1 + increase in block 2 | **12.5% too low**, always |
| the same, but block 2 knows the last sample before it | 0% |

The step from the last sample in block 1 to the first one in block 2 belongs to neither. It's the same error as "last − first", in another place. (With 8 steps in a window of two minutes, one is missing.)

The simplest correct way: the parts of a store deliver *samples*, in one stream sorted by time, and only above them does something calculate. Then nobody up there knows that there are blocks. That's also where samples are taken once that exist [twice for a moment](./04-metrics-on-disk.md#twice-is-harmless-is-it).

```mermaid
flowchart LR
  B["blocks and<br/>memory"] --> M["by time,<br/>each once"] --> F["increase, rate<br/>per series"] --> A["sum by,<br/>division"]
```

## Milestone 4: `questions`

1. **The parser.** The [grammar](./02-project-metrics-database.md#the-language) has seven lines, and each becomes a function. Every function returns an error with a position. Then let Go's fuzzer run at it for a minute (`go test -fuzz`). A question from outside must never cause a panic.
2. **Find the series.** Each label has a list of series numbers, sorted. `a="1", b="2"` is the intersection of two lists. Start with the shortest one. `!=` and `!~` alone can't begin anything: they're removed from what the others have found. And a label that a series doesn't have counts as empty, so `route!="/x"` also finds series *without* `route`.
3. **Read with a beginning.** For a question from *Start*, you need samples from *Start − window − 5 minutes* on. Whoever forgets this gets correct charts, except for the first point.
4. **Steps.** A chart of an hour with a step of a minute and a window of five minutes: each sample is in five windows. Decode it once, and let two positions wander through the samples.
5. **Aggregate and divide.** `by (service)` without any label named `service` is one group, and not an error. A division finds its partner by the labels without the name. 0/0 is `NaN`, and that isn't an error either.

The bench doesn't compare to the last bit here: 0.1 + 0.2 + 0.3 depends on the order. One part in a billion is allowed.

## A question that's too large

`sum(rate({__name__=~".+"}[30d]))` is typed quickly. A million series, 170 billion samples. Without a limit, it takes the store with it, and the store is also taking samples at the moment.

- **Count before you read.** The index knows how many samples each piece contains. So a question can be refused before anything was decoded. The specification has `MaxSamples` for this, and the bench checks that you return `ErrTooMuch`.
- **Count each sample once,** not once per window. Otherwise the same question is refused with small steps and allowed with large ones.
- **At most four questions at the same time**, and the fifth waits. If it has waited too long, it gets an error ([Module 10](../10-scalability/10-admission-control.md)).
- **The `context` gets everywhere.** Whoever closes the browser doesn't want the answer any more. Check it once per series.

And say *what* was too much: "this question needs 172 million samples, 50 million are allowed. Use a shorter time or more labels" is an answer. "query failed" is a ticket.

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/windowlab   # 6 s
```

1. Set `scrape` to 30. Predict the first column. Then set `window` to 30 as well: what's left of "last − first" and of the extrapolation?
2. Why is "from before" at 99.8% and not at 100% for the steady counter? Where are the missing 0.2%? (What happens after the last scrape of the hour belongs to window 61.)
3. Use a different number of stores in `parts`: 30 instead of 3. Which rows get worse?

## Exercises

1. **Calculation.** A window of five minutes, a scrape every 15 seconds. How much does "last − first" lose now? For which windows is it good enough?
2. **Debugging.** Two stores, one of them was away for 20 minutes. `ask` takes the answer of whichever store is quicker. The chart of an hour looks different each time it's reloaded. Explain it, and say why "take the larger one" isn't the solution.
3. **Design.** `max by (service) (avg_over_time(memory_bytes[1h]))` over ten stores, with each *series* completely in one store. What does each store calculate, and what does the top do? And if a series could be divided over two stores?
4. **Reasoning.** An alarm asks `sum(rate(errors_total[5m])) > 10`. All instances are dead. What's the answer, and what does the alarm do?

<details>
<summary>Solutions</summary>

1. 20 scrapes with 19 intervals between them: 285 of 300 seconds. **5%** is missing. For windows of an hour, it's 0.4%, and nobody will notice. But single errors that fall between two windows are always lost completely.
2. One store has a gap of 20 minutes, the other one doesn't. The larger one works for counters without a restart, by luck. For memory or a queue, the larger value isn't the right one, and with `rate`, a gap can make the value larger or smaller. The samples have to be put together *before* anything is calculated.
3. Each store can calculate the average per series and the maximum per service, and the top takes the largest. This works because the average runs over *time* within one series, and that's in one place. If a series is divided, the stores must send sum and count per series, and the maximum can only be taken at the top.
4. After five minutes, there's nothing in the window. The answer is *empty*, not 0. Empty isn't larger than 10, so the alarm stays quiet, and that during the worst outage of the year. It needs a second alarm for "there's no answer" ([Module 15](../15-observability/08-slo-alerting.md#two-holes)).

</details>

## Common misconceptions

- **"The numbers of a monitoring system are exact."** They're exact at the moment of the scrape. Everything between is a definition.
- **"An average over everything is the average of the parts."** Only if all parts have the same size.
- **"Extrapolation is wrong."** It's right on average, and good for charts of large numbers. It's bad for rare things, and those are the ones for which people are woken up.

## Interview perspective

"How would you calculate a p99 over 100 machines?" is the classic question behind this chapter. The answer isn't a formula but a sorting: what can be added (sums, counts, buckets, largest), and what can't (averages, quantiles, distinct values). Say it in this order, then name the histogram and its error. If you then add by yourself that two *copies* of the same data are another problem than two *parts*, you've answered the next question as well.

## Summary

- "The increase in a minute" needs a definition. Ours begins with the last sample before the window, so windows side by side lose nothing.
- Send what can be added. Averages, medians and top lists can't.
- Seams lose the step between two parts. Put the samples together first, then calculate.
- Count what a question needs before you answer it, and refuse it with a sentence that helps.

## Further reading

- [Querying Prometheus: basics](https://prometheus.io/docs/prometheus/latest/querying/basics/) (type: documentation). The part about "extended range selectors" describes `anchored` and `smoothed`.
- [Prometheus TSDB (Part 5): Queries](https://ganeshvernekar.com/blog/prometheus-tsdb-queries/) — Ganesh Vernekar (type: article). How lists of series are intersected, and how blocks and memory become one stream.
