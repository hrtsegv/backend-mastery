---
title: "$256,000 a month for six log lines"
sidebar_label: Observability at scale
description: "What it costs to watch a system with 20,000 requests per second, calculated from measured sizes. Why a sample needs 1.3 bytes and a span 333, which levers save the most, how long to keep what, how large systems are divided, and when to build and when to buy."
---

# $256,000 a month for six log lines

*This story is constructed. The sizes are measured below, the price is an assumption.*

A shop grows from 500 to 20,000 requests per second. Every service writes six log lines per request, as it always has. Nobody decided that. Then finance asks why the third-largest item in the cloud bill is called "logs", and whether somebody reads them.

An evaluation shows: in the last 90 days, less than 0.1% of the lines were ever part of a search result. The rest was written, transported, indexed, stored, and deleted.

:::tip[Predict first]
20,000 requests per second, each of which passes through 8 services on 400 instances. Put these in order of their volume per day, and estimate the factors between them: (a) 1,000 time series per instance, every 15 s; (b) one JSON event per request and service; (c) four spans per request and service. Second question: a sample consists of a time and a value, 8 bytes each. How many bytes does it take on the disk?
:::

## A day of everything

`costlab` measures the sizes with the real formats and multiplies:

| | Per second | Raw, GB/day | Stored, GB/day |
|---|---:|---:|---:|
| Traces, 100%, 4 spans per service | 640,000 | **18,420** | 3,552 |
| Logs, 6 lines per service | 960,000 | **17,087** | 3,069 |
| Logs, one wide event per service | 160,000 | 6,608 | 733 |
| Metrics with a label for 50 customers | 1,333,333 | 1,843 | 173 |
| Traces, 1% | 6,400 | 184 | 36 |
| **Metrics**, 1,000 series per instance | 26,667 | **37** | **3.5** |

Between the first and the last row lies a factor of 500 raw, and 1,000 on the disk. The most important difference isn't in the table, though: **logs and traces grow with the number of requests. Metrics don't.** With ten times the traffic, every row with logs or traces becomes ten times as large, and the two with metrics stay the same. What they grow with are instances and labels ([Chapter 3](./03-metrics-and-cardinality.md)).

How much is that in money? Suppose a provider charges $0.50 for each GB received. (**[Approximation]** Prices differ by a factor of ten and more. Insert your own.)

| | Per month |
|---|---:|
| Traces, 100% | $276,000 |
| Logs, 6 lines | **$256,000** |
| Logs, one event | $99,000 |
| Logs, one event, all errors and 5% of the rest | **$5,500** |
| Traces, 1% | $2,800 |

The step from the second to the fourth row saves 98%, and what you lose is mostly the 200th copy of a request that went well.

## Why a sample takes 1.3 bytes

A sample has a time (8 bytes) and a value (8 bytes). Prometheus stores it in one to two bytes on average. The trick comes from Facebook's *Gorilla*, and it's worth understanding, because it shows why metrics are so cheap, and when they stop being cheap.

**Times** come at a regular interval. So you don't store the time, and not even the difference from the previous one, but the *change of the difference*. With a scrape every 15.000 s, that's 0, and for a 0, a single bit is enough. In the paper, that applies to 96% of all times.

**Values** often don't change, or only a little. You store the XOR with the previous value. If they're the same, the result is 0: one bit again. If they're similar, only a few bits in the middle differ, and only those are written down.

`costlab` contains such an encoder:

| | Bytes per sample |
|---|---:|
| A counter that stands still, punctual scrapes | 0.42 |
| The same, scrapes 2 ms early or late | **1.30** |
| A counter with about 100 requests per second | 3.68 |
| A gauge with random fractions | **8.32** |

