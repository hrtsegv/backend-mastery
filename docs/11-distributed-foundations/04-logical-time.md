---
title: "Order without clocks"
sidebar_label: Logical time
description: "Happened-before as the only order that everybody can agree on, Lamport timestamps and what they can't say, vector clocks and what they cost, and version vectors in a store with several versions, with the design mistake that keeps a hundred of them."
---

# Order without clocks

Three services write logs. The order service writes "payment requested". The payment service writes "charged". The mail service writes "receipt sent". After an incident, you sort the three files by time, and the receipt comes first.

Chapter 3 explains why. This one answers the next question: if clocks can't order events, what can? It is surprisingly little, and it is exactly enough.

:::tip[Predict first]
Every event gets a number. Each process increases its own counter, and whoever receives a message continues with a number above the sender's. Event X has the number 3, event Y on another server has the number 5. Did X happen before Y? Then: two phones edit the same shopping cart in turns, and each time, neither has seen the other's latest change. The store keeps every version that hasn't been replaced. After 100 changes, how many versions does it hold?
:::

## Happened before

In 1978, Leslie Lamport looked at the problem from the other side. Don't ask *when* something happened. Ask what could have influenced what. **X happened before Y** in exactly these cases:

1. Both are in the same process, and X came first.
2. X is the sending of a message, and Y is its arrival.
3. There is a chain of these steps from X to Y.

If neither happened before the other, they are **concurrent**. That doesn't mean "at the same moment". There may be an hour between them. It means that neither can have known about the other.

Here are three services with nine events and two messages:

```mermaid
sequenceDiagram
    participant A as A (orders)
    participant B as B (payments)
    participant C as C (mail)
    Note over A: a1
    Note over B: b1
    Note over C: c1
    A->>B: a2 → b2
    Note over C: c2
    Note over A: a3
    B->>C: b3 → c3
```

a1 happened before c3, because there is a chain: a1, a2, b2, b3, c3. But a3 and c3 are concurrent. Whatever happened in a3, the mail service couldn't know it when it did c3. In terms of an incident: **a3 can't be the cause of c3**, whatever the timestamps say. That is why this order is useful. It isn't a weaker form of time, it is the order of possible causes.

You use it every day. A distributed trace is a picture of happened-before: a span has a parent because a message went from one to the other. Trust the arrows in it, and distrust the horizontal positions.

## One number: Lamport timestamps

```go
// before each event of your own, and before sending:
clock++
// when a message with the timestamp m arrives:
clock = max(clock, m) + 1
```

For the nine events, `orderlab` calculates:

| Event | a1 | b1 | c1 | a2 | b2 | c2 | b3 | a3 | c3 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Lamport | 1 | 1 | 1 | 2 | 3 | 2 | 4 | 3 | 5 |

**[Guaranteed]** If X happened before Y, then X has the smaller number. The opposite is wrong: c1 has 1 and b2 has 3, and they are concurrent. The number says "Y did not happen before X", and nothing more.

How much is missing? In a random run with 5,000 events, take all pairs in which X has the smaller number. In how many did X really happen before Y?

| Processes | Share of events that receive a message | Really before | Concurrent |
|---|---:|---:|---:|
| 3 | 50% | 99% | 1% |
| 10 | 50% | 96% | 4% |
| 10 | 5% | 78% | 22% |
| 50 | 50% | 84% | 16% |
| 50 | 5% | **15%** | **85%** |

If everybody talks to everybody all the time, the number is nearly the truth. With many services that rarely talk, it is nearly noise. The second case looks like your company.

So what is it good for? For an order that everybody can *agree* on. Sort by the number, and by the name of the process if the numbers are equal. All servers get the same list, without a clock and without asking each other, and no effect ever comes before its cause. If you only need *some* order that is the same everywhere, this is the cheapest one. The hybrid clock of Chapter 3 is a Lamport timestamp that looks like a time.

## A number for each process: vector clocks

