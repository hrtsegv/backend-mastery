---
title: "01 · Engineering Foundations"
description: How to think before what to think about — the reasoning tools every later module assumes.
---

# 01 · Engineering Foundations

<span class="status status--draft">draft</span> · Stage 1 · Size S · Prerequisites: none

## Why this module exists

Most of what separates a strong backend engineer from an ordinary one is not knowledge of a particular system but a small set of reasoning habits: asking *why* before *how*, estimating before designing, thinking in distributions rather than averages, thinking about failure before the happy path, and measuring instead of guessing. This module makes those habits explicit so that every later chapter can rely on them without re-explaining them.

It is short on purpose. It is also the one module that cannot be skipped.

## You should be able to

By the end of this module:

- Apply the **question framework** to any mechanism without prompting: why does it exist, what problem does it solve, what does it assume, what does it cost, what happens when it fails, at 10×, at 100×, under partial failure, what are the alternatives, when not to use it.
- Quote the important **latency numbers** (cache, memory, SSD, disk, same-zone and cross-region round trips) within a factor of two or three, and reason about their consequences — and know which ones you have measured yourself.
- **Estimate** QPS, storage, bandwidth, memory, and cost for a described system within an order of magnitude, with stated assumptions, error bars, and the dominant assumption named.
- Use **Little's Law** to relate concurrency, throughput, and latency; compute utilization; explain why latency rises as 1/(1−ρ) and why 80% is the practical ceiling; recognize an unstable system and a metastable one.
- Explain what **p50/p95/p99/p99.9** mean, why the mean hides problems, why fan-out turns a backend's p99 into the user's p50, and why percentiles cannot be averaged.
- Practice **failure-first reasoning**: build the failure table (before / after / slow / retried / dies here) for a side-effecting flow, make side effects idempotent, and know what a lease and a fencing token do and do not guarantee.
- Write a **decision record** in ten minutes: constraints with numbers → options with costs → decision → consequences → revisit triggers; classify any practice as abstraction, implementation detail, convention, historical artifact, trade-off, workaround, or production pattern.
- **Read an unfamiliar codebase** with a bounded method — entry points, one path, the central structure and its invariants, the transitions, tests, history — and write the half-page note.
- Run a **trustworthy measurement**: `b.Loop()`, `-count`, `benchstat`, a recorded environment, a profile, and a written result that says what was not shown.

## Chapters

1. [Reasoning over tools](./01-reasoning-over-tools.md) — what the curriculum optimizes for; the ten questions applied to a queue between two services; how to work through the material; claim tags; what a strong answer looks like.
2. [Numbers every backend engineer should know](./02-numbers-you-should-know.md) — the latency and throughput ladder, measured on this machine (with a surprise about DRAM), and the design rules that fall out of the ratios.
3. [Estimation](./03-estimation.md) — the method, the constants, four worked examples (an event pipeline, a fleet, a cache, a bill), error propagation, and the dominant-assumption habit.
4. [Little's Law and the shape of queues](./04-littles-law-and-queues.md) — L = λW, utilization, the 1/(1−ρ) curve, variance, multi-server effects, open vs. closed systems, and what happens past saturation; with a simulator.
5. [Latency is a distribution](./05-latency-is-a-distribution.md) — why the mean lies, percentiles, the tail at scale (1 − 0.99ᴺ), why percentiles cannot be averaged, and where the tail comes from; with an experiment.
6. [Failure first](./06-failure-first.md) — partial failure and the timeout ambiguity; a job that must run once an hour on twenty instances, derived from its failures into a lease with fencing and idempotent side effects; the failure-table method.
7. [Trade-off reasoning](./07-trade-off-reasoning.md) — the shape of a decision, reversibility, a ten-minute decision record with a worked example, the cargo-cult taxonomy, and how to disagree with a best practice.
8. [Reading large codebases](./08-reading-large-codebases.md) — the ten-step method and two expeditions: `sync.Once` and `singleflight`, read for their invariants, transitions, and production worries.
9. [The lab](./09-the-lab.md) — the toolchain (Go, WSL2, Docker, Linux tracing tools, open-loop load generators), ten rules of experiment hygiene, six verification steps with real output, and how to record a result.
10. [Checkpoint](./10-checkpoint.md) — six scenarios: an estimation twist, a campaign that overloads a service, a dashboard that averages percentiles, an upload flow to make failure-safe, a caching decision record, and an incident investigation graded on order.

## Experiments

Runnable from `projects/labs`:

- `01-foundations/ladder` — the latency ladder on your hardware (Chapter 2).
- `01-foundations/queuesim` — queueing delay vs. utilization for M/M/1, M/D/1, M/M/8 (Chapter 4).
- `01-foundations/tail` — a mixture distribution, fan-out amplification, and the averaged-percentiles trap (Chapter 5).
- `01-foundations/labcheck` — the benchmark, `benchstat`, and profile walkthrough (Chapter 9).
- `01-foundations/racy` — a deliberate data race for the race detector (Chapter 9).

No project. The lease runner from Chapter 6 is an implementation exercise that is reused in the durable job queue ([Module 14](../14-messaging/14-project-job-queue.md)).

## Source expedition

`sync.Once` and `golang.org/x/sync/singleflight`, in Chapter 8: why `Once` cannot be a single compare-and-swap; how `singleflight` carries a leader's result — including its panic — to every follower; and why a hung leader hangs them all.

## Interview perspective

Estimation, queueing intuition, and distributions appear in nearly every system-design interview; the failure-first derivation is the answer to "how would you make sure this runs once"; the decision-record shape is the answer to "why did you choose X". Each chapter's interview section says what strong and weak answers look like.

## Checkpoint

[Six parts, about three hours](./10-checkpoint.md): attempt first, then compare. Strong on four or more: proceed to [Module 02](../02-operating-systems/index.md).
