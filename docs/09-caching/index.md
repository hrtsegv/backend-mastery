---
title: "09 · Caching"
description: Why caching exists, what it actually costs, the strategies and their consistency implications, eviction, the failure modes, distributed caches — and when caching makes a system worse.
---

# 09 · Caching

<span class="status status--planned">planned</span> · Stage 3 · Size M · Prerequisites: [06](../06-go-production/index.md), [08](../08-databases/index.md)

## Why this module exists

A cache node restarts and the database, which had been running comfortably at 20% load for two years, falls over in ninety seconds. A deploy invalidates every key at once and the service is down for the duration of the stampede. A single celebrity key receives 40% of all traffic and one cache shard melts. A user changes their email and sees the old one for ten minutes — sometimes. Nobody can say which of the six caches between the browser and the database is stale.

Caching is the most common performance technique and the most common source of correctness bugs in backend systems, because a cache is a *second copy of state* with its own consistency semantics that nobody wrote down. This module teaches caching from CPU caches to distributed tiers, with the consistency and failure analysis that is usually skipped.

## You should be able to

- Explain why caching works (locality, working sets) and compute its effect on latency and backend load from a hit ratio; explain why the last few percent of hit rate matter most and why "cache hit rate is 99%" can still be an outage.
- Place caches (in-process, sidecar, distributed, CDN) and explain what changes at each tier — latency, consistency, failure domain, capacity.
- Explain cache-aside, read-through, write-through, write-back, and write-around, and the consistency each provides — and the write/set race in cache-aside that "just invalidate" does not fix.
- Design invalidation: TTLs and their trade-offs, event-driven invalidation, versioned keys, and the fundamental reasons invalidation is hard.
- Choose an eviction policy (LRU, LFU, ARC, W-TinyLFU, sampled LRU) from workload shape; explain admission vs. eviction; account for memory including overhead.
- Design against stampedes (single-flight, locks, probabilistic early expiry), hot keys (local tiers, replication, key splitting), thundering herds after restart (warming, jittered TTLs), and negative caching.
- Explain what happens when a load-bearing cache disappears and design the system to survive it (or decide, explicitly, that it cannot).
- Explain Redis (single-threaded event loop, persistence options, cluster and hash slots, eviction sampling) and Memcached (slab allocator, client-side consistent hashing) at the mechanism level.
- Argue when caching should *not* be used.

## Planned chapters

1. **Why caching exists** — locality and working sets from CPU caches up; the hit-ratio arithmetic; latency vs. throughput view; a cache's cost model.
2. **Cache placement** — in-process, sidecar, distributed, edge; what each tier buys and what it costs in consistency and failure domains.
3. **Strategies** — cache-aside, read-through, write-through, write-back, write-around; consistency implications of each; measured comparison on a synthetic workload.
4. **Invalidation** — TTL, events, versioned keys; the write/set race demonstrated with a test; why invalidation is fundamentally hard; lease-based approaches (the Facebook memcache paper).
5. **Eviction and admission** — LRU, LFU, ARC, TinyLFU/W-TinyLFU, sampled LRU; memory accounting; measuring hit ratio under different policies on real traces.
6. **Failure modes** — stampedes and single-flight, hot keys, thundering herds, negative caching, cache warming, load-bearing caches and cold-start collapse.
7. **Distributed caches** — Redis and Memcached internals, client-side sharding, replication and its consistency, cluster mode, what "Redis is single-threaded" actually means.
8. **When caching makes things worse** — complexity, staleness bugs, capacity illusions, the checklist for deciding not to cache.
9. **Checkpoint.**

## Projects

- **P1.6 — In-memory cache.** Sharded map, TTL with jitter, pluggable eviction (LRU and W-TinyLFU), single-flight loading, memory bounding with real accounting, metrics; benchmarks including GC pressure from cache size.
- **P2.5 — Distributed cache** (completed with Module 10's consistent hashing). Client-side sharding with virtual nodes, replication factor, hot-key mitigation with a local tier, node join/leave with bounded rebalancing; a chaos test that kills a node under load.

## Source expedition

`golang.org/x/sync/singleflight`; Ristretto or otter's admission policy; Redis's `evict.c` sampling approach. Question: "what does this component do when two callers want the same missing key at the same time?"

## Interview perspective

"Where would you add a cache and what could go wrong?" is a staple; the follow-ups (invalidation, stampede, cold start, hot keys) are where candidates fail. Strong answers state the consistency guarantee the cache provides and the plan for the cache being empty.

## Checkpoint

Theme: two incidents — a deploy that clears the cache and takes down the database, and a hot key that melts one shard — with metrics provided. Explain each mechanism, redesign, and name the metric that predicts each.
