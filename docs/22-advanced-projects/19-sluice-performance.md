---
title: "The profile was empty, and the broker was at its limit"
sidebar_label: "P4.1: Observability and performance"
description: "Phase 6 of the capstone: six numbers become metrics, a batch gets a timetable, and seven changes are measured one after the other, including the one that did nothing. Then the question of which load test tells the truth, and one reader of last week's data who takes the disk away from everybody else."
---

# The profile was empty, and the broker was at its limit

*This story is constructed. Its numbers are measured below.*

Your broker works. You start three of them, 100 partitions, 256 producers, and look at the number: about 5,500 batches per second. The specification asks for 30,000 from a *single* broker.

So you do what you've learned, and take a CPU profile. The program is computing for less than half of the time. No function stands out. The largest box is called `syscall`. The memory is fine. The network is a loop inside of the same computer.

You make something faster, because *something* has to be done: the checksums, a copy in the encoder. The number stays at 5,500.

**A profile of the CPU shows what a program does while it's working. This program is waiting.** And while it waits for the disk, it doesn't even look at its messages. For that, you don't need a profile, you need a timetable: where was *this batch* in each millisecond of its life?

:::tip[Predict first]
There are 100 partitions, and each one has its own file. (a) How many times faster does the broker get if it writes all of them into *one* additional file and, in each round, only syncs that one? So everything is written twice. (b) In a closed loop, the finished broker manages about 23,000 batches per second. At which fixed rate do 99% still get their answer within 60 ms? (c) A colleague reads all of last week's data, as fast as the broker delivers them. What happens to the others on a laptop with a good SSD: nothing, a little slower, or ten times slower?
:::

## Milestone 6a: six numbers on one page

