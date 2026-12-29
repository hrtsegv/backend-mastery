---
title: "The partition key decides whether 256 partitions do more than one"
sidebar_label: Partitioning and hot keys
description: "Choosing a partition key by its hottest value: range, hash and directory, salted keys, splitting ranges, local and global secondary indexes, and shuffle sharding and cells against customers who break everything they touch."
---

# The partition key decides whether 256 partitions do more than one

An event service stores 1,000 writes per second in a table with 8 partitions. The writes are being refused. The team raises the number to 64, then to 256. Nothing changes. The bill is 32 times higher, 255 partitions are asleep, and one is at its limit. The partition key is the date.

:::tip[Predict first]
Each partition can take 1,000 writes per second. The largest of your customers causes 10.2% of all writes. The key is the customer. How many writes per second can the table take in total with 8 partitions, and how many with 256? And if you index a second column: which is cheaper for 90% reads through this index, 64 local indexes or a global one?
:::

[Module 08](../08-databases/12-partitioning-and-sharding.md) explained how data gets into shards, how it moves, and why transactions across shards hurt. This chapter is about the *load*: who divides it, and what happens to the part that can't be divided.

## The hottest key is the limit

There are three ways to find the partition of a row:

- **By range.** A to F are in partition 1, G to M in partition 2. Neighbours stay together, so "all orders of this week" is one read. The price is that they are also *written* together.
- **By hash.** Everything is mixed evenly, and neighbours are lost.
- **By directory.** A table says where each key lives. It can do anything, and it has to be looked up, cached and kept correct.

Now the load. In the lab, each partition can take 1,000 writes per second (that is the [real limit in DynamoDB](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/bp-partition-key-design.html)). The customers have different sizes, as they always do. The largest one causes 10.2% of the writes. How much can the whole table take until the first partition is full?

| Partition key | 8 partitions | 16 | 64 | 256 |
|---|---:|---:|---:|---:|
| Time | 1,000 | 1,000 | 1,000 | **1,000** |
| Hash of the customer | 4,643 | 6,968 | 8,946 | **9,557** |
| Hash of customer and one of 16 suffixes | 7,491 | 14,151 | 43,859 | 73,901 |
| The same, only for the 20 largest customers | 7,303 | 13,718 | 34,377 | 56,784 |
| Hash of the order number | 7,963 | 15,897 | 63,167 | **248,355** |

**Time is the worst key there is.** All new rows belong to today. The table has exactly one partition that works, and it changes at midnight.

**The customer looks good, and stops growing.** From 64 to 256 partitions, the capacity rises by 7%. The reason fits into one line:

> highest total ≤ limit of one partition / share of the hottest key = 1,000 / 0.102 = **9,788**

No number of partitions can break this limit, because one key can't be in two places. So when you choose a key, don't ask how many values it has. Ask: **what share of the load does its hottest value have, today and after the next large customer signs?**

**The order number divides perfectly**, and "all orders of this customer" now asks 256 partitions. This is the central conflict. A key that divides well makes reading hard, and the other way round.

### Salting

The usual compromise: add a suffix to the hot key. `customer-17` becomes `customer-17#0` to `customer-17#15`, chosen at random when writing. The hottest key now has a 16th of its load, and the table can take 7.7 times as much with 256 partitions. In return, reading this customer means 16 queries.

The fourth line of the table is the better variant: only the 20 largest customers get suffixes. You keep three quarters of the gain, and for everybody else, reading stays a single query. The cost is a small list that all writers and readers must know. When a customer is added to it, readers have to look in both places for as long as old rows exist.

## Ranges that split themselves

Range partitioning has a remedy: if a range is too busy, divide it. CockroachDB, Spanner, TiKV and HBase work like this. The lab lets 8,000 writes per second hit a single range, and any range above 1,000 may split once per round. The load of the busiest one:

| Keys | At first | 1 | 2 | 3 | ... | 7 |
|---|---:|---:|---:|---:|---|---:|
| Names, unevenly distributed | 8,000 | 4,030 | 2,047 | 1,017 | | 993 |
| One very popular key (40%) | 8,000 | 6,550 | 3,292 | 3,304 | | 3,294 |
| Time | 8,000 | 8,000 | 8,000 | 8,000 | | **8,000** |

