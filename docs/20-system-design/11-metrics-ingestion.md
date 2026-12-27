---
title: "The metrics failed at the moment when everybody looked"
sidebar_label: "Case study: metrics ingestion"
description: "20 million time series, one value each every 15 seconds. Three layouts on a real disk show why the data has to be turned by 90 degrees (256 bytes written per byte otherwise), why that needs two hours of memory, and how a busy day triples the series in it. Then the strongest lever: sum up before the data leaves the house."
---

# The metrics failed at the moment when everybody looked

*This story is constructed. The numbers come from the lab of this chapter.*

It's the busiest shopping day of the year, 8:55 in the morning. As planned, the platform starts 12,000 more pods. Each of them brings 500 time series. The metrics system was built for 20 million series, and 30% more in reserve.

At ten past nine, 26.3 million are in its memory. The first of its machines runs out of memory, restarts, reads its log, and runs out of memory again. The others take over its part, and follow.

At half past nine, the company sells more than ever before, and nobody can see it. The alarms are silent, because the same system calculates them. The autoscaler gets its numbers there too, so it does nothing any more. No pod is broken. There were only many *new* ones.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). 1,000 services with 40 pods each. Every pod delivers 500 series, one value every 15 seconds. There are 10,000 alarm rules and 5,000 dashboards. A question about the last hour takes 100 ms at most, and one about a whole year 5 seconds. If you've written the [two pages for P4.1](../15-observability/11-project-instrumentation-pass.md#a-look-ahead-the-design-for-p41), take them out. This is twenty times as much.

Predict as well: (a) Every series gets its own place in a file, and each scrape writes one sample of 16 bytes into each place. How many bytes does the disk write for one byte of data? (b) 20 million series are alive. Each service is deployed once during the day, and in the afternoon all machines get an update. How many series are in memory at the worst moment?
:::

## The hard part

*The data arrives turned by 90 degrees. To turn it, you hold two hours of it in memory. And what counts there is every series that was born in the meantime.*

```text
             12:00:00  12:00:15  12:00:30  12:00:45
 series 1       17        18        18        21     <- a question
 series 2        0         0         0         1        reads a line
 series 3      220       224       219       231
 ...
                ^
         every 15 seconds,
         one column arrives
```

Every write touches all series. Every question reads a few of them, over a long time. A file can be good for columns or for lines, and not for both.

## Three ways to write it down

`serieslab` writes the same four hours of 20,000 series to a real disk in three ways. After each scrape, everything is safe. Then it asks the same questions, with nothing in the cache:

| | Written per byte of data | One series, 4 hours | 100 series | All, one moment |
|---|---:|---:|---:|---:|
| Appended as it comes | **1.0×** | 3.9 MB, 90 ms | 307 MB, 426 ms | 0.3 MB, 0.7 ms |
| Each series has its place | **256×** | 16 KB, 0.2 ms | 1.6 MB, 17 ms | 82 MB, 820 ms |
| Collected in memory, then turned | 2.0× | 33 KB, 0.8 ms | 4.9 MB, 77 ms | 38 MB, 51 ms |

*(Times from a laptop on battery, the best of three attempts. The bytes are the same everywhere.)*

**Appending** is perfect for writing. But the 960 samples of one series lie in 960 different places. And for 100 series, it's faster to read everything.

**A place for each series** is perfect for reading. But a disk writes whole pages, 4,096 bytes for a sample of 16. So each byte costs 256. With 20 million series, that's more than 5 GB per second, without a break. Prometheus used to have [one file per series](https://prometheus.io/docs/prometheus/1.8/storage/) and collected 1,024 bytes in memory before it touched one. Its version 2 replaced exactly this part.

**The third way** is what nearly all of them do today. A scrape goes to a log at once, in case the machine dies, and into memory. After two hours (in the lab, after 30 minutes), the memory is written to a block in which each series lies in one piece. Each byte is written twice, and compressed to 1.3 bytes per sample ([Module 15](../15-observability/10-observability-at-scale.md) shows how), the second time hardly counts. You know this shape from the [LSM tree](../07-storage-engines/06-lsm-trees.md).

The price is in the first sentence of this section: you have to *hold* it. Two hours of everything, in memory.

## Which series?

Before a question can read a line, it has to find it. Which of a million series have `service="s17"` and `status="500"`?

| | Time |
|---|---:|
| Look at every series | 70 ms |
| One sorted list for each label value | **0.3 ms** |

For every value of every label, there's a list with the numbers of its series. The question takes the shortest list and looks up each of its entries in the others. It's the [GIN index](../08-databases/03-indexes-in-practice.md) from the databases again, and the search engine in [Chapter 15](./15-search.md) is built the same way.

