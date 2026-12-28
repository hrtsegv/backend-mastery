---
title: "Project: Performance pass"
sidebar_label: "Project: Performance pass"
description: "Five investigations into programs that you've built yourself: a question, a prediction, a measurement, one change, and a report that also contains what didn't work. At least one hypothesis has to turn out wrong."
---

# Project: Performance pass

**Module:** 16 · Performance Engineering · **Level:** 3 · **Builds on:** P1.3, P1.6, P2.3, P2.7 and P3.1, as far as you've built them · **Code:** in the projects themselves, plus one report for each

Like the [instrumentation pass](../15-observability/11-project-instrumentation-pass.md), this project has no number, because it creates no new system. If you've built only two of the five, take these two, and come back later for the others.

## Why are we building this?

In the labs of this module, the fault was put there on purpose, and somebody knew the answer. In your own projects, nobody knows it. You have opinions about them, though: you wrote them, and you "know" where they're slow.

The purpose of this project is to find out how good these opinions are. So you write each one down *before* you measure. **At least one of your hypotheses must turn out to be wrong, and it belongs in the report.** If all five are right, you've chosen questions whose answers you already knew.

## What concepts does it teach?

- **Asking a question that a number can answer.** "Make it faster" isn't one.
- **Predicting**, with a calculation from known quantities, before you measure.
- **A baseline that you can repeat.** Most of the time in this project goes into this, and that's normal.
- **Changing one thing**, and taking it back if it brings nothing.
- **Stopping.** When is it good enough?
- **Writing**, so that somebody who wasn't there can check it.

## What are we deliberately NOT implementing?

- **No rewrite.** Whoever replaces the storage engine has a new project, and no comparison.
- **No new features**, even if they'd be fast.
- **No competition with existing products.** The comparison is with your own version from yesterday. How far away `otter` or `pebble` is may be interesting, but it's a side note.
- **No optimization without a goal.** If a project already reaches its goal, the report says so and ends there.

## What assumptions are we making?

- One computer. So load generator and program share the processor, and you state that.
- The computer is quiet, runs on mains power, and its clock is stable. **Check that** and don't believe it ([Chapter 10](./10-regression-testing.md)).
- The tests of the projects are green, including with `-race`. An optimization on top of a bug can't be judged.

## What would break at larger scale?

- **One person looks for the fault by hand**: works for five programs, not for two hundred. There, continuous profiles and gates in CI take over.
- **The load is invented.** In a company, you'd have recorded traffic. Here, you decide what is "realistic", and that's the weakest point of every one of your reports. Name it.

## How could we evolve it?

- [Module 17](../17-reliability/02-error-budgets.md) turns the goals into promises (SLOs), and decides when performance is more important than features.
- [P4.1 in Module 22](../22-advanced-projects/03-metrics-taking-in.md) needs all of it again: a metrics database lives on layout, compression and few allocations.
- The benchmarks from this project remain as a gate in CI.

---

## Specification

### Five investigations

Each row is a suspicion that sounds good. Some of them are wrong. Decide for yourself which one you believe, or replace it with one of your own.

| Project | The goal | A suspicion | How it could be refuted |
|---|---|---|---|
| **P1.3** [connection pool](../03-networking/17-project-connection-pool.md) | `Get` and `Put` on a full pool cost less than 1 µs with 16 goroutines | "The mutex is the bottleneck, I need shards" | the mutex profile, in relation to the duration of *one use* of a connection |
| **P1.6** [in-memory cache](../09-caching/10-project-in-memory-cache.md) | a million entries increase the collector's share by less than 5 points | "Pointers in the entries cost more than the lookup" | CPU per operation with and without a live heap, `gcBgMarkWorker` |
| **P2.3** [`minikv`](../07-storage-engines/12-project-minikv.md) | p99 of `Get` below 1 ms during a compaction | "The disk is the reason" | the same with all data in the page cache; block profile; execution trace |
| **P2.7** [job queue](../14-messaging/14-project-job-queue.md) | 5,000 jobs per second through the whole path | "The database is too slow" | number of round trips and commits per job × their duration |
| **P3.1** [replicated KV](../12-replication-and-consistency/12-project-replicated-kv.md) | p99 of a quorum write below twice the p50 | "One slow follower raises the p99" | tail calculation for 2 of 3; delay one follower on purpose |

The goals are suggestions as well. Adapt them to your computer *before* the first measurement, and then no more.

### Guarantees

| Guarantee | Condition | Verified by |
|---|---|---|
| The program still does the same | after every change | the project's existing tests, with `-race` |
| The guarantees of the project still hold | especially after changes to locks, `fsync` and pools | its crash and race tests, repeated 100 times |
| The baseline can be repeated | two series on two different days, or before and after a restart | the medians differ by less than the improvement that you claim |
| Every improvement is larger than the noise | at least 10 runs, alternating between old and new | `benchstat`, or the median of the ratios |
| The gain remains | a gate in CI | `TestAllocs_…`, or a counter of round trips or system calls |

### Non-goals

A table with 30 microbenchmarks. One question for each project, answered completely, is worth more.

## Design

### The course of one investigation

