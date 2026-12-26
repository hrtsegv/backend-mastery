---
title: "Lag: 0. Lost: 308 events"
sidebar_label: Lag and backpressure
description: "How to tell that a consumer can't keep up, why the number of waiting messages is the wrong metric, what happens when it falls behind the retention, and how many messages a consumer should hold at a time. Measured with Kafka and RabbitMQ."
---

# Lag: 0. Lost: 308 events

*This story is constructed. The number is measured below.*

On Friday evening, a certificate expires, and the statistics service can no longer connect to Kafka. On Tuesday, somebody notices and repairs it. The service starts, reads, and an hour later the dashboard says: lag 0. Everything green.

Two weeks later, the monthly report is ready, and a whole day is missing. No program has reported an error, neither the service nor the broker. The topic kept its events for three days.

:::tip[Predict first]
A consumer's lag is 50,000 messages. Is that bad? What else do you need to know? Second question: a RabbitMQ consumer is 2 ms away from the broker and confirms each message. How many messages per second does it manage if it may hold one at a time, and how many if it may hold 100?
:::

## Lag is a time, not a number

The **lag** of a consumer is the distance between the end of the log and its position. Every tool shows it as a number of messages. That's the wrong unit:

| Topic | Lag | Arrivals | In time |
|---|---:|---:|---:|
| Clicks | 50,000 | 20,000 per s | **2.5 seconds** |
| Orders | 300 | 1 per s | 5 minutes |
| Contracts | 3 | 1 per hour | **3 hours** |

An alarm at "more than 10,000 messages" rings for the first one all the time, and never for the third. What everyone wants to know is: **how old is the oldest event that isn't done yet?** It's comparable across all topics, and it can be compared with what was promised: "confirmations within a minute".

You can measure it in the consumer: the present time minus the time in the event, for each event. Broken consumers don't measure, though, so you also need a view from the *outside*: the time of the event at the committed position. SQS has this ready-made (`ApproximateAgeOfOldestMessage`).

Three more traps:

- **The sum hides a partition.** 47 partitions have a lag of 0 and one stands still. The average is excellent. Look at the *maximum*.
- **A consumer without a position has no lag.** If its group is gone, there's no line in the chart, and no alarm. "No data" has to be an alarm too.
- **Lag 0 doesn't mean "done".** It means "position at the end". See the title.

### Rising, falling, or constant?

A single value says little. The *direction* says almost everything:

- **Constant and small**: healthy. 0 isn't the aim, because batches need something to collect.
- **Constant and large**: it's exactly as fast as the arrivals, but doesn't catch up. Any further disturbance adds to it.
- **Rising steadily**: too slow. Calculate when the retention will be reached.
- **Rising in one partition**: a hot key or a poison message ([Chapter 8](./08-retries-and-dead-letters.md)).
- **Rising, but the position stands still**: the consumer hangs, or the group is in an endless rebalance ([Chapter 7](./07-rebalancing.md)), or a transaction is open ([Chapter 5](./05-producers-and-transactions.md)).
- **Falling**: calculate when it's over ([Chapter 1](./01-why-asynchronous.md#the-backlog-has-to-be-paid-back)).

## Lag beyond the retention

In Kafka, nobody slows down a producer because a consumer is slow. The log grows, and what is older than the retention is deleted, **whether somebody has read it or not**. `laglab` recreates the story: a topic keeps events for 4 seconds, and three consumers are away for 8 seconds:

```text
when they come back: position about 399, the log now begins at 707

auto.offset.reset=earliest   308 events were never read. No error
auto.offset.reset=latest     808 events were never read. No error
auto.offset.reset=none       stops: OFFSET_OUT_OF_RANGE
```

The consumer asks for offset 399, which no longer exists. What happens then is decided by a setting that most people only know from the first start of a group:

- `earliest`: continue at the *present* beginning. The gap is skipped silently.
- `latest`: continue at the end. It skips the gap *and* everything that would still have been there. **[Implementation detail]** This is the default in the Java client.
- `none`: an error. A person has to decide.

For everything where a missing event is an error, `none` is right. For the first start of a new group, set the position by hand once.

And the retention must be longer than your longest outage. Calculate it like this: *how long until somebody notices, on the longest weekend of the year, plus the time for the repair, plus the time to catch up.* Seven days is a good start, three isn't. Storage is cheaper than an answer to the question of which day is missing. An alarm belongs at half of the retention.

## Queues: who slows down whom?

