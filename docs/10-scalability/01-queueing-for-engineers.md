---
title: "80% busy is calm with 64 workers and painful with one"
sidebar_label: Queueing for engineers
description: "Queueing theory for engineers: utilization, variance and the number of servers in one formula, checked in a simulation; pooling, slow requests among fast ones, square-root staffing, and why averages of one minute hide an overload."
---

# 80% busy is calm with 64 workers and painful with one

Every morning at nine, users complain for half a minute. The dashboard shows a CPU of 72% and a p99 of 2.9 seconds for this minute. "We still have 28% left," says the first engineer, "so it can't be the CPU." The second one wants to double the number of workers. The third one says that queues begin at 80%, everybody knows that.

All three are wrong, and each of the errors can be calculated.

:::tip[Predict first]
A service has 16 workers, each request needs 10 ms, and the workers are 80% busy. In version A, all requests wait in one queue. In version B, each worker has its own queue, and every request goes to a random one. How long does a request wait on average in A, and how long in B? Then: 1% of the requests are reports that need 300 ms, the others need 2 ms. Which share of the work do the reports cause?
:::

## Three things decide the waiting time

[Module 01](../01-engineering-foundations/04-littles-law-and-queues.md) introduced utilization, ρ, and the formula 1/(1 − ρ). That formula belongs to one special case: a single server, random arrivals, and work with an exponential distribution. Real services differ in all three respects. **Kingman's formula** covers more cases. For one server:

> mean wait ≈ **ρ / (1 − ρ)** × **(Ca² + Cs²) / 2** × **S**

- **S** is the mean time that one request needs.
- **ρ / (1 − ρ)** is the effect of the load. At 50% it is 1, at 80% it is 4, at 90% it is 9.
- **(Ca² + Cs²) / 2** is the effect of the variance. C² is the variance divided by the square of the mean. Ca² describes the time between two arrivals, and Cs² the work per request. For completely regular events it is 0, and for random arrivals (Poisson) it is 1.

**[Approximation]** The formula is accurate for high load, and rough below that. The simulation shows how good it is. Mean wait, in units of S, with the formula in parentheses:

| Arrivals, work | Ca², Cs² | 50% | 80% | 90% | 95% |
|---|---|---:|---:|---:|---:|
| Regular, all equal | 0, 0 | 0 (0) | 0 (0) | 0 (0) | 0 (0) |
| Random, all equal | 1, 0 | 0.5 (0.5) | 2.0 (2.0) | 4.5 (4.5) | 9.5 (9.5) |
| Random, random | 1, 1 | 1.0 (1.0) | 4.0 (4.0) | 9.1 (9.0) | 18.6 (19.0) |
| Random, a few long ones | 1, 9 | 5.0 (5.0) | 19.8 (20) | 46 (45) | 86 (95) |
| In bursts, random | 9, 1 | 3.4 (5.0) | 19.4 (20) | 45 (45) | 85 (95) |

Look at the first line. With regular arrivals and equal work, a server at 95% has *no* queue. **Load alone does not create waiting. Load and variance do, and they multiply.** So there are two ways to shorten a queue: less load, or less variance. The second one is often cheaper.

## The number of servers

With *c* servers behind one queue, a request only waits if all of them are busy. This is an approximation of the same kind (from Sakasegawa):

> mean wait ≈ **ρ^(√(2(c+1)) − 1) / (c × (1 − ρ))** × (Ca² + Cs²) / 2 × S

You don't need to remember it. Remember the table, simulated with random arrivals and random work. All waits are in units of S:

| Servers | mean wait at 80% | p99 wait at 80% | p99 wait at 95% | highest load with a p99 wait of at most S |
|---:|---:|---:|---:|---:|
| 1 | 4.05 | 22 | 97 | **3%** |
| 2 | 1.78 | 11 | 47 | 17% |
| 4 | 0.75 | 5.1 | 23 | 42% |
| 8 | 0.29 | 2.4 | 11 | **64%** |
| 16 | 0.09 | 1.1 | 5.0 | 79% |
| 64 | 0.00 | 0.14 | 1.3 | **94%** |
| 256 | 0.00 | 0.00 | 0.26 | 98% |

The last column answers the question where queues begin. The curve has no knee, as Module 01 showed. But you can *choose* a limit, such as "99% of the requests wait no longer than the work itself takes". This limit is at 3% for one server, and at 94% for 64.

