---
title: "More connections move the queue into the database"
sidebar_label: Connection pooling
description: "Why PostgreSQL connections are expensive, throughput measured against connection count, what PgBouncer's transaction mode breaks, and how to size pools across many application instances."
---

# More connections move the queue into the database

A service has 40 instances, each with a pool of 25 connections. At peak load, requests time out while waiting for a connection. The obvious remedy is a pool of 50. At the next peak, the database's CPU is at 100%, *all* queries are slower than before, and more requests time out.

The requests were waiting because the database was busy. Letting more of them in at once did not make it less busy. It only moved the waiting line from the application, where a request waits cheaply, into the database, where every waiting query holds memory, locks and a snapshot.

[Module 06](../06-go-production/09-connections-and-resources.md) sized a pool from the application's side. This chapter looks at the same pool from inside the database.

:::tip[Predict first]
A server with 16 hardware threads answers simple reads from memory. Throughput rises with the number of connections, up to a point. Where is that point, and what happens at 256 connections? Does the answer change for small *writes*?
:::

## What a connection is

**[Implementation detail — PostgreSQL 18]** Every connection is an operating-system process of its own. That makes connections well isolated from each other, and expensive in three ways.

**Opening one takes time.** The server starts a process, checks the password, and loads the first entries of its catalogs:

| Open, run `SELECT 1`, close | Median |
|---|---:|
| Directly | 11.1 ms |
| Through PgBouncer | 5.2 ms |
| `SELECT 1` on an open connection | 0.34 ms |

Opening a connection costs as much as 30 queries. Part of it is on purpose: the password check (SCRAM) is slow by design, so that stolen hashes are hard to crack. A service that opens a connection for each request pays for this every time.

