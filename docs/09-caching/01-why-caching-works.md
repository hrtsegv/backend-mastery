---
title: "From 99% to 95% is five times the load"
sidebar_label: Why caching works
description: "Why caches work and how to calculate their effect: locality, reuse distance and miss-ratio curves, the load a hit ratio hides from the database, and why the p99 often does not improve."
---

# From 99% to 95% is five times the load

A service answers 10,000 requests per second. Its cache has a hit ratio of 99%, so the database gets 100 queries per second and is nearly idle. One day, a developer adds the user's language to the cache key. The hit ratio drops to 95%. The dashboard is still green, because 95% looks like a good number. The database now gets 500 queries per second, five times as many as an hour before, and it falls over.

Nobody looked at the number that had changed by a factor of five: the **miss ratio**, from 1% to 5%.

:::tip[Predict first]
A cache holds 10% of all keys. What hit ratio do you expect if all keys are equally popular? And what if the popularity is skewed, so that the second key gets half as many requests as the first, the third a third as many, and so on? Then: a hit takes 0.5 ms, a miss 20 ms, and the hit ratio is 98%. What is the p99 latency?
:::

## Why a small copy helps at all

A cache is a small, fast copy of something large and slow. It can only work if requests repeat, and they do, for two reasons:

- **Temporal locality.** What was used a moment ago is likely to be used again soon.
- **Popularity.** A few things get most of the attention: the front page, the famous user, the current price list.

You know the same idea from the CPU, where [cache lines](../04-go-runtime/02-memory-layout.md) also add *spatial* locality: neighbours are loaded together because they are used together. A backend cache has no neighbours unless you create them, for example by storing a whole page of results under one key.

The keys that are in use during some period are the **working set**. If it fits into the cache, nearly every request is a hit. If it does not, the question is how much of it fits.

## How to calculate it: reuse distance

Take this sequence of requests, and a cache that evicts the key that was used least recently (LRU). For each request, count how many *different* keys were requested since the last time this one was, including itself. That is its **reuse distance**.

```text
request          a  b  c  a  b  d  a  c
reuse distance   -  -  -  3  3  -  3  4
```

The first request for a key has no distance. It is a miss in any cache. The fourth request, `a`, has distance 3, because `b`, `c` and `a` itself were used since. An LRU cache with 3 places still has it, and one with 2 places does not.

This is the general rule: **an LRU cache with room for *n* keys hits exactly those requests whose reuse distance is at most *n*.** So one pass over a recorded sequence tells you the hit ratio for *every* cache size at once. Here, 3 places give 3 hits in 8 requests, and 4 places give 4 hits. The resulting curve is called the **miss-ratio curve**, and it is the best basis for deciding how large a cache should be.

The lab calculates it for a million keys:

| Share of the keys that fits | Equal popularity | Zipf 0.8 | Zipf 1.0 | Zipf 1.2 |
|---:|---:|---:|---:|---:|
| 0.1% | 0.1% | 10.0% | 40.3% | 76.0% |
| 1% | 1.0% | 23.2% | 58.5% | 87.5% |
| 10% | 10.0% | 48.7% | **77.9%** | 95.0% |
| 50% | 50.1% | 81.0% | 92.4% | 96.6% |