Before you make anything faster, make it visible. You don't need 200 metrics. You've got [six numbers](./12-project-sluice.md#six-numbers), and nearly everything that you'll ever ask about is the **distance** between two of them:

| Distance | Metric | What it tells you |
|---|---|---|
| end − high watermark | `sluice_unconfirmed_bytes` | the followers don't keep up, or the list is too short |
| end of the leader − end of the copy | `sluice_behind_bytes{copy}` | who's slow. Before it's off the list |
| high watermark − bookmark | `sluice_lag_seconds{group}` | consumers. In **seconds**, not in records ([Module 14](../14-messaging/index.md)) |
| high watermark − start | `sluice_kept_bytes` | the disk, and how much time a reader has left |
| epochs per minute | `sluice_new_leaders_total` | restlessness. Should be 0 on a normal day |
| copies − length of the list | `sluice_partitions_out_of_sync` | the most important alarm of all |

Then four about the loop, because everything passes through it: **rounds per second, time per round, batches per `Sync`, and the time of a `Sync` as a histogram**. These ten are enough to find everything in this chapter.

**[Common practice]** No label with the number of the partition if you've got more than a few hundred ([Module 15](../15-observability/03-metrics-and-cardinality.md)). Put the *worst* partition into the metric, and its name into the log or into `sluice describe`.

One more alarm belongs here, and it's no distance: **the loop hasn't finished a round for a second.** A broker that hangs in a `Sync` answers nobody, and it doesn't count anything either. So a separate goroutine has to look at the time of the last round. It's the only one that's allowed to say something about the loop from the outside.

## Milestone 6b: the timetable of a batch

Give each batch three timestamps at the leader: arrived, taken by the loop, on our disk. The fourth is the answer. Then subtract.

Here are three versions of the reference broker at 2,000 batches per second, on average:

| | Waits for the loop | Until it's on our disk | Until the others have it | Sum | Client, p50 |
|---|---:|---:|---:|---:|---:|
| as in Part 3 | 14 ms | 16 ms | **173 ms** | 203 ms | 259 ms |
| with a journal | 0.9 ms | 1.5 ms | 5.8 ms | 8.2 ms | 8.1 ms |
| with all steps below | 0.8 ms | 1.4 ms | 3.9 ms | 6.1 ms | 6.2 ms |

*(Three brokers, 100 partitions, 256 producers and one reader on one laptop, 1 KB per batch, on battery. Measured at broker 1.)*

Read the first line. The loop spends 88% of its time in `Sync`. A round takes about 13 ms, since it syncs about a dozen files, one after the other. And a batch has to pass several such rounds: at the leader, at both followers, and once more at the leader, which only then hears of it. In each of them, it waits for the files of *all the others*. That's why the third column is so large. It isn't the network. **It's other people's `Sync`s.**

:::note[It has to add up]
If the stages together are clearly less than what the client measures, a stage is missing. In the first line, 56 ms are missing: broker 1 leads only a third of the partitions there, and the other leader has twice as much to do. An average over *one* broker is no average. And don't forget the first column: whoever starts the clock inside of the loop doesn't see the queue in front of it, so of all things the part that grows under load.
:::

## Milestone 6c: seven steps, and one of them did nothing

Now you know where the time goes, and can choose. I made eight versions of the reference broker, each one with one idea more than the one before, and gave each of them three kinds of load, three times in turns:

| | Closed loop, batches/s | … longest gap | 2,000/s: p50 | 10,000/s: p50 | … p99 |
|---|---:|---:|---:|---:|---:|
| as in Part 3 | 5,000–6,500 | 79–93 ms | 309–332 ms | – | – |
| 1. + one journal | **15,500–20,300** | 256–677 ms | **8.4–8.8 ms** | – | – |
| 2. + more per question | 16,400–20,400 | 223–688 ms | 8.6–9.0 ms | 25–30 ms | 704–883 ms |
| 3. + leaders in balance | 15,800–19,200 | 236–365 ms | 8.4–8.7 ms | 19–22 ms | 38–501 ms |
| 4. + binary instead of JSON | 16,700–18,400 | 424–495 ms | 7.7–8.1 ms | 14–15 ms | 99–402 ms |
| 5. + batches aren't unpacked | 18,700–19,100 | 362–552 ms | 7.5–7.9 ms | 13–14 ms | 32–250 ms |
| 6. + spread the clean-up | 20,400–23,500 | **29–88 ms** | 7.5–7.8 ms | 13–14 ms | **31–70 ms** |
| 7. + leader and followers at the same time | 22,200–24,200 | 54–77 ms | **6.1–6.4 ms** | 13–14 ms | 41–54 ms |

*(The same computer and load, five batches in flight per producer in the closed loop, 4 seconds per run after 5 seconds of warming up. Smallest and largest of three runs. The first version doesn't reach 10,000.)*

**Look at the width of the ranges before you look at the numbers.** Three runs of the *same* program differ by 30% in the first column. Whoever measures each version once can "prove" whatever they like here.

**1. The journal** is the one that counts. Without it, a round with 100 partitions needs up to 100 `Sync`s, one after the other. With it, everything from a round also goes into one single file, and only this one is synced. The files of the partitions are written too, but the operating system may take its time for them. So each byte is written twice, and it's still three times as fast. In [Chapter 14](./14-sluice-log.md#one-sync-and-how-many-files), `filelab` had promised something like this. Here it is, in a real broker.

**2. More per question.** A follower got at most 20 records per question. With one partition, that was *the* limit: 625 rounds per second, 20 records each, and there's no more, with 37% of the time spent waiting. The number is easy to see in the ratio of batches to rounds, and invisible in every profile. With 100 partitions, it no longer plays a role, since each one rarely has 20 records. So the step did nothing *here*. I'd do it anyway, but I wouldn't tell anybody that it's faster.

**3. Leaders in balance.** After a plain start, the leaders were divided 0 / 34 / 66. One broker did two thirds of the work, and one did nothing. With three *machines*, that would be the greatest step after the journal. On one laptop, all of them share a disk, so you see nothing in the closed loop, and only a little at 10,000. **The lab is too small here, and not the idea.** That sentence belongs under the table, otherwise somebody will delete the code next year "because it doesn't bring anything".

**4. and 5. Fewer bytes to understand:** a binary format instead of JSON between brokers, and records that are passed on without being decoded. For the median at 10,000 per second, that's a third less, nearly all of it from step 4. At 2,000, you hardly see it. It's CPU, and that only counts where the loop is busy.

**6. Spreading the clean-up.** That one's my favorite. Now and then, the journal is full, and all partition files have to be synced before it may be reused. The simplest way does it all at once: 100 files, and the loop stands still for a quarter to half a second. In the average, that's invisible. In the longest gap, it's everything. The repair is to sync a few files per round, all the time. Same work, but the longest gap falls from 362–552 ms to 29–88.

**7. The leader and the followers at the same time.** So far, the leader wrote a batch to its disk, and then sent it. But it may send it before that, if it doesn't count *itself* before its own `Sync` has returned. Ongaro's [thesis on Raft](https://github.com/ongardie/dissertation) describes that in section 10.2.1. It "can remove a disk write from Raft's critical path". At 2,000 per second: 6.1 to 6.4 ms instead of 7.5 to 7.8. That's about one `Sync`.

:::danger[Step 7 has a trap]
A follower now can have a record that the *leader* doesn't have on its disk. If the leader loses power and comes back, its log is shorter than the follower's. If your rule says "whoever leads has everything", it's not true any more in this moment. The leader needs a new epoch after each restart, and mustn't answer anybody until it's got it. If you haven't tested exactly that, leave out step 7. It's one millisecond.
:::

### What I'd do

Steps 1 and 6 belong together, and I'd never go without them again. Step 3 because of the machines that I don't have here. The rest only when a number asks for it. That's [Module 16](../16-performance/11-optimization-catalog.md) in one sentence: most ideas are right, and make nothing faster.

## Which load test tells the truth?

Look at the table once more. The last version manages 22,000 to 24,000 in a closed loop. So how much can you promise to customers? I gave it fixed rates:

| Fixed rate | Really confirmed | p50 | p99 |
|---:|---:|---:|---:|
| 5,000 | all | 8–10 ms | 30–47 ms |
| 10,000 | all | 13–17 ms | 28–54 ms, once 121 |
| 15,000 | all | 18–53 ms | 63–275 ms |
| 20,000 | in one of three runs, just about | 24–338 ms | 104–918 ms |
| 25,000 | 23,300–24,700 | over 500 ms | over 1.2 s |

*(Version 7, three runs per line, nine at 10,000. On battery.)*

At 20,000, the broker *sometimes* manages it. One time, everything's fine, and the next time, a queue grows that never gets shorter. That's what the edge looks like from close up. In the closed loop, this edge doesn't exist, there's just a nice number.

In the closed loop, 256 producers with five batches each are on their way, and each one only sends the next batch when an answer has come. The generator is *polite*: if the broker stands still for 300 ms, it stands still, too, and these 300 ms are missing from the statistics. With a fixed rate, the batches keep coming, as real customers do. [Module 16](../16-performance/02-load-testing.md) explains why.

So both numbers have a meaning, but not the same one:

- **closed:** "it can't do more than that." A number for engineers who compare versions
- **open, at a fixed rate:** "this is what you get if you order that." A number for a promise

The specification asks for both. If you want to tell people one number, take the highest rate at which p99 still keeps its target. That's 10,000 here, less than half of the nice number. And in production, one broker is missing now and then, so go below that.

## The reader from last week

It's Tuesday, 11 o'clock. Somebody from the data team starts a job that reads a topic from the beginning. The broker has no problem with that. It reads files and sends them, as fast as it can.

The normal readers are a few seconds behind. What they want has just been written and is still in the page cache, so nobody touches the disk for them. The new one reads gigabytes, and all of that goes *through the same cache* and pushes out the new data. Now the disk has to read for everybody, while it should be syncing.

`cachelab` does it with 600 MB of memory and a file of 3 GB:

| Somebody reads old data | A normal read, p50 | p99 | … that had to go to the disk | Write and `Sync`, p50 |
|---|---:|---:|---:|---:|
| no | 24–28 µs | 60–68 µs | 1–2% | 1.1–1.2 ms |
| as fast as they can (625–659 MB/s) | **89–118 µs** | 366–403 µs | **50%** | 1.3 ms |
| … and tells the kernel to forget it | 25–29 µs | 213–262 µs | 28–29% | 1.2 ms |
| … and gets 100 MB/s at most | 28–30 µs | 65–72 µs | 2–4% | 1.0–1.1 ms |

*(One writer with about 30 MB/s, one reader five seconds behind. NVMe SSD, on battery, three runs.)*

**The mechanism is clearly there, and on this computer, it hardly hurts.** Half of the normal reads suddenly come from the disk instead of from memory, and take four times as long. But "four times" is 0.1 ms, because this SSD delivers more than 600 MB/s to the one and still has time for the others.

So don't take that as an all-clear, take it as a calculation. **[Approximation]** A network disk in the cloud is often limited to [125 MB/s](../01-engineering-foundations/02-numbers-you-should-know.md). The colleague would take all of it, and each `Sync` of the broker would stand in line behind their gigabytes. Then it's 11:02, and *all* producers are slow. Ask two questions about *your* disk: how many bytes per second does it give me, and who may take them?

Three remedies, from the simplest to the most expensive:

1. **A limit per client**, in bytes per second. The simplest way is an answer that comes later. Kafka calls it [quotas](https://kafka.apache.org/documentation/#design_quotas). It protects from the colleague, from a bug, and from a new consumer group at the same time.
2. **Tell the kernel that you don't need it any more.** `fadvise(DONTNEED)` for old segments, after they've been sent. In the table, the normal reads are nearly as fast as before. But it's no limit: the disk works just as hard.
3. **Keep old data elsewhere.** Old segments go to an object store, and readers of the past are sent there. That's called *tiered storage*, and it's a project of its own.

And one thing to look for in your own code: if `Fetch` reads from the disk *in the loop*, the whole broker waits for the colleague's gigabytes, whatever the page cache does. If so, let the loop only decide *what* may be read, up to which offset, and let another goroutine read. The core stays free of that: the answer contains a file and a range, not the bytes.

## Starting again

The specification asks for 5 seconds with 10 GB. I filled the reference broker, killed it with `kill -9`, and waited until it answered again:

| Records on its disk | Answers after | In sync everywhere |
|---:|---:|---:|
| 400 MB | 1.0–1.1 s | 1.0–1.1 s |
| 800 MB | 1.4–1.5 s | 1.4–1.5 s |
| 1,150 MB | 1.7–2.4 s | 1.7–2.5 s |

*(100 partitions, `TestRealStart`, two runs. The files are still in the page cache.)*

The time grows with the amount of data. That's the worst news in this chapter, since the amount of data grows by itself. **My reference broker misses the target.** It reads all of its files at every start, checks each checksum, and builds its index from that. With 10 GB, that would be 10 to 20 seconds, and with 1 TB, a quarter to half an hour. **[Approximation]** That's a straight line through three points.

You have a rule against this from [phase 1](./14-sluice-log.md#milestone-1b-start-again): everything but the last file of each partition is complete, so only read the last one. Calculate before you're satisfied with it: 100 partitions, and files of up to 64 MB. The last files alone can be **6.4 GB**. The rule was right for ten partitions.

With the journal, you know more. Everything before its last clean-up is on the disk, for all partitions at once. Whoever writes down these places only has to check what came afterwards, a few megabytes. The index for the rest comes from a small file next to it, or when somebody asks. Then the start depends on how much was written *lately*, and no longer on how much there is.

I leave that to you, on purpose. Beating the reference is easy here, and there's a number that proves it.

## Finished when

- the page with the ten metrics exists, and the alarm for "the loop stands still" has gone off once, on purpose
- the stages of a batch add up to what the client sees, within 10%
- a table like the one above, with *your* steps, at least three repetitions, and the lines that brought nothing
- three brokers on your computer: 20,000 batches per second in a closed loop, and p99 below 60 ms at 10,000 per second. If you don't reach that: the stage that prevents it, and what it would cost
- a reader of old data makes the p99 of the producers at most 20% worse
- start after `kill -9` with 10 GB: below 5 s, and you know what it depends on

## Experiment

```bash
cd projects/sluice
go test ./sluicesim -run TestRealLoad -real -parts 100 -inflight 5 -stats
go test ./sluicesim -run TestRealLoad -real -parts 100 -inflight 5 \
  -stats -fast journal
cd ../labs && go run ./22-advanced-projects/cachelab -dir /var/tmp
```

1. In the first run, look at the line with `STATS`. How many `Sync`s are there per round? Which part of the time is that?
2. Repeat both with `-parts 1`. Predict what happens to the advantage of the journal.
3. Give the second one `-rate 2000`, then 10000, 20000, and 40000. Where's your bend?

## Exercises

1. **Reasoning.** A `Sync` takes 1 ms. A round consists of taking in messages, one `Sync`, and sending. Why does the throughput still grow when *more* producers come, and where does that end?
2. **Debugging.** The p50 is good, and every 90 seconds, there's a gap of 400 ms on all partitions of one broker at the same time. Name three candidates, and the metric for each.
3. **Design.** One topic is allowed to lose data in a power failure (page views), and another one isn't (payments). Both are on the same broker with one journal. What do you save if you let the first one confirm before the `Sync`? What do you *not* save?
4. **Decision.** Your colleague has a version that's 8% faster in the closed loop. The p99.9 is 30% worse. In three of five runs. What do you say?

<details>
<summary>Solutions</summary>

1. While the loop syncs, the next batches gather in the channel. The
   more producers, the more batches share the next `Sync`. It's group
   commit, and nobody had to program a waiting time. It ends when a
   round takes longer because of the *bytes* and no longer because of
   the `Sync`: then each additional batch makes the round longer, and
   the queue grows.
2. The clean-up of the journal (time of a checkpoint, or simply the
   longest round). A segment that's deleted or created (count them, it
   takes a `SyncDir`). The disk itself, which moves data around or is
   too warm (time of a `Sync`, and what the *other* programs on this
   machine see). All partitions at once means: it's something in the
   loop or below it, not in one partition.
3. The page views get their answer sooner, by about 3 ms at our rates.
   You save no `Sync` at all, since the payments need it anyway. And
   the bytes go into the journal, too, unless you leave them out there.
   Only then does it get cheaper. And now somebody has to know for each
   topic which promise it has. The first question is whether anybody
   waits for the confirmation of a page view at all.
4. "Three of five" with a difference of 8%: that's within what my
   series show between two *equal* runs. So first: is it real? Then:
   the closed loop is the number for engineers. For customers, the
   p99.9 counts, and it's gotten worse. No, and thank you for measuring
   both.

</details>

## Common misconceptions

- **"The profile is flat, so the program is as fast as it can be."** Perhaps it's asleep.
- **"Writing twice is twice as slow."** What costs is the number of `Sync`s, not the number of bytes.
- **"It didn't help in the lab, so it's useless."** Ask first whether the lab has the bottleneck that it's meant for.
- **"Average 6 ms, so everything's fine."** And once a minute, everybody waits for 400.

## What breaks this design?

- **One loop is one core.** When taking in and sending use up the time that the `Sync` leaves, more cores don't help. Then you need several loops, each one with some of the partitions and with its own journal. Since the core knows nothing about the others, that's less work than it sounds.
- **The journal is one place.** If it's on a slow disk, everything is slow. If the disk has room for one more, give the journal its own.
- **A disk that's nearly full, or warm.** All the numbers here are from an SSD with a lot of free space, for a few seconds. **[Approximation]** Consumer SSDs can get several times slower under sustained load. Measure for half an hour once.

## Interview perspective

"Your service is slow, and the CPU is at 40%. What do you do?" Say: "Then it's waiting, and I want to know for what. I follow *one* request, with timestamps, until the parts add up to the whole." Then tell the story of the 20 records per question: 625 rounds, 20 each, that makes 12,500 at most, and no profile in the world shows that. If you're asked about throughput, always give two numbers and say which one is a promise.

## Solution to the prediction

(a) About three times as fast in the closed loop, and at 2,000 batches per second, the median falls from more than 300 ms to under 9. Writing twice costs little, and syncing a hundred files costs a lot. (b) At about 10,000, so at less than half. At 15,000, the p99 is already between 63 and 275 ms. (c) A little slower. A normal read takes four times as long, but that's 0.1 ms. The SSD still has room. With a network disk that delivers 125 MB/s, the answer would be "ten times", or worse.

## Summary

- Watch the distances between the six numbers, and the time of the last round.
- When a program waits, a profile is no help. A timetable per batch is, if it adds up.
- One `Sync` for everybody is the step that counts. Spread the clean-up, or you'll find it in the longest gap.
- Write down what didn't help, and why the lab may be wrong about it.
- Closed loop for comparing, open loop for promising.
- Somebody who reads the past needs a limit.

## Further reading

- [Why fsync is needed for data safety in Kafka or non-Byzantine protocols](https://www.redpanda.com/blog/why-fsync-is-needed-for-data-safety-in-kafka-or-non-byzantine-protocols) — Redpanda (type: engineering blog, by a competitor). Read it for the example with one single node, and compare it with the danger box in step 7.
- [Consensus: Bridging Theory and Practice](https://github.com/ongardie/dissertation) — Diego Ongaro (type: thesis). Chapter 10 is only 15 pages, and it's all about where the time goes.
- [Module 16: Where the time goes](../16-performance/01-where-the-time-goes.md) (type: chapter in this book). The timetable, once more in general.
