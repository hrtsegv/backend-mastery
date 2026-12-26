---
title: "The one message that stopped 160,000 others"
sidebar_label: Retries and dead letters
description: "What to do with an event that fails: wait, skip, retry later, or park the customer it belongs to. Every choice pays with time, with completeness or with the order. Measured for a broken event and for a service that is down."
---

# The one message that stopped 160,000 others

*This story is constructed. The mechanism is measured below.*

A shop sends an event for every order. One customer has a name with a character that the invoice service can't handle. The program fails, doesn't commit its position, starts again, reads the same event, and fails.

It does so for the whole weekend. The partition contains the events of a thousand customers. None of them gets an invoice.

On Monday, the team adds a dead letter queue: after five failures, an event is put aside, and the next one is handled. On Wednesday, the *tax service* is down for two minutes. 6,000 perfectly fine events fail and are put aside. For some customers, "order cancelled" is then handled without "order placed" ever having been there.

:::tip[Predict first]
A partition contains the events of 1,000 customers. You put a broken event aside and go on. Which events are now handled *wrongly*, although nothing is wrong with them? Second question: a service that you need for every event is down for two minutes. Is a dead letter queue the right answer?
:::

## Two completely different failures

| | The event is the problem | The surroundings are the problem |
|---|---|---|
| Examples | broken content, a bug, an unknown customer | database down, timeout, too many requests |
| Who is affected? | this event | **all** events |
| Does waiting help? | never | yes, always |
| The right reaction | put it aside, go on | **stop**, and try the same event again |
| The wrong reaction | try again forever: everything stands still | put it aside: thousands of good events in the dead letter queue |

Most of the damage is done by treating both in the same way. So the first question in the error handling isn't "how often do we retry?" but "**whose fault is it?**"

You can often tell by the error: "invalid JSON" is the event, "connection refused" is the surroundings. If it isn't clear, statistics help: if one event in 10,000 fails, it's the event. If ten in a row fail, it's the surroundings, and then the consumer should stop. That's a circuit breaker ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md)) that pauses reading instead of skipping.

## Five policies, two failures

`poisonlab` simulates one partition for an hour: 50 events per second from 1,000 customers. "Not handled" counts events that are lying somewhere at the end. "Too early" counts events that were handled while an earlier event of the same customer was still missing.

**One event in 20,000 can never be processed:**

| Policy | Longest wait | Not handled | Too early |
|---|---:|---:|---:|
| Retry in place until it works | – | **160,635** | 0 |
| Retry in place 5 times, then dead letter | 15 s | 9 | 686 |
| Dead letter queue at once | 0 s | 9 | 686 |
| Retry topics (10 s, 60 s, 600 s), then dead letter | 0 s | 9 | 686 |
| Retry topics, the customer's later events follow | 0 s | 695 | **0** |

**A service that every event needs is down for two minutes:**

| Policy | Longest wait | Not handled | Too early |
|---|---:|---:|---:|
| Retry in place until it works | 121 s | **0** | **0** |
| Retry in place 5 times, then dead letter | 120 s | 7 | 1,072 |
| Dead letter queue at once | 0 s | **5,966** | **144,050** |
| Retry topics | 670 s | 0 | 28,770 |
| Retry topics, the customer's later events follow | 670 s | 0 | 0 |

There is no policy that wins in both tables. The simplest one, "retry in place", is the worst for the first failure and the best for the second one.

The number 686 is the one that is missing in most discussions. Nine events were put aside, and 686 events that weren't broken were handled in a state in which something was missing. The dead letter queue has solved the standstill, and has quietly given up the order.

## The tension: waiting or order

You can't have all three of these:

1. A failed event is retried **later**.
2. The others **don't wait** for it.
3. The **order** is kept.

If you want order, somebody has to wait. The only choice is *who*:

- **The whole partition**: retry in place. Simple, and everybody waits.
- **Only this customer**: later events of the same key are held back until the first one is done. That's the last line of the tables: 695 events wait, but they belong to at most nine customers.
- **Nobody**: then the receivers have to be able to live with gaps.

The third way is often possible, and then it's the best. Ask what the event does:

| The event | Does order matter? |
|---|---|
| "the address is now X", with a version number | no: ignore older versions |
| "send this mail" | hardly |
| "add 5 to the counter" | no, but it must not be done twice |
| "placed", "paid", "cancelled" as steps of one order | **yes** |

