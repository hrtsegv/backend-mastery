---
title: "14 · Messaging & Event-Driven Systems"
description: Asynchronous systems from principles — queues, streams, brokers, partitions, consumer groups, delivery guarantees, retries and dead letter queues, backpressure, the outbox and CDC, event sourcing and CQRS, schema evolution, stream processing.
---

# 14 · Messaging & Event-Driven Systems

<span class="status status--draft">draft</span> · Stage 4 · Size L · Prerequisites: [07](../07-storage-engines/index.md), [11](../11-distributed-foundations/index.md), [13](../13-consensus-and-coordination/index.md)

## Why this module exists

A service writes to the database and then publishes an event; the publish fails; nothing downstream ever learns about the order. A consumer processes a message, crashes before committing the offset, and processes it again — sending the second email. A consumer group rebalance stops the whole pipeline for four minutes because of one slow consumer. A "poison" message is retried forever and blocks its partition. Kafka is configured for "exactly-once" and a duplicate charge occurs anyway.

Messaging decouples systems in time and load, and in exchange takes away the things synchronous systems make easy: knowing whether something happened, in what order, and exactly once. This module teaches the underlying model — a partitioned, replicated log with cooperative consumers — and the end-to-end reasoning needed to build event-driven systems that are actually correct.

## You should be able to

- Decide sync vs. async from constraints and say what asynchrony gives up (visibility, consistency, debuggability).
- Distinguish queues, streams, and pub/sub by semantics (retention, replay, ordering, fan-out) and map RabbitMQ, Kafka, NATS JetStream, SQS/SNS, and Pulsar onto those semantics.
- Explain log-based brokers in depth: partitions, offsets, segments, retention, compaction, ISR replication and `acks`, high watermark, producer idempotence and epochs, transactions — and what Kafka's "exactly-once" actually covers.
- Explain how partitions bound parallelism and ordering; design keys accordingly; explain consumer groups, offset commits, lag, and rebalancing (eager vs. cooperative) and why a rebalance is an outage in disguise.
- Design end-to-end delivery guarantees: at-least-once plus idempotent consumers, dedup strategies, atomic consume-process-commit patterns.
- Design failure handling: retries with backoff, retry topics, DLQs, poison-message isolation, and the tension between retry and ordering.
- Explain backpressure and flow control in messaging: lag as a signal, bounded prefetch, credit-based flow control (NATS, AMQP), what happens when consumers fall behind.
- Explain the dual-write problem and implement the transactional outbox and inbox patterns; explain CDC (logical decoding, Debezium) and its ordering and schema properties.
- Explain event sourcing and CQRS — what they buy, their costs (rebuilds, snapshots, schema evolution, eventual consistency of views) — and when not to use them.
- Design event schemas with compatibility rules and evolution strategies.
- Explain stream processing: stateful operators, windows, event time vs. processing time, watermarks, checkpoints, exactly-once in the Flink/Kafka Streams sense, reprocessing.

## Chapters

1. [The mail server is down, and nobody can buy anything](./01-why-asynchronous.md) — time, space and load, what you give up, and how long a backlog lasts.
2. [The new team wants the events from last month](./02-queues-streams-pubsub.md) — three models, four questions to four real brokers, and how to choose.
3. [Finding offset 123,456 with eleven comparisons](./03-the-log.md) — segments, batches, retention, compaction.
4. [Three copies, a confirmation, and 1,178 lost records](./04-broker-replication.md) — in-sync replicas, the high watermark, epochs, and what "confirmed" means.
5. [Exactly once in Kafka, and 8,376 mails for 6,000 orders](./05-producers-and-transactions.md) — sequence numbers, transactions, and the boundary.
6. [Twelve consumers, as fast as six](./06-consumers.md) — groups, positions, order per key, parallel work.
7. [The deployment that stopped everything for four minutes](./07-rebalancing.md) — three protocols, two clocks, and a chain reaction.
8. [The one message that stopped 160,000 others](./08-retries-and-dead-letters.md) — broken events, broken surroundings, and the order.
9. [Lag: 0. Lost: 308 events](./09-lag-and-backpressure.md) — lag as time, retention, prefetch, and who slows down whom.
10. [867 orders that nobody ever heard of](./10-outbox-and-cdc.md) — two systems and one crash, the gap in the sequence, logical decoding, the inbox.
11. [The balance was right, but nobody could explain it](./11-event-sourcing-and-cqrs.md) — history instead of state, projections, and when it's worth it.
12. [Twelve euros instead of twelve fifty, and no error anywhere](./12-schema-evolution.md) — eight changes in two formats, renaming in use, registries.
13. [When is 10:25 over?](./13-stream-processing.md) — event time, watermarks, state, checkpoints, doing it again.
14. [Project P2.7: Durable job queue](./14-project-job-queue.md)
15. [Project P3.5: Event processing system](./15-project-event-processing.md)
16. [Checkpoint](./16-checkpoint.md) — eight observations, seven orders, a storm, a thousand good events, six decisions, and a rubric.

