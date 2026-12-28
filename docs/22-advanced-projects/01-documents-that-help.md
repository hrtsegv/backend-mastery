---
title: "Seven weeks of good work, and nothing fitted together"
sidebar_label: "Large projects and their documents"
description: "How a project of months stays in one piece: a thin version of everything in the first week, the riskiest part next, one page with the numbers that several parts share, and five short documents that each answer one question. With templates, a finished decision record, and a design with seven planted faults to review."
---

# Seven weeks of good work, and nothing fitted together

*This story is constructed.*

An engineer builds a metrics database in the evenings. The first four weeks go into the compression. It's a beauty, two bytes per sample. Then two weeks for the agent that collects the samples, with a queue on the disk that holds a whole day. In week seven, both meet for the first time.

The agent was cut off for three hours. Now it delivers what it kept. The store refuses all of it, because its blocks are closed after ten minutes, and the compression relies on that. The queue for a whole day is useless. So is a part of the compression.

Both parts were good, and both had tests. What was missing was *one number* that belongs to both: how late may a sample be? Nobody had decided it, so everybody had assumed something.

The projects in this module take weeks, and the capstone takes months. No single part of them is new to you. What's new is that they have to fit together, and that you'll have forgotten in March why you decided something in January. This chapter is about these two things.

:::tip[Predict first]
Before you read on, think of the last project of yours that took longer than a month. (a) After how many weeks did all parts run together for the first time? (b) Name one decision in it whose reason you no longer know. (c) Which number was needed in two places, and was it the same one?
:::

## The order of the work

**First, a thin version of everything.** One agent sends one sample over real HTTP to one store, which keeps it in a map. One question returns it. No disk, no compression, no errors. That's one or two evenings, and it's ugly. But from then on, there's a system, and each evening improves a system instead of a part. (**[Common practice]** It's called a *walking skeleton*.)

**Then what could go wrong, and not what's fun.** Write down three sentences that would ruin the design if they were false. For the metrics database, for example:

1. "A million series fit into 4 GB of memory."
2. "After a crash, the store is back in 30 seconds."
3. "A question over 30 days takes less than 5 seconds."

Each of them can be tested in an evening, with a program that does nothing else. If one is false, you want to know it now. The [labs of this module](./03-metrics-taking-in.md) are exactly such programs.

**Then one part after the other, and always back to a running system.** At the end of each week, the thin version still works, only less thin. If it hasn't run for ten days, stop building and put it together.

## The page with the shared numbers

Most errors between parts aren't in the code of either part. They're in a number that both need, and that each has chosen for itself. So give these numbers a page of their own. This is the one for P4.1:

| Number | Value | Who depends on it |
|---|---|---|
| How late a sample may be | 1 hour | when a block may be written, the memory, how long agents keep things, how fast a store must catch up |
| Length of a block | 2 hours | memory, log, start after a crash |
| Interval of the scrapes | 15 s | shortest useful window in a question, the first alarm |
| How long "the last value" counts | 5 minutes | questions, gaps in charts, how soon a dead instance disappears |
| Longest request | 10 s | agent, store, stopping, balancer |
| Series in one store | 1 million | memory, refusals, when a third store is needed |

The first line would have saved the engineer in the story several weeks.

There's a simple test for such a page: **take one number and double it. Which parts have to change?** If you can only answer after searching the code, the page is missing. And put these numbers into *one* place in the code too, with a check at the start that they fit together. "Agents keep more than the store accepts" is an error that a program can find by itself.

You know this from earlier modules, one pair at a time: a [lease and its margin](../13-consensus-and-coordination/10-locks-and-leases.md), the [grace period of a pod and the timeout of a request](../21-production-engineering/06-graceful-shutdown.md). In a large system, there are a dozen of these pairs.

## Five documents, five questions

You don't write documents because it's proper. Each of these five answers a question that somebody will ask, and in this module, that somebody is mostly you, three months later.

| Document | Answers | When | At most |
|---|---|---|---|
| `DESIGN.md` | what does it promise, how, and what not? | before the code, corrected at the end | 4 pages |
| `decisions/0001-….md` | why is it like this and not different? | on the day of the decision | 1 page |
| `REPORT.md` | does it do what the design says? | after each measurement | 3 pages |
| `runbooks/….md` | it's 3 a.m. and the alarm has fired. What now? | before the first drill | 1 page each |
| `LOOKING-BACK.md` | what would you do differently? | in the last week | 2 pages |

If a document doesn't answer its question, delete it. If nobody will ever ask the question, don't write it.

### DESIGN.md

