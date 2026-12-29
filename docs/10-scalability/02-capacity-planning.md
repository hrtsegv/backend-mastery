---
title: "A capacity plan is a chain of factors, and each one needs a reason"
sidebar_label: Capacity planning
description: "From requests per day to machines: peak, events, growth, headroom and the loss of a zone, worked through at three scales; how to measure what one instance can do; and what an autoscaler can and cannot replace."
---

# A capacity plan is a chain of factors, and each one needs a reason

"How many servers do we need?" A team answers: "We have 5,800 requests per second, and one instance can do 1,300. So five, and we'll take ten to be safe." On the day of the sale, 29,000 requests per second arrive. The autoscaler orders more instances, and they are ready after two minutes. By then, the users have been waiting for more than a minute, and most of them have pressed "reload".

Ten was not a safe number. It was a number without a reason, and so nobody could see what it covered and what it didn't.

:::tip[Predict first]
A shop has 500 million requests per day, and each one needs 6 ms of CPU time. How many cores are that on average? How many should the shop buy, if it must survive a sale and the loss of one of three zones? Write down your factors first. And how busy will these machines be on a normal day?
:::

## The chain

Begin with the work, not with the machines. The unit is **core-seconds per second**, or simply cores: requests per second × CPU time per request.

500 million requests per day are 500,000,000 / 86,400 = 5,787 per second. At 6 ms each, this keeps **34.7 cores** busy. Now add one factor at a time:

| Step | Factor | Cores | Reason |
|---|---:|---:|---|
| Average | | 34.7 | measured: requests × CPU time |
| Peak of the day | × 2.5 | 86.8 | from last month's curve |
| Event | × 2 | 173.6 | last year's sale |
| Growth | × 1.4 | 243.1 | until the next revision, in 9 months |
| Headroom | ÷ 0.6 | 405.1 | for the p99 goal, from a load test |
| One zone fails | × 3/2 | 607.6 | two of three zones must be enough |

With 8 cores per instance, this makes 76 instances. Add one per zone, so that a deployment can replace instances without a loss of capacity, and round up to equal zones: **81 instances, 27 in each zone**.

The value of the table is not its last line. It is that every factor can be *discussed*. When someone asks for a cheaper solution, you can answer: "Then we don't survive the loss of a zone during the sale. Is that acceptable?" That is a decision for the business, and it now has a price: one third of the machines.

### Three scales

The same chain leads to very different results:

| | Internal tool | Shop | Global service |
|---|---:|---:|---:|
| Requests per day | 2 million | 500 million | 50 billion |
| Average, requests/s | 23 | 5,787 | 578,704 |
| CPU time per request | 10 ms | 6 ms | 4 ms |
| Peak of the day | × 5 | × 2.5 | × 1.6 |
| Event | × 1 | × 2 | × 1.3 |
| Growth | × 1.5 | × 1.4 | × 1.3 |
| Highest utilization | 50% | 60% | 65% |
| Cores, from average to plan | 0.2 → 5.2 | 35 → 608 | 2,315 → 14,444 |
| Instances | 6 with 2 cores | 81 with 8 | 465 with 32 |
| Busy on an average day | 2% | **5%** | 16% |
| Busy at the planned peak | 14% | 38% | 42% |
| ... and without a zone | 22% | 56% | 63% |

- **The internal tool** is not limited by CPU. Six instances are the *smallest* number that survives the loss of a zone during a deployment. Here you plan availability, and the calculation takes two minutes.
- **The global service** has a flat day, because it is always daytime somewhere. Its factors are smaller, and its pools are larger ([Chapter 1](./01-queueing-for-engineers.md)). But one percent is 145 cores, so the 4 ms are now worth a team of their own.
- **The shop** has the worst relationship. Its machines are 5% busy on an average day. This looks like waste, and it is the reason for the second half of this chapter.

## The factors, one at a time

**Peak.** Use the busiest *minute* or shorter, not the busiest hour. Take it from your own curve. If you have none, 2 to 5 is common for users in one time zone **[Common practice]**.

**Growth.** Not "in five years", but until the date on which you can order the next capacity. If a new database cluster needs three months, then plan at least three months ahead and add the time in which nobody looks at the plan.

**Headroom.** Not 80% because everyone says so. Take the highest utilization at which the p99 goal still holds. The next section shows how to measure it.

