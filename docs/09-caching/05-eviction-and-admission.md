---
title: "No eviction policy wins everywhere, and LRU has a cliff"
sidebar_label: Eviction and admission
description: "FIFO, LRU, LFU, SIEVE, ARC, W-TinyLFU and Redis's sampled LRU compared on synthetic workloads and recorded traces, against the theoretical optimum. Then admission, the cost of a hit, bytes per entry, and garbage collection."
---

# No eviction policy wins everywhere, and LRU has a cliff

A job reads 12,000 configuration objects in a loop, all day. The cache has room for 10,000, so everyone expects a hit ratio of about 80%. The dashboard shows **0%**. With room for 12,000 it would be 100%.

The cache is not broken. It uses LRU, and for a loop LRU makes the worst possible choice every time: it evicts exactly the object that will be needed next.

:::tip[Predict first]
Order these policies by hit ratio for (1) a stable, skewed popularity and (2) a popularity that shifts every few seconds: FIFO, LRU, LFU. Then: Redis does not implement exact LRU. It looks at 5 random keys and evicts the oldest. How many percentage points does this cost? And how many bytes does an entry with a 13-byte key and a 100-byte value need in Redis?
:::

## What a policy has to guess

When the cache is full, something must go. The perfect choice is known since 1966: evict the key whose *next* use is furthest in the future. This is Belady's optimum. It needs to know the future, so it cannot be built, but we can calculate it for a recorded sequence and use it as the upper limit.

Real policies guess the future from the past, and each uses a different signal:

| Policy | Evicts | Bets on |
|---|---|---|
| FIFO | the entry that was added first | nothing |
| LRU | the entry that was not used for the longest time | **recency**: used now, needed soon |
| LFU | the entry with the fewest uses | **frequency**: used often, needed often |
| SIEVE | the oldest entry that was not used since the hand last passed | recency, with one bit per entry |
| ARC | from one of two lists: "seen once" and "seen again" | shifts between recency and frequency by itself |
| W-TinyLFU | the less frequent of two candidates | mainly frequency, with a small window for new entries |

## Measured on synthetic workloads

A cache for 10,000 of 100,000 keys, 2 million requests, hit ratio in percent. The best real policy of each row is bold:

| Workload | FIFO | LRU | LFU | SIEVE | ARC | W-TinyLFU | Optimum |
|---|---:|---:|---:|---:|---:|---:|---:|
| Stable popularity (Zipf 0.9) | 56.3 | 60.4 | 66.5 | 66.6 | 66.2 | **67.8** | 76.9 |
| The same, 20% of requests are scans | 43.8 | 46.4 | 53.1 | 53.2 | 53.3 | **54.0** | 61.5 |
| Popularity shifts | 55.7 | 59.2 | 23.9 | 48.6 | **60.2** | 54.0 | 74.6 |
| Loop over 12,000 keys | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | **72.2** | 82.9 |

**Stable popularity favours frequency.** LRU keeps every key that was requested once a moment ago, even if it will never be needed again.

**Shifting popularity destroys LFU.** Its counters remember yesterday's favourites, which now have thousands of uses and no longer leave. Every usable form of LFU therefore *forgets*: it halves its counters from time to time. W-TinyLFU does this, and still needs time to adapt. The opposite bet, recency, is right here.

**Scans hurt less than expected in this test.** A fifth of these requests can never be a hit, so even an undisturbed LRU would reach only 48.3%. It got 46.4%.

**The loop is a cliff.** LRU falls from 100% to 0% as soon as the loop is larger than the cache. W-TinyLFU survives because it refuses most new keys and keeps a fixed set.

## Measured on recorded traces

