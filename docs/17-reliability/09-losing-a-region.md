---
title: "The plan for the second region had 16 steps, and step 3 no longer existed"
sidebar_label: Losing a region
description: "Why plans for disasters decay: a calculation with 16 steps, and how much a drill every quarter, every month or every week is worth. The decision that takes longer than the work, four strategies with their price, what everybody forgets, and the way back."
---

# The plan for the second region had 16 steps, and step 3 no longer existed

*This story is constructed. The numbers are calculated from stated assumptions.*

The provider's region has been disturbed since 9:10. Not gone: some requests work, and the status page says "increased error rates". At 9:15, the team opens the document "Disaster recovery". It's been signed by three managers. It promises one hour.

At 9:50, they're still discussing whether they should move at all. Maybe it'll be over in ten minutes. At 10:05, they begin. Step 3 says: "Start the job `replica-promote` in Jenkins." There hasn't been any Jenkins here for a year.

:::tip[Predict first]
A plan with 16 steps. Per month, each step breaks with a probability of 2%, because somebody changes something elsewhere. After one year without a drill, what's the probability that all 16 still work? And what brings more for the promise "one hour": practicing four times as often, or a rule for who decides, and by what?
:::

## Plans rot

The first part is one multiplication: 0.98 to the power of 16 × 12 = **2%**. Nobody has done anything wrong. Services were renamed, permissions tightened, a certificate has been added. No test turned red.

`drlab` plays through 200,000 disasters that come at a random time between two drills. A step that works takes 3 minutes, a surprise 35 (median), and the decision 30 (median). All of these are assumptions **[Approximation]**, and they're at the top of the program:

| | No surprise | Surprises | Median | 9 of 10 within | Within an hour |
|---|---:|---:|---:|---:|---:|
| Never tried, three years old | 0% | 8.3 | 472 min | 711 min | 0% |
| A drill every 12 months | 25% | 1.8 | 154 min | 319 min | 1% |
| Every 3 months | 64% | 0.5 | 98 min | 192 min | 2% |
| Every month | 86% | 0.2 | 87 min | 156 min | 3% |
| **… and a rule for the decision** | 85% | 0.2 | **58 min** | 83 min | **85%** |
| Moved every week, as routine | 96% | 0 | 58 min | 58 min | 96% |

**The first drill brings the most.** From "never" to "once a year" is a factor of three, and further steps bring less and less.

**Practicing alone doesn't keep the promise.** 5 minutes until somebody is there, and 16 × 3 = 48 minutes of work: that's 53. For a promise of 60 minutes, 7 are left for the decision. A discussion of half an hour doesn't fit in, however well everything else works. You see this from the plan alone, without any disaster.

So a promise has three parts, and most plans contain only the last one: **notice, decide, do.**

## The decision