To recognize concurrency, one number isn't enough. A **vector clock** keeps one counter per process. Increase your own, and when a message arrives, take the maximum of each entry:

| Event | a1 | a2 | b2 | b3 | a3 | c2 | c3 |
|---|---|---|---|---|---|---|---|
| Vector (A, B, C) | 1 0 0 | 2 0 0 | 2 2 0 | 2 3 0 | 3 0 0 | 0 0 2 | 2 3 3 |

Read c3 as a list of what it knows: two events of A, three of B, three of C. To compare two events, compare each entry:

- a1 = (1, 0, 0) and c3 = (2, 3, 3): at most as large everywhere. **a1 happened before c3.**
- a3 = (3, 0, 0) and c3 = (2, 3, 3): larger in one entry, smaller in another. **Concurrent.**

**[Guaranteed]** This works in both directions: the vectors are ordered exactly if the events are. The test of the lab checks it against the real chains of messages.

The price is the size. With 50 processes, each timestamp has 400 bytes, and with 10,000 clients, 80 kB. It has been proved that it can't be smaller in general. That is why vector clocks don't appear in your logs. They appear in places with a *small* number of writers: the replicas of one record.

## Versions of a value

If you use the vector for a record instead of for events, it is called a **version vector**, with one counter per *replica*. Each reader gets it together with the value and gives it back when writing: "I have seen this, and I replace it." Then the store can decide:

| The write has seen | What the store does |
|---|---|
| everything that is stored | replace it |
| less than what is stored | keep both: this is a **conflict** |

You know the form with a single entry. `UPDATE ... SET version = 8 WHERE id = 17 AND version = 7` is a version vector for one replica. It *refuses* the conflict. With several replicas that accept writes independently, there is nobody who could refuse, so the store has to keep both values and show them.

Now the second question from the beginning. Two phones edit one cart in turns. Each adds an item to what it has read, and it never sees the latest change of the other:

| The store keeps | Writes | Versions at once | Items missing at the end |
|---|---:|---:|---:|
| The last write | 100 | 1 | **50** |
| Versions, one vector for all of them | 100 | **100** | 0 |
| Versions, each with the number of the write that created it | 100 | **2** | 0 |

The first line is the lost update from [Module 08](../08-databases/06-isolation-levels.md): half of the items are gone, and all writes were confirmed.

The second line is a real design mistake that real databases have made. The store has *one* vector for all versions together. When phone 1 writes, its vector doesn't contain the latest write of phone 2. So the store keeps everything, including phone 1's own old version, which the new one clearly replaces. After 100 writes, there are 100 versions. Riak called it a sibling explosion.

The third line repairs it with one more number. Each value remembers *which write created it*: its **dot**. Then the store can decide for each version separately. "You have seen write 7? Then it is replaced. You haven't seen write 8? Then it stays." Two versions remain, one per phone, and that is the truth.

:::note[The general lesson]
"Something here is newer than what you know" isn't enough to decide. You have to know *what*. The same mistake exists with a single `updated_at` for a large document: two people change different fields, and one of them loses.
:::

## Somebody has to merge

A conflict that has been recognized isn't solved yet. Who decides? There are four answers:

1. **The next reader merges.** The application gets both carts and stores the union. This was the famous example of Amazon's Dynamo, with a famous side effect: an item that was deleted in one version is still in the other, and [comes back](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf).
2. **A rule that always works**, whatever the order: the larger counter, the union of sets, a deletion that is recorded as an event. Data types with such rules are called CRDTs ([Module 12](../12-replication-and-consistency/index.md)).
3. **A human.** Git does this. A merge in Git is a conflict that was found through the graph of commits, which is nothing but happened-before.
4. **Nobody.** The last write wins, and the loss is accepted, hopefully on purpose.

If you have no good answer to "who merges?", then don't let two replicas accept writes for the same record. One owner per record needs no vectors.

## Which one do I need?

