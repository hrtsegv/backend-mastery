---
title: "How strong does it have to be?"
sidebar_label: Choosing
description: "Four questions that lead from a requirement to a consistency model, and four examples calculated to the end: stock, counters, feeds and payments. Selling locally sells 100 tickets too many during a partition, fixed quotas leave 135 unsold, and quotas that can be lent do neither."
---

# How strong does it have to be?

Two teams, the same week. Team A chooses "strong consistency everywhere, to be on the safe side". Its view counter now needs a majority over three regions, and on Black Friday, the product page fails because the *counter* doesn't answer. Team B chooses "eventual consistency, because it scales". It sells 1,101 tickets for a hall with 1,000 seats.

Both made one decision for a whole system. But consistency isn't a property of a system. It is a property of an **operation**, and it has to do with money, not with taste.

:::tip[Predict first]
1,000 tickets, 1,300 buyers within 20 seconds, in Frankfurt, Virginia and Singapore. Each region sells from its own copy and tells the others immediately. How many tickets are sold too many on a good day? And how many if Singapore is cut off for 10 seconds? Somebody proposes: "Give each region a third of the tickets, then nothing can go wrong." What does go wrong?
:::

## Four questions

For each operation, in this order:

1. **What is the worst thing an old value can do?** Somebody sees yesterday's price: annoying. Somebody is let in with a revoked key card: serious.
2. **What if two people do it at the same time?** Both changes can stand, or one must be refused.
3. **What does a refusal cost?** "Please try again later" at checkout costs revenue. In a settings page, nothing.
4. **Can it be repaired afterwards, and what does it cost?** An apology and a voucher, or a lawsuit?

```mermaid
flowchart TD
    A{Does a rule concern several changes together?<br/>limit, uniqueness, sum} -->|yes| B{Is an error repairable<br/>at a reasonable price?}
    A -->|no| C{Who suffers from an old value?}
    B -->|no| D[One place decides:<br/>transaction, conditional write]
    B -->|yes| E[Accept up to a limit:<br/>quotas, then compensate]
    C -->|nobody| F[Eventual, with a bound for the age]
    C -->|only the author| G[Session guarantee: position]
    C -->|others, or another service| H[Linearizable read,<br/>or a version in the message]
```

The result isn't a model for the database. It is a line in a table for each operation. Now four examples.

## Example 1: stock

*Rule: don't sell more than there is.* This concerns several changes together, so nobody can check it alone.

`stocklab` sells 1,000 tickets to 1,300 people in three regions, and repeats each sale 200 times. Round trips as in the last chapter:

| Good network | Sold | Too many | Refused although some were left | p50 | p99 |
|---|---:|---:|---:|---:|---:|
| Ask the leader in Frankfurt | 1,000 | 0 | 0 | 1 ms | 167 ms |
| Sell locally, tell the others | 1,003 | **2.7** | 0 | 0 ms | 0 ms |
| A fixed quota per region | 865 | 0 | **135** | 0 ms | 0 ms |
| Quotas that can be lent | 1,000 | 0 | 0 | 0 ms | 224 ms |

| Singapore is cut off for 10 s | Sold | Too many | Refused although some were left | Nobody reachable |
|---|---:|---:|---:|---:|
| Ask the leader in Frankfurt | 1,000 | 0 | 0 | 98 |
| Sell locally, tell the others | 1,101 | **100.5** | 0 | 0 |
| A fixed quota per region | 865 | 0 | 135 | 0 |
| Quotas that can be lent | 965 | 0 | 0 | 332 |

**The leader** never makes a mistake. Singapore waits for 167 ms, and during the cut it can't sell at all: 98 customers.

**Selling locally** is astonishingly good on a good day: fewer than three too many. That is less than what is returned or stolen anyway. An airline would accept that without thinking. The 100 during the cut are another matter. How many that can be is easy to calculate: the sales of the smaller side × the duration.

