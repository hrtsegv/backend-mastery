---
title: "“Confirmed means that all of them have it.” All of whom?"
sidebar_label: "P4.3: Decisions"
description: "Phase 0 of the capstone. Why one word in a design needs an owner, what a majority and a list cost when machines stand still, why followers and consumers ask instead of being told, what's in the header of a batch, and which time has to be longer than which other."
---

# "Confirmed means that all of them have it." All of whom?

*This story is constructed.*

The design of a replicated log has eleven pages, and on page 3, it says: "A record is confirmed as soon as all copies have it." Four people read this sentence, and four people nod.

Six weeks later, the code works, and somebody searches it for the word "all". It's there three times. In the function that confirms, "all" means the brokers that answered in the last two seconds. In the function that elects a new leader, it means the brokers in the configuration. And the one that adds a repaired machine asks a variable that each leader keeps for itself.

Each of the three is sensible. Together, they lose data: the leader confirms with the two that it can reach, dies, and the third one, which has nothing, is elected. It was in the configuration.

Nobody made a mistake in the code. Page 3 was missing half a sentence: *all of whom, and who says so?*

:::tip[Predict first]
Three machines hold a partition. Each one stands still now and then: once in 100 seconds, for up to a second. (a) A record is final when **two of three** have it. How often does a producer wait for more than 100 ms? (b) The same if **all three** have to have it? (c) Two machines may burn down without losing anything. How many copies do you need with a majority, and how many with a list?
:::

## Decision 1: Who counts?

A record is final if **everybody who may lead next has it**. That's the whole theory. There are two ways to make sure:

- **A majority.** A record is final when more than half have it, and a new leader needs the votes of more than half. Two majorities always share a member. That's Raft, and you've built it.
- **A list.** A record is final when everybody on a list has it, and only somebody from this list may lead. The list can get shorter. That's Kafka's way.

