---
title: "23 · Expert Practice"
description: Engineering judgment, code and design review as skills, the index of source-code expeditions, grand multi-domain checkpoints, interview synthesis, the graduation review, and where to go next.
---

# 23 · Expert Practice

<span class="status status--drafting">drafting</span> · Stage 7 · Size L · Prerequisites: [22](../22-advanced-projects/index.md)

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

## Part 1: judgment and reviews

1. [140 services, and a small change took a week](./01-engineering-judgment.md) — engineering judgment: what has to change together, abstractions that come too early, promises that can't be taken back, and debt as a calculation with interest.
2. [He asked whether he could remove two lines](./02-code-review.md) — code review: the order that finds expensive things, four questions for the heart of a change, three pull requests with ten planted bugs, and comments that help.
3. [Nobody asked what would happen if the letter was wrong](./03-design-review.md) — design review: an hour with a method, a design with six planted faults, a program that proves the worst ones, and how to explain, defend and change a decision.

One question runs through all three: **what isn't on the page?** The files that change together, the caller outside the diff, the day of the switch.

## Part 2: reading other people's systems

4. [At most 250 requests, and more were running](./04-source-expeditions.md) — source expeditions: the index of all expeditions in the book, sorted by five kinds of questions, and eight new ones with answers, from Go's garbage collector to etcd.
5. [25 attempts allowed, and it gave up after one](./05-unfamiliar-codebase.md) — an unfamiliar codebase: a cold read in one day with a timetable, predictions from reading, their proof with the real library, and a written analysis.

## Planned: Part 3

6. **Grand checkpoints** — multi-domain incidents drawn from all stages (for example the p99 incident at 100k req/s across gateway, cache, database, and queue), with evidence packs and rubrics.
7. **Interview synthesis** — the perspectives from every module gathered; drills for system design, debugging, concurrency, databases, networking, distributed systems, performance; what strong interviewers look for; the anti-patterns.
8. **Graduation review** — the seven assessments, the portfolio check, and the knowledge-map audit.
9. **Beyond** — a curated reading list (papers, books, engineering blogs, source trees), a practice cadence, and how to keep the knowledge map alive.

## Experiments

The labs are in `projects/labs/23-expert-practice`. Only `rescuelab` needs a server, PostgreSQL:

| Lab | Chapter | Answers |
|---|---|---|
| `togetherlab` | 1 | which files of a repository really change together, and where does the work happen? |
| `reviewlab` | 2 | are the ten findings in the three pull requests true? |
| `cardlab` | 3 | in which order of events does the design with the gift cards fail? |
| `rescuelab` | 5 | what does the job queue River do when a worker dies, or is only slow? |

The first three count, test or try everything, and don't measure time, so the computer doesn't matter. `rescuelab` waits for real time limits: Linux 6.8, Go 1.26.6, PostgreSQL 18.7, River v0.51.3.

## Projects

No new project. Deliverables are reviews, analyses, ADRs, incident write-ups, and the graduation artifacts.

## Interview perspective

This module consolidates every module's interview perspective into drills, and adds the meta-skill: communicating reasoning clearly under time pressure without performing.

## Checkpoint

The [graduation assessments](../00-orientation/06-graduation.md).
