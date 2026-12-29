---
title: "Exactly once in Kafka, and 8,376 mails for 6,000 orders"
sidebar_label: Producers and transactions
description: "Lost answers create duplicates and a wrong order, unless the broker recognizes repetitions. Transactions connect reading, writing and the position, as long as everything stays in Kafka. What that costs, how one stalled program stops all readers, and where the boundary lies."
---

# Exactly once in Kafka, and 8,376 mails for 6,000 orders

*This story is constructed. The numbers are measured below.*

"We have exactly-once switched on." A program reads orders, writes an invoice for each into another topic, and sends the customer a mail. The configuration is right: idempotent producer, transactions, `read_committed`.

There's exactly one invoice for each order in the topic. Even after dozens of crashes. But some customers have received their mail twice.

The support asks how this is possible, although "exactly once" is written on it.

:::tip[Predict first]
A producer sends five batches one after the other without waiting. The answer to the second one gets lost, so it sends this one again. What is in the partition afterwards? Second question: a program begins a transaction, writes *one* record and then hangs. Another program writes to the same partition, without transactions. What do its readers notice?
:::

## The lost answer

A producer sends a batch, the leader writes it, and the answer gets lost. The producer can't know whether the batch arrived ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)). So it sends it again.

`txlab` lets one answer in a hundred get lost and sends 20,000 records:

| | Missing | Twice | Wrong order |
|---|---:|---:|---:|
| Without idempotence, 5 requests at a time | 0 | **1,215** | **1,197** |
| Idempotent producer (the default) | 0 | **0** | **0** |

Only 19 answers were lost. But each one belonged to a connection on which five batches were on the way, and all of them were sent again.

**The order** suffers as well. Batches 1 to 5 are on the way. The connection breaks, and 1 to 5 are sent again. The partition now contains 1 2 3 4 5 1 2 3 4 5. For a reader, an *old* value comes after a new one.

### How the broker recognizes repetitions

The producer gets a number from the broker when it starts, the **producer ID**. Each batch carries this ID and a **sequence number** per partition. The leader remembers the last sequence number of each producer:

- one higher than the last: write it
- already seen: don't write, but answer "done"
- a gap: refuse

These numbers are *in the log*, in the header of each batch. That's why a new leader knows them too. (What this memory weighs, and what happens when files are deleted, is in the [capstone](../22-advanced-projects/18-sluice-delivery.md).)

It's the session from [Module 13](../13-consensus-and-coordination/12-exactly-once-effects.md#inside-the-state-machine): a memory that belongs to the data and is replicated with it. **[Implementation detail]** Since Kafka 3.0 it's been the default. It needs `acks=all` and at most five requests at a time, because the broker remembers the last five batches per producer. If you write `acks=1` into the configuration of the Java client, idempotence is **switched off as well**, and only a line at the level INFO in the log tells you. If you've asked for it explicitly with `enable.idempotence=true`, the client refuses to start instead. So do that. (`franz-go` always refuses, unless you switch it off explicitly.)

### What it doesn't recognize

- **A new process.** After a restart, the producer has a new ID. If your program sends the same order again, that's a new record.
- **Your own repetition.** `Produce` returns an error after the time limit (`delivery.timeout.ms`, 2 minutes). You call it again. That's a new sequence number. And the first attempt may have arrived after all.
- **Two requests from the customer.** The broker sees two different records.

The idempotent producer repairs the way between client and broker. Nothing before and nothing after it.

## Read, write, remember the position

Many programs do the same thing: read from topic A, calculate, write to topic B, commit the position. There are again two steps, and a crash fits between them. In the second part, a program reads 6,000 orders and writes an invoice for each. It crashes at random moments, 19 to 43 times:

| | Invoices missing | Invoices twice | Mails sent |
|---|---:|---:|---:|
| Commit the position, then write | **1,048** | 0 | 4,952 for 4,952 orders |
| Write, then commit the position | 0 | **1,205** | 7,499 for 6,000 |
| Both in one transaction, reader `read_committed` | **0** | **0** | **8,376 for 6,000** |
| Both in one transaction, reader `read_uncommitted` | 0 | **1,145** | 7,386 for 6,000 |

The position is a record in a topic too (`__consumer_offsets`). So "write the invoices" and "commit the position" can be a single step if several records in several partitions become visible *together*. That's exactly what a **transaction** in Kafka is.

### How it works

1. The program has a fixed name, the `transactional.id`. When it starts, it announces itself with it. The coordinator (a broker) raises the **epoch** for this name. Everything still coming from an earlier process with the same name is refused from now on. This is fencing ([Module 13](../13-consensus-and-coordination/10-locks-and-leases.md)). Unfinished transactions of the predecessor are aborted.
2. The records are written into the partitions **immediately**, together with all others. They're only marked as belonging to a transaction.
3. The position is written as a part of the transaction.
4. At the end, the coordinator writes the decision into its own log. From then on it's final.
5. Then it writes a **marker** into each partition concerned: "transaction of producer 17: committed" or "aborted".

