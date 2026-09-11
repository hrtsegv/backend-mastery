---
title: "17 · Reliability Engineering"
description: Reliability as a measurable property — SLIs, SLOs, error budgets, failure domains, timeouts and retry budgets, circuit breakers and bulkheads, health checks, cascading failure, backups and DR, chaos engineering, incident response.
---

# 17 · Reliability Engineering

<span class="status status--planned">planned</span> · Stage 5 · Size M · Prerequisites: [10](../10-scalability/index.md), [11](../11-distributed-foundations/index.md), [15](../15-observability/index.md)

## Why this module exists

"The service is running" and "the system is reliable" are different claims. A service with 99.99% uptime has an availability of 99.9% because it depends serially on three others. A retry policy of three attempts turns a 10% dependency failure into a 3× load spike that finishes the dependency off. A health check that checks the database takes every instance out of rotation at once when the database blips. The backups have never been restored. The incident channel has forty people and no one in charge.

Reliability is engineered, measured, and practiced. This module teaches the measurable side (SLIs, SLOs, error budgets, availability math), the mechanisms (timeouts, budgets, breakers, bulkheads, shedding, degradation), the failure modes of the mechanisms themselves, and the operational practices (chaos, DR, incidents) that keep a system reliable over time.

## You should be able to

- Define SLIs and SLOs for a service from user expectations, derive an error-budget policy, and explain what an SLA adds; compute availability of serial and parallel dependency chains and explain why "five nines" is usually a lie.
- Identify failure domains and correlated failures (zones, regions, shared dependencies, deploys, configuration) and design redundancy that actually reduces correlated risk.
- Design timeouts, retries, backoff, jitter, and retry budgets as a system, with deadline propagation; compute retry amplification and show when retries cause outages.
- Design circuit breakers, bulkheads, load shedding, and graceful degradation, and name the failure modes of each (breakers that never close, bulkheads that starve, shedding that drops the wrong traffic).
- Design health checks (liveness, readiness, startup; shallow vs. deep) that do not cause cascading failure.
- Recognize and break positive feedback loops: cascading failures, thundering herds, metastable states; design recovery (slow ramps, shedding, circuit opening).
- Design data safety: backup strategy, restore testing as the only real test, PITR, RPO/RTO, DR strategies and drills.
- Run chaos experiments: hypothesis, blast-radius control, steady-state definition, tooling; know what to inject and what results mean.
- Run an incident: detection, triage, roles, communication, mitigation before root cause, and write a blameless postmortem whose action items get done.
- Perform an operability review that distinguishes "running" from "reliable".

## Planned chapters

1. **Reliability as a measurable property** — SLIs, SLOs, SLAs, error budgets, availability math, durability targets; choosing what to measure.
2. **Failure domains and redundancy** — blast radius, correlated failure, zones and regions, shared fate, N+1/N+2.
3. **Timeouts, retries, and budgets** — as a system: deadline propagation, retry amplification arithmetic, budgets, hedging; case studies of retry-caused outages.
4. **Breakers, bulkheads, shedding, degradation** — mechanisms, parameters, failure modes, feature-level degradation design.
5. **Health checks** — liveness/readiness/startup, shallow vs. deep, dependency health, the health check that took down production.
6. **Cascading failures and metastability** — feedback loops, recovery design, case studies.
7. **Data safety** — backups, restore testing, PITR, RPO/RTO, DR strategies, region failover drills.
8. **Chaos engineering** — hypotheses, steady state, blast radius, injection types, tooling, game days.
9. **Incident response** — detection, triage, roles, communication, mitigation, postmortems, action items.
10. **The operability review** — the checklist, applied to your own projects.
11. **Checkpoint.**

## Projects

**Reliability pass.** P2.7 (job queue), P3.1 (replicated KV), and P3.2 (Raft) get: SLOs and burn-rate alerts; timeouts and budgets end to end; a chaos suite (process kill, partition, disk stall, clock skew, dependency latency) with hypotheses and results; runbooks for the top three failure classes; a restore test for any persisted state.

## Source expedition

A production circuit-breaker or retry library (for example `sony/gobreaker` or `grpc-go`'s retry policy) — read for the state machine and its edge cases. Question: "under what sequence of events does this breaker never close again?"

## Interview perspective

"What is your availability and how do you know?", "what happens when X fails?", "tell me about an incident" are reliability questions in disguise. Strong answers use error budgets, name failure domains, and describe mitigation before root cause; weak answers list resilience patterns without their failure modes.

## Checkpoint

Theme: a cascading-failure incident (a dependency slows down; retries, health checks, and autoscaling interact to take everything down) with metrics and configs provided — explain the loop, mitigate live, and redesign. Then an error-budget policy decision under pressure to ship.
