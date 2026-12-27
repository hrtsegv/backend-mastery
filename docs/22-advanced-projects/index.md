---
title: "22 · Advanced Projects & Capstone"
description: The Level 4 projects — a metrics ingestion and query system and an API gateway — and the capstone, a distributed event streaming platform with a real application on top.
---

# 22 · Advanced Projects & Capstone

<span class="status status--planned">planned</span> · Stage 7 · Size: capstone · Prerequisites: everything through [21](../21-production-engineering/index.md)

## Why this module exists

Every project so far taught one or two mechanisms in isolation. Production systems are the *composition* of mechanisms, and the difficulty is in the seams: the storage engine's fsync policy interacting with replication acks; the failure detector's timeout interacting with the lease; the consumer's rebalance interacting with the outbox relay; the load balancer's draining interacting with graceful shutdown. This module is where those seams are engineered — in two substantial systems and then the capstone.

The capstone is the artifact you will be able to discuss for an hour with a skeptical staff engineer, backed by code, tests, measurements, and design documents.

## You should be able to

- Build a multi-service system with persistent storage, replication, messaging, observability, failure recovery, load testing, deployment, and documentation — and operate it.
- Write a design document and an ADR series that a reviewer can follow from requirements to decisions to measured results.
- Run load and chaos experiments on your own system, find the weaknesses, and fix or explicitly accept them.
- Present the system's guarantees precisely and defend every one of them with a test or a measurement.

## Planned contents

1. **P4.1 — Metrics ingestion & query system.** Design (from [Module 20's case study](../20-system-design/11-metrics-ingestion.md)) → ingestion service with batching and admission control → time-series storage on `minikv`-derived structures with compression and retention → a query service with a small query language → cardinality handling → its own observability → load test at a stated target (for example 1M samples/s on one node). Multiple services, one system.
2. **P4.2 — API gateway.** Design (from [Module 20's case study](../20-system-design/21-api-gateway.md)) → routing and protocol handling on the HTTP/1.1 and HTTP/2 work from Module 03 → authentication and authorization ([Module 19](../19-security/14-project-hardening-pass.md), whose requirements page is written for it) → distributed rate limiting (P1.5 scaled out) → circuit breaking and retry budgets → connection management at scale → observability → hardening pass → load and chaos tests → releases with the canary from the [deployment pass](../21-production-engineering/12-project-deployment-pass.md).
3. **Capstone — `sluice`, a distributed event streaming platform.** The full specification is in the [Capstone](../00-orientation/05-capstone.md) proposal. Built in phases 0–10, each with its own page: design doc v1; single-node durable log and protocol; consumers and groups; Raft-backed controller; replication and ISR; delivery guarantees; observability and performance; chaos and verification; security and operations; the application layer (PostgreSQL outbox → platform → materialized views); retrospective and interview narrative.
4. **Design documents, ADRs, runbooks, reports** — templates and the completed documents, as first-class deliverables.

## Definition of done

For each system: the six project questions answered; tests including failure injection; measured performance against a stated target with an honest load model; instrumentation and one dashboard; chaos results; runbooks; deployment; a design doc and ADRs; a written retrospective. The capstone additionally requires the guarantees table from the proposal, each row backed by a named test.

## Interview perspective

These systems are built to be *talked about*: every phase page ends with the questions a strong interviewer would ask about that phase and the evidence that answers them.

## Checkpoint

The capstone defense (see [Graduation](../00-orientation/06-graduation.md)).
