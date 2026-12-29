---
title: "Three copies, and the data is gone"
sidebar_label: Why replicate
description: "Four different reasons to keep several copies, what each of them really buys, and a calculation that promises one loss in 38 billion years. Then the reasons why the promise is wrong, and why a replica isn't a backup."
---

# Three copies, and the data is gone

On 31 January 2017, GitLab's database has a problem: its replica has fallen behind and has to be set up again. Late in the evening, an engineer deletes the data directory of the replica so that the copy can start fresh. The command runs on the wrong server. After a second or two, they notice it and stop. By then, [about 300 GB of the primary are gone](https://about.gitlab.com/blog/postmortem-of-database-outage-of-january-31/). The replica is already empty. The daily backup is empty as well, because it had been failing for some time and nobody had received the error mails. In the end, a snapshot that happened to be six hours old saves most of the data.

There were a primary, a replica, and three kinds of backup. "We have several copies" was true, and it didn't help.

Copies are the answer to several different questions. Before you ask what readers may see, which is the subject of this module, you should know which question you are answering.

:::tip[Predict first]
Three short questions. (1) An application does 30% writes and 70% reads. You go from one database server to ten, each with all the data. By what factor does the throughput grow? (2) Two servers are each available 99% of the time. Every operation needs a majority of them. How available is the pair? (3) A cluster stores each block on three random servers out of 1,000. A power failure destroys 10 of them. How likely is it that at least one block is completely lost?
:::

## Four reasons, four prices

| Reason | What you need for it | What it does *not* give you |
|---|---|---|
| **Availability**: one server fails, and the service continues | a second copy that is *current*, and somebody who switches over | protection from errors that reach all copies |
| **Durability**: a disk fails, and the data survives | several copies that don't fail *together* | speed |
| **Latency**: users read nearby | a copy in their region | fast writes, unless you accept conflicts |
| **Read throughput**: more reads than one server can handle | several copies that answer | more *writes* |

Designs often name one reason and need another. "We have a read replica, so we're highly available" is a sentence about reason four that claims reason one. The replica may be 30 seconds behind, and nobody has ever tried to promote it.

## Reads scale, writes don't

If every server has all the data, then every server has to perform every write. Only the reads are divided. With a share *w* of writes and *n* copies:

> throughput = 1 / (w + (1 − w) / n) times that of one server

| Writes | 2 copies | 3 | 5 | 10 | 100 |
|---|---:|---:|---:|---:|---:|
| 1% | 2.0 | 2.9 | 4.8 | 9.2 | 50.3 |
| 10% | 1.8 | 2.5 | 3.6 | 5.3 | 9.2 |
| 30% | 1.5 | 1.9 | 2.3 | **2.7** | 3.3 |
| 50% | 1.3 | 1.5 | 1.7 | 1.8 | 2.0 |

The limit is 1/w. With 30% writes, no number of replicas gives you more than a factor of 3.3. This assumes that a write costs as much as a read. In reality, a replica that applies row changes from a log often has less work than the primary, so the numbers are a little better. The shape stays the same.

If writes are the bottleneck, you need [partitions](../10-scalability/05-partitioning-and-sharding.md) and not copies. The two are independent: each partition then has its own copies.

## Available, if you count correctly

Every server is up 99% of the time, and they fail independently:

| Copies | any one is enough | a majority is needed | all are needed |
|---|---:|---:|---:|
| 1 | 99% | 99% | 99% |
| 2 | 99.99% | **98.01%** | 98.01% |
| 3 | 99.9999% | 99.97% | 97.03% |
| 4 | 99.999999% | 99.94% | 96.06% |
| 5 | 99.99999999% | 99.999% | 95.10% |

So **a second copy can make you less available.** If every write must reach both, or if two servers must agree, each additional server is one more that can stop you. That is why the numbers in this field are always 3 and 5, and why a fourth server is worse than three.

"Any one is enough" looks unbeatable. Its price isn't in the table: if every server may answer alone, they will sometimes give different answers. The whole module is about this price.

## Durable, on paper

Disks fail. Assume 1.5% of them per year **[Approximation]**, and that a lost copy is recreated on another disk within 10 hours. The data is lost only if the second and third disk fail during these hours:

| Copies | Chance per year to lose a given record |
|---|---:|
| 1 | 1.5% |
| 2 | 0.00005% |
| 3 | 0.0000000026% |

The last line corresponds to one loss of this record in 38 billion years. This is how the famous "eleven nines" are calculated. It is a correct calculation with a wrong assumption: **that failures have nothing to do with each other.** (Large stores use [pieces instead of copies](../20-system-design/14-object-storage.md). The assumption stays the same.)

`copieslab` calculates a single counterexample. A cluster of 1,002 servers has 10,000 blocks on each. Then there is a power failure, and 10 of the servers don't come back:

| Where the three copies are | Failures in which something is lost | Blocks lost per failure, on average |
|---|---:|---:|
| on three random servers for each block | **90.9%** | 2.4 |
| servers in fixed groups of three | **0.024%** | 2.4 |

