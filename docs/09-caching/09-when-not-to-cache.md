---
title: "The best cache is sometimes an index"
sidebar_label: When not to cache
description: "When a cache makes a system worse: the break-even hit ratio, keys that are requested too rarely, a cache that hides a slow query, and the alternatives and questions to go through first."
---

# The best cache is sometimes an index

A search page takes 900 ms. The team puts a cache in front of it, and the average falls to 200 ms. Everyone is happy. In the following months, they fix two bugs with old results, one with results of the wrong customer, and one outage after a deployment. A new colleague finally runs `EXPLAIN` on the query. An index is missing. With the index, it takes 4 ms, and the cache can go.

The cache did not solve the problem. It hid it, and the hidden problem kept growing.

:::tip[Predict first]
A cache lookup takes 0.1 ms, and the database query 0.2 ms. From which hit ratio on is a cache faster on average? Then: a key has a TTL of 60 seconds and is requested once every five minutes. What is its hit ratio? And if you give this cache more memory?
:::

## The break-even point

With cache-aside, each request pays for the cache lookup, and each miss pays for the database as well:

> mean = cache + (1 − hit ratio) × database

This is less than *database* alone only if

> **hit ratio > cache time ÷ database time**

| Cache | Database | Needed hit ratio |
|---:|---:|---:|
| 0.1 ms | 20 ms | 0.5% |
| 0.1 ms | 1 ms | 10% |
| 0.1 ms | 0.2 ms | **50%** |
| 0.5 ms (other zone) | 0.3 ms | **never** |

For expensive queries, nearly any hit ratio is worth it. For a lookup by primary key, it hardly ever is. In [Chapter 3](./03-caching-strategies.md), reads through Redis took one and a half times as long as without it, at a hit ratio of 84%. The formula had predicted that.

This is only about latency. The cache may still be right if the *database* has too much to do. Then you accept slower reads and get fewer queries. Say which of the two you want, because you measure different things.

## Keys that nobody asks for twice

A hit needs a second request within the TTL. If requests arrive at random, the expected hit ratio of a key is

> *r* × TTL ÷ (1 + *r* × TTL), with *r* = requests per second for this key

| Requests for this key | Hit ratio at a TTL of 60 s |
|---|---:|
| 100 per second | 100.0% |
| 1 per second | 98.4% |
| 1 per 10 seconds | 85.7% |
| 1 per minute | 50.0% |
| **1 per 5 minutes** | **16.7%** |
| 1 per hour | 1.6% |

**[Approximation]** The formula assumes that requests arrive independently of each other, that a hit does not extend the TTL, and that nothing is evicted. It is worth remembering, because it needs only two numbers that you know. More memory does not appear in it. **If the keys are requested too rarely, a larger cache does not help. Only a longer TTL does.**

In total, that looks like this for 1,000 requests per second with a skew of Zipf 0.9 and *unlimited* memory:

| Different keys | TTL 1 s | 60 s | 10 min | 1 h |
|---:|---:|---:|---:|---:|
| 1,000 | 67.2% | 98.4% | 99.8% | 100% |
| 100,000 | 27.7% | 66.7% | 89.2% | 97.5% |
| 5,000,000 | 14.2% | 36.8% | 54.7% | 71.2% |

A profile page for five million users, 1,000 requests per second, and "at most one minute old": 37%. No configuration of the cache changes that. The requirement and the traffic do not go together.

## Eight situations in which you should not cache

1. **The query can be made fast.** First [`EXPLAIN`](../08-databases/04-the-planner.md), then the index, and then a cache, if you still need it.
2. **The lookup is already cheap.** Primary key, row in memory: a cache costs latency.
3. **The data must be correct at the moment of the decision.** Account balance, stock at checkout, permissions after a revocation. You may *show* an old value. You may not *decide* with it.
4. **Many writes, few reads.** Every write makes a copy worthless that nobody has read.
5. **The keys are nearly unique.** Search with free text, filters in any combination, coordinates.
6. **Nobody can say how old the value may be.** Then nobody can choose the TTL, and the first complaint will choose it for you.
7. **The data is personal and the key is complicated.** An error in the key is a data leak, and not an old value.
8. **To survive a peak that you cannot serve otherwise.** That is allowed, but it is now a [load-bearing cache](./07-load-bearing-caches.md), with everything that this requires.

## What a cache hides

**The real cost of the query.** It grows with the data, from 20 to 200 and to 2,000 ms. The average hardly shows it, since 99% are hits. The day on which the cache is empty shows it.

**The real capacity.** The service "can do 20,000 requests per second". Without the cache it can do 600. Capacity plans, load tests and autoscaling must know both numbers.

**Errors.** With an old value from the cache, everything looks fine while writes have been failing for an hour.

**Dependencies.** Which code changes this value? With a cache, everyone who writes to the table has to know. New colleagues do not.

And bugs become hard to reproduce. "Sometimes, for some users, for a few minutes" is what every cache problem sounds like.

## What to try first

