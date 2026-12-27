---
title: "Delivered once is impossible, counted once is not"
sidebar_label: Delivery semantics
description: "Every crash point and every overlap of a consumer enumerated: at most once, at least once, and the one arrangement that counts each message once. Then idempotency keys in PostgreSQL, a provider that takes its time, and how long you have to remember."
---

# Delivered once is impossible, counted once is not

"Our queue guarantees exactly-once delivery." With this sentence, a team removed the check for duplicates from the billing service, because it had become unnecessary. Three weeks later, 212 customers were billed twice. The queue had kept its promise. The consumer had crashed between the invoice and the confirmation.

(The story is constructed. The mechanism is the most common one in this module.)

:::tip[Predict first]
A consumer receives a message, does something with it, and confirms it. To avoid duplicates, it looks in a table for the ID of the message before, and stores it there afterwards: look, act, store, confirm. It may crash at any point. Is an effect that happens twice still possible? What if you store the ID *before* the action? And what happens if the same message reaches two consumers at the same time?
:::

## Why nobody can deliver exactly once

Two armies want to attack together. Between them is a valley in which messengers get caught. General A sends: "Tomorrow at six." Does A know that the message has arrived? Only with a confirmation. Does B know that the confirmation has arrived? Only with another one. There is no last message with which both are certain.

For a queue, it means this: the consumer confirms, and the confirmation can get lost. Then the broker has two options. It delivers again, perhaps a second time (**at least once**). Or it doesn't, and perhaps the message was never processed (**at most once**). There is no third one, whatever the brochure says.

But you don't want a certain number of deliveries. You want a certain number of *effects*. And that is possible, because the receiver can remember. This is often called **effectively once**: delivered at least once, and counted once.

## Every crash, tried out

`oncelab` tries all runs in which a consumer crashes up to two times, at every possible point. As long as a message hasn't been confirmed, it comes again:

| Steps of the consumer | Runs | Effect never | Once | Repeatedly |
|---|---:|---:|---:|---:|
| confirm, act | 5 | **2** | 3 | 0 |
| act, confirm | 7 | 0 | 3 | **4** |
| look for the ID, act, store the ID, confirm | 21 | 0 | 14 | **7** |
| look for the ID, store the ID, act, confirm | 21 | **7** | 14 | 0 |
| **act and store the ID in one transaction**, confirm | 7 | 0 | **7** | 0 |
| **act in another system that knows the ID**, confirm | 7 | 0 | **7** | 0 |

The first two lines are the two classic guarantees. Lines 3 and 4 are the ones that people build. They look like a solution, and they only move the gap: between "act" and "store" there is still a moment in which a crash leaves one without the other. In line 3 the effect is repeated, in line 4 it is lost, and that is worse, because nobody sends the message again.

Only the last two are correct, and they have the same idea: **the effect and the memory of the effect are one step.**

## Two at the same time

The same message can also reach two consumers *without* a crash. The first one is slow, the broker loses patience and gives the message to a second one. Or a user presses the button twice. The lab tries every order in which the steps of two consumers can mix:

| Steps of the consumer | Possible orders | Once | Repeatedly |
|---|---:|---:|---:|
| look for the ID, act, store the ID, confirm | 70 | 10 | **60** |
| look for the ID, store the ID, act, confirm | 70 | 30 | **40** |
| act and store the ID in one transaction, confirm | 6 | **6** | 0 |
| act in another system that knows the ID, confirm | 6 | **6** | 0 |

"Look first, then act" is a race. Both look, both find nothing, both act. No transaction level below `SERIALIZABLE` changes that. A **unique constraint** does: the second one can't insert the same ID.

## The idempotency key in PostgreSQL

Now for real, with an HTTP service instead of a queue. A client gives each payment a key and sends it with every attempt. 1,000 payments, each sent three times at once, and 10% of the first attempts crash in the middle (`keylab`):

| Implementation | Never charged | Once | Repeatedly | p50 |
|---|---:|---:|---:|---:|
| No key | 0 | 0 | **1,000** | 1.1 ms |
| Look for the key, charge, store the key | 0 | 0 | **1,000** | 2.2 ms |
| Store the key, charge | **28** | 972 | 0 | 1.4 ms |
| **Everything in one transaction** | 0 | **1,000** | 0 | 2.5 ms |

The second line has a key, a table and a check, and is exactly as bad as no key at all. The test with a single request would have been green.

The last one is only a few lines:

```sql
BEGIN;

-- 1. Claim the key. If another attempt is in the middle of it, this line WAITS until
--    that transaction has committed or rolled back.
INSERT INTO keys (customer, key, request_hash) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- 2a. One row inserted: we are the first. Do the work, and keep the answer.
INSERT INTO charges (customer, amount) VALUES ($1, $4) RETURNING id;
UPDATE keys SET answer = $5 WHERE customer = $1 AND key = $2;

-- 2b. No row inserted: somebody was here before. Return the same answer.
SELECT request_hash, answer FROM keys WHERE customer = $1 AND key = $2;

COMMIT;
```

