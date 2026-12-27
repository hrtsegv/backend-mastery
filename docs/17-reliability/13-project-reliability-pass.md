---
title: "Project: Reliability pass"
sidebar_label: "Project: Reliability pass"
description: "Your job queue, your replicated store and your Raft get promises, alerts, limits, runbooks, a proven restore, and a series of experiments whose results you've written down beforehand. At least two predictions have to turn out wrong."
---

# Project: Reliability pass

**Module:** 17 · Reliability Engineering · **Level:** 3 · **Builds on:** P2.7, P3.1 and P3.2, as far as you've built them · **Code:** in the projects themselves, plus one `RELIABILITY.md` for each

Like the [performance pass](../16-performance/12-project-performance-pass.md), this project has no number, because it creates no new system. If you've built only one of the three, take that one, and do it completely.

## Why are we building this?

Your three projects have tests, and they show that the *algorithm* is right: no job is lost, no confirmed write disappears, there's never more than one leader per term. None of these tests says whether somebody could *operate* the thing. How do you notice that it isn't working? What does it do if its disk becomes slow, and not broken? What do you do then, at 3 a.m., without having the code in your head?

You'll write down your answers *before* you try them. **At least two of your predictions must turn out wrong, and they belong in the report.** If all are right, you've asked questions whose answers you already knew.

## What concepts does it teach?

- **A promise that a user would understand**, for systems without a web page
- **Limits for everything that waits**, over the whole path and not for each function
- **Asking a system a question:** hypothesis, normal state, abort condition
- **Instructions that somebody else can carry out**
- **A restore that has happened**, and not one that's planned

## What are we deliberately NOT implementing?

