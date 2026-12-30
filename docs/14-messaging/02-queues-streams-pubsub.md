---
title: "The new team wants the events from last month"
sidebar_label: Queues, streams, pub/sub
description: "Three models behind many products: hand out work, keep a history, tell everybody who is listening. Four questions that tell them apart, asked to real servers: RabbitMQ, Kafka with a consumer group, Kafka with a share group, and NATS JetStream."
---

# The new team wants the events from last month

*This story is constructed.*

For two years, a company has been sending its orders through a message queue. It works. Then there's a new team that wants to build a recommendation system. "We'll just read the orders of the last month from the queue."

But there's nothing in it. A queue is empty when it works well. Every message was deleted as soon as it was done.

At another company, it's the other way round. It has been using Kafka for everything for two years, for converting videos too. One video takes 40 minutes. Behind it in the same partition, 300 short clips are waiting, and nine of ten consumers have nothing to do.

Both companies chose a good product, and the wrong model.

:::tip[Predict first]
Four consumers share the work. One message takes three seconds, all others 2 ms. How many of the others have to wait for the slow one: in RabbitMQ, in Kafka with a consumer group? Second question: a consumer dies in the middle of a message. How does the broker find out, and how long does it take?
:::

## Three models

**Queue: hand out work.** Each message is for *one* worker. When it's done, it's deleted. The state is in the broker: which message is waiting, in progress, done.

**Stream: keep a history.** Messages are appended to a log and stay there. Every reader has its own *position*. Reading changes nothing. The state is mostly one number per reader.

**Pub/sub: tell those who are listening.** Everybody who is connected at this moment gets a copy. Whoever isn't there misses it. The state is nothing at all.

```mermaid
flowchart LR
  subgraph Queue
    direction LR
    P1[sender] --> Q["m5 · m4 · m3"] --> W1[worker 1: m1]
    Q --> W2[worker 2: m2]
  end
  subgraph Stream
    direction LR
    P2[sender] --> L["0 · 1 · 2 · 3 · 4 · 5 · 6"]
    L -- "position 6" --> R1[invoices]
    L -- "position 2" --> R2[statistics]
  end
  subgraph PubSub["Pub/sub"]
    direction LR
    P3[sender] --> S1[connected: gets it]
    P3 -.-> S2[not connected: misses it]
  end
```

Almost every product can do more than one of them today. RabbitMQ has streams, Kafka has queues, NATS has all three. So ask about the *model you're using*, not about the product.

## Four questions to four systems

`shapelab` asks real servers the same four questions, each with 4 consumers:

| | A new service sees, of 400 old messages | One message takes 3 s: how many of 399 wait | A consumer dies: its work waits | Wrong order per customer, of 2,000 |
|---|---:|---:|---:|---:|
| RabbitMQ 4.4, quorum queue | **0** | 9 | 0.0 s | 54 |
| Kafka 4.4, consumer group, 8 partitions | 400 | **99** | 4.5 s | **0** |
| Kafka 4.4, share group, 2 partitions | 400 | 9 | 0.0 s | 69 |
| NATS 2.15, JetStream consumer | 400 | 9 | 5.0 s | 19 |

### Can somebody new read the old ones?

In a queue, no. A copy of each message goes into every queue that exists *at that moment*. In a stream, yes, as far back as the retention goes. That's the difference from the first story. It isn't only useful for new teams: after a bug you can read everything again, too.

### Who waits for a slow one?

In the queue, everybody takes the next free message. Only nine wait: those that the slow consumer had already fetched in advance ([prefetch, Chapter 9](./09-lag-and-backpressure.md)).

In Kafka's consumer group, each partition belongs to *one* consumer, and it works through it in order. Whatever is in the same partition behind the slow message waits, and the consumer's other partition too. That's 99 of 399, a quarter. (In a later run it was 49, one partition: the consumer had already finished the other one.) That's the second story.

### How does the broker notice a death?

There are two ways, and they're very different:

- **The connection breaks.** The operating system closes the connections of a dead process, and the broker notices at once. RabbitMQ and share groups then hand out the messages again, in less than 0.1 seconds.
- **Time passes.** Kafka's consumer group waits until there haven't been any signs of life for a while (`session.timeout.ms`, 45 s by default, 5 s in the lab). JetStream waits for each message until the time for its confirmation is up (`AckWait`, 30 s by default, 5 s in the lab).

