---
title: "The database moved one millisecond away, and orders fell from 1,308 to 184 per second"
sidebar_label: Round trips
description: "What distance does to a program that asks many small questions: a page with 26 queries at four distances, a lock that's held across the network, a formula that predicts the throughput within 10%, and what a new connection costs."
---

# The database moved one millisecond away, and orders fell from 1,308 to 184 per second

*This story is constructed. The numbers are measured below.*

For more safety, the database moves to another zone. Same region, same city, 1.5 ms there and back. The team calculates: an order makes 5 queries, so it takes 7.5 ms longer. Nobody will notice.

On most days, that's true. Then a product goes on sale. Before the move, the shop sold it 1,308 times per second. Now it's 184. The database is bored, the application is bored, and the network has 0.1% load.

:::tip[Predict first]
A transaction locks a row and then sends three more messages, the last of which is `COMMIT`. A round trip takes 1.5 ms, and the server needs about 0.8 ms in total. How many of these transactions per second are possible at most, if all of them want the same row? What would you have to change so that the distance doesn't matter?
:::

## A page at four distances

[Module 08](../08-databases/01-executing-a-query.md) showed that a small query is mostly a round trip, and how N+1 queries become one. There, the database was on the same machine. `rttlab` moves it away: a small proxy delays every message, like a longer cable would.

The page needs a session, a user, a list of 20 products, their 20 prices, and three boxes at the side. Three ways to get it:

| Database in | Round trip | 26 queries | 7 queries | 2 messages |
|---|---:|---:|---:|---:|
| The same machine | 0 ms | 1.9 ms | 0.6 ms | 0.2 ms |
| The same zone | 0.5 ms | 16 ms | 4.4 ms | 1.3 ms |
| Another zone | 1.5 ms | **43 ms** | 12 ms | 3.3 ms |
| Another region | 20 ms | **535 ms** | 146 ms | 41 ms |

- **26 queries**: as it often grows. The prices in a loop.
- **7 queries**: the prices with one `WHERE id = ANY($1)`.
- **2 messages**: first the session, because nothing may be shown without it. Then everything else in one pipelined batch, with the list and prices as a join.

The formula behind it is as simple as it looks:

> time ≈ number of messages × (round trip + time per query)

With 0.07 ms per query (1.9 ms / 26), it predicts 41 ms for another zone (measured: 43) and 522 for another region (535). **The work in the database is the same in all three columns.** What differs is how often somebody waits.

So there are two things that you can count *before* the move: the messages per request, and how many of them depend on each other. The product with the new distance is the new time.

### What follows from what?

The interesting number isn't 26 but 2: the length of the longest chain of questions, each of which needs the previous answer. It's the critical path from [Module 15](../15-observability/05-tracing.md), applied to queries.

| Tool | Round trips | Watch out for |
|---|---|---|
| One query for many (`ANY`, `JOIN`) | 1 | very long lists, plans |
| A pipelined batch (`pgx.Batch`) | 1 | one error ends the rest |
| Several at the same time (`errgroup`) | 1 | **needs a connection for each** |
| Move the decision to the data (one statement with a condition, CTE, function) | 1 | logic in two places |
| A cache | 0 | [Module 09](../09-caching/index.md) |

Parallel queries look tempting, because the code hardly changes. But 20 of them occupy 20 connections, and with 10 requests at the same time you wait for the pool instead of the network ([Module 06](../06-go-production/09-connections-and-resources.md)). Within a database, a batch is better. Across different services, do it in parallel.

## A lock across the network

Now the sale. The order transaction, the way that most people write it:

```go
tx.QueryRow("SELECT stock … FOR UPDATE")   // from here on, everybody else waits
tx.Exec("UPDATE … SET stock = stock - 1")
tx.Exec("INSERT INTO orders …")
tx.Commit()                                 // to here
```

The lock is taken when the first message arrives, and released when the fourth has been processed. In between, there are **three round trips**, during which the database does nothing except to keep others waiting. All the orders for this product go through this gap, one after the other:

> at most 1 / (3 × round trip + 0.76 ms) per second

