---
title: "The load test said 3 ms, and the customers waited for a second"
sidebar_label: Load testing
description: "A server stands still for one second out of ten, and three common tools don't notice. Why a polite generator hides the worst moments, what wrk, oha, vegeta and k6 report about the same server, and how the choice of test data changes a p99 from 1.7 ms to several seconds."
---

# The load test said 3 ms, and the customers waited for a second

*This story is constructed. The numbers are measured below.*

Before the release, a team tests its service: 10 connections, 20 seconds, over 3,700 requests per second, p99 of 2.7 ms. The report is one line long. In production, the service gets only 500 requests per second, and one customer in ten waits, for up to a whole second.

Both numbers are measured correctly, on the same program. It stands still for one second out of every ten. The load test was there when it happened, 20 times, and wrote it down. Then it calculated a percentile in which it doesn't appear.

:::tip[Predict first]
Ten clients send one request after the other, each as soon as the last answer has arrived. The server needs 2 ms, and stands still for 1 of 10 seconds. How many requests notice this in 20 seconds, and what share is that? How large is the share if 500 customers per second arrive, no matter what the server is doing?
:::

## The generator that waits politely

[Module 01](../01-engineering-foundations/04-littles-law-and-queues.md#open-and-closed-systems) distinguished two kinds of load: *closed* (a fixed number of clients, each of which waits for its answer) and *open* (requests arrive, whatever happens). `loadlab` shows the difference for the server from the story:

| Load | Requests | p50 | **p99** | p99.9 | Max |
|---|---:|---:|---:|---:|---:|
| 10 clients, as fast as they can | 3,762/s | 2.4 ms | **2.7 ms** | 3.4 ms | 1,002 ms |
| 10 clients, 50/s each, measured from sending | 500/s | 2.3 ms | **3.1 ms** | 992 ms | 1,002 ms |
| *The same requests*, measured from the plan | 500/s | 2.7 ms | **913 ms** | 992 ms | 1,002 ms |
| Open, 500/s | 500/s | 2.8 ms | **903 ms** | 1,000 ms | 1,007 ms |

**What happened in the first line?** When the server stops, all ten clients are waiting. In this second, they send ten requests instead of 3,700. Two stops make 20 slow requests out of 75,000, and that's 0.03%. They're all in the maximum, and none of them in the p99.

Customers don't wait for each other. In the same second, 500 of them come. The first one waits for a second, the last one hardly at all. Over the 20 seconds, that's 10% of all requests.

The generator slowed down exactly when things became interesting, and so it *coordinated* itself with the server. That's why this mistake is called **coordinated omission** (the term is Gil Tene's).

**The second and third line are the same requests.** Only the clock starts at a different time. Each client has a plan: one request every 20 ms. If the last answer comes too late, the next request also starts too late. Measured *from sending*, it took 2 ms. Measured *from the moment at which it should have been sent*, it took 700. For the customer, the second number is right:

> latency = end − **planned** start

It's the most important line in every load generator. If you write one yourself, get this one right.

## What the usual tools do

The same server, 20 seconds each. All of them ran on the same computer:

| Tool and settings | Kind | Reported p99 |
|---|---|---:|
| `k6` with `constant-vus`, 10 users | closed | **2.8 ms** ✗ |
| `oha -q 500 -c 10` | closed, with a limit | **3.2 ms** ✗ |
| `oha -q 500 -c 10 --latency-correction` | the same, measured from the plan | 918 ms ✓ |
| `wrk -c 10` | closed, corrected afterwards | 894 ms (✓) |
| `vegeta attack -rate 500` | open | 910 ms ✓ |
| `k6` with `constant-arrival-rate` | open | 912 ms ✓ |

**[Implementation detail]** (`oha` 1.17, `wrk` 4.1, `vegeta` 12.13, `k6` 2.4)

**`oha -q` is the trap.** You state a rate, it's kept on average, and it looks like an open load. But the requests go through 10 connections that wait. Only the additional flag starts the clock at the right time.

**`wrk` is better than its reputation.** It's a closed generator, and most articles say that its percentiles are too good. But at the end, it adds the requests that are probably missing: if one took a second, and the usual distance was 2.6 ms, it invents the values in between. Here, that's close to the truth. It's still a guess, and it assumes that the average distance is the plan.

**`k6` drops requests if it doesn't have enough users.** With `maxVUs: 50`, it couldn't send 904 of 10,000 requests, and said so in the line `dropped_iterations`. In the p99, you see nothing of it. With `maxVUs: 1000` there were still 340, while it was creating them. **If this number isn't 0, the load wasn't the one that you had ordered.**