*Zipf* describes skewed popularity. With the parameter 1.0, the second key gets half as many requests as the first, and the third a third. A larger parameter means more skew. A [study of 153 cache clusters at Twitter](https://www.usenix.org/conference/osdi20/presentation/yang) found that most workloads roughly follow such a distribution. **[Approximation]** Your own keys will differ, and a recorded sample of them is better than any formula.

Two things follow from the table:

1. **The skew decides.** With equal popularity, a cache is only as good as the share of data that it holds. With strong skew, 0.1% of the data answers three quarters of all requests.
2. **Returns diminish.** At Zipf 1.0, the first 1% of the keys brings 58.5%. Going from 10% to 50%, five times the memory, brings 14.5 points. Whether that is worth it depends on the next section.

## What the database sees

The database does not see hits. It sees misses:

> load on the database = requests × (1 − hit ratio)

For 10,000 requests per second, a hit in 0.5 ms and a miss in 20 ms:

| Hit ratio | Queries per second | Mean latency | Load if the cache is lost |
|---:|---:|---:|---:|
| 90% | 1,000 | 2.45 ms | 10× |
| 95% | 500 | 1.48 ms | 20× |
| 98% | 200 | 0.89 ms | 50× |
| 99% | 100 | 0.70 ms | **100×** |
| 99.9% | 10 | 0.52 ms | 1,000× |

Read the table twice, because it says two different things.

**For latency, the last percent hardly matters.** From 99% to 99.9%, the mean goes from 0.70 to 0.52 ms.

**For load, the last percent is everything.** The same step divides the queries by ten. And the last column grows with it. The better your cache is, the harder your database is hit when the cache is gone. A database that is sized for 100 queries per second cannot serve 10,000. [Chapter 7](./07-load-bearing-caches.md) is about that day.

**[Common practice]** So put the **miss ratio** on the dashboard, or better the number of misses per second, and compare it with what the database can do. "99%" sounds safe and says nothing.

## A cache improves the median, and often not the p99

With a hit ratio of 98%, two requests in a hundred are misses. The slowest 1% of the requests are then all misses. So the [p99](../01-engineering-foundations/05-latency-is-a-distribution.md) is 20 ms, *exactly as slow as without a cache*. It improves only when the hit ratio is above 99%. If one page needs ten cached values, at 98% each, then 1 − 0.98¹⁰ = 18% of the pages wait for at least one miss.

This leads to two different reasons for a cache, and you should know which one is yours:

| You want | Look at | What it takes |
|---|---|---|
| Faster answers for most users | Mean and median latency | A moderate hit ratio is enough |
| Fewer queries on the database | Misses per second | Every point counts, and you need a plan for the loss of the cache |
| A better p99 | The miss path | Make misses faster. A cache rarely helps |

## What a cache costs

- **Memory**, for the data and for the bookkeeping. An entry with 113 bytes of data takes 132 to 295 bytes in the lab ([Chapter 5](./05-eviction-and-admission.md)).
- **Every miss becomes slower.** It first asks the cache, then the database, then writes to the cache.
- **A second copy of the truth.** It can be wrong, and something has to correct it ([Chapter 4](./04-invalidation.md)).
- **One more thing that can fail**, in a way that your load tests do not show, because they run with a warm cache.

## What breaks this design?

- **The key gets more detailed.** Language, currency, experiment group and app version each multiply the number of keys. The requests are the same, and the hit ratio falls. This is the most common cause of a sudden drop.
- **A scan.** A crawler or a nightly export requests every key once. All its reuse distances are infinite, and it pushes the popular keys out.
- **The popular things change.** After a sale starts, yesterday's working set is worth nothing.
- **The working set grows past the memory.** If all keys are used in a fixed rotation, LRU goes from 100% to 0% as soon as *one* key too many is in the loop ([Chapter 5](./05-eviction-and-admission.md)).

## Experiment

```bash
cd projects/labs
go run ./09-caching/mrclab     # calculates only, 15 seconds
```

The program prints the three tables of this chapter. Change the sizes and the skew. It uses fixed random seeds, so your numbers will be the same. The latencies of 0.5 and 20 ms are assumptions, not measurements.

## Exercises

1. **Estimation.** A service has 4,000 requests per second and a hit ratio of 97%. The database can do 600 of these queries per second. At which hit ratio does it reach its limit? How much time does an alert at 95% give you?
2. **Implementation.** Write `reuseDistances(keys []string) []int` in O(*n* log *n*), with a Fenwick tree over the positions of the last uses. Compare it with a simple LRU simulation at five sizes.
3. **Production.** Your cache client counts hits and misses. Write the alert that would have caught the opening story, and explain why it does not depend on the absolute hit ratio.
4. **Design.** You have 10 GB for two caches. Both have the same number of requests. You know both miss-ratio curves. How do you divide the memory? (Hint: compare slopes, and then consider that a miss costs 2 ms in one and 80 ms in the other.)

## Common misconceptions

- **"A hit ratio of 95% is good."** It means that the database gets 5% of the traffic. Whether that is good depends on the database.
- **"Twice the memory, twice the effect."** The curve flattens quickly for skewed popularity. For a rotating workload, it is a cliff.
- **"The cache makes the service fast."** It makes *hits* fast. Your slowest users see the misses.

## Interview perspective

If you are asked where to add a cache, begin with a calculation: requests per second, expected hit ratio, and the queries that remain. Then say what happens to the database at a hit ratio of zero. Most candidates talk about latency only. An interviewer will notice that you separate *latency* from *load*, and that you ask about the distribution of the keys before you give a number.

## Solution to the prediction

With equal popularity, a cache for 10% of the keys has a hit ratio of **10%**. With the skew described (Zipf 1.0), it is **77.9%**.

The p99 is **20 ms**, the time of a miss. Two percent of the requests are misses, so the slowest one percent consists of misses only.

## Summary

Caches work because requests repeat, and the reuse distance tells you how much a cache of a given size can catch. Skewed popularity makes small caches effective. A hit ratio hides the number that matters to the database, which is the misses: from 99% to 95% they grow fivefold. The better the cache, the larger the shock when it is gone. And unless more than 99% of the requests are hits, the p99 remains that of a miss.

## Further reading

- [A large scale analysis of hundreds of in-memory cache clusters at Twitter](https://www.usenix.org/conference/osdi20/presentation/yang) — Yang, Yue and Rashmi, OSDI 2020 (type: paper). Section 4.1 shows how low real miss ratios are, and how they jump.
- [Evaluation Techniques for Storage Hierarchies](https://doi.org/10.1147/sj.92.0078) — Mattson et al., IBM Systems Journal, 1970 (type: paper). The origin of the reuse distance, which the paper calls "stack distance".
- [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), second edition — Gregg (type: book). Chapter 2 introduces hit ratios and working sets for operating systems, with the same arithmetic.
