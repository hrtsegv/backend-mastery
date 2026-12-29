---
title: "More instances help only if the instances are the bottleneck"
sidebar_label: Bottleneck analysis
description: "Finding the limit of a system: service demands and the utilization law, the USE method, Amdahl's law and the Universal Scalability Law, with a system whose database looks half idle and is full."
---

# More instances help only if the instances are the bottleneck

At 2,000 requests per second, the p99 is 7.6 seconds. The application servers are 83% busy, the database 48% on average. The decision is clear: more application servers. The team goes from three to ten. The CPU falls to 25%, and everybody waits for the relief. The p99 is now 8.1 seconds, and the service completes no more requests than before.

The graphs were correct. The average of the database was the wrong question.

:::tip[Predict first]
Each request needs 5 ms of CPU in the application, and two queries of 4 ms in the database. The application has 3 instances with 4 cores. The database has 4 partitions with 8 cores each, and 55% of the queries go to partition 1. How many requests per second can the system complete, and which part is the limit? What is the average utilization of the database at this moment?
:::

## Demands

You don't need a simulation to answer this. For every resource, calculate its **demand**: the work that *one request* causes there.

> demand D = visits per request × time per visit
>
> utilization = requests per second × D / number of servers
>
> highest throughput = number of servers / D

**[Guaranteed]** The second line is the utilization law. It follows from the definition of the terms and needs no assumption about the arrivals or the distribution of the work.

| Resource | Demand per request | Servers | Highest throughput |
|---|---|---:|---:|
| Application | 5 ms | 12 cores | 12 / 0.005 = 2,400/s |
| **Partition 1** | 2 × 4 ms × 55% = 4.4 ms | 8 cores | 8 / 0.0044 = **1,818/s** |
| Partitions 2 to 4, each | 2 × 4 ms × 15% = 1.2 ms | 8 cores | 8 / 0.0012 = 6,667/s |

The smallest number wins. The system can't do more than 1,818 requests per second, and partition 1 is the **bottleneck**. This takes three multiplications, and it is the most useful calculation in this module.

The simulation confirms it:

| Requests/s | Completed | p50 | p99 | Application | Partition 1 | Database, average |
|---:|---:|---:|---:|---:|---:|---:|
| 1,000 | 1,000 | 12 ms | 37 ms | 42% | 55% | 25% |
| 1,400 | 1,397 | 13 ms | 39 ms | 59% | 77% | 35% |
| 1,600 | 1,604 | 15 ms | 49 ms | 67% | 89% | 40% |
| 1,750 | 1,746 | 20 ms | 112 ms | 72% | **96%** | 44% |
| 1,900 | 1,826 | 1,199 ms | 4,129 ms | 79% | **100%** | **46%** |
| 2,100 | 1,861 | 2,858 ms | 11,956 ms | 88% | 100% | 48% |

(It completes slightly more than 1,818, because the work is random and the run is only a minute long.)

The database never looks more than half busy. **An average over things that can't help each other is meaningless.** Partition 2 can't answer queries for partition 1. The same holds for the average over CPU cores with one busy thread, over disks, and over instances behind a bad load balancer. Always look at the busiest one as well.

### What each change buys

| Change | Limit of the application | Limit of partition 1 | Highest rate with p99 < 100 ms |
|---|---:|---:|---:|
| As it is: 3 instances | 2,400 | **1,818** | 1,600 |
| 2 more instances | 4,000 | **1,818** | **1,600** |
| A cache answers 60% of the queries | **2,400** | 4,545 | 2,300 |
| The partitions are balanced | **2,400** | 4,000 | 2,300 |
| Balanced, and 2 more instances | **4,000** | **4,000** | 3,500 |

The second line is money spent on nothing. The third and fourth remove the bottleneck, and at once *another* resource becomes the limit. **There is always a bottleneck.** Optimization moves it, and the last line only helps because the fourth one came first. Before every change, calculate where the next one will be. Then you know what the change can gain at most, here from 1,600 to 2,300.

## Finding it in a real system

In reality, no one gives you a table of demands. Brendan Gregg's **USE method** is a way to look for the bottleneck without a theory about the cause. For *every* resource, ask three questions:

