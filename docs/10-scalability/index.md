---
title: "10 · Scalability & Load"
description: Reasoning quantitatively about load — queueing theory, capacity planning, bottleneck analysis, partitioning, consistent hashing, load balancing, backpressure, rate limiting, admission control, and metastable failure.
---

# 10 · Scalability & Load

<span class="status status--draft">draft</span> · Stage 3 · Size M · Prerequisites: [01](../01-engineering-foundations/index.md), [05](../05-go-concurrency/index.md), [09](../09-caching/index.md) (recommended)

## Why this module exists

A service handles 1,600 requests per second with a p99 of 49 ms. At 1,900, the p99 is four seconds. Going from three to ten instances changes nothing, because the bottleneck is a single database partition. A brief outage ends, and the system never recovers: it is 100% busy and answers nobody, because every client is retrying. A load balancer that looks for the least busy server sends 42% of the traffic to the one that returns only errors.

Scalability is arithmetic before it is architecture. This module teaches the arithmetic (queueing, utilization, capacity, amplification) and the structures that follow from it: partitioning, hashing, balancing, backpressure, admission control, and shedding. It is the bridge between single-node systems and distributed ones.

## You should be able to

- Predict with a formula how the waiting time changes with load, variance and the number of servers, and say why 80% is too much for one server and little for 64.
- Produce a capacity plan from requirements (peak, events, growth, headroom, failure of a zone), defend each factor, and say what an autoscaler can't do.
- Find the bottleneck of a system from service demands and the USE method, and calculate what a change can gain at most. Explain contention and coherence.
- Explain what blocks horizontal scaling, what large machines cost, and when *not* to divide a system.
- Choose a partition key by the share of its hottest value; predict hot partitions; compare local and global secondary indexes; limit damage with shuffle sharding and cells.
- Choose between ring, rendezvous, jump, Maglev and slots, and change a group of nodes under load without a load peak and without outdated answers.
- Compare load-balancing algorithms with slow, failing and equal servers, and explain why balancing is itself a distributed problem.
- Calculate the length of a queue, give each dependency its own limit, and say what happens at each full queue between the user and the disk.
- Design a distributed rate limiter and state its error in numbers.
- Design admission control: priorities, short queues, limits that adapt, cheap refusals.
- Recognize a metastable failure, calculate the hidden capacity, and get a system out of it.

## Chapters

1. [80% busy is calm with 64 workers and painful with one](./01-queueing-for-engineers.md) — load × variance, pooling, slow requests among fast ones, averages that lie.
2. [A capacity plan is a chain of factors, and each one needs a reason](./02-capacity-planning.md) — three scales, headroom, N+1, and an autoscaler against a rush.
3. [More instances help only if the instances are the bottleneck](./03-bottleneck-analysis.md) — demands, USE, Amdahl, the Universal Scalability Law and its limits.
4. [A second machine is cheap, agreeing with it is not](./04-horizontal-vs-vertical.md) — prices, state, coordination, and a fan-out to 10,000 clients.
5. [The partition key decides whether 256 partitions do more than one](./05-partitioning-and-sharding.md) — hot keys, salting, splitting, secondary indexes, shuffle sharding, cells.
6. [Which node has this key, and what happens when the answer changes?](./06-consistent-hashing.md) — seven methods measured, bounded loads, and changing the group under load.
7. [The fastest server may be the one that returns only errors](./07-load-balancing.md) — five algorithms, herding, the better of two, subsetting.
8. [An unbounded queue is a promise that nobody can keep](./08-backpressure-and-flow-control.md) — queue length, bulkheads, credits, hidden buffers.
9. [A distributed limit is exact, fast, or independent: choose two](./09-rate-limiting-at-scale.md) — an atomic script, shares, totals, leases, and a design exercise at three scales.
10. [Refuse 500 requests, or fail 1,450](./10-admission-control.md) — deadlines, LIFO, CoDel, priorities, adaptive limits, fair queues.
11. [The cause is gone, and the outage stays](./11-metastable-failures.md) — retries as a loop, hidden capacity, ways out, thinking at 10× and 100×.
12. [Checkpoint](./12-checkpoint.md) — a plan for ten times the traffic, an incident, three shorter problems, and a rubric.

