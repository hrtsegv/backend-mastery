---
title: "Partitioning helps you delete; sharding helps you write"
sidebar_label: Partitioning and sharding
description: "Partitioning in one PostgreSQL server and sharding across many: pruning and planning time measured, shard keys, resharding arithmetic, large tenants, and the tail latency of asking every shard."
---

# Partitioning helps you delete; sharding helps you write

An `events` table has two billion rows. Queries are slow, so the team divides it into monthly partitions. Most queries become *slower*, because they filter by user and not by month, and each of them now searches 24 indexes instead of one. What improved is something nobody had asked for: deleting old data went from a night to a fraction of a second.

Dividing a table is a good answer to certain questions. This chapter is about knowing which ones, before you do it.

:::tip[Predict first]
You remove January's data from a table with 3 million events. How much faster is dropping a partition than `DELETE`? Then: a system stores each key on shard `hash(key) mod 8`. You add a ninth shard. What share of all the keys has to move?
:::

## Two different things

| | Partitioning | Sharding |
|---|---|---|
| Where the pieces are | In **one** server | On **many** servers |
| What it relieves | Maintenance, and scans of old data | CPU, disk and memory of the whole server |
| Transactions and joins | Work as before | Only within one shard, unless you do much more |
| Unique constraints | Must contain the partition key | Only within one shard |
| Cost | Low | High, and permanent |

Partitioning adds no capacity. All partitions share the same CPU, disk and log. If the server cannot keep up with the writes, partitions do not help.

## Partitioning in PostgreSQL

```sql
CREATE TABLE events (id bigint, tenant int, at timestamptz, body text) PARTITION BY RANGE (at);
CREATE TABLE events_2026_06 PARTITION OF events FOR VALUES FROM ('2026-06-01') TO ('2026-07-01');
```

The parent table is empty. Each partition is a normal table with its own indexes and its own `VACUUM`. There are three ways to divide: by `RANGE` (usually time), by `LIST` (a region, a large customer) and by `HASH` (evenly).

### Pruning

If a query contains the partition key, the planner leaves out all partitions that cannot match. This is called **pruning**. In the lab, with twelve months:

```text
WHERE tenant = 7 AND at >= '2026-06-01' AND at < '2026-07-01'
  -> Bitmap Heap Scan on events_2026_06              one partition

WHERE tenant = 7
  -> Append
       -> Index Only Scan ... on events_2026_01
       -> Index Only Scan ... on events_2026_02      ... and ten more
```

The second query searches twelve indexes. That is what went wrong in the opening story. **Partition by a column that is in nearly every important query**, or accept that the others get slower.

### Deleting

| Removing January (255,000 of 3 million rows) | Time |
|---|---:|
| `DELETE` | 2,374 ms |
| `VACUUM` afterwards | 435 ms |
| `DROP TABLE events_2026_01` | **20 ms** |

`DROP` is about 140 times faster, and the difference grows with the size, because it removes files and does not visit rows. It writes hardly any log, leaves no [dead rows](./05-mvcc.md), and gives the space back to the operating system right away. If your data has an expiry date, this alone justifies partitions.

`DROP` takes an `ACCESS EXCLUSIVE` lock on the parent table, briefly. Do it with a [`lock_timeout`](./07-locking.md), or use `ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY` first and then drop the detached table.

### What it costs

- **Unique keys.** `ALTER TABLE events ADD PRIMARY KEY (id)` fails: *"unique constraint on partitioned table must include all partitioning columns"*. Each index covers only its own partition, so PostgreSQL could not check the others. `PRIMARY KEY (id, at)` works, and promises less: the same `id` could appear with two different times.
- **Planning time.** For a query without the partition key, the planner has to look at every partition:

| Partitions | Planning with the key | Planning without it |
|---:|---:|---:|
| 10 | 0.03 ms | 0.11 ms |
| 100 | 0.04 ms | 0.92 ms |
| 1,000 | 0.13 ms | **31 ms** |

- **Partitions have to exist.** If nobody created next month's, inserts fail at midnight on the first. Create them well ahead with a job or with `pg_partman`, and alert when the newest one is getting close.