- **Utilization:** how busy is it?
- **Saturation:** how much work is waiting for it?
- **Errors:** does it refuse work?

| Resource | Utilization | Saturation | Errors |
|---|---|---|---|
| CPU | per core, not only the average | run queue, PSI, throttling of the cgroup | |
| Memory | used | swapping, reclaim, OOM kills | failed allocations |
| Disk | busy time, IOPS compared with the limit | queue length, waiting time | I/O errors |
| Network | bits/s compared with the limit | drops, retransmits | interface errors |
| Connection pool | in use / size | `WaitCount`, `WaitDuration` | timeouts while waiting |
| Lock | time held | time waiting (mutex profile) | |
| Goroutine limit, queue | in use / limit | length, age of the oldest | rejected |
| API of someone else | calls compared with the quota | | 429 |

**Look at saturation first.** Utilization can mislead you, because averages hide bursts and imbalance. Waiting work, in contrast, is proof. The lower half of the table matters as much as the upper one: software resources have limits as well, and no cloud dashboard shows them. In the services of [Module 06](../06-go-production/09-connections-and-resources.md), the pool was full while the CPU was idle.

If everything is idle and the service is slow anyway, then it is waiting for something you haven't listed. Usually it is a lock, or another service.

**Measuring the demand.** Rearrange the utilization law: D = utilization × servers / throughput. A partition with 8 cores is 55% busy at 1,000 requests per second, so D = 0.55 × 8 / 1,000 = 4.4 ms. You can do this for every resource with two graphs that you already have, at a *moderate* load. This is how you find the bottleneck before it hurts.

## When adding stops helping: Amdahl and beyond

So far, all servers of one kind were independent. Twice as many did twice as much. That isn't always true.

**Amdahl's law:** if a share *s* of the work can't run in parallel, then with *n* workers

> speedup = 1 / (s + (1 − s) / n), and never more than 1 / s

With 5% serial work, 16 workers bring a factor of 9.1, 64 bring 15.4, and infinitely many bring 20.

Amdahl's curve flattens out, but it never falls. Real systems often become *slower* when you add more. The **Universal Scalability Law** by Neil Gunther adds a second term:

> X(n) = λ × n / (1 + **σ** (n − 1) + **κ** n (n − 1))

- **λ** is the throughput of one worker.
- **σ** (contention) is waiting for something that is shared, such as a lock.
- **κ** (coherence) is the cost of keeping each other up to date: cache lines between cores, or messages between nodes. It grows with the number of *pairs*, and that is why the curve turns down.

If κ > 0, there is a maximum, at n = √((1 − σ) / κ).

[Module 08](../08-databases/10-connection-pooling.md) measured PostgreSQL with 1 to 256 connections. The law fits these points like this:

| | σ | κ | Maximum according to the fit | Measured maximum |
|---|---:|---:|---|---|
| Reads | 0.018 | 0.00037 | 52 connections, 259,000/s | 64 connections, 237,729/s |
| Updates | 0.016 | 0.00008 | 112 connections, 31,800/s | 64 connections, 34,352/s |

And a measurement in Go, with 1 to 16 workers on 8 cores with 2 threads each. The scale is corrected for the fact that the second thread of a core brings less than the first:

| Speedup with | 4 workers | 8 | 12 | 16 |
|---|---:|---:|---:|---:|
| Nothing shared | 4.0 | 8.0 | 12.0 | 16.0 |
| 5% of the work under one lock | 3.9 | 7.5 | 8.6 | **9.4** |
| Short work, all take the same read lock | 3.8 | 7.6 | 11.0 | 13.2 |
| Short work, each reads the counters of all others | 3.5 | 6.4 | 7.6 | 9.5 |

The third line is worth a second look. A read lock lets all readers in at the same time, and still costs a sixth of the throughput, because every `RLock` writes to the same cache line.

### Describe, don't predict

The formula looks like a crystal ball: measure with a few workers, fit, and read off how many will be best. Try it with the updates above. If you fit only the points from 1 to 32 connections, the law predicts 25,611 per second at 64 (measured: 34,352) and 34,118 at 256 (measured: 26,104). The first is a quarter too low, the second nearly a third too high, and the maximum is in the wrong place.