(This relies on PostgreSQL's default level, `READ COMMITTED`: the `SELECT` sees what the other attempt has just committed.)

If the first attempt crashes, its transaction is rolled back, the key disappears *together* with the charge, and the next attempt begins from the start. The database already knows how to do "both or nothing", so let it.

Details that decide whether it works:

- **The key belongs to a customer.** `PRIMARY KEY (customer, key)`. Otherwise, one customer can read the answer to another one's request by guessing a key.
- **The same key with different content is an error.** Somebody has a bug, or reuses keys. Store a hash of the request and answer `422`. Never return the old answer silently: the client would believe that its new request was accepted.
- **Return the same answer**, not "already done". The repeating client wants to know its charge number.
- **Which errors do you store?** An answer such as "card declined" is a result, and it belongs to the key. "Database not reachable" is not. If you store it, the client can never succeed with this key.

There is a [draft of an internet standard](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/) for the header `Idempotency-Key`. In December 2026, it was at version 09. It recommends `422` for a key that is used with different content, and `409` for an attempt that arrives while the first one is still running.

## When the money is moved by someone else

If the charge isn't a row in your database but a call to a payment provider, it can't be part of your transaction. The tempting solution is to keep the transaction open during the call. With 10 database connections, 400 payments and a provider that takes 100 ms:

| | All finished after |
|---|---:|
| Transaction stays open during the call | 4,154 ms |
| Three short steps | **144 ms** |

The first line is simple arithmetic: 400 × 100 ms / 10 connections = 4 s. For all this time, the connections do nothing but wait ([Module 10](../10-scalability/08-backpressure-and-flow-control.md)).

The three steps are:

1. **Claim.** Store the key with the state "started" and the time, and commit.
2. **Call** the provider, *with the same key* or one that is derived from it.
3. **Finish.** Store the answer, and commit.

What if the process dies in between? Then there is a row that says "started", and nobody works on it. The next attempt sees it. If it is young, the answer is `409`, "still running". If it is older than the provider can possibly take, the attempt **takes over**: it sets the time to now, with a condition in the `WHERE` clause so that only one can win, and calls the provider again with the same key. If the first call did arrive, the provider recognizes it.

In the lab, a quarter of the first attempts dies before the call and another quarter after it. For 400 payments, there were 500 calls to the provider, and **400 charges**.

So the chain only works if the *last* system knows the key. If the provider has no support for keys, you can only choose between "perhaps twice" and "perhaps never". Then ask it before repeating ("is there a payment with the reference order-17?"), and accept a small gap that you know about. What a whole day of such payments looks like, and who finds the ones that nobody reports, is a [case study in Module 20](../20-system-design/20-payments.md).

## How long do you have to remember?

IDs need space, so at some point you delete them. A duplicate that arrives later is a new message. How likely is that? The lab assumes that 1% of the messages come again: 90% of these after 30 seconds on average, 9% after an hour on average, and 1% because somebody replays an old queue by hand within two weeks. With 1,000 messages per second and 100 bytes per ID:

| Kept for | Processed twice, per day | Storage |
|---|---:|---:|
| 5 minutes | 79,692 | 0.03 GB |
| 1 hour | 37,397 | 0.36 GB |
| 24 hours | 8,084 | 8.6 GB |
| 7 days | 4,324 | 60 GB |
| 15 days | **0** | 130 GB |

The numbers depend on the assumption, the shape doesn't: from 24 hours to 7 days, it hardly improves, because the rest comes from *people*, and people come after a weekend. The rule is: **remember for longer than the longest way that a message can take to come back.** This includes the time in the broker, the time in the queue for failed messages, and the replay by hand.

Look for this number in every product that promises "exactly once":

| Product | Remembers | Then |
|---|---|---|
| Amazon SQS FIFO | [5 minutes](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/using-messagededuplicationid-property.html) | the same ID is a new message |
| Stripe, API v1 | [at least 24 hours](https://docs.stripe.com/api/idempotent_requests) | the same key is a new payment |
| Kafka, transactions | as long as the data, for steps from Kafka to Kafka | an effect *outside* of Kafka isn't covered ([Module 14](../14-messaging/05-producers-and-transactions.md#the-boundary)) |

There are two ways to need less memory:

- **A sequence number per sender.** "I have seen everything from sender 7 up to 4,711." One number replaces millions of IDs, if each sender numbers its messages without gaps and they arrive in order. TCP does it like this, and so does Kafka's producer.
- **Put the ID where the effect is.** A column `payment_id` with a unique constraint in the table `charges` remembers for as long as the charge exists, without a second table and without a time limit.

## Better: an operation that may run twice

Before you build a memory, look at the operation. Some don't need one:

| Not safe to repeat | Safe to repeat |
|---|---|
| "add 100 to the balance" | "payment 17 has the amount 100" (insert with a unique ID, the balance is the sum) |
| "increase the version" | "set the version to 8 if it is 7" |
| "send the mail" | "the mail for order 17 must have been sent" |
| "create an order" | `PUT /orders/{id}`, and the client chooses the ID |
| "delete the oldest entry" | "delete entry 4711" |

The pattern is the same everywhere: say what should *be*, not what should *happen*, and name the thing.

But be careful: a repetition can be harmless by itself and harmful after something else. "Set the address to X" may run twice. If somebody has set it to Y in between, the late repetition sets it back. Idempotent isn't the same as independent of order. Against that, only a version helps ([Chapter 4](./04-logical-time.md)).

## Where does the key come from?

- **From the client, before the first attempt**, and stored there. An app that creates a new key after a restart pays twice.
- **One key per intention.** Two clicks on "Pay" for the same cart are one intention. Two equal orders on two days are two. That is why a hash of the content is a bad key.
- **Not per attempt.** This is the most common mistake: the key is created inside the function that is called again by the retry. Everything looks right in the logs, and every attempt is unique.
- **For a message**: the ID of the business event, created by the sender in the same transaction as the event. Not the ID that the broker assigns, because a sender that repeats gets a new one.

## What breaks this design?

- **An effect that isn't covered by the transaction.** The row is in the database, and the mail was sent before the rollback. List *all* effects of a message, and mark for each how a repetition is recognized.
- **The table of the keys becomes the largest one.** Partition it by day and drop whole partitions ([Module 08](../08-databases/12-partitioning-and-sharding.md)). Deleting row by row costs as much as inserting.
- **A second region.** Two databases that copy their data to each other later both accept the same key. Send each customer to one region.
- **The restore from a backup.** Yesterday's keys are gone, and the clients still repeat today's requests.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/oncelab                       # 1 second

(cd 08-databases && docker compose up -d --wait primary)
go run ./11-distributed-foundations/keylab                        # 7 seconds
(cd 08-databases && docker compose down)
```

In `oncelab`, add a design of your own to the list, for example "look, act, confirm, store the ID". Predict its line in both tables. In `keylab`, change `takeOver` from 500 to 50 ms, which is less than the provider takes. How many calls does the provider get now, and why is the number of charges still right?

## Exercises

1. **Code review.** Find a consumer in your code. Write its steps in one line, as in the first table, and mark where a crash hurts.
2. **Design.** "When an order is paid: reduce the stock, send a mail, inform the warehouse by HTTP." Which of these can be in one transaction? How is a repetition recognized for the others?
3. **Estimation.** 300 messages per second, IDs with 60 bytes including the index. Failed messages stay in their queue for up to 14 days, and then somebody replays them. How long do you remember, and how much storage is that? How could you do it without this table?
4. **Failure injection.** Write a test that calls your own endpoint 20 times at once with the same key. Then one that kills the process between its two most important lines.

## Common misconceptions

- **"Our broker does exactly once."** Between which two points? The effect in your database is almost never between them.
- **"We check whether it exists before we insert."** That is the version with 1,000 of 1,000 duplicates.
- **"Duplicates are rare."** They come in groups, after a crash or a rebalance, when everybody is busy with something else.
- **"Idempotent means that the second call returns an error."** It means that the *effect* is the same. The answer should be, too.

## Interview perspective

"How do you make sure that a payment isn't processed twice?" is probably the most frequently asked question about distributed systems. A weak answer is "Kafka with exactly-once". A good one is "an idempotency key". A strong one says *where* the key is stored (in the same transaction as the effect), what happens with two requests at the same time (the unique constraint makes one of them wait), what happens if the provider is external (three steps, the same key), and for how long. Then name the remaining gap yourself.

## Solution to the prediction

**Yes**: after a crash between "act" and "store", the message comes again and nothing is remembered. In 7 of 21 runs, the effect is repeated. If the ID is stored first, the effect gets **lost** in 7 of 21 runs.

With two consumers at once, both variants fail even without a crash, in 60 and 40 of 70 orders. Only a single step for effect and ID is right in every run.

## Summary

Confirmations can get lost, so a message arrives at most once or at least once. Choose at least once, and count once: store the effect and the ID of the message in one transaction, with a unique constraint against simultaneous attempts. For effects in other systems, pass the key on, and use three short steps instead of a long transaction. Remember for longer than the longest way back, including people. Best of all is an operation that says what should be, because it may run as often as it likes.

## Further reading

- [Idempotent requests](https://docs.stripe.com/api/idempotent_requests) — Stripe (type: docs). One page. Look for the rules on stored errors and on different parameters.
- [The Idempotency-Key HTTP Header Field](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/) — IETF draft (type: specification draft). Responsibilities of client and server.
- [Making retries safe with idempotent APIs](https://aws.amazon.com/builders-library/making-retries-safe-with-idempotent-APIs/) — Malcolm Featonby, Amazon Builders' Library (type: article). Why the caller names the intention, and what to do with late repetitions.