**[Common practice]** Partition when you regularly remove old data, or when the table is so large that `VACUUM` and index builds take hours. Choose the size so that you have dozens of partitions, not thousands. For a table of 20 GB without expiry, a good index is the better tool.

## Before you shard

One modern server goes a long way. The lab laptop reached 34,000 small write transactions per second and 230,000 reads. Before you shard, in this order: fix the queries, use a larger machine, move reads to replicas and caches, move whole *groups of tables* to their own database, and move large files and logs somewhere else.

Shard when the **writes** or the **size** no longer fit on one server and you cannot change that. It is the only one of these steps that you will probably never undo.

## The shard key decides everything

The **shard key** determines on which server a row is stored. A good one has three properties:

1. **It is in nearly every query.** Then each query goes to one shard.
2. **It keeps together what belongs together.** A transaction that stays on one shard is an ordinary PostgreSQL transaction.
3. **It spreads the load evenly.** It needs many different values, and none of them may be too large.

For software that serves companies, the tenant ID is usually right: nearly all queries have it, and customers do not share data. The creation date is usually wrong, since all new rows go to the same shard.

The third property is harder than it looks, because customers differ in size. If the second-largest is half as big as the largest, the third a third as big, and so on, then in the lab, with 10,000 tenants on 8 shards:

```text
largest tenant: 10.2% of all data; fullest shard: 1.68x the average
```

A perfect hash function cannot fix that. One tenant already fills most of a shard. So plan early for moving a single large tenant to a shard of its own.

## Adding a shard

The lab counts how many of a million keys move when an 8-shard system gets a ninth. Ideally it is one ninth, since that is what the new shard should hold:

| Scheme | Keys that move | Fullest shard / average |
|---|---:|---:|
| `hash mod N` | **88.9%** | 1.01 |
| 1,024 fixed slots | 11.1% | 1.00 |
| Consistent hashing, 1 point per shard | 12.1% | 4.47 |
| Consistent hashing, 200 points per shard | 12.2% | 1.09 |

With `hash mod N`, almost everything moves, because changing `N` changes nearly every remainder. During the move, the system has to do its normal work as well.

