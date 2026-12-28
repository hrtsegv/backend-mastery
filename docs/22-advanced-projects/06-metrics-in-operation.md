---
title: "The numbers were missing on the day they were needed"
sidebar_label: "P4.1: In operation"
description: "Milestones 6 to 8 of the metrics database. Two stores without a leader and without a quorum, because a sample never changes. What agents send first after an outage, what it costs to accept late samples, a load test that shows the truth, who watches the watcher, and an exam with six accidents."
---

# The numbers were missing on the day they were needed

On March 8, 2023, at 06:03 UTC, Datadog went dark. An automatic security update had restarted a part of the network configuration on tens of thousands of machines, in five regions at nearly the same time. More than half of the computing capacity was gone. Datadog sells monitoring. So on this day, its customers were blind as well.

What's interesting is the order in which it came back. [The report](https://www.datadoghq.com/blog/2023-03-08-multiregion-infrastructure-connectivity-issue/) says that the teams first restored the *present*, and only then the history. After a day, everything was running again. The old data was complete another day later. And one of the lessons is a sentence about value: usable live data and alerts are worth much more than access to historical data.

A second observation from the report fits our project. Stores that share nothing, with a fixed division, got worse *gradually* as machines disappeared. Those that need a majority stopped.

Your store is much smaller. The questions are the same: what comes first after an outage, how many copies are there, and what do they have to agree on?

:::tip[Predict first]
A store was away for 30 minutes. It can take 1.5 times the normal load. The agents have kept everything and now deliver it, the oldest first. (a) After how many minutes does somebody see the present again? (b) And if they deliver the newest first: how old is the oldest sample when it arrives? (c) You have two stores with the same data. One had a gap yesterday. Which of the two do you ask?
:::

## Two stores, and no vote

Each agent sends each batch to both stores. The stores don't know each other. There's no leader, no majority, no numbering. In [Module 13](../13-consensus-and-coordination/index.md), it took three machines and a project of its own until the copies agreed. Why is it so easy here?

Because there's nothing to agree on. A sample is a *fact*: this series, at this time, had this value. Nobody will ever change it. If store A has it and B doesn't, B simply doesn't know it yet. Putting two sets of facts together gives the same result in any order and as often as you like. That's the simplest [CRDT](../12-replication-and-consistency/08-conflict-resolution.md) of all: a set that only grows.

It's worth seeing what this ease depends on:

- **One source per series.** If two agents scrape the same instance, there are two values for nearly the same time.
- **No rule that needs a count.** "At most 1 million series" is decided by each store for itself. So after an explosion, they'll contain different series.
- **Deleting only by age.** "Delete this one series" would need a note that it was deleted, on both.

### Whom do you ask?

`gaplab` lets two stores run for 20 years: a new version each week, a crash about every 20 days, a lost disk every two years. A dashboard asks for the last hour every 15 seconds:

| Agents keep | Who is asked | Minutes per year without an answer | … with holes in it |
|---|---|---:|---:|
| nothing | always the first | 363 | 4,285 |
| | one that answers | 0.3 | 4,301 |
| | both, put together | 0.3 | 11 |
| 10 minutes | one that answers | 0.3 | 243 |
| | both, put together | 0.3 | 0.1 |
| 60 minutes | one that answers | 0.3 | 51 |
| | **both, put together** | 0.3 | **0.1** |

"One that answers" is what a load balancer does. It repairs "no answer" and does *nothing* against holes. A store that has just come back answers quickly and happily. It just doesn't have everything.

There are two ways to fill a hole, and they work differently: agents that keep things repair it after a while. Asking both repairs it at once. Together, they turn 4,300 minutes into a few seconds.

**And if only one store answers?** Then `ask` gives an answer and *says so*: `complete: false, missing: store-2`. Monitoring that refuses to answer because half of it is missing isn't there when it's needed.

## Which one first?

The store is back after 30 minutes. Each agent has 120 batches waiting, and every 15 seconds, there's a new one.

| Store can take | Oldest first: blind for | Newest first: blind for | oldest sample arrives | Present, then oldest: blind for | oldest sample arrives |
|---|---:|---:|---:|---:|---:|
| 1.2 times | **150 min** | 0 | 180 min | 0 | 150 min |
| 1.5 times | 60 min | 0 | 90 min | 0 | 60 min |
| 2 times | 30 min | 0 | 60 min | 0 | 30 min |
| 5 times | 7 min | 0 | 37 min | 0 | 30 min |

*(In all three orders, everything is delivered after the same time: 30 minutes divided by what the store has to spare.)*

**The oldest first** is what every queue does by itself. The outage was 30 minutes. With 1.5 times the load, you stay blind for another *hour*. The alarms, too.

**The newest first** shows the present at once. But the oldest batch waits until the very end, and gets older all the time. If the store accepts at most one hour, a part is refused although it had been kept.

**The present first, then the oldest** has both advantages. It's two lines more in the agent: does something from *now* exist? Send that. Otherwise the oldest.