In a queue, the broker *pushes* messages to the consumer. If it sends as fast as it can, a slow consumer drowns. So there's a limit: only so many **unconfirmed** messages at the same time. In RabbitMQ it's called **prefetch**, in JetStream `MaxAckPending`. It's credit-based flow control ([Module 10](../10-scalability/08-backpressure-and-flow-control.md)): each confirmation gives back one credit.

How large should it be? The first part of the experiment: one consumer, 2 ms away (there and back), which has nothing to do except to confirm:

| Prefetch | Messages/s |
|---:|---:|
| 1 | **234** |
| 3 | 680 |
| 10 | 1,821 |
| 30 | 5,548 |
| 100 | 14,882 |
| 300 | 46,868 |
| 1,000 | 94,814 |

With 1, the consumer waits a whole round trip after each message, plus the time that the broker needs for the confirmation. It's about 4 ms per message, no matter how fast the consumer is. Up to 300, the throughput grows almost in proportion. That's the bandwidth-delay product from [Module 3](../03-networking/04-tcp-data-flow.md): what is on the way must be enough for the whole round trip.

So as much as possible? The second part: 1,000 messages arrive at once for two consumers. One needs 1 ms per message, the other 10 ms:

| Prefetch | Done by the fast one | Done by the slow one | All done after |
|---:|---:|---:|---:|
| 1 | 808 | 192 | 2.5 s |
| 10 | 876 | 124 | **1.3 s** |
| 100 | 807 | 193 | 2.0 s |
| 1,000 | **500** | **500** | **5.2 s** |

With 1,000, the broker gives half to each at once. The fast one is finished after half a second and then watches, while the slow one works on its 500. The messages have been *handed out*, and nobody else can get them.

