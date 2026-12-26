---
title: "94 milliseconds, every time"
sidebar_label: Geo-replication
description: "Several regions, calculated with published round trips: a majority over three continents doubles the time of each write, two additional regions in the neighborhood cost almost nothing, and the largest gain comes from giving every customer a home. With the bill for a failed region."
---

# 94 milliseconds, every time

A company has customers in Europe, America and Asia, and one database in Frankfurt. The Americans complain that everything is slow. The solution sounds modern: a distributed database with one copy on each continent, "close to every user". After the migration, a write takes 181 ms on average. Before, it was 88.

No configuration was wrong. The team had brought the *copies* closer to the users, and the *agreement* further apart.

:::tip[Predict first]
Users: 40% in Europe, 30% in the east of the USA, the rest in Asia, South America and Australia. The leader is in Frankfurt. Compare the average time of a write: (a) three zones in Frankfurt, (b) a majority of Frankfurt, Paris and Sweden, (c) a majority of Frankfurt, Virginia and Singapore. How much more expensive is it to survive the failure of a whole region? And what changes if you add Virginia to (b) instead of Sweden?
:::

## Physics first

Light travels about 200,000 km per second in glass. From Frankfurt to Virginia it is about 6,500 km, so at least **65 ms** there and back. Microsoft publishes the [measured medians](https://learn.microsoft.com/en-us/azure/networking/azure-network-latency) between its regions. As of July 2026:

| Round trip in ms | Frankfurt | Paris | Virginia | Singapore | São Paulo | Sydney |
|---|---:|---:|---:|---:|---:|---:|
| Frankfurt | – | 12 | 94 | 166 | 197 | 266 |
| Virginia | 94 | 88 | – | 224 | 117 | 201 |
| Singapore | 167 | 162 | 224 | – | 330 | 95 |

94 instead of 65: cables make detours. The rest is fixed. In ten years, this table will look nearly the same, whatever you buy.

So the first question isn't which database, but **how many times you cross the ocean per request.** A page that makes eight queries one after the other to a database 94 ms away needs 752 ms. The same page with one request to a service *next to* the database needs 94. Before you copy data, move the computation: one call to an API in the region of the data, and no conversation with the database across an ocean. It is the cheapest improvement in this chapter.

## Seven designs, one table

`geolab` calculates with these round trips. 40% of the users are in Frankfurt, 30% in Virginia, 15% in Singapore, 10% in São Paulo and 5% in Sydney. All times in milliseconds:

| Design | Read, average | Read, worst region | Write, average | Write, worst region |
|---|---:|---:|---:|---:|
| 1. One region, Frankfurt, three zones | 87 | 267 | 88 | 268 |
| 2. The same, with a local replica for reads | **1** | 1 | 88 | 268 |
| 3. Majority of Frankfurt, Paris, Sweden | 87 | 267 | **99** | 279 |
| 4. Majority of Frankfurt, Virginia, Singapore | 87 | 267 | **181** | 361 |
| 5. Every customer has a home region, three zones | **1** | 1 | **2** | 2 |
| 6. The same, and a copy in the next region before the commit | 1 | 1 | 35 | 118 |
| 7. Every region accepts everything, merged later | 1 | 1 | 1 | 1 |

Go through it line by line.

**Design 2** is the unspectacular winner for many products. Reads are the majority, and they become local. The price is known: replicas are behind, so you need the [position](./03-lag-and-session-guarantees.md) for your own writes.

**Design 3 against 4** is the most important comparison. Both survive the failure of a whole region without any loss. One costs 11 ms more than a single region, and the other 93. A majority of three needs *one* answer from outside, so only the **distance to the nearest** other region counts.

**Design 5** beats everything, and it isn't a database feature but a decision about the data.

**Design 7** has the best numbers, and you know the price from [Chapter 8](./08-conflict-resolution.md).

## Which regions should vote?

There are 120 ways to choose three out of these ten regions. With the best leader for each:

| | Average write | Regions |
|---|---:|---|
| the best of all | 99 ms | **Frankfurt**, Paris, Sweden |
| the best on at least two continents | **99 ms** | **Frankfurt**, Paris, Virginia |
| the best on three continents | 170 ms | **Paris**, Virginia (a second region there), Singapore |
| the worst of all | 306 ms | **Sweden**, São Paulo, Sydney |

(The leader is in bold. Several sets share the same time, because the farthest member doesn't influence it. The table shows one of them.)

The second line contains a free lunch, nearly. Paris answers after 12 ms and completes the majority. Virginia is always a little behind, but it has a copy on another continent, without anybody waiting for it. Only when Paris fails does each commit have to wait for Virginia: 94 ms instead of 12. So the third region determines what a *bad* day costs.

You find the same pattern in products. DynamoDB, for example, offers strong consistency over regions only with [exactly three](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/V2globaltables_HowItWorks.html): three copies, or two copies and a **witness** that only votes. The witness is the tiny third place from [Module 11](../11-distributed-foundations/08-partitions-and-split-brain.md).

## Everybody has a home

Most data belongs to *somebody*: a customer, a company, a restaurant. And most of the time, this somebody is in one place. So give each customer a region that is responsible for their data. There, everything is strict and fast. Everywhere else, there are only copies.

It is [partitioning](../10-scalability/05-partitioning-and-sharding.md) with geography as the key, and it brings its own questions:

| Question | Usual answer |
|---|---|
| How does a request find the home? | a small directory `customer → region`, read everywhere, hardly ever changed. Or the region is part of the ID: `eu-81723` |
| The customer travels | reads are local and a little old, writes go home. 224 ms for a tourist are acceptable |
| The customer moves | a rare, planned process: stop writes for this customer for a moment, copy the rest, change the directory, continue |
| A transfer between two homes | no single transaction. Two steps with an ID: debit here, credit there ([Module 13](../13-consensus-and-coordination/09-sagas.md)) |
| Something must exist once *worldwide*, such as an e-mail address | one place decides about it. It is only asked at registration, and 200 ms are fine there |

The third to fifth lines are the actual price. If 5% of your operations concern two homes, those are the slow and complicated ones, and the remaining 95% are fast. If it is 50%, as in a social network in which everybody writes to everybody, this model doesn't fit.

A further advantage has nothing to do with latency. "The data of European customers stays in Europe" is a sentence that a contract or a law may require. With homes, it is a configuration. With a copy everywhere, it is a problem.

## Everybody may do everything

How often do two regions really change the same record at the same time? "At the same time" means: before the other one's change has arrived. With 47 ms one way between Frankfurt and Virginia:

| Record | Share of changes with a conflict |
|---|---:|
| a profile, changed once a day | 0.0001% |
| a shared document, every 2 seconds | 4.6% |
| the stock of a popular product, 20 per second | **84.7%** |

So the average over your data is meaningless. The conflicts are concentrated in exactly the records that are worth the most: popular products, large customers, shared documents. And this is the good day. If the connection breaks for an hour, "at the same time" lasts an hour.

That is why "active-active" is rarely the right description. In practice, successful systems are *active-active for different data*, with homes. Really everywhere at once is only used for data that can be merged.

## When a region fails

| Design | Lost | Users wait for | Decided by |
|---|---|---|---|
| 1. One region | nothing, or the state of the last backup elsewhere | hours or days | |
| 2. With asynchronous replicas | the last seconds | the decision | usually a **person** |
| 3, 4. Majority over regions | nothing | a few seconds | the system |
| 5. Homes in three zones | like 1, for the customers of this region | | |
| 6. Homes with a copy next door | nothing | the decision | a person, or a system with a majority |
| 7. Everybody everything | what hadn't been sent yet | nothing | nobody |

Two rows deserve attention. In row 2, an automatic failover is dangerous. If only the *connection* is broken, the old region continues, and you have two. With only two regions there is no majority, so let a person decide, and give them a checklist: what is the lag, is the old region really off, do we accept the loss?

In all rows, the remaining regions have to carry the load of the failed one. If each of three regions runs at 70%, the other two would have to run at 105%. The copy of the data is worth nothing without a copy of the capacity ([Module 10](../10-scalability/02-capacity-planning.md)).

## What breaks this design?

- **A forgotten dependency.** Everything runs in three regions, and the login only in one. Test by cutting off a region completely.
- **The configuration is global.** A wrong value reaches all regions within seconds. The one failure that no copy protects against is the one that you deploy everywhere at once.
- **The leader wanders.** After a short disturbance, the leader is in Singapore, and all Europeans wait for 166 ms more. Define preferred leaders, and an alarm if they are elsewhere.
- **Traffic costs money.** Every copy to another region is billed. With large write volumes, this can cost more than the servers.
- **The clock on the wall.** "Per day" means something different in each region. Decide which time zone counts before you calculate limits.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/geolab      # 1 second, no server needed
```

Enter the distribution of your own users. Which region should be the leader, and which two vote? Then let Paris fail in the best design on two continents and calculate the average again. Finally, five regions instead of three: which answer completes the majority now, and what do you gain?

## Exercises

1. **Estimation.** A page in Sydney makes one request to an API in Sydney, which makes six queries one after the other to a database in Frankfurt. How long does it take at least? Name three changes, ordered by effort.
2. **Design.** A marketplace: sellers and buyers in Europe and South America, and 15% of the purchases cross the ocean. Where is the home of an *order*? What happens step by step in a purchase between two regions?
3. **Analysis.** "We need active-active in two regions so that we have no downtime." Which three questions do you ask before you say yes?
4. **Production.** Look up the measured round trips between the regions you use, and count the requests in one trace of your product that cross between them.

## Common misconceptions

- **"Copies near the users make writes fast."** Reads. Writes wait for the agreement.
- **"Strong consistency over regions is unaffordable."** With Paris as the second vote, it cost 11 ms.
- **"Conflicts are rare, we measured 0.01%."** On average. Look at your most popular record.
- **"The cloud provider has solved the latency."** It hasn't changed the speed of light.

## Interview perspective

If an interviewer says "and now worldwide", don't begin with a product. Ask who writes what, and from where. Give the numbers: 1 ms within a region, about 90 across the Atlantic, 160 and more to Asia. Then propose homes for the customers, local copies for reads, and one global place for the few things that must be unique. Say what happens if a region fails, how much is lost, and who decides. Mention that a majority only waits for its nearest member. Many candidates don't know that the choice of regions makes a factor of two.

## Solution to the prediction

(a) **88 ms**, (b) **99 ms**, (c) **181 ms**. Surviving the failure of a region costs 11 ms if there are neighbors, and 93 if there aren't. With Virginia instead of Sweden, the average stays at **99 ms**, because Paris completes the majority. You notice Virginia only when Paris is down.

## Summary

Between regions, the round trip is the unit in which everything is paid, and it can't be optimized. First reduce the number of crossings. Local replicas make reads fast. Writes wait for a majority, and that means for the nearest neighbor, so the choice of regions matters more than the choice of the product. Homes for customers give local reads *and* writes, at the price of effort for everything that concerns two homes. Conflicts are concentrated in the most popular records. And a region that fails needs a replacement for its data, its capacity and a decision.

## Further reading

- [Azure network round-trip latency statistics](https://learn.microsoft.com/en-us/azure/networking/azure-network-latency) — Microsoft (type: data). Updated regularly. Take your own numbers from here.
- [Spanner: Google's Globally-Distributed Database](https://research.google/pubs/spanner-googles-globally-distributed-database-2/) — Corbett et al., 2012 (type: paper). Section 5 describes how an advertising system chose its regions.
- [Global tables: how it works](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/V2globaltables_HowItWorks.html) — AWS (type: docs). Two modes of the same product: merging later, or three regions with strong consistency.
