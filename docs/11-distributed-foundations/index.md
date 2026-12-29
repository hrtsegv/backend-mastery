---
title: "11 · Distributed Systems Foundations"
description: What changes when there is more than one machine — partial failure, failure models, time and clocks, logical time, causality, delivery semantics, idempotency, failure detection, partitions, CAP and PACELC.
---

# 11 · Distributed Systems Foundations

<span class="status status--draft">draft</span> · Stage 4 · Size M · Prerequisites: [03](../03-networking/index.md), [08](../08-databases/index.md), [10](../10-scalability/index.md)

## Why this module exists

Twenty instances of a service all believe they should process the same job. A payment is charged twice because a retry succeeded after a timeout that was not actually a failure. Two events with timestamps 10 ms apart happened in the opposite order. A node is declared dead, is not dead, and keeps writing. A system is described as "AP" by people who could not say what it does during a partition.

Distributed systems are not "systems with more machines"; they are systems where **partial failure** is normal, where there is **no shared clock**, and where the only way to learn that something failed is to wait and guess. This module builds those mental models from concrete failures, and gives you the tools — logical time, delivery semantics, idempotency, failure detection — that every later distributed module assumes.

## You should be able to

- Explain what partial failure is and why it, not scale, is what makes distributed systems hard; recite the fallacies of distributed computing as engineering constraints.
- Describe failure models (crash-stop, crash-recovery, omission, Byzantine) and say which one a given design assumes.
- Explain why a slow node cannot be distinguished from a dead one, what timeouts really are, and what FLP implies for any design that needs agreement.
- Explain physical clocks, NTP, drift, leap seconds, monotonic vs. wall clocks (and Go's `time` semantics), TrueTime and hybrid logical clocks — and why timestamps cannot order events across machines.
- Use Lamport clocks and vector clocks: what each can establish (ordering, causality, concurrency) and what it cannot.
- Explain at-most-once, at-least-once, and why exactly-once *delivery* is impossible; define "effectively once" and what it requires (idempotency, dedup with bounded windows, atomic effects).
- Design an idempotent operation, an idempotency key, and a dedup window with explicit retention and failure semantics.
- Treat retries, timeouts, backoff, jitter, and deadline propagation as a distributed protocol and analyze what they do to the system as a whole.
- Explain heartbeats, phi-accrual failure detection, gossip (SWIM), and the cost of false positives vs. detection latency.
- Describe what partitions actually look like (asymmetric, flapping, partial) and why "just use a timeout" produces split brain.
- State CAP precisely (and what it does not say), explain PACELC, and place real systems on the trade-off map.
- Apply the end-to-end argument to decide where a guarantee must be implemented.

## Chapters

1. [The call failed, and the money is gone](./01-partial-failure.md) — seven endings behind three errors, the third result, libraries that repeat, the fallacies as constraints.
2. [Nobody can see that a server is dead](./02-failure-models.md) — five ways to fail, timeouts measured, gray failures, FLP, and what may depend on a timeout.
3. [The later write had the earlier timestamp](./03-time.md) — drift and NTP, one fast clock, hybrid logical clocks, TrueTime and commit wait, which clock for what.
4. [Order without clocks](./04-logical-time.md) — happened-before, Lamport and vector clocks, version vectors, and who merges.
5. [Delivered once is impossible, counted once is not](./05-delivery-semantics.md) — every crash point tried out, idempotency keys in PostgreSQL, how long to remember.
6. [43 charges for one click](./06-retries-as-a-protocol.md) — nested timeouts, deadlines that travel, one key, and the state "checking".
7. [A list of the living, kept by the living](./07-failure-detection-and-membership.md) — phi accrual, SWIM, the sick observer, and why the list isn't an agreement.
8. [Two leaders, and both can prove it](./08-partitions-and-split-brain.md) — six broken networks, three ways to choose a leader, fencing, leases.
9. [Refuse, or answer with something old](./09-cap-and-pacelc.md) — CAP word for word, both answers simulated, PACELC, a decision per operation.
10. [Every hop said it was correct](./10-designing-for-partial-failure.md) — the end-to-end argument, soft dependencies, one order through all failures, review questions.
11. [Project P2.6: Service discovery](./11-project-service-discovery.md)
12. [Checkpoint](./12-checkpoint.md) — two incidents with data, a trace to order, a review, decisions for the smaller side, and a rubric.

## Experiments

Most labs are simulations in virtual time or try out all possibilities. They need no server and give the same results on every machine. Commands and running times are in `projects/labs/11-distributed-foundations/README.md`.

| Experiment | What it shows |
|---|---|
| `unknownlab` | Real connections: six failures, three errors, a request that `net/http` executes twice, and a refusal that hides a payment |
| `detectlab` | False alarms against detection time; φ = 8 promises one false alarm in three years and causes 92 per day |
| `clocklab` | How wrong this machine's clock may be; one fast clock makes 81% of the writes vanish; what waiting costs |
| `orderlab` | How little a Lamport timestamp proves, and a store that keeps 100 versions instead of 2 |
| `oncelab` | Every crash point and every overlap of a consumer: only one arrangement counts each message once |
| `keylab` | Real PostgreSQL: four idempotency keys, two of them wrong, and a provider that takes its time |
| `retrylab` | One click, 43 charges, and the state that brings the wrong answers to zero |
| `swimlab` | A starving server declares healthy ones dead, and helpers don't prevent it |
| `splitlab` | Six faults, three ways to choose a leader, and one last write by the old one |
| `caplab` | One minute of partition: 99.5% refused on one side, or 44.6% of the writes lost |
| `e2elab` | 70 broken messages that every hop declared correct |

A model shows a mechanism. It doesn't predict your system. Only `unknownlab`, `keylab` and the first part of `clocklab` measure something real, with Go 1.26.6 and PostgreSQL 18.7 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U **on battery**.

## Projects

- [**P2.6 — Service discovery with failure detection**](./11-project-service-discovery.md): a registry with two failure detectors, a change stream with revisions, and a client that survives the registry. You draw your own curve of false alarms against detection time. Code: `projects/discovery/`.

Extensions of earlier projects that you can build now: an idempotency key with takeover for [P1.2](../03-networking/16-project-http-server.md), and [P2.5](../09-caching/11-project-distributed-cache.md) with a member list from the registry instead of one that is maintained by hand.

## Source expedition

HashiCorp's [memberlist v0.7.0](https://github.com/hashicorp/memberlist/tree/v0.7.0), with one question: **what does it do to avoid declaring a slow server dead, and what does each of these measures cost in detection time?**

1. `state.go`, `probeNode`: how many ways are there to reach the target before it is suspected? Which of them uses TCP, and why?
2. `suspicion.go`: when does the time until "dead" get *shorter*? Which argument is behind that?
3. `awareness.go`: which events make the server doubt itself, and which timeouts change because of it?
4. `config.go`: calculate the time from a crash to "dead" for 10, 100 and 1,000 servers with the default values, and compare it with `swimlab`.

Write half a page. Which of the measures would you put into P2.6?

## Interview perspective

"How do you know that a node is dead?", "How do you avoid processing a message twice?", "What does your system do during a partition?" These questions separate those who have thought about distributed systems from those who have used them. Strong answers begin with "You can't know. Here is what we do instead", and they say exactly where the key is stored, what the smaller side may still do, and which write the storage refuses.

## Checkpoint

[Three refunds, and a cluster that kills itself](./12-checkpoint.md): an incident with logs from three services and their retry settings, a cluster whose reaction to a slow server is worse than its failure, thirteen events to order without clocks, the review of a leader lock, and five decisions for a city without a connection.
