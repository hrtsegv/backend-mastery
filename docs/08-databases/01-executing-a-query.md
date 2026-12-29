---
title: "Your 0.3 ms query spends 0.02 ms finding the row"
sidebar_label: Executing a query
description: "Follow one SQL query through the connection, parser, planner, executor and buffer cache, measure where its time goes, and see why round trips and commits dominate small queries."
---

# Your 0.3 ms query spends 0.02 ms finding the row

An endpoint that lists 100 orders takes 28 ms. The backend developer blames the database. The database administrator opens the monitoring: each of the 100 queries ran in 0.02 ms, or 2 ms in total. Both are looking at correct numbers. The other 26 ms were spent *between* the queries, and neither dashboard shows them.

To find lost time, you need to know every step that a query goes through and roughly what each one costs. This chapter walks the whole path once. The rest of the module returns to each step in detail.

:::tip[Predict first]
A table has a million rows, and you look one up by primary key over a local connection. How many 8 KB pages does PostgreSQL touch? Of the total time your Go program measures, what share does the server spend executing the query? And how long would 1,000 single-row inserts take, compared with sending the same rows in one statement?
:::

## The whole path

```mermaid
flowchart TB
    A[Go program] -->|SQL text and parameters over TCP| P
    subgraph B[Server process for this connection]
      P[Parse: text to syntax tree] --> N[Analyze and rewrite: names to tables, views expanded]
      N --> L[Plan: choose how to get the rows]
      L --> E[Execute: pull rows through the plan]
    end
    E <--> S[(Shared buffers: 8 KB pages in memory)]
    S <-->|page not cached| D[(Data files)]
    E -->|changes| W[(Write-ahead log)]
    E -->|rows| A
```

**The connection.** PostgreSQL starts one operating-system process for each connection. That process handles all your queries, one at a time, and keeps your session's state. Opening a connection takes about 11 ms in this module's lab, which is why you keep them open. [Chapter 10](./10-connection-pooling.md) is about the consequences.

**Parse and analyze.** The text becomes a syntax tree. Then every name is looked up: does `orders` exist, does it have a column `amount`, are you allowed to read it? Views are replaced by their definitions.

**Plan.** The [planner](./04-the-planner.md) compares ways of getting the rows and picks the one it expects to be cheapest.

**Execute.** The plan is a tree of steps. The top step asks the one below for a row, which asks the one below it. Rows are pulled up one at a time. This has two practical consequences:

- A step such as `Limit` can stop asking, and then the steps below stop working. That is how `LIMIT 10` avoids reading a whole table.
- A step such as `Sort` must receive *every* row before it can return the first. Put a `Sort` below that `Limit`, and the whole input is read after all.

**Buffers.** Steps never read files directly. They ask the [buffer manager](../07-storage-engines/09-engine-concurrency.md) for a page. If the page is in **shared buffers**, PostgreSQL's own cache, that takes well under a microsecond. If not, it is read through the operating system, whose cache may have it as well.

**Commit.** A statement that changes data also writes to the write-ahead log, and `COMMIT` waits until that log is on disk. [Chapter 8](./08-wal-and-recovery.md) covers it.

## Four pages

`EXPLAIN (ANALYZE)` shows how much of this one lookup needs:

```text
Index Scan using qp_accounts_pkey on qp_accounts (actual rows=1.00 loops=1)
  Index Cond: (id = 500000)
  Buffers: shared hit=4
```

Four pages: three levels of the index (root, middle, leaf) and one page of the table. The number grows very slowly. Each index page holds a few hundred entries, so a table 300 times larger needs one page more. That is why the data size is hardly ever the reason why a *primary-key lookup* is slow.

`shared hit` means that the page was already in shared buffers. `shared read` means that PostgreSQL had to ask the operating system. Get used to reading these counts. They are the same on every run, while times change with the weather.

## Where the time goes

The lab `querypath` measures the same lookup in different ways, so that subtracting two lines gives the cost of one step:

