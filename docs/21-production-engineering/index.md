---
title: "21 · Production Engineering"
description: What it takes to change and run systems safely — deployment strategies, compatibility and versioning, online migrations, feature flags, graceful shutdown end to end, rollbacks, secrets in deployment, autoscaling and cost, multi-region operations, operational maturity.
---

# 21 · Production Engineering

<span class="status status--planned">planned</span> · Stage 6 · Size M · Prerequisites: [06](../06-go-production/index.md), [08](../08-databases/index.md), [17](../17-reliability/index.md)

## Why this module exists

A migration adds a `NOT NULL` column to a 2-billion-row table and locks it for twenty minutes. A rolling deploy runs two versions at once and the new one writes a field the old one cannot read. A pod is terminated and 300 in-flight requests get connection resets because the load balancer learned of the termination after the process exited. A rollback is executed and the data written by the new version is now unreadable. Autoscaling on CPU scales *down* during an outage because the failing requests are cheap.

Most incidents are caused by change. This module teaches how to change production systems safely — deployments, migrations, compatibility, flags, shutdown, rollback — and how to run them: capacity, cost, multi-region, on-call. It is where "production-grade" becomes concrete.

## You should be able to

- Write a production-readiness review for a service, covering everything from Modules 06, 15, 17, and 19.
- Choose and execute deployment strategies (rolling, blue/green, canary, progressive delivery), state what each requires (health checks, draining, N-1 compatibility, metrics for promotion), and explain the Kubernetes mechanics (probes, `terminationGracePeriodSeconds`, PDBs, `preStop`) — or a simpler deployment where Kubernetes is not warranted.
- Design for backward compatibility: API versioning strategies, protobuf and JSON evolution rules, N-1 compatibility across a rolling deploy, expand/contract for data.
- Plan and execute online schema migrations on large PostgreSQL tables: lock-safe DDL, backfills, constraints validated separately, avoiding dual writes, and the expand/contract sequence.
- Use feature flags as deployment decoupling and kill switches; manage flag debt; make dynamic configuration safe.
- Draw the complete timing diagram of a graceful shutdown from load balancer to database pool, and implement it end to end.
- Plan rollbacks: what can and cannot be rolled back, forward-fix, data compatibility, runbooks.
- Deploy secrets, certificates, and identity safely.
- Design autoscaling on the right signals, reason about capacity and cost as constraints, and estimate cost at 10×.
- Operate multi-region: failover runbooks, data residency, DR drills.
- Describe operational maturity: on-call design, runbooks, toil reduction, ownership.

## Planned chapters

1. **Production readiness** — the review, derived from earlier modules; applied to P2.1.
2. **Deployment strategies** — rolling, blue/green, canary, progressive delivery; preconditions; Kubernetes mechanics vs. simpler deployments; the "Kubernetes vs. simpler" decision.
3. **Backward compatibility and versioning** — API versioning, wire-format evolution rules, N-1 compatibility, deprecation.
4. **Online migrations and schema evolution** — lock-safe DDL in PostgreSQL, backfills, expand/contract, large-table strategies, why dual writes are a trap.
5. **Feature flags and configuration** — flags as deploy decoupling, kill switches, flag debt, dynamic-config safety.
6. **Graceful shutdown and draining end to end** — the timing diagram from load balancer to pool; implementing each step; testing it.
7. **Rollbacks and recovery** — what cannot be rolled back, forward-fix, data compatibility, runbooks.
8. **Secrets, certificates, and identity in deployment** — injection, rotation, workload identity.
9. **Capacity, cost, and autoscaling** — signals, pitfalls, cost modeling, cost as a design constraint.
10. **Multi-region operations and DR** — failover runbooks, residency, drills.
11. **Operational maturity** — on-call, runbooks, toil, SRE model, ownership.
12. **Checkpoint.**

## Projects

**Deployment pass.** P2.1 and P3.1 are containerized and deployed (Docker Compose, then a local Kubernetes cluster); a rolling upgrade with a wire-format change is executed with N-1 compatibility verified by test; a zero-downtime schema migration is executed on a large synthetic table; graceful shutdown is verified under load with zero failed requests; a canary promotion is driven by metrics.

## Source expedition

Kubernetes' pod termination sequence (documentation plus the kubelet's handling of `preStop` and grace periods) and a PostgreSQL lock-safe migration tool's checks. Question: "at what moment does the load balancer stop sending traffic, and what has the process already done by then?"

## Interview perspective

"How do you deploy without downtime?", "how do you change a schema on a huge table?", "how do you roll back?" are asked to distinguish engineers who have operated systems from those who have only built them. Strong answers include compatibility and data; weak answers say "blue/green".

## Checkpoint

Theme: a deploy-gone-wrong incident (canary looked fine, full rollout broke the old version's readers) with logs and versions provided — explain, mitigate, and fix the process; then plan a zero-downtime schema change for a described large table, step by step.
