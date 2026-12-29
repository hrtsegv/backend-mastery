---
title: "Twelve consumers, as fast as six"
sidebar_label: Consumers
description: "How a group shares partitions, when to commit the position, and what a crash in the middle of a batch costs with each strategy. Why more consumers sometimes don't help, how to work in parallel and keep the order per customer, and why more partitions later break it."
---

# Twelve consumers, as fast as six

*This story is constructed. The effects are measured below.*

A topic has six partitions, and the consumers are behind. The team starts six more. Nothing gets faster. They look at the metrics: half of the consumers have nothing to do.

So they give each consumer 16 goroutines that take the events from a channel. Now it's ten times as fast. The next day, some customers have an address from the day before yesterday: two changes of the same customer were made in the wrong order.

Then somebody raises the number of partitions from 6 to 9. On this day, the order goes wrong for two thirds of all customers.

:::tip[Predict first]
A consumer gets 200 events per poll and commits its position after each batch. It dies in the middle of a batch. Which events are done twice, which aren't done at all? And if it commits *before* the work? Second question: how do you get 16 events of a partition done at the same time without two events of one customer overtaking each other?
:::

## A group shares partitions

A **consumer group** is a name. All consumers with the same name share the partitions of a topic, and each partition belongs to **exactly one** consumer of the group. Another group with a different name gets all events once more.

```text
topic with 6 partitions         0   1   2   3   4   5
group "invoices", 3 consumers  [── A ──][── B ──][── C ──]
group "statistics", 1          [──────────  D  ──────────]
group "mails", 8 consumers      E   F   G   H   I   J    (K, L: idle)
```

From this follows the limit: **no more consumers can work than there are partitions.**

And from this follows the order: the producer sends events with the same key into the same partition (`hash(key) % number of partitions`), the partition keeps them in the order in which they were written, and only one consumer reads it. **[Guaranteed]** Order exists within one partition, and nowhere else.

So the key is the most important decision about a topic. It answers the question "*what* must stay in order?":

