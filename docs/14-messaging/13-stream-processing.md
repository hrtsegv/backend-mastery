---
title: "When is 10:25 over?"
sidebar_label: Stream processing
description: "Counting events per minute sounds simple, until they arrive late and in the wrong order. Two clocks, windows, watermarks, idle partitions, and state that survives a crash because it's saved together with the position."
---

# When is 10:25 over?

*This story is constructed. The effects are measured below.*

A dashboard shows the orders per minute. At 10:20 the number falls by a quarter, stays there for eight minutes, and is three times as high as usual at 10:28. The alarm goes off, twice. An expert team spends an hour looking for the reason.

The customers have ordered evenly all the time. One of four consumers had stood still for eight minutes. The dashboard counts events when they *arrive*, not when they *happened*.

The team changes it: now the time in the event counts. The next question comes at once: when is the number for 10:25 final? An event from 10:25 can still arrive at 10:26, at 10:40, or tomorrow, when a phone finds a network again.

:::tip[Predict first]
You count events per minute, by the time at which they happened. Most arrive within a second, but some are minutes late. When do you publish the number for a minute? What does it cost to wait longer, and what does it cost not to? Second question: your program has counted 5 million events in memory and crashes. Its position in the topic was saved a second ago. What is the count after the restart?
:::

## Two clocks

- **Event time**: when it happened. It's in the event.
- **Processing time**: when your program sees it.

`windowlab` creates 720,000 events in an hour. 95% arrive after a fraction of a second. 5% come from phones with a bad connection and are a minute late on average. And the consumer of one of four partitions stands still from minute 20 to 28:

| Minute | 10 | 19 | 20 | 22 | 24 | 25 | 28 | 30 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| happened | 11,936 | 11,959 | 12,005 | 11,822 | 12,031 | 12,016 | 12,100 | 12,074 |
| arrived | 11,917 | 11,946 | 9,091 | 8,941 | 8,979 | 9,039 | **35,688** | 12,026 |

The second line shows how your *pipeline* is doing. The first one shows how your *business* is doing. Both are useful, but they answer different questions.

There is one more argument for event time, and it's the strongest: **only event time can be repeated.** If you read last week's events again today, every count by processing time is different. By event time, the same comes out. Without this, there is no correction of a bug and no test.

## Windows

An endless stream has no end at which a sum could be printed. So you cut it into pieces:

| Window | Example | An event is in ... |
|---|---|---|
| **fixed** (tumbling) | each full minute | exactly one |
| **sliding** (hopping) | the last 10 minutes, every minute | several (here ten) |
| **session** | until nothing has come for 30 minutes | one, whose end nobody knows in advance |

Session windows are the most difficult ones: a late event can *connect* two finished sessions into one.

For every open window and every key, the program must remember something. A count is small. "All events of the window" isn't. A sliding window of 24 hours that moves every minute has 1,440 open windows *per key*.

## The watermark

A program can't know whether there will be another event from 10:25. It can only make an assumption, and this assumption has a name. The **watermark** is a statement: *"I don't expect any more events that are older than T."* When the watermark passes the end of a window, the window is closed and its result is sent.

The usual assumption is: "the newest event that I've seen, minus a tolerance". `windowlab` measures seven variants:

| Watermark | Result after | Too late | Worst minute |
|---|---:|---:|---:|
| The newest event | 0 s | 48,022 | −27.8% |
| The newest minus 10 s | 10 s | 39,012 | −27.1% |
| The newest minus 60 s | 60 s | 28,525 | −26.0% |
| The newest minus 300 s | 300 s | 8,978 | −24.5% |
| **Per partition** minus 10 s, the slowest one counts | 46 s | 17,025 | −2.9% |
| Per partition minus 300 s | 341 s | 110 | −0.1% |
| Per partition minus 10 s, **corrections** for 10 minutes | 46 s | **0** | **0.0%** |

("Result after" is the average delay after the end of the minute. "Worst minute" is the largest error of a published minute.)

**The first four lines** wait longer and longer, and the worst minute hardly gets better. The reason is the partition that stood still. The others went on, "the newest event" was from minute 28, and everything from the slow partition was too late.

**Per partition** solves this. The program keeps the newest time for each partition and takes the **smallest**. If one partition is behind, the watermark waits for it. A delay of the pipeline no longer produces wrong numbers, but late ones.

What remains are the phones. No tolerance solves this completely: with 300 seconds there are still 110 events that are later, and every result comes more than five minutes late.

**Corrections** are the way out. The result is published early, and if something else arrives, it's published again. 17,025 corrections in an hour, and in the end every minute is right. The price: the receiver must be able to deal with a number that changes. It has to *replace* ("minute 25: 12,016"), not add. That's an idempotent write with the key (window, key).