Three practical conclusions. A series that never changes is almost free on the *disk* (but not in memory, where it's the series that counts). Punctuality matters. And random numbers with many digits can't be compressed: a gauge of 0.4372918 instead of 0.44 costs real money, for digits that nobody looks at.

You'll need this encoder again in [P4.1](../22-advanced-projects/04-metrics-on-disk.md), together with the way back.

## The levers, in the order of their effect

1. **Don't produce it.** A log line "entering function" doesn't become useful in cheaper storage. Six lines → one event: factor 2.6 raw and 4 on the disk.
2. **Count it instead of storing it.** "How often did X happen?" needs a counter, and not a million lines.
3. **Select.** Errors and slow requests completely, a small part of the rest, with its weight ([Chapter 6](./06-sampling.md)). Factor 20 to 100.
4. **Drop labels.** One label with 50 values makes metrics 50 times as expensive.
5. **Keep it for a shorter time.** Two weeks instead of three months. Factor 6, and rarely painful.
6. **Store it more cheaply.** Object storage instead of SSDs, columns instead of an index. Factor 3 to 10, and it costs work.

Teams often begin at the bottom, because no developer has to change anything there. The effect is at the top.

## How long to keep what

At Facebook, 85% of all queries asked for data from the last 26 hours. Gorilla was built on this observation: the last day in memory, everything else somewhere slower. You'll find the same shape almost everywhere, so there's no reason to treat all data alike:

| | Fast and complete | Then | Why |
|---|---|---|---|
| Metrics | 2 to 4 weeks | 1 to 2 years, one value per 5 min | comparison with last year, capacity planning |
| Wide events | 1 to 2 weeks | errors for longer | "since when has this customer had the problem?" |
| Traces | 3 to 7 days | those attached to an incident: forever | rarely asked for after a week |
| Profiles | 1 to 2 weeks | one per version | comparison between versions |
| Audit logs | by law | **a separate system** | they're records, and not telemetry |

If you make values coarser (**downsampling**), an average isn't enough. A 5-minute average hides the peak, and the average of a p99 is meaningless. Store the minimum, maximum, sum and count, and for distributions the histogram.

And note the [last row](./02-structured-logging.md): what has to be complete must not run through a system that's allowed to lose data.

## When one server is no longer enough

**[Approximation]** A single Prometheus manages a few million series. With the 0.8 KB measured in Chapter 3, 10 million series need 8 GB only for the living heap, and twice that in practice. Then it's divided:

```mermaid
flowchart LR
    subgraph A[region or team A]
        PA[Prometheus:<br/>scrape, alarms, 2 weeks]
    end
    subgraph B[region or team B]
        PB[Prometheus:<br/>scrape, alarms, 2 weeks]
    end
    PA -->|remote write, selected series| C[central:<br/>distributed by series,<br/>object storage, years]
    PB -->|remote write| C
    C --> Q[queries across everything]
```

**The alarms stay local.** They must work even if the connection to the center is broken. The center is for questions about everything and for the long term. Mimir, Thanos and VictoriaMetrics are systems for this. Under the hood, you'll recognize old friends: consistent hashing of the series ([Module 10](../10-scalability/06-consistent-hashing.md)), a write-ahead log and compaction ([Module 07](../07-storage-engines/06-lsm-trees.md)).

For events, the decision is a different one: *when do you pay?*

| | Writing | Searching for a word | Grouping by any field |
|---|---|---|---|
| Full index (Elasticsearch) | expensive | fast | medium |
| Index only of a few labels (Loki) | cheap | slow, reads everything in the period | slow |
| Columns (ClickHouse and similar) | cheap | medium | **fast** |

Logs are written once and hardly ever read. That speaks against paying most when writing. For wide events, where you group by fields nobody thought of before, columns fit best, which is why many newer systems use them.

## Budgets, because goodwill isn't enough

Nobody creates a million series on purpose. It happens in a pull request with three lines. So costs need the same treatment as memory or CPU: an owner, a limit, and visibility.

- **Every signal carries the name of a team**, and every team sees its consumption each week, next to that of the others. Do this before you make any rule: most waste isn't defended, it just wasn't noticed.
- **A limit per service**: series per target (`sample_limit`), log bytes per minute, spans per second. What exceeds it is dropped *and counted*, and the team gets an alarm.
- **A check before merging**: a new label with its calculation (instances × values) in the pull request.
- **Regular cleaning up**: series that appear in no dashboard, no rule and no query of the last 60 days. Your storage's query log can tell you which ones those are.

**[Approximation]** As an order of magnitude: if watching costs more than 10 to 20% of what's being watched, look closer. In the example, that threshold is quickly passed: $256,000 a month is probably more than the 400 instances cost.

## Build or buy?

| | Buy | Operate it yourself |
|---|---|---|
| Costs grow with | volume, hosts, users | machines **and people** |
| The first year | cheap | expensive |
| At a very high volume | very expensive | cheaper per GB |
| Who's woken up when it fails? | they | you, during your own incident |
| Changing later | hard with foreign agents, easy with OpenTelemetry | possible |

The calculation that's often forgotten: a system that watches everything has to be more reliable than everything it watches. That needs on-call duty, updates and capacity planning. Two people for it cost $25,000 to $40,000 a month (**[Approximation]**). Below that, buying is nearly always the cheaper choice.

Whatever you choose: instrument with OpenTelemetry and send through your own Collector. Then the decision can be reversed.

## What breaks this design?

- **The amount grows during an incident.** Errors write more lines, retries create more spans, and a stack trace has 100 lines. The system for finding faults is overloaded exactly when there is one. So limits per service, and an order in which things are dropped: first the normal traces, and last the errors and metrics.
- **It depends on what it watches.** If the metrics are in the cluster whose network has failed, or if the login of the dashboard uses the service that's down, you're blind. The minimum is a way from outside: an artificial customer and an alarm that don't need anything of yours.
- **Savings that nobody sees.** If you sample 5% and the dashboard doesn't know, all numbers are wrong by a factor of 20. The weight belongs in the data.
- **Cheap to store, expensive to query.** A dashboard with 40 panels over 30 days, reloading every 10 seconds, open on 60 screens. Limits belong on the reading side as well.

## Experiment

```bash
cd projects/labs
go run ./15-observability/costlab      # 2 seconds, no server needed
```

1. Replace the constants with those of a system you know. Which row is the largest? Which lever do you pull first?
2. Let the gauge in the lab be rounded to two digits after the decimal point. Predict the bytes per sample. Why does rounding to a multiple of 1/64 help much more? (Think of the bits of a `float64`.)
3. Add a further row: a classic histogram with 14 series for 20 routes and 5 outcomes on 400 instances, compared with a native one.

## Exercises

1. **Calculation.** 3 million series, scraped every 30 s, 1.5 bytes per sample. How much disk space do 30 days need? And two years, with five values (minimum, maximum, sum, count, last) per 5 minutes?
2. **Decision.** You're to cut costs by 70% within a month, without more risk during incidents. The state: 6 log lines per request, 100% of the traces, 90 days for everything. Write down the order of your steps, with the expected effect of each, and what you give up.
3. **Design.** Design the metric system for 200 services in three regions: where is data scraped, where do alarms run, what's in the center, and what happens if a region loses its connection for an hour?
4. **Reasoning.** "We keep everything for a year. Storage is cheap." Give three arguments against it that aren't about the price of the storage.

## Common misconceptions

- **"Storage costs almost nothing."** Receiving, indexing, copying and querying cost. Storage is usually the smallest part.
- **"Metrics are cheap."** They're cheap *per request*. A wrong label makes them the most expensive signal.
- **"If we don't store it, we'll miss it one day."** Sometimes. But it has to be weighed against $250,000 a month, and not against nothing.
- **"Open source is free."** The license is.

## Interview perspective

"Design a monitoring system" is a classic, and this chapter is its core. Begin with the numbers: how many series, which interval, how long? Samples per second × 1.5 bytes × retention gives the disk, series × about 1 KB gives the memory. That's when it becomes clear what has to be divided. The points that show depth: the compression and why it works, that most queries ask for the last day, that alarms run locally, and what's dropped first under overload. You'll build a part of it yourself in P4.1. Two case studies in Module 20 design the whole of it: [metrics](../20-system-design/11-metrics-ingestion.md) and [logs](../20-system-design/12-log-aggregation.md).

## Solution to the prediction

Traces 18,420 GB per day, events 6,608 GB, metrics 37 GB. So 500 : 180 : 1. And a sample takes about 1.3 bytes instead of 16 if the value stands still, and up to 8 with random numbers. Prometheus gives an average of 1 to 2.

## Summary

Logs and traces cost per request, and metrics per series. That's why metrics are cheap as long as the labels are bounded, and why everything else has to be selected as the traffic grows. The greatest effect comes from data that isn't produced at all, then from counting, then from selecting. Cheaper storage comes last. Almost all questions are about the last day, so not everything has to be kept fast and complete. Large systems scrape and alert locally and collect centrally. Give each team a budget and show it its consumption. And make sure that the thing you use to find an outage isn't a part of it.

## Further reading

- [Gorilla: a fast, scalable, in-memory time series database](https://www.vldb.org/pvldb/vol8/p1816-teller.pdf) — Pelkonen et al., Facebook (type: paper). The compression in Section 4.1 takes two pages, and the statistics about queries are at the beginning.
- [Canopy: an end-to-end performance tracing and analysis system](https://research.facebook.com/publications/canopy-end-to-end-performance-tracing-at-scale/) — Kaldor et al., Facebook (type: paper). A billion traces per day, and how they're turned into tables that can be queried, instead of only being looked at one by one.
- [Storage](https://prometheus.io/docs/prometheus/latest/storage/) — Prometheus (type: documentation). The formula for disk space, and remote write.
- [Scaling the Collector](https://opentelemetry.io/docs/collector/scaling/) — OpenTelemetry (type: documentation). When more instances help, and when they don't.