Redpanda decided for the first: [each partition is a Raft group](https://docs.redpanda.com/current/get-started/architecture/). Kafka decided for the second. Both work, and both companies can tell you why the other one is wrong. So don't ask which is *better*. Ask what each costs, and `listlab` answers with the numbers from above:

| | Copies | p50 | p99 | p99.9 | Over 100 ms | Of those, because of the leader |
|---|---:|---:|---:|---:|---:|---:|
| Majority of 3 | 3 | 1.1 ms | **2.1 ms** | 646 ms | 0.50% | 100% |
| Majority of 5 | 5 | 1.2 ms | 1.9 ms | 646 ms | 0.50% | 100% |
| List of 2 | 2 | 1.3 ms | 68.4 ms | 726 ms | 0.94% | 54% |
| List of 3 | 3 | 1.5 ms | **233 ms** | 776 ms | 1.35% | 37% |

*(Simulated, two hours, 500 records per second. Each machine stands still every 100 s on average, for 0.1 to 1 s **[our assumption]**. The list doesn't get shorter here, because a second isn't long enough.)*

So a majority doesn't wait for the slowest, and a list does. The two lines in bold are the best argument for Raft. Now read the column on the right. A majority helps against slow *followers* only. If the leader stands still, everybody waits, in every design, and that's why p99.9 is nearly the same everywhere.

The list has two arguments of its own:

| | Majority | List |
|---|---:|---:|
| Copies, so that 1 machine may be lost for ever | 3 | **2** |
| Copies, so that 2 may be lost | 5 | **3** |
| Messages per second when nothing happens, 100 partitions | 4,000 | 100 |
| … with 10,000 partitions | 400,000 | 100 |

The first two lines are disks: five copies instead of three of everything that you store. The last two can be repaired. If all Raft groups between two machines share their signs of life, the number depends on the machines and not on the partitions any more. [CockroachDB did that](https://www.cockroachlabs.com/blog/scaling-raft/) and called it MultiRaft. But it's a project of its own.

### Ours: a list, and it belongs to the controllers

We take the list. Not because it's better, but because you've built Raft already. You'll build it in once more anyway: for the controllers, where it decides *small* things. One group agrees on "who's on the list of partition 7, and who leads it". A hundred thousand partitions then share this one group.

And now the half sentence that was missing on page 3:

> A record is confirmed when everybody **on the list** has it on the disk. The list is what the **controllers** have agreed on. It never has fewer than `MinInSync` members, and the next leader comes from it.

Every part of that is there because something breaks without it. [Chapter 17](./17-sluice-replication.md) takes them away one after the other. For now, note only one rule: a word like "all", "alive" or "current" in your design needs an **owner**. One place knows it, and all others ask there.

**The record** for this decision, in the [form of Chapter 1](./01-documents-that-help.md): context (the table above), decision, consequences (a slow follower is felt until it's taken off the list), and "I'd change my mind if": machines stand still much more often than once in 100 seconds, or if each record has to be confirmed in 99.9% of the cases within 10 ms.

## Decision 2: Who asks whom?

Does the leader *send* to its followers, or do they *fetch*? And the broker to the consumers?

| | The leader pushes | The other one pulls |
|---|---|---|
| Something new comes | it's there at once | only if somebody is waiting already |
| The receiver is slow | the sender needs a queue for each, and a limit | nothing happens. It asks later |
| The receiver was away | the sender must know where it stopped | it says so itself: "from 4,711" |
| Who has to remember something? | the sender, about each receiver | nobody |

Pulling has one weakness, the first line, and it's cured with one idea: **the answer may wait**. The broker keeps the question until there's something to say. [Chapter 15](./15-sluice-consumers.md) measures that.

For followers there's a second gain, and it's the more important one. The question "give me everything from offset 60" contains a message: *I've got everything up to 59 on my disk.* So the leader needs no confirmations, no window, and no state that could be wrong after a restart. One request does three jobs: fetching, confirming, and a sign of life.

Your Raft pushed. If you'd rather do that here too, it works. Then you need numbers for what's on its way, as in [Module 13](../13-consensus-and-coordination/03-raft-elections-and-replication.md).

## Decision 3: What does a batch look like?

One rule before everything else: **the same bytes everywhere.** On the disk of the leader, on the network, on the disk of the follower, and in the hands of the consumer. Whoever translates between formats needs a processor for it, and has two places for errors. With one format, a broker can pass on files without looking into them. You've measured [what `sendfile` is worth](../16-performance/08-io-and-compression.md).

The unit is a batch, not a record: one header, one checksum, one place in the index.

| Field | Bytes | Who writes it | Without it |
|---|---:|---|---|
| length | 4 | producer | you can't find the next one |
| checksum | 4 | producer | a torn write looks like a record |
| version | 1 | producer | you can never change this table |
| **base offset** | 8 | **leader** | a copy can't check that nothing is missing |
| **epoch** | 4 | **leader** | after a change of leaders, nobody knows what to cut off |
| producer | 8 | producer | a repetition can't be recognized |
| first number | 8 | producer | " |
| time | 8 | producer | "what happened at 2 p.m.?" can't be answered |
| records | … | producer | |

Two of the fields are written by the leader, *after* the producer has calculated the checksum. So what does the checksum cover? If it includes the offset, the leader has to calculate it again for all bytes. If it doesn't, a damaged offset isn't noticed. Kafka puts [offset and epoch in front and outside of the checksum](https://kafka.apache.org/44/implementation/message-format/). A third way is two checksums, a short one for the header. Decide, and write down why.

**The index** isn't a part of the format. It's a memory that can be rebuilt from the files at any time. So it needs no checksum, no `Sync` and no migration. If it looks strange, delete it.

## Decision 4: What's the core, and what's around it?

You know the answer from three projects: everything that *decides* is a state machine, and everything that *waits* is outside. What's new is how much is in there: a log, groups, controllers, replication.

```mermaid
flowchart TB
  S["sockets, timers,<br/>one goroutine each"] -->|"events in one queue"| L["one loop"]
  L -->|"Tick, Step, Ask"| K["broker<br/>meta · replicas · groups"]
  K -->|"Output"| L
  K --> D["log files"]
```

**Your Raft from P3.2 is a part of the core**, not a neighbour. It has the same form, `Tick`, `Step`, `Ready`, so it goes in directly. Its messages travel through the same `Output`. One byte at the beginning says for whom a message is.

Two questions about this decision come up in every review:

*"One loop for everything? With 16 processors?"* Yes, for now. The loop doesn't move the records of the consumers through a parser. It moves slices. In [Chapter 14](./14-sluice-log.md), one loop gets over 100,000 confirmed batches per second onto the disk. If that isn't enough one day, start several cores with a part of the partitions each. That's easy *because* a core knows nothing about the others.

*"And if the disk hangs?"* Then the whole core hangs, and with it the signs of life. Others take over. That's usually what you want: a broker with a dead disk shouldn't lead anything. But a *slow* `Sync` of two seconds has the same effect, so the timeout has to be longer than that. Which leads to the page of numbers.

## The page of numbers

In [Chapter 1](./01-documents-that-help.md#the-page-with-the-shared-numbers), you wrote down the numbers that several parts share. This time, they're nearly all times, and each one has a neighbour:

| Number | Ours | Has to be longer than | Otherwise |
|---|---:|---|---|
| a tick | 10 ms | – | |
| sign of life | 100 ms | a tick | |
| a follower waits for new records | 0.5 s | the way there and back | many empty questions |
| a copy is "behind" | 1 s | the longest normal `Sync` | the list changes all the time |
| a broker is "dead" | 2 s | a copy is "behind" | a new leader where a shorter list would do |
| a member is "dead" | 10 s | a broker is "dead", plus its replacement | each change of leaders disturbs all groups |
| a client gives up | 30 s | all of the above together | it reports an error that would have repaired itself |
| a producer is remembered | 1 day | the longest time a client repeats | a repetition becomes a new record |

**[Approximation]** The values are suggestions for your own computer. The *order* isn't one. Write it as a check at the start of `sluiced`: a program that refuses a configuration in which the member is dead before the broker has saved somebody a night.

(The bench uses shorter times and gives them to you in `Config`. So never write one of these numbers into the core.)

## What's on the paper before the first line of code

`DESIGN.md`, with three parts that you won't find in ordinary designs:

1. **The six numbers**, each with four answers. Where is it stored? Who may move it? Before what does it never move? And what's its value *after a restart*? The last question is the one that finds errors. For the high watermark, for example, it's: nobody knows. The leader has to find it out again.
2. **For each guarantee G1 to G8, the sentence that makes it true.** Not "replication guarantees durability", but "an answer to `Produce` is only sent after `high` has passed it, and `high` is never larger than the smallest end on the list".
3. **Five stories.** The leader dies before, in, and after the `Sync`. A follower comes back after a week. A leader doesn't notice that it isn't one any more. Play them with paper and three coins on a table, one coin for each copy. It takes an hour, and I know of no cheaper hour in this project.

Then the thin version: one broker, one partition, one file, no index, `Produce` and `Fetch` over a TCP connection. One evening. Your client can use it from the next morning on.

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/listlab   # 3 s, always the same result
```

1. Set `stallEvery` to 1,000 seconds, ten times as rare. At which quantile can you still see the difference between a majority and a list?
2. Set `stallMax` to 10 seconds. Now add a rule to the list of 3: whoever hasn't answered for one second is taken off, and comes back when it's awake. What happens to p99.9?
3. Find out how often *your* computer stands still. A loop that sleeps for 1 ms and writes down every pause of more than 50 ms, for an evening. Which value for "dead" follows from it?

## Exercises

1. **Reasoning.** Somebody suggests a mixture: "Confirmed when a *majority* has it, and anybody *on the list* may lead. Then we get the fast p99 and the cheap heartbeats." Find the shortest story in which a confirmed record is lost.
2. **Design.** Three copies in three data centres of one region. One of them is 8 ms away, the other two 1 ms from each other. What does a confirmation cost with a majority, and with a list? Which would you take?
3. **Decision.** A colleague wants the leader to push records to consumers, because that saves "half a round trip". When are they right?
4. **Debugging.** In a cluster, the list of nearly every partition changes twice per minute, always around the full minute. `LagTicks` is one second. What do you look at first?

<details>
<summary>Solutions</summary>

1. Three copies on the list: 1 leads, 2 has the record, 3 hasn't.
   A majority has it, so it's confirmed. 1 dies. 3 is on the list
   and becomes the leader. Five steps. `epochlab` finds exactly this
   one (Chapter 17). A majority for confirming needs a majority for
   electing, and the other way round.
2. Majority: the near one answers after 2 ms (there and back), and
   the far one doesn't matter. List: 16 ms, always. With the leader
   in the far data centre, it's 16 ms in both. If 16 ms are too much
   for your producers, that's a strong reason for a majority. If not,
   the list keeps everything after losing *two* of the data centres.
3. If records are rare and every millisecond counts, for example for
   prices on a stock exchange. But with a question that's waiting
   already, the answer takes only the way back. The half round trip
   is only saved for the *next* record, if it comes within that time.
4. The disk, around the full minute. Something runs every minute (a
   backup, a `cron` job, a log rotation) and makes a `Sync` last more
   than a second. Followers then don't ask any more. First find the
   job. Then ask whether one second is longer than your longest
   *normal* `Sync`.

</details>

## Common misconceptions

- **"A majority is safer than a list."** Both are safe if the election fits the confirmation. The list has fewer copies for the same number of failures.
- **"With a majority, a slow machine doesn't matter."** Only if it isn't the leader.
- **"Kafka works without consensus."** It has a Raft group for its metadata. Only the records don't go through it.
- **"We can change the format later."** Files live as long as the retention time, and old clients longer. That's why there's a version in the first bytes.

## What breaks this design?

- **One machine that's slow, but not dead.** It answers after 900 ms, each time. It never leaves the list, and all its partitions are slow. With a list, "nearly too slow" is worse than dead. Watch the time for which the leader waits *for each follower*.
- **The controllers are away.** Everything goes on as long as nothing changes. But the list can't get shorter, so the first dead follower stops its partitions.
- **All copies in one rack.** Nothing in this design knows about racks. Your placement has to.

## Interview perspective

"Raft per partition, or a list like Kafka?" is a wonderful question, because most people have a favourite. Don't defend one. Say which question both answer: does everybody who may lead have the record? Then three numbers: 2 ms against 233 ms in p99 with sleepy machines, five copies against three for two failures, and 400,000 against 100 messages for doing nothing. And then your decision with its condition. If you add that p99.9 is the same in both because of the leader, you've said something that's in no blog post.

## Solution to the prediction

(a) In **0.50%** of the cases, and always because of the leader. (b) **1.35%**, nearly three times as often. (c) **Five** with a majority, **three** with a list.

## Summary

- Final means: everybody who may lead next has it. A majority or a list can make sure of that. Never mix them.
- Every "all", "alive" and "current" needs an owner. Ours are the controllers.
- Followers and consumers ask. The question is also the confirmation and the sign of life.
- The same bytes everywhere. The leader only adds the offset and the epoch.
- Times have an order. Check it at the start.

## Further reading

- [Kafka: Design, "Replicated Logs: Quorums, ISRs, and State Machines"](https://kafka.apache.org/44/design/design/) (type: documentation). Kafka's own reasons for the list, with the calculation of disks. Fair to the other side.
- Lin et al., [PacificA: Replication in Log-Based Distributed Storage Systems](https://www.microsoft.com/en-us/research/publication/pacifica-replication-in-log-based-distributed-storage-systems/) (type: paper). The same idea as ours, a list with a separate group that owns it, described more strictly.
- [Scaling Raft](https://www.cockroachlabs.com/blog/scaling-raft/) — CockroachDB (type: engineering blog). The other way: thousands of groups, and how they share their heartbeats.