It grows out of the [design sheet](../20-system-design/01-the-design-method.md#the-design-sheet). What's added are promises that can be tested, and the shared numbers:

```markdown
# <Name>: design

State: draft | built | changed on …, see decision 0007

1. What for, for whom, and what it is NOT           (5 lines)
2. Numbers: load, size, growth. The guess that matters most
3. The hard part, in one sentence
4. Drawing, and the way of ONE request through it
5. Promises
   | Promise | Under which condition | Test or measurement |
6. Shared numbers
   | Number | Value | Who depends on it |
7. Rejected
   | What | Why | What would change my mind |
8. Five failures: what happens, who notices, what then?
9. At 10x, what is full first?
10. Open questions, with the date by which I'll answer them
```

Section 5 is the core. **A promise without a name of a test in the last column is a wish.** When the project is finished, there must be no empty field.

### Decisions

Michael Nygard described the form in 2011, and it has hardly changed since: title, status, context, decision, consequences. His reason was a new colleague who meets an old decision and has only two choices: [accept it blindly, or change it blindly](https://www.cognitect.com/blog/2011/11/15/documenting-architecture-decisions).

We add two lines that he doesn't have: the numbers, and what would change your mind. This is a finished one:

```markdown
# 0004: A sample may be one hour late

Accepted, 2026-12-28

## Context
Agents keep what they can't deliver. A block can only be written when
nothing can arrive for it any more. So the longer we accept old samples,
the more has to stay in memory and in the log.

| Accepted | Memory | Log   | Start after a crash |
|---------:|-------:|------:|--------------------:|
|   10 min | 1.3 GB |  5 GB |                17 s |
|      1 h | 1.6 GB |  6 GB |                24 s |
|      6 h | 3.5 GB | 17 GB |                63 s |
|     24 h |  11 GB | 56 GB |             3.5 min |

(1 million series, every 15 s, blocks of 2 hours. From `gaplab`.)

## Decision
We accept samples up to one hour late. Agents keep one hour, no more.

## Consequences
- An outage of up to about 55 minutes leaves no gap, if agents send
  the present first and then the oldest, and a store can take at
  least twice the normal load.
- After a longer one, the oldest part is lost. We say so in the design.
- Blocks are never changed after they've been written.
- An agent with a wrong clock is refused, and that has to be visible.

## I'd change my mind if
an outage longer than 55 minutes happens more than once a year.
```

That's ten minutes of writing. Without the table, it would be an opinion. Without the last line, nobody would dare to touch it.

**When is something worth a record?** If changing it later costs more than a day, or if you've hesitated. For P4.1, expect five to eight, and for the capstone fifteen to twenty. An old one is never edited. A new one replaces it, and the old one gets a line that says by which.

### REPORT.md

Each measurement has the same six lines. You know them from the [performance pass](../16-performance/12-project-performance-pass.md):

```markdown
## 3. How fast does a store catch up?

Question:   Is it back in the present ten minutes after an outage of 30?
Prediction: 5 times the normal load, so after 7.5 minutes
Setup:      machine, Go version, power, load, how long, how often
Result:     …
Difference: why was the prediction wrong?
Consequence: nothing | decision 0009 | test xyz
```

Write the prediction down *before* the run, with a date. In the end, the most interesting page of the whole project is the list of the wrong ones.

### Runbooks

[Module 17](../17-reliability/12-operability-review.md#a-runbook-for-3-am) has the form, and [Module 21](../21-production-engineering/10-several-regions.md#a-runbook-that-you-can-start-twice) shows what makes one safe to start twice. A runbook counts as finished when somebody who didn't write it has carried it out. If you work alone, that's you, four weeks later, without looking at the code.

### LOOKING-BACK.md

```markdown
1. Three promises that turned out harder than expected, and why
2. The decision I'd take differently today (number …)
3. The error that took longest to find: what would have shown it sooner?
4. What I built and never needed
5. What it can't do, and what that would take
```

This page is the preparation for the [capstone defense](../00-orientation/06-graduation.md#6-capstone-defense), and for every interview in which somebody asks about a project.

## Review this design

This is section 1 to 7 of a design for the metrics database, written by a colleague. It contains **seven faults**: contradictions, promises that can't be tested, and numbers that don't fit together. Take 15 minutes, and write them down before you open the solution.

```text
1  For our 500 instances with 2,000 series each. Replaces Prometheus.
   Not for logs.
2  500 x 2,000 = 1 million series, scraped every 15 seconds: 6,700
   samples per second. Kept for 30 days.
3  The hard part is the write rate.
4  Agents scrape and send each batch to one of two stores, chosen at
   random. A store writes to its log, answers "ok", and calls fsync
   every 5 seconds. Every 2 hours, the memory becomes a block.
   Agents that can't deliver keep their samples for 6 hours.
5  - No confirmed sample is ever lost.
   - Highly available: if one store fails, questions are still answered
     completely.
   - Questions are fast.
6  Block: 2 hours. A sample may be 10 minutes late.
7  Kafka in front of the stores: rejected, because it is too complex.
```

<details>
<summary>Solution</summary>

1. **The arithmetic (2).** A million series every 15 seconds are 67,000 samples per second, not 6,700.
2. **The hard part is named wrongly (3).** 67,000 per second isn't hard ([Chapter 3](./03-metrics-taking-in.md) measures a simple store that takes five times as many). What's hard is holding two hours of everything in memory, and coming back quickly after a crash.
3. **`fsync` every 5 seconds against "no confirmed sample is ever lost" (4 and 5).** Between the answer and the next `fsync` lie up to five seconds. Either the answer waits, or the promise says "up to 5 seconds can be missing".
4. **One of two stores at random against "answered completely" (4 and 5).** If each sample is in only one store, half of everything is gone when one fails. Both must get everything.
5. **Agents keep 6 hours, the store accepts 10 minutes (4 and 6).** Five hours and fifty minutes are kept for nothing.
6. **"Questions are fast" (5)** can't be tested. Which question, over which time, how fast, in how many of 100 cases?
7. **"Too complex" isn't a reason (7).** Which work does Kafka cause here, and what would change our mind? For example: "it adds a second system to operate, and the only thing that we'd gain, a buffer of an hour, the agents have already. If we get a second consumer for the samples, we'll look at it again."

Did you find something else? What happens to the memory if somebody delivers three times as many series is a good question too, and so is who's allowed to ask. A review never ends at the planted faults. But numbers 1 to 5 can be found with nothing but the text and a calculator, and these are the ones that cost weeks later.

</details>

## What breaks this approach?

- **The documents become the project.** If you've written for two evenings without a line of code, you're hiding. The upper limits in the table are meant seriously.
- **The thin version becomes the final one.** It has no checks and no limits. Mark what's missing with a word that you can search for, and count these words each week.
- **The page with the numbers gets old.** That's why the check at the start of the program is more important than the page.
- **You record only what went well.** A list of decisions without a single one that was replaced later is either a miracle or not honest.

## Exercises

1. **Writing.** Take a project that you've already built from this book. Write the decision record that you miss most, with the line "I'd change my mind if". Ten minutes.
2. **Review.** Look at your own `DESIGN.md` for P3.1 (or another one). Which promise has no test behind it?
3. **Calculation.** Your store accepts samples that are up to one hour late, and it can take 1.5 times the normal load. How long may an outage be, if afterwards nothing is to be missing? The agents send the newest samples first. (Hint: the oldest sample arrives last.)
4. **Design.** Write the page with shared numbers for P2.7 (the job queue) or for your service at work. Which number has two owners?

<details>
<summary>Solution to exercise 3</summary>

After an outage of *D* minutes, *D* minutes of samples have accumulated. The store has 0.5 times the normal load to spare, so it needs *D* / 0.5 = 2*D* minutes to catch up. If the newest go first, the oldest sample arrives at the very end, *D* + 2*D* = 3*D* late. So 3*D* ≤ 60, and *D* ≤ **20 minutes**. With the oldest first, more would be possible, but then nobody sees the present until everything is delivered. [Chapter 6](./06-metrics-in-operation.md#which-one-first) shows a third order that's better than both.

</details>

## Interview perspective

"Tell me about a large project" is the most frequent question for senior engineers, and most answers list technologies. With these documents, you can answer differently: here's a promise, here's the test for it, here's the decision that I took back, and why. Expect two questions afterwards: "what would you do differently?" and "how did you know that it worked?" Both answers are already written.

## Summary

- First everything thinly, then the riskiest part, and always back to a running system.
- The errors between parts are mostly shared numbers. Put them on one page, and into one place in the code.
- Five short documents, each for one question. A promise without a test is a wish.
- A decision record needs numbers and the sentence "I'd change my mind if".
- Write predictions down before you measure.

## Further reading

- [Documenting Architecture Decisions](https://www.cognitect.com/blog/2011/11/15/documenting-architecture-decisions) — Michael Nygard, 2011 (type: article). Two pages, and itself written in the form that it describes.
- [Design Docs at Google](https://www.industrialempathy.com/posts/design-docs-at-google/) — Malte Ubl (type: article). What belongs in a design document, and when you shouldn't write one.