A good place for a break is after Chapter 9. Chapters 1 to 9 are about the broker and its clients, and 10 to 13 about what is built with them.

## Experiments

Nine of the labs use real servers: three Kafka brokers, NATS, RabbitMQ and PostgreSQL, all in one compose file. Commands and running times are in `projects/labs/14-messaging/README.md`.

| Experiment | What it shows |
|---|---|
| `asynclab` | A simulated shop: four calls or one message, and the backlog after an outage of ten minutes |
| `shapelab` | The same four questions to RabbitMQ, Kafka, share groups and JetStream |
| `loglab` | Kafka's files: 1,147 or 117,731 events per second, a search, and a compaction step by step |
| `ackslab` | Five ways to kill the leader of a partition: 0, 1,178 or 7,930 confirmed records missing |
| `txlab` | Lost answers, crashes, one open transaction, and the price per transaction |
| `grouplab` | When to commit, how to work in parallel, and what 9 instead of 6 partitions do |
| `rebalancelab` | A deployment and a sudden death with three protocols and static members |
| `poisonlab` | Five policies for a broken event, and for a broken database |
| `laglab` | Prefetch from 1 to 1,000, and a consumer that was away for too long |
| `outboxlab` | `id > last` loses 867 of 21,046 events. Four repairs |
| `eslab` | A balance from events: conflicts, snapshots, projections |
| `schemalab` | Eight changes to an event in JSON and Protobuf |
| `windowlab` | Watermarks, a silent partition, and three kinds of checkpoints |

The Kafka cluster needs about 1.2 GB of memory. The measured numbers come from Go 1.26.6, Kafka 4.4.0, NATS 2.15.4, RabbitMQ 4.4.2 and PostgreSQL 18.7 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U **on battery**, with all servers on one computer and one disk. Some timeouts are shorter than in production, so that the labs end quickly. The chapters say where this matters.

## Projects

- [**P2.7 — Durable job queue**](./14-project-job-queue.md): one interface and one test suite for two implementations, on the log from P2.2 and on PostgreSQL. Leases, attempts, dead letters, order per key, and a comparison. Code: `projects/jobqueue/`.
- [**P3.5 — Event processing system**](./15-project-event-processing.md): partitions with an owner, windows in event time, position, state and result in one transaction, reprocessing, and a chaos test that compares every number with the truth. Code: `projects/streamproc/`.

## Source expedition

One question for three systems: **what exactly happens, in order, when a consumer dies in the middle of a batch?**

1. **[franz-go](https://github.com/twmb/franz-go/blob/v1.22.5/pkg/kgo/consumer_group.go)**, `consumer_group.go`. Follow `heartbeat` and find out what the client does when the answer is "a rebalance is in progress", and what it does when the answer is "I don't know you". In which order do the callback `OnPartitionsRevoked`, the last commit and the end of fetching take place? What is different in `OnPartitionsLost`?
2. **[Kafka's `LogSegment`](https://github.com/apache/kafka/blob/4.4.0/storage/src/main/java/org/apache/kafka/storage/internals/log/LogSegment.java)**. The successor asks for an offset. Follow `read` and `translateOffset` down to the position in the file. Then read `recover`: what does a broker do with the last segment after a crash, and how does it recognize where the usable part ends? Compare it with your WAL from P2.2.
3. **[JetStream's consumer model](https://docs.nats.io/nats-concepts/jetstream/consumers)**, documentation. Here there's no owner of a partition. Which state does the server keep per message, and what exactly triggers the new delivery after `AckWait`?

Write half a page: the sequence for each of the three, with the number that determines how long the messages wait, and whether *other* messages are held up.

## Interview perspective

Messaging questions probe delivery semantics: "how do you avoid processing twice?", "how do you keep ordering?", "what happens when a consumer is slow?", "how do you publish an event and update the database atomically?". Strong answers use "at least once plus idempotent" precisely, name the place where a repetition is recognized, and know the outbox. Weak answers say "Kafka is exactly-once". Four drawings carry most conversations: the two steps with a crash in between, the partition with its one owner, the dead letter that lets later events through, and the transaction that ends at the edge of Kafka.

## Checkpoint

[Seven orders, one storm and a thousand good events](./16-checkpoint.md): eight observations to judge, duplicate and missing payments traced through producer, broker and consumer, a group that no longer gets anything done, a dead letter queue that has destroyed the order, and six decisions for a parcel company.
