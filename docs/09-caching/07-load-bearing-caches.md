---
title: "Once the cache is lost, the system may never recover by itself"
sidebar_label: Load-bearing caches
description: "Load-bearing caches and cold starts: why a database behind an empty cache can stay overloaded forever, five designs compared in a simulation, and how to restart, warm up and test."
---

# Once the cache is lost, the system may never recover by itself

At 14:02, someone restarts Redis to apply a security update. It takes 8 seconds. At 14:03, Redis is healthy and empty. At 14:40, the service is still down. The database is at 100% CPU, almost all requests time out, and the cache is *still empty*. Nothing is broken any more. The cause has been gone for 37 minutes, and the outage continues.

:::tip[Predict first]
A service gets 5,000 requests per second. The database can do 1,000 queries per second, and with a warm cache it gets about 15. The cache is emptied. Callers wait for one second, then give up, their query is cancelled, and they try once more. What is the hit ratio one minute later? Then guess: does it help more to share queries for the same key, or to allow at most 50 queries at the same time?
:::

## When a cache carries the building

There are two kinds of caches:

- An **optional** cache makes things faster. Without it, the service is slower and works.
- A **load-bearing** cache carries weight. Without it, the database gets more than it can do.

The first turns into the second without any decision. Traffic grows for two years, the database stays at 20%, and everybody is pleased. No one has noticed that the database could not carry the traffic alone since last spring. The test is one line:

> requests per second × 1 (every request a miss) > capacity of the database?

If yes, then the cache is part of your capacity, and you have to treat it like the database: with redundancy, a plan for restarts, and tests.

## Why it does not recover

An empty cache should fill by itself. Each miss loads a value, and the next request for this key is a hit. In the simulation, that does not happen:

| Second after the loss | 0 | 1 | 5 | 10 | 25 | 55 |
|---|---:|---:|---:|---:|---:|---:|
| Hit ratio | 2% | 7% | 5% | 4% | 4% | 4% |
| Queries completed per second | 30 | **0** | 0 | 0 | 0 | 0 |
| Requests answered, of 5,000/s | 141 | 686 | 432 | 385 | 406 | 402 |

Look at the second line. The database works at full capacity and completes **nothing**. Here is why:

```mermaid
flowchart LR
    A[Cache is empty] --> B[Nearly every request<br/>becomes a query]
    B --> C[Thousands of queries<br/>share the database]
    C --> D[Each one takes longer<br/>than the timeout]
    D --> E[Callers give up, the work<br/>is thrown away]
    E --> F[Nothing is stored<br/>in the cache]
    F --> A
```

About 5,000 queries run at the same time. The database can do 1,000 per second, so each of them would need about 5 seconds. After one second, the caller gives up. All the work done for this query is lost, and a new one takes its place.