- `customer_id`: all changes of a customer.
- `order_id`: finer, and distributed more evenly. But two orders of the same customer can overtake each other.
- no key: distributed evenly, no order.
- `country`: three values, so at most three busy partitions ([hot keys, Module 10](../10-scalability/05-partitioning-and-sharding.md#the-hottest-key-is-the-limit)).

## The position

The consumer remembers per partition how far it has got, and stores this number in the broker: it **commits** the offset. After a crash, its successor continues there. The number says "everything before this is done". It can't say "everything except 17".

The only question is *when* to commit. `grouplab` lets a consumer die ten times in the middle of a batch (4,000 events, 200 per poll) and looks at what became of the events:

| The position is committed ... | Not processed | Processed twice |
|---|---:|---:|
| before the work | **700** | 0 |
| after the work | 0 | **1,300** |
| by a timer, as far as *polled* | **700** | 0 |
| by a timer, only what is *finished* | 0 | 762 |
| after every event | 0 | 0 |

**Before the work** is "at most once": what was polled and not finished is lost. **After the work** is "at least once": everything since the last commit is done again.

The last line looks perfect, but isn't. In the lab, the consumer dies *between* two events, never between the work and the commit. In reality this can happen. Then this one event is done twice. And there's one request to the broker per event, which costs a lot: in most systems, more than the work itself.

So the usual choice is: commit after the work, every few seconds or per batch, and make the work **idempotent** ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)). The size of the batch only decides *how much* is repeated. (If you write a client yourself, there's one more trap: [a position that comes from an old generation](../22-advanced-projects/15-sluice-consumers.md#milestone-2c-the-bookmark).)

### The automatic commit

Most clients commit automatically every five seconds. Whether that's safe depends on *what* they commit, and that isn't the same everywhere:

- The Java client commits in `poll()`, and only what the *previous* `poll` returned. If you process everything before the next call, this is "at least once". `franz-go` does the same by default.
- If you hand the events to other threads or goroutines and poll again immediately, the client believes they're done. That's the third line of the table (the lab imitates it with `GreedyAutoCommit`): **700 lost events**, and no error.

Even Jepsen [had to correct a report](https://jepsen.io/analyses/bufstream-0.1.0) because the documentation and the behaviour of the clients contradicted each other on this point. Don't rely on it. In Go: `kgo.AutoCommitMarks()`, and mark an event only when it's done. That's the fourth line.

### Or store it yourself

If the result goes into a database, the position can be stored there too, in the same transaction:

```sql
BEGIN;
UPDATE balances SET cents = cents + 500 WHERE customer = 'ana';
UPDATE consumer_position SET next_offset = 4712
 WHERE topic = 'payments' AND partition = 3;
COMMIT;
```

There's no moment any more in which one is stored and the other isn't. Then `cents + 500` is allowed, although it isn't idempotent. When the consumer gets a partition, it asks the database for the position and not the broker.

One danger remains: two consumers that both believe they have partition 3. The slow one writes a position that is too old. So the `UPDATE` needs a condition, `AND next_offset = 4711`. If it doesn't hit a row, somebody else has the partition: throw everything away and stop. That's a fencing token ([Module 13](../13-consensus-and-coordination/10-locks-and-leases.md)), made of the position itself.

This is the pattern in [P3.5](./15-project-event-processing.md).

## How do you get faster?

The second part: 6,000 events from 100 customers, 5 ms of work each (waiting for a database, for example), and a topic with 6 partitions that contain 840, 1,440, 1,020, 1,020, 1,080 and 600 events:

| | Events/s | Wrong order |
|---|---:|---:|
| 1 consumer | 190 | 0 |
| 6 consumers | 767 | 0 |
| **12 consumers** | **757** | 0 |
| 6 consumers, 16 goroutines each, any event | 8,451 | **94** |
| 6 consumers, 16 goroutines each, by customer | **4,119** | **0** |

**From 1 to 6: four times, not six.** The largest partition has 1,440 of 6,000 events, 24%. The whole is only finished when it's finished. 100 customers aren't enough to distribute evenly by chance.

**From 6 to 12: nothing.** Six of them have no partition.

**16 goroutines per consumer** bring the big step, because the work is waiting and not calculating. But if any goroutine takes any event, 94 are in the wrong order.

**By customer** solves this: `hash(customer) % 16` decides which goroutine gets the event. Two events of the same customer always go to the same one, in the right order. It's slower than "any", because some goroutines have more to do than others, but five times as fast as without.

So the partition isn't the limit of parallelism. It's the limit for *consumers*. Within one consumer, the key can be used once more.

### The position with parallel work

There's a catch. Goroutine 3 has finished event 17, and goroutine 5 is still working on 12. What do you commit?

Never 18: event 12 would be lost in a crash. Two ways:

1. **Wait for the whole batch**, then commit. It's simple (the lab does this). One slow event holds up everybody.
2. **The lowest one that's open.** Keep a list of the events in progress per partition and commit up to the lowest one that isn't finished. If event 12 hangs, the position stands still while others continue, and a crash repeats a lot. So limit the distance.

It's the same as the acknowledgement number in TCP ([Module 3](../03-networking/03-tcp-connections.md)): "I have everything up to here".

### Before you add anything

Look at *what* the consumer is waiting for. An `INSERT` per event with 5 ms makes 200 per second. One `INSERT` with 500 rows takes perhaps 15 ms. **Batches beat parallelism**, and they keep the order. That should be the first idea, not the last one.

## More partitions later

`hash(key) % 6` becomes `hash(key) % 9`. For **66.9%** of the customers, the result is a different partition (third part of the experiment). Their old events are in one, their new ones in another. The consumer of the new partition is up to date, while the old one still has a backlog. "Address = new" is handled before "address = old".

Kafka allows the change at any time. The order for these customers is broken for as long as there's still a backlog. A compacted topic is broken forever: the old value remains in the old partition, because the new one never comes there.

What helps:

- **Enough partitions from the beginning** ([Chapter 3](./03-the-log.md#how-many-partitions)).
- **A new topic** with more partitions: stop the producers or write to both, let the consumers empty the old topic, and switch.
- **Versions in the events**: whoever ignores older versions doesn't care ([Chapter 8](./08-retries-and-dead-letters.md)).

Fewer partitions aren't possible at all.

## What happens when a consumer dies in the middle of a batch?

You should be able to answer this question for your system without hesitation. For a Kafka consumer group with the classic protocol, in this order:

1. The process dies. Events 200 to 399 were polled, 330 are done, and the committed position is 200.
2. **Nothing happens.** Its partitions stand still. The coordinator, a broker, waits for signs of life, 45 seconds by default.
3. The time is up. The coordinator removes the member and calls all the others for a **rebalance** ([next chapter](./07-rebalancing.md)).
4. The partitions are distributed anew. The new owner asks for the committed position: 200.
5. It reads from 200. The events 200 to 330 are done **a second time**.
6. If the "dead" one was only slow, it comes back now and tries to commit 400. The coordinator refuses: this member no longer exists. Its *effects* in the database aren't refused by anybody.

Step 2 is the delay, step 5 the repetition, and step 6 the reason why the database needs a condition.

## What breaks this design?

- **The committed position expires.** **[Implementation detail]** If a group has no members for 7 days (`offsets.retention.minutes`), Kafka deletes its positions. Afterwards `auto.offset.reset` decides: from the beginning, or only from now on. A consumer for a report that runs every two weeks experiences this every time.
- **A new group with the default.** `latest` means "from now on". Everything before that is never read, without an error.
- **The same group name twice.** Test and production, or two services with copied configuration. Each gets half of the events.
- **A slow event.** If one takes 10 minutes, all those behind it wait.
- **Memory.** The client fetches in advance. 50 partitions × 1 MB, multiplied by large events, and the process is killed.
- **Different clients, different hashes.** The Java producer and another client have to calculate the same partition for the same key. Otherwise a customer is in two partitions. Check this if you use several languages.

## Experiment

```bash
cd projects/labs/14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
go run ./14-messaging/grouplab      # 75 seconds
```

Then implement the second way from above: commit the lowest open event instead of waiting for the whole batch. Give one event in 500 a duration of 200 ms. How much faster does it get? How many events are repeated after a crash, at most?

## Exercises

1. **By hand.** Two partitions, `P0: A1 B1 A2 B2` and `P1: C1 C2 D1`. One consumer, commit after each poll with 3 events. It dies after 2 events of the second poll. What does the successor do? Consider that a poll can contain events from both partitions.
2. **Code review.** `for { fs := cl.PollFetches(ctx); fs.EachRecord(func(r *kgo.Record) { go handle(r) }) }`, with the defaults of `franz-go`. Name three problems.
3. **Estimation.** 2,400 events per second at peak time, 8 ms of work each, mostly waiting for PostgreSQL. How many partitions, consumers and goroutines? Which limit does the database set? What changes with batches of 100?
4. **Production.** Which key does your most important topic have? For which two events would it be bad if they changed places, and do they have the same key?

## Common misconceptions

- **"More consumers, more throughput."** Up to the number of partitions. After that, they're spare.
- **"Kafka guarantees order."** Within a partition, if the producer writes correctly ([Chapter 5](./05-producers-and-transactions.md)) and the consumer doesn't distribute it at random.
- **"Committing is a confirmation per message."** It's *one number* for everything before it.
- **"Exactly once, because I commit after every event."** The crash between the work and the commit remains.

## Interview perspective

"Your consumer can't keep up. What do you do?" Weak answer: more consumers. Good answer: first ask what it's waiting for. Batches. Then goroutines per key. Then more consumers, up to the number of partitions. Last more partitions, with the consequences for the order. For "what happens if it crashes?", go through the six steps above. The sixth one, the slow consumer that comes back, separates those who have experienced it from those who have read about it.

## Solution to the prediction

If it commits after the work: everything since the last commit is done twice, 130 events per crash in the experiment. Nothing is missing. If it commits before the work: the rest of the batch is never done, 70 events per crash, and nothing is done twice.

By dividing by key within the consumer: `hash(customer) % 16` chooses the goroutine. Two events of the same customer always go to the same one.

## Summary

A group shares the partitions, and each belongs to exactly one consumer. This gives you order per key, and limits the number of consumers. The committed position is one number: committed before the work, events are lost in a crash, after the work, they're repeated. Automatic commits are only safe if everything is finished before the next poll. Position and result in the same database transaction avoid both. If it's too slow, first use batches, then goroutines divided by key, then more consumers. Changing the number of partitions later moves most keys and breaks their order. If a consumer dies, the partition first stands still for the session timeout, and then the successor repeats what wasn't committed.

## Further reading

- [Producing and consuming](https://github.com/twmb/franz-go/blob/v1.22.5/docs/producing-and-consuming.md) — franz-go (type: documentation). When this client commits what, with all the options, very honest about the traps.
- [Design: the consumer](https://kafka.apache.org/44/design/design/) — Apache Kafka (type: documentation). Why the consumer pulls, and why it stores its position itself.
- [Jepsen: Bufstream 0.1.0](https://jepsen.io/analyses/bufstream-0.1.0) — Kyle Kingsbury, 2024 (type: analysis). Contains a clear description of the consumer model, and shows how unclear its details are.
