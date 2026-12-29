---
title: "NoSQL moves the join from the query to the write"
sidebar_label: NoSQL access patterns
description: "Key-value, document, wide-column and graph stores through their access patterns: partition keys, single-table design, quorums, last-write-wins and tombstones shown on Cassandra, and PostgreSQL versus DynamoDB."
---

# NoSQL moves the join from the query to the write

A team builds a job queue on Cassandra, because Cassandra "scales writes". Workers read the first job, process it, and delete it. In the tests, reading the first job takes 5 ms. After some weeks of operation it takes 125 ms, although the queue is nearly empty. Some days later the query stops working altogether:

```text
ReadFailure: Operation failed - received 0 responses and 1 failures: READ_TOO_MANY_TOMBSTONES
```

The database is not broken, and it is not overloaded. The team used a good tool for the one access pattern that it handles worst. In a relational database, a poor fit costs you a slow query and a new index. Here it can cost you the design.

:::tip[Predict first]
A Cassandra table contains one row. Why could reading it require a scan of 120,000 entries? Second: two clients write to the same key, one after the other, with no error. A minute later the *first* value is still there. How is that possible?
:::

## What you give up, and for what

A relational database lets you store data first and ask questions later. Joins, secondary indexes and the planner make nearly any question *possible*. That flexibility needs all data within reach of one server, or [a lot of coordination](./12-partitioning-and-sharding.md).

Most NoSQL systems turn this around. They distribute the data over many machines from the start, and they only allow questions that one machine can answer. So you must know your questions *before* you design the tables:

| Family | Unit | Answers well | Examples |
|---|---|---|---|
| **Key-value** | A value for a key | "Give me the value for this key" | Redis, DynamoDB |
| **Wide-column** | Sorted rows within a partition | "Give me this partition's rows, from here to there" | Cassandra, ScyllaDB, DynamoDB with a sort key |
| **Document** | A nested document | "Give me this whole object", or find it by one of its fields | MongoDB, Firestore |
| **Graph** | Nodes and edges | "Who is connected to whom, over several steps?" | Neo4j, Neptune |

The access-pattern list from [Chapter 11](./11-schema-design.md) is a good habit with PostgreSQL. Here it *is* the design.

## The partition key is a contract

In a wide-column store, each table has a **partition key**, which decides on which machines a row is stored, and a **clustering key**, which sorts the rows inside a partition:

```sql
CREATE TABLE messages (
  channel text, day date, at timeuuid, author text, body text,
  PRIMARY KEY ((channel, day), at)      -- (partition key), clustering key
) WITH CLUSTERING ORDER BY (at DESC);
```

"The latest messages in channel `go` today" goes to one partition and reads from its beginning. That is about as fast as a database can be, whatever the size of the table. Now two other questions, on a real Cassandra 5.0:

```text
SELECT ... WHERE author = 'ada';
InvalidRequest: Cannot execute this query as it might involve data filtering
and thus may have unpredictable performance.

SELECT ... WHERE channel = 'go';
InvalidRequest: (the same)
```

The first has no partition key. The second has only *half* of it, and the database cannot compute the location from half a key. PostgreSQL would have run both, slowly. Cassandra refuses, because on a hundred machines this would mean asking all of them. You can force it with `ALLOW FILTERING`. In application code, take those words as a warning that the table does not fit the question.

The solution is **one table for each question**. To find messages by author, you write each message a second time, into `messages_by_author`. That is the title of this chapter: the work of a join has not disappeared. You do it when writing, once for each question. The copies are yours to keep consistent. If the second write fails, they differ until something repairs them.

### Partitions must stay small

Why is `day` part of the key? Without it, a busy channel would collect all its messages for years in one partition, on one set of machines. **[Common practice]** Keep a partition below about 100 MB. So you divide by time, which is called *bucketing*. The price is that "the last 50 messages" may need yesterday's partition as well.

## Everything in one table

DynamoDB has the same model, with a partition key (`PK`) and a sort key (`SK`). A common technique puts different kinds of items into one table, so that one query returns all that a page needs:

| PK | SK | Attributes |
|---|---|---|
| `CUSTOMER#42` | `PROFILE` | name, email |
| `CUSTOMER#42` | `ORDER#2026-03-01#981` | total, status |
| `CUSTOMER#42` | `ORDER#2026-03-07#1022` | total, status |
| `ORDER#981` | `ITEM#1` | product, quantity |

`PK = CUSTOMER#42 AND SK begins_with ORDER#2026-03` returns the customer's orders in March, already sorted. It is a join that was computed in advance. For other questions, a *global secondary index* (GSI) keeps a copy of the table with another key.

The [documented limits](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/Constraints.html) shape every design:

| Limit | Value | Consequence |
|---|---|---|
| Item size | 400 KB | No unbounded lists inside an item |
| One partition | 1,000 writes and 3,000 reads per second (units) | A single popular key has a ceiling, however much you pay |
| Transaction | 100 items, 4 MB | No large transactions |
| Global secondary index | Updated later, usually within a fraction of a second | You may not find through an index what you have just written |