### Test the tool first

Nobody has to remember this table. It will be different in two years anyway. What you should remember is the method:

```bash
go run ./16-performance/loadlab -serve-stall :18080
```

This server has a *known* p99 of about 900 ms. Point the tool at it, with the settings that you want to use. If it reports 3 ms, you know what its other reports are worth. That takes 20 seconds.

### When closed is right

If the number of callers really is fixed: a worker pool with 16 workers, a nightly job, a service that calls yours through a pool with 50 connections. There, everybody really waits for the answer. A closed load is also useful for finding the *maximum throughput* quickly. Only don't take a latency from such a test.

## What you send

The second part of the lab: a service with a cache for 10,000 products, in front of a database that manages 2,000 queries per second. The load is open and correct. Only the product numbers differ:

| Requested products | Load | From the cache | p50 | **p99** |
|---|---:|---:|---:|---:|
| Always the same one | 4,000/s | 100% | 0.4 ms | **1.7 ms** |
| Like customers (a few popular ones, many rare ones) | 4,000/s | 69% | 0.8 ms | **8.9 ms** |
| Any of a million, all equally often | 4,000/s | 0% | 1,764 ms | **3,524 ms** |

The first line tests the network. The last one tests a service that nobody has. In between is the truth, and you only get there with *data*: a day of product numbers from the logs, played back in the original order. (Without names, addresses and tokens. A log with customer data doesn't belong in a test environment.)

Now double the load, with the realistic products:

| Like customers | From the cache | p50 | p99 |
|---|---:|---:|---:|
| 4,000/s | 69% | 0.8 ms | 8.9 ms |
| 8,000/s, 3 s of load | 56% | 1.4 ms | **2,790 ms** |

From the first test, you would have said "4,000 is no problem at all, 10,000 will work too". The calculation says no: even with a warm cache, 31% of 8,000 are 2,480 queries per second, and the database manages 2,000. **The test with one product couldn't have found this limit at any load.**

What else belongs to realistic data:

- **Sizes.** The customer with 40,000 orders, and not only those with three.
- **The mix.** 80% reading, 15% searching, 5% writing. Writes cost locks and logs that no reading test shows.
- **Full tables.** With 1,000 rows, every plan is fast ([Module 08](../08-databases/04-the-planner.md)).
- **Customers.** With one test account, everybody fights for the same row, or nobody does.

## When you start to count

| Like customers, 4,000/s | From the cache | p50 | p99 |
|---|---:|---:|---:|
| The first 2 seconds | 52% | 1.4 ms | **210 ms** |
| After that | 69% | 0.8 ms | 8.9 ms |

An empty cache, new connections, a database that has to read from the disk. Decide which question you have:

- *How does it behave in normal operation?* Then warm it up, throw away the first minutes, and write down that you did.
- *How does it behave after a deployment?* Then this is exactly your measurement. 210 ms would be the answer that matters.

It's a mistake to mix the two in one number.

## The course of a test

**Steps instead of one number.** Four or five load levels, each held for a few minutes: 25%, 50%, 75%, 100% and 150% of the expected peak. That gives a curve. A single number doesn't tell you whether you're standing at the edge ([Module 10](../10-scalability/02-capacity-planning.md#what-can-one-instance-do)).

**Long enough for the percentile.** A p99 needs 1,000 requests per window, and a p99.9 needs 10,000 ([Module 15](../15-observability/04-histograms.md#how-many-requests-does-a-p99-need)). And long enough for things that rarely happen: this server stops every 10 seconds, so a test of 3 seconds may find nothing. Garbage collections, checkpoints of the database and expiring cache entries have their own rhythm. One of the tests should run for hours.

**Is the generator the bottleneck?** Check in this order:

1. Did it send what you ordered? (Rate achieved, dropped requests.)
2. Its own CPU: below 50%.
3. Its limits: file descriptors, ports, and its own connection pool.
4. The counter-test: the same load against an empty handler. If the p99 there is 20 ms, then that's your measuring error.

Generator and server on the same computer take each other's CPU away. In the labs of this module they're in separate processes, but on one computer. That's enough for comparisons between two variants, and not for "our service can do 4,000 per second".

## Write it down before you start

```text
Question:    Does the service hold 2,000 requests/s with a p99 below
             100 ms, with one instance missing?
Load:        open, from the log of Tuesday 18:00–19:00, at 1.5 times
             the speed. 80% read, 5% write
State:       copy of the database, 400 GB. Caches warm: the first
             5 minutes don't count
Steps:       500, 1000, 1500, 2000, 3000/s, 5 minutes each.
             At 2,000/s, stop one instance
Counts:      p50, p99, errors, at the client, from the planned start.
             CPU, pool and locks at the server
Stops if:    errors above 5%, or the payment provider's test account complains
Yes means:   the release may go out.
No means:    we limit it to 1,500/s and look for the reason
```

The last two lines are the most useful ones. If neither answer changes anything, you can save yourself the test.

## What breaks this design?

- **The test hits somebody else.** Real mails, real payments, the shared database. Before the first request, list everything that the service calls, and replace it or get permission.
- **The replaced service is too good.** A stub that answers in 0 ms hides timeouts, pools and retries. Give it the latency distribution of the original, with its tail ([Chapter 3](./03-tail-latency.md)).
- **No retries in the test.** Real clients repeat their requests. Under overload, that doubles the load ([Module 10](../10-scalability/11-metastable-failures.md)).
- **It scales up during the test.** Then you've measured the autoscaler. That's a legitimate question too, but a different one.
- **An environment with a tenth of the size.** A tenth of the machines doesn't have a tenth of the problems. Locks and hot rows don't become smaller along with it.

## Experiment

```bash
cd projects/labs
go run ./16-performance/loadlab    # 45 seconds, no server needed
# the server for your tool. Stop it with Ctrl+C:
go run ./16-performance/loadlab -serve-stall :18080
```

1. Point your favorite tool at the server with the stops. What does it report? If it's wrong, find the setting that corrects it.
2. Shorten the stop to 50 ms, but once per second. Predict the p99 of an open load and of ten polite clients.
3. In the second part, let the first two seconds be sent at half the load. What happens to the p99 of the cold start?
4. Increase the cache to 100,000 products. By how much does the load rise that the service can handle? Calculate first.

## Exercises

1. **Calculation.** A service needs 5 ms and stands still for 200 ms once per minute. 20 clients in a loop, for 10 minutes. What share of the requests is affected? And of the customers, with 300 requests per second?
2. **Code review.** `for range ticker.C { start := time.Now(); client.Get(url); record(time.Since(start)) }`, with a ticker of 10 ms. Is this load open or closed? What does it do if an answer takes one second? (Look up what a `time.Ticker` does with ticks that nobody collects.)
3. **Design.** Write the plan from above for one of your services. Which line takes the longest?
4. **Debugging.** At 3,000 requests per second, the test reports a p99 of 400 ms. The server's CPU is at 30%, its own histogram says 12 ms. Name four places where the rest can be.

## Common misconceptions

- **"p99 of 3 ms means that 99% of the customers wait less than 3 ms."** Only if the generator arrives like customers do.
- **"I've limited the rate, so the load is open."** What counts is whether a slow answer delays the next request.
- **"More virtual users are more realistic."** 1,000 users who wait are still a closed system.
- **"The test passed."** With one product, with a warm cache, and for 20 seconds.

## Interview perspective

"How would you load-test this?" Most answers name a tool. A good one begins with the question that the test should answer, and then with four decisions: open load, realistic data, the state of the caches, and steps up to beyond the limit. If you add that you first check the generator with a server whose latency you know, nobody asks whether you've done this before. Coordinated omission is a well-known follow-up question. Explain it with the ten waiting clients.

## Solution to the prediction

There are two stops in 20 seconds, and each one catches ten waiting clients: 20 requests of about 75,000, or **0.03%**. They're far above the 99th percentile, and so you don't see them there.

With 500 customers per second, it's 2 × 500 of 10,000: **10%**. The p99 is therefore *inside* the stop, at about 900 ms.

## Summary

A generator that waits for answers sends the least exactly when the server is at its worst. So start requests according to a plan, and measure from the planned time. Several common tools don't do that by default, so check them with a server that has a known fault. Realistic data decides more than the tool does: a cache makes a test with one product worthless. Separate the cold start from normal operation, test in steps, watch the generator, and write down beforehand what will happen with a yes and what with a no.

## Further reading

- [How NOT to Measure Latency](https://www.youtube.com/watch?v=lJ8ydIuPFeU) — Gil Tene (type: talk). The origin of the term, with many real, wrong measurements.
- [Open Versus Closed: A Cautionary Tale](https://www.usenix.org/conference/nsdi-06/open-versus-closed-cautionary-tale) — Bianca Schroeder, Adam Wierman and Mor Harchol-Balter (type: paper). By how much the two kinds of load differ, and how many tools don't say which one they use.
- [Open and closed models](https://grafana.com/docs/k6/latest/using-k6/scenarios/concepts/open-vs-closed/) — k6 (type: documentation). Short, and applicable to every tool.
