---
title: "22 · Advanced Projects & Capstone"
description: "The large projects: a metrics database with agents, two stores and a language of its own, an API gateway, and the capstone, a distributed event streaming platform. The parts are familiar. What's new is that they have to fit together."
---

# 22 · Advanced Projects & Capstone

<span class="status status--drafting">drafting</span> · Stage 7 · Size: capstone · Prerequisites: everything through [21](../21-production-engineering/index.md)

## Why this module exists

Every project so far taught one or two mechanisms in isolation. Production systems are the *composition* of mechanisms, and the difficulty is in the seams: the storage engine's fsync policy interacting with replication acks; the failure detector's timeout interacting with the lease; the consumer's rebalance interacting with the outbox relay; the load balancer's draining interacting with graceful shutdown. This module is where those seams are engineered — in two substantial systems and then the capstone.

The capstone is the artifact you will be able to discuss for an hour with a skeptical staff engineer, backed by code, tests, measurements, and design documents.

## You should be able to

- Build a multi-service system with persistent storage, replication, messaging, observability, failure recovery, load testing, deployment, and documentation — and operate it.
- Write a design document and an ADR series that a reviewer can follow from requirements to decisions to measured results.
- Run load and chaos experiments on your own system, find the weaknesses, and fix or explicitly accept them.
- Present the system's guarantees precisely and defend every one of them with a test or a measurement.

## Part 1: a metrics database (P4.1)

1. [Seven weeks of good work, and nothing fitted together](./01-documents-that-help.md) — large projects: the order of the work, the page with the shared numbers, five short documents with templates, and a design with seven faults to review.
2. [Project P4.1 · Metrics database](./02-project-metrics-database.md) — the specification: a million series, the interface, the guarantees, the language, the targets, and a finished test bench.
3. [Fast enough every day, and gone for five minutes after a crash](./03-metrics-taking-in.md) — taking in: what one sample costs, the log, one sync for many, a limit that hits the right one.
4. [Of 1,260 orders, 15 are right](./04-metrics-on-disk.md) — on the disk: from the memory to a block, the size of a piece, merging and deleting.
5. [One error happened, and the database says 1.33](./05-metrics-questions.md) — questions: what "in the last minute" means, and which sums can be calculated in parts.
6. [The numbers were missing on the day they were needed](./06-metrics-in-operation.md) — in operation: two stores without a vote, what to send first after an outage, the load test, and an exam with six accidents.

The first chapter belongs to all three systems. The others are the project: read Chapter 2 completely, and each of the following ones when you reach its milestone.

One number runs through all of them: **how late a sample may be**. It decides how long agents keep things, when a block can be written, how much memory a store needs, and how long it's away after a crash. Look for it.

## Planned: Parts 2 to 4

- **P4.2, the API gateway.** From the [case study in Module 20](../20-system-design/21-api-gateway.md) to a program: routing, authentication ([Module 19](../19-security/14-project-hardening-pass.md), whose requirements page is written for it), limits, circuit breakers, connections, load and chaos tests, and releases with the canary from the [deployment pass](../21-production-engineering/12-project-deployment-pass.md).
- **The capstone `sluice`,** a distributed event streaming platform, in phases 0 to 10. The proposal is in [Capstone](../00-orientation/05-capstone.md).

## Experiments

The labs are in `projects/labs/22-advanced-projects` and need no server:

| Lab | Chapter | Answers |
|---|---|---|
| `headlab` | 3 | what does each step on the way in cost? |
| `cutlab` | 4 | which orders of the seven steps are safe, and how large is a piece? |
| `windowlab` | 5 | what does a question say, and what really happened? |
| `gaplab` | 6 | how long is nobody able to see the present? |

**How it was measured:** Ryzen 7 5800U with 16 threads, 14 GB of memory, NVMe SSD, Ubuntu 24.04 with Linux 6.8, Go 1.26.6, on battery with a warm processor. `windowlab`, `gaplab` and the first part of `cutlab` simulate or count with fixed seeds, so you'll get the same numbers. For `headlab`, only the ratios carry over.

## Definition of done

For each system: the six project questions answered; tests including failure injection; measured performance against a stated target with an honest load model; instrumentation and one dashboard; chaos results; runbooks; deployment; a design doc and ADRs; a written retrospective. The capstone additionally requires the guarantees table from the proposal, each row backed by a named test.

## Interview perspective

These systems are built to be *talked about*: every phase page ends with the questions a strong interviewer would ask about that phase and the evidence that answers them.

## Checkpoint

The capstone defense (see [Graduation](../00-orientation/06-graduation.md)).