So there are three things you can't have at the same time: **early, complete, and final**. Choose two:

- early and final: a few percent are missing. Fine for a dashboard.
- complete and final: come back tomorrow. Right for an invoice.
- early and complete (later): corrections. The receiver has to join in.

### The partition with nothing to say

"The smallest partition counts" has a trap. In the third part of the experiment, one of four partitions has no more events from minute 10 on, because its customers are asleep. Its newest event is from minute 10. So the watermark stands still, forever:

| | Minutes closed | Events held in open windows |
|---|---:|---:|
| The slowest partition counts | **9 of 30** | 251,751 |
| Without partitions that are idle for 30 s | 29 of 30 | 11,731 |

No results, no error, and a memory that grows. This is one of the most frequent problems with new pipelines, usually in the test environment, where there are few events. The solution: a partition from which nothing has come for a while doesn't count. In Flink, that's called [`withIdleness`](https://nightlies.apache.org/flink/flink-docs-stable/docs/dev/datastream/event-time/generating_watermarks/).

But "nothing has come" can mean that nobody has written, or that the partition can't be reached. In the second case, ignoring it is wrong. A producer that sends a sign of life every few seconds makes the difference visible.

## State that survives a crash

The counts are in memory. The program crashes. What does it know afterwards? In the fourth part, a program counts 721,025 events, saves something every 10,000, and crashes five times:

| What is saved | Counted | Difference |
|---|---:|---:|
| The position. The counts were only in memory | 41,025 | **−680,000** |
| The counts, then the position, in two steps | 771,025 | **+50,000** |
| Both **together** | 721,025 | **0** |

It's the same sentence as in [Module 13](../13-consensus-and-coordination/12-exactly-once-effects.md), for the third time in this book: the memory of what has been done and the effect must become permanent in *one* step. The events between the last checkpoint and the crash are read again, but that doesn't matter, because the counts go back to the checkpoint as well.

There are three ways to "together":

1. **Both in one database.** The position is a row next to the results, in the same transaction. It's the simplest way, it works with any database, and you'll use it in [P3.5](./15-project-event-processing.md).
2. **Both in the broker.** Kafka Streams writes every change of state into a topic, and state, output and position are in one Kafka transaction ([Chapter 5](./05-producers-and-transactions.md)).
3. **A picture of the whole system.** Flink sends **barriers** through the stream, between the events. When an operator has received the barrier from all inputs, it saves its state. All states belong to the same position in the stream, although nobody ever stopped the whole system ([documentation](https://nightlies.apache.org/flink/flink-docs-stable/docs/concepts/stateful-stream-processing/)). The idea is the snapshot algorithm by Chandy and Lamport from 1985.

All three only cover *their own* state. If the program sends a mail or calls another service, that happens again after a crash. For this boundary, [Chapter 5](./05-producers-and-transactions.md#the-boundary) applies.

### How large does the state get?

"Count per customer and hour, 10 million customers, corrections for one day" makes 25 open windows for up to 10 million keys. With 50 bytes each, that is 12.5 GB. That's no longer a map in memory, but an embedded storage engine ([Module 7](../07-storage-engines/06-lsm-trees.md)), usually RocksDB, with checkpoints that only save what is new.

After a crash or a rebalance, this state must be at the new place. Loading 12.5 GB at 100 MB/s takes two minutes, and for these two minutes nothing happens. That's why consumers with state need sticky assignment and static membership ([Chapter 7](./07-rebalancing.md)) much more than those without.

## Joining

Two streams: orders and payments. You want both together. The order comes at 10:15, the payment at 10:17, or the other way round. So the program has to *keep* what arrived first until the other one comes, and it must decide how long. Every join of two streams is a window, even if nobody says so.

A stream with a table (order with customer data) looks simpler. The question here is: with which state of the customer? The present one, or the one at the time of the order? If you process last week's events again, the two answers differ.

And both need the same number of partitions and the same key. Otherwise the two halves of a pair arrive at different consumers.

## Doing it all again

There was a bug, and the results of the last week are wrong. This is what logs are for: go back to the old position, and calculate again. What you need for it:

1. The events must still be there (retention).
2. The result has to be the same again: event time, no random numbers, no calls to services whose answer has changed.
3. A **second** consumer group, writing to a **second** table. When it has caught up, switch over. If something is wrong, switch back. Don't overwrite the results that people are looking at.
4. No effects to the outside. Nobody wants last week's mails again.
5. Capacity. Seven days of events at ten times the normal speed take 17 hours, and load the broker and the databases the whole time. ([Module 20](../20-system-design/13-event-processing.md) counts a whole year again in an hour, from an archive that holds only 14 bytes of each event.)

## Do you need an engine?

Flink and Kafka Streams solve state, windows, watermarks and checkpoints. They also bring a system with its own operation and its own errors. A decision aid:

| Your task | Sufficient |
|---|---|
| Per event: check, convert, pass on | a normal consumer |
| Counts per minute into a database that you have | a consumer with position and results in one transaction |
| A dashboard | often a database that can count quickly, with a query |
| Joins of several streams, sessions, gigabytes of state | an engine |

A nightly job over yesterday's data is complete, final, repeatable, and understood by everyone. If nobody needs the result before tomorrow, it's the better solution.

## What breaks this design?

- **A clock that's wrong.** One phone thinks it's 2031. With "the newest event", the watermark jumps to 2031, and from then on everything is too late. Limit times from the future.
- **Events that are too late disappear silently.** Count them. If the number grows, the assumption is wrong.
- **A key with half of all events.** It's in one partition, and one consumer counts alone ([Module 10](../10-scalability/05-partitioning-and-sharding.md#the-hottest-key-is-the-limit)). Count in two stages: first on several consumers, then add up.
- **State without an end.** "All customers seen so far" grows forever. Every state needs a date on which it's forgotten.
- **A changed program with the old state.** The new version has another window size. What does the checkpoint mean now?
- **The results are written with "+1".** After a crash, or with corrections, they're wrong. Write "minute 25 = 12,016".

## Experiment

```bash
cd projects/labs
go run ./14-messaging/windowlab      # 1 second, no server needed
```

Give one event a time that is ten hours in the future. What happens to each line of the second part? Then add a rule that protects you from it. What does it do with an event from a phone whose clock is 5 minutes fast?

## Exercises

1. **By hand.** Windows of one minute, tolerance 10 s, one partition. The events arrive in this order, with these times: 10:00:05, 10:00:50, 10:01:08, 10:00:58, 10:01:12, 10:00:59. When is the window 10:00 closed, and with which count?
2. **Calculation.** Sliding window of one hour that moves every 5 minutes, 2 million active keys, 40 bytes per count, corrections for 30 minutes. How much state is this at most? How does it change if you store counts for 5 minutes and add up 12 of them when reading?
3. **Design.** Invoice per customer and month from usage events. Late events can come up to three days later. When do you create the invoice? What happens to an event that arrives on the fourth day?
4. **Production.** Find a chart in your company whose x-axis is processing time without anybody having written it down. What does it show when a consumer stands still?

## Common misconceptions

- **"The watermark guarantees that everything is there."** It's an assumption. A good system counts how often it was wrong.
- **"With exactly-once, there are no duplicates."** In the state of the engine. In the database behind it only if you do something for it.
- **"Real time is more accurate than a nightly job."** It's earlier. The nightly job is more complete.
- **"Late events are an exception."** After every standstill of a consumer, *all* events are late.

## Interview perspective

"Count the clicks per minute, over all users, in real time." The follow-up question that everything depends on: by which time? Then: what about late ones? If you name event time, a watermark per partition, and corrections with a replacing write, you have the core. If you then ask who uses the number and whether it has to be early or exact, you show that you know why there's no general answer. For the crash, one sentence is enough: state and position in the same step.

## Solution to the prediction

There is no right moment. If you wait briefly, events are missing. If you wait long, the result comes late, and something can still be missing. Either you accept a known error, or you publish early and correct. In the experiment, a tolerance of 10 seconds *per partition* had an error of at most 2.9%, and with corrections, all minutes were right in the end.

The count starts at zero, and the program goes on at the saved position. The 5 million are lost, without any error. Position and counts belong together, in one step.

## Summary

Count by the time in the event, not by the time of arrival: only then does the same come out when you repeat it. A watermark is the assumption that nothing older will come. Calculate it per partition and take the smallest one, otherwise a slow consumer produces wrong numbers. Leave out idle partitions, otherwise nothing is ever finished. Early, complete and final aren't possible together: either you accept an error, or you wait, or you publish corrections that replace the old value. State must be saved together with the position, in the same database, in a transaction of the broker, or with barriers through the whole system. Then you can process old events again, into a second table.

## Further reading

- [The world beyond batch: Streaming 101](https://www.oreilly.com/radar/the-world-beyond-batch-streaming-101/) — Tyler Akidau, 2015 (type: article). The clearest introduction to event time, windows and completeness.
- [The Dataflow Model](https://www.vldb.org/pvldb/vol8/p1792-Akidau.pdf) — Akidau et al., VLDB 2015 (type: paper). What, where, when, how: four questions that describe every aggregation of a stream.
- [Stateful stream processing](https://nightlies.apache.org/flink/flink-docs-stable/docs/concepts/stateful-stream-processing/) — Apache Flink (type: documentation). Barriers, aligned and unaligned checkpoints, with good pictures.
