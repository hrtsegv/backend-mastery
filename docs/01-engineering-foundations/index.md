---
title: "01 · Engineering Foundations"
description: How to think before what to think about — the reasoning tools every later module assumes.
---

# 01 · Engineering Foundations

<span class="status status--planned">planned</span> · Stage 1 · Size S · Prerequisites: none

## Why this module exists

Most of what separates a strong backend engineer from an ordinary one is not knowledge of a particular system but a small set of reasoning habits: asking *why* before *how*, estimating before designing, thinking in distributions rather than averages, thinking about failure before the happy path, and measuring instead of guessing. This module makes those habits explicit so that every later chapter can rely on them without re-explaining them.

It is short on purpose. It is also the one module that cannot be skipped.

## You should be able to

By the end of this module:

- Apply the **question framework** to any mechanism without prompting: why does it exist, what problem does it solve, what does it assume, what does it cost, what happens when it fails, at 10×, at 100×, under partial failure, what are the alternatives, when not to use it.
- Quote the important **latency numbers** (cache, memory, SSD, disk, same-DC and cross-region round trips) within a factor of two, and reason about their consequences.
- **Estimate** QPS, storage, bandwidth, memory, and cost for a described system within an order of magnitude, with stated assumptions and error bars.
- Use **Little's Law** to relate concurrency, throughput, and latency; explain why latency rises nonlinearly with utilization.
- Explain what **p50/p95/p99/p99.9** mean, why the mean hides problems, and why the tail dominates user experience under fan-out.
- Practice **failure-first reasoning**: given a design, enumerate what happens under timeouts, retries, partial failure, and overload before discussing the happy path.
- Write a one-page **trade-off analysis**: constraints → options → costs → decision → what would change the decision.
- Classify a practice as an abstraction, implementation detail, convention, historical artifact, trade-off, workaround, or production pattern — and say why.
- **Read a large unfamiliar codebase** with a method: entry points, data flow, invariants, tests, instrumentation.
- Run a **clean experiment**: one variable at a time, warm-up, repetitions, recorded environment, and a written result.

## Planned chapters

Tentative until written.

1. **What this curriculum optimizes for** — reasoning over tools; the question framework; how chapters are structured; how to use predict-first and attempt-first sections.
2. **Numbers every backend engineer should know** — the latency hierarchy from L1 cache to cross-region RTT, throughput and capacity numbers for common hardware, and how they change what designs are possible.
3. **Estimation** — powers of two, back-of-envelope method, QPS/storage/bandwidth/memory worked examples, propagating uncertainty, and the failure mode of precision without accuracy.
4. **Little's Law and the shape of queues** — concurrency = throughput × latency; utilization; why 80% is the practical ceiling; a first look at why latency explodes near saturation (deepened in Module 10).
5. **Latency is a distribution** — percentiles, histograms, why averages lie, tail latency, and a first look at fan-out amplification (deepened in Module 16).
6. **Failure first** — partial failure, timeouts, retries, and the habit of deriving mechanisms from what goes wrong; a worked example deriving coordination from "twenty instances all think they own the job".
7. **Trade-off reasoning** — constraints-driven decisions; the ADR-lite format; the cargo-cult taxonomy; how to disagree with a "best practice".
8. **Reading large codebases** — a method for unfamiliar systems; first expedition: `sync.Once` and `golang.org/x/sync/singleflight` as a warm-up in reading standard-library-quality code.
9. **The lab** — Go toolchain, Docker, a Linux environment (WSL2 on Windows), PostgreSQL, load generators, `strace`/`perf`/`ss`/`tcpdump`; experiment hygiene; how results are recorded in `notes/` and in project write-ups.
10. **Checkpoint** — estimation and queueing exercises, a trade-off write-up, and the first "what would you investigate" scenario.

## Projects and experiments

No project. Lab setup and a first set of measured experiments (a benchmark with `benchstat`, a CPU profile, a packet capture of a request) to prove the lab works.

## Interview perspective

Estimation and back-of-envelope reasoning appear in nearly every system-design interview; interviewers use them to see whether the candidate can turn requirements into numbers and numbers into constraints. The chapter on estimation includes the common traps (forgetting peak factors, mixing average and p99, ignoring replication overhead).

## Checkpoint

Written when the module is complete. Theme: an estimation problem with a twist in the assumptions, a queueing reasoning problem with numbers, and a first incident scenario evaluated purely on investigation *order*.
