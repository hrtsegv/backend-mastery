---
slug: /
title: Start here
sidebar_label: Start here
sidebar_position: 0
description: What this curriculum is, how it is organized, and how to work through it.
---

# Backend Engineering Mastery

This is an advanced, incrementally built curriculum for an experienced backend engineer whose primary language is Go and who wants to become exceptionally strong at backend engineering, distributed systems, storage, performance, reliability, and the engineering judgment behind large-scale systems.

It is organized around **engineering problems and mental models**, not tools. Redis, Kafka, PostgreSQL, Kubernetes and friends show up constantly, but always as *concrete implementations of an idea*, never as the subject.

The end goal is a single capability:

> Look at a complex backend system, understand what is happening underneath it, reason about its behavior under load and failure, identify its weaknesses, design improvements, implement those improvements in Go, measure the result, and explain the engineering decisions.

Everything in this book is designed around that outcome.

## Who this is for

You already build production Go services. You know HTTP, SQL, queues, caches, containers, gRPC, and how to debug a live system. What you want is the layer *underneath* the tools: why they exist, how they work internally, where they break, and how experienced engineers reason about them.

Familiar material is treated accordingly: the baseline is established in a paragraph, then the chapter goes straight into internals, trade-offs, failure modes, and scale.

## How the curriculum is organized

Twenty-three modules, grouped into seven stages of increasing difficulty. Each module is a directory in the sidebar; each has a landing page stating what you should be able to do at the end.

| Stage | Theme | Modules |
|---|---|---|
| 1 | Strong backend foundations | 01 Engineering Foundations · 02 Operating Systems · 03 Networking |
| 2 | Advanced backend engineering (Go) | 04 Go Runtime · 05 Go Concurrency · 06 Go Production Engineering |
| 3 | Systems engineering | 07 Storage Engines · 08 Databases · 09 Caching · 10 Scalability & Load |
| 4 | Distributed systems | 11 Distributed Foundations · 12 Replication & Consistency · 13 Consensus & Coordination · 14 Messaging & Event-Driven Systems |
| 5 | Performance and reliability | 15 Observability · 16 Performance Engineering · 17 Reliability Engineering · 18 Testing & Verification |
| 6 | Large-scale architecture | 19 Security · 20 System Design · 21 Production Engineering |
| 7 | Expert-level engineering judgment | 22 Advanced Projects & Capstone · 23 Expert Practice |

The full plan, with outcomes per module, is in the [Roadmap](./01-roadmap.md). Prerequisite relationships are drawn in the [Dependency Graph](./02-dependency-graph.md). The recommended order is the numeric order; the dependency graph tells you what you can safely reorder.

## How a chapter works

Chapters are not passive. Wherever practical, a chapter follows this loop:

**Concept → Example → Reasoning → Implementation → Experiment → Exercise → Reflection**

Concretely, expect these recurring elements:

- **Predict first.** Before an explanation, a short prompt asks you to predict behavior. Write your prediction down (in `notes/`) before reading on. Being wrong here is the point.
- **The question framework.** For every important mechanism: Why does this exist? What problem does it solve? What does it assume? What does it cost? What happens when it fails? At 10× scale? At 100× scale? Under partial failure? What are the alternatives? When should you *not* use it?
- **What breaks this design?** Architecture chapters end by attacking their own design: bottlenecks, failure modes, scaling limits, consistency problems, operational and cost problems — and how the design would evolve.
- **Experiments.** Small, runnable Go programs or shell sessions that let you *observe* the claim (with `strace`, `pprof`, `tcpdump`, `EXPLAIN ANALYZE`, ...). Run them. Change a variable. Record what you see.
- **Exercises.** Design exercises, debugging exercises (deliberately flawed code to diagnose), estimation exercises with real numbers, performance exercises, failure-injection exercises, and code-review exercises.
- **Interview perspective.** Where relevant: what a strong interviewer asks, what a weak answer looks like, what a strong answer demonstrates, common traps, likely follow-ups.
- **Checkpoints.** End-of-module scenarios ("p99 went from 80 ms to 2 s at 100k req/s — what do you investigate?"). Each has an *Attempt first* section. Do not open the solution until you have written your own answer.

## Conventions used throughout

**Claims about system behavior are tagged** so you always know how much weight they can bear:

| Tag | Meaning |
|---|---|
| **[Guaranteed]** | Specified behavior you can build on (spec, documented contract, language memory model). |
| **[Implementation detail]** | True of a specific version/implementation; may change; do not depend on it without a test. |
| **[Common practice]** | What the industry usually does; a convention, not a law. |
| **[Approximation]** | A simplified model that is useful for reasoning but wrong in the corners. |

**Module status badges** on landing pages: <span class="status status--planned">planned</span> · <span class="status status--drafting">drafting</span> · <span class="status status--draft">draft</span> · <span class="status status--reviewed">reviewed</span> · <span class="status status--stable">stable</span>.

*Draft* means that a module is complete and has been checked, but nobody has worked through all of it yet. You can rely on it, and you're among the first.

**Cargo-cult labels.** When a practice is discussed, it is classified: a *useful abstraction*, an *implementation detail*, a *convention*, a *historical artifact*, a *trade-off*, a *workaround*, or a *production pattern*. The goal is to understand why the industry does something, not to memorize that it does.

**Numbers.** Latency, throughput, and capacity are discussed with real numbers (50k req/s, 20 ms p50, 8 cores, 10 GbE, ...). Estimation is a recurring skill, not a one-off chapter.

## Projects

Every module with a project introduces it *when the theory makes it meaningful*. Projects are catalogued in [Projects](./03-projects.md) and progress from deep fundamentals (TCP/HTTP servers, pools, caches) through infrastructure (WAL, LSM store, job queue, service discovery) to distributed systems (replicated KV, Raft, locks, stream processing) and finally the [Capstone](./05-capstone.md).

Every project page answers: *Why are we building this? What does it teach? What are we deliberately not implementing? What assumptions are we making? What would break at larger scale? How could it evolve?*

Project code lives in `projects/` in the repository, separate from the curriculum text.

## Tracking your progress

- [Milestones](./04-milestones.md) — what you can show at the end of each of the seven stages.
- [Knowledge Map](./08-knowledge-map.md) — a living record of what has been learned, what is in progress, what depends on what, projects completed, skills demonstrated, and weak areas discovered. Update it as you go.
- [Engineering Checklist](./09-engineering-checklist.md) — the questions you should ask automatically when designing or reviewing a system. It grows with the curriculum.
- [Graduation](./06-graduation.md) — what finishing actually means, and how it is assessed.
- [Where you will struggle](./07-challenges.md) — the areas expected to be hardest, so you can budget effort honestly.

Keep private notes — checkpoint attempts, predictions, journal — in `notes/` (git ignores that directory).

## Lab environment

You will need: Go (1.26+), Docker, a Linux environment for OS and networking experiments (several use `strace`, `perf`, `ss`, `tcpdump` and cgroups; on Windows, WSL2 is fine), PostgreSQL (via Docker), and a load generator (`k6`, `vegeta`, or `oha`). Module 01 has a chapter dedicated to setting up and using the lab correctly.

## Start

Begin with the [Roadmap](./01-roadmap.md), then Module [01 · Engineering Foundations](../01-engineering-foundations/index.md).