With names, splitting works very well. It adapts to the data, which no fixed hash does. Then there are two cases in which it can't help. The popular key ends up alone in its range, and a single key can't be split. And with growing keys, each split creates a full range with yesterday's data, and an empty one that receives everything.

DynamoDB does something similar: [adaptive capacity](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/burst-adaptive-capacity.html) moves throughput to the busy partitions and isolates frequently used items, up to the limit of a partition. The limit stays.

**[Common practice]** If your key contains the time, put something in front of it that divides the load: `(sensor, time)` instead of `time`. A UUIDv7 or an increasing number as the primary key of a *range-partitioned* database is the same mistake in another form. In a single B-tree it is [desirable](../07-storage-engines/05-btrees.md).

## A second way to find the same data

Orders are divided by customer. Now you need them by status as well. A secondary index can live in two places:

- **Local:** each partition has an index of its own rows. A write stays within one partition. A query by status must ask all of them.
- **Global:** the index is divided by status. A query asks one partition of the index, and then fetches the rows. A write changes the row, and the index in up to two other partitions (remove the old entry, add the new one).

Operations on partitions per second, for 10,000 requests per second, if a query finds 10 rows:

| Share of queries by the index | Local, 8 partitions | Local, 64 partitions | Global |
|---:|---:|---:|---:|
| 1% | **10,700** | **16,300** | 30,800 |
| 10% | **17,000** | 73,000 | **38,000** |
| 50% | **45,000** | 325,000 | 70,000 |
| 90% | **73,000** | 577,000 | 102,000 |

With 8 partitions, local wins every time. With 64, it wins only if there are hardly any queries. **The cost of a local index grows with the number of partitions, the cost of a global one doesn't.** So a design that worked with 8 partitions can fail because you added more of them for something else.

And there is the tail. A query that asks 64 partitions waits for the slowest one. If each partition is slow for 1% of its answers, then 1 − 0.99⁶⁴ = 47% of these queries are slow.

The global index has another price: it lives in another partition, so either every write is a transaction across partitions, or the index is updated *later*. DynamoDB's global indexes are [eventually consistent](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/GSI.html) **[Guaranteed]**. After you change the status, the old one may still be found for a moment. Also, `status` has perhaps five different values. As a partition key for the index it is as bad as the date.

## Limit the damage: shuffle sharding and cells

Until now, a customer was *large*. The next one is *poisonous*: their requests trigger a bug, and every worker that processes one crashes. The client retries, of course, and the load balancer sends the next attempt to the next worker.

100 workers and 1,000 customers. How many *other* customers have no worker left?

| Assignment | 1 bad customer | 3 bad customers |
|---|---:|---:|
| Everybody uses all workers | 999 | 997 |
| 20 fixed groups of 5 workers | 49 | 140 |
| **5 workers chosen for each customer** | **0** | **0** (at most 1 in the simulation) |

In the third line, the customers still share all workers, and only the *combinations* differ. That is **shuffle sharding**. There are 75 million ways to choose 5 of 100, so it is very unlikely that two customers have the same five. Of the others, about 230 lose one or more of their five workers, and their clients must be able to use the remaining ones.

It costs no additional hardware. The conditions: clients retry with another of *their* workers, and four, three or two workers can carry the load of a customer for a while. Amazon's Route 53 uses it for name servers. With 2,048 virtual servers and four per customer, there are [730 billion combinations](https://aws.amazon.com/builders-library/workload-isolation-using-shuffle-sharding/).

**Cells** go further. Instead of one system for all, you run several complete copies: application, cache, queue, database. Each customer belongs to one. What you gain:

- A bad release, a bad customer or a damaged database affects one cell.
- **You know the largest size.** A cell has been tested up to 10,000 customers. For more, build another cell instead of finding out what happens at 11,000.

What it costs: each cell has its own reserve, large customers may not fit into any of them, moving a customer is a project, and questions about all customers need a separate system. The router in front of the cells is the one part that everybody shares, so keep it as simple as possible: look up the cell, pass on the request.