The simplest good solution is a **fixed number of slots**. Hash the key to one of 1,024 slots, and keep a small table that says which shard owns each slot. A key never changes its slot. Adding a shard means giving it some slots, and you can move them one at a time. **[Implementation detail]** Redis Cluster does this with [16,384 slots](https://redis.io/docs/latest/operate/oss_and_stack/reference/cluster-spec/), and Citus with a fixed number of hash ranges per table, [32 by default](https://docs.citusdata.com/en/stable/develop/api_guc.html).

*Consistent hashing* places shards and keys on a ring, and each key belongs to the next shard. It works without a table, but it needs many points per shard to be even. Dynamo and Cassandra use it.

You can prepare for this without having more than one server. Create 64 logical shards as schemas on *one* machine. When it is full, move half of them to a second. The application only has to know the mapping.

### Moving a slot without stopping

1. Start copying the slot to the new shard, and keep sending it changes ([logical replication](./09-replication-and-failover.md)).
2. Wait until the copy has caught up.
3. Block writes to this slot for a moment, let the last changes through, and compare both sides.
4. Change the owner in the table, and make sure that every client uses the new version. One that still has the old one writes to the wrong place.
5. Delete the old copy later.

Step 4 is where it goes wrong. It is the split brain of [Chapter 9](./09-replication-and-failover.md) on a smaller scale.

## Queries that cross shards

If the shard key is missing, every shard has to be asked. This is **scatter-gather**, and the slowest shard determines the answer time. Assume that each one takes 5 ms, and 100 ms for 1% of requests:

| Shards asked | Queries that take 100 ms |
|---:|---:|
| 1 | 1.0% |
| 8 | 7.8% |
| 64 | **47.2%** |

What used to be a rare outlier becomes the normal case. The arithmetic is 1 − 0.99ⁿ, and [Module 10](../10-scalability/05-partitioning-and-sharding.md) returns to it. More shards make these queries worse and not better.

Transactions over several shards are harder still. *Two-phase commit* (2PC) asks each shard to prepare, and then tells all of them to commit. If the coordinator fails in between, the shards are left with open transactions that hold locks and [block `VACUUM`](./05-mvcc.md). Most systems avoid it. They choose the shard key so that such transactions are rare, and split the rest into steps that can each be undone.

## Letting a system do it

| System | What it is | What to know |
|---|---|---|
| Citus | An extension that distributes PostgreSQL tables | Best if everything has the tenant as its key. Other queries go to all shards |
| Vitess | A sharding layer in front of MySQL | Moves shards while running. Restricts some SQL |
| Spanner, CockroachDB, YugabyteDB | Distributed SQL databases | Divide data into ranges by themselves, with transactions across them. Each commit pays network round trips for agreement ([Module 13](../13-consensus-and-coordination/08-distributed-transactions.md)) |

They take over the mechanics: routing, moving, balancing. **They do not take over the choice of the key.** A distributed database with a poor key does a scatter-gather for every query, as you would have done yourself.

## What breaks this design?

- **A tenant grows.** The key that was right with 1,000 equal customers is wrong when one of them makes up 40%.
- **A new requirement crosses shards.** "Search over all customers" was never planned. Send a copy of the data to a search or analytics system for that.
- **Operating it.** Every schema change, backup, failover and version upgrade now happens N times, and sometimes fails on only one of them.
- **Unique values.** An e-mail address that must be unique worldwide needs its own table with the address as its key.

## Experiment

```bash
cd projects/labs/08-databases
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/12-partitions.sql   # about a minute
cd .. && go run ./08-databases/shardlab                                               # no database needed
```

PostgreSQL 18.7 in Docker, Ryzen 7 5800U, WDC SN530. `shardlab` only calculates, so your numbers will be identical.

## Exercises

1. **Estimation.** A table receives 50 GB per month, and data is kept for 24 months. Compare monthly, weekly and daily partitions: how many there are, how large they are, and what happens to a query without the date.
2. **Design.** Choose shard keys for a chat application (users, channels, messages, unread counters). Name one query that your choice makes expensive, and how you would serve it.
3. **Implementation.** Extend `shardlab` so that a tenant with more than 5% of the data is split over four shards. What does this do to the balance, and what to queries for this tenant?
4. **Production.** During the move of a slot, two of 200 application servers use the old mapping for 90 seconds longer. Describe the damage, how to notice it, and a protocol that prevents it.

## Common misconceptions

- **"Partitions make queries faster."** They make queries *with the partition key* faster, and mainly those that scan. A lookup through an index hardly changes.
- **"Sharding is the next step after replicas."** Several cheaper steps come first, and many systems never need it.
- **"A good hash function distributes the load evenly."** It distributes *keys* evenly. The load per key is up to your customers.
- **"We can choose the shard key later."** You can, by moving everything once.

## Interview perspective

"Your table has a billion rows. What do you do?" A weak answer is "shard it". A strong answer asks what is slow: reads by which key, writes, or maintenance? A billion rows with a good index is a normal table. If sharding is right, be ready to name the key, the queries that suffer from it, and how you add a shard. "Hash mod N" is the answer that interviewers wait for in order to ask the next question.

## Solution to the prediction

**About 140 times faster**: 20 ms against 2.4 s for the deletion plus 0.4 s for the cleanup.

**88.9% of the keys move**, eight out of nine. Ideally it is one out of nine.

## Summary

Partitioning divides a table within one server. It is excellent for removing old data and for queries that contain the partition key, and it adds planning time for the others. Sharding divides data across servers. It adds write capacity and takes away joins, transactions and unique constraints between shards. Choose a key that is in every query and keeps transactions together. Map it through a fixed number of slots, and expect some tenants to outgrow their shard.

## Further reading

- [Table Partitioning](https://www.postgresql.org/docs/18/ddl-partitioning.html) — PostgreSQL 18 (type: documentation). Read section 5.12.6 on best practices before you decide on the number.
- [Sharding Postgres at Notion](https://www.notion.com/blog/sharding-postgres-at-notion) — Notion (type: article). The choice of 480 logical shards, and what they would have done earlier.
- [Dynamo: Amazon's Highly Available Key-value Store](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) — DeCandia et al., SOSP 2007 (type: paper). Section 6.2 compares three ways to divide the ring, and the one with fixed partitions wins.