This explains why samples are cheap and series aren't. A sample for a known series is 1.3 bytes. A *new* series needs its labels, an entry in each list, and an empty block in memory. The planning rules of [Grafana Mimir](https://grafana.com/docs/mimir/latest/manage/run-production-environment/planning-capacity/) calculate 2.5 GB for 300,000 series, so about 8 KB for each. That's as much as 6,000 samples.

## A busy day

The lab plays the day from the story, minute by minute. The morning brings more pods, each service is deployed once between nine and six o'clock, and at two in the afternoon, all machines get an update. A pod that's replaced comes back with a new name, so with new series. The old ones stay in memory until the next block is written.

| Millions of series in memory | 8:00 | 9:10 | 13:00 | 15:35 | At worst | In 3 copies |
|---|---:|---:|---:|---:|---:|---:|
| Everything, for each pod | 20.0 | 26.3 | 32.4 | 55.5 | **59.0** | 1,470 GB |
| 30 for each pod, the rest summed up | 1.7 | 2.0 | 2.4 | 3.8 | **4.0** | 100 GB |
| Only sums for each service | 0.5 | 0.5 | 0.5 | 0.5 | 0.5 | 12 GB |

20 million series are alive all day, and 59 million are in memory at five o'clock. **What fills the memory isn't how many series you have. It's how many are born.** Every rule that only limits the living ones misses this.

Now the second line. Of the 500 series of a pod, about 30 only make sense for this one pod: memory, processor, goroutines, restarts, its errors. The other 470 are requests and durations by route and status. Nobody ever looks at route `/orders` of pod 17. Everybody adds them up. So add them up *before* they travel.

That's a factor of 15, no database in the world offers you that, and it has a second effect. A sum for a service doesn't die with a pod. Deployments become invisible.

## The architecture

```mermaid
flowchart LR
  P["1,000 pods<br/>of one cell"] --> L["Local pair<br/>everything, 2 days<br/>alarms"]
  L -->|sums| C["Center<br/>3 copies,<br/>2 hours in memory"]
  C -->|blocks| O[("Object storage<br/>a year")]
  D["Dashboards"] --> C
  D --> O
```

**Local.** The 40,000 pods live in 40 cells with 1,000 each. Every cell has two small servers that collect the same 500,000 series, 1.5 million on the worst day. One ordinary Prometheus can do that. They keep everything for two days, they calculate the [alarms](../15-observability/08-slo-alerting.md), and the autoscaler asks them.

**The center** gets what's left: 1.7 million series, 4 million at worst. By Mimir's rules, three copies need about 40 cores and 100 GB. For everything, it would be 590 cores and 1.5 TB.

**A year on disk** is the small part. 1.7 million series × 2.1 million samples × 1.3 bytes are 4.6 TB, about $100 per month in object storage. Even all 20 million series would cost only about $1,250 there. The last two hours cost more than the last year.

**How is the center divided?** By the hash of the whole series, so that the load is even. In return, each question asks all machines. Divided by the name of the metric, a question would ask only one, but one popular name would fill it. And each team writes to 6 of the 30 machines only, so that an explosion in one team doesn't reach the others ([shuffle sharding](../10-scalability/05-partitioning-and-sharding.md#limit-the-damage-shuffle-sharding-and-cells)).

**Limits** at three places: series per pod, series per team, and *births per minute* per team. What's above is refused and counted, and the team gets a message.

| Rejected | Because | What would change our mind |
|---|---|---|
| Everything in the center | 59 million series on the worst day, for sums that nobody takes apart | you sell metrics to customers and can't know what they'll ask |
| Only local servers | "all shops together" has no answer, and a year doesn't fit | a single cell |
| PostgreSQL, one row per sample | 1.3 million rows per second. At [38 µs each](./02-building-blocks.md), 50 cores only for that | a few thousand series. Then it's a wonderful solution |
| Events instead of metrics | the costs grow with the requests | you have to ask about single customers |

**Promises.** An alarm works while the center is gone. A dashboard is at most 30 seconds behind. If one machine of the center dies, nothing is missing. If a team goes over its limit, its *new* series are refused, and its old ones continue.

**Five failures.**

1. *A machine of the center dies.* Two others have the same series. The new one reads the log, which takes minutes.
2. *The memory gets full.* At 80%, the center refuses new series. It never dies of them. A gap in the numbers of one team is better than no numbers for anybody.
3. *A cell can't reach the center.* It has two days on its own disk, and sends the rest later. The center has to accept data for hours whose blocks are already written.
4. *Somebody asks for all series over a year.* Reading runs on other machines than writing, and each question has a limit.
5. *The monitoring is down.* Who tells you? An alarm that always fires, and [somebody outside](../15-observability/08-slo-alerting.md) who calls when it stops.