The first way is fast, but doesn't recognize everything. If the *machine* dies, or the process hangs, the connection stays open. Then RabbitMQ has to wait too: for its heartbeat, or for the time limit for a confirmation, which is [30 minutes](https://www.rabbitmq.com/docs/consumers) by default. The second way recognizes everything, but late. And with every fixed time, there's the question of what happens if somebody is only slow: then two are working on the same message ([Module 11](../11-distributed-foundations/07-failure-detection-and-membership.md)).

### Is the order right?

Only in the consumer group, because each customer is in one partition, and a partition has one consumer. In all the others, two messages from the same customer are worked on by two consumers at the same time, and the second can be finished first.

**The second and the fourth column are the same coin.** If nobody has to wait for a slow message, order can't be kept. If order is kept, somebody has to wait. No product can do both. The question is only *how finely* it is divided: the partition is a coarse unit. Finer would be "one after the other per customer". Some systems can do that:

- **SQS FIFO**: a message group per customer. Only this group waits.
- **RabbitMQ**: a queue with a *single active consumer*, or many queues by hash.
- **Pulsar**: a subscription of the type `Key_Shared`.
- **Your own program**: read a partition, and distribute it to goroutines by key ([Chapter 6](./06-consumers.md)).

## What is the smallest unit?

Behind the four questions, there's a single one: **what does the broker remember about each reader?**

