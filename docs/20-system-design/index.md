---
title: "20 · System Design"
description: The design method, building blocks with numbers, nineteen case studies at progressive scale, a decision catalog of the classic trade-offs, and the interview perspective on system design.
---

# 20 · System Design

<span class="status status--planned">planned</span> · Stage 6 · Size XL · Prerequisites: everything through [19](../19-security/index.md); especially [10](../10-scalability/index.md), [12](../12-replication-and-consistency/index.md), [14](../14-messaging/index.md), [17](../17-reliability/index.md)

## Why this module exists

By this point you know the mechanisms. System design is choosing among them under constraints — and being able to say *why*. The failure mode of experienced engineers here is pattern-matching: "notification system → queue + workers", "chat → WebSockets + Redis pub/sub", without establishing scale, consistency requirements, failure modes, or what breaks at the next order of magnitude.

This module teaches a method, applies it to nineteen systems, and — for every design — asks what breaks it and how it would evolve. The case studies are not solutions to memorize; they are worked examples of reasoning that you must first attempt yourself.

## You should be able to

- Run the method on an unfamiliar problem in 45 minutes: clarify requirements, establish scale with numbers, define constraints, identify bottlenecks, propose an architecture, discuss alternatives, identify failure modes, discuss consistency, scalability, observability, operational complexity, and explain why the design is preferable.
- Attack your own design: bottlenecks, failure modes, scaling limits, consistency problems, operational complexity, security problems, cost; and describe how it evolves at 10× and 100×.
- Reason with the costs and limits of building blocks (load balancers, caches, databases, queues, object stores, CDNs, coordination services) using numbers.
- For each decision in the catalog, state the constraints that flip the answer: PostgreSQL vs. DynamoDB, Kafka vs. NATS vs. RabbitMQ, REST vs. gRPC, polling vs. SSE vs. WebSockets vs. streaming RPC, SQL vs. NoSQL, sync vs. async, monolith vs. microservices, strong vs. eventual consistency, cache vs. database, queue vs. stream, Kubernetes vs. simpler deployment, load balancer vs. service discovery.
- Present and defend a design to a skeptical reviewer, and know what strong and weak answers look like in an interview.

## Planned chapters

1. **The design method** — the twelve steps, with a worked example; requirements elicitation; scale estimation; "what breaks this design"; evolving across scales.
2. **Building blocks with numbers** — reference costs, limits, and failure modes of the standard components.
3. **Case study: URL shortener** — the warm-up; ID generation, redirects, analytics, and how even this gets hard at scale.
4. **Case study: rate limiter** — local to distributed; consistency vs. accuracy.
5. **Case study: feature flag service** — from P2.1 to global scale; evaluation consistency, propagation, kill switches.
6. **Case study: notification system** — fan-out, delivery guarantees, preferences, providers, retries and dedup.
7. **Case study: job scheduler** — distributed cron; leases, at-least-once, idempotency, drift.
8. **Case study: distributed cache** — from P2.5 to a fleet; consistency, hot keys, cold start.
9. **Case study: message queue / log** — the capstone's design space, from principles.
10. **Case study: metrics ingestion system** — write-heavy time series; cardinality; compression; retention; query.
11. **Case study: log aggregation system** — ingestion, indexing, retention, search; cost.
12. **Case study: payment system** — idempotency, ledgers, double-entry, consistency, reconciliation, PSP failures.
13. **Case study: chat system** — connections, presence, fan-out, ordering, offline delivery.
14. **Case study: file / object storage** — chunking, metadata, durability math, erasure coding introduction.
15. **Case study: API gateway** — routing, auth, limits, resilience, observability; the P4.2 design.
16. **Case study: service discovery** — from P2.6 to global scale; consistency of discovery.
17. **Case study: distributed lock service** — from P3.3 to production; fencing, leases, clients.
18. **Case study: event processing system** — from P3.5 to a platform; state, exactly-once, reprocessing.
19. **Case study: search system** — inverted index, indexing pipeline, ranking basics, freshness.
20. **Case study: unique ID generation** — small, common, and instructive about coordination.
21. **Case study: booking / inventory** — reservations, overbooking, consistency under contention, sagas.
22. **The decision catalog** — each classic trade-off as constraints → choice, with the flipping conditions.
23. **Interview perspective** — format, time management, what strong looks like, traps, follow-ups.
24. **Checkpoints** — timed exercises at three scales.

Case studies are structured as: *attempt first* (requirements and a blank page) → the worked design → alternatives → what breaks this → evolution at 10×/100× → interview perspective.

## Projects

No new code. Every case study produces a written design in the learner's `notes/` before reading the worked version; at least ten are refined into portfolio designs (see [Graduation](../00-orientation/06-graduation.md)). Designs for P4.1, P4.2, and the capstone are produced here.

## Interview perspective

This module *is* the interview preparation for system design, without being only that. The final chapters address format and evaluation directly; the case studies build the substance.

## Checkpoint

Theme: timed design exercises (45 minutes) on unseen problems at three scales, followed by a self-attack and a migration plan between scales; graded with the rubric from the interview-perspective chapter.