A large prefetch turns one common queue into many separate ones, with all the disadvantages from [Module 10](../10-scalability/01-queueing-for-engineers.md#one-queue-or-many). In addition, a crash repeats up to 1,000 messages, and all of them are in the memory of the consumer.

**A rule to start with:** prefetch ≈ round trip ÷ time per message, plus a small reserve, and at least 1 per worker in the process.

- Work of 1 ms, 2 ms away: 3 to 10.
- Work of 100 ms: 1 or 2 per worker. More only does harm.
- Work of almost nothing: 100 to 300. That's also the range that the [RabbitMQ documentation](https://www.rabbitmq.com/docs/confirms) gives for optimal throughput.

**[Implementation detail]** Without a setting, RabbitMQ has no limit for classic queues, and quorum queues allow at most 2,000. Always set it.

### Kafka does the same differently

A Kafka consumer *pulls*. If it doesn't ask, nothing comes, and so it can't drown. The counterpart of prefetch is what the client fetches in advance (`max.partition.fetch.bytes`, `max.poll.records`) and what your program passes on to its goroutines. The mistake that is possible here too: an unlimited channel between the polling and the work. Then the backlog moves from the broker, where it's safe, into the memory of your process ([Module 5](../05-go-concurrency/03-bounded-concurrency.md)).

## And the producer?

Backpressure means that the slow one makes the fast one slower. With a broker in between, this chain is *interrupted*, and that's its purpose. So somebody has to decide what happens if the buffer gets full:

| | A long queue | A full disk |
|---|---|---|
| Kafka | deletes old events by retention | the broker stops |
| RabbitMQ | grows, or refuses at `x-max-length`, or throws away the oldest one | blocks all producers when memory or disk run low |
| SQS | grows. Deletes after 4 days (default) | not your problem |

Each of these is a decision about *who loses*: the producer (gets an error), the consumer (misses something) or the operator (gets up at night). If you haven't decided, the default has.

RabbitMQ also slows down individual connections if they send faster than the queue can store ([flow control](https://www.rabbitmq.com/docs/flow-control)). You then see producers that are "slow" without having an error.

## Too slow: what now?

In this order, from cheap to expensive:

1. **Is it really too slow, or is it hanging?** Look at the position, not only at the lag.
2. **What is it waiting for?** Batches for the database, one query less per event.
3. **More parallel work**, by key ([Chapter 6](./06-consumers.md#how-do-you-get-faster)).
4. **More consumers**, up to the number of partitions.
5. **Do less.** Aggregate, skip outdated versions: if there are 40 price changes for the same product in the backlog, only the last one counts.
6. **Decide what may be lost.** Login codes from an hour ago. Sensor values from yesterday.

Before you need it, find out how fast you can be at most: stop the consumer in a test environment for an hour, start it, and measure how quickly the lag falls. That's your real capacity. Most teams know only their load.

### Catching up does harm to others

During catch-up, the consumer runs at full speed, and the database behind it gets ten times the normal load. If it's shared with the shop, the *repair* of the statistics becomes the outage of the shop. So limit the speed, and watch the slowest part.

## What breaks this design?

- **An alarm on the number of messages**, with the same threshold for all topics.
- **Autoscaling by CPU.** A consumer that waits for a database has 5% CPU and a growing lag.
- **Old messages have priority over new ones.** After an outage, everybody waits, including those who come now. Move the backlog aside if newer ones matter more.
- **The time of the event is missing** or it's the time of sending. Then nobody can measure how late something is.
- **Prefetch 1,000 with work of ten seconds.** Restarting this consumer gives back 1,000 messages, and for hours nobody else could get them.
- **A chain of topics.** Each stage has a lag of 30 seconds, and with six stages it's three minutes. Measure from the beginning to the end.

## Experiment

```bash
cd projects/labs/14-messaging
docker compose up -d --wait k1 k2 k3 rabbit && cd ..
go run ./14-messaging/laglab      # 45 seconds
```

Change the distance to 10 ms in each direction, and predict the first table. With which prefetch do you now reach 5,000 per second? Then see how Kafka shows the lag:

```bash
docker exec bem-messaging-k1-1 /opt/kafka/bin/kafka-consumer-groups.sh \
  --bootstrap-server localhost:19092 --describe --all-groups
```

Which column is missing for the question "how late are we?"

## Exercises

1. **Calculation.** 800 events per second arrive, the consumer manages 1,000. It was away for 5 hours. When has it caught up? The retention is 24 hours. How long may it be away at most, so that nothing is lost? Consider that the retention keeps running while it's catching up.
2. **Debugging.** The lag of a group is constant at about 200,000. CPU of the consumers 15%. More consumers don't change anything. Name three possible causes, and for each a measurement that would confirm or exclude it.
3. **Design.** A consumer sends push messages to phones. 10 workers, 50 ms each, the broker is 5 ms away. Choose the prefetch, the limit for the length of the queue, and a time after which a message is no longer sent. Give reasons.
4. **Production.** For your most important consumer: how long is the retention, how long would an outage remain unnoticed, and how fast can it catch up? Is the first number larger than the sum of the others?

## Common misconceptions

- **"Lag must be 0."** It must be *bounded*, in time.
- **"Kafka keeps the messages until they've been read."** It keeps them until the retention is over. It doesn't know who still needs them.
- **"A high prefetch is faster."** For a single fast consumer. With several of different speeds, it's the opposite.
- **"The queue protects the database."** Only if the consumers are limited. Otherwise it collects the load and then delivers it all at once.

## Interview perspective

"How do you monitor a consumer?" "Lag" is half an answer. The other half: in seconds, the maximum over the partitions, with the direction. Then connect it with the retention: "I want to know a day in advance when we'd lose data." If you're asked about prefetch, explain both sides with numbers: too small, and it waits for the network. Too large, and a slow consumer sits on work that others could do. That shows that you don't look for a setting, but for the balance behind it.

## Solution to the prediction

It can't be said. At 20,000 events per second, it's 2.5 seconds. At one per second, it's 14 hours. You need the arrival rate or, better, the age of the oldest event, and the direction in which it moves.

234 per second with one, 14,882 with 100. With one, each message costs a whole round trip and the confirmation, about 4 ms.

## Summary

Measure lag as time: how old is the oldest event that isn't done? Look at the maximum over all partitions and at the direction. In Kafka, a slow consumer slows nobody down, but events disappear after the retention, and with `earliest` or `latest`, the gap is skipped without an error. So the retention must be longer than noticing, repairing and catching up together. In queues, the number of unconfirmed messages limits what a consumer holds: too few, and it waits for the network. Too many, and it holds work that others could do. If the buffer becomes full, somebody loses: the producer, the consumer or the operator. Decide who, before it happens.

## Further reading

- [Consumer acknowledgements and publisher confirms](https://www.rabbitmq.com/docs/confirms) — RabbitMQ (type: documentation). With a section on prefetch and throughput.
- [Avoiding insurmountable queue backlogs](https://aws.amazon.com/builders-library/avoiding-insurmountable-queue-backlogs/) — David Yanacek, Amazon (type: engineering article). Age as a metric, and techniques for many customers in one queue.
- [Design: push vs. pull](https://kafka.apache.org/44/design/design/) — Apache Kafka (type: documentation). Why the consumer asks and the broker doesn't send.
