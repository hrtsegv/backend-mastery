---
title: "Executed once, although it was sent four times"
sidebar_label: Exactly-once effects
description: "No system delivers exactly once, but an effect can happen exactly once. Sessions in a replicated state machine, why forgetting must also go through the log, and an outbox that carries an effect out of the database: every moment of a crash, in one table."
---

# Executed once, although it was sent four times

A company runs its account balances on a Raft cluster. Every command is committed, in one order, on three servers. No entry is ever lost. After a network problem, some customers have received their deposit twice.

The log is correct. The deposit is in it twice. The client had sent it, received no answer, and sent it again. Raft has replicated both perfectly.

The team adds a memory: each command has a number, and duplicates are skipped. To save memory, each server forgets clients that haven't been seen for a minute. Two weeks later, the three servers have different balances.

:::tip[Predict first]
Three servers execute the same log with the same program. Each forgets a client one minute after it last heard from it, by its own clock. Why can the balances be different? Second question: a service processes a message, changes its database, and orders a parcel from another service. It can crash between any two steps. Is there an order of the steps in which there is always exactly one parcel?
:::

## What is possible, and what isn't

[Module 11](../11-distributed-foundations/05-delivery-semantics.md) has shown it: *delivering* exactly once isn't possible. The sender can't know whether a message without an answer arrived. It has to decide between "maybe not at all" and "maybe twice".

What is possible: deliver it at least once, and let the *effect* happen once. For this, the receiver has to recognize repetitions:

> The memory that this ID was done, and the effect itself, must become permanent in the **same atomic step**.

If the memory comes first and then a crash, the effect is missing. If the effect comes first and then a crash, it is repeated. Everything in this chapter is an application of this one sentence. The only question is *where* there is an atomic step.

## Inside the state machine

In a replicated state machine, the execution of one entry is atomic. So the memory belongs *into* the state machine, next to the data.

- A client opens a **session**. That is an entry in the log, and its index is the session's ID.
- Each command carries the session and a **number** that increases by one.
- The state machine remembers, per session, the last number and **the answer to it**.
- If the number has already been executed, it returns the stored answer, without doing anything.

Why the answer too? "Withdraw 50" was successful. The answer is lost, and the client asks again. If it now gets "number already used", it doesn't know whether the withdrawal worked.

`effectlab` sends 10,000 commands from 200 clients. One answer in 20 is lost, and so the log contains 10,517 entries:

| Memory | Executed twice | Accounts that differ between the servers |
|---|---:|---:|
| none | 517 | 0 |
| the last number of each client | **0** | **0** |
| the same, but it isn't part of the snapshots | 0 on server 1 | **26** |
| forgets after 60 s, by each server's own clock | 23 | **6** |
| forgets after 60 s, by the time *in the log* | 23 | **0** |

**The third line**: a server is restored from a snapshot that contains the balances and not the sessions. It has forgotten what was already executed. The next repetition counts for this server only. So the sessions belong to the state, just like the balances ([Chapter 5](./05-raft-snapshots-and-membership.md)).

**The fourth line** is the story from the beginning. Server 1 executes an entry immediately, server 2 a few seconds later because it was behind. For one, 59 seconds have passed since the last command, for the other 61. One recognizes the repetition, and the other executes it.