## Resharding is part of the design

Any scheme is wrong after some time. Decide on the first day how you will change it:

- **More logical partitions than machines.** 1,024 slots on 4 machines become 1,024 slots on 8, and no key changes its slot. Moving a slot copies data, and doesn't recalculate anything. [Module 08](../08-databases/12-partitioning-and-sharding.md) moved one under load.
- **Move large customers individually.** This requires a directory, at least for exceptions.
- **Reserve capacity for the move.** Copying costs reads on the old machine, which is overloaded, or you wouldn't be moving. Begin at 60%, not at 95%.

## What breaks this design?

- **The hot key changes.** Yesterday it was customer 17, today it is a product on television. Measure the top keys per partition all the time. The average over partitions shows nothing ([Chapter 3](./03-bottleneck-analysis.md)).
- **A second dimension.** Customers are evenly divided by number, but not by size on disk or by CPU time. One partition is full, another is busy.
- **The unassigned value.** `customer_id = 0` for all anonymous users is one key.
- **A batch job in key order.** It reads or writes partition after partition, and each one is overloaded for some minutes. Shuffle the order.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/partlab      # about 5 seconds, no server needed
```

Double the share of the largest customer in the source. Calculate the new limit for "hash of the customer" first. Then, in Section 4, give each customer 2 workers of 100 instead of 5, and predict how many others lose everything with 3 bad customers.

## Exercises

1. **Estimation.** 40,000 writes per second, 1,000 per partition, and the largest customer has 6%. How many suffixes does this customer need at least, if a partition should be at most half full? What does reading all of this customer's data cost?
2. **Architecture.** Choose the partition key for (a) chat messages, (b) bids in an auction in which one item becomes famous, (c) sensor data that is read by device and day. For each one, name the hottest value and the most common read.
3. **Production.** Which key in your system has the largest share of the load? How do you find out without reading all requests?
4. **Prediction.** You have 8 workers and assign 2 to each customer by shuffle sharding. How many combinations are there? What share of the other customers lose everything if one is poisonous, and what share would it be with 4 fixed pairs?

## Common misconceptions

- **"More partitions give more throughput."** Only until the hottest key fills one of them.
- **"A key with many values divides well."** Millions of customers, and one of them is 10%.
- **"Hashing prevents hot partitions."** It distributes *keys*. It can't divide *a* key.
- **"The database splits automatically."** Not a single key, and not the end of a growing range.

## Interview perspective

After you name a partition key, the next question is always: "What if one customer is very large?" Have the formula ready: the limit of a partition divided by the share of the hottest key. Then offer salting for large customers, and mention what it does to reads. For secondary indexes, say who pays in each variant, the writer or the reader, and that a global index is usually updated later. Shuffle sharding is a strong addition when the question is about failures instead of load.

## Solution to the prediction

With the customer as the key: **4,643** writes per second with 8 partitions, and only **9,557** with 256. The limit is 9,788, however many you add.

For 90% reads through the index, the **global** index is cheaper than 64 local ones: 102,000 instead of 577,000 operations. With 8 partitions it would be the other way round.

## Summary

The number of partitions is a promise, and the hottest key decides whether it is kept. Calculate its share before you choose the key, and add suffixes only to the keys that need them. Splitting helps with uneven data, but not with a single key or with time. A local index makes readers pay, a global one makes writers pay, and the first gets worse with each partition you add. And divide not only the load but also the damage, with shuffle sharding or with cells.

## Further reading

- [Best practices for designing partition keys](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/bp-partition-key-design.html) — AWS (type: documentation). Limits per partition, and salting under the name "write sharding".
- [Workload isolation using shuffle-sharding](https://aws.amazon.com/builders-library/workload-isolation-using-shuffle-sharding/) — Colm MacCárthaigh, Amazon Builders' Library (type: article). With the calculation for Route 53.
- [Designing Data-Intensive Applications](https://dataintensive.net/) — Martin Kleppmann (type: book). The chapter on partitioning covers secondary indexes and rebalancing.