The second one catches many teams. "Scales without limit" applies to the *table*. A counter that every request updates is one key, and its limit is about 1,000 writes per second. In PostgreSQL the same counter is a [hot row](./07-locking.md). **Neither world solves contention for you.**

## Copies without a leader

PostgreSQL has one primary that puts all writes in order. Dynamo, Cassandra and their relatives let *every* replica of a key accept writes. Each key is stored on N machines, usually three. For each request, you decide how many must answer:

```mermaid
flowchart LR
    C1[Write, W = 2] --> A[(Replica A: new)]
    C1 --> B[(Replica B: new)]
    C1 -.->|unreachable| D[(Replica C: old)]
    C2[Read, R = 2] --> B
    C2 --> D
    C2 --> X[Two answers: the newer timestamp wins]
```

If **W + R > N**, each read asks at least one replica that has the latest successful write. With three copies, two and two are common, and one machine may fail without anybody noticing. With W = R = 1, requests are faster and survive more failures, and you may read old data.

That rule is weaker than it sounds. It says nothing about two writes at the same time, and nothing about a write that reached one replica and then failed: it was reported as an error, and it may still show up later. [Module 12](../12-replication-and-consistency/07-quorums.md) continues from here.

### The largest timestamp wins

Without a leader, who decides which of two writes is the later one? Cassandra attaches a timestamp to each, and the largest [wins](https://cassandra.apache.org/doc/5.0/cassandra/architecture/dynamo.html). In the lab, the first write comes from a server whose clock is one hour fast. The second one is a correction, written afterwards:

```sql
INSERT INTO profile (id, name) VALUES (1, 'from a server whose clock is 1 hour fast') USING TIMESTAMP ...;
UPDATE profile SET name = 'the correction, written later' WHERE id = 1;
SELECT name FROM profile WHERE id = 1;

 name
------------------------------------------
 from a server whose clock is 1 hour fast
```

The correction was accepted and confirmed, and it had no effect. For an hour, no update from a server with a correct clock will change this row. No error is reported anywhere.

Even with perfect clocks, two people who edit the same field at the same time lose one of the edits. It is the [lost update](./06-isolation-levels.md), and here it is the documented behavior. If that is not acceptable, use a **conditional write**: `ConditionExpression` in DynamoDB, or `IF` in Cassandra, which runs an agreement protocol and takes several round trips. These are the compare-and-swap of this world, and they belong in every place where you would have used a constraint or a lock.

## Deleting means writing

If a replica is offline during a delete, it still has the row when it returns. It would then hand it out again as if it were new. So a delete is stored as a marker, a **tombstone**, that says "gone since 14:05". Tombstones have to stay until all replicas are sure to have them. **[Implementation detail — Cassandra 5.0]** [The default is ten days](https://cassandra.apache.org/doc/5.0/cassandra/managing/operating/compaction/tombstones.html). You know tombstones from [LSM-trees](../07-storage-engines/06-lsm-trees.md). Here a second reason is added to keep them.

This is what the queue ran into. The lab writes 120,000 jobs into one partition and deletes them from the front. Then it reads the first remaining job:

| Deleted | What the read had to go through | Time |
|---:|---|---:|
| 0 | 1 live row, 0 tombstones | 5 ms |
| 60,000 | 1 live row, 60,000 tombstones | 125 ms |
| 119,999 | More than 100,000 tombstones | **Error** |

The query asks for one row. The first live one comes after all the deleted ones, and each marker has to be read. At 100,000, Cassandra stops the query to protect itself. **A queue is the worst case**, because it always reads where the last deletions were. The same shape in PostgreSQL creates [dead rows](./05-mvcc.md), but `VACUUM` removes those within minutes and not after ten days.

If data expires by time, make time part of the partition key. Then whole partitions become old together, and nobody reads them again.

## Documents and graphs

**Documents** fit when an object is loaded and saved as a whole, such as a product with its options, or a form. The main decision is *embed or refer*. Embed what belongs to the parent, is read with it, and has a limit: the lines of an order. Refer to what is shared or grows without limit: the comments on a popular post. An update of one document is atomic. MongoDB also has transactions over several documents, but if you need them constantly, your data is relational.

Compare honestly with [JSONB](./11-schema-design.md). For moderate amounts, PostgreSQL stores documents, indexes them, and joins them to the rest. A document database gains the advantage when you need its built-in sharding.

**Graphs** fit when the question follows connections to a depth that you do not know in advance: fraud rings, permissions through groups in groups, recommendations. For two or three fixed steps, a join is fine. PostgreSQL also has recursive queries (`WITH RECURSIVE`). A graph database pays off when such traversals are the *main* load. It is rarely a good primary store for everything else.

## PostgreSQL or DynamoDB?

Decide by constraints, not by taste:

| Question | Points to PostgreSQL | Points to DynamoDB |
|---|---|---|
| Do you know all access patterns, and are they stable? | No, or they change | Yes |
| Do rules span several entities? | Yes: constraints, transactions | Rarely, or up to 100 items |
| How much is written? | Fits on one server: up to tens of thousands of transactions per second | More than that, or extreme peaks |
| Does somebody need reports and ad-hoc questions? | Yes | No, or they run on a copy elsewhere |
| Who operates it? | Someone who can tune, upgrade and fail over | Nobody has to |
| How does the cost behave? | By the size of the server | By request. Cheap when idle, and it grows with traffic |
| May you depend on one cloud provider? | Not necessary | Required |

**[Common practice]** For a new product, start with PostgreSQL. You do not know your access patterns yet, and one server is enough for longer than most people think. Move *single* parts to something else when you can name the constraint. "It must scale" is not a constraint. "200,000 writes per second of sensor data, always read by device and time" is one, and it describes a wide-column store.

Moving in the other direction, because the questions changed, is much harder than adding an index.

## What breaks this design?

- **A new question.** "Which customers bought the product that we are recalling?" No table has this as its key. The answer is a scan of everything, or a new copy that has to be filled first. Plan early for an export into an analytics system.
- **A key becomes popular.** One customer, one channel, one day. Split hot keys, for example `CHANNEL#go#0` to `#9`, and read all parts.
- **Copies drift apart.** Every additional table is another write that can fail. Drive them from one stream of changes instead of from application code ([Module 14](../14-messaging/10-outbox-and-cdc.md)).
- **Schema changes.** Old documents stay as they are. Your code has to read *all* versions that were ever written, or you migrate them step by step.

## Experiment

```bash
cd projects/labs/08-databases
docker compose --profile nosql up -d --wait cassandra    # downloads 360 MB, uses about 2 GB of memory
./cassandra.sh                                           # about 80 seconds
docker compose --profile nosql stop cassandra
```

Cassandra 5.0 with one node in Docker, Ryzen 7 5800U. One node is enough to show the data model, timestamps and tombstones. It shows nothing about quorums or failures. The times are single traced reads: a second run took 6 ms and 82 ms instead of 5 ms and 125 ms. The tombstone counts and the final error were the same.

## Exercises

1. **Design.** Model a parcel service for DynamoDB: status by parcel number, all parcels of a customer, and all parcels that a driver delivers today. Give the keys and indexes, and name the question that you cannot answer.
2. **Debugging.** A profile change is "sometimes ignored". There are three replicas, W = 1 and R = 1. Give two different explanations, and an experiment that tells them apart.
3. **Estimation.** A like counter receives 20,000 increments per second at peak. DynamoDB allows 1,000 writes per second for one key. How many parts do you need, what does reading the total cost, and when would you choose something else?
4. **Implementation.** Rebuild the queue table with a time bucket in the partition key, and repeat part 3 of the lab. How do the workers know which bucket to read?

## Common misconceptions

- **"NoSQL means no schema."** The schema is in your keys and in every line that reads the data. It is *harder* to change.
- **"NoSQL is faster."** A lookup by key is fast in both. The difference is what happens when one server is no longer enough, and what you gave up for it.
- **"W + R > N means strongly consistent."** It means that a read meets the latest completed write. It does not order concurrent ones.
- **"Deleting data makes the database smaller and faster."** At first it makes it larger and slower.

## Interview perspective

"SQL or NoSQL for this system?" Weak answers are slogans: "NoSQL, because it scales". A strong answer lists the access patterns, checks whether rules cross entities, estimates the write rate, and then chooses. It also says what becomes difficult with that choice. A good test of your own answer: which question would the product manager have to ask to make you regret it?

## Solution to the prediction

**The other 119,999 rows were deleted**, and each deletion left a tombstone. The read has to go through all of them before it finds the live row.

**The first write had a larger timestamp**, because its server's clock was fast. The database compares timestamps and not the order of arrival. The second write was accepted and hidden at the same time.

## Summary

NoSQL stores answer questions that one partition can answer, so the questions define the keys, and every further question costs another copy. Replicas without a leader accept writes during failures, and they resolve conflicts by timestamp, which can lose updates without an error. Deletes are writes that stay around. Start with PostgreSQL, and leave it for a named constraint.

## Further reading

- [Dynamo: Amazon's Highly Available Key-value Store](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) — DeCandia et al., SOSP 2007 (type: paper). The origin of this family. Read it before Module 12.
- [Cassandra: Dynamo](https://cassandra.apache.org/doc/5.0/cassandra/architecture/dynamo.html) — Apache Cassandra 5.0 (type: documentation). What was adopted from the paper, and what was simplified.
- [Partition key design](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/bp-partition-key-design.html) — AWS (type: documentation). Limits for one key, and how to split a hot one.
- [Amazon DynamoDB: A Scalable, Predictably Performant, and Fully Managed NoSQL Database Service](https://www.usenix.org/conference/atc22/presentation/elhemali) — Elhemali et al., USENIX ATC 2022 (type: paper). How the managed service differs from the 2007 design, including its use of leaders.