It's two-phase commit ([Module 13](../13-consensus-and-coordination/08-distributed-transactions.md)), with a replicated coordinator.

**It's the reader that sorts it out.** The aborted records are in the log and stay there. A reader with `isolation.level=read_committed` skips them. With `read_uncommitted`, it gets everything. **[Implementation detail]** `read_uncommitted` is the default in the Java client and in `franz-go`. That's the fourth line of the table: everything done correctly, and one reader with a forgotten setting still sees 1,145 duplicates.

## The boundary {#the-boundary}

Look at the last column of the table. With the transaction, there were 8,376 mails for 6,000 orders.

When a transaction is aborted, its records become invisible, and the position goes back. **The mail has been sent.** The next process reads the same orders again, creates the invoices once more, and sends the mails once more. The transaction even makes it *worse*: 100 orders are done as one block, and one crash repeats the whole block.

So "exactly once" in Kafka means precisely: **reading from Kafka, state in Kafka, and writing to Kafka count exactly once.** Everything else happens at least once:

| In the program | In the transaction? |
|---|---|
| Write into another Kafka topic, commit the position | yes |
| State of Kafka Streams | yes, because it's a topic |
| `INSERT` into PostgreSQL | **no** |
| HTTP request, mail, payment | **no** |
| Reading from another Kafka *cluster* | **no** |