This is called a **metastable failure**. The system has two stable states: warm and good, or cold and bad. A short push moves it from the first to the second, and then *its own behaviour* keeps it there. Removing the cause does not help. The [paper that named it](https://sigops.org/s/conferences/hotos/2021/papers/hotos21-s11-bronson.pdf) uses exactly this example: a cache with a hit ratio of 90%, and a loss that multiplies the queries by ten.

### Where the edge is

The same design at other request rates, one minute after the loss:

| Requests per second | Hit ratio | Answered |
|---:|---:|---:|
| 800 | 75% | 100% |
| 1,100 | 79% | 100% |
| 1,500 | 86% | 100% |
| **2,500** | **17%** | **29%** |
| 5,000 | 4% | 8% |

Up to 1,500 requests per second, the service recovers by itself. At 2,500 it does not. The capacity is 1,000 queries, but popular keys return quickly, and that gives some additional room. **[Approximation]** The exact edge belongs to this model. That there is one belongs to every system of this kind.

So this service has two limits: with a warm cache it can serve far more than 5,000 requests per second. If it must survive the loss of the cache, the limit is somewhere between 1,500 and 2,500. The paper calls this lower limit the **hidden capacity**. Between the two, everything looks fine, and any restart can be the end. Your load test measured the higher one.

## Five designs

Same load, same loss. The table shows the answered requests per second, of 5,000:

| Design | 0 s | 1 s | 5 s | 10 s | 25 s | 55 s |
|---|---:|---:|---:|---:|---:|---:|
| A: every miss is a query, cancelled after 1 s | 141 | 686 | 432 | 385 | 406 | **402** |
| B: one query per key, which always finishes | 1,111 | 1,314 | 2,251 | 2,838 | 4,154 | 5,000 |
| C: at most 50 queries at once, others are refused | 2,618 | 3,221 | 4,074 | 4,560 | 4,995 | 5,001 |
| D: B and C together | 2,676 | 3,280 | 4,085 | 4,557 | 5,000 | 5,003 |
| E: like A, but traffic returns in steps of 10% | 500 | 498 | 1,001 | 2,001 | 4,488 | 4,999 |

**B: finish what you have started.** A query that nobody waits for any more is still useful, because it fills the cache. With a [context of its own](../05-go-concurrency/02-cancellation-in-practice.md) (`context.WithoutCancel`, plus its own time limit), its work is not lost. The loop is broken. It is slow at first, because thousands of *different* keys are loaded at the same time.

**C: limit the queries.** **[Common practice]** With 50 at a time, each needs 50 ms, and nearly all of the 1,000 per second are useful. Everyone else gets an error *immediately*. This is the simplest measure, and here the most effective. After one second, nearly two thirds of the requests are answered, because the most popular keys return first. The limit belongs in front of the database, in each instance: a [semaphore](../05-go-concurrency/03-bounded-concurrency.md), or a [connection pool](../08-databases/10-connection-pooling.md) with a short waiting time.

It sounds wrong to refuse requests during an outage. But design A refuses them too. It only takes a second longer to do so, and wastes the database in the process.

**D** adds little in this test. With real, expensive popular keys it adds more.

**E: come back slowly.** If you are already in the bad state, this is the way out: let in only as much traffic as the database can take, and raise the share while the hit ratio grows. You need a switch for this *before* you need it. A percentage at the load balancer is enough.

One more design is not in the table: **answer with old data.** If a second copy of the values exists, even an hour old, most users notice nothing. That can be a longer second TTL ([Chapter 6](./06-stampedes-and-hot-keys.md)), a CDN with `stale-if-error`, or a small copy on the disk of each instance.

## Losing only a part

A cluster does not lose everything at once, but one shard out of eight. Then 12.5% of the keys miss. With a hit ratio of 99%, the queries go from 1% to 13.4%, thirteen times more. This too can be too much.

It is tempting to give the keys of the lost server to the remaining ones. Facebook decided [against it](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala). If the server died *because* of a hot key, that key moves to the next server and kills it as well. Their answer is **Gutter**: a pool of spare servers, about 1% of the total, which are normally idle. If a cache server does not answer, the clients ask Gutter. Entries there live only for a short time, so nobody has to invalidate them. When a server fails completely, the hit ratio of the pool generally exceeds 35% in under 4 minutes.

A replica for each shard ([Chapter 8](./08-redis-and-memcached.md)) does the same with fewer ideas and more hardware.

## Warming up

If you know that a cache will be empty (new region, new version, new key format), fill it beforehand:

- **Copy the traffic.** Send a share of the real requests to the new cache as well, and discard the results. This warms exactly the right keys.
- **Ask the old cache.** On a miss in the new one, look into the old one before you ask the database. Facebook calls this *Cold Cluster Warmup*, and brings a cluster to full capacity in hours instead of days. Old values can be copied after they have been deleted, so the [race of Chapter 4](./04-invalidation.md) needs attention.
- **Replay a list.** Record the most popular keys each hour and load them at the start, with a limit on the rate.
- **Change the key format in steps.** A deployment that changes `v7:` to `v8:` in all keys empties the cache just like a restart. During the change, read `v8` first and then `v7`, and delete **both** keys after every write. The old instances delete only `v7`, so first release a version that deletes both, and then the one that uses `v8`. Rolling out over several hours also works, and needs no second key.

The last one is the most common reason for a cold cache, and it looks like a harmless one-line change in the review.

## Test it before it happens

You know that a cache is optional only if you have switched it off. In a quiet hour, with a prepared way back:

1. Take the cache away for 1% of the requests, then 5%, then 20%. Watch the queries on the database.
2. Calculate the load at 100%. If it is too high, you now have a number, and no outage.
3. Test the emergency measures as well: the limit, the switch for the traffic, the old data.

In the metrics, one line matters more than the hit ratio:

> misses per second if the cache were empty ÷ capacity of the database

Above 1, the cache is load-bearing. Put this number on the dashboard with its trend. It is the one that would have predicted 14:02 two years in advance.

## What breaks this design?

- **The limit is per instance and the number of instances grows.** 50 queries each in 10 instances are 500 at the database. With autoscaling, the total grows exactly when it should not.
- **Retries.** Every layer that tries again [multiplies the load](../06-go-production/10-client-resilience.md). During a cold start, that is the wrong moment.
- **Priorities are missing.** The background job that fills reports competes with the login. Refuse the unimportant first.
- **The health check asks the cache or the database.** All instances then become "unhealthy" together, are restarted, and lose their local caches too.

## Experiment

```bash
cd projects/labs
go run ./09-caching/coldlab      # 2 seconds, no server needed
```

This is a **model**, not a measurement. The database completes 1,000 units of work per second and divides them equally among all running queries. Real databases usually get *worse* under overload, because of locks, memory and disk, so expect a lower edge. The model has 50,000 keys with a skew of Zipf 0.9.

## Exercises

1. **Estimation.** Your service: 12,000 requests per second, hit ratio 98.5%, database capacity 900 queries per second. Is the cache load-bearing? How long does it take at least to load the 200,000 keys that make up 90% of the traffic?
2. **Prediction.** Change the timeout in `coldlab` from 1 to 6 seconds. Does design A recover? What does that say about the advice "raise the timeout" in an incident?
3. **Implementation.** Add design F: serve values that are up to an hour old after the loss, for 80% of the keys. Which curve changes?
4. **Production.** Write the runbook for the opening incident: who does what in the first ten minutes, in which order, and what is the sign that you may open the traffic again?

## Common misconceptions

- **"The cache will warm up by itself."** Only below the hidden capacity.
- **"We have a cluster, so the cache cannot fail."** A wrong key format, a `FLUSHALL` or a bad deployment empties every node at once.
- **"More timeouts protect the database."** Cancelling work that is nearly done is what keeps the system down. Limit the *start* of the work.
- **"Refusing requests makes the outage worse."** Here it ends it.

## Interview perspective

"What happens if Redis goes down?" is almost certain to be asked when your design has a cache. The weak answer is "we go to the database". The strong answer starts with the division: requests per second by database capacity. If the result is above 1, explain the loop that prevents recovery, and then three measures in order: limit the queries, finish what was started, serve old data. Mention how you come back.

## Solution to the prediction

One minute later, the hit ratio is **4%**, and 8% of the requests are answered. The system does not recover.

**The limit helps more.** With at most 50 queries, 3,221 of 5,000 requests per second are answered after one second. With shared queries it is 1,314. Both recover completely within a minute.

## Summary

A cache that takes more load than the database could carry is part of your capacity. If it is lost, the database can be pushed into a state in which every query takes longer than its timeout, nothing is stored, and the outage outlives its cause. Limit the number of queries, let started ones finish, keep old values as a reserve, and have a way to bring traffic back slowly. Calculate how much of your load the database could carry alone, and watch this number while the traffic grows.

## Further reading

- [Metastable Failures in Distributed Systems](https://sigops.org/s/conferences/hotos/2021/papers/hotos21-s11-bronson.pdf) — Bronson et al., HotOS 2021 (type: paper). Seven pages. Section 2.2 is this chapter's incident, and Section 4 explains hidden capacity.
- [Scaling Memcache at Facebook](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala) — Nishtala et al., NSDI 2013 (type: paper). Section 3.3 on Gutter, Section 4.3 on cold clusters.
- [Caching challenges and strategies](https://aws.amazon.com/builders-library/caching-challenges-and-strategies/) — Amazon Builders' Library (type: article). How a team learned that its cache had become load-bearing.
