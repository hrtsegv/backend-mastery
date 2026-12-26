---
title: "Refuse, or answer with something old"
sidebar_label: CAP and PACELC
description: "What CAP says word for word and what it doesn't, the proof in five sentences, both choices simulated across three regions with the losses counted, the price of consistency on the days without a partition, and the choice made per operation instead of per database."
---

# Refuse, or answer with something old

"We chose Cassandra because it's AP." – "And what does it do during a partition?" – Silence. – "Well, it's available." – "For whom? With which data? And what happens afterwards?"

The three letters are probably the most quoted and least read theorem of our profession. In this chapter, you read it, build both answers, and count what each of them costs. Then you will never need to say "it's AP" again.

:::tip[Predict first]
Five replicas: two in Frankfurt, two in Virginia, one in Singapore. Users in all three regions read and write 100 records. For one minute, Singapore is cut off. Version 1 asks a majority for each operation. Version 2 answers from its own region and informs the others later. During this minute: what share of the operations in Singapore fails with version 1? What share of *all* confirmed writes is silently lost with version 2? And one question about the 364 days without a partition: how long does a write take in Frankfurt with each version, if Virginia is 90 ms away?
:::

## The theorem, word for word

Gilbert and Lynch proved it in 2002 and [explained it again](https://groups.csail.mit.edu/tds/papers/Gilbert/Brewer2.pdf) ten years later, for a very small object: a register that can be read and written. The three words are defined narrowly:

| Letter | In the theorem | *Not* the same as |
|---|---|---|
| **C**, consistency | **linearizable**: each operation takes effect at one moment between its beginning and its end, so a read returns the last completed write, or a newer one | the C in ACID, which is about rules inside your data |
| **A**, availability | **every** request to a server that hasn't crashed gets an answer eventually | "99.99% uptime" |
| **P**, partition tolerance | the network may lose any number of messages between servers | something that you could give up |

The statement: **no system can guarantee all three.**

The proof fits into five sentences. Two servers can't reach each other. A client writes a new value to the first one. Because of A, it has to confirm. Another client then reads from the second one, which must answer as well, and can only know the old value. So the read isn't linearizable.

That is all. And this is what follows from it:

- **P isn't an option.** The network decides whether there is a partition. "We choose CA" means "we haven't thought about it". The choice only exists *during* a partition, and it is between two evils: **refuse, or answer with something that may be old.**
- **It says nothing about normal days**, nothing about latency, and nothing about crashed servers.
- **Both words are extreme.** Between linearizable and "anything" there is a whole map ([Module 12](../12-replication-and-consistency/04-consistency-models.md)). Between "every server answers" and "nobody answers" is the region in which nearly all systems live: a majority answers, a minority doesn't.

A partition is also not a cable that has been cut. For your program, it is a **timeout**: "I haven't heard from the others for a second. Do I wait, refuse, or answer alone?" In this form, the question comes several times a day, whether or not a network engineer would speak of a partition.

## Both answers, simulated

`caplab` builds the example from the prediction. The round trips are assumptions of a realistic size: 90 ms between Frankfurt and Virginia, 160 ms from Frankfurt to Singapore, 220 ms from Virginia to Singapore.

**Version 1: ask a majority** (3 of 5). Each operation needs two rounds: find the newest version, then write.

| Users in | p50 on a normal day | Failed during the partition | Old values during the partition |
|---|---:|---:|---:|
| Frankfurt | 180 ms | 0% | 0% |
| Virginia | 180 ms | 0% | 0% |
| Singapore | 320 ms | **99.5%** | – |

**Version 2: answer from your own region**, and tell the others later. The last write wins.

| Users in | p50 on a normal day | Failed during the partition | Old values during the partition |
|---|---:|---:|---:|
| Frankfurt | 1 ms | 0% | **30.2%** |
| Virginia | 1 ms | 0% | **28.7%** |
| Singapore | 1 ms | 0% | **63.6%** |

Look at version 1 first. "Not available" sounds like a complete outage. In reality, Frankfurt and Virginia don't notice anything. Only the smaller side is affected.

Then version 2. Nobody sees an error. But in Singapore, two of three reads return a value that somebody in the world has already replaced. In Frankfurt, it is nearly one of three, although Frankfurt is "on the right side". There is no right side here.

And after the minute, the regions reconnect. **44.6% of all writes that were confirmed during the partition are lost**, because someone who had never seen them replaced them. You can check the number by hand. Each region writes a third. For each record, either the last write came from Singapore (probability 1/3), and the two thirds of the others are lost, or it came from the others (2/3), and Singapore's third is lost:

> 1/3 × 2/3 + 2/3 × 1/3 = 4/9 = **44%**

Without a partition, it is 1.9%, because there is always a small window. Note this as well: with the *majority*, 2.0% are lost on a normal day. Two users read the same version and replace it one after the other. A linearizable register doesn't prevent a [lost update](../08-databases/06-isolation-levels.md). For that, you need a condition ("only if it is still version 7"), and a condition needs *agreement* ([Module 13](../13-consensus-and-coordination/01-the-consensus-problem.md)). "Strongly consistent" is not the same as "safe".

## The other 364 days

Look at the first column of both tables again: 180 ms against 1 ms. This difference has nothing to do with a partition. You pay it with **every request, every day**.

That is why Daniel Abadi proposed a longer name in 2012, [**PACELC**](https://www.cs.umd.edu/~abadi/papers/abadi-pacelc.pdf): if there is a **P**artition, choose between **A** and **C**. **E**lse, choose between **L**atency and **C**onsistency.

| | During a partition | Otherwise | His examples (default settings of that time) |
|---|---|---|---|
| **PA/EL** | answers | fast | Dynamo, Cassandra, Riak |
| **PC/EC** | refuses | consistent | VoltDB, BigTable, HBase |
| **PA/EC** | answers | consistent | MongoDB |
| **PC/EL** | refuses | fast | PNUTS |

The second half is the more important one for you. Partitions between regions are rare. The speed of light is there every day. 90 ms can't be optimized away. You can only avoid the trip, or make it once instead of twice. Systems with a leader do the latter: if the leader is in Frankfurt, a write there needs *one* round trip to Virginia, 90 ms, and a read by the leader needs none, under certain conditions.

Within one region, the calculation is different. Between two zones, a round trip takes about a millisecond, so consistency costs one or two milliseconds. **[Common practice]** That is why nearly everybody should choose consistency inside a region, and only has to think hard between regions.

## Not the database chooses, but the operation

The letters are usually attached to products. That is already wrong in the next line of the configuration:

| System | Consistent | Fast | Who decides |
|---|---|---|---|
| **etcd** | reads and writes by default | `serializable` reads: from the nearest member, [possibly old](https://etcd.io/docs/v3.6/learning/api_guarantees/) | each request |
| **DynamoDB**, one region | `ConsistentRead: true` | [default](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/HowItWorks.ReadConsistency.html): may be old | each read, not for global indexes |
| **Cassandra** | `QUORUM` for reads and writes comes close, but isn't linearizable; `SERIAL` with a condition is | `ONE`, `LOCAL_QUORUM` between regions | each request |
| **PostgreSQL** | read from the primary | read from a [replica](../08-databases/09-replication-and-failover.md) | your connection string |
| **Spanner** | reads and writes by default | reads with an allowed age | each read |

Even PostgreSQL makes the choice, although nobody calls it a distributed database. With `synchronous_commit = on` and one synchronous replica, a commit waits if the replica can't be reached: the C is chosen. Without it, the commit is confirmed, and is lost in a failover: the A.

So don't ask "are we CP or AP?". Go through your operations:

| Operation | If the others can't be reached | Reason |
|---|---|---|
| Withdraw money | refuse | a wrong yes costs money |
| Reserve a unique user name | refuse | a duplicate can hardly be repaired |
| Show a product page | answer, up to an hour old | an old price is corrected at checkout |
| Add to the shopping cart | accept, merge later | a refused customer is gone |
| Count page views | accept, add later | addition works in any order |
| Read a feature flag | answer with the last known value | no answer would be worse |
| Withdraw money at an ATM without a connection | **accept, up to a limit** | the bank has calculated it: the risk is limited, the customer is happy |

The last line shows how adults deal with this theorem. The bank doesn't ask which letter is right, but how expensive an error can become, and it sets a limit for it. Then it settles the difference afterwards. Most business processes have always worked like this, long before there were databases.

## How to describe a system

Replace the letters with four sentences. They fit into any design document:

1. *On a normal day*, a read returns ... (the last write, a value that is at most 5 seconds old, your own writes at least).
2. *If a zone or a region can't be reached*, the smaller side ... (refuses writes, still reads and shows the age), and the larger one ... (continues after 2 seconds).
3. *Afterwards*, ... (there is nothing to do, conflicts are merged like this, these writes are lost and logged).
4. *It costs* ... (one round trip of 90 ms per write).

If you can't fill in the third sentence, you have found the part of the design that will cost you a night.

## What breaks this design?

- **The system isn't even one of the two.** A database that refuses writes in the minority *and* serves old reads there gives you neither letter. That is legitimate, and very common. You should only know it.
- **The chain.** Your service is consistent, and its cache isn't. The user sees the weakest link ([Module 09](../09-caching/04-invalidation.md)).
- **The coordination in the background.** The data is replicated in three regions, and the login, the DNS or the configuration comes from only one. During the partition, that one decides.
- **"Eventually" without a number.** After how long are the replicas equal? If nobody measures it, the answer is "we hope soon". Measure the age and set a goal for it.
- **Availability on paper.** Singapore could answer alone, but can it carry its load without the cache in Frankfurt?

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/caplab      # 1 second, no server needed
```

Move one replica from Virginia to Singapore (`replicas`). Calculate the new latencies first: which region benefits, and who can still work if Singapore is cut off? Then let Singapore have only 5% of the writes, and predict the share of lost writes with the formula from above.

## Exercises

1. **Theory.** A vendor writes: "Our database is CA: consistent and highly available, because we use redundant network hardware." Formulate a polite answer with one question that shows the problem.
2. **Estimation.** Three regions with round trips of 70, 120 and 180 ms, a leader in the first one, a majority of 2 of 3. How long does a write take for a user in each region? How long does it take if a leader in the third region is chosen after a failure?
3. **Design.** A chain has 200 shops with cash registers that must be able to sell during a network failure. Go through these operations: sale for cash, by card, with a voucher, return of goods, change of a price. Refuse, accept, or accept up to a limit?
4. **Production.** Write the four sentences for your most important database. Which one do you not know?

## Common misconceptions

- **"Choose two of three."** You can't choose P. During a partition, choose one of two.
- **"NoSQL is AP, SQL is CP."** PostgreSQL with replicas and Cassandra with quorum both do both.
- **"CAP is why our system is slow."** It says nothing about that. The E in PACELC does.
- **"Eventually consistent means that it will be right in the end."** It means that all replicas will be *equal*. 44.6% of the writes were lost, and all replicas agreed on that.

## Interview perspective

If you drop the word CAP, you will be asked what it says. Give the narrow definition of A (every server that is alive answers), say that P isn't chosen, and go on to latency immediately: "In normal operation, this decision costs me a round trip of 90 ms per write." Then decide per operation, with the ATM as an example. Someone who says "we take an AP database" has answered a question that nobody asked.

## Solution to the prediction

With version 1, **99.5%** of the operations in Singapore fail. With version 2, none fails, and **44.6%** of all writes that were confirmed in that minute are lost, in all regions together.

On a normal day, a write in Frankfurt takes **180 ms** with the majority, two round trips to Virginia, and **1 ms** locally.

## Summary

CAP says: if servers can't reach each other, not every one of them can answer *and* always return the newest value. So it is a choice between refusing and old answers, only during a partition, and per operation. Afterwards, the second choice leaves conflicts, and "last write wins" turned nearly half of the writes into waste. On all other days, the same decision costs round trips. Describe your system with four sentences instead of three letters: normal day, partition, afterwards, cost.

## Further reading

- [Perspectives on the CAP Theorem](https://groups.csail.mit.edu/tds/papers/Gilbert/Brewer2.pdf) — Gilbert, Lynch, 2012 (type: paper). The authors of the proof explain it ten years later, on ten readable pages.
- [Consistency Tradeoffs in Modern Distributed Database System Design](https://www.cs.umd.edu/~abadi/papers/abadi-pacelc.pdf) — Daniel Abadi, 2012 (type: paper). PACELC.
- [Please stop calling databases CP or AP](https://martin.kleppmann.com/2015/05/11/please-stop-calling-databases-cp-or-ap.html) — Martin Kleppmann, 2015 (type: article). Many systems are neither, shown with examples.
- [CAP Twelve Years Later](https://www.infoq.com/articles/cap-twelve-years-later-how-the-rules-have-changed/) — Eric Brewer, 2012 (type: article). By the author of the conjecture, including the ATM.