| | Remembers | As a result |
|---|---|---|
| **Position** (Kafka's consumer group) | one number per partition: "done up to here" | cheap, even with a billion messages. But: "5 is done, 4 isn't" can't be expressed |
| **State per message** (RabbitMQ, SQS, share groups, JetStream) | for each open message: with whom, since when, and which attempt it is | single messages can be repeated, rejected, delayed. It costs memory and a write per message |

Everything else follows from this. The position is why a failed message stops a whole partition ([Chapter 8](./08-retries-and-dead-letters.md)). State per message is why there's a limit on open messages: SQS allows [about 120,000 per queue](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/sqs-visibility-timeout.html), JetStream 1,000 per consumer by default.

## The products

Products change, so this table has a date: December 2026. Look for the *model* in each row.

| | Model | Order | Kept | Strengths | Pay attention to |
|---|---|---|---|---|---|
| **Kafka** 4.4 | log; share groups as a queue | per partition | by time or size, or compacted | throughput, history, many readers, a large ecosystem | the partition limits parallelism. Several servers to operate |
| **RabbitMQ** 4.4 | queue; streams as a log | per queue with one consumer | until confirmed | flexible routing, delay per message, priorities | long queues. A new reader sees nothing old |
| **NATS JetStream** 2.15 | log with state per message | per subject, with one open message | by limits, or until confirmed | small, one program, easy to operate | fsync only every two minutes by default ([Chapter 4](./04-broker-replication.md)) |
| **SQS** | queue | only FIFO, per group | up to 14 days | nothing to operate, no capacity to plan | no reading back. FIFO has lower limits |
| **SNS** | pub/sub in front of queues | only FIFO | no | one event into many queues | nearly always together with SQS |
| **Pulsar** | log with state per message | per key or partition | by time, also on cheap storage | many tenants, computing and storage separate | more parts to operate |
| **PostgreSQL** table | queue | as you program it | as you program it | in the same transaction as your data | thousands of messages per second, not hundreds of thousands |
| **Redis** pub/sub | pub/sub | per connection | no | very simple and fast | whoever is away misses it |

The last two rows belong in this table. For many services, the best queue is a table in the database they already have.

And plain NATS without JetStream is pub/sub too. "The cache entry is invalid" may be lost if there's also a time limit. "The order was paid" may not.

## How do you choose?

Not by throughput. All of them can do more than most companies need. In this order:

1. **Work or fact?** "Convert this video": queue. "The order was placed": log.
2. **Does somebody want to read it again?** A second reader, a rebuild after a bug: log.
3. **Does order matter, and for what?** Per customer: partitions or groups. If it doesn't matter: a queue is easier.
4. **How different are the messages?** From 1 ms to 40 minutes: queue. All the same: both.
5. **What do you already operate?** A second system for messages costs more than any missing function.

Many companies need both: a log for events *between* services and a queue for tasks *within* one.

### Work that takes 40 minutes

This doesn't fit well anywhere. In Kafka, it blocks the partition. In RabbitMQ and SQS, the time for the confirmation runs out, and a second consumer begins (SQS: at most 12 hours in total). What helps:

- **Extend regularly.** Every minute, the worker says "still working on it". SQS calls it `ChangeMessageVisibility`, JetStream `InProgress`, share groups *renew*.
- **Better: separate the order from the work.** The message only says "job 17 is new". The state of the job, its progress and its lease are in a database. The message is confirmed after one second. You'll build this in [P2.7](./14-project-job-queue.md).

## What breaks this design?

- **A queue per receiver, but nobody creates it.** The new service is started, but its queue is only created with the first connection. Everything before that is missing.
- **A queue whose consumer no longer exists.** The service was switched off a year ago. Its queue is still getting a copy of everything, until the disk is full.
- **Kafka as a job queue for long tasks.** See above.
- **Pub/sub for something important.** It works in every test, since everyone is connected there. It breaks at every deployment.
- **One topic for everything.** 200 kinds of events in one topic, and each reader throws away 99%.
- **One topic per customer.** 50,000 topics. Each partition costs memory, files and time during a failover.

## Experiment

```bash
cd projects/labs/14-messaging
docker compose up -d --wait k1 k2 k3 nats rabbit && cd ..
go run ./14-messaging/shapelab      # 70 seconds
```

Three changes, each with a prediction. Give RabbitMQ a prefetch of 1. Give the share group a topic with 8 partitions instead of 2. Give JetStream `MaxAckPending: 1`. Which column changes in each case, and what gets worse in exchange?

## Exercises

1. **Design.** Assign a model to each and give a reason: (a) scale an uploaded image, (b) prices for a trading screen, 1,000 per second, (c) changes to customer data for five other services, (d) send 2 million newsletters, (e) temperatures of 10,000 devices for a report and for an alarm.
2. **By hand.** Two consumers, a queue with the messages `A1 A2 B1`, prefetch 1. `A1` takes 5 seconds, all others one. Write down who finishes what and when. How can you force A1 to be finished before A2, and what does it cost?
3. **Debugging.** An SQS queue has a visibility timeout of 30 seconds. The work usually takes 5 seconds, sometimes 45. In the statistics, there are more jobs done than sent. Explain it step by step. Name two solutions.
4. **Production.** Go through the queues and topics of your system. For each: which of the three models, and does the use fit? Is there one that nobody reads?

## Common misconceptions

- **"Kafka is a faster queue."** It's a log. A queue made of it has a different unit of waiting: the partition.
- **"Queues guarantee order: first in, first out."** They *hand out* in order. With two consumers, nobody knows which one finishes first.
- **"The message is deleted when it's delivered."** When it's *confirmed*. In between, it's invisible, and can come again.
- **"We need Kafka because of the load."** Calculate it first. 200 messages per second are no load for any of these systems.

## Interview perspective

"RabbitMQ or Kafka?" is really a question about models. First ask back: work or facts, read again or not, order or not. Then the decision almost follows by itself. The sentence "either somebody waits for the slow message or the order is lost" shows that you've understood what lies behind the products. A weak answer compares messages per second.

## Solution to the prediction

In RabbitMQ, 9: those already fetched by the slow consumer (its prefetch was 10). In the consumer group 99, everything in the partitions of this consumer.

Either because the connection breaks: then at once. Or because a time runs out: with Kafka's consumer group 45 seconds by default, with JetStream 30. If a process hangs without dying, only the second way remains, and with RabbitMQ it can take 30 minutes.

## Summary

There are three models: a queue hands out work and forgets it, a stream keeps everything and every reader has a position, pub/sub only reaches those who are there. The difference lies in what the broker remembers about each reader: one number, or the state of every open message. With a number, everything can be read again and the order is kept, but a slow message stops all those behind it. With state per message, only the message itself waits, but the order is lost. Choose by the task: work or facts, reading again, order, how different the messages are, and what you already operate.

## Further reading

- [Kafka: a Distributed Messaging System for Log Processing](https://notes.stephenholiday.com/Kafka.pdf) — Kreps, Narkhede, Rao, 2011 (type: paper). Seven pages. Section 3 explains why the broker should only remember a position, and nothing about single messages.
- [Consumers](https://www.rabbitmq.com/docs/consumers) — RabbitMQ (type: documentation). Confirmation, time limits, single active consumer.
- [JetStream model deep dive](https://docs.nats.io/using-nats/developer/develop_jetstream/model_deep_dive) — NATS (type: documentation). How one system offers log, queue and pub/sub on the same storage.