| One query at a time | Median |
|---|---:|
| Empty statement: only the round trip | 127 µs |
| `SELECT 1`, prepared | 211 µs |
| Lookup by primary key, prepared once | 301 µs |
| The same lookup, parsed and planned every time | 496 µs |
| The same lookup, prepared and executed in two round trips | 892 µs |

And from inside the server, `EXPLAIN ANALYZE` reports **45 µs of planning and 22 µs of execution**.

So out of 301 µs, finding the row takes 22. The rest is the network stack, waking up processes on both sides, decoding messages, and in this lab Docker's port forwarding. All of it is on one machine. Between two data centers in the same region, a round trip takes about a millisecond, and the share of the actual lookup drops to 2%.

**A small query is mostly a round trip.** That one sentence explains most slow endpoints that talk to a fast database.

## 100 rows, three ways

| 100 rows by primary key | Median |
|---|---:|
| 100 queries, one after another | 28.0 ms |
| 100 queries sent together, as a pipelined batch | 1.8 ms |
| One query with `WHERE id = ANY($1)` | 0.9 ms |

This is the opening story. The server does nearly the same work in all three. The first version waits for an answer 100 times. It is known as the **N+1 problem**: one query for a list, and then one more for each item. An ORM (a library that maps rows to objects) can produce it without anyone writing a loop.

With a 1 ms round trip, the three rows become roughly 130 ms, 3 ms and 2 ms. Code that felt fine on a laptop fails when the database moves to another machine. **Count the queries per request, not only their duration.**

Pipelining deserves to be better known. The client sends many statements without waiting for the answers. In pgx this is `SendBatch`. It helps when the queries differ and cannot be merged into one.

## 1,000 rows, five ways

Writes have a second cost. Each commit waits for the disk:

| Insert 1,000 rows | Total | Per row |
|---|---:|---:|
| One `INSERT` and one commit per row | 849 ms | 849 µs |
| One `INSERT` per row, one transaction | 331 ms | 331 µs |
| The same `INSERT`s in a pipelined batch | 14.6 ms | 14.6 µs |
| One `INSERT ... SELECT unnest($1, $2)` | 5.3 ms | 5.3 µs |
| `COPY` | 6.6 ms | 6.6 µs |

From the first line to the second we remove 999 commits. From the second to the third we remove 999 round trips. That is the [batching from Module 02](../02-operating-systems/04-syscalls.md) applied to a database: one crossing and one sync for many rows. The last step removes the overhead of 999 statements. In all, the same data is written 160 times faster.

`COPY` is made for bulk loading and pulls ahead with larger amounts. With `unnest` you keep an ordinary statement, including `ON CONFLICT` and `RETURNING`.

Batching has a price: all rows share one fate. If one row violates a constraint, the statement fails for all of them. Choose a batch size that you are willing to retry.

## Two protocols and a cache

