---
title: "Project P4.1 · Metrics database"
sidebar_label: "Project: Metrics database"
description: "Agents, stores and a question service: a million time series on your own computer, kept for 30 days, confirmed only when they're safe, and asked in a small language. A finished test bench simulates power failures, late samples and wrong bits, and knows the right answer to every question."
---

# Project P4.1 · Metrics database

**Module:** 22 · Advanced Projects & Capstone · **Level:** 4 · **Builds on:** P2.2 (WAL), and what P2.3 (`minikv`) has taught you about blocks and merging; the [design in Module 20](../20-system-design/11-metrics-ingestion.md) · **Code:** `projects/metricsdb`

## Why are we building this?

Since [Module 15](../15-observability/11-project-instrumentation-pass.md), your projects export numbers, and Prometheus keeps them. You've used it like a tap. Now you're building what's behind the wall.

It's the first project of this book in which **several programs form one system**, and in which the difficult places lie *between* the parts:

- An agent keeps samples while a store is away. For how long, if the store has already closed its blocks?
- A store writes a block and deletes its log. In which order, if the power can fail at any moment and somebody is asking a question right now?
- A question reaches over two blocks and two stores. Who calculates what, so that the sum is right?
- A broken service creates 5,000 new series per minute. Who stops it, and what do the others notice?

You've solved each of these parts before, alone. Together, they're a different exercise.

And it's useful: in the end, it replaces the Prometheus in your own compose file.

## What concepts does it teach?

- **Data that's written in one direction and read in the other**, with real memory limits
- **Facts that never change.** A sample has a series, a time and a value, and it stays that way. You'll see how much this makes easier: repeating, copying, merging
- **One number that belongs to four parts** (how late a sample may be)
- **Recovery as a design goal**: the format of the log decides how long you're away
- **A small language**, from text to answer, whose results are *exactly* defined
- **Refusing on purpose**, and counting what was refused

## What are we deliberately NOT implementing?

