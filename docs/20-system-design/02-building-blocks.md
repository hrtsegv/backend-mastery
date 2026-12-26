---
title: "One number that nobody had checked, and four boxes too many"
sidebar_label: Building blocks with numbers
description: "What one PostgreSQL, one Redis, one log and one Go process can do, measured in the same run, with the CPU time that each operation costs. Then the limits by contract, what each block adds and how it fails, and the monthly bill of one service at three sizes."
---

# One number that nobody had checked, and four boxes too many

*This story is constructed. The numbers are measured below.*

In a design review, somebody says: "It's 2,000 reads per second. PostgreSQL can't do that, so we need Redis." Everybody nods. But Redis has to learn about changes, so there's Kafka now. Kafka needs somebody who reads the changes from the database. And if Redis is empty after a restart, the database gets the 2,000 reads that it can't do, so there are three Redis machines and a script that fills them.

A trainee has written something down during the meeting, and asks: "How many *can* PostgreSQL do?" It takes ten minutes to find out. On the trainee's laptop, it's about a hundred thousand.

:::tip[Predict first]
Everything runs on the same laptop, and each item has 1 KB. (a) Put these in order for *one* client: a lookup in a Go map, HTTP to another Go process, a Redis `GET`, a PostgreSQL row by key, a PostgreSQL insert with commit. Estimate the time for each. (b) Now there are 64 clients. Which one answers more requests per second, one Redis or one PostgreSQL?
:::

## What one of each can do

`blocklab` sends the same 1 KB through each block, first with one client, then with 64:

| | One client, median | 64 clients, per second | Median | p99 | CPU of the server, each |
|---|---:|---:|---:|---:|---:|
| Go map with a lock | 94 ns | 33.1 million | 469 ns | 593&nbsp;ns | – |
| HTTP to another Go process | 76 µs | 127,200 | 0.36 ms | 3.1&nbsp;ms | 51 µs |
| Redis `GET` | 64 µs | **40,300** | 1.6 ms | 2.8&nbsp;ms | **25 µs** |
| Redis `SET` | 66 µs | 40,100 | 1.5 ms | 2.8&nbsp;ms | 25 µs |
| PostgreSQL, a row by key | 243 µs | **104,200** | 0.52 ms | 1.9&nbsp;ms | **90 µs** |
| PostgreSQL, one row, commit | 649 µs | 38,400 | 1.4 ms | 5.4&nbsp;ms | 184 µs |
| PostgreSQL, 100 rows, commit | 2.0 ms | 119,100 rows | 54 ms | 104&nbsp;ms | 38 µs per row |
| JetStream, `fsync` every 2 min | 341 µs | 48,900 | 1.3 ms | 2.5&nbsp;ms | 37 µs |
| JetStream, `fsync` always | 1.1 ms | **1,027** | 63 ms | 104&nbsp;ms | 196 µs |

<small>Ryzen 7 5800U with 16 threads, shared by clients and servers, on battery with a warm processor. PostgreSQL 18.7, Redis 8.12.2, NATS 2.15.4 in Docker, Go 1.26.6. All data fits into memory.</small>

These are laptop numbers. Don't copy them into a design. Even on the same laptop, `pgbench` got [238,000 lookups per second](../08-databases/10-connection-pooling.md#finding-the-peak) out of PostgreSQL. It asked for one small number, and here a Go program asks for 1 KB. So copy the *relations*, and measure your own.

**Leaving the process is the first expensive step.** From the map to Redis it's a factor of almost 700, although both run on the same machine and there's no cable at all. In a data center, the network adds another 0.1 to 0.5 ms **[Approximation]**. Then Redis takes 0.3 ms and PostgreSQL 0.5, and the difference is much less impressive.

**"Redis is faster than PostgreSQL" is two sentences.** For one request it's true: 64 µs against 243, and less than a third of the CPU time. But with 64 clients, one Redis answers 40,300 per second, and one PostgreSQL 104,200. The last column says why. 25 µs × 40,300 is one second of CPU time per second. Redis runs its commands in one thread **[Implementation detail]**, and that thread is full. PostgreSQL used more than nine processors for its result. So a second Redis process helps, and a larger machine for Redis doesn't.

**A number without its promise is worth nothing.** "It's on disk when you get your answer" is true for three lines: both PostgreSQL inserts, and the last one. With the same promise, one makes 38,400 per second and the other 1,027. PostgreSQL collects the commits of many clients and writes them with one `fsync` ([Module 8](../08-databases/08-wal-and-recovery.md)). JetStream writes each message on its own. Its default setting is 48 times as fast, because it promises less: after a power failure, up to two minutes can be missing ([Module 14](../14-messaging/04-broker-replication.md)).

**Batches change the price, not only the speed.** A row costs 184 µs of CPU alone, and 38 in a group of 100.

### The column to take with you

Rates depend on how many cores somebody has. The last column doesn't, so it's the one for your estimates:

> CPUs needed = operations per second × CPU time per operation. Then plan for half busy.