**The fifth line** repairs it. The leader writes its time into each entry. All servers use *this* time instead of their own clock. Then all of them forget at the same position in the log. The rule from [Chapter 1](./01-the-consensus-problem.md#from-one-decision-to-a-log) again: no clock, no random number, nothing from outside in the execution of a command.

Lines four and five still have 23 double executions. That isn't an error of the clocks. It's the price of forgetting: a client that comes back after more than a minute isn't recognized. Two ways to deal with it:

1. **The client knows the limit** too, and doesn't repeat anything that is older.
2. **The session is gone, and this is an error.** The server doesn't quietly accept a command from an unknown session, but answers "session expired". Then the client knows that it doesn't know. This is better.

## Outside: the crash between two steps

As soon as an effect leaves the system, there is no common atomic step any more. A process gets a message, changes *its* database, and orders a parcel from *another* service. It crashes after any step and starts again. The numbers mean changes in the database / parcels, for each possible moment of the crash:

| Steps | Changes / parcels |
|---|---|
| confirm, write, parcel | 1/1 · **0/0** · **1/0** · 1/1 |
| write, parcel, confirm | 1/1 · **2/1** · **2/2** · 1/1 |
| write once, parcel, confirm | 1/1 · 1/1 · **1/2** · 1/1 |
| write once + outbox, confirm \| parcel, clear outbox | 1/1 · 1/1 · 1/1 · **1/2** · 1/1 |
| write once + outbox, confirm \| parcel **with ID**, clear outbox | 1/1 · 1/1 · 1/1 · 1/1 · 1/1 |
| write once, parcel **with ID**, confirm | 1/1 · 1/1 · 1/1 · 1/1 |

Go through the table from top to bottom:

1. Confirming first: the message is gone, and after a crash the work is missing.
2. Confirming last: the work is repeated.
3. "Write once" means that the message's ID is in the same transaction as the change. So the database is right. The parcel isn't.
4. The **outbox**: the *intention* to order a parcel is a row, in the same transaction. A second process reads it, orders the parcel, and deletes the row. Nothing gets lost any more, but it can still be ordered twice.
5. If the receiver recognizes the ID, everything is right, at every moment.

**There is no order of steps that solves it alone.** Only the ID at the receiver does. The sender can only ensure "at least once". For "at most once" the other side is needed. That is why the last line works too, without an outbox.

## What is the outbox for, then?

Compare lines 5 and 6. Both are correct *in the end*. The difference is what has to be there in the meantime:

| | Without an outbox | With an outbox |
|---|---|---|
| The parcel service is down for an hour | the message can't be confirmed, and everything behind it waits | the change is stored. The parcels follow later |
| What triggers the repetition | the message comes again | the row is still there |
| No message, but an HTTP request from a user | after a crash, **nobody** repeats it | the row is still there |
| Several receivers | all of them must be available at the same time | one row each |

The third line is the most important one. If a user presses "buy" and the server dies after the commit, nobody comes back. The intention must be in the same transaction as the change.

```sql
BEGIN;
INSERT INTO processed (message_id) VALUES ($1);           -- fails if it was already done
UPDATE orders SET status = 'paid' WHERE id = $2;
INSERT INTO outbox (id, target, payload) VALUES ($3, 'parcels', $4);
COMMIT;
```

The `id` in the outbox is created *once* and is then the same for all attempts. A new one for each attempt would make the whole construction worthless.

How to read an outbox efficiently, in which order, and how to do it without a table by reading the database's log, is the subject of [Module 14](../14-messaging/10-outbox-and-cdc.md). One warning in advance: `WHERE id > last_seen` with a sequence **skips rows**. Transactions don't commit in the order in which they got their numbers.

## What can the other side do?

| The receiver | What you can achieve |
|---|---|
| your own database | once: the ID in the same transaction |
| a service with idempotency keys (Stripe) | once, as long as it remembers the key. Stripe: at least 24 hours |
| a service in which you can search ("is there a parcel for order 7?") | nearly once: ask before you repeat. Two at the same time still go wrong |
| an operation that is naturally idempotent (`PUT`, "set to 5", an object with a fixed name) | once, if nothing older can overtake it. Otherwise add a version |
| an e-mail, an SMS, a printer | **decide**: maybe not at all, or maybe twice |

For the last line, there is no trick. Decide for each kind of message, and write it down. The invoice rather twice, the newsletter rather not at all.

### Four details of an ID

**Where does it come from?** From whoever has the *intention*: the click, the planned run, the row in the outbox. Not from the attempt.

**What if the same ID comes with different content?** Then somebody has an error. Refuse it, don't silently return the old answer. Stripe compares the parameters.

**What if the first attempt is still running?** The second one must neither do the work nor claim that it's done. Answer "in progress, ask later". In SQL, the unique key does this almost by itself: the second `INSERT` waits for the first transaction.

**How long do you remember it?** Longer than the longest possible repetition. If a message can wait in a queue for 7 days, 24 hours aren't enough. The memory needed is calculated quickly: 500 per second × 7 days × 40 bytes = 12 GB.

## "Exactly-once" on the label

Some systems promise it. It isn't a lie, but it always has a boundary. Kafka's transactions connect reading a message, writing other messages, and remembering the position, *all of it in Kafka*. Flink stores the state and the position together. In both cases, there is one atomic step within one system. As soon as an effect leaves it, line 4 of the table applies.

So the question for every product is: **up to which boundary?** And what does the receiver behind it do?

This is an old insight, called the *end-to-end argument*: a property that only the two ends can check can't be guaranteed by the layer in between. It can only make failures rarer. A TCP connection doesn't deliver twice, a queue removes duplicates for five minutes, and still the payment needs its own ID.

## What breaks this design?

- **The memory and the effect are in two systems.** IDs in Redis, balances in PostgreSQL. This is a crash between two steps, again.
- **The ID is a hash of the content.** Two equal orders in one minute are a legitimate wish. Or the content contains a timestamp, and no ID is ever the same.
- **The memory is only kept per instance.** The repetition arrives at another one.
- **The check happens before the transaction.** `SELECT`, then `INSERT`. Two at the same time both find nothing. Let the unique key decide.
- **The outbox grows.** Nobody watches the age of the oldest row. This is the most important metric of the whole construction.
- **A row that can never be sent** blocks all those behind it. Count attempts, put it aside, and raise an alarm.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/effectlab      # 1 second, no server needed
```

Change `expire` so that a command from an unknown session is *refused* instead of executed. What becomes of the 23? What does the client have to do? Then add a line to the second part: the relay clears the outbox *before* it orders the parcel. Predict the numbers for all five moments.

## Exercises

1. **By hand.** Session 12 has executed command 7 with the answer "balance 50". Commands 7, 8 and 6 arrive, in this order. What does the server answer to each? Why can 6 arrive at all?
2. **Code review.** `if seen, _ := redis.SIsMember("done", msg.ID); seen { return nil }; applyPayment(msg); redis.SAdd("done", msg.ID)`. Name the moments at which money gets lost or doubled. Rewrite it with one database.
3. **Design.** A client may send 10 commands at the same time without waiting. Remembering the *last* number isn't enough any more. What do you store? How does the server know what it may forget?
4. **Production.** Take the most expensive effect in your system: a payment, a delivery, a message to customers. Follow its ID from the click to the last receiver. Where does it change? Where does it end?

## Common misconceptions

- **"With consensus, everything is executed exactly once."** Every *entry* is. If the client sends it twice, there are two entries.
- **"The outbox gives exactly-once."** It gives at least once, safely. The rest is done by the receiver.
- **"Exactly-once is impossible."** Delivering is. The effect isn't, if the receiver helps.
- **"Our queue removes duplicates."** For a few minutes, within the queue.

## Interview perspective

"Can you guarantee exactly-once?" A good answer first distinguishes delivery from effect. Then the one sentence: the memory and the effect in the same atomic step. Show it for your own database (unique key in the same transaction), and say what you do at the boundary: outbox plus ID at the receiver. If you're asked about Raft, mention sessions, that they belong in the snapshot, and that forgetting has to go through the log. The last point shows that you've understood why all servers must be deterministic.

## Solution to the prediction

They execute the same entry at different times. For one server, the client's last command was 59 seconds ago, for another 61. One recognizes the repetition, and the other has forgotten it and executes it again. In the experiment, 6 of 200 accounts differ. The time must come from the log.

No. For every order, there is a moment of the crash with no parcel or with two. Only if the parcel service recognizes the ID is there exactly one at every moment.

## Summary

Delivering exactly once isn't possible, but an effect can happen exactly once. The memory of the ID and the effect must become permanent in the same atomic step. In a replicated state machine, this is the execution of an entry: sessions with numbers and answers are part of the state, belong in every snapshot, and expire by the time in the log. At the boundary to other systems, an outbox makes sure that the intention isn't lost, and an ID that stays the same makes sure that the receiver does it only once. If the receiver can't recognize an ID, you have to choose between maybe not at all and maybe twice. "Exactly-once" on a product always has a boundary, and you should know it.

## Further reading

- [Consensus: Bridging Theory and Practice](https://web.stanford.edu/~ouster/cgi-bin/papers/OngaroPhD.pdf) — Diego Ongaro, 2014 (type: dissertation). Section 6.3: sessions, and why all servers must forget at the same time.
- [End-to-End Arguments in System Design](https://web.mit.edu/Saltzer/www/publications/endtoend/endtoend.pdf) — Saltzer, Reed, Clark, 1984 (type: paper). Ten pages that explain why the ends have to do it.
- [Idempotent requests](https://docs.stripe.com/api/idempotent_requests) — Stripe (type: documentation). A good model for your own API: duration, comparison of the parameters, which answers are stored.