```mermaid
flowchart TD
    G["goal and load<br/>one sentence, one number"] --> B["baseline<br/>10 runs, noise known"]
    B --> P["prediction<br/>where does the time go?"]
    P --> M["measure<br/>profile, trace, counters"]
    M --> H["hypothesis<br/>if it's X, then Y must change by Z"]
    H --> C["one change"]
    C --> V{"larger than<br/>the noise?"}
    V -- no --> R["take it back<br/>write it down"]
    R --> H
    V -- yes --> T{"goal<br/>reached?"}
    T -- no --> M
    T -- yes --> S["gate in CI, report, stop"]
```

The sentence in the middle is the most important one: **"if it's X, then Y must change by Z."** It has to contain a number. Without it, any result will look like a confirmation afterwards.

### Ceiling before change

Before you change anything, find out how much there is to gain *at most*. Replace the suspicious part by nothing: an empty function, a `sync.Mutex` removed (in a test with one goroutine), a disk in memory. If the result is only 5% better, the matter is closed, and you've saved yourself a week. This cheap experiment is missing in most investigations.

### The report

One file, `PERFORMANCE.md`, for each project, two pages at most:

```markdown
# <Project>: <question as a sentence>

**Result.** One sentence with a number and its uncertainty. What it means for a user of the library.
**Setting.** Computer, OS, Go version, power supply, load (open/closed), size of the data, duration.
**Baseline.** p50, p99, CPU per operation, B/op, allocs/op. Spread over 10 runs.
**Where the time goes.** Predicted, next to measured.
**Tried.**
| # | Hypothesis, with a number | Change | Before → after | Verdict |
**What didn't work, and why.** At least one paragraph.
**What it costs.** More memory? Harder to read? A guarantee weaker?
**Not examined.** What a reader could otherwise wrongly conclude.
```

"What it costs" is mandatory. An optimization without a price is rare. Usually, somebody just hasn't looked.

## Build guide

### Milestone 1: one honest baseline

Take the project that you know best. Write the load as a program that can be repeated: with a fixed random seed, fixed data, and an open load where there are requests ([Chapter 2](./02-load-testing.md)). Run it ten times. How far apart are the results?

Improve the measurement until the spread is smaller than the effect that you want to see. Typical causes: a run that's too short, a cold cache, a computer on battery, a browser in the background.

### Milestone 2: predict, then look

Estimate the share of each part on paper, with numbers from [Module 01](../01-engineering-foundations/02-numbers-you-should-know.md) and your earlier reports. Only then open the profile. Where are you off by more than a factor of 2? This list is the actual gain of the project. In a year, it will have made you better at estimating.

### Milestone 3: the first investigation

Go through the diagram completely, including gate and report. Then have somebody read it, with one task: "find a different explanation for this result".

### Milestone 4: four more

Now it goes faster. Take care that the five don't have the same answer. If you've reduced allocations in all of them, you've looked with only one tool.

A hint about P2.3 and P2.7: CPU profiles won't help you much there. What they wait for is on the disk or on the other side of a connection ([Chapter 9](./09-round-trips.md)).

### Milestone 5: the gates

For each improvement, one test that keeps it. If possible, count something that doesn't vary: allocations, bytes, round trips, `fsync` calls, comparisons ([Chapter 10](./10-regression-testing.md)). Then take the optimization back for a moment. Does the test turn red?

### Milestone 6: the summary

One page about all five: which kinds of hypotheses were wrong? Were you too optimistic about locks, about the disk, about the collector? Which measurement would have saved you the most time, if you'd done it first?

## Testing

- The project's own tests before *and* after each change. For P2.3, P2.7 and P3.1 also the crash tests: the easiest way to make a storage engine faster is to leave out an `fsync`.
- `go test -race` with real parallelism. A pool that returns a buffer too early only shows up there.
- For every optimized function, one test that compares it with the *simple* version on random input. Keep the simple version in the test file.

## Measurement

The reports are the measurement. In addition, one table over everything:

| Project | Goal | Before | After | Uncertainty | Hypotheses: right / wrong | Hours |
|---|---|---:|---:|---:|---:|---:|
| | | | | | | |

The last column is meant seriously. Divide the gain by it.

## Definition of done

- [ ] For each of your projects from the list, a `PERFORMANCE.md` with all the sections
- [ ] Every prediction was written down before the measurement (the Git history shows it)
- [ ] At least one hypothesis was wrong, and the report says how you noticed
- [ ] At least one change was taken back
- [ ] For every improvement: at least 10 alternating runs, and the uncertainty is stated
- [ ] For every improvement: a gate that turns red without it
- [ ] All the tests of the project are green, with `-race`, and the crash tests have been repeated
- [ ] No guarantee was weakened without it being in "What it costs"
- [ ] One person has read a report and looked for a different explanation
- [ ] The summary page

## Extensions

- **PGO** for one of the services, with a profile from your own load test ([Chapter 4](./04-cpu-profiling.md#let-the-compiler-read-the-profile)). Predict the gain.
- **A second computer**: do your conclusions still hold there? The absolute numbers won't.
- **Somebody else's program.** Take an open-source library that you use, find a real bottleneck, and offer the maintainers the measurement. The report format is exactly the one that they'd want to see.

## Interview perspective

"Tell me about a performance problem that you've solved." Almost all the stories told in reply go in a straight line to a success. Yours has a turn: "I was sure that it was the mutex. The mutex profile showed 0.3%. In truth …" Say how you noticed, what you took back, and why you stopped where you did. That's more convincing than a factor of 10.