(0.76 ms is what's left if the round trip is 0: 1,308 per second.)

| Database in | Round trip | Predicted | **Measured** | In one message, lock last |
|---|---:|---:|---:|---:|
| The same machine | 0 ms | – | 1,308/s | 2,592/s |
| The same zone | 0.5 ms | 442/s | **441/s** | 2,803/s |
| Another zone | 1.5 ms | 190/s | **184/s** | **2,843/s** |
| Another region | 20 ms | 16/s | **15/s** | 757/s |

The formula is off by less than 10%, for a system with 16 clients, a real database and a real disk. If you can write down who waits for what, you don't need a load test for the first answer.

**More instances don't help here**, and neither does a larger database. The row is the bottleneck, and it's occupied by *waiting*.

### The repair

```go
b.Queue("BEGIN")
b.Queue("INSERT INTO orders …")
b.Queue("UPDATE products SET stock = stock - 1 WHERE id = $1")  // a CHECK (stock >= 0) refuses the last one
b.Queue("COMMIT")
conn.SendBatch(ctx, b)
```

One message. The lock is taken at the end and released right afterwards, and no message is on its way in between. The throughput no longer falls with the distance (2,592 to 2,843 per second). In another region, it's 757, but only because 16 clients with 21 ms each can't order more.

Two things changed for this. The program can't look at the stock before it decides. The database does, with a constraint, and the program handles the error. And the order of the statements is different: **the contested row last** ([Module 08](../08-databases/07-locking.md)).

It applies to every lock that's held while a message is on its way: a distributed lock, a lease, a Redis transaction with `WATCH`, a `SELECT … FOR UPDATE` during a call to a payment provider. The last one is the worst. There, the round trip is 300 ms, and that's at most 3 orders per second.

## What a new connection costs

| Database in | Round trip | Connect, log in, first query | On an open connection |
|---|---:|---:|---:|
| The same machine | 0 ms | 6.1 ms | 0.1 ms |
| The same zone | 0.5 ms | 10 ms | 0.6 ms |
| Another zone | 1.5 ms | 19 ms | 1.7 ms |
| Another region | 20 ms | **169 ms** | 21 ms |

From the last line: (169 − 6) / 20 ≈ **8 round trips** before the first answer arrives: TCP, the start message, the login with a password in several steps, preparing the statement and executing it. With TLS, there are one or two more ([Module 03](../03-networking/07-tls.md)).

So a pool isn't a detail. The same goes for HTTP: read the body to its end and close it, or the connection isn't reused ([Module 03](../03-networking/11-connection-management.md)).

## Distances to remember

**[Approximation]** Light in a glass fiber needs about 5 µs per kilometer, so a round trip needs 10 ms for each 1,000 km. Added to that are detours and devices.

| | Round trip |
|---|---:|
| Same machine, loopback | 0.02 to 0.1 ms |
| Same zone | 0.1 to 0.5 ms |
| Another zone of the region | 0.5 to 2 ms |
| Across a continent | 20 to 60 ms |
| Europe to the East Coast of the USA | 70 to 90 ms |
| Around half the world | 200 to 300 ms |

No faster computer changes these numbers. That makes them the most reliable ones in the whole module.

**Measure your own.** `SELECT 1` on an open connection, a few hundred times, the median. It's part of every report ([Chapter 1](./01-where-the-time-goes.md)). And measure it again when somebody says "we'll only move it to another zone".

## How to notice it early

- **Count queries per request**, as a histogram per route. "p99 of 26" is an observation that no latency chart shows as long as the database is close by.
- **Limit it in a test.** Count the messages in an integration test, and let it fail above the agreed number. Such a test never flickers ([Chapter 10](./10-regression-testing.md)).
- **Develop with a delay.** `tc netem` in the lab container ([Module 03](../03-networking/index.md)) or a proxy like the one in this lab. 5 ms on your own computer, and nobody writes a loop with queries any more.
- **In a trace**, look for the staircase: many short, equal spans, one after the other.

## What breaks this design?

- **The batch becomes too large.** 10,000 statements in one message occupy a connection for seconds, and the answers fill memory. Use portions of 100 to 1,000.
- **Everything into one query.** Six joins multiply rows with each other. Two round trips with small results are often better than one with a million rows.
- **An ORM that loads "lazily".** It makes the loop invisible. Turn on the counter for queries, not the log.
- **The average round trip.** If a single small message is lost, nothing follows it that would reveal the gap, and TCP can need up to 200 ms to repeat it ([Module 03](../03-networking/04-tcp-data-flow.md)). With 1% loss and 26 messages in a row, every fourth page hits one.
- **Half of the services move.** Service A stays, the database and service B go. Now B's calls to A also cross the border. Draw all the arrows before a move, and not only the one to the database.

## Experiment

```bash
cd projects/labs/08-databases && docker compose up -d --wait primary && cd ..
go run ./16-performance/rttlab      # 30 seconds
cd 08-databases && docker compose down -v
```

1. Predict the row for a round trip of 5 ms, for all three tables. Then add it.
2. Write a third version of the order: a single statement, `WITH … UPDATE … INSERT`. Is it faster than the batch? Why, or why not?
3. Put the `UPDATE` first in the batch and the `INSERT` after it. How much throughput does the order of two lines cost, if there's no network in between?
4. Fetch the 20 prices in parallel with 20 goroutines, and let 16 users do it at the same time, with a pool of 16. Compare with the loop.

## Exercises

1. **Calculation.** A checkout makes 14 calls one after the other: 9 to a database (1 ms away) and 5 to services (2 ms away, 8 ms of work each). How long does it take? Which *single* change saves the most?
2. **Reasoning.** At 0.5 ms, the first version of the order has a median of 6.7 ms. But according to Little's law, 16 clients at 441 per second have an average of 36 ms. How can both be right? What does that tell you about the waiting line at a row lock?
3. **Design.** The shop gets a second region, and the database stays in the first one. Which of your requests may ask across the border, and how often? Write it down as a rule that can be tested.
4. **Decision.** An audit demands that the stock is checked "before the order", visibly in the program. Find a version that keeps the lock short nevertheless.

## Common misconceptions

- **"The database is slow."** It worked for 0.07 ms per query, and the program waited for 1.5.
- **"1 ms is nothing."** Multiplied by 26, or inside a lock, it's everything.
- **"More bandwidth helps."** The line was empty all the time.
- **"Parallel is the same as a batch."** Parallel needs one connection for each question.

## Interview perspective

"We're moving the database to another region, what do we have to look at?" is a good question for you, because you can answer it with a multiplication. Round trips per request, locks across the network, connections. If you write the formula for the contested row on the whiteboard, and say that neither more instances nor a larger database helps, you've shown what this module is about: predict first, then measure.

## Solution to the prediction

Three round trips lie between taking and releasing the lock: 3 × 1.5 + 0.76 = 5.3 ms. So at most 190 per second. Measured: 184.

The distance doesn't matter if no message is on its way while the lock is held. So take the lock and release it in the same message.

## Summary

Time over a network is the number of messages multiplied by the distance, and the distance is given. So reduce the number: ask for many things at once, and find the longest chain of dependent questions. The most dangerous round trips are those within a lock, because everybody else waits for them too. The throughput of a contested row can be calculated on paper, and it's repaired by taking the lock last and in the same message as the `COMMIT`. Count the messages per request in tests and metrics, because on a developer's computer the distance is zero.

## Further reading

- [It's the Latency, Stupid](http://www.stuartcheshire.org/rants/latency.html) — Stuart Cheshire (type: essay, 1996). The modems are gone, and the argument has only become stronger.
- [Pipeline Mode](https://www.postgresql.org/docs/18/libpq-pipeline-mode.html) — PostgreSQL 18 (type: documentation). What a batch promises when a statement in the middle fails.
- [High Performance Browser Networking, Chapter 1](https://hpbn.co/primer-on-latency-and-bandwidth/) — Ilya Grigorik (type: online book). Where the milliseconds are between two continents.