What remains is a formula for your design. An outage of *D* leaves no gap if *D* and *D* / (*f* − 1) are both smaller than `Late`, where *f* is how many times the normal load a store can take. With *f* = 5 and one hour, it's nearly an hour. With *f* = 1.5, it's half an hour. **That's the reason for the target "at least 5 times" in the specification.** It isn't for the normal day.

:::warning[Everybody comes back at the same time]
500 agents notice within a second that the store is there again. Each of them sends as fast as it can. Limit how much each agent has on its way (one batch per store is enough), listen to `429` and `503`, and wait [with chance](../11-distributed-foundations/06-retries-as-a-protocol.md) after an error. Otherwise the first thing that the store sees after its crash is the reason for the next one.
:::

## Late samples have a price

Why not simply accept everything that's up to a day old?

| Accepted if late by | Memory | Log | A start |
|---|---:|---:|---:|
| 10 minutes | 1.3 GB | 5 GB | 17 s |
| **1 hour** | **1.6 GB** | **6 GB** | **24 s** |
| 6 hours | 3.5 GB | 17 GB | 63 s |
| 24 hours | 10.6 GB | 56 GB | 206 s |

*(Calculated from the measurements of `headlab` for a million series. Go needs about twice the memory, and the time to read the log from the disk comes on top.)*

