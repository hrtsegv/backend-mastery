---
title: "14 · Messaging & Event-Driven Systems"
description: Asynchronous systems from principles — queues, streams, brokers, partitions, consumer groups, delivery guarantees, retries and DLQs, backpressure, the outbox and CDC, event sourcing and CQRS, schema evolution, stream processing.
---

# 14 · Messaging & Event-Driven Systems

<span class="status status--planned">planned</span> · Stage 4 · Size L · Prerequisites: [07](../07-storage-engines/index.md), [11](../11-distributed-foundations/index.md), [13](../13-consensus-and-coordination/index.md)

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

## Planned chapters

1. **Why asynchronous** — decoupling in time, space, and load; what you give up; the sync/async decision.
2. **Queues, streams, pub/sub** — semantics and the product landscape as instances of them.
3. **Log-based brokers in depth** — partitions, segments, indexes, retention, compaction; ISR replication, `acks`, high watermark, leader epochs; producer idempotence; transactions and the boundary of "exactly-once".
4. **Consumers** — groups, assignment, rebalancing protocols, offset commits, lag, ordering per key, parallelism limits.
5. **Delivery guarantees end to end** — at-least-once + idempotent sinks, dedup windows, consume-process-commit atomicity patterns; worked examples with duplicates injected.
6. **Failure handling** — retries, backoff, retry topics, DLQs, poison messages, ordering vs. retry.
7. **Backpressure and flow control** — lag, prefetch, credit-based flow, slow consumers, when to shed.
8. **The dual-write problem, outbox, and CDC** — the failure demonstrated, outbox and inbox patterns, logical decoding, Debezium, ordering and schema in CDC streams.
9. **Event sourcing and CQRS** — what they actually buy, their costs, when not.
10. **Schema evolution for events** — compatibility modes, registries, versioning, upcasting.
11. **Stream processing** — state, windows, watermarks, checkpoints, exactly-once semantics, reprocessing; a small processing engine on top of P3.5.
12. **Checkpoint.**

## Projects

- **P2.7 — Durable job queue.** Two implementations against one interface and one test suite: on the WAL from P2.2, and on PostgreSQL with `SELECT ... FOR UPDATE SKIP LOCKED`. At-least-once delivery, visibility timeouts, retries with backoff, DLQ, per-key ordering, consumer groups; a comparison of throughput, latency, and operational characteristics.
- **P3.5 — Event processing system.** Partitioned consumers with checkpointing, idempotent sinks, windowed aggregation with watermarks, cooperative rebalancing, and reprocessing from a given offset; chaos tests for consumer crashes mid-batch.

## Source expedition

Kafka's log segment and index format (documentation plus the `LogSegment` code); NATS JetStream's stream/consumer model; a Go consumer-group implementation (for example `franz-go`'s group coordinator). Question: "what exactly happens, in order, when a consumer dies mid-batch?"

## Interview perspective

Messaging questions probe delivery semantics: "how do you avoid processing twice?", "how do you keep ordering?", "what happens when a consumer is slow?", "how do you publish an event and update the database atomically?". Strong answers use "at-least-once plus idempotent" precisely and know the outbox pattern; weak answers say "Kafka is exactly-once".

## Checkpoint

Theme: three incidents — duplicate payments traced through producer, broker, and consumer configurations; a rebalancing storm with consumer logs; and a lag incident where a DLQ policy interacts badly with ordering. Diagnose, explain, redesign.