**It holds memory.** In the lab, an idle connection that had run one small query used **1.4 MB** of private memory. It grows with use, because each process caches the tables and plans that it has seen. Connections that have touched thousands of tables can reach tens of megabytes. On top of that, each running sort or hash may use `work_mem`, and [one query can do several](https://www.postgresql.org/docs/18/runtime-config-resource.html). So this product must fit into memory:

```text
connections × operations per query × work_mem
300 × 2 × 64 MB = 38 GB
```

**It takes part in shared bookkeeping.** To take a snapshot, PostgreSQL looks at the running transactions. Active connections also compete for the same locks inside the server, and for CPU time.

## Finding the peak

`pool.sh` runs `pgbench` with a growing number of connections. Each one sends its next query as soon as the last is answered:

| Connections | Reads/s | Latency | Updates with commit/s | Latency |
|---:|---:|---:|---:|---:|
| 1 | 13,223 | 0.08 ms | 1,283 | 0.78 ms |
| 8 | 105,074 | 0.08 ms | 7,049 | 1.14 ms |
| 16 | 210,842 | 0.08 ms | 12,229 | 1.31 ms |
| 32 | 226,612 | 0.14 ms | 20,775 | 1.54 ms |
| 64 | **237,729** | 0.27 ms | **34,352** | 1.86 ms |
| 256 | 129,963 | **1.97 ms** | 26,104 | **9.81 ms** |

**Reads** scale until every hardware thread is busy. From 16 to 64 connections, throughput rises by only 13% while latency triples: the additional queries are standing in line. At 256, the server spends so much time switching between processes that throughput falls by **45%**.

**Writes** behave differently. They spend most of their time waiting for the disk and not for the CPU, and with [group commit](./08-wal-and-recovery.md) one sync serves many of them. So they gain up to 64 connections, far beyond the number of threads. At 256 they get worse as well.

You may know the formula `connections = cores × 2 + disks`. For this machine it gives 8 × 2 + 1 = 17. For the reads that is a sensible value. For the writes it reaches about a third of the best throughput. Formulas are a place to start. **What counts is whether queries wait for the CPU, for the disk, or for each other**, and you find that out by measuring your own workload.

The other lesson is that the curve is flat around the peak and steep on the far side. Somewhat too few connections cost little. Far too many cost a lot, and exactly when load is highest.

## The sum over all instances

The database does not see "a pool of 25". It sees the sum:

```text
40 instances × 25 = 1,000 connections
plus workers, cron jobs, migrations, monitoring, and twice as many instances during a deployment
```

Turn the calculation around. Start from what the database can handle well, say 60 active queries. Reserve some for administration, and divide the rest:

```text
(60 − 10) / 40 instances = 1.25 connections per instance
```

That is the point at which application-side pools stop working. No instance can live with one connection, although most of the time most of them need none. The connections are idle in the wrong place. A pooler in the middle fixes this.

## PgBouncer

PgBouncer accepts connections from many clients and forwards their queries over a few connections to the server. A client connection costs it a few kilobytes. The mode decides when a server connection goes back into the pool:

| Mode | Returned | Consequence |
|---|---|---|
| Session | When the client disconnects | Everything works, and little is gained |
| **Transaction** | After each transaction | Few server connections serve many clients. Session state breaks |
| Statement | After each statement | No transactions with several statements |

Transaction mode is the one that makes the difference. In the lab, 1,000 clients share 20 server connections:

| | Reads/s | Latency |
|---|---:|---:|
| 250 clients, direct | 67,589 | 3.7 ms |
| 250 clients, through PgBouncer | 12,569 | 19.9 ms |
| 1,000 clients, through PgBouncer | 21,938 | 45.6 ms |
| 1,000 clients, direct | Refused: `max_connections` is 300 | |

Notice that **PgBouncer made this test slower**. It adds a stop on the way, and it uses a single CPU core. With tiny queries at full speed, that core is the limit. Real clients are idle most of the time and their queries take longer, so that the core is rarely the limit. If it is, run several PgBouncer processes. You do not use a pooler because it makes queries faster. You use it so that a thousand mostly idle clients do not need a thousand server processes.

### What transaction mode breaks

After each transaction you may get a *different* server connection, and someone else gets yours. Anything that you left behind stays there. The lab `connlab` runs two clients, `a` and `b`:

```text
PgBouncer, transaction mode
  a's server process: 4524, later 4544; b's: 4524
  a SET statement_timeout = 1234ms and now sees: 0
  b never set it and sees: 1234ms
  a takes advisory lock 42; a's unlock succeeds: false
  protocol-level prepared statements work: yes
```

Go through it line by line. Client `a` set a timeout for its session. It is now on a different connection, where the timeout does not exist. Client `b` has inherited `a`'s timeout and will see queries fail for a reason that nobody finds in its code. The advisory lock is worse. `a` took it on one connection and tried to release it on another. The lock is still held, by a connection that belongs to nobody. No error was raised anywhere.

| Feature | In transaction mode | Instead |
|---|---|---|
| `SET` | Leaks to others | `SET LOCAL` inside a transaction, or `ALTER ROLE ... SET` |
| `pg_advisory_lock` | Cannot be released reliably | `pg_advisory_xact_lock` |
| `LISTEN` | Does not work | A separate direct connection |
| Temporary tables | Lost or visible to others | `ON COMMIT DROP`, within one transaction |
| SQL `PREPARE` | Does not work | Prepared statements of the protocol (see below) |

**[Implementation detail — PgBouncer 1.21 and later]** Prepared statements at the protocol level, which pgx uses by default, work if [`max_prepared_statements`](https://www.pgbouncer.org/config.html) is not zero. PgBouncer then remembers each statement and prepares it on a server connection when needed. Much advice on the internet dates from before this, and tells you to turn off prepared statements. Check your version.

And long transactions hurt more than before. A transaction that waits two seconds for an HTTP call occupies one of *20* connections and not one of a thousand.

## Setting it up

**[Common practice]** For a service with many instances:

1. Find the peak for your workload with a test like `pool.sh`. Set PgBouncer's `default_pool_size` a little below it.
2. Keep a small pool in each instance as well. It saves the round trips for opening connections and limits what one instance can request.
3. Set `statement_timeout`, `idle_in_transaction_session_timeout` and `lock_timeout` **per role** with `ALTER ROLE`, so that they do not depend on a session.
4. Limit the time that a request waits for a connection, and fail quickly after that. Under overload, a fast error is better than a queue in which everyone times out ([Module 06](../06-go-production/09-connections-and-resources.md)).
5. Give migrations, reports and administration a direct connection that does not go through the pool.

## What breaks this design?

- **A slow query spreads.** One endpoint with a missing index occupies all 20 connections, and all other endpoints wait. Separate pools for important and unimportant work limit the damage.
- **A reconnect storm.** The database restarts, and 1,000 clients reconnect in the same second. Each one costs a process and a password check. A pooler absorbs that. Without one, add jitter to reconnects.
- **At 10× the instances**, for example with serverless functions, application-side pools make no sense, because every function has its own. A pooler or a proxy becomes mandatory.
- **The pooler is part of your security boundary.** It holds connections of several users in one process. **[Implementation detail]** The [changelog](https://www.pgbouncer.org/changelog.html) of PgBouncer 1.26.2 describes a flaw in transaction mode that let a client execute SQL as another user (CVE-2026-145683). Update it as promptly as the database.
- **PgBouncer is now a single point of failure.** Run at least two, or one beside each instance. In the second case the sum over all instances is back.

## Experiment

```bash
cd projects/labs && go run ./08-databases/connlab     # 5 seconds
cd 08-databases && ./pool.sh                          # 70 seconds
```

PostgreSQL 18.7 and PgBouncer in Docker, Ryzen 7 5800U with 16 hardware threads. In `pool.sh` part 1, `pgbench` runs on the same machine over a Unix socket and competes for the same CPUs. A separate load generator would move the peak somewhat to the right.

## Exercises

1. **Estimation.** A database reaches its peak at 80 active connections. There are 30 web instances, 10 workers and a nightly report. Assign the connections, with and without PgBouncer. What happens during a rolling deployment?
2. **Debugging.** Since the introduction of PgBouncer, some queries fail with "canceling statement due to statement timeout", although the service does not set a timeout. Explain it, and find the culprit.
3. **Implementation.** Write a Go test that starts two clients through PgBouncer in transaction mode and fails if a `SET` from one can be seen by the other. Run it against your own data-access layer.
4. **Performance.** Repeat part 1 of `pool.sh` with a query that takes 5 ms of CPU time. Predict where the peak moves before you run it.

## Common misconceptions

- **"Timeouts while waiting for a connection mean that the pool is too small."** They mean that connections come back too slowly. First find out what they are doing.
- **"An idle connection costs nothing."** It costs memory, and one that is idle *in a transaction* costs much more.
- **"PgBouncer makes the database faster."** It protects it from too many connections. Each query takes a little longer.
- **"Transaction mode is transparent."** It breaks silently whatever depends on a session.

## Interview perspective

"How large should the connection pool be?" The weak answer is a number, or "large enough". A strong answer adds up all instances, relates the sum to what the database can execute at the same time, and describes how to find that value by measurement. A good follow-up is "you double the number of instances. What happens?"

## Solution to the prediction

**Reads peak at 64 connections and are nearly there at 16**, the number of hardware threads. **At 256, throughput drops by 45%** and latency is 24 times higher.

**Writes** keep gaining until 64, because they mostly wait for the disk and commits share a sync.

## Summary

A PostgreSQL connection is a process. It takes about 10 ms to open and holds memory while it is idle. Throughput peaks at a modest number of active connections and falls beyond it. Add up the pools of *all* instances. When the sum is too large, put PgBouncer in transaction mode in between, and remove everything from your code that depends on session state.

## Further reading

- [PgBouncer features](https://www.pgbouncer.org/features.html) — PgBouncer (type: documentation). The table of what works in which mode. Check it before you switch.
- [Number Of Database Connections](https://wiki.postgresql.org/wiki/Number_Of_Database_Connections) — PostgreSQL wiki (type: article). The reasoning behind the well-known formula.
- [pgxpool source](https://github.com/jackc/pgx/tree/v5.13.0/pgxpool) — Jack Christensen (type: source). Read `Acquire` and the background health check. What happens to a connection whose transaction was not finished?
