---
title: "Every server is fast 99% of the time, and half of the users wait"
sidebar_label: Tail latency
description: "Why a page that asks 20 servers is slow, although each server is fast, and what shortens the tail: a second request, two requests that know of each other, shorter queues, and answers with a missing part. Simulated at five loads, including the setting that brings down everything at 60%."
---

# Every server is fast 99% of the time, and half of the users wait

*This story is constructed. The numbers are measured below, in a simulation.*

A search page asks 20 servers, each of which has a part of the index. One answer in a hundred takes 60 ms, and all the others about 4 ms. The team looks at the p99 of a server and finds it acceptable. The p50 of the *page* is 50 ms.

Then somebody reads about hedged requests: if an answer doesn't arrive within 18 ms, ask a second server. In the test, the p99 falls from 116 to 69 ms, for 11% more requests. They deploy it on Tuesday. On Friday evening the load rises from 40 to 60%, and soon half of the pages take longer than 9 seconds.

:::tip[Predict first]
1% of the parts take 60 ms. What share of the pages, with 20 parts each, contains at least one of them? Second question: the servers are 40% busy, and hedging adds 11% more requests. What does it add at 60%?
:::

## The slowest of many

A page is finished when its last part is. If each part is fast with a probability of 99%, then all 20 are fast with a probability of 0.99²⁰ = 82%. 18% of the pages wait for at least one slow part. [Module 01](../01-engineering-foundations/05-latency-is-a-distribution.md#the-tail-at-scale) derived this formula. `taillab` adds what it leaves out: queues. A slow part also delays everything that waits behind it.

100 servers, 40% load:

| Parts per page | p50 | p99 |
|---:|---:|---:|
| 1 | 4.6 ms | 64 ms |
| 5 | 12 ms | 90 ms |
| 20 | **50 ms** | 114 ms |
| 50 | 63 ms | 133 ms |
| 100 | 71 ms | 154 ms |

According to the formula, the median page with 20 parts should contain no slow part. But a slow part of 60 ms blocks its server for as long as 15 normal ones take, and everybody in that queue is slow too. So the rare event isn't as rare as it looks. **[Approximation]** The formula with 0.99ⁿ is a lower limit. With queues, it's worse.

This also tells you the first thing to do, before any trick: **find out why 1% are slow.** If it's a cold cache, a compaction or a lock, repairing it helps every page and costs nothing at run time. What follows is for the rest that you can't remove.

## Eight strategies, five loads

A page with 20 parts. p99 in ms, by how busy the servers would be without any extra work:

| | 20% | 40% | 60% | 75% | 85% |
|---|---:|---:|---:|---:|---:|
| Nothing | 82 | 116 | 159 | 237 | 394 |
| **Hedge** after 18 ms | 56 | 69 | **16,937** | **33,745** | **41,097** |
| … and withdraw the loser | 48 | 60 | 65 | 73 | 89 |
| … and at most 5% extra | 48 | 86 | 124 | 185 | 260 |
| **Tied**: two at once, only one begins | 63 | 65 | 68 | 72 | 79 |
| **The shorter of two queues** | 64 | 68 | 74 | 99 | 116 |
| … and hedge, at most 5% | **32** | **52** | 74 | 88 | 119 |
| **19 of 20 parts** are enough | 63 | 76 | 115 | 172 | 280 |

And the share of extra requests:

| | 20% | 40% | 60% | 75% | 85% |
|---|---:|---:|---:|---:|---:|
| Hedge after 18 ms | 4% | 11% | **99%** | 100% | 100% |
| … and withdraw the loser | 4% | 8% | 17% | 33% | 58% |
| … and at most 5% extra | 4% | 5% | 5% | 5% | 5% |

### Why hedging fell over

18 ms was the p95 of one part, measured at 40% load. That's the usual advice, and [Module 06](../06-go-production/10-client-resilience.md) confirmed it: "hedge at a high percentile of your own latency". There, the called service was only about a quarter busy, so its latency hardly depended on the load.

Here it does. At 60%, more parts wait longer than 18 ms. So there are more second requests, so the queues become longer, so even more parts take over 18 ms. After a short time, *every* part is sent twice. Two times 60% is 120%, and no server can do that. The state also holds itself up: as long as everything is sent twice, the queues only become shorter below 50%. [Module 10](../10-scalability/11-metastable-failures.md) called this metastable.

**A fixed delay is a percentile only at the load at which you measured it.** Three things repair it, and you want at least two of them:

1. **Withdraw the loser.** When an answer has arrived, the other copy is removed from its queue. Then it only costs something if it has already begun. In Go: cancel the `context`, and the server has to check it *before* it starts to work, not only during it.
2. **A budget.** At most 5% extra, counted over the last seconds. If the budget is used up, there's no second request. The worst case is then 5% more load, and that can be calculated.
3. **A delay that's measured** continuously, instead of a constant in a configuration file.

The table shows the price of the budget: from 60% on, it protects the system, and it shortens the tail much less. That's a good exchange. A protection that helps a little on a bad day is better than an optimization that turns the bad day into an outage.

### Tied requests

The idea is from Google's paper *The Tail at Scale*. Two servers get the same request at once, and each knows of the other. Whoever *begins* first tells the other one to throw its copy away. Most of the time, one of two queues is short, and the work is done only once.

In the simulation this is the most even row, 63 to 79 ms. The price isn't visible in the table: every request is sent twice, servers must be able to talk to each other, and in the first half millisecond both may begin. The simulation gives sending and withdrawing no CPU time. For parts of 4 ms, that's reasonable. For parts of 50 µs, the messages would cost more than the work.

### Don't make the queue in the first place

"The shorter of two queues" sends no extra request at all. For each part it looks at two random servers and takes the one with less to do. It's *the* cheapest improvement here: at 75% load, p99 falls from 237 to 99 ms. [Module 10](../10-scalability/07-load-balancing.md) explained why two are enough.

So the order is: distribute well first, and hedge afterwards, with a budget. At 20 and 40% load, the combination has the best values in the table.

### Leave something out

A search page with 19 of 20 parts is nearly as good, and nobody notices. "Good enough" is a decision about the product, and not one about the technology. You'll have to ask somebody. It works for search results, recommendations and advertisements. It doesn't work for an account balance.

In the table it helps less than you might think, because at high load more than one part is late.

## Which percentile does the part need?

Often you know the target of the page and look for the target of a server. For a page with *n* parts that must be fast with probability *P*:

> part = P^(1/n)

99% of the pages, 20 parts: 0.99^(1/20) = 99.95%. So **the p99 of the page is about the p99.95 of a server.** If its team shows you a p99, that's the wrong number. And from [Module 15](../15-observability/04-histograms.md#how-many-requests-does-a-p99-need): for a stable p99.95, you need 20,000 requests per window.

In the other direction: a user who opens 40 pages in a session, with 99% of them fast, has a session without a slow page with a probability of 0.99⁴⁰ = 67%. A third of the *users* meet the p99 every time they come. It's not a rare case.

## Give up in time

A page that takes longer than its user waits is work for nobody. There should be a deadline for the whole page, and each part gets what's left of it ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md)). If 200 ms are the limit and 180 are gone, a part that usually takes 30 ms needn't be asked any more.

This belongs in a chapter on performance because of the queue. At high load, those who've given up fill the queue for those who are still waiting. [Module 10](../10-scalability/10-admission-control.md) measured it.

## What breaks this design?

- **Hedging something that changes data.** Two copies of a payment are two payments, unless there's an idempotency key ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)).
- **Both copies go to the same slow thing.** Two servers that ask the same database don't help against a slow database. They ask it twice.
- **All servers are slow at once.** Hedging helps against *one* slow server, not against overload. If all are slow, a second request makes it worse.
- **The canceled request goes on.** `ctx` is canceled, but the handler doesn't look, or the database continues the query. In your metrics, everything looks saved. Check it on the server side.
- **Averages over servers hide the slow one.** One of 100 servers with a broken disk is in 18% of the pages with 20 parts. Look at the slowest server, not at the average.

## Experiment

```bash
cd projects/labs
go run ./16-performance/taillab      # 10 seconds, no server needed. All in virtual time
```

1. Set the delay to 60 ms. Before you run it: at which load does it tip over now?
2. Make 0.1% of the parts slow, but 600 ms long. The average hardly changes. Which strategy suffers most?
3. Add a slow server: number 7 needs ten times as long for everything. Compare "nothing" with "the shorter of two queues". Why is that strategy so good here?
4. Let tied requests cost something: 0.2 ms of work for each withdrawn copy. When do they stop paying off?

## Exercises

1. **Calculation.** An API calls 6 services in parallel and promises a p99 of 200 ms. Which percentile must each service keep to? And if it calls them one after the other?
2. **Design.** You're allowed to add at most 3% load for hedging. Write down how the budget is counted, across how many instances, and what happens after a restart when no numbers exist yet.
3. **Debugging.** Since you introduced hedging, the p99 has been better, and the CPU of the called service has risen by 35%, although the metric "hedged requests" says 4%. Give two explanations.
4. **Reasoning.** Why does the row "hedge and withdraw the loser" still have 58% extra requests at 85% load, and doesn't collapse?

## Common misconceptions

- **"1% slow is a problem for 1% of the users."** With 20 parts, it's one for 18% of the pages, and with queues for more.
- **"Hedging costs 5%."** At the load at which it was measured.
- **"A canceled request costs nothing."** Only if it hadn't begun, and if somebody looks at the cancellation.
- **"More servers shorten the tail."** They shorten the queues. The 60 ms stay, and with more parts per page the tail even grows.

## Interview perspective

"Your service calls 50 others, and p99 is bad. What do you do?" Start with the calculation, because it shows that nobody has to be at fault: 0.99⁵⁰ = 61% of the requests are without a slow part. Then the order: remove the cause, balance the load better, reduce the number of calls, then hedge. If you mention hedging, say at once what limits it. The follow-up is almost always: "And under overload?" Whoever can explain the row with 16,937 ms has answered it.

## Solution to the prediction

18% of the pages by calculation (1 − 0.99²⁰), and more in reality, because others wait behind a slow part.

At 60% load, hedging adds 99%. Not because it's 60 instead of 40, but because the queue makes more parts slower than the fixed delay, and each second request makes the queue longer.

## Summary

A request that needs many answers is as slow as the slowest one, and queues make it worse than the formula says. The best remedies are to remove the cause and to distribute well. The shorter of two queues costs almost nothing and more than halves the tail at high load. A second request helps against single slow servers, but only with a budget and with real cancellation. Without them, it turns a busy evening into an outage. And if one part may be missing, that's the cheapest solution, but it's a question to the product.

## Further reading

- [The Tail at Scale](https://research.google/pubs/the-tail-at-scale/) — Jeffrey Dean and Luiz André Barroso, Google (type: paper). Eight pages from which the terms of this chapter come. Read the part on tied requests closely.
- [Achieving Rapid Response Times in Large Online Services](https://research.google/pubs/achieving-rapid-response-times-in-large-online-services/) — Jeffrey Dean (type: talk). The same ideas with more examples from practice.
- [gRPC: Request Hedging](https://grpc.io/docs/guides/request-hedging/) — gRPC (type: documentation). How a real implementation limits hedging: look for `retryThrottling`.