Why does it take so long? Because moving is certain to cost something, and waiting only maybe. With asynchronous copies, the last seconds are lost ([Module 12](../12-replication-and-consistency/10-geo-replication.md#when-a-region-fails)). The other region may not hold the load. And if the old one comes back after five minutes, you look like a fool.

This can't be decided well at 9:20. It can at a quiet time, in four lines:

```text
We move if:         payments are below 50% for 10 minutes, AND the cause
                    is the region (a second service of ours, or the
                    provider, confirms it)
We don't wait for:  "it'll be fixed soon"
                    The provider's estimate isn't an argument
We accept:          up to 30 seconds of lost writes. The list is made
                    from the old region later
Who:                the person on call. Nobody has to be asked, and
                    nobody will be blamed for it
```

The last line is the most important one. If somebody has to fear for their job because of a decision, they look for a reason to wait.

And have the move done by one command. 16 steps by hand are 48 minutes. The same 16 steps as a program take as long as the slowest, and a program can be tested every night.

## Four strategies

| Strategy | In the second region | Lost data | Time | Extra costs |
|---|---|---|---|---|
| **Backup and restore** | only the backups | since the last backup | hours to a day | storage |
| **Pilot light** | a running copy of the data, no servers | seconds | an hour | + 10–20% |
| **Warm standby** | everything, but small | seconds | minutes | + 30–50% |
| **Active in both** | everything, with real users | zero to seconds | seconds to minutes | + 100% and a harder design |

The names are [those of AWS](https://docs.aws.amazon.com/whitepapers/latest/disaster-recovery-workloads-on-aws/disaster-recovery-options-in-the-cloud.html). Lost data and time have the names [RPO and RTO](../08-databases/08-wal-and-recovery.md#going-back-in-time). The percentages are orders of magnitude **[Approximation]**.

What fits? Not the best one, but the cheapest that's enough. Ask what one hour of outage costs, multiply by how often a region fails, and compare with the price per year:

> Revenue €20,000 per hour. A region is gone for 8 hours once in 5 years: €32,000 per year. Backup and restore (one day) saves nothing here. Warm standby (30 min) saves about €30,000 per year. If your infrastructure costs €40,000 per year, 40% extra is €16,000: worth it. With €400,000, it isn't.

This calculation leaves out customers who leave for good, and contracts and laws. But it changes the discussion, because without it, everybody wants the last row.

**Most services don't need a second region.** Three zones within one region protect against most hardware failures. A second region protects against the rarest fault, and it makes daily work harder. What *every* service needs is the first row, in another region and another account ([Chapter 8](./08-backups.md)).

## What everybody forgets

**The region isn't dead.** It answers slowly, or only sometimes, or only for some services. Your plan says "if region A is down". Who measures that, and from where? An observer inside region A isn't suitable.

**You aren't the only one moving.** In the second region, thousands of others are starting servers at the same moment. Reserve what you need, or have it running already. And look at the *quotas* of your account there: they're separate for each region, and usually still at the default.

**The tools for moving are in the region that has failed.** In December 2021, a disturbance at AWS [also impaired the monitoring, and the creation of new resources](https://aws.amazon.com/message/12721/), while existing servers continued to run. Avoid *creating or changing* anything during the move. Reading, and switching something that has been prepared, works more often than creating something new. That's [static stability](../10-scalability/02-capacity-planning.md#what-an-autoscaler-can-do) again.

**DNS takes as long as it takes.** With a TTL of 60 seconds, most users come over within minutes, and some never do, because a resolver or a Java program remembers the address for longer.

**Third parties know your old address.** The payment provider only accepts requests from registered IP addresses. A partner sends webhooks to region A.

**Two at once.** If the old region is only cut off, it continues to take orders. It has to be shut off first (fencing, [Module 13](../13-consensus-and-coordination/10-locks-and-leases.md)), and if you can't reach it, its rights must run out by themselves.

**The circle.** Does your login service start in a region in which nothing is running yet? ([Chapter 3](./03-failure-domains.md#can-you-switch-it-on-again))

## The way back

Hardly any plan has this chapter. After the move, region B is the original, and A has old data plus a few writes that never arrived in B. Before you can go back:

1. **Save** the lost writes from A. Somebody has to look at them, because they can't simply be inserted.
2. **Build A anew** as a copy of B. For 2 TB, that takes hours to days, and in this time you have no second region.
3. **Move back**, with the same procedure, on a quiet morning. That's your next drill.

Or you don't go back at all. If both regions are equal, "back" has no meaning, and that's the best state. The last row in the table does exactly this: it moves every week. Then the disaster is a Tuesday.

## Practicing

A drill doesn't have to begin with an outage. Go up step by step:

| Level | What | Finds |
|---|---|---|
| 1. Read | two people read the plan aloud, and at each step ask "do I have the rights for this?" | the Jenkins that's gone. 1 hour |
| 2. From nothing | build the system in an empty account | circles, forgotten settings, missing secrets |
| 3. With a copy | move a test system | order, time per step |
| 4. A part of the users | 5% are served from the second region | cold caches, addresses, quotas |
| 5. For real | everything, announced, at a quiet time | load |
| 6. For real, unannounced | | people |

Facebook's report on its [outage in 2021](https://engineering.fb.com/2021/10/05/networking-traffic/outage-details/) says that such drills were the reason why the restart went well: they already knew what happens if the power consumption of whole data centers jumps. But they had never simulated the loss of the backbone itself. You only practice what you've thought of.

Measure two numbers in each drill: how long, and how many surprises. The second should fall. If it doesn't, you're practicing too rarely or changing too much by hand. [Module 21](../21-production-engineering/10-several-regions.md) has a form for such a drill, and a plan that you can start a second time after it got stuck.

## What breaks this design?

- **The second region is used "a little".** Somebody runs reports there. Then it's needed for that too, and it's no longer free at the moment you need it.
- **Drift.** The two regions are configured by hand, and after half a year, they're different. Both have to come from the same files, and an automatic comparison has to run every day.
- **The disaster is a mistake that's copied.** A bad setting or a deleted table arrives in B within seconds. A second region is no protection against that. A backup is.
- **The plan is in the wiki,** and the wiki is in region A.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/drlab       # 1 second
```

1. Make a program out of the 16 steps: `work` becomes 0.5, and `rot` stays. How much of the promise is now kept with a drill every three months, without a rule for the decision?
2. What's worth more: halving the number of steps, or halving `surprise` (because two people who know the system are there)?
3. Set `rot` to 0.5%. How would you achieve this in reality?

## Exercises

1. **Calculation.** For a service that you know: costs of an hour of outage, probability, price of each strategy. Which row fits? Which number are you least sure of, and does it change the result?
2. **Investigation.** Take an existing plan (or write one with 10 steps) and do level 1. How many steps still work?
3. **Design.** P3.1 replicates asynchronously to a second region. Write the four lines for the decision. How do you find the lost writes afterwards?
4. **Design review.** "We're active in two regions, each at 65% load." What do you ask?

## Common misconceptions

- **"We have a plan."** When was it last *carried out*, and how long did it take?
- **"The cloud provider switches over for us."** Between zones, for some services. Between regions, almost never.
- **"Region down" is a clear state.** It's usually a discussion.
- **"Two regions, so twice as available."** If both need the same login and receive the same settings, hardly at all ([Chapter 3](./03-failure-domains.md)).

## Interview perspective

If you're asked for a design with several regions, ask back first: what does an hour cost, and how much data may be lost? Then choose the cheapest strategy that's enough, and say what you've given up. Points that show experience: the decision takes longer than the work, the quotas in the second region, the way back, and the question of when it was last practiced. If you say "active in both", expect the next question to be about conflicting writes.

## Solution to the prediction

The probability that all 16 steps still work after a year is **2%**. If the disaster comes at a random time between two yearly drills, it's 25%. And **the rule for the decision** brings far more for the promise. Practicing every month instead of every three months raises the share within one hour from 2 to 3%, and the rule raises it to 85%. The work alone takes 53 of the 60 minutes, so there's no room for a discussion.

## Summary

A plan that nobody practices is wrong after a year. A promise consists of noticing, deciding and doing, and the decision often takes the longest. Write down beforehand by what you decide, and who may do it alone. Choose the cheapest strategy that's enough; for many services, that's a backup in another region. Don't create anything during the move that could already be there. And plan the way back, or build it so that there's no "back".

## Further reading

- [Disaster Recovery of Workloads on AWS](https://docs.aws.amazon.com/whitepapers/latest/disaster-recovery-workloads-on-aws/disaster-recovery-options-in-the-cloud.html) — AWS (type: whitepaper). The four strategies in detail.
- [Static stability using Availability Zones](https://aws.amazon.com/builders-library/static-stability-using-availability-zones/) — Becky Weiss, Mike Furr, Amazon Builders' Library (type: article). Why nothing should have to be created during a failure.
- [Summary of the AWS Service Event in the Northern Virginia Region](https://aws.amazon.com/message/12721/) — AWS, December 2021 (type: postmortem). What a region looks like that isn't dead but ill.