What to do at the boundary has been said: for a database, position and result in *its* transaction ([Chapter 6](./06-consumers.md#or-store-it-yourself)), for others an ID that the receiver recognizes ([Module 13](../13-consensus-and-coordination/12-exactly-once-effects.md#what-can-the-other-side-do)). The mails could go into a topic too, in the same transaction. Then another program sends them, and only this last step is "at least once". That makes the problem small, but it doesn't go away.

## One stalled program stops all readers

A reader with `read_committed` must not show a record whose transaction is still open. And because it reads in order, it can't show anything *behind* it either, not even records without a transaction. The point up to which it may read is called the **last stable offset**.

In the third part, a program writes *one* record in a transaction and hangs. Another one writes 10 records per second to the same partition, quite normally:

| Reader | Records | The slowest arrived after |
|---|---:|---:|
| `read_uncommitted` | 100 | 18 ms |
| `read_committed` | 100 | **15.5 s** |

The transaction had a time limit of 8 seconds. The coordinator only looks for expired ones every 10 seconds, so it took 15.5. **The default for the time limit is one minute**, and up to 15 minutes are allowed. During this time, *every* `read_committed` reader of this partition stands still. The dashboard shows lag, although the consumers are healthy.

For a long time there were also transactions that never ended: a delayed record arrived after its transaction had been aborted and opened it again. [KIP-890](https://cwiki.apache.org/confluence/display/KAFKA/KIP-890%3A+Transactions+Server-Side+Defense) describes this. Since Kafka 4.0, brokers and clients raise the epoch with *every* transaction, so that late records are recognized.

## What it costs

20,000 records of 100 bytes, one producer, three copies:

| Records per transaction | Records/s | One transaction | of which commit |
|---:|---:|---:|---:|
| no transactions | 76,729 | – | – |
| 10 | **206** | 49 ms | 2 ms |
| 100 | 2,048 | 49 ms | 2 ms |
| 1,000 | 16,143 | 62 ms | 2 ms |
| 10,000 | 60,684 | 165 ms | 2 ms |

A transaction has a fixed price of about 50 ms here, no matter how many records are in it. The commit itself answers after 2 ms. Where are the others? In the *first write* of the next transaction: the broker holds it until the previous one has been completely finished, and tries again at fixed intervals. With `add.partitions.to.txn.retry.backoff.ms` set from 20 to 1 ms in the brokers, the 47 ms for this write became 27. So waiting for the next attempt explains about half of it. The rest wasn't investigated. **[Implementation detail]** Kafka 4.4.0 with `franz-go` 1.22.5, on one machine. Your numbers will be different, but the shape will be the same.

So transactions must be large. But then the results only become visible at the end: with 10,000 records per transaction, the first one waits for the last. Kafka Streams makes a commit every 100 ms in this mode, and that's a lower limit for the delay of each stage.

## Do you need it?

- **From Kafka to Kafka, and duplicates would be wrong** (counting, booking): yes. It's what transactions are made for. Best with Kafka Streams or Flink, which do it for you.
- **From Kafka into a database**: no. Use the transaction of the database.
- **From Kafka to a service**: it doesn't help. Use IDs.
- **From a database to Kafka**: no. That's the outbox ([Chapter 10](./10-outbox-and-cdc.md)).

The idempotent producer, on the other hand, always, and you already have it.

And one warning: Jepsen examined the protocol in 2024 with another broker and found [lost writes and torn transactions](https://jepsen.io/analyses/bufstream-0.1.0), caused by the protocol itself: it doesn't define clearly enough in which order messages of a transaction may arrive. The new epochs since Kafka 4.0 are directed against exactly such late messages. Still, if money depends on it, also check at the end whether the sums are right.

## What breaks this design?

- **A `transactional.id` that is random.** Then nobody fences the predecessor, and its open transaction blocks the readers until the time limit.
- **The same `transactional.id` in two instances.** They throw each other out forever. With partitions that move between consumers, use the way your client offers (`GroupTransactSession` in `franz-go`).
- **`read_committed` forgotten** in one of eight readers.
- **The error from `Produce` is ignored.** It's asynchronous, and the error comes in the callback. Without a callback, it's lost.
- **A full buffer.** The broker is slow, the producer collects records in memory, and then either `Produce` blocks (and with it your HTTP handlers) or the memory runs out. Decide which.
- **A process that ends without `Flush`.** The last 5 ms are only in memory.

## Experiment

```bash
cd projects/labs/14-messaging && docker compose up -d --wait k1 k2 k3 && cd ..
go run ./14-messaging/txlab      # 70 seconds
```

Move the mails into the transaction: the program writes them as records into a third topic `mails`, and a second program reads this topic and "sends" them. How many are sent twice now if this second program crashes too? What would it need so that none is?

## Exercises

1. **By hand.** A producer sends the batches 0 to 4. The leader writes 0, 1 and 2, then the connection breaks. The producer sends 0 to 4 again. What does the leader do with each one with an idempotent producer? What happens if the leader has died, and the new one only has 0 and 1?
2. **Code review.** `kgo.RequiredAcks(kgo.LeaderAck()), kgo.DisableIdempotentWrite()` with the comment "for more speed". Which failures are possible now? How would you measure whether it's worth it?
3. **Debugging.** All consumers of a topic have a lag of exactly the same size, which grows. They have no errors and no load. A `kafka-console-consumer` shows the newest records at once. What do you look at next?
4. **Production.** Find a producer in your system. What does the program do if a record finally fails? Does anybody notice?

## Common misconceptions

- **"Exactly-once is a setting."** It's a property of a path from A to B. The setting covers the part within Kafka.
- **"Aborted records are deleted."** They stay in the log. The reader skips them.
- **"The idempotent producer prevents duplicates."** Those caused by its own retries. Not those that your program or your customer creates.
- **"Transactions make it slower by a few percent."** With small transactions, by a factor of hundreds.

## Interview perspective

"Does Kafka guarantee exactly-once?" The best short answer: "From Kafka to Kafka, yes, if the readers use `read_committed`. As soon as an effect leaves it, no." Then explain how: sequence numbers against lost answers, transactions for writing and the position, epochs against zombies. If you add that an open transaction stops all readers of a partition, you've probably operated it. Weak answers stop at `enable.idempotence=true`.

## Solution to the prediction

Without idempotence: 1 2 3 4 5, and then the batches that are sent again. An old value comes after a newer one. With the idempotent producer, the leader recognizes the sequence numbers and writes nothing twice.

Readers with `read_committed` stand still until the transaction has timed out, although the other program works without transactions. In the experiment, the slowest record arrived after 15.5 seconds instead of 18 ms. Readers with `read_uncommitted` notice nothing.

## Summary

A lost answer causes duplicates and a wrong order. An idempotent producer gives each batch a number, and the broker recognizes repetitions, but only those from this process and its client. A transaction in Kafka makes records in several partitions and the consumer's position visible together, and an epoch keeps old processes out. For this, readers have to use `read_committed`, which isn't the default. The boundary is Kafka itself: mails, databases and other services happen at least once, and after an abort they happen again. An open transaction stops the readers of a partition until it times out. A transaction has a fixed price, so it has to be large, and results come later.

## Further reading

- [KIP-98: Exactly once delivery and transactional messaging](https://cwiki.apache.org/confluence/display/KAFKA/KIP-98+-+Exactly+Once+Delivery+and+Transactional+Messaging) — Apache Kafka (type: design document). The complete process with all messages. The figure in the middle explains more than most articles.
- [KIP-890: Transactions server-side defense](https://cwiki.apache.org/confluence/display/KAFKA/KIP-890%3A+Transactions+Server-Side+Defense) — Apache Kafka (type: design document). How transactions could hang forever, and what was done about it.
- [Exactly-once semantics are possible: here's how Kafka does it](https://www.confluent.io/blog/exactly-once-semantics-are-possible-heres-how-apache-kafka-does-it/) — Neha Narkhede, 2017 (type: article). The announcement. Read it with the question of where it names the boundary.