- **No alarms, no charts.** A command line is enough. (Both are [extensions](#extensions).)
- **No full PromQL.** Six functions, five aggregations, one division.
- **No changes and no deletions of single samples.** That's what makes the rest possible.
- **No distribution over many machines.** Two stores with the same content, but no sharding. [Chapter 5](./05-metrics-questions.md) shows what sharding would do to the questions, and the [design in Module 20](../20-system-design/11-metrics-ingestion.md#the-architecture) goes further.
- **No consensus.** Two copies without a leader. It's an instructive question why that's enough here.
- **No authentication.** Write into the design where it belongs. Metrics are business secrets.

## What assumptions are we making?

- 500 instances with 2,000 series each: **1 million series**, one sample every 15 seconds. That's 67,000 samples per second.
- An instance is asked by one agent, so all samples of one series come from one place. If two agents had different clocks and the same labels, nobody could say who's right.
- Clocks are off by milliseconds, rarely by minutes. Samples from the future are refused.
- One machine with one real disk. A failed `fsync` is possible, and so is a wrong bit.
- Most questions ask for the last hour, few for the last month.

## What would break at larger scale?

- **Memory, at about 5 million series** on a machine with 16 GB. Not the disk, and not the number of samples.
- **The start after a crash.** It grows with everything that isn't in a block yet.
- **Questions over all series.** `sum(rate(...))` over a million series for a month has to touch 170 billion samples. That needs sums calculated in advance.
- **Births.** 50 deployments per day, and each time all pods get new names ([Module 20](../20-system-design/11-metrics-ingestion.md#a-busy-day)).

## How could we evolve it?

- Divide the series over several stores. The questions are prepared for it, if you've separated "calculate a part" and "put it together".
- Old blocks in object storage ([Module 20](../20-system-design/14-object-storage.md)).
- The [capstone](../00-orientation/05-capstone.md) gets a customer: its brokers send their numbers here.

---

## Specification

### The parts

```mermaid
flowchart LR
  T["your services<br/>/metrics"] -->|every 15 s| A["agent<br/>keeps 1 hour"]
  A --> S1[("store 1")]
  A --> S2[("store 2")]
  S1 --> Q["ask<br/>puts together"]
  S2 --> Q
```

| Program | Does | Does not |
|---|---|---|
| `agent` | asks your services, packs batches, sends each one to *both* stores, keeps for each store what it couldn't deliver | calculate anything |
| `store` | takes, confirms, compresses, writes blocks, merges, deletes, answers for its own data | know the other store |
| `ask` | understands the language, asks both stores, puts the answers together, limits the questions | keep data |

### The core

The core of a store is a Go interface. It's in `projects/metricsdb/dbtest/dbtest.go`, and that file is a part of the specification:

```go
type DB interface {
    // nil: everything that isn't refused is safe on the disk.
    // An error: nobody knows. The sender sends the same batch again.
    Append(batch []Sample) ([]Refusal, error)

    Select(m []Matcher, from, to int64) ([]Series, error)
    Query(q Query) ([]Series, error)

    Maintain() error // write a block, merge, delete: what is due
    Close() error
}
```

You write `func Open(c dbtest.Config) (dbtest.DB, error)`. The configuration contains the lengths of blocks, all time limits, **the only clock** and **the only file system**. Both are there so that the test bench can replace them.

A sample is refused for the first of these reasons that applies:

| Reason | When |
|---|---|
| `TooOld` | more than `Late` behind the store's clock (for you: 1 hour) |
| `TooNew` | more than `Ahead` in front of it (1 minute) |
| `Conflict` | there's another value at this time. The first one stays |
| `OverLimit` | a *new* series, and there are already `MaxSeries` in memory |

The rest of the batch is stored all the same. And a sample that's already there **with the same value is a success**, not an error. This one line makes repeating harmless: an agent that hasn't got an answer simply sends again.

### Guarantees

| Guarantee | Verified by |
|---|---|
| What was confirmed is there after a power failure, with exactly the same bits | level `crashes` |
| It's still there after its block was written, merged and read again | level `blocks` |
| No reader ever sees a sample twice, or a gap that isn't one | `blocks`, and `Together` with `-race` |
| What's older than the retention plus the longest block is gone | `blocks` |
| Every answer in the language is exactly the one of the definition | level `questions` |
| A question that needs too much is refused, before it has eaten the memory | `questions` |
| A series that's already known is never refused because of others | level `limits` |
| A wrong bit on the disk leads to an error, never to a wrong number | level `damage` |

**No guarantee:** that both stores contain the same. One of them may have a gap that the other one doesn't have. `ask` fills it from the other one.

### The language

```text
expr     = part [ "/" part ]
part     = agg [ "by" "(" names ")" ] "(" series ")" | series
series   = fn "(" selector "[" duration "]" ")" | selector
selector = name [ "{" name op "text" { "," … } "}" ]
agg      = sum | min | max | avg | count
fn       = increase | rate | min_over_time | max_over_time
         | avg_over_time | count_over_time
op       = "=" | "!=" | "=~" | "!~"
```

The share of errors per service, for example:

```text
sum by (service) (rate(requests_total{status="500"}[5m]))
  / sum by (service) (rate(requests_total[5m]))
```

It looks like PromQL, but one thing is simpler and more exact: **`increase` begins with the last sample *before* the window**, and nothing is estimated. [Chapter 5](./05-metrics-questions.md) shows the difference. The complete definition is `dbtest/truth.go`: slow, simple, and less than 500 lines with the parser. Where this page and that file contradict each other, the file is right.

### Targets

On your own computer. Write down the machine, and whether it runs on battery.

| | Target |
|---|---|
| Normal day | 1 million series, 67,000 samples/s, for one hour, while questions are asked |
| Memory of a store | at most 4 GB |
| Catching up | at least 5 times the normal load |
| Start after `kill -9` | at most 60 s, with an hour of data in the log |
| Disk | at most 3 bytes per sample in blocks |
| A question over an hour, 100 series | 100 ms in 99% of the cases |
| A question over 30 days, 100 series | 5 s |

Are they realistic? The [lab of the next chapter](./03-metrics-taking-in.md) needed 24 seconds of computing time for three hours of log, and a normal day is a few percent of *one* processor. What isn't in the lab is yours: HTTP, questions at the same time, and everything that goes wrong.

## The test bench

`projects/metricsdb/dbtest` is finished, like [`raftsim`](../13-consensus-and-coordination/13-project-raft.md) for your Raft. It runs your store in virtual time on a simulated disk, and compares every answer with a slow and simple model. Your first test looks like this:

```go
package metricsdb_test

import (
    "testing"

    "backend-mastery/metricsdb"
    "backend-mastery/metricsdb/dbtest"
)

func TestAppend(t *testing.T) {
    dbtest.Suite(t, "append", 200, metricsdb.Open)
}
// ... "crashes", "blocks", "questions", "limits", "damage", "everything"
func TestTogether(t *testing.T) { dbtest.Together(t, metricsdb.Open) }
```

| Level | What happens |
|---|---|
| `append` | late, repeated, merged, contradicting batches; labels like `1",b="2`; values like `NaN` and `-0` |
| `crashes` | the power fails in every 60th call to the disk or so, and single syncs report an error |
| `blocks` | seven hours with blocks, merging, deleting, and crashes in the middle of it |
| `questions` | random expressions over random times |
| `limits` | a broken service with 20 new series per scrape |
| `damage` | after four hours, one bit on the disk is wrong |
| `everything` | everything |

A failure names a seed, the time, and the last events:

```text
seed 4, at 3h50m5s: Select([], -1h0m0s, 4h50m5s):
{__name__="memory_bytes",instance="mail-16",service="mail"}
at 3h35m30.65s = 1.6e+08 is missing. It was confirmed at 3h35m35s
The last events:
  3h40m5s  Maintain reports: disk: no power
  3h40m5s  the machine starts again. Of what wasn't synced, a part is left
```

`dbtest.Run` with this seed repeats it exactly.

**Why should you believe it?** Because it was tested itself. A correct store passes 1,000 runs of every level. And 24 errors were planted in this store, one at a time: no sync before the answer, a label list as a key without quotes, a block that's written before its log is safe, an increase that forgets its beginning. All 24 are found, 18 of them in the very first run, and the others by the fourth. That store is in `dbtest/store_test.go`. Don't open it before your own passes. It shows how somebody else has divided the problem, and dividing it is your exercise.

**What it doesn't find:** everything that's about speed and memory, everything between the programs, and a store that's right but can't be operated. That's what milestones 6 to 8 are for.

## Build guide

| | Milestone | Finished when |
|---|---|---|
| 0 | [Paper](#milestone-0-paper) | design, numbers, three decisions |
| 1 | [The thin version](#milestone-1-the-thin-version) | a number of one of your projects travels through all programs |
| 2 | [Taking in](./03-metrics-taking-in.md) | `append` and `crashes` |
| 3 | [On the disk](./04-metrics-on-disk.md) | `blocks` and `damage` |
| 4 | [Questions](./05-metrics-questions.md) | `questions` |
| 5 | [Limits](./03-metrics-taking-in.md#a-limit-that-hits-the-right-one) | `limits` and `everything`, then `Together` |
| 6 | [Two stores](./06-metrics-in-operation.md) | one may be killed at any time, and no answer changes |
| 7 | [Load](./06-metrics-in-operation.md#the-load-test) | the table of targets |
| 8 | [The exam](./06-metrics-in-operation.md#the-exam) | six accidents, with predictions, and a report |

### Milestone 0: Paper

Do you still have the [two pages from Module 15](../15-observability/11-project-instrumentation-pass.md#a-look-ahead-the-design-for-p41)? (The assignment there allowed the last few seconds to be missing after a crash. Now nothing may be missing that was confirmed.) Compare them with the [case study](../20-system-design/11-metrics-ingestion.md), and write the first `DESIGN.md` from both. Then the page with the [shared numbers](./01-documents-that-help.md#the-page-with-the-shared-numbers), and records for the first three decisions:

1. How late may a sample be?
2. Does the agent fetch, or do the services send?
3. What travels between agent and store: text, or something of your own?

### Milestone 1: The thin version

Two evenings. The agent reads the `/metrics` of *one* of your projects. (The text format is easy: a name, labels in braces, a value. Ignore comments, and refuse what you don't understand.) The store keeps a map behind `POST /append` and `GET /select`. `ask` prints the last value.

All errors end the program. That's allowed today, and never again.

## Testing

- `go test -race ./...`, with `everything` for 200 seeds. In the last week 10,000, over lunch.
- **Planted errors of your own.** For each level, break your finished store in two ways, and write down how many seeds the bench needs. If it doesn't find one, write a test yourself.
- **The programs together:** start them as real processes, `kill -9` a store while it's writing, compare `ask` with the counter in your load program.
- **A comparison with a real one:** let Prometheus scrape the same services for an evening. Compare `increase(x[5m] anchored)` there with yours. Where they differ, find out who's right.

## Definition of done

- [ ] `DESIGN.md` with no promise without a test, and at least five decision records
- [ ] All levels pass with 1,000 seeds, `everything` with 10,000, `Together` with `-race`
- [ ] Two stores, agents, `ask`; each process may be killed at any time without a wrong answer
- [ ] The table of targets in `REPORT.md`, with a prediction for each line, and the reason for each miss
- [ ] Six accidents from [Chapter 6](./06-metrics-in-operation.md#the-exam), with the runbook that was missing
- [ ] It watches itself, and a dead store is noticed within a minute by something that isn't the store
- [ ] It has watched your other projects for a week
- [ ] `LOOKING-BACK.md`

## Extensions

- **Alarms.** A program that asks a question every 15 seconds and sends a message if the answer stays above a limit for five minutes. How does it behave if there's *no* answer?
- **Grafana.** Answer Prometheus's `/api/v1/query_range` for your language, and your charts are there.
- **Sums in advance.** A job that writes the result of a question back as a new series. Then the 30 days of a million series are suddenly possible.
- **Histograms** with a `quantile` over buckets ([Module 15](../15-observability/04-histograms.md)).
- **Three stores and half of the series on each.** What does `ask` have to do differently, and which of your functions is suddenly wrong?

## Interview perspective

This project is worth telling because it's small enough to know every byte, and large enough for real decisions. Begin with the sentence that makes everything else simple: "a sample never changes, so I can repeat it, copy it and merge it without asking anybody." Then the opposite: what does that not solve? (The limit for new series needs a count, and a count does change.) Have three numbers ready: bytes per sample, seconds until it's back after a crash, and how late a sample may be. And expect: "Why didn't you just use Prometheus?" The right answer is "I would."

## Further reading

- [Prometheus TSDB, parts 1 to 7](https://ganeshvernekar.com/blog/prometheus-tsdb-the-head-block/) — Ganesh Vernekar (type: articles). How the best-known store of this kind is built, by one of its authors. Read one part *after* each milestone.
- [Monarch: Google's Planet-Scale In-Memory Time Series Database](https://www.vldb.org/pvldb/vol13/p3181-adams.pdf) — Adams et al., 2020 (type: paper). What it looks like when it has to work for a whole company. It gives up consistency for availability, and says why.
- [Prometheus Remote-Write 2.0](https://prometheus.io/docs/specs/prw/remote_write_spec_2_0/) (type: specification). For decision 3: how others send samples, and which errors a sender may repeat.
