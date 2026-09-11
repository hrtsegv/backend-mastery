---
title: "10 · Scalability & Load"
description: Reasoning quantitatively about load — queueing theory, capacity planning, bottleneck analysis, partitioning, consistent hashing, load balancing, backpressure, rate limiting, admission control, and metastable failure.
---

# 10 · Scalability & Load

<span class="status status--planned">planned</span> · Stage 3 · Size M · Prerequisites: [01](../01-engineering-foundations/index.md), [05](../05-go-concurrency/index.md), [09](../09-caching/index.md) (recommended)

## Why this module exists

The service handles 10k req/s at 20 ms p99. At 12k req/s the p99 is 900 ms. Adding two more instances does nothing, because the bottleneck is a single database partition. A brief outage ends, traffic returns, and the system never recovers — it sits at 100% CPU serving nothing, because every client is retrying and every cache is cold. A "fair" load balancer sends 30% of traffic to the one slow instance.

Scalability is arithmetic before it is architecture. This module teaches the arithmetic — queueing, utilization, capacity, amplification — and the structural techniques that follow from it: partitioning, hashing, balancing, backpressure, admission control, and shedding. It is the bridge between single-node systems and distributed ones.

## You should be able to

- Predict, with a formula, how latency changes as utilization rises; explain the knee, why variance amplifies it, and why 70–80% is the practical ceiling.
- Produce a capacity plan from requirements: peak factors, headroom, growth, failure headroom (N+1, N+2), and defend each number.
- Find the bottleneck in a described system using the USE method and Amdahl's law / the Universal Scalability Law, and explain why adding instances does not help when the constraint is elsewhere.
- Explain what actually blocks horizontal scaling (state, coordination, shared resources) and the cost of vertical scaling.
- Choose partitioning schemes (range, hash, directory) and shard keys; predict hot partitions; explain resharding and secondary-index consequences.
- Explain consistent hashing (ring, virtual nodes, bounded loads), rendezvous hashing, and jump hash, and pick one for a use case.
- Compare load-balancing algorithms (round-robin, least-connections, power-of-two-choices, weighted, latency-EWMA) and explain why balancing is itself a distributed problem.
- Design end-to-end backpressure with bounded queues, and explain what an unbounded queue is actually promising.
- Design rate limiting and admission control at scale (distributed limiters, load shedding by priority, adaptive concurrency limits, CoDel-style queue management), so that overload degrades rather than collapses.
- Recognize a metastable failure and the feedback loop behind it, and design retry budgets and recovery ramps.

## Planned chapters

1. **Queueing theory for engineers** — M/M/1 and M/M/c intuition, utilization vs. response time, Kingman's formula and the role of variance, the knee; Little's Law revisited with real service numbers.
2. **Capacity planning** — from requirements to machines: peak-to-average, headroom, growth, failure headroom, worked examples at three scales.
3. **Bottleneck analysis** — USE method, Amdahl, the Universal Scalability Law (contention and coherence), finding the constraint, why "add instances" fails.
4. **Horizontal vs. vertical** — stateless vs. stateful, coordination costs, what big machines buy, the economics.
5. **Partitioning and sharding** — schemes, key selection, hot partitions, rebalancing, secondary indexes on shards, cross-shard operations.
6. **Consistent hashing and friends** — ring with virtual nodes, bounded-load consistent hashing, rendezvous hashing, jump hash; measured balance and movement on node changes.
7. **Load balancing** — algorithms, client-side vs. server-side, the slow-instance problem, P2C, why balancing is distributed.
8. **Backpressure and flow control** — end to end; bounded queues; propagating pressure across services and queues; credit-based flow control.
9. **Rate limiting and admission control** — token bucket at scale, distributed limiters and their consistency, load shedding by priority, adaptive concurrency limits, CoDel, timeouts as admission control.
10. **Metastable failures and retry storms** — feedback loops, why systems do not recover, retry budgets, recovery ramps, the 10×/100× thought experiments.
11. **Checkpoint.**

## Projects

- **P2.5 — Distributed cache** is completed here: consistent hashing with virtual nodes, bounded rebalancing, measured key movement on join/leave.
- Design exercise (not code): a distributed rate limiter at three scales, with its consistency trade-off made explicit.

## Interview perspective

Numbers are the whole game: "how many servers?", "what happens at 10×?", "why is the p99 bad at 75% CPU?". Strong candidates use queueing intuition and name the bottleneck; weak candidates say "horizontal scaling" and "add a cache".

## Checkpoint

Theme: a capacity plan for a described system at 10× current traffic, and a metastable-failure incident (the system does not recover after a two-minute outage) with metrics provided — explain the feedback loop, mitigate live, and redesign.
