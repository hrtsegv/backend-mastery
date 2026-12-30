---
title: Graduation
description: What successfully completing this curriculum means, and how it is assessed.
---

# Graduation

Finishing this curriculum does not mean having read every page. It means being able to do one thing reliably:

> Look at a complex backend system, understand what is happening underneath it, reason about its behavior under load and failure, identify its weaknesses, design improvements, implement those improvements in Go, measure the result, and explain the engineering decisions.

Graduation is assessed against that sentence, clause by clause.

## The graduation assessments

Seven assessments, each producing an artifact that would survive scrutiny from a strong senior or staff engineer. They are taken at the end of Module 23 and are designed to be uncomfortable. [Module 23, Chapter 8](../23-expert-practice/08-graduation-review.md) has a calendar, the material and the solutions.

### 1. Cold read of an unfamiliar codebase

*Understand what is happening underneath it.*

You are given a large, unfamiliar open-source backend system you have not studied in this curriculum (for example: Vitess, CockroachDB's KV layer, Temporal, NATS server internals, or Prometheus's TSDB). In a bounded time (one working day), produce a written analysis of one subsystem: its responsibilities, its data flow, its concurrency model, its persistence and failure handling, where its invariants are enforced, and three things you would worry about in production. Cite file paths and functions.

**Passing:** a reviewer who knows the codebase agrees the analysis is accurate and that the three worries are real.

### 2. Behavior under load and failure

*Reason about its behavior under load and failure.*

Given a system description with numbers (topology, traffic, dependency latencies, replication settings), answer: what saturates first and at what load; what the latency distribution looks like at 50%, 80%, 95% utilization; what happens when each dependency fails, is slow, or is partitioned; what happens during a deploy; what the retry behavior does to the system in each case. Numbers are required; hand-waving is a fail.

**Passing:** predictions are quantitatively defensible and the failure analysis covers partial failure, not just total failure.

### 3. Design under constraints, at three scales

*Identify its weaknesses, design improvements.*

A timed system-design exercise (45 minutes each) at three scales, following the method from Module 20, followed by a "what breaks this design" attack on your own result and a migration plan between the scales. At least one scale must force a consistency trade-off and at least one must force a cost trade-off.

**Passing:** the design is justified from constraints, alternatives are genuinely considered, failure modes are named before the reviewer names them, and the migration plan is executable without downtime.

### 4. Implement, measure, explain

*Implement those improvements in Go, measure the result.*

Take a real performance or reliability weakness in one of your own projects (or the capstone), write a hypothesis, fix it, and produce a report with before/after measurements that a skeptic would accept: correct load model, percentiles not averages, enough runs to be meaningful, and a statement of what was *not* improved.

**Passing:** the measurement methodology is sound and the improvement is real and explained mechanistically.

### 5. Incident simulation

*Reason about behavior under failure* — live.

A multi-domain production incident (one that you haven't seen: [Chapter 8 of Module 23](../23-expert-practice/08-graduation-review.md#assessment-5-the-incident) says where to get one) run interactively: you ask for evidence, you are given evidence, you narrow the search, you mitigate, you explain the mechanism, and you write the postmortem with action items.

**Passing:** the investigation order is systematic (symptom → subsystem → mechanism), mitigation precedes root-causing when appropriate, and the postmortem's action items would actually prevent recurrence.

### 6. Capstone defense

*Explain the engineering decisions.*

A 60-minute design review of the capstone by a skeptical reviewer, including: why the major architectural choices were made and what was rejected; the exact guarantees and their boundaries; what chaos testing broke and what changed; the measured performance and its limits; what the system cannot do and what it would take. Followed by 15 minutes of "what if we changed this requirement".

**Passing:** every guarantee claimed is backed by a test, every number by a measurement, and every decision by a stated trade-off.

### 7. Code and design review

*Engineering judgment.*

Review a substantial PR (several hundred lines, with several real bugs, one subtle concurrency issue, and one design problem) and a design document (with a hidden consistency flaw and an operational trap). Produce review comments as you would for a colleague.

**Passing:** all planted issues found, no false alarms that would waste the author's time, and feedback that is constructive and prioritized.

## Portfolio

In addition to the assessments, graduation requires the portfolio to exist in the repository:

- All Level 1–3 projects with tests, failure-injection tests, and measurements.
- The capstone with its design doc, ADR index, load and chaos reports, runbooks, and retrospective.
- At least ten system designs following the Module 20 method, each with a "what breaks this" section.
- Performance reports from the Module 16 pass.
- The [Knowledge Map](./08-knowledge-map.md) with no core concept marked as weak, and the [Engineering Checklist](./09-engineering-checklist.md) grown by your own additions.

## What graduation does not mean

It does not mean you know every technology. It means that when you meet one you do not know, you can place it — what problem it solves, what it must be doing internally, what it costs, where it will break — within an hour of reading its documentation, and you can verify your model with an experiment. That is the skill; everything else is reference material.

## After graduation

Module 23 closes with a curated reading list (papers, books, engineering blogs, and source trees) and [a practice cadence](../23-expert-practice/09-beyond.md): an incident report and a design exercise each week, a paper each month, a source expedition each quarter. The knowledge map continues to be the tool for deciding where to go next.