## Experiments

Most labs are simulations in virtual time. They need no server, take seconds, and give the same results on every machine. Commands and running times are in `projects/labs/10-scalability/README.md`.

| Experiment | What it shows |
|---|---|
| `kneelab` | One server is in trouble at 3% load, 64 servers at 94%; a limit of five reports repairs everybody's p99 |
| `planlab` | From requests per day to machines; what an autoscaler does when the load doubles within a minute |
| `demandlab` | Three or ten instances complete the same number of requests, while the database looks half idle |
| `usllab` | A real measurement: a lock, a read lock and shared counters with 1 to 16 workers |
| `fanlab` | Real connections: relays reduce the origin's CPU per change from 304 to 1.4 ms, and a restart that takes 15 s |
| `partlab` | A tenant with 10% of the writes makes 256 partitions as good as ten; poisonous customers |
| `hashlab`, `joinlab` | Balance, movement and cost of seven methods; a sixth node under load, and outdated answers |
| `balancelab` | Slow and failing servers, many balancers, and information that is one second old |
| `pressurelab`, `creditlab` | Queue lengths, a slow dependency, credits; how many bytes TCP, HTTP and gRPC accept |
| `limitlab` | One limit for 50 instances in six ways; the atomic script on a real Redis |
| `shedlab` | 48 answers per second without shedding, 993 with a short queue; priorities; limits that adapt |
| `metalab` | Ten seconds of trouble that never end, which designs recover, and which interventions work |

A model shows a mechanism. It doesn't predict your system. The four real measurements (`usllab`, `fanlab`, `creditlab`, the times in `hashlab`) and the Redis part of `limitlab` were made with Go 1.26.6 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U **on battery**, so compare values within one table only.

## Projects

- [**P2.5 — Distributed cache**](../09-caching/11-project-distributed-cache.md) is completed here. [Chapter 6](./06-consistent-hashing.md) teaches what milestones 8 to 10 need: versions of the member list, a node that joins in steps, the question to the previous owner, and forgetting keys that a node no longer owns.
- **Design exercise** (not code): [a distributed rate limiter at three scales](./09-rate-limiting-at-scale.md#design-exercise-one-limiter-at-three-scales), with its error made explicit.

Extensions of earlier projects that you can build now: adaptive limits and fair queues in [P1.4](../05-go-concurrency/13-project-worker-pool.md) and [P1.5](../05-go-concurrency/14-project-rate-limiter.md), and relays for [P2.1](../06-go-production/15-project-config-service.md).

## Source expedition

One question, three code bases: **how does this component find out that something is overloaded, and what does it do then?**

1. [grpc-go `leastrequest.go`](https://github.com/grpc/grpc-go/blob/v1.84.0/balancer/leastrequest/leastrequest.go): how many servers does it compare, and when does it count a request as finished? What does it do with a server that fails quickly?
2. [Netflix concurrency-limits](https://github.com/Netflix/concurrency-limits): read `Gradient2Limit`. What is the reference for "normal latency", and how does it forget?
3. [grpc-go `bdp_estimator.go`](https://github.com/grpc/grpc-go/blob/v1.84.0/internal/transport/bdp_estimator.go): how does it measure the connection, and when does the window grow? Can it shrink again?

Write half a page: which of the three reacts to a *cause*, and which only to a symptom?

## Interview perspective

Numbers are the whole game: "how many servers?", "what happens at 10×?", "why is the p99 bad at 75% CPU?". Strong candidates calculate, name the bottleneck, and say what happens above the limit. Weak candidates say "horizontal scaling" and "add a cache".

## Checkpoint

[A capacity plan and an incident](./12-checkpoint.md): ten times the traffic with four resources that fill up in a certain order, and a two-minute outage that lasts 36 minutes, with metrics. Three shorter problems on a hot partition, a green instance that returns only errors, and a queue of previews.
