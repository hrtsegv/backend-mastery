---
title: "When a popular key expires, everyone loads it at once"
sidebar_label: Stampedes and hot keys
description: "Cache stampedes measured with five defences: single-flight, a lock, probabilistic early refresh and stale-while-revalidate. Then synchronized TTLs, negative caching, and hot keys that more shards cannot fix."
---

# When a popular key expires, everyone loads it at once

The start page of a shop reads its list of offers from the cache. The query behind it takes 100 ms, and the key lives for a minute. The page gets 2,000 requests per second. Once a minute, a line on the latency graph shoots up, and the database shows a short peak. Somebody raises the TTL to ten minutes. The peaks become rarer, and stay just as high.

At the moment when the key expires, 200 requests arrive before the first of them is done loading. All of them see a miss. All of them send the same query.

:::tip[Predict first]
2,000 requests per second for one key, TTL 1 second, a query takes 100 ms, and the database runs 20 of them at a time. How many queries does each expiry cause, and what is the p99? How much does single-flight help if the service has 10 instances? Then: one key gets 12% of all requests in a cluster of 8 shards. Does it help to go to 64 shards?
:::

## The size of a stampede

> simultaneous misses ≈ requests per second for this key × time to load it

Here that is 2,000 × 0.1 s = 200. It feeds itself: more identical queries make each one slower, and as long as nobody has finished, further requests miss as well. **The TTL is not part of the formula.** A longer one makes the event rarer but not smaller.

## Five ways, measured

Ten instances share a real Redis. The database is simulated and can run 20 queries at a time. The test runs for 6 seconds, so the key expires five or six times:

| | Queries | p99 | Slowest | Oldest value served |
|---|---:|---:|---:|---:|
| Nothing | 605 | 824 ms | 1,008 ms | 1.10 s |
| Single-flight in each instance | 50 | 91 ms | 102 ms | 1.10 s |
| One loader for all, with a lock in Redis | **5** | 97 ms | 109 ms | 1.10 s |
| Early refresh by chance (XFetch) | 26 | **0.2 ms** | 101 ms | **0.82 s** |
| Serve the old value while one refreshes | 7 | **0.3 ms** | **0.8 ms** | 1.20 s |

The first line shows both damages: 120 times more queries than with the lock, and nearly a second of waiting for users who only wanted to read a list. It even flatters this variant. The key expired only three times, because each late query stored the value again and extended its life. So each expiry caused about 200 queries, as calculated.

### Single-flight: one per instance

[Module 05](../05-go-concurrency/06-lock-scope-and-contention.md) built this. If several goroutines want the same key, one loads it and the others wait for its result. That needs no network and no extra server. It reduces 200 queries to one *per instance*, so here to 10 for each expiry. **[Common practice]** Always do this. In many systems it is enough: ten identical queries are not an outage.

Remember its rules: the waiting requests share the *error* and the *time limit* of the one that loads. Load with a context of its own, so that one impatient user does not cancel it for everybody.

### A lock in the cache: one for all

With `SET key:lock <token> NX EX 2`, only one process in the whole cluster gets permission to load. The others wait and look again. Three details decide whether that works:

- **The lock needs an expiry**, or a crashed holder blocks the key forever. If the query takes longer than the lock lives, a second one starts. That is harmless here, since the lock only saves work and protects no data.
- **Look again after you get the lock.** Another process may have stored the value between your miss and your lock. The first version of this lab forgot that, and needed 10 queries instead of 5.
- **Delete only your own lock.** If yours has expired, the key now belongs to someone else. Since Redis 8.4, `DELEX key:lock IFEQ <token>` checks this in one step.

All waiting requests still wait for one full query. A lock protects the *database*, not the *users*.

### Early refresh: nobody waits, mostly

If a value is refreshed shortly *before* it expires, there is no miss at all. But who does it, if all instances see the same expiry time? **XFetch** lets chance decide. Each request calculates:

```go
// took: how long loading took last time
early := time.Duration(-float64(took) * beta * math.Log(1-rand.Float64()))
if time.Now().Add(early).After(expires) { /* I refresh now */ }
```

