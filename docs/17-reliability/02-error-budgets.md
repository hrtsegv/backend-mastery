---
title: "The team stopped releasing, and the outages tripled"
sidebar_label: Error budgets as a decision
description: "What a team does when its error budget is empty: eight policies in a simulation of 4,000 years. Why a simple stop makes it worse, what a policy has to contain, how many incidents fit into each nine, and what an SLA really pays."
---

# The team stopped releasing, and the outages tripled

*This story is constructed. The numbers are from a simulation, and its assumptions are stated.*

The error budget is empty, and the team has a rule for that, copied from a famous book: no more releases until the service is back within its goal. So everybody waits. After three weeks, the budget has recovered, and everything that has been finished in the meantime goes out: 166 changes in one evening.

At 22:40, payments fail. Which of the 166 was it?

:::tip[Predict first]
A team releases once a day. Compared with ignoring the budget completely: does the rule "no releases while the budget is empty" reduce the outage time per year, leave it the same, or increase it? By what factor?
:::

## What the budget is for

[Module 15](../15-observability/08-slo-alerting.md#the-promise-as-a-budget) used the budget as a unit for alerts. Its second purpose is more important: it ends an argument.

Product management wants features, and operations wants quiet. Without a number, whoever speaks louder wins, or whoever was woken up last. With a budget, there's a sentence that both have agreed on *beforehand*: as long as there's something left, we release. If it's empty, reliability has priority.

That works in both directions. **A budget that's left over is an invitation**: to release faster, to try the risky migration, to do the experiment from [Chapter 10](./10-chaos-experiments.md). A team that never uses its budget is too careful, or its goal is too low.

The reason why releases are the lever: at Google, [about 70% of outages](https://sre.google/sre-book/introduction/) come from changes to a running system.

## Eight policies

`budgetlab` plays through a team with 8 changes per working day, of which 1% cause an incident. The larger a release, the longer the search for the culprit, and the more probable that something in it can't be rolled back. All these numbers are assumptions **[Approximation]**, and they stand at the top of the program. Look at the *differences* between the rows:

| | Outage per year | Days with budget left | Changes per year | Largest release |
|---|---:|---:|---:|---:|
| One release per week, budget ignored | 1,034 min | 43% | 2,048 | 40 |
| … stop when the budget is empty | **1,763 min** | 28% | 2,009 | 168 |
| One release per day, budget ignored | 430 min | 71% | 2,080 | 8 |
| … stop when the budget is empty | **1,292 min** | 47% | 2,029 | 166 |
| … stop, *and the team repairs the causes* | **227 min** | 86% | 1,785 | 8 |
| Every change by itself, budget ignored | 317 min | 81% | 2,080 | 1 |
| Every change by itself, first to 5% of the users | **106 min** | 98% | 2,080 | 1 |
| … and stop with repairs | 100 min | 99% | 2,052 | 1 |

(99.9% allows 525 minutes per year.)

**A simple stop makes it worse**, by a factor of three with daily releases. Nobody stops *writing* code. The changes pile up behind the closed door, and when it opens, they all come out together. One release of 166 changes contains more than one fault on average, nobody knows which change it is, and rolling back takes 165 others with it. That uses up the budget again, and the door closes.

**A stop helps if the work changes.** In the fifth row, no new changes are written during the stop either. The team works on the causes of the last incidents. This costs 14% of the changes per year, and it halves the outage time. The stop isn't the measure. It *makes room* for the measure.

**Small steps help more than any stop.** The seventh row ignores the budget and is better than all the rows above it. Every change goes out by itself, and first to 5% of the users for an hour. Then most faults hit only a few, and there's no question about which change it was. If you have only one thing to build, build this one. ([Module 21](../21-production-engineering/02-deployment-strategies.md) covers how, and [how large such a first step has to be](../21-production-engineering/02-deployment-strategies.md#how-large-and-for-how-long).)

## A policy that works

It fits on one page, and it's signed *before* the budget is empty. In an incident, nobody negotiates well.

```text
Service: checkout       Goal: 99.9% in 28 days (Chapter 1's definition)
More than 50% left      Release as you like. Risky work is welcome now
Less than 25% left      Every release first to 5% for one hour
                        No large migrations
Empty                   New features stop, including the writing of them
                        The team works on "what used up the budget",
                        from the top. Still allowed: security, repairs,
                        small changes that reduce risk
One incident > 20%      A postmortem, with at least one measure that
                        has a date (Chapter 11)
Somebody else's fault   Counts all the same. The user doesn't care, and
                        "we have to need them less" is also a measure
Exceptions              The head of product may allow one
                        In writing, two per quarter
Signed                  product, engineering, operations
```

The line with 20% comes from [Google's published example](https://sre.google/workbook/error-budget-policy/), and the two exceptions are my suggestion. The "somebody else's fault" line will cause the longest discussion, so have it now.

What to work on isn't a matter of taste either. Add up the last three months: which *kind* of incident used up how much of the budget?

| Kind | Incidents | Budget used | Possible measure | Saves |
|---|---:|---:|---|---:|
| Faulty change | 5 | 140% | first to 5% of the users | ~95% |
| Payment provider | 2 | 60% | accept the order, charge later | ~50% |
| Full disk | 1 | 45% | alert four hours before | ~45% |
| Unknown | 4 | 12% | – | – |

(The numbers are examples.) The last column decides. Four unknown incidents are irritating, and they don't matter at the moment.

## How many nines can a person hold?

A person who is woken up needs time: 5 minutes to be at the computer, 15 to understand it, 5 to act. That's an optimistic 25 minutes. How many incidents per 30 days fit into the budget?

| Goal | Budget | With a person (25 min) | With an automatic switch (30 s) |
|---|---:|---:|---:|
| 99% | 432 min | 17 | 864 |
| 99.5% | 216 min | 8.6 | 432 |
| **99.9%** | 43 min | **1.7** | 86 |
| 99.95% | 22 min | 0.9 | 43 |
| 99.99% | 4.3 min | **0.2** | 8.6 |
| 99.999% | 26 s | 0 | 0.9 |

Between 99.9 and 99.95% lies a border that has nothing to do with technology. Below it, a good on-call rotation is enough. Above it, **no person may be needed for the usual faults**. They have to be repaired before the phone rings, or they must hit only a part of the users.

That's a different system, and not the same one with more effort. For 99.99%, you need failover without a person, releases that take themselves back, and dependencies that are better still. If somebody asks for one more nine, show them this table.

There are three ways to save budget, and they multiply:

> budget used = how often × how long × for how many users

*How often*: tests, reviews, fewer changes. That's what most people think of, and it's the most difficult one. *How long*: detect, roll back, practice. *For how many*: cells, 5% first, one zone at a time ([Chapter 3](./03-failure-domains.md)). The last two are usually cheaper.

## What an SLA really pays

If your provider misses the promise, you get money back. Read the text. For virtual machines at AWS in at least two zones, the [promise is 99.99% per month](https://aws.amazon.com/compute/sla/). Between 99.99% and 99.0%, there's a credit of 10% on the bill for this service.

At 99.0%, the machines were gone for 7 hours. If they cost $5,000 per month, you get $500, as a discount on the next bill, if you ask for it. Compare that with seven hours of lost sales.

So an SLA isn't insurance, and it isn't a measured value either. It tells you which number the provider has calculated with. For your own planning, use what you've *observed* in the last two years.

## What breaks this design?

- **The goal is so low that the budget is never empty.** Then the policy is never tested, and the first time will be a fight. Or it's always empty, and everybody has got used to exceptions.
- **One incident uses up three months.** With a window of 28 days, everything's fine again after four weeks, although nothing was repaired. That's why the line about 20% doesn't depend on the total.
- **Releases by others.** Your service is frozen, and the platform team changes the network. Changes to common parts need the budget of those who use them.
- **The budget is a number for a few users.** 0.1% bad requests can mean: everybody has one in a thousand, or one customer has nothing else ([Chapter 1](./01-what-do-you-promise.md)).

## Experiment

```bash
cd projects/labs
go run ./17-reliability/budgetlab     # 1 second
```

1. Replace the constants with estimates for your own team. Does the order of the rows change?
2. Set `stuck` to 0: every release can be rolled back, however large it is. How much of the damage by the stop remains?
3. Add a policy: stop when the budget is empty, and afterwards release the waiting changes one by one, eight per day. Predict where it ends up in the table.

## Exercises

1. **Estimation.** A fault that hits 5% of the users is noticed after an hour and rolled back within 5 minutes. How much of a monthly budget of 99.9% does it use? Compare it with a fault for everybody that's noticed after 5 minutes.
2. **Decision.** It's December 10, and the budget has been empty for two days. The team has finished the new Christmas feature, and marketing has announced it. Write down which three options you present, and which one you recommend. Then read the policy above. Does it cover this?
3. **Calculation.** Your service needs 99.95%, and you have about one incident per month that needs a person. What do you change first: how often, how long, or for how many? Calculate all three.
4. **Code review.** `budgetlab` counts two incidents that happen at the same time twice. Does this make the stop look worse than it is? Check it.

## Common misconceptions

- **"The budget is empty, so nobody may touch anything."** Then nobody repairs the cause either.
- **"Fewer releases are safer."** Fewer *changes* are safer. The same changes in fewer releases are more dangerous.
- **"99.99% needs better people."** It needs a system that doesn't need people in the first five minutes.
- **"The SLA of the provider protects us."** It pays you a discount.

## Interview perspective

"Your team has used up its error budget. What now?" The weak answer is "we stop releasing". Say what a stop is *for*, and mention the pile of changes behind it without being asked. A strong answer divides the budget by kind of incident, picks the largest, and explains how the *next* fault will hit fewer people for a shorter time. For "how would you reach 99.99%?", begin with 4.3 minutes per month and a phone that needs five.

## Solution to the prediction

It increases it, from 430 to 1,292 minutes: **a factor of three**. The number of faulty changes stays the same, but they come in packages of up to 166, and in a large package each one takes longer to find. It's a model with assumed durations, so don't believe the "three". Believe the direction, and check it with your own numbers.

## Summary

The error budget turns an argument into a rule: release as long as something is left, repair when it's empty. A stop alone only collects changes for one large, dangerous release. It has to change what the team *works on*. Small releases that reach a few users first save more than any stop. Up to about 99.9%, people can react. Above that, the system has to do it by itself. An SLA is a discount, not a protection.

## Further reading

- [Example Error Budget Policy](https://sre.google/workbook/error-budget-policy/) — Google, The SRE Workbook (type: book). One page that you can adapt.
- [Embracing Risk](https://sre.google/sre-book/embracing-risk/) — Google, Site Reliability Engineering (type: book). Why 100% is the wrong goal, and how the budget came about.
- [The Calculus of Service Availability](https://queue.acm.org/detail.cfm?id=3096459) — Ben Treynor, Mike Dahlin, Vivek Rau, Betsy Beyer, ACM Queue 2017 (type: article). How good your dependencies have to be, and "how often × how long × for how many" in detail.
