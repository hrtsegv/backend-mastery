---
title: "09 · Caching"
description: Why caching works and what it costs — hit-ratio arithmetic, placement, strategies and their guarantees, invalidation races, eviction, stampedes and hot keys, load-bearing caches, Redis and Memcached — and when a cache makes a system worse.
---

# 09 · Caching

<span class="status status--draft">draft</span> · Stage 3 · Size M · Prerequisites: [06](../06-go-production/index.md); recommended: [08](../08-databases/index.md)

## Why this module exists

A cache node restarts and the database, which had been running comfortably at 20% load for two years, falls over in ninety seconds. A deploy invalidates every key at once and the service is down for the duration of the stampede. A single celebrity key receives 40% of all traffic and one cache shard melts. A user changes their email and sees the old one for ten minutes — sometimes. Nobody can say which of the six caches between the browser and the database is stale.

Caching is the most common performance technique and the most common source of correctness bugs in backend systems, because a cache is a *second copy of state* with its own consistency semantics that nobody wrote down. This module treats it as such: every chapter asks what a hit saves, how wrong a value can be and for how long, and what happens on the day when the cache is empty.

## You should be able to

- Calculate from a hit ratio the latency and the load on the database, explain why 99% to 95% means five times the load, and why the p99 usually does not improve.
- Read a miss-ratio curve, and predict the hit ratio of a key from its request rate and its TTL.
- Place a cache (browser, CDN, process, Redis), say who shares it, add up the ages of all tiers, and keep private data out of shared caches.
- Compare cache-aside, write-through, write-around and write-back by the moment at which a write is finished, what the next reader sees, and what a crash loses.
- Draw the race between a slow reader and a writer, and prevent it with leases or versions. Explain what a TTL adds that no protocol can.
- Choose an eviction policy by replaying recorded keys, explain admission, and calculate bytes per entry including overhead and garbage collection.
- Calculate the size of a stampede, and choose between single-flight, a lock, early refresh and old values. Explain why more shards do not help a hot key.
- Decide whether a cache is load-bearing, explain why a system may stay down after the cache is back, and design limits, a restart and a warm-up.
- Explain what one command thread, asynchronous replication, `appendfsync` and hash slots mean for your data, and why sessions are not a cache.
- Argue with numbers when *not* to cache, and remove a cache safely.

## Chapters

1. [From 99% to 95% is five times the load](./01-why-caching-works.md) — reuse distance, miss-ratio curves, and the difference between latency and load.
2. [Every cache tier is one more place where the old value lives](./02-cache-placement.md) — measured tiers, HTTP and private data, copies that disagree.
3. [A caching strategy is a promise about writes](./03-caching-strategies.md) — five strategies on a real Redis and PostgreSQL, including what is lost.
4. [Delete the key after the write, and it can still be wrong for an hour](./04-invalidation.md) — the race, six protocols, failed deletions, lagging replicas.
5. [No eviction policy wins everywhere, and LRU has a cliff](./05-eviction-and-admission.md) — policies on recorded traces, sampling, admission, bytes per entry.
6. [When a popular key expires, everyone loads it at once](./06-stampedes-and-hot-keys.md) — five defences measured, jitter, negative caching, hot keys.
7. [Once the cache is lost, the system may never recover by itself](./07-load-bearing-caches.md) — cold starts, hidden capacity, and the way back.
8. [Redis runs one command at a time, and everybody waits for it](./08-redis-and-memcached.md) — blocking commands, persistence, a measured failover, slabs.
9. [The best cache is sometimes an index](./09-when-not-to-cache.md) — break-even, rare keys, alternatives, ten questions.
10. [Project P1.6 · In-memory cache](./10-project-in-memory-cache.md)
11. [Project P2.5 · Distributed cache](./11-project-distributed-cache.md)
12. [Checkpoint](./12-checkpoint.md) — two incidents, four shorter problems, and a rubric.

## Experiments

Five labs only calculate, and the others use a real Redis 8.12.2, Memcached 1.6.47 and PostgreSQL 18.7, started with Docker Compose. Setup, commands and running times are in `projects/labs/09-caching/README.md`.

| Experiment | What it shows |
|---|---|
| `mrclab`, `worthlab` | Hit ratio by cache size, skew, TTL and number of instances. Nothing to install |
| `tierlab` | 3 ns in the process, 32 µs in Redis, 44 µs in PostgreSQL, and how a power cable changes the ratio |
| `strategylab` | Write-back turns 4,862 write statements into 2 and loses 810 confirmed writes |
| `racelab` | Deleting before the write leaves 75% wrong values, after it 11%, with a lease none |
| `evictlab`, `traces.sh` | Seven policies and the optimum, on synthetic workloads and five recorded traces |
| `memlab` | 113 bytes of data cost 132 to 295 bytes; one million entries cost 24 ms per collection |
| `stampedelab`, `hotkeylab` | One expiry causes 200 queries or one; 64 shards do not cool a hot key |
| `coldlab` | A database at full load that completes nothing, and four designs that recover |
| `redislab`, `throughput.sh` | A `KEYS` command raises everybody's p99 from 1.2 to 87 ms |
| `redis.sh`, `cluster.sh` | What survives `SIGKILL`, how eviction chooses, and a failover in about four seconds |

Measurements were made with Go 1.26.6 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U on mains power, with all servers in Docker on the same machine. An earlier series on battery took about twice as long and led to the same conclusions, with one exception: the distance between Redis and PostgreSQL ([Chapter 2](./02-cache-placement.md)). The labs measure alternatives in turns. Compare values within one table only.

## Projects

- [**P1.6 — In-memory cache**](./10-project-in-memory-cache.md). Sharded, limited in bytes, LRU and TinyLFU, TTL with jitter, single-flight loading, old values while refreshing. The core is a deletion that a slow load cannot undo.
- [**P2.5 — Distributed cache**](./11-project-distributed-cache.md). A ring with virtual nodes, two copies per key, leases, a local tier for hot keys, and a chaos test that kills a node under load. Milestones 1 to 7 belong here. Adding and removing nodes under load follows with [Module 10](../10-scalability/index.md).

## Source expedition

One question, three code bases: **what does this component do when two callers want the same missing key at the same time?**

1. [`singleflight`](https://pkg.go.dev/golang.org/x/sync/singleflight), about 200 lines. What do the second caller and `Forget` do? What happens if the function panics?
2. [otter](https://github.com/maypok86/otter): follow `Get` with a loader. How does it deal with a deletion during a load, and where is a hit recorded without a lock on the policy?
3. [Redis `evict.c`](https://github.com/redis/redis/blob/8.12.2/src/evict.c): read `evictionPoolPopulate` and `performEvictions`. Redis does not know what a "missing key that is being loaded" is. Who has to solve the problem then?

Write half a page: which of the three protects the backend, and which leaves it to you?

## Interview perspective

"Where would you add a cache and what could go wrong?" is a staple; the follow-ups (invalidation, stampede, cold start, hot keys) are where candidates fail. Strong answers state the maximum age of a value and the plan for the cache being empty. The strongest begin with a calculation, and sometimes end with "I would not cache this".

## Checkpoint

[Two incidents and four shorter problems](./12-checkpoint.md): a release that changes a key prefix and takes down the database, and a banner that overloads one shard. Explain each mechanism with numbers, redesign, and name the metric that would have predicted it.