The logarithm gives a small number most of the time and a large one rarely. Far from the expiry, practically nobody refreshes. The closer it comes, the more likely it gets. Slow queries start earlier, because `took` is a factor. The [authors proved](https://www.vldb.org/pvldb/vol8/p886-vattani.pdf) that this distribution is the best possible one, and `beta = 1` is a good start.

It needs no lock and no coordination, and p99 falls to 0.2 ms. In exchange, it needed 26 queries instead of 5, because several requests decide to refresh at the same moment. And it works only if the key is *used* before it expires. A key with one request per minute expires as always, and there it does not matter.

### Serve the old value: nobody waits

Keep two times for each entry: *fresh until* and *delete after*. Between the two, the old value is served at once, and one process refreshes it in the background.

```text
|---- fresh (60 s) ----|---- old, but usable (10 min) ----|
                       ^ the first request here starts a refresh and gets the old value
```

HTTP has the same idea with [`Cache-Control: max-age=60, stale-while-revalidate=600`](https://www.rfc-editor.org/rfc/rfc5861). It gives the best latency in the table and needs hardly any queries. It has another large advantage: **if the database is down, there is still something to show** ([Chapter 7](./07-load-bearing-caches.md)).

The price is age. A key that nobody has asked for in nine minutes will first return a nine-minute-old value. If that is not acceptable, let a request wait when the value is older than a certain limit.

### Which one?

**[Common practice]** Single-flight in every instance, always. For popular and slow keys, add *serving the old value*. Take XFetch if values must not be older than the TTL. Use a lock if the query is so expensive that even ten at the same time are too many.

## Many keys that expire together

A deployment fills an empty cache with 20,000 keys. All have a TTL of 60 seconds, and all expire in the same second. Single-flight does not help, since these are *different* keys. Queries per second in the simulation, with 5,000 requests per second:

| TTL shortened by a random | Second 59 | 60 | 61 | 65 | 90 | Peak |
|---|---:|---:|---:|---:|---:|---:|
| 0% | 0 | **3,875** | 2,719 | 1,197 | 40 | 3,875 |
| up to 10% | 2,123 | 1,876 | 1,541 | 723 | 21 | 2,123 |
| up to 50% | 631 | 577 | 458 | 250 | 420 | **701** |

Without randomness (*jitter*), one minute of nothing is followed by a wall. After another minute, a second wave follows, lower and wider, with 1,221 queries per second. A jitter of 10% halves the peak, and 50% makes it more than five times smaller. Always add jitter. Often 10% is recommended, but as you see, more helps more. If you have a maximum age, *shorten* TTLs at random and do not extend them.

The same goes for everything else that happens at a fixed time: jobs at midnight, or refreshes "every 60 seconds" that started with the same deployment.

## The key that does not exist

A client asks for product 999999999 again and again. It is not in the cache. It is not in the database either, so nothing is stored, and *every* request reaches the database. The hit ratio for this key is 0%, forever.

**Negative caching** stores the answer "does not exist", with a marker that cannot be confused with a real value. Keep it for a short time, a few seconds to a minute, because the object may be created any moment. The code that creates it must delete the marker.

Never cache an *error* like that. "The database did not answer" is not "does not exist". And if somebody asks for *random* keys, each is new, and negative caching only fills your memory. Check the format of the key first, limit the rate per client, or keep a [Bloom filter](../07-storage-engines/06-lsm-trees.md) of all existing keys.

## Hot keys: more shards do not help

In a cluster, each key lives on one shard. If one key gets a large share of all requests, its shard gets them all. The lab calculates 400,000 requests per second on a million keys with strong skew (Zipf 1.1). The most popular key alone gets 12.4%:

| | Average shard | Busiest shard | Ratio |
|---|---:|---:|---:|
| 8 shards | 50,000/s | 92,829/s | 1.9× |
| **64 shards** | 6,250/s | **53,058/s** | **8.5×** |
| 64 shards, top 10 keys in 16 copies | 6,250/s | 12,867/s | 2.1× |
| 64 shards, local cache for 1 s in 50 instances | 2,247/s | 2,512/s | **1.1×** |

With eight times the hardware, the busiest shard is only 43% less busy. The key itself causes 49,551 requests per second, and it cannot be divided. All other shards are now almost idle.

**A local cache is the best answer.** The hotter a key is, the better a copy in each process works. With a TTL of 1 second, 50 instances ask at most 50 times per second for it, instead of 49,551. It takes only a few hundred entries. The price is one second of [disagreement](./02-cache-placement.md).

**Copies of the key** (`offers#0` to `offers#15`) spread the reads: each request picks a number at random. A write must now change 16 keys. Use this if values are too large for local memory or if one second is too old.

**Reading from replicas** also spreads the load, but copies *all* keys of the shard for the sake of one.

### Finding them

You see a hot key when one shard is busy and the others are not. To learn its name, Redis has [`HOTKEYS`](https://redis.io/docs/latest/commands/hotkeys/) since version 8.6, which lists the keys that use the most CPU time and network, and `redis-cli --hotkeys` if an LFU policy is active. More useful is a small counter in your cache client that samples one in a thousand requests and reports the top ten. You do not know beforehand which key will become hot. So do not maintain a list by hand: let each instance detect popular keys and keep them for a second.

Writes are harder. A counter that is increased 50,000 times per second cannot be cached. Split it into 16 counters and add them up when reading, or collect increments in the process and send the sum once per second.

## What breaks this design?

- **The load function ignores the cache's rules.** A new code path reads the key directly and without single-flight, and the stampede is back. Put all of it into one function.
- **The background refresh fails silently.** The old value is served until its final expiry, and then *everything* misses at once. Count failed refreshes, and alert on the age of the oldest value.
- **The refresh takes longer than the TTL.** The key is then always being refreshed. This is a sign that the query itself must become faster.

## Experiment

```bash
cd projects/labs/09-caching && docker compose up -d --wait && eval "$(./addr.sh)"
cd .. && go run ./09-caching/stampedelab   # 35 seconds
go run ./09-caching/hotkeylab              # no server needed
```

Go 1.26.6, Redis 8.12.2, Ryzen 7 5800U. The first part uses real time. The second part and `hotkeylab` only calculate.

## Exercises

1. **Estimation.** A key gets 300 requests per second, and loading takes 40 ms. How large is the stampede with 1 instance, and with 60 instances that use single-flight? When is single-flight *not* helping at all?
2. **Implementation.** Combine single-flight with "serve the old value", so that a request waits only if there is no value or if it is older than a hard limit. Test it with `synctest`.
3. **Debugging.** The database has a peak every 5 minutes, exactly on the minute. No cron job is involved. What do you look for, and how do you prove it?
4. **Design.** A live score is read 80,000 times per second by one million users and changes every 20 seconds. It may be two seconds old. Design the path from the write to the user. Which tier carries the load?

## Common misconceptions

- **"A longer TTL fixes stampedes."** It makes them rarer. Their size depends on the request rate and the loading time.
- **"Single-flight means one query."** One per process and key.
- **"The cluster scales, so hot keys solve themselves."** A cluster distributes *keys*. A single key stays where it is.
- **"A lock in Redis is a safe lock."** It is good enough to save work. For correctness, you need a [fencing token](../08-databases/07-locking.md), as with every lock that can expire.

## Interview perspective

Interviewers love "what happens when this key expires?" Begin with the formula, rate times loading time, and give the number. Then name single-flight and its limit (per instance), and serving the old value. For hot keys, say why adding shards does not help before you propose a solution. That sentence separates people who have seen it from those who have read about it.

## Solution to the prediction

About **200 queries** per expiry. The database handles 20 at a time, so the last ones wait for a whole second, and the p99 is **824 ms**. Single-flight with 10 instances leaves **10 queries**, one for each.

More shards **hardly help**: with eight times as many, the busiest one still gets 53,058 requests per second instead of 92,829, and 49,551 of them are for one key.

## Summary

When a popular key expires, the number of identical queries is its request rate times the loading time. Single-flight reduces that to one per instance, and a lock to one overall, but users still wait. Refreshing early or serving the old value removes the wait. Add jitter, so that different keys do not expire together, and store "does not exist" for a short time. A hot key cannot be solved with more shards, only with more copies, and the best place for them is in each process.

## Further reading

- [Optimal Probabilistic Cache Stampede Prevention](https://www.vldb.org/pvldb/vol8/p886-vattani.pdf) — Vattani, Chierichetti and Lowenstein, VLDB 2015 (type: paper). The algorithm is a few lines long. The introduction compares it with locks and with a separate refresh process.
- [RFC 5861](https://www.rfc-editor.org/rfc/rfc5861) (type: specification). `stale-while-revalidate` and `stale-if-error` on three pages.
- [`singleflight`](https://pkg.go.dev/golang.org/x/sync/singleflight) — Go (type: source code). About 200 lines, and the subject of this module's source expedition.
