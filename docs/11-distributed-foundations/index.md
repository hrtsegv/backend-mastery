---
title: "11 · Distributed Systems Foundations"
description: What changes when there is more than one machine — partial failure, failure models, time and clocks, logical time, causality, delivery semantics, idempotency, failure detection, partitions, CAP and PACELC.
---

# 11 · Distributed Systems Foundations

<span class="status status--planned">planned</span> · Stage 4 · Size M · Prerequisites: [03](../03-networking/index.md), [10](../10-scalability/index.md)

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

## Planned chapters

1. **What is different about distributed systems** — partial failure, the fallacies, the "network is the enemy" framing; failure-first derivation of coordination from "twenty instances all think they own the job".
2. **Failure models and failure detection** — crash-stop, crash-recovery, omission, Byzantine; timeouts as the only tool; FLP intuition without the proof.
3. **Time** — physical clocks, NTP, drift, monotonic vs. wall, Go's clock semantics, TrueTime, HLC; the "timestamps order events" fallacy demonstrated.
4. **Logical time** — Lamport clocks, vector clocks, version vectors, happens-before and concurrency; exercises ordering real traces.
5. **Delivery semantics** — at-most-once, at-least-once, the exactly-once myth, effectively once, idempotency as the foundation, dedup windows and their bounds.
6. **Retries as a protocol** — timeouts, backoff, jitter, deadline propagation, idempotency keys, retry amplification (the arithmetic; the reliability design is in Module 17).
7. **Failure detection and membership** — heartbeats, phi-accrual, SWIM gossip, false positives, detection latency trade-off; the membership problem as a preview of consensus.
8. **Partitions and split brain** — what partitions look like in practice, asymmetric and flapping partitions, why timeouts alone produce two leaders; the need for fencing (deepened in Modules 12 and 13).
9. **CAP, PACELC, and the trade space** — what the theorem says, what it is misquoted as, PACELC, latency vs. consistency; placing PostgreSQL, Cassandra, etcd, DynamoDB, Spanner.
10. **Designing for partial failure** — bulkheads, timeouts everywhere, request lifecycle across services, the end-to-end argument, degraded modes.
11. **Checkpoint.**

## Projects

- **P2.6 — Service discovery with failure detection.** A registry with heartbeats, phi-accrual failure detection with tunable thresholds, a watch API, and client-side load balancing; experiments measure detection latency vs. false-positive rate under injected network delay and partition.

## Source expedition

HashiCorp's `memberlist` (SWIM) — the failure-detection and gossip loops. Question: "what does this implementation do to avoid declaring a slow node dead, and what does that cost in detection latency?"

## Interview perspective

"How do you know a node is dead?", "how do you avoid processing a message twice?", "what does your system do during a partition?" — these separate candidates who have thought about distributed systems from those who have used them. Strong answers say "you cannot know; here is what we do instead" and specify idempotency precisely.

## Checkpoint

Theme: an incident where side effects are duplicated (with request logs across three services and their retry configs), a flapping-node incident (with failure-detector settings), and a Lamport/vector-clock ordering exercise on a real trace.