So "at most 70 to 80%" is a rule of thumb for a machine with 8 to 16 cores. For a single-threaded process, a lock, or a partition with one writer, it is much too optimistic. For a group of 500 workers, it wastes money. **[Common practice]** Most services still stay below 70%, but for another reason: they need reserves for a failure and for growth ([Chapter 2](./02-capacity-planning.md)).

### How many are needed?

You can turn the question around. How many servers do I need so that at most 20% of the requests have to wait at all?

| Work for | Needed | Spare | Utilization |
|---:|---:|---:|---:|
| 1 server | 3 | 2 | 33% |
| 10 | 14 | 4 | 71% |
| 100 | 111 | 11 | 90% |
| 1,000 | 1,034 | 34 | 97% |
| 10,000 | 10,107 | 107 | 99% |

The spare part grows with the **square root** of the work, here about 1.1 × √n. This is called square-root staffing. It explains why large systems can run hotter than small ones with the same quality, and why ten teams with ten small clusters need more machines than one large cluster.

## One queue or many

The table has a condition that is easy to miss: *behind one queue*. Sixteen workers at 80%, with 10 ms of work per request, divided in three ways:

| Arrangement | Mean wait | p99 wait |
|---|---:|---:|
| 1 queue, 16 workers | 0.9 ms | 11 ms |
| 4 queues with 4 workers each | 7.5 ms | 52 ms |
| 16 queues with 1 worker each | 40 ms | 218 ms |

The hardware is the same, and so is the load. Between the first and the last line, there is a factor of more than 40.

```mermaid
flowchart LR
    subgraph shared["One queue"]
      A[requests] --> Q[(queue)] --> W1[worker] & W2[worker] & W3[worker]
    end
    subgraph own["One queue per worker"]
      B[requests] --> Q1[(3 waiting)] --> X1[worker, busy]
      B --> Q2[(empty)] --> X2[worker, idle]
      B --> Q3[(1 waiting)] --> X3[worker, busy]
    end
```

With separate queues, a request can wait at one worker while another one has nothing to do. Every division of capacity has this price: 20 instances of 8 cores are *not* a pool of 160 cores, one connection pool per instance is not a common pool, and neither is one queue per partition. How close the parts come to a pool depends on the one that assigns the work. That is [Chapter 7](./07-load-balancing.md).

## The slow request among the fast ones

The opposite is also true: sometimes it is right to divide. A service answers most requests in 2 ms. One percent are reports, and they need 300 ms.

Calculate first. The mean is 0.99 × 2 + 0.01 × 300 = **4.98 ms**. The reports are 1% of the requests and 3 / 4.98 = **60% of the work**. And Cs² is about 35. In Kingman's formula, the factor for the variance is therefore (1 + 35) / 2 = 18. If all requests were equal, it would be 0.5. With the same load and the same mean, the requests of this service wait **36 times as long**.

Eight workers, p99 of the *fast* requests:

| Arrangement | 50% load | 70% load | p99 of the reports at 70% |
|---|---:|---:|---:|
| One queue for all | 22.9 ms | **132.6 ms** | 430 ms |
| 3 workers for requests, 5 for reports | 4.2 ms | 6.9 ms | 622 ms |
| One queue, but at most 5 reports at a time | 3.0 ms | **5.3 ms** | 608 ms |

In the first line, eight reports arrive at the same time now and then, and then all workers are occupied for 300 ms. The other 99% of the users pay for it. This is **head-of-line blocking**, the same effect as in [HTTP/1.1](../03-networking/08-http1.md).

The third line is the best one. The limit is a [semaphore](../05-go-concurrency/03-bounded-concurrency.md) for the reports, and the other three workers are always available to fast requests. In contrast to the second line, the fast ones can use *all eight* when there are no reports. The reports become slower by 40%. That is the price, and someone has to accept it.

Two rules follow:

- Separate requests by **cost**, not by URL. If you can't see the cost in advance, take what you know: the customer, the length of the period, or the number of rows in the last answer.
- **Reducing the variance is an optimization.** A maximum page size, a limit on batch sizes, or dividing a report into 30 parts improves the p99 of everybody else.

## What the dashboard hides

Back to nine o'clock. In the simulation, eight workers have a load of 60%. For ten seconds, it rises to 130%:

| | CPU | p50 | p99 |
|---|---:|---:|---:|
| **Average of the minute** | **72%** | | **2,907 ms** |
| Second 10 | 61% | 7 ms | 42 ms |
| Second 20, the burst begins | 100% | 145 ms | 291 ms |
| Second 25 | 100% | 1,638 ms | 1,805 ms |
| Second 29, the burst ends | 100% | 2,875 ms | 2,994 ms |
| Second 32 | 100% | 2,084 ms | 2,227 ms |
| Second 40 | 60% | 8 ms | 46 ms |