**Failure.** The usual notation is N+1: *N* units are enough, and one is spare. The size of the unit is decisive:

| You must survive | With | You buy | Highest use in normal operation |
|---|---|---:|---:|
| 1 of 10 instances | N+1 | 111% | 90% |
| 1 of 3 zones | N+1 | 150% | 67% |
| 1 of 2 regions | N+1 | 200% | 50% |
| 1 of 3 zones, *while* one instance per zone is being replaced | N+2 | > 150% | < 67% |

More, smaller units make failure cheaper. That is one of the best arguments for a third zone, and later for [cells](./05-partitioning-and-sharding.md#limit-the-damage-shuffle-sharding-and-cells).

**The factors must fit together.** Do you really need the sale, the growth of nine months *and* the loss of a zone at the same moment? Perhaps. But if you multiply every worst case, you'll pay for a day that never comes. Write down which combination you leave out.

## What can one instance do?

The 6 ms and the 60% are measurements, not estimates. The method:

1. **One instance, realistic data, a realistic mix of requests.** Synthetic tests with one URL and a warm cache give numbers that are too good, often by several times.
2. **An open load.** Send at a fixed *rate* and don't wait for answers, or the generator will slow down together with the service ([coordinated omission](../01-engineering-foundations/05-latency-is-a-distribution.md)).
3. **Increase in steps**, a few minutes each, until the p99 exceeds the goal. Record the rate and all resources *before* this point.
4. **Continue beyond it.** What happens at 150%? If the throughput then falls instead of staying level, you need the protection of [Chapter 10](./10-admission-control.md), however large your reserve is.

For the service in [Chapter 3](./03-bottleneck-analysis.md), such a test gives 1,600 requests per second with a p99 below 100 ms, though the CPU of the application would be enough for 2,400. The limit was somewhere else.

**CPU is only one of the resources.** Do the calculation for each one that can end: memory, connections to the database, disk operations, network, file descriptors, and *limits of others*. The cloud account has a maximum number of instances, and the payment provider allows 200 requests per second. No autoscaler helps with those. A plan that treats only the CPU fails at the first of the others.

**Little's law connects them.** 40,509 requests per second at 50 ms are 2,025 requests in progress. If each needs a database connection for a tenth of the time, that makes 200 connections in use on average.

## What an autoscaler can do

The shop's machines are idle most of the time. So why not order them only when they are needed? Let's look at how the usual autoscaler decides. **[Guaranteed]** (Kubernetes documentation)

> new number = ⌈ current number × current value / target value ⌉

By default, it does so every 15 seconds. In the simulation, the work of 20 busy instances grows. CPU averages come from the last minute, and a new instance is ready after 120 seconds. All numbers are the longest wait of a request, if nobody gives up:

| Setting | × 2 in 10 min | × 2 in 1 min | × 4 in 1 min |
|---|---:|---:|---:|
| Target 80%, ready after 120 s | 5 s | **111 s** | **490 s** |
| Target 50%, ready after 120 s | 0 s | 0 s | 109 s |
| Target 80%, ready after 20 s | 0 s | 25 s | 111 s |
| Ordered in advance | 0 s | 0 s | 0 s |

Three observations:

**It can't see how large the overload is.** The CPU can't be more than 100% busy. With a target of 80%, the formula therefore allows at most a factor of 100 / 80 = **1.25** per step, whether the load has doubled or quadrupled. In the hardest case the orders were 28, 31, 36, 46, 58, 73 and so on, until 261, when the backlog had to be worked off as well. A target of 50% allows a factor of 2. If you scale by a number that has no upper limit, such as requests per second or the length of a queue, you don't have this problem.

**The headroom does the work, not the autoscaler.** With a target of 50%, doubling within one minute is harmless, because the machines for it are *already running*. Until the new ones are ready, the old ones have to be enough. This gives a simple rule:

> headroom ≥ growth of the load during (measuring + ordering + starting + warming up)

**Starting faster helps as much as having more.** Smaller images, no long initialization, and connections that are opened before the first request belong in the capacity plan.

So an autoscaler is good for the daily curve, which is slow and predictable. For the sale, whose date you know, order in advance. And for the loss of a zone, don't rely on it at all: thousands of other customers order at the same moment, in the same two remaining zones. This capacity must already be running. AWS calls this [static stability](https://aws.amazon.com/builders-library/static-stability-using-availability-zones/).

The CPU is also only one possible signal. [Module 21](../21-production-engineering/09-capacity-and-cost.md) lets five rules compete, and each of them is blind to something.

### What it saves

One day with a peak of 2.5 times the average:

| | Machine-hours | Saved |
|---|---:|---:|
| Fixed for the peak, at 65% | 3,692 | |
| Autoscaled, target 80% | 1,223 | 67% |
| Autoscaled, target 65% | 1,496 | 59% |
| Autoscaled, target 50% | 1,934 | 48% |

Going from a target of 80% to 50% costs 19 percentage points of the saving, and still half of the machines are gone. Compare this with the 111 seconds above before you choose the "efficient" setting.

## What breaks this design?

- **Scaling the wrong thing.** The application grows from 20 to 90 instances, each with 20 connections. The database now has 1,800 connections, and becomes *slower* ([Module 08](../08-databases/10-connection-pooling.md)). Every autoscaler needs an upper limit that the next layer can bear.
- **The cost per request changes.** A release raises the CPU time from 6 to 8 ms, and the plan is wrong by a third. Compare the CPU time per request before and after each release. It is the best early warning that you can have.
- **The scaling metric falls when the service is broken.** If all requests fail quickly, the CPU is idle, and the autoscaler removes machines. Set a minimum, and don't scale down during errors.
- **The mix changes.** Twice as many searches cost more than twice as many page views. Plan with the cost of each kind.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/planlab      # less than 1 second, no server needed
```

Change the target of the shop from 60% to 80% and the number of zones to 2. Which of the changes costs more? Then give the autoscaler a window of 15 seconds instead of 60, and predict how much of the 111 seconds remains.

## Exercises

1. **Estimation.** A video service has 3 billion requests per day, 2 ms CPU each, a peak of 2.2, no events, 30% growth, 65% headroom, and four zones, one of which may fail. How many instances with 16 cores?
2. **Design.** Your start time is 180 seconds, and your load doubles at most within 5 minutes. Which target do you set, if it grows evenly? Check the answer with the rule above.
3. **Production.** Take a service of yours and fill in the chain with measured numbers. Which factor could you *not* justify?
4. **Communication.** Finance asks why the shop's machines are 5% busy. Answer in five sentences, with two alternatives and what each of them would risk.

## Common misconceptions

- **"We have autoscaling, so we don't need a plan."** You need one for the first minutes, for the loss of a zone, and for everything that doesn't scale.
- **"5% utilization is waste."** Only if you know which of the factors you would give up.
- **"N+1 means one more server."** It means one more *failure unit*. That may be a third of everything.
- **"Load tests show the capacity."** They show the capacity for the data, the mix and the cache state of the test.

## Interview perspective

"How many servers?" is asked in nearly every design interview, and most candidates divide and stop. Go through the chain aloud: average, peak, growth, headroom, failure. Say where each number would come from in reality. Then mention the resource that ends first, which is rarely the CPU of the application. The strongest sentence is often: "This reserve covers a doubling within one minute. Beyond that, we shed load."

## Solution to the prediction

On average, the shop needs **35 cores**. The plan in this chapter leads to 608, or **81 instances with 8 cores**. On an average day, they are **5%** busy, and 38% at the planned peak. If you left out the event or the zone, your number is lower, and that's fine, as long as you did it on purpose.

## Summary

Start with cores of work, and multiply by one factor at a time: peak, event, growth, headroom, failure. Each one has a source and an owner. Measure what one instance can do, with an open load and up to the point of failure, and check every resource that can end. An autoscaler follows slow changes and saves half of the machines or more, but it reacts late, and it can't see how large an overload is. Until new capacity is ready, the running machines have to be enough.

## Further reading

- [Horizontal Pod Autoscaling](https://kubernetes.io/docs/concepts/workloads/autoscaling/horizontal-pod-autoscale/) — Kubernetes (type: documentation). The formula, and the rules for pods that are not ready.
- [Static stability using Availability Zones](https://aws.amazon.com/builders-library/static-stability-using-availability-zones/) — Amazon Builders' Library (type: article). Why the reserve must already be running.
- [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), 2nd ed. — Brendan Gregg (type: book). Section 2.7 on capacity planning.