For the parcels of the [last chapter](./01-the-design-method.md), that's 3,300 scans × 184 µs + 2,200 lookups × 90 µs = 0.8 CPUs at the peak. You need two, and you'll buy eight for the memory. A "big" system often fits into one machine. You only notice it if you calculate.

## Limits that are in the contract

Other limits don't depend on a machine. They're in the documentation, and more money doesn't move them:

| | Limit |
|---|---|
| DynamoDB, one partition | [3,000 read and 1,000 write units](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/bp-partition-key-design.html) per second |
| S3, one prefix | [at least 3,500 writes and 5,500 reads](https://docs.aws.amazon.com/AmazonS3/latest/userguide/optimizing-performance.html) per second; a small object takes 100 to 200 ms |
| SQS FIFO | [300 calls per second](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/quotas-messages.html), 3,000 messages with batches; far more in the high-throughput mode |
| NAT gateway | [55,000 connections](https://docs.aws.amazon.com/vpc/latest/userguide/nat-gateway-basics.html) per address to the same destination |
| etcd | [1.5 MiB per request, 2 GiB of data](https://etcd.io/docs/v3.6/dev-guide/limit/) by default, 8 GiB as the suggested maximum |

The first line surprises most people. DynamoDB as a whole has practically no limit. But *one key* lives in one partition, and one popular key gets 1,000 writes per second and not more. On our laptop, PostgreSQL makes 38,000. "Unlimited" is a statement about the sum, and never about a single key ([Module 10](../10-scalability/05-partitioning-and-sharding.md)).

Such numbers change. Look them up on the day you need them, and write the date next to them.

## What each block brings along

A block solves one problem and brings two others. Before you add one, read the last two columns aloud:

| Block | What you get | What's full first | What happens when it's gone |
|---|---|---|---|
| Load balancer | one address, sick servers left out | handshakes, connections | nothing works |
| PostgreSQL | transactions, any question | writes, then connections | no writes until the standby takes over |
| Cache | short answers, less load behind it | one processor, memory | the database gets everything at once |
| Key-value service | lookups by key, no servers | the hottest key | nothing works |
| Log | many readers, each at its own speed, again from the start | partitions, if order matters | producers wait, or lose |
| Queue | each job to one worker, repeated on failure | rarely the queue: the workers | work piles up |
| Object storage | cheap bytes without an end | requests per prefix, 100 ms each | no files, new or old |
| CDN | short distances, less traffic for you | whatever can't be cached | your servers get everything |
| Coordination (etcd) | one truth, leases | writes, all through one leader | no *new* leaders; what runs goes on |

In the last column, two kinds of failure hide. If a queue is gone, work comes later. If a cache is gone, its *whole load* moves to somewhere else, at once, to a place that hasn't seen it for months. A cache that you can't do without isn't a cache any more ([Module 9](../09-caching/07-load-bearing-caches.md)).

And they add up. A request that needs five blocks, each of them there 99.95% of the time, works 99.75% of the time. That's 22 hours per year instead of 4.4.

### The smallest thing that keeps the promise

| You need | Try first | Until |
|---|---|---|
| jobs that run in the background | a table with `SKIP LOCKED` ([P2.7](../14-messaging/14-project-job-queue.md)) | several thousand jobs per second |
| one of three servers does it | a row with an expiry date ([Module 13](../13-consensus-and-coordination/11-coordinators-and-single-writers.md)) | the database may no longer be in between |
| a cache | a map in the process ([P1.6](../09-caching/10-project-in-memory-cache.md)) | it doesn't fit, or the servers have to agree |
| events for others | an outbox table ([Module 14](../14-messaging/10-outbox-and-cdc.md)) | many readers, or readers who begin again |
| text search | PostgreSQL's own | the order of the results is the product |
| settings that change | a file, read again every ten seconds | seconds matter |

**[Common practice]** Four of six are the database that you already have. It has backups, a standby, an alert, and people who know it. A new block has none of that on its first day.

## The bill at three sizes

`billlab` takes one service and calculates it three times. Each request reads two rows, every tenth one writes a row, and each answer has 5 KB:

| Dollars per month | 100 requests/s | 5,000/s | 100,000/s |
|---|---:|---:|---:|
| Balancer | 27 | 542 | 10,528 |
| Servers | 106 | 265 | 5,292 |
| PostgreSQL with standby, storage | 258 | 1,511 | 13,469 |
| Cache | 0 | 0 | 512 |
| Traffic between zones | 7 | 368 | 7,358 |
| Traffic to the internet | 118 | **5,418** | **69,591** |
| **Together** | **516** | **8,104** | **106,751** |
| Per million requests | 1.96 | 0.62 | 0.41 |

<small>List prices of AWS in us-east-1, December 2026, without discounts, support, logs and people. Assumption: 1,000 requests per second on two CPUs, half busy.</small>

**At the small size, you pay for existing.** Two servers and a standby run even if nobody comes. The design hardly matters. Any hour that you spend on it costs more than it can ever save.

**At the large size, you pay for bytes.** Two thirds of the bill are traffic to the internet. An answer of 2.5 KB instead of 5 saves 35,000 dollars per month there. No database tuning comes close.

The same data can be paid for in another way. DynamoDB has no server that waits. You pay per read and write:

| Only the data | 100/s | 5,000/s | 100,000/s |
|---|---:|---:|---:|
| PostgreSQL | 258 | 1,511 | 13,469 |
| DynamoDB, on demand | **62** | 2,589 | 50,525 |

At the small size, it's a quarter of the price, and at the large one nearly four times as much. Neither is "cheaper". The lines cross somewhere between a few hundred and a few thousand requests per second, depending on the machine that you'd need, and with traffic that comes in short peaks, much later. That's what an architecture decision looks like: a number at which the answer changes.

## What breaks this design?

- **The data doesn't fit into memory.** Then a lookup reads from disk, and 90 µs of CPU aren't the problem any more. Measure with your own size, and with a cache that's cold.
- **The sum of the connections.** 100 servers with a pool of 20 are 2,000 connections, and [PostgreSQL gets slower](../08-databases/10-connection-pooling.md) long before.
- **"Managed" isn't "endless", and it isn't "not my problem".** AWS says that a failover of a managed PostgreSQL [typically takes 60 to 120 seconds](https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/Concepts.MultiAZ.Failover.html). Somebody has to decide what your service says during these two minutes.
- **The block that everybody uses.** One Redis for sessions, limits and the cache is cheaper than three. Then one bad key of one team takes down the login of another ([shared fate](../17-reliability/03-failure-domains.md)).

## Experiment

```bash
cd projects/labs
go run ./20-system-design/blocklab     # 55 s, Docker, Linux
go run ./20-system-design/billlab      # calculation only
```

1. Predict before you run it with `-clients 256`: which blocks do more per second, which do less, and which only answer later?
2. Now `-size 10000 -items 20000`. One block does eight times fewer rows per second. The CPU column shows that it isn't the disk. What does this block do with a value of more than 2 KB?
3. In `billlab`, put in a service of yours. Which line is the largest? Did you expect it?

## Exercises

1. **Calculation.** An API gets 8,000 requests per second at the peak. Each one reads three rows by key and inserts one. How many CPUs does PostgreSQL need, half busy, according to the table? What if ten inserts are collected in one commit? (Assume 60 µs per row for that.)
2. **Debugging.** Redis answers 40,000 requests per second and gets slower and slower. The machine has 16 cores, and the graph says "CPU 6%". A colleague orders a machine with 32 cores. What will happen? Name three things that would help.
3. **Decision.** At how many requests per second does DynamoDB cost the same as the small PostgreSQL, and as the medium one? What else belongs into this decision besides money?
4. **Design.** Draw a system that you know. For every block, write down what happens when it's gone for ten minutes. Then take one block away and say what's lost.

## Common misconceptions

- **"Databases are slow."** Queries are slow: without an index, a thousand times per page, or with a transaction that waits for a person. A lookup by key isn't.
- **"Redis makes everything faster."** It takes load away from something else. If there's no load, it's one more round trip, and one more truth.
- **"The cloud scales by itself."** The sum does. A single key, a single partition, a single prefix doesn't.
- **"We'll choose the technology first, then the design."** The block follows from the promise, and the promise from the hard part.

## Interview perspective

You don't have to know these numbers by heart. You need three of them, roughly: a call to something on the same network takes under a millisecond, one database can do tens of thousands of simple operations per second, and one process does about a thousand *real* requests per second and core. With these, you can answer "do we need a cache?" with a calculation instead of an opinion, and that's rare. Strong candidates also say what a block costs in operation. "Then we'd have Kafka, and somebody has to be able to repair it at night" is a good sentence in an interview.

## Solution to the prediction

(a) Map 94 ns, Redis 64 µs, HTTP 76 µs, PostgreSQL by key 243 µs, insert with commit 649 µs. Most people get the order right and the first distance wrong: between the map and *any* other process, there's a factor of almost 700. (b) PostgreSQL, with 104,200 against 40,300. A single Redis uses one core for its commands, and PostgreSQL took nine.

## Summary

- One of each can do more than most designs ask for. Calculate before you add the second one.
- Take the CPU time per operation with you, and not the rate. Rate × CPU time = the machine that you need.
- Compare speeds only for the same promise.
- Every block brings a limit and a failure with it. If a cache is gone, its load moves.
- Small systems pay for existing, and large ones for bytes.

## Further reading

- Brendan Gregg, [*Systems Performance*](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), 2nd edition, chapter 2 (type: book). How to make a number out of "it's slow".
- Frank McSherry, Michael Isard, Derek Murray, [*Scalability! But at what COST?*](https://www.usenix.org/system/files/conference/hotos15/hotos15-paper-mcsherry.pdf) (type: paper, 6 pages). Clusters with hundreds of cores against one laptop with one thread. The laptop wins surprisingly often.
- Dan McKinley, [*Choose Boring Technology*](https://boringtechnology.club/) (type: talk). Why each new block costs something that isn't on the bill.