There never was a second with 72%. The CPU was at 60% or at 100%. During the burst, 30% more work arrived than could be done, for ten seconds, which makes three seconds of work. This is exactly the wait at the end. Afterwards, 40% of the capacity was free to work off the backlog, and that took 3 / 0.4 = 7.5 seconds.

So the first engineer was wrong: it *was* the CPU. The second was wrong as well, because more workers on the same cores don't add capacity. And the third looked for a limit in an average that doesn't describe anything.

**Measure utilization in windows that are shorter than the delay you care about.** If a p99 of 300 ms matters to you, then an average of 60 seconds says nothing. If such windows are too expensive, measure the *queue* directly: its length, the time of the oldest entry, or the time spent waiting. The kernel does this for the CPU with [PSI](../02-operating-systems/11-observing-the-os.md).

## What breaks this design?

- **The arrivals are not independent.** Timers at the full minute, retries, or a push message to all users produce bursts, and Ca² grows far above 1. Add jitter to everything that is periodic.
- **The work depends on the load.** The formulas assume that S is constant. With locks, a full cache or garbage collection, S grows with the load ([Chapter 3](./03-bottleneck-analysis.md)). Then the real curve is steeper.
- **The load is above 100%.** There is no waiting time to calculate, because the queue grows until something stops it. For this case you need limits, not formulas ([Chapter 8](./08-backpressure-and-flow-control.md)).
- **Users wait for answers before they send the next request.** In such a *closed* system, the load decreases by itself when the service is slow. Tests are often closed, the internet is not.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/kneelab      # about 10 seconds, no server needed
```

This is a simulation in virtual time, so the results don't depend on your machine. Change Section 4: let the reports be 0.1% of the requests with 3 seconds each. The share of the work stays the same. Predict what happens to the p99 of the fast requests, and what happens to the p99.9.

## Exercises

1. **Estimation.** A single-threaded process answers 9,000 commands per second. Each takes 80 µs, with random arrivals and equal work. How long is the mean wait? One command in 10,000 takes 40 ms. How does the answer change?
2. **Prediction.** You replace 12 instances with 4 cores by 3 instances with 16 cores. The load balancer chooses at random. What happens to the p99, and why? What happens when one instance fails?
3. **Production.** Take a service that you know. Find the requests that cause the most *work*, not the most requests. Which share of the work do the top 1% have?
4. **Design.** Your service has eight workers and three kinds of requests: 2 ms, 20 ms and 2 s. Which limits do you set? What do you do with a request whose kind you recognize only while it is running?

## Common misconceptions

- **"Below 80%, there is no queue."** For one server, the p99 wait at 50% is already several times the work.
- **"High utilization is bad."** With 64 workers behind one queue, 90% is comfortable.
- **"The p99 is bad, so we need more capacity."** If a few long requests cause it, a limit for them is better and costs nothing.
- **"The CPU was at 72%."** For one minute, on average, nothing was.

## Interview perspective

"Why is the p99 bad at 75% CPU?" is the standard question for this chapter. A weak answer is "because of garbage collection". A strong one asks for the number of cores and for the distribution of the work, says that load and variance multiply, and then proposes a test for each: shorter windows, a histogram of the service time, and the length of the queue. If you can also explain why one shared queue beats sixteen separate ones, you are ahead of most candidates.

## Solution to the prediction

With one queue, a request waits **0.9 ms** on average. With one queue per worker, it waits **40 ms**. The second number follows directly from the formula for one server: at 80%, the wait is 4 × S.

The reports cause **60%** of the work, though they are only 1% of the requests.

## Summary

The waiting time is a product of load, variance and service time, and it falls with the number of servers that share a queue. There is no general limit of 80%: one server is in trouble far earlier, and a large pool much later. Keep capacity together, but separate requests by cost, or limit the expensive ones. Measure in windows that are shorter than the delay you want to explain, or measure the queue itself.

## Further reading

- [Performance Modeling and Design of Computer Systems](https://www.cs.cmu.edu/~harchol/PerformanceModeling/book.html) — Mor Harchol-Balter (type: book). Chapter 14 covers many servers, Chapter 15 square-root staffing.
- [The single server queue in heavy traffic](https://doi.org/10.1017/S0305004100036094) — J. F. C. Kingman, 1961 (type: paper). The origin of the formula, in three pages.
- [The USE Method](https://www.brendangregg.com/usemethod.html) — Brendan Gregg (type: article). See the section on short bursts that averages hide.