A block can only be written when nothing can arrive for it any more. Until then, everything stays in memory and in the log. So this one number connects the agent, the memory, the start after a crash, and the longest outage without a gap. That's why it's the first line on the [page with the shared numbers](./01-documents-that-help.md#the-page-with-the-shared-numbers).

## Milestone 6: Two stores

1. **The agent** gets one queue per store. If store 1 is away, store 2 mustn't notice it. (One queue for both, and a slow store stops the fast one.)
2. **What does it keep, and where?** In memory, one hour of 2,000 series is 480,000 samples, less than 2 MB compressed. For a small agent, that's enough. If it's restarted during an outage, the hour is gone. Write it down as a decision.
3. **`ask`** asks both at the same time, with a timeout of its own for each. Then it puts the samples together and calculates ([Chapter 5](./05-metrics-questions.md)).
4. **The test:** your load program counts by itself. While it's running, kill one of the two stores at random every few minutes. After each round, `ask` must return exactly the number of the load program.

### New versions

One store after the other: stop, write everything, start, *wait until it has caught up*, and only then the next. "It answers `/health`" isn't enough. If you replace the second one while the first is still catching up, both have a hole at the same place. Then not even putting them together helps. So a store reports ready when the agents have nothing waiting for it any more ([Module 21](../21-production-engineering/02-deployment-strategies.md)).

And the log of the new version? The old version has to be able to read it, or going back means losing three hours ([Module 21](../21-production-engineering/07-rollbacks.md)).

## The load test

`dbtest.Pour` is the generator. It holds the timetable even if your store is slow, and it measures from the moment at which a batch was *due* ([Module 16](../16-performance/02-load-testing.md)):

```go
r := dbtest.Pour(ctx, dbtest.Load{
    Instances: 500, Series: 2000,
    Interval: 15 * time.Second, Duration: time.Hour,
    Senders: 500,
}, client.Send)
fmt.Println(r) // samples/s confirmed, failed, p50, p99, max
```

Begin with a tenth of the load for ten minutes, and find the mistakes in the test itself. Then these four, each with a prediction in `REPORT.md`:

1. **A normal hour**, while 20 dashboards ask every 15 seconds. Look at the *maximum*, not only at p99: what happens when a block is written?
2. **As fast as possible** (`Interval: 0`). That's your *f*.
3. **`kill -9` just before a block is due**, when the log is longest. Until the first answer: how long?
4. **Eight hours over night.** Memory, open files, goroutines, and the disk, at the beginning and at the end. Whatever grows without the data growing is a leak.

The generator should run on another machine, or at least on other processors (`taskset`). Otherwise you're measuring how both fight for the same ones.

## Who watches the watcher?

The store exports its own numbers. Six are enough:

| Number | Because |
|---|---|
| refused samples, by reason | `too_old` rises: agents are behind. `conflict`: two instances have the same name |
| series in memory, births per minute | the limit comes closer |
| age of the oldest waiting batch, per agent and store | the best single number about the whole system |
| duration of a sync, p99 | the disk is getting slow |
| time since the last block was written | after three hours, something's stuck, and the log grows |
| free space, in days | a trend and not a percentage |

But if these numbers are only in the store itself, nobody hears about its death. **Something that isn't your store has to notice it.** The simplest solution: each store is also a target for the agent and gets its numbers written into the *other* one. And a tiny program on another machine asks `ask` for a sample that's younger than a minute. If there's none, it sends a message. Test that program first.

## The exam

Milestone 8. Six accidents, while the load is running. For each one: first the prediction, then the accident, then what really happened, in the [form from Module 17](../17-reliability/10-chaos-experiments.md#how-to-ask-a-question).

| | Accident | The question behind it |
|---|---|---|
| 1 | `kill -9` for one store, back after 10 minutes | is a single sample missing in `ask`? |
| 2 | Both stores away for 40 minutes | who shows the present when, and is there a gap? |
| 3 | `kill -STOP` for one store | it isn't dead, it only doesn't answer. Does `ask` wait for it? |
| 4 | A full disk on one store | does it still answer questions? What happens when there's space again? |
| 5 | One service creates 5,000 series per minute | who's refused, and who notices? |
| 6 | The clock of one instance is two hours ahead | what gets into the store? |

For the full disk, use a small file system of its own, and never your real one:

```bash
sudo mount -t tmpfs -o size=300m tmpfs /mnt/small
```

If an accident ends exactly as predicted, take a harder one. If all six do, somebody has looked at the results before writing the predictions.

**Then the runbooks.** Every accident in which you had to think about what to do is a missing runbook. There are usually three: "store doesn't come back", "disk full", "too many series".

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/gaplab   # 10 s, always the same result
```

1. In `reading`, let both stores get their new version at the same time (`apart = 0`). Predict the last column for "both, put together", for all three groups.
2. Set the outage in `outage` to 60 minutes (`down`). Which of the five speeds still deliver everything within an hour, for each of the three orders?
3. What if the store can take only 0.9 times the normal load? Which formula breaks, and what would you see in operation?

## Exercises

1. **Calculation.** Your store takes 400,000 samples per second, and the normal load is 67,000. `Late` is one hour. How long may an outage be? And after your company has grown to three times the size?
2. **Debugging.** After an outage, everything is delivered again. But `refused_total{reason="too_old"}` rises by exactly 2,000 every 15 seconds, for days. What's going on, and which rule does the agent lack?
3. **Design.** Somebody suggests that the stores repair each other's gaps at night. What would they have to compare, and how, without sending everything? Is it worth it, if agents keep an hour and `ask` asks both?
4. **Reasoning.** Why does the lock service from [Module 13](../13-consensus-and-coordination/14-project-lock-service.md) need a majority, and this store doesn't? Name a feature that would change that.

<details>
<summary>Solutions</summary>

1. *f* = 400 / 67 = 6. *D* / (*f* − 1) = *D* / 5, which is harmless. So the limit is *D* itself: an outage of just under **one hour**. With three times the size, the normal load is 200,000, *f* = 2, *D* / 1 = *D*: still just under one hour, but without any reserve. A little more, and it falls quickly: at 1.5, it's 30 minutes.
2. 2,000 every 15 seconds is one instance. Its clock is more than an hour behind, or one agent sends the same refused batch again and again. The rule: `TooOld` is a *final* answer. It's not an error to repeat. The batch has to be thrown away, and counted.
3. For each block, a checksum per series and hour, as in a [Merkle tree](../12-replication-and-consistency/07-quorums.md). Only the different ones are sent. But blocks never change, so a repair would have to write a new version of a block, and the most useful rule of the store would be gone. For gaps that are longer than an hour, on one of two stores, it isn't worth it. `ask` fills them as long as the other disk lives.
4. A lock is a decision between two possibilities that exclude each other: A has it, or B. Two halves of the system could decide differently. A sample excludes nothing. A majority would be needed for "at most 1 million series, exactly, over both stores", or for correcting a value afterwards.

</details>

## What breaks this design?

- **Both stores have the same bug.** Two copies protect against broken machines, not against a wrong program. That's why the second one gets the new version a day later.
- **The same disk, the same rack, the same power.** On your laptop, both are one machine. Write that into the report.
- **The agent is alone.** If it dies, nobody asks its services. A second agent would deliver the same series with other times. What would have to be different then?
- **Memory in the agents.** If both stores are away and somebody has set "keep 24 hours", the agents on all machines eat memory, right next to the services that they're supposed to watch.

## Interview perspective

If you're asked about high availability, most people reach for a quorum at once. Here you can show that you ask first: *does the data ever change?* Facts need copies. Decisions need agreement. Then the second half, which separates people who've operated something from those who've read about it: after an outage, the backlog decides how long it really lasts. Give the formula, *D* / (*f* − 1), and the sentence "the present first, then the oldest".

## Summary

- A sample never changes. So two stores need no leader and no vote, only a program that puts both together.
- A load balancer hides a dead store. It doesn't hide a store with a gap.
- After an outage: the present first, then the oldest. How long it takes depends on what the store has to spare.
- How late a sample may be is paid for in memory, log and starting time.
- Something that isn't the store has to notice that the store is dead.

## Further reading

- [2023-03-08 Incident: Infrastructure connectivity issue affecting multiple regions](https://www.datadoghq.com/blog/2023-03-08-multiregion-infrastructure-connectivity-issue/) — Datadog (type: incident report). Read the part about recovery with your own project in mind.
- [A deep dive into the platform-level recovery](https://www.datadoghq.com/blog/engineering/2023-03-08-deep-dive-into-platform-level-recovery/) — Datadog (type: article). What stood in the way of twice the usual capacity: limits that nobody had ever reached before.
- [Monarch](https://www.vldb.org/pvldb/vol13/p3181-adams.pdf) — Adams et al., 2020 (type: paper). Section 2 explains why a monitoring system must not depend on what it watches.