These are real sequences of requests, recorded by others and distributed with the [Caffeine](https://github.com/ben-manes/caffeine) project:

| Trace (share of its keys that fits) | FIFO | LRU | LFU | SIEVE | ARC | W-TinyLFU | Optimum |
|---|---:|---:|---:|---:|---:|---:|---:|
| `web12`, a website (1%) | 37.6 | 39.7 | 21.7 | 40.3 | 40.9 | **41.4** | 58.5 |
| `web12` (10%) | 64.5 | 68.5 | 60.2 | **71.7** | 70.9 | 69.8 | 80.0 |
| `orm-busy`, a database mapper (1%) | 75.9 | **77.0** | 17.1 | 70.5 | 76.8 | 72.6 | 82.8 |
| `orm-busy` (10%) | 86.8 | 88.0 | 64.9 | 88.1 | 88.0 | **88.5** | 93.3 |
| `w106`, a virtual disk (1%) | 77.7 | 79.7 | 62.1 | 80.3 | 79.9 | **81.0** | 84.8 |
| `w106` (10%) | 89.9 | 91.4 | 86.8 | 91.2 | 91.7 | **92.2** | 93.6 |
| `multi3`, several programs (10%) | 29.2 | 35.5 | 37.3 | 37.3 | 39.0 | **47.6** | 52.9 |

There is no winner in all rows. But there is a pattern:

1. **On ordinary workloads, the good policies are close together.** With 10% of the keys in the cache, LRU is within 3.2 points of the best one for the first three traces. The [Twitter study](https://www.usenix.org/conference/osdi20/presentation/yang) found the same, and that even FIFO is often similar to LRU at reasonable cache sizes.
2. **More memory helps more than a better policy.** From 1% to 10%, `web12` gains almost 30 points. The best policy gains 3 points over LRU there. `multi3` is the exception: with its mixture of programs, W-TinyLFU gains 12.
3. **Pure LFU is dangerous.** 17% where all others have at least 70%, and the lowest value in six of the seven rows.

**[Common practice]** Take LRU or the default of a good library. Look for another policy when you have measured the difference on *your own* requests, and remember that [a few points can halve the misses](./01-why-caching-works.md) if the hit ratio is already high.

## Redis guesses with five samples

An exact LRU needs a list of all entries, and every read has to move one of them. Redis avoids this. It stores the time of the last use in each object. When it must evict, it picks a few random keys and takes the one that was idle the longest. **[Implementation detail, Redis 8.12]** The default is [5 samples](https://redis.io/docs/latest/develop/reference/eviction/), and the best 16 candidates are remembered for the next eviction.

| | Hit ratio |
|---|---:|
| Exact LRU | 60.4% |
| 10 samples | 60.3% |
| **5 samples** | **60.2%** |
| 3 samples | 59.9% |
| 1 sample (random) | 56.3% |

Five samples cost 0.2 points. That is a good example of an approximation that gives up nearly nothing. In the loop, it was even better than the original: 20.1% instead of 0%, because chance sometimes spares the right key.

You choose the policy with `maxmemory-policy`:

| Policy | Meaning |
|---|---|
| `noeviction` (**default**) | Writes fail with an error when the memory is full |
| `allkeys-lru`, `allkeys-lfu` | Any key can be evicted. The right choice for a cache |
| `volatile-lru`, `volatile-lfu`, `volatile-ttl` | Only keys that have a TTL can be evicted |

In a drill with room for about half of 100,000 keys, 20,000 of which were read again and again:

```text
noeviction:     55759 keys left, ... one more SET:
                OOM command not allowed when used memory > 'maxmemory'.
allkeys-lru:    15544 of the 20,000 popular keys left
allkeys-lfu:    20000 of the 20,000 popular keys left
allkeys-random:  8753 of the 20,000 popular keys left
```

The result for `allkeys-lru` varies, because the samples are random: another run kept 13,318. Two traps. The default turns a full cache into failing writes. And `volatile-*` evicts nothing if nobody sets a TTL. Do not keep cache entries and important data, such as a job queue, in the same Redis: the first needs eviction, and the second must never have it.

## Admission: should the new key come in at all?

Eviction asks who has to leave. **Admission** asks whether the new entry is worth more than the one that would be evicted for it. Many keys are requested exactly once. Storing one of them costs a useful entry and brings nothing.

TinyLFU keeps approximate counts of *all* recent keys, including those that are not in the cache, in a small structure called a count-min sketch, with a few bits for each key. When a new key arrives, it compares two counts: the new key and the candidate for eviction. The one with the higher count stays. A single scan therefore cannot do much harm, since each of its keys has a count of one. The *W* in W-TinyLFU stands for a small window that lets new keys in without a check, so that they have a chance to collect some uses.

This has a visible side effect: **you store a value and it may be gone at once.** Your program must not rely on finding what it has just written.

## What a hit costs

LRU changes a shared list on every *read*. In a cache that many goroutines use, a read therefore needs a write lock, and that lock is [the bottleneck](../05-go-concurrency/06-lock-scope-and-contention.md). There are three ways out:

- **Shards**, each with its own lock and list. Simple, and nearly as good as one large LRU.
- **Record first, apply later.** Readers write "I used X" into a buffer, and one goroutine updates the list in batches. If the buffer is full, some records are dropped, and that is fine for an estimate. Caffeine and otter do this.
- **A policy that needs less on a hit.** [SIEVE](https://www.usenix.org/conference/nsdi24/presentation/zhang-yazhuo) sets one bit, and FIFO does nothing.

## What an entry costs

An entry in the lab has a key of 13 bytes and a value of 100 bytes, so 113 bytes of data. With one million of them:

| Stored in | Bytes per entry | One GC cycle |
|---|---:|---:|
| Go: `map[string][]byte` | 228 | 10 ms |
| Go: LRU with map, list and expiry time | 295 | 24 ms |
| Go: otter, with expiry | 275 | 19 ms |
| Go: one large `[]byte` and a map without pointers | 154 | **0.4 ms** |
| Redis: one string per entry | 158 | |
| Redis: the same with a TTL | 180 | |
| Redis: hashes with 100 fields each | **132** | |
| Memcached | 192 | |

- **Calculate with twice the data** in Go, or measure. A limit of "one million entries" is not a limit on memory if the values differ in size. Limit bytes.
- **The Go collector must follow every pointer.** A cache with a million entries has several million of them, and every cycle visits them all, even if nothing has changed. These are not [pauses](../04-go-runtime/04-garbage-collector.md): the collector works at the same time as your program, and takes CPU from it. If there are no pointers, there is nothing to follow. Libraries like `bigcache` and `freecache` are built on this. The price is that each read copies the value and usually decodes it.
- **In Redis, small hashes are packed.** Many small entries in one hash save memory. But then the whole hash is one key for the eviction.
- **Memcached has fixed sizes.** It divides memory into classes, each 1.25 times larger than the one before, and rounds an entry up. Here, that is 192 bytes.

Leave room above the data. Redis needs memory for connections and replication, and up to twice as much in the worst case while it [saves a snapshot](./08-redis-and-memcached.md).

## TTL and eviction work together

An expired entry should not take the place of a useful one. Go libraries and Redis remove expired keys on access, and in the background a little at a time. **[Implementation detail, Redis 8.12]** The background cycle [samples 20 keys per step](https://redis.io/docs/latest/commands/expire/) and accepts that some expired keys stay for a while. So `used_memory` contains entries that nobody can read any more.

A TTL also limits the working set. If each key lives for 10 minutes, then the cache needs room only for the keys of the last 10 minutes. More memory than that brings nothing.

## What breaks this design?

- **The working set grows slowly past the memory.** The hit ratio falls by a little each week and nobody notices. Watch evictions per second, and the age of the evicted entries. If evicted entries were used a minute ago, the cache is too small.
- **One huge value** pushes out thousands of small ones. Refuse values above a maximum size.
- **A new policy on production traffic without a test.** `orm-busy` shows how badly a reasonable idea can go.

## Experiment

```bash
cd projects/labs
go test ./09-caching/evictlab                   # small sequences with known results
go run ./09-caching/evictlab                    # synthetic, 25 seconds
./09-caching/traces.sh /tmp/traces && go run ./09-caching/evictlab -traces /tmp/traces
go run ./09-caching/memlab                      # needs the servers, 15 seconds
./09-caching/redis.sh                           # part 2: eviction in Redis
```

Go 1.26.6, otter 2.4.0, Redis 8.12.2, Memcached 1.6.47, Ryzen 7 5800U. The hit ratios of the classic policies are calculated and will be the same for you. W-TinyLFU uses random seeds, and its results vary by up to two points.

## Exercises

1. **By hand.** A cache has 3 places. Follow `a b c a d a b` with FIFO and with LRU. Which request makes the difference?
2. **Implementation.** Add an LFU that halves all counters after every 10 × *size* requests. How much of the loss in "popularity shifts" does it win back, and what does it cost with stable popularity?
3. **Estimation.** You want to keep 20 million sessions of 400 bytes each in Redis, with a TTL. How much memory do you order? Name every addition that you make.
4. **Production.** Record one hour of keys from a service that you know (hashed, if they contain personal data). Run them through `evictlab` with your current size. Would you change the policy, the size, or nothing?

## Common misconceptions

- **"LFU is better, because popular things stay."** They stay for too long. Without forgetting, LFU has the lowest hit ratio in six of the seven rows with real traces.
- **"Redis uses LRU."** By default it evicts nothing. If you ask for LRU, you get an approximation, which is good enough.
- **"A TTL limits the memory."** Only if new keys arrive slower than old ones expire. You need a limit as well.
- **"If I store it, it is there."** It can be evicted, refused or expired at any time.

## Interview perspective

"Implement an LRU cache" tests a map and a linked list. The interesting part comes afterwards: what happens with 16 cores (every read writes), with a scan (it pushes everything out), and with values of different sizes. Say that you would choose the policy by replaying recorded keys, and that you expect the size to matter more than the policy.

## Solution to the prediction

With stable popularity: **LFU (66.5%), LRU (60.4%), FIFO (56.3%)**. With shifting popularity, LFU falls to the last place: **LRU (59.2%), FIFO (55.7%), LFU (23.9%)**.

Five samples cost **0.2 points** compared with exact LRU. The entry with 113 bytes of data takes **158 bytes** in Redis, and 180 with a TTL.

## Summary

Policies guess the future from recency, from frequency, or from both. On most real traces, the good ones are within a few points of each other, and memory matters more. But each has a workload where it fails: a loop for LRU, a change of popularity for LFU. Redis approximates LRU with a handful of samples at almost no loss, and evicts nothing unless you configure it. Admission keeps out keys that are used once. Measure bytes per entry, because the bookkeeping can be larger than the data.

## Further reading

- [TinyLFU: A Highly Efficient Cache Admission Policy](https://arxiv.org/abs/1512.00727) — Einziger, Friedman and Manes, 2015 (type: paper). Section 3 explains the sketch and the aging, Section 4 the window.
- [SIEVE is Simpler than LRU](https://www.usenix.org/conference/nsdi24/presentation/zhang-yazhuo) — Zhang et al., NSDI 2024 (type: paper). Short, and a good example of what one bit can do.
- [Key eviction](https://redis.io/docs/latest/develop/reference/eviction/) — Redis (type: documentation). With pictures of how sampling compares with exact LRU.
- [`evict.c`](https://github.com/redis/redis/blob/8.12.2/src/evict.c) — Redis (type: source code). Read `evictionPoolPopulate`.