With random placement, there are millions of different trios, and among 10 dead servers there is nearly always one complete trio. With fixed groups there are only 334 trios, so it hardly ever happens. But when it does, a whole group is lost at once, 10,000 blocks. The average is the same. The *risk* is something you choose: often a little, or rarely a lot. Since every loss means a search for the affected customers, most operators choose the second. The idea is known as [copysets](https://www.usenix.org/conference/atc13/technical-sessions/presentation/cidon).

Real causes that hit all copies together:

- **The same rack, the same power supply, the same zone.** Spread the copies over things that fail separately.
- **The same batch of disks**, bought on the same day, with the same number of operating hours.
- **The same software.** A bug in the storage engine writes the same broken page everywhere.
- **You.** `DELETE` without `WHERE`, a wrong migration, a script on the wrong server.

## A replica isn't a backup

The last cause is the most frequent one, and replication doesn't protect against it at all. In [Module 08](../08-databases/09-replication-and-failover.md), a change was visible on the replica after 1.8 ms. So is a deletion. **Replication copies your mistakes at full speed.**

| | Replica | Backup |
|---|---|---|
| Protects against | the failure of a server | errors, attacks, broken software |
| Age | milliseconds, as young as possible | hours, *deliberately* old |
| Who can change it | everybody who can change the primary | nobody, ideally |
| Proved by | a failover drill | a restore drill |

You need both. Between them there is a useful compromise: a **delayed replica** that applies changes one hour later (`recovery_min_apply_delay` in PostgreSQL). It gives you an hour to notice a mistake. The better tool is an archive of the log, with which you can return to any second ([Module 08](../08-databases/08-wal-and-recovery.md)).

## Two numbers for your design

Whoever orders the system should answer two questions, for each kind of failure:

- **RPO**, recovery point objective: how much confirmed data may be lost? "None" is an expensive answer, and the [next chapter](./02-topologies-and-failover.md) shows what it costs.
- **RTO**, recovery time objective: how long may it take until we work again?

| Failure | RPO | RTO | Therefore |
|---|---|---|---|
| A server | 0 | 30 s | synchronous copy in another zone, automatic failover |
| A region | 1 min | 1 h | asynchronous copy in another region, a human decides |
| An error by an administrator | 5 min | 4 h | log archive and a tested restore |

If the table has only one line, somebody has forgotten a kind of failure.

## What breaks this design?

- **The copy that nobody monitors.** GitLab's replica had fallen behind, and the backups had been failing silently. Alert on the *age* of the newest successful backup and on the lag, not on error messages. A mail that never arrives can't alarm anybody.
- **The replica carries load.** If reads go to the replica and it has to take over, it suddenly has to do both. Check whether one server can carry everything ([Module 10](../10-scalability/02-capacity-planning.md)).
- **Repairing endangers the rest.** When a copy is recreated, it is read from the remaining ones, under full load. This is exactly when the next disk fails.
- **Two copies with an automatic failover.** Neither can know which one is cut off ([Module 11](../11-distributed-foundations/08-partitions-and-split-brain.md)).

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/copieslab      # 1 second, no server needed
```

Change the number of dead servers after the power failure to 3 and to 30, and predict the first column for random placement. The expected number of lost blocks grows with the third power. Then calculate the throughput for your own share of writes.

## Exercises

1. **Estimation.** Your database does 8,000 reads and 2,000 writes per second and is at 90% of its limit. How many replicas do you need for three times the load? Is it possible at all?
2. **Analysis.** A colleague proposes a fourth copy "for more safety", with a majority for each write. What becomes better, and what becomes worse?
3. **Design.** Fill in the table with RPO and RTO for a system that you know. For which line has the recovery never been tried?
4. **Production.** Find the age of the last backup of your most important database. Then find out who would be alarmed if it were three days old.

## Common misconceptions

- **"We have three replicas, so we don't need backups."** All three apply the same `DELETE`.
- **"More copies, more availability."** Only if one copy is enough to answer.
- **"Eleven nines mean that we won't lose anything."** They mean that independent disk failures won't be the reason.
- **"Read replicas solve our write problem."** They add work to it.

## Interview perspective

"Why do you replicate here?" is a real question. Answer with the reason, and say what the copy must be able to do for it: a replica for reads may be old, one for failover may not. If you mention numbers such as 99.99%, also mention which failures you assumed to be independent. And if somebody says "backup" and means a replica, ask what happens after a wrong `DELETE`.

## Solution to the prediction

(1) By a factor of **2.7**, and never more than 3.3. (2) A majority of two is two, so **98.01%**, less than a single server. (3) **About 91%.**

## Summary

Copies serve four purposes: availability, durability, latency and read throughput. Each needs a different kind of copy. Writes don't become faster, because every copy has to do all of them. More copies only increase availability if not all of them are needed. The famous durability numbers assume independent failures, and the failures that destroy data in practice are common ones: power, software, people. Against people, only a backup helps, and only one that somebody has restored before.

## Further reading

- [Postmortem of database outage of January 31](https://about.gitlab.com/blog/postmortem-of-database-outage-of-january-31/) — GitLab, 2017 (type: postmortem). Read the section on the backup procedures and count how many of them worked.
- [Copysets: Reducing the Frequency of Data Loss in Cloud Storage](https://www.usenix.org/conference/atc13/technical-sessions/presentation/cidon) — Cidon et al., 2013 (type: paper). Where the copies should be.