It doesn't identify the cause either. For the lock in the Go test, the fit gives σ = 0 and κ = 0.0029, as if there were no contention at all, though a lock is the only thing these workers share.

**[Approximation]** So use the law for its two *questions*: What do my workers wait for? What do they have to tell each other? And use its shape as a warning: with coherence costs, adding capacity can make a system slower. For the numbers, measure at the size that you want to run.

## What breaks this design?

- **The mix changes, and the bottleneck moves.** In the morning it is the CPU, and at night, during the reports, it is the disk. Demands belong to a kind of request, so keep a table for each important one.
- **Closed loops hide the limit.** If the clients wait for answers, the throughput stops growing, but no queue becomes visible at the bottleneck. It is in the clients.
- **The demand is not constant.** With a cache, it falls while the load grows. With locks or a table that is getting larger, it rises.
- **Removing the bottleneck can cause an outage.** The slow part protected the next one. If the application suddenly sends twice as many queries, the database gets a load it has never seen.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/demandlab    # about 5 seconds, no server needed
go run ./10-scalability/usllab       # about 40 seconds, a real measurement
```

`demandlab` is a simulation, and its results are the same everywhere. `usllab` measures your processor. The numbers above come from a Ryzen 7 5800U (8 cores, 16 threads) on battery, with Go 1.26.6 and Linux 6.8. Before you start it, predict which of the three curves will be the worst on your machine.

## Exercises

1. **Estimation.** One request causes 3 ms of CPU in a service with 40 cores, 6 cache calls of 0.05 ms on one Redis thread, and 0.4 database queries of 10 ms on 16 cores. Where is the bottleneck, and at which rate? What happens if the hit ratio falls and the queries rise to 1.2 per request?
2. **Diagnosis.** Throughput doesn't grow any more. CPU is 40%, disk 10%, database 30%, and the p99 rises. Name four limits that would explain this, and one command or metric for each.
3. **Production.** Calculate the demand on each resource for the most important request of one of your services, from two graphs. Which one is next?
4. **Prediction.** In `demandlab`, let the cache answer 90% of the queries, for both 3 and 5 instances. Calculate the limits first.

## Common misconceptions

- **"The database is at 48%, so it has reserves."** The *average* has reserves.
- **"We scale horizontally, so there is no bottleneck."** Then you haven't found it yet.
- **"Fixing the bottleneck doubles the throughput."** Only until the next one, and that may be 10% away.
- **"Amdahl's law is about CPUs."** It applies to teams, builds and deployments as well.

## Interview perspective

"Adding servers didn't help. Why?" Answer with a method, not with a list of guesses: the limit is where servers / demand is smallest, so calculate the demand of each resource, and look at saturation, including pools and locks. Then name the two classical reasons for averages that lie: hot partitions and short bursts. If the interviewer asks about Amdahl, add the coherence term, and give an example in which more workers were slower.

## Solution to the prediction

**1,818 requests per second**, limited by **partition 1**. At this moment, the database is 45% busy on average: one partition at 100%, and three at 27%. The application would have been enough for 2,400.

## Summary

Every system has a bottleneck: the resource with the smallest ratio of servers to demand. You can calculate it from two graphs per resource. Averages over parts that can't replace each other hide it, and waiting work reveals it. Before you add something, calculate what it can gain at most and which limit comes next. Contention flattens the curve, coherence bends it down, and a formula that has been fitted to small sizes doesn't know what happens at large ones.

## Further reading

- [The USE Method](https://www.brendangregg.com/usemethod.html) — Brendan Gregg (type: article). With checklists for Linux.
- [How to Quantify Scalability](http://www.perfdynamics.com/Manifesto/USLscalability.html) — Neil Gunther (type: article). The Universal Scalability Law by its author, with examples.
- [Performance Modeling and Design of Computer Systems](https://www.cs.cmu.edu/~harchol/PerformanceModeling/book.html) — Mor Harchol-Balter (type: book). Chapters 6 and 7 on operational laws and on what a change can gain.