| Problem | Before you cache |
|---|---|
| A query is slow | An index, a better query, less data in the answer |
| Many small queries per page | One query with a join or `ANY($1)`, which removes the [N+1 problem](../08-databases/01-executing-a-query.md) |
| An expensive aggregation | Store the result: a summary table, a materialized view, a counter column |
| Too many reads on one database | [Read replicas](../08-databases/09-replication-and-failover.md). They are copies too, but the database maintains them |
| The same value many times *within one request* | A map that lives as long as the request |
| An answer that is the same for everyone | HTTP caching at the CDN, with nothing new to operate |

A **summary table** deserves special attention. It is also a copy, but it is updated in the same transaction as the original. It is never evicted, survives a restart, can be queried, and is correct. For "number of orders per customer", it is better than any cache.

The **map for one request** is the most underrated cache. It ends with the request. So there is no TTL, no invalidation, and no other user who could see it.

## Before you add one: ten questions

Answer them in the design document. If you cannot answer one, that is your next task.

1. What exactly is slow or overloaded, and what did you measure?
2. Which hit ratio do you expect, from which numbers? What is the break-even?
3. How old may the value be? Who decided that?
4. Which events change it, and who deletes the key each time?
5. What if this deletion fails?
6. What is in the key? User, tenant, language, version?
7. How large does it get, and what is evicted?
8. What happens when a popular key expires?
9. Can the database carry the load when the cache is empty?
10. How do you see that a value is wrong, and how do you delete one key by hand?

## And removing one

Caches are rarely removed, because nobody knows what they carry. You can find out:

1. Measure the misses and the time of the query behind it. Perhaps the reason disappeared with an upgrade two years ago.
2. Bypass the cache for 1%, 10%, 50% of the requests, and watch the load on the database and the latency.
3. If both stay within limits, remove it, together with the code for invalidation. That is where most of the complexity was.

## What breaks this design?

"No cache" is a design too, and it can fail:

- **Growth.** What is enough today may not be next year. Watch the load on the database, and decide again at 50%.
- **A sudden favourite.** Without any cache, a single popular object can overload the database. Single-flight and a local cache of one second are cheap insurance for public pages.

## Experiment

```bash
cd projects/labs
go run ./09-caching/worthlab      # calculates only, 1 second
```

The first table compares the formula with a simulation. The others apply it to many keys at once. Fixed seeds, so you will get the same numbers.

## Exercises

1. **Estimation.** An API has 200 requests per second for 40,000 customers, evenly distributed. The answer may be 30 seconds old. Calculate the hit ratio. The query takes 3 ms, a lookup in Redis 0.6 ms. Is it worth it?
2. **Implementation.** Write a cache that lives as long as one request, stored in the `context`, with single-flight for goroutines of the same request. Why does it need no limit on its size, and when would it need one after all?
3. **Production.** Choose a cache in a system that you know and answer the ten questions. Which one could nobody on the team answer?
4. **Architecture.** A dashboard shows sales per region for the last 24 hours, for 500 employees. Compare a cache with a TTL, a summary table and a materialized view: age, load on writes, and what happens after a correction in the data.

## Common misconceptions

- **"A cache never hurts."** Below the break-even point, it makes every request slower. And it always adds states in which the system can be.
- **"Low hit ratio, so we need more memory."** Look at evictions first. If there are none, more memory changes nothing.
- **"First the cache, and we fix the query later."** Later does not come, because the graph looks good.

## Interview perspective

If an interviewer asks how to make a slow endpoint faster, do not start with Redis. Ask what is slow, and mention the index and the summary table first. When you do propose a cache, give the expected hit ratio with the formula. Few candidates ever say "I would not cache this, because ...", and it makes a strong impression if the reason is a number.

## Solution to the prediction

The break-even is **50%**: 0.1 ÷ 0.2. Below that, the cache makes the average request slower.

One request in five minutes and a TTL of one minute: *r* × TTL = 0.2, and 0.2 ÷ 1.2 = **16.7%**. More memory changes **nothing**, because the value has expired before the next request comes.

## Summary

A cache pays off when the hit ratio is above cache time divided by database time. The hit ratio of a key follows from its request rate and its TTL, and memory cannot replace either. Look at the query first, then at summary tables and replicas. Do not cache what you decide with, what nearly nobody asks for twice, and what has no agreed maximum age. If you add a cache, answer the ten questions first. If you have an old one, test whether you still need it.

## Further reading

- [Caching challenges and strategies](https://aws.amazon.com/builders-library/caching-challenges-and-strategies/) — Amazon Builders' Library (type: article). Begins with the question of when a cache is worth it.
- [Materialized views](https://www.postgresql.org/docs/18/rules-materializedviews.html) — PostgreSQL 18 (type: documentation). An alternative for expensive aggregations, and what `REFRESH` costs.
- [A Philosophy of Software Design](https://web.stanford.edu/~ouster/cgi-bin/book.php) — Ousterhout (type: book). The chapters on complexity explain why a hidden dependency costs more than a slow function.