PostgreSQL accepts queries in [two ways](https://www.postgresql.org/docs/18/protocol-flow.html):

- **Simple:** one message with the SQL text. It is parsed and planned every time.
- **Extended:** `Parse` creates a prepared statement, `Bind` supplies the parameters, and `Execute` runs it. After the first time, only `Bind` and `Execute` are needed.

**[Implementation detail — pgx v5.13]** By default, pgx uses the extended protocol and remembers prepared statements per connection. The first use of a query on a connection takes an additional round trip. Later uses skip parsing, and often planning. The table shows the difference: 301 µs against 496 µs.

Parameters are more than an optimization. The SQL text and the values travel separately, so a value can never be read as SQL. That is the real protection against SQL injection. Assembling SQL from strings gives it up and also fills the cache with statements that are used once.

Remember that prepared statements belong to a **connection**. That has two consequences later in this module: a prepared statement can get stuck with a [bad generic plan](./04-the-planner.md), and a pooler that switches connections [has to know about them](./10-connection-pooling.md).

## What breaks this design?

- **At 10× the network latency**, nothing in the database changes, and every endpoint with many small queries becomes 10 times slower. Moving an application to another region or availability zone does exactly this.
- **At 100× the traffic**, the cost of parsing and planning becomes visible on the server's CPU, and so does the cost of many connections.
- **Large results.** The executor may be fast while the client is slow. If your program processes rows slowly while reading them, the connection and its transaction stay open the whole time. [Chapter 5](./05-mvcc.md) shows what that does to everyone else.
- **Waiting is invisible in the plan.** A query that waits for a lock does no work, so `EXPLAIN` shows nothing unusual. [Chapter 7](./07-locking.md) shows where to look instead.

## Experiment

```bash
cd projects/labs/08-databases && docker compose up -d --wait primary && cd ..
go run ./08-databases/querypath        # about 20 seconds
```

Measured with Go 1.26.6, pgx 5.13 and PostgreSQL 18.7 in Docker on a Ryzen 7 5800U, Linux 6.8, with a WDC SN530 SSD. The connection goes over TCP to `localhost` and through Docker's proxy, which adds something to every round trip. The laptop ran on battery. On mains power, the lookup took 71 µs, 11 of them for the execution. That is 15% instead of 7%, and still mostly a round trip ([comparison](./index.md#experiments)).

To see the effect of a real network, add a delay to the loopback device and run the lab again. Predict each table first:

```bash
sudo tc qdisc add dev lo root netem delay 0.5ms    # 1 ms per round trip, for everything on localhost
sudo tc qdisc del dev lo root                      # remove it again
```

## Exercises

1. **Estimation.** An endpoint makes 12 queries of 0.3 ms each. Your team moves the application to another availability zone with a round trip of 1.2 ms. Estimate the new latency. Which change to the code helps most?
2. **Implementation.** Take any project of yours that uses a database, and add a counter of queries per request with a pgx `QueryTracer`. Find the endpoint with the most queries.
3. **Debugging.** The application reports 40 ms for a query, and `pg_stat_statements` reports a mean of 0.5 ms. List five places where the difference can be, and one measurement for each.
4. **Design.** A service receives 5,000 events per second, each a single-row insert. Design a batching scheme. State the maximum delay, what happens to a batch with one invalid row, and what is lost if the service crashes.

## Common misconceptions

- **"The query is slow, so it needs an index."** First check that the time is spent executing the query. Waiting for a connection, a round trip or a lock looks the same from the application.
- **"`shared read` means a disk read."** It means that the page was not in PostgreSQL's cache. The operating system often still has it in memory.
- **"Prepared statements are about security."** Separate parameters are. Preparing saves parsing and planning.
- **"Joins are slow, so I fetch the tables separately."** That replaces work inside the server with round trips, and those cost more in almost every case.

## Interview perspective

"What happens when you execute a SQL query?" is a favorite because every level of depth is possible. A weak answer lists the stages. A strong answer attaches a cost to each one, knows that a small query is dominated by the round trip, and can say which stages a prepared statement skips. Then expect: "so why is this endpoint slow if every query takes 0.02 ms?"

## Solution to the prediction

**Four pages**: three in the index and one in the table. The server spends **22 µs out of 301 µs** executing, about 7%. And 1,000 separate inserts take **849 ms, against 5.3 ms** in one statement, a factor of 160.

## Summary

A query is parsed, analyzed, planned and executed by a process that belongs to your connection, using pages from a shared cache. For small queries, all of that is a small part of the time. The round trip dominates reads, and the round trip plus the commit dominate writes. So count round trips and commits first, and optimize single queries second.

## Further reading

- [Message Flow](https://www.postgresql.org/docs/18/protocol-flow.html) — PostgreSQL 18 (type: documentation). Read the parts on the extended query protocol and pipelining.
- [The Internals of PostgreSQL, Chapter 3](https://www.interdb.jp/pg/pgsql03.html) — Hironobu Suzuki (type: online book). The query pipeline with diagrams of each tree.
- [pgx `QueryExecMode`](https://pkg.go.dev/github.com/jackc/pgx/v5#QueryExecMode) — Jack Christensen (type: documentation). Which protocol messages each mode sends, and what it caches.