**The fixed quota** is always right and always bad. Nobody knows in advance how many people want to buy where. In the end, 135 tickets are left in one region while others are refused.

**Quotas that can be lent** are the best compromise. Each region sells from its own supply without asking. When it runs low, it asks the others for half of theirs, *in advance*, so that no customer waits. Only at the very end, when everybody has little, the waiting begins. The rule is never broken, because each ticket is in exactly one place at any time. The technique is called **escrow** and has been known since the 1980s. It works for everything that can be counted and divided: stock, credit, request limits ([Module 10](../10-scalability/09-rate-limiting-at-scale.md)), ranges of IDs.

During the cut, 332 customers get no answer in this design, more than with the leader. When its own supply is used up, a region can no longer know whether the others still have something. So quotas are better on normal days, and not automatically better on bad ones.

*Decision:* a normal shop sells locally or from quotas and apologizes to three people. A concert with numbered seats asks the leader. There is only one seat 14C, and it can't be divided.

## Example 2: counters

*Views, likes, downloads.* No rule concerns several changes. An old value harms nobody. A refusal would be absurd.

*Decision:* eventual, one entry per server or region, added up when reading ([Chapter 8](./08-conflict-resolution.md)). Show "about 12,000".

But look at who reads the number. If the *advertiser* pays per view, it is no longer a counter but an invoice. Then you need events with IDs, against double counting, and a calculation at the end of the month from the events and not from the counter. The same number, two requirements. In that case, store the events, and derive the counter from them.

And if the counter is a *limit* ("free for the first 1,000 calls"), you are back in example 1.

## Example 3: a feed

*Posts and comments.* An old value hardly harms anybody. But two things are noticed immediately: your own post is missing, and an answer without its question.

*Decision:* replicas with a position, so causal for the user, eventual for everybody else. Agree on a bound for the age: "95% of the posts are visible to all after 5 seconds". Measure that.

One operation in this product needs more: **blocking someone.** "I block my ex-partner and then post something" must never be seen in the opposite order. That is "writes follow reads" with serious consequences. Either both changes go into the same log, or the post carries the version of the block list with which it may be shown. Google built a system of its own for this case, [Zanzibar](https://research.google/pubs/zanzibar-googles-consistent-global-authorization-system/), and calls it the "new enemy" problem.

## Example 4: payments

*Rule: the balance doesn't fall below zero, and nothing is booked twice.* An error is expensive, and it has to be repaired by people.

*Decision:* one place decides per account, in a transaction. The regions of the accounts may be different (homes). Between two accounts, or with an external bank, there is no common transaction. So here, too, "eventual" is unavoidable, but with a state: *requested, checking, booked* ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md)). Everything is in a list of entries that only grows. And every night, a comparison with the bank.

It is a popular mistake to believe that banks work with strong consistency everywhere. A transfer between banks takes seconds to days and goes through several states. What they have is something else: **every intermediate state is visible, named, and somebody is responsible for it.**

## The table for your design

| Operation | Rule over several changes | Old value harms | Refusal costs | Decision |
|---|---|---|---|---|
| Buy a ticket with a seat | seat only once | | a customer | the leader decides, `UPDATE ... WHERE status = 'free'` |
| Buy one of 10,000 mugs | don't go below zero | | revenue | quotas, or accept and apologize |
| Show the number in stock | none | hardly | | a replica, up to 1 minute old |
| Change the delivery address | none | the author | | a leader for writes, a position for reads |
| Revoke access | none | **everybody** | | a linearizable check, or tokens that live for 5 minutes |
| Count views | none | nobody | absurd | locally, added up later |

With a table like this, a design discussion takes half an hour, because everybody argues about lines and not about databases. Usually, two or three operations need something strong. Everything else is allowed to be fast.

## Two rules of thumb

**Within one region, choose strong. Between regions, decide.** A millisecond isn't worth a discussion or a bug. 94 are.