**Attackers.** A label that contains something from the request, like the path, lets every stranger create series. A million different URLs are a million births. The limit per pod stops that. And metrics are business secrets: orders per minute is revenue per minute. So reading needs permission too.

**What we watch.** Births per minute and team. Series in memory against the limit. The delay between a cell and the center. How long the slowest 1% of the questions take.

## Ten times, a hundred times

At **10×**, there are 400 cells, and no local server notices. The center has as many series as the whole company had at the beginning, so now it needs its 30 machines, limits and shuffle sharding in earnest.

At **100×**, even the sums are too many. A layer for each region is added, and the center only gets what's compared across the whole world. That's a few thousand series.

At **a hundredth**, 200,000 series, you need one Prometheus and a second one beside it. No center. Most companies that operate a distributed metrics database could be here if they added up first.

## What breaks this design?

- **The question that nobody expected.** "Is it one pod?" After two days, the answer is gone. That's the price, and it should be written down.
- **A sum hides one sick pod.** One of 40 pods with nothing but errors is 2.5% in the sum. So errors belong to the 30 series that stay separate.
- **The version as a label.** Somebody adds `version` to every metric. Now the sums die with every deployment too, and you're back in the first line.
- **After a total failure, everything is new.** All 40,000 pods start within minutes, and 20 million series are born just when you need to see something. Practise that.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/serieslab   # 17 s, Linux, 1 GB of disk
```

1. Turn the data after 5 minutes instead of 30 (`block` = 20). Predict what happens to the third line: writing, one series, all series at one moment. What would you gain in memory?
2. Write a block every 30 minutes instead of every two hours (`cut` = 30, `keep` = 15). How many series are in memory at worst? Then find the price in your first experiment.
3. Everybody deploys between nine and ten, because of a rule that forbids it later. Change `r.IntN(9*60)` to `r.IntN(60)`, and compare 9:10 and 13:00.

## Exercises

1. **Calculation.** 3,000 pods, 800 series each, six deployments of everything per day, evenly divided. A dead series stays in memory for two hours on average. How many are in memory? How many gigabytes, with 8 KB each and two copies?
2. **Decision.** Which of these belong to the series that stay separate for each pod: (a) requests by route, (b) open connections to the database, (c) errors, (d) the duration of requests, (e) memory?
3. **Debugging.** Since yesterday's update of the platform, the memory of the center grows by 5% per hour, and never falls. The number of living series is constant. Name two suspects and the one query that decides between them.
4. **Design.** Marketing wants to see orders per minute for each of 50,000 shops. Is that a metric? Compare it with a table that's written once a minute, in bytes and in births.

## Common misconceptions

- **"We have 20 million series."** You have 20 million *living* series. The memory also knows the dead ones.
- **"Metrics need a lot of disk."** A year costs less than the last two hours.
- **"We need a distributed metrics database."** Maybe you need a sum.
- **"The monitoring failed because of the load."** It failed because of births. The number of requests hardly matters to it.

## Interview perspective

"Design a metrics system" has a hard part that can be drawn: columns arrive, lines are read. Draw it, say "256" and explain the way through memory. Then calculate births, not only samples. The strongest sentence comes at the end: "Before I distribute this over 60 machines, I'd ask who needs the value of a single pod." It shows that you design the question, and not only the database.

## Solution to the prediction

(a) **256.** The disk writes a page of 4,096 bytes for each sample of 16. (b) **59 million**, three times as many as are alive. Every pod that was replaced since the last cleaning is still in there, and in the afternoon, that's all of them.

## Summary

- Data arrives in columns and is read in lines. Turning it needs memory for everything that's new.
- One sample costs a byte. One new series costs as much as thousands of samples.
- The memory follows the births: deployments, scaling, updates of machines.
- Sum up before the data travels. It's the only lever with a factor of ten and more.
- Alarms and autoscalers ask the local server, never the center.

## Further reading

- Fabian Reinartz, [*Writing a Time Series Database from Scratch*](https://web.archive.org/web/20190501000000/https://fabxc.org/tsdb/) (type: article, archived). The author of Prometheus' storage explains the 90 degrees ("vertical and horizontal"), the births ("series churn") and what he did about both.
- Grafana, [*Planning Grafana Mimir capacity*](https://grafana.com/docs/mimir/latest/manage/run-production-environment/planning-capacity/) (type: documentation). Rules for each part of a large metrics system. Put in your own numbers before you decide that you need one.
- Prometheus, [*Storage*](https://prometheus.io/docs/prometheus/latest/storage/) (type: documentation). What's on the disk: the log, the blocks of two hours, and what's lost after a crash.