- **No new functions**, and no new algorithm. If an experiment finds a bug in Raft, it's repaired. A better Raft isn't built.
- **No chaos platform.** The proxy from [`internal/fault`](./10-chaos-experiments.md#experiment), `kill`, and a few lines of Go are enough.
- **No second region.** You'll write the plan and calculate, but not build it.
- **No 99.99%.** Choose a goal that you can prove on one computer.

## What assumptions are we making?

- Everything runs on one computer. So "machine gone" is a killed process, and real correlated failures (power, network) don't occur. Name this in the report.
- The metrics from the [instrumentation pass](../15-observability/11-project-instrumentation-pass.md) exist. If they don't, build the few that your indicators need.
- The projects' own tests are green, including `-race`.

## What would break at larger scale?

- **You're the author, the operator and the person on call.** So your runbooks are tested by somebody who already knows the answer. That's why one other person has to carry out at least one of them.
- **The load is invented**, and so are the four weeks of the error budget. You can prove that the alerts *react* correctly, but not that the goal is right.

## How could we evolve it?

- [Module 18](../18-testing/13-project-simulation-harness.md) turns the experiments into tests that run with every change, with a simulated network, disk and clock.
- [Module 21](../21-production-engineering/12-project-deployment-pass.md) adds releases in steps, and with them the most frequent cause of incidents.
- The capstone gets the same treatment, with a larger table.

---

## Specification

### 1. Promises

For each project one or two indicators, in the form from [Chapter 1](./01-what-do-you-promise.md#write-it-down). Suggestions, which you should improve:

| Project | Indicator | Why not the obvious one? |
|---|---|---|
| **P2.7** [job queue](../14-messaging/14-project-job-queue.md) | share of the jobs that finished successfully within 30 s after they were due | "errors per job" is perfect if no job runs |
| **P3.1** [replicated KV](../12-replication-and-consistency/12-project-replicated-kv.md) | share of the writes confirmed within 100 ms; share of the reads not older than 1 s | "leader is up" says nothing about followers |
| **P3.2** [Raft](../13-consensus-and-coordination/13-project-raft.md) | share of the seconds in which a test write was committed | without a leader there are no requests, and so no errors |

Plus: two burn-rate alerts for each one ([Module 15](../15-observability/08-slo-alerting.md)), and a policy for the empty budget with at most eight lines.

### 2. Limits

A table for each project, with everything that waits for something:

| Place | Limit | What happens then | Whose budget does it come from? |
|---|---|---|---|
| `Enqueue` waits for the database | … | error to the caller, who may repeat it with the same key | the caller's context |
| Worker waits for the handler | … | | the lease |
| Follower's queue in the leader | … | | |
| … | | | |

Every channel, every pool, every network call and every `fsync` is in there. "No limit" is an allowed entry, if there's a reason next to it.

### 3. Experiments

At least six per project. These six are the start, and the last row is yours:

| Fault | How | The interesting question |
|---|---|---|
| The process is killed | `kill -9` | how long until everything's back to normal? |
| **The process is frozen** | `kill -STOP` for 20 s, then `-CONT` | what does it do when it *wakes up*? Does it still believe it's the leader, or that it holds the job? |
| The network is cut | proxy: silent, in *one* direction as well | who notices first, and who not at all? |
| **The disk is slow** | an `fsync` that takes 500 ms (a wrapper around the file) | does a slow disk look like a dead node? |
| A dependency is slow | proxy: delay | where do the requests pile up? |
| The clock jumps | an injected clock, ±1 h | what is compared with the time of day that should be a duration? |
| Your own | | the question that worries you the most |

For each one the five lines from [Chapter 10](./10-chaos-experiments.md#how-to-ask-a-question), and the hypothesis with a *number*: "Writes are refused for at most 600 ms, and after that, everything's normal."

### 4. Runbooks

One for each of the three most important kinds of fault per project, in the form of [Chapter 12](./12-operability-review.md#a-runbook-for-3-am). Suggestions: *the queue is growing*, *a follower is falling behind*, *no leader for more than 10 s*, *disk 90% full*, *a job kills every worker*.

### 5. A proven restore

For everything on disk: a program that makes a backup *during operation*, one that restores it in an empty directory, and one that checks the result. For P2.7, answer in writing: after going back by an hour, finished jobs appear as open. What does this mean for the handlers?

### Guarantees

| Guarantee | Verified by |
|---|---|
| Nothing waits without a limit | the experiment "silent": after its end, the number of goroutines is the same as before |
| No fault of *one* node lasts longer for users than you've written | the experiments, repeated 20 times. The worst value counts |
| After every fault, the system returns to normal **by itself** | the last column of the experiment table |
| Each alert fires in the experiment that it's meant for, and in no other | a table: experiments × alerts |
| The backup can be restored | a test in CI |

## Design

### The order

```mermaid
flowchart LR
    P["promise<br/>what's normal?"] --> L["limits<br/>on paper"]
    L --> H["hypotheses<br/>with numbers"]
    H --> X["experiments"]
    X --> F["repair"]
    F --> X
    X --> R["runbooks<br/>from what you had to do"]
    R --> S["somebody else<br/>carries one out"]
```

The promise comes first, because without it, there's no "normal" that an experiment could measure. The runbooks come late: write down what you *had to do* in the experiments, and not what you imagine.

### The report

`RELIABILITY.md`, three pages at most:

```markdown
# <Project>: what can you rely on?

**Promise.** Indicator, goal, and what it doesn't see.
**Needs.** To run, to start, to be repaired.
**Limits.** The table.
**Experiments.**
| Fault | Predicted | Worst of 20 | Normal after | Repaired by |
**Wrong predictions.** What did I believe, and why?
**What I accept.** Faults that aren't covered, each with a reason.
**Restore.** Date, size, duration, checked by.
**Runbooks.** Links, each with "last carried out by … on …".
```

"What I accept" is mandatory. A list without gaps hasn't been looked at closely.

## Build guide

### Milestone 1: the promise for P2.7

Start with the queue, because it has users. Build a small program that adds jobs at a constant rate and measures the indicator from the *outside*. It'll be your steady state for all experiments. Let it run for an hour without a fault. Is it really at 100%?

### Milestone 2: the limits on paper

Go through the code with one question: *who waits here, and until when?* Search for `<-`, `Lock()`, `Wait()`, `Dial`, `Sync()`, `Query`, and for `context.Background()`. Fill in the table *before* you change anything. Experience shows that at least two entries are "for ever".

### Milestone 3: hypotheses, then the first two experiments

Write down the numbers for all six. Then `kill -9` and `kill -STOP`. The second one is the more instructive. A frozen worker wakes up after 20 seconds, and its lease has been over for 10. A frozen leader wakes up, and there's a new one. What do both do in the *first* 50 milliseconds?

### Milestone 4: slow is worse than dead

The disk with an `fsync` of 500 ms. In Raft, it depends on whether you send heartbeats from the same goroutine that waits for the disk. If so, a slow disk causes elections, and the new leader may have a slow disk too. In the replicated KV store: does a *single* slow follower stop the leader, if its queue is full?

### Milestone 5: alerts and restore

Let all experiments run again, and note which alerts fire. An alert that never fires has never been tested. One that fires in every experiment tells you nothing.

### Milestone 6: runbooks, and somebody else

Write them from your notes. Then cause one of the three faults without saying which one, and have somebody find and repair it with the runbook. You watch and say nothing. Write down every place at which they stop.

### Milestone 7: the review

Go through the [24 questions](./12-operability-review.md#a-review-in-which-only-proofs-count) for one of the projects. Count the points before and after this project.

## Testing

- The projects' own tests after each repair, with `-race`. Timeouts change the order of things, and that's where hidden races appear.
- Each *repaired* fault becomes a normal test, with short times. The experiment finds it once, and the test keeps it away.
- **The way back counts.** Many tests end when the fault has been survived. Let them run until everything's normal again: the queue empty, all followers caught up, the number of goroutines as before.

## Measurement

| Project | Experiment | Users affected, predicted | Measured, median / worst | Back to normal | Alert after |
|---|---|---:|---:|---:|---:|
| | | | | | |

And one sum: if each of these faults happened once a month, how much of your budget would be used up? Is your goal still honest?

## Definition of done

- [ ] For each of your projects, a `RELIABILITY.md` with all the sections
- [ ] Every prediction has a number, and was written down before the experiment (the Git history shows it)
- [ ] At least two predictions were wrong, and the report explains why you'd believed them
- [ ] At least six experiments per project, among them *frozen*, *slow disk* and *silent*, each repeated 20 times
- [ ] After every experiment, the system returns to normal without help, or the runbook says what has to be done
- [ ] No entry "for ever" in the table of limits without a reason
- [ ] Each alert has fired in the right experiment
- [ ] A restore runs in CI and checks the content
- [ ] One runbook has been carried out by somebody else, and was corrected afterwards
- [ ] "What I accept" has at least three entries

## Extensions

- **Two faults at once.** A follower is dead, and now the disk of another one becomes slow. Predict it before you try it.
- **A real certificate.** Give P3.1 TLS with certificates that are valid for 10 minutes, and an automatic renewal. Let it run overnight.
- **An incident exercise.** Three people, the roles from [Chapter 11](./11-incidents.md#who-does-what), one fault that nobody but the organizer knows. Afterwards, write the report together.

## Interview perspective

"How do you know that your system is reliable?" Almost everybody answers with the *measures*: replication, retries, a circuit breaker. You can answer with *results*: "A frozen leader costs 1.1 seconds, I'd predicted 0.5, and this was the reason." The wrong prediction is the best part of the story, because it shows that you've really asked. And if somebody wants to know what your system doesn't survive, you have a list.