**Begin strong and become weaker where you have measured that it is necessary.** This direction is easy: you allow something that wasn't allowed before. The opposite direction is a migration. All code that was written under weak guarantees has to be examined for places that silently depended on nothing or, worse, on luck. And the data already contains the results.

## What breaks this design?

- **The operation changes its meaning.** The stock on the product page was only a display. Then someone builds a check on it. Write the guarantee into the API: `GET /stock` "up to 60 s old, not for decisions".
- **The apology was never built.** "Accept and compensate" needs a job that finds oversold orders, a text, a voucher and somebody who is responsible. Without them, it isn't a strategy but an error.
- **The bound isn't measured.** "At most 5 seconds old" without a metric is a hope.
- **Mixed paths.** The checkout asks the leader, the mobile app asks the cache. The weaker one decides what the customers experience.
- **The strong part becomes the bottleneck.** A single leader for *all* stock. One per product is enough, because rules rarely concern two products.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/stocklab      # 1 second, no server needed
```

Give each region a quota that fits its share of the buyers. How many tickets are left unsold now, and what do you need to know for it in advance? Then let the cut begin 3 seconds later, and predict the number of oversold tickets with "sales of the smaller side × duration". Finally, change the threshold at which a region borrows from 20 to 5 and to 100.

## Exercises

1. **Design.** Go through the four questions for: revoking an API key, reserving a table in a restaurant, a poll with a public result, a discount code that is valid 500 times.
2. **Estimation.** A shop sells 40 mugs per minute, a quarter of them in a region that is cut off for 15 minutes a year. A mug too many costs an apology worth 10 €. What does selling locally cost per year? What would a leader in another region cost if 150 ms more at checkout lose 0.5% of the revenue there?
3. **Analysis.** Find an operation in your product that is stronger than necessary, and one that is weaker than necessary. Which one has caused more trouble?
4. **Production.** Write the table for your most important service: at most ten lines. Let a product manager fill in the columns "harms" and "costs".

## Common misconceptions

- **"Strong is safe."** It is one more thing that can refuse. Team A had an outage because of a counter.
- **"Eventual is fast and cheap."** The repair afterwards isn't.
- **"The database decides about the consistency."** The operation does. A database offers several.
- **"Money needs strong consistency."** Money needs entries, states and a comparison.

## Interview perspective

In a design interview, use this moment on your own initiative: "Before I choose a database, let me go through the operations." Three lines are enough: one that must be strict, one with a session guarantee, one that doesn't matter. Give a price for an error, such as "we oversell about three tickets, that's fine". Calculate the bad case: "during a partition of ten seconds, it would be 100". Then the technology is hardly a question any more.

## Solution to the prediction

On a good day, about **3** too many. With Singapore cut off for 10 seconds, about **100**. With a fixed third per region, nothing is oversold, but **135** tickets are left while customers are refused, because the demand isn't distributed in thirds.

## Summary

Decide per operation, with four questions: what does an old value do, what do simultaneous changes do, what does a refusal cost, and can it be repaired? Rules over several changes need a place that decides, or quotas. Displays need a bound for the age, users need their own writes, and counters need almost nothing. Quotas that can be lent keep a limit without asking for each sale. In one region, choose strong. Between regions, calculate. And whoever accepts and compensates has to build the compensation.

## Further reading

- [Replicated Data Consistency Explained Through Baseball](https://www.microsoft.com/en-us/research/wp-content/uploads/2011/10/ConsistencyAndBaseballReport.pdf) — Doug Terry, 2011 (type: report). The same method: one game, seven readers, and each needs something different.
- [Life beyond Distributed Transactions](https://queue.acm.org/detail.cfm?id=3025012) — Pat Helland, 2016 (type: article). How to live without common transactions, with entries, reservations and apologies.
- [Zanzibar: Google's Consistent, Global Authorization System](https://research.google/pubs/zanzibar-googles-consistent-global-authorization-system/) — Pang et al., 2019 (type: paper). Section 2.2: why permissions need more than "eventual".