A version in the event often turns the last case into the first: the receiver sees that version 7 has arrived and 6 hasn't, and knows that something is missing.

## Parking a customer

The last policy needs a memory: which keys are parked? This isn't difficult, but it has to be thought through:

1. An event fails. Write the key into a table `parked`, put the event into the retry topic, and commit the position.
2. For each later event, look first: is its key parked? If so, put it behind the others, without trying.
3. When the first one has succeeded, handle those behind it **in their order**, then remove the key.
4. If the first one has failed for good, the key stays parked, and a person has to decide.

The table belongs in the same database as the effects, and it has to survive a change of consumers: after a rebalance ([Chapter 7](./07-rebalancing.md)), somebody else has the partition.

Is it worth it? If ten customers out of a million are parked, and each case is looked at the same day, yes. If nobody looks, you've built a very complicated way to forget customers.

## Retry topics

Kafka has no "please again in ten minutes" for a consumer group. A consumer has one position per partition. So you build it out of topics:

```text
orders ──► consumer ──(fails)──► orders.retry.10s
                                      └──► orders.retry.1m ──► orders.dlq
```

Each retry topic has a consumer that waits until the first event is old enough. Since all events in a topic wait for the same time, the first is always due first. That's the reason for one topic per waiting time.

Three details:

- **Waiting isn't sleeping.** A consumer that sleeps for ten minutes doesn't call `poll`, and is thrown out of the group. Pause the partition, and keep polling.
- **Write first, then commit.** If you commit the position and then crash before writing to the retry topic, the event is gone.
- **Take the context along** in headers: original topic, partition, offset, number of attempts, time of the first failure, error. Without it, nobody can do anything with the event later.

Other systems have this built in:

| | Later again | Counting | Then |
|---|---|---|---|
| RabbitMQ 4.4, quorum queue | delayed retry per queue | failed deliveries. Limit 20 by default since 4.0 | dead letter exchange, if there is one. **Otherwise the message is dropped** |
| SQS | visibility timeout per message | receive count, `maxReceiveCount` | dead letter queue |
| NATS JetStream | `NakWithDelay`, a list of waiting times | `MaxDeliver`, unlimited by default | stays in the stream, but is no longer delivered |
| Kafka, share group | release, or the lock expires (30 s) | delivery count, limit 5 by default | given up. A dead letter topic can be set for the group |

**[Implementation detail]** All of them are the defaults of the versions in this module, and they differ a lot. Look at the last column for the system you use: what happens to a message after the last attempt, if you haven't configured anything? For RabbitMQ and Kafka's share groups, the answer is that nobody ever sees it again.

