---
title: Milestones
description: The eight major milestones between starting and graduating, each with the evidence that demonstrates it.
---

# Milestones

A milestone is not "I read the modules". It is a capability, demonstrated by artifacts you can point at. Each milestone ends with a **grand checkpoint**: a multi-part scenario that spans the whole stage. You attempt it cold, write your answer in `notes/`, then compare with the solution.

| # | Milestone | Stage | Evidence |
|---|---|---|---|
| M0 | **Foundation established** | — | Curriculum designed, repository structured, site builds, `AGENTS.md` in place. *(This iteration.)* |
| M1 | **I can trace a request through the kernel and the network** | 1 | P1.1–P1.3 done with failure tests; a written trace of a Go→Go HTTP call naming every syscall, socket state, and timeout; Stage 1 grand checkpoint passed (connection-exhaustion incident). |
| M2 | **I can predict the Go runtime and write correct concurrent code** | 2 | Go Runtime Lab report with measurements; P1.4, P1.5, P2.1 done; a service with a clean shutdown proven by test; Stage 2 grand checkpoint passed (goroutine leak + GC pressure incident, plus a code review). |
| M3 | **I understand how data becomes durable and how databases execute queries** | 3 | `minikv` (P2.2 + P2.3) survives crash injection; measured amplification report; a PostgreSQL `EXPLAIN` investigation write-up; P1.6 and P2.5 done; Stage 3 grand checkpoint passed (slow query + lock contention + stampede incident, plus a capacity plan). |
| M4 | **I can design and build a replicated, consensus-backed service** | 4 | P2.6, P3.1 with linearizability checker, P3.2 Raft passing the simulation suite, P3.3, P3.4, P2.7, P3.5 done; Stage 4 grand checkpoint passed (Jepsen-style anomaly hunt + duplicate-side-effects incident). |
| M5 | **I can see, diagnose, harden, and verify a system** | 5 | All projects instrumented; performance reports with before/after numbers; chaos experiments with hypotheses and results; P3.6 harness running Raft; Stage 5 grand checkpoint passed (the p99 incident, end to end). |
| M6 | **I can design and operate large-scale systems under constraints** | 6 | A portfolio of at least ten system designs following the method, each with "what breaks this"; P4.2 hardened; zero-downtime migration and rolling-upgrade exercises done; Stage 6 grand checkpoint passed (timed design at three scales + a deploy-gone-wrong incident). |
| M7 | **Graduation** | 7 | Capstone complete with design docs, ADRs, load/chaos reports, and retrospective; the [graduation assessments](./06-graduation.md) passed. |

## Grand checkpoints

Each grand checkpoint is written when its stage is complete, so that it tests exactly what was taught. The themes are fixed now so the modules can build toward them. Those with a link are written:

- **[Stage 1](../03-networking/19-grand-checkpoint-stage-1.md):** *A service's p99 latency climbs over an hour after each deploy and recovers on restart. `ss` shows thousands of connections in `CLOSE_WAIT`.* Diagnose from OS and network evidence; explain the mechanism; propose the fix and the test that would have caught it.
- **[Stage 2](../06-go-production/17-grand-checkpoint-stage-2.md):** *Memory grows without bound under load; CPU is 40% GC; a goroutine profile shows 80k goroutines blocked on the same channel receive.* Diagnose, explain the runtime behavior, fix, and prove the fix with a benchmark and a test. Then review a flawed PR that introduces a similar bug.
- **Stage 3:** *A nightly job doubles database latency for everyone; a cache node restarts and the database falls over; a query that was fast last month is now slow.* Three sub-incidents, one investigation each, plus a capacity plan for 10× traffic.
- **Stage 4:** *Customers report duplicate charges; a replicated store occasionally returns stale values after failover; a consumer group rebalance takes the pipeline down for four minutes.* Find the anomalies in provided histories and logs; explain what guarantee was assumed and what was actually provided; redesign.
- **Stage 5:** *You operate a service at 100k req/s. p99 goes from 80 ms to 2 s. Nothing was deployed.* Full incident: what you look at first, in what order, and why; what the traces and profiles show; the fix; the postmortem; the tests and alerts that follow.
- **Stage 6:** *Design a payments ledger at 1k, 100k, and 10M transactions per day, in 45 minutes each, then plan the migration from the first design to the second without downtime.* Followed by a deploy-gone-wrong incident on a canary.
- **Stage 7:** the [graduation assessments](./06-graduation.md).

## Tracking

Milestone status is recorded in the [Knowledge Map](./08-knowledge-map.md). A milestone is marked complete only when every piece of evidence exists in the repository (code, report, or notes) and the grand checkpoint has been attempted and reviewed.
