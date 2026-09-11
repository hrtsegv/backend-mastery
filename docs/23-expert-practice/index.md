---
title: "23 · Expert Practice"
description: Engineering judgment, code and design review as skills, the index of source-code expeditions, grand multi-domain checkpoints, interview synthesis, the graduation review, and where to go next.
---

# 23 · Expert Practice

<span class="status status--planned">planned</span> · Stage 7 · Size L · Prerequisites: [22](../22-advanced-projects/index.md)

## Why this module exists

Knowledge of mechanisms and the ability to build systems are necessary and not sufficient. What distinguishes the strongest engineers is judgment: knowing what *not* to build, seeing the flaw in a design before it is built, reviewing code for what matters, explaining a decision to an executive and to a new graduate, reading an unfamiliar codebase and finding the invariant in an afternoon, and staying calm and systematic in an incident that spans six subsystems.

This module practices those skills deliberately, integrates everything into cross-domain checkpoints, prepares for the kinds of conversations strong companies use to evaluate senior engineers, and ends with the graduation assessments.

## You should be able to

- Evaluate code and designs on coupling, cohesion, dependency direction, abstraction timing, error handling, testability, and operability; recognize premature abstraction and pattern cargo-culting; argue for the simpler design.
- Model technical debt as a decision with interest, and prioritize paying it down.
- Review a PR for what matters (correctness, concurrency, failure handling, operability, compatibility) and communicate constructively; find planted bugs in realistic PRs.
- Write and defend an ADR; present a design review to different audiences; disagree productively.
- Read an unfamiliar large codebase with a method and produce a written subsystem analysis in a bounded time.
- Handle multi-domain incidents systematically.
- Perform strongly in system-design, debugging, concurrency, database, networking, distributed-systems, and performance interviews — as a consequence of understanding, not rehearsal.
- Pass the graduation assessments.

## Planned chapters

1. **Engineering judgment** — evaluating designs and code; coupling, cohesion, dependency direction; abstraction timing; when *not* to use patterns, queues, caches, microservices, consensus; simplicity as a discipline; API stability and compatibility as promises; technical debt as a model.
2. **Code review as a skill** — what to look for and in what order, how to communicate, review exercises on realistic flawed PRs (concurrency, failure handling, compatibility, security).
3. **Design review and ADRs** — writing decisions, presenting to engineers and non-engineers, defending and changing your mind; exercises on designs with hidden flaws.
4. **Source-code expeditions: the index** — the expeditions from every module gathered with their questions and answers, plus new ones: the Go runtime's GC pacer, `net/http`'s HTTP/2 server, `grpc-go`'s load balancing, PostgreSQL's planner entry points, Redis's event loop, Kafka's replica fetcher, NATS's JetStream stream store, etcd's MVCC store.
5. **Reading an unfamiliar codebase** — the method applied under time pressure to a system not covered in the curriculum; producing the written analysis.
6. **Grand checkpoints** — multi-domain incidents drawn from all stages (for example the p99 incident at 100k req/s across gateway, cache, database, and queue), with evidence packs and rubrics.
7. **Interview synthesis** — the perspectives from every module gathered; drills for system design, debugging, concurrency, databases, networking, distributed systems, performance; what strong interviewers look for; the anti-patterns.
8. **Graduation review** — the seven assessments, the portfolio check, and the knowledge-map audit.
9. **Beyond** — a curated reading list (papers, books, engineering blogs, source trees), a practice cadence, and how to keep the knowledge map alive.

## Projects

No new code. Deliverables are reviews, analyses, ADRs, incident write-ups, and the graduation artifacts.

## Interview perspective

This module consolidates every module's interview perspective into drills, and adds the meta-skill: communicating reasoning clearly under time pressure without performing.

## Checkpoint

The [graduation assessments](../00-orientation/06-graduation.md).