RabbitMQ has another trap: dead lettering is "at most once" by default. While the message moves from one queue to the other, it can get lost. Quorum queues can do it safely, but you have to switch it on ([documentation](https://www.rabbitmq.com/docs/quorum-queues)).

And Amazon writes in its documentation for ordered queues: [don't use a dead letter queue with a FIFO queue](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/sqs-dead-letter-queues.html) if you don't want to break the exact order. That's the same insight as the 686.

## A dead letter queue is a promise

It says: "Somebody will look at it." If nobody does, it's a trash can with storage costs. What belongs to it:

1. **An alarm on the first event**, not on the thousandth. And one on the *age* of the oldest one.
2. **An owner.** Not "the platform team", but those who know the content.
3. **The reason**, readable next to the event.
4. **A way back**: after the bug is fixed, back into the main topic, singly or all. It's needed at the worst moment, so practise it.
5. **A longer retention** than the main topic. If the events are deleted after seven days and somebody looks after eight, everything is gone. With SQS standard queues, the age isn't even reset when a message moves.
6. **The rules for personal data.** The queue contains customers' data, often with the error message, and is read by more people than the database.

The way back has the order problem once more: an event from Monday is handled on Thursday. "The address is now X" overwrites Wednesday's address. So versions pay off here too.

## How often, how long?

The rules from [Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md) apply: waiting times that grow, with some randomness, and a budget. Two things are different here:

**There is no impatient user.** Retrying for an hour or a day is possible. The limit follows from the question of when the result becomes useless.

**Every attempt costs the others something.** With "in place", five attempts with 1, 2, 4 and 8 seconds of waiting are 15 seconds of standstill for the whole partition. Suppose 50 events arrive per second, each needs 10 ms, and one in a thousand fails. Then every 20 seconds bring 10 seconds of work and 15 seconds of standstill. This partition never catches up again.

## What breaks this design?

- **The catch-all.** `if err != nil { sendToDLQ(msg) }`. The next database restart empties the topic into the dead letter queue within a minute.
- **An endless loop between two topics.** An event goes to the retry topic, comes back, fails, goes there again. The number of attempts must travel in the header.
- **The dead letter queue isn't reachable.** What then? Not committing is right. Everything stops, but nothing is lost.
- **Failing slowly.** The event doesn't cause an error but takes 40 minutes. No retry counts that. Every event needs a deadline.
- **Out of memory.** The event kills the process. There's no error that could be caught, and no counter that is increased. Only a count *before* the attempt helps: "this is attempt 6 of this event".
- **A retry that does half of it again.** The first attempt has sent the mail and then failed at the database.

## Experiment

```bash
cd projects/labs
go run ./14-messaging/poisonlab      # 1 second, no server needed
```

Write a sixth policy that combines the best lines of both tables: if several different events fail in a row, stop and retry in place. If only one fails, put it aside. After how many failures in a row do you stop? Which numbers do you expect in both tables?

## Exercises

1. **By hand.** A partition contains `A1 B1 A2 C1 B2 A3`. `A1` fails permanently. Write down for each of the five policies which events are handled, and in which order.
2. **Code review.** `for attempt := 0; attempt < 10; attempt++ { if err := handle(msg); err == nil { break }; time.Sleep(time.Minute) }; consumer.Commit(msg)`. There are three errors. Find them.
3. **Design.** Payments: "authorized", "captured", "refunded". 0.01% fail permanently, and a person needs about a day per case. Decide on a policy. What does the customer service see?
4. **Production.** Look into a dead letter queue of your system. How old is the oldest message? Who knows what is to be done with it? Try to send one back.

## Common misconceptions

- **"With a dead letter queue, nothing gets lost."** It just lies somewhere else. For the customer, it's lost until somebody acts.
- **"Retry topics keep the order within a topic, so the order is kept."** Within the retry topic. Compared with the events that weren't retried, it isn't.
- **"More attempts are safer."** Not with a broken event. And during an outage, no fixed number is right.
- **"The exception tells us everything."** "Timeout" can be the database, or this one event that starts an enormous query.

## Interview perspective

"What do you do with a message that can't be processed?" "Dead letter queue" is the answer everybody gives. The good answer first distinguishes between a broken event and broken surroundings, and says that the queue is right only for the first. Then comes the order: whoever puts an event aside handles the later ones too early. If you then ask whether the order matters for *this* event, and mention parking a key as the middle way, you've shown that you have operated something like this. Finish with who looks into the queue.

## Solution to the prediction

All later events of the *same customer*. They are intact, but they are handled in a state in which one is missing. In the experiment, 9 broken events were followed by 686 of these. The other customers aren't affected.

No. During the outage, *every* event fails, and none is broken. The dead letter queue got 5,966 good events, and 144,050 were handled too early. Stopping and trying the same event again is right: two minutes of delay, nothing lost, everything in order.

## Summary

Distinguish between a broken event and broken surroundings. For a broken one, waiting never helps: put it aside, and everything else goes on. With broken surroundings, all events fail: stop and try the same one again. Retrying later, not making the others wait, and keeping the order don't go together. Either the partition waits, or only the affected key, or the receivers can deal with gaps, for example with versions. Retry topics are the usual construction in Kafka, and other systems have it built in, with very different defaults for the end. A dead letter queue is a promise that somebody looks into it: an alarm on the first message, an owner, the reason, a practised way back.

## Further reading

- [Quorum queues: poison message handling](https://www.rabbitmq.com/docs/quorum-queues) — RabbitMQ (type: documentation). When a delivery counts as failed, what happens at the limit, and how dead lettering becomes safe.
- [Dead-letter queues](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/sqs-dead-letter-queues.html) — Amazon SQS (type: documentation). Short, with the notes on order and on retention.
- [KIP-932: Queues for Kafka](https://cwiki.apache.org/confluence/display/KAFKA/KIP-932%3A+Queues+for+Kafka) — Apache Kafka (type: design document). The states of a single record: available, acquired, acknowledged, archived.