| Question | Tool | Cost |
|---|---|---|
| Has this record changed since I read it? | one version number | 8 bytes |
| The same order for everybody, effects after causes | Lamport timestamp or HLC | 8 to 12 bytes |
| Were these two writes concurrent? | version vector | 8 bytes per replica, and somebody who merges |
| What caused this error? | a trace: IDs that travel with the request | headers, storage |
| The *real* order in time | nothing on this page | ask whether you really need it |

## What breaks this design?

- **A message without the timestamp.** Causality that goes past the system is invisible: a colleague calls "I've changed it, please look", and the other server knows nothing of the phone call. In the terms of the clocks, both writes are concurrent.
- **A replica that returns without its memory.** If its counter begins at zero again, its new writes look old and are thrown away. Give a returning replica a new name.
- **Vectors that only grow.** Each new writer adds an entry. If each *client* gets one, the vector becomes larger than the value. Use the replicas as entries, and the dots for the clients.
- **Entries that are removed too early.** If you delete the entry of an old replica to save space, old versions look concurrent again and return.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/orderlab      # 2 seconds, no server needed
```

Before you start it, calculate the nine Lamport timestamps and vectors on paper. Then add a message from c2 to a3 in the source code. Which pairs that were concurrent are now ordered? Predict it from the picture, then run it.

## Exercises

1. **By hand.** Four events: p1 = (2, 0, 1), q1 = (2, 1, 1), r1 = (0, 0, 2), q2 = (2, 2, 2). Which pairs are ordered, and which are concurrent? Which message must have existed?
2. **Debugging.** Take a trace from your own system in which a child begins before its parent. Which of the two pieces of information do you trust, and why?
3. **Design.** An app for notes works offline, on phone and laptop. Which question must it be able to answer when both come online? Which counters do you store per note? What does the user see in case of a conflict?
4. **Analysis.** Why do the numbers in the statistic get worse with more processes and with fewer messages? Calculate the extreme case: 50 processes that never talk.

## Common misconceptions

- **"Concurrent means at the same time."** It means without knowledge of each other.
- **"A larger Lamport timestamp means later."** It means "not earlier". In a quiet system, that is nearly nothing.
- **"Vector clocks solve conflicts."** They *find* them. Before that, conflicts were lost data.
- **"This is only for database authors."** Each `version` column, each trace ID and each Git merge is an example of it.

## Interview perspective

The usual question is: "How would you order events from several services?" First separate what is meant: possible causes, an order that is the same for all, or the time for humans. Then explain a Lamport timestamp in two lines, and immediately add what it *can't* do. If the topic is conflicts in a replicated store, compare version vectors with "last write wins", and ask who merges. Very few candidates ask that.

## Solution to the prediction

**You can't know.** A 3 and a 5 on different servers only say that Y didn't happen before X. They may be concurrent, and with 50 services that rarely talk, 85% of such pairs are.

The store holds **2** versions if each value remembers which write created it, and **100** if there is only one vector for all.

## Summary

Without clocks, there is one order that everybody can agree on: what could have influenced what. A Lamport timestamp respects this order and can't prove it. Vector clocks prove it and cost one entry per process, so they are used where few replicas write. With version vectors, a store recognizes conflicts instead of losing data, if it knows for each value which write created it. Then someone has to merge. If nobody can do that, give each record one owner.

## Further reading

- [Time, Clocks, and the Ordering of Events in a Distributed System](https://lamport.azurewebsites.net/pubs/time-clocks.pdf) — Leslie Lamport, 1978 (type: paper). Eight pages, easy to read, and the origin of this whole field.
- [Dynamo: Amazon's Highly Available Key-value Store](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) — DeCandia et al., SOSP 2007 (type: paper). Section 4.4 for vector clocks and the shopping cart.
- [Dotted Version Vectors: Logical Clocks for Optimistic Replication](https://arxiv.org/abs/1011.5808) — Preguiça et al., 2010 (type: paper). The repair of the sibling explosion.
