---
title: "The network was slow, so the autoscaler took away the servers"
sidebar_label: Capacity, autoscaling, cost
description: "On the first working day of 2021, Slack's autoscaler first removed servers and then ordered 1,200 in 14 minutes. Five rules for scaling in six situations, and why none is right in all of them; why more servers at once can mean fewer that work; what a day costs; and which line of the bill is the largest at ten times the load."
---

# The network was slow, so the autoscaler took away the servers

Monday, January 4, 2021, was the first working day of the year. In the morning, everybody opened Slack at the same time, and [one of the network hubs](https://slack.engineering/slacks-outage-on-january-4th-2021/) between Slack's servers was overloaded.

So requests had to wait. A thread that waits needs no CPU. The CPU usage fell, and the autoscaler did what it was built for: it removed servers. Some engineers were just looking for the mistake on exactly these machines, and lost their connection.

Shortly after, the second signal rose: the share of busy threads. Now the autoscaler wanted more, and quickly: **1,200 servers in 14 minutes**. The service that sets up new servers couldn't do that. It ran into its limit for open files and into a limit at AWS. Most new servers were never finished, but they counted, and so the maximum was reached with machines that did nothing. The dashboards were gone, too. They were behind the same network.

At each step, the autoscaler followed its rules exactly.

:::tip[Predict first]
(a) The network becomes slow, and each request waits ten times as long. What does an autoscaler do that looks at the CPU? And one that looks at busy workers? (b) You need 600 new servers. The service that sets them up can do 60 at a time, in one minute, and a server that isn't ready after five minutes gives up. You order all 600 at once, or 60 per minute. How many are ready after ten minutes? (c) Your system has to carry ten times the load. Which line of the bill becomes the largest: servers, database, logs?
:::

[Module 10](../10-scalability/02-capacity-planning.md#what-an-autoscaler-can-do) has shown how an autoscaler calculates, and why it's always late. This chapter asks *what it should look at*, and what all of this costs.

## What does the signal measure?

`scalelab` plays a service with ten instances and 600 requests per second, using the rules of the [autoscaler in Kubernetes](https://kubernetes.io/docs/concepts/workloads/autoscaling/horizontal-pod-autoscale/): a decision every 15 seconds, no change below 10% difference, and when shrinking, the highest value of the last five minutes. A new instance is ready after 90 seconds. The table shows how many requests fail within 25 minutes:

| Rule | Load × 3, slowly | Load × 2, in a minute | Network slow | Database can do half | Release needs 2 × CPU |
|---|---:|---:|---:|---:|---:|
| No autoscaler | 19.6% | 14.2% | 29.5% | 19.9% | 13.2% |
| CPU at 60% | 0% | 0.6% | **38.0%** | 21.0% | 1.0% |
| CPU, or busy workers | 0% | 0.6% | 11.2% | **29.0%** | 1.0% |
| 60 requests/s for each | 0% | 0.6% | 29.5% | 19.9% | **13.2%** |
| CPU, or requests | 0% | 0.6% | 29.5% | 19.9% | 1.0% |

In the first two columns, all of them are good. That's the situation for which autoscalers are built and tested: more users. The other three are the ones in which you'll meet them at night.

**CPU measures work, and is blind to waiting.** When the network is slow, the number of instances falls from 10 to 3, and the result is *worse than without an autoscaler*. This is Slack's morning.

**Busy workers measure crowding, and are blind to its reason.** If the requests wait for the network, more instances help: they can wait for more at the same time. If they wait for a database that's at its limit, 60 instances send more questions than it can answer in time, and more requests fail than with 10. The signal looks exactly the same in both cases.

**Requests per second measure what's coming in, and are blind to what it costs.** The rule is the calmest of all. It doesn't react to any disturbance, neither wrongly nor rightly. And a release that needs twice the CPU is invisible to it.

So no signal is the right one. That's why you combine them, and Kubernetes has a good rule for that: it calculates a number for each signal and takes the *largest*. **[Guaranteed]**

### And after the outage?

There's a sixth situation. The database is gone for ten minutes, and each request fails at once. That costs next to nothing:

| Rule | Instances at the end of the outage | Fail after the database is back |
|---|---:|---:|
| CPU at 60%, at least 3 | 3 | **12.1%** |
| CPU at 60%, at least 10 | 10 | 0% |
| CPU, or requests | 10 | 0% |

The autoscaler has used the outage to save money. When the database comes back, all users do, too, and find three instances. That's a second outage, and you made it yourself.

### Four rules

1. **Grow if one signal wants it. Shrink only if all of them agree, and slowly:** a tenth per minute, for example. One server too many costs cents.
2. **The minimum is what you need on a normal day without an autoscaler.** Not 1, and not 3 because it looks good. In the lab, this line alone repairs the last table.
3. **The maximum is what the next layer can bear** ([Module 10](../10-scalability/02-capacity-planning.md#what-breaks-this-design)). Reaching it is an alarm.
4. **Have a switch that stops it.** "Stay at the number that you have now." Slack's team needed it that morning, and you'll need it in your next incident.

With all three signals, a maximum of 30 and slow shrinking, the lab's service fails in none of the six situations more often than without an autoscaler, and in four of them much less. More isn't possible: when the database can only do half, no number of servers is right.

## 600 servers at once

A new server isn't there because you've ordered it. Somebody has to give it an image, a name, its secrets and a place in the load balancer. This somebody has a limit, and nobody knows it, because it's never reached. In the lab, it's 60 at a time:

| 600 are needed, at most 800 are allowed | Ready after 10 min | Ready after 20 min | Broken |
|---|---:|---:|---:|
| All at once | 200 | 200 | 600 |
| 200 per minute | 200 | 200 | 600 |
| 60 per minute | **600** | 600 | 0 |

**Whoever orders more gets less.** 600 servers share what's enough for 60. Each one needs ten minutes instead of one, gives up after five, and all the work that was done for it is lost. The autoscaler sees "still too few" and orders the next ones. This is the collapse from [Module 10](../10-scalability/11-metastable-failures.md), only this time, the requests are servers.

And a higher maximum doesn't help. With 2,000 allowed, *none* is ready after ten minutes, and 1,800 are broken.

So limit the speed, not only the number. And practice it: **how long does it take from zero to a normal day?** Try it once in a test environment with the real number of instances. Hardly anybody knows the answer without trying, and you need it for the next chapter as well.

## What does a day cost?

A service needs 20 servers' worth of work at night and 100 in the evening, and each may be 70% busy. The prices are examples in the usual proportions **[Approximation]**: 10 cents per hour on demand, 6.5 with a contract for a year or more, 3.5 for *spot* machines that can be taken away with [two minutes' notice](./06-graceful-shutdown.md).

| Way | Per day |
|---|---:|
| Enough for the peak, all day | $343 |
| … with a contract | $223 |
| Autoscaled, on demand | $206 |
| A contract for 57, the rest autoscaled | $172 |
| … and half of the rest is spot | **$145** |

Look at lines two and three. A signature on a contract saves nearly as much as an autoscaler, and it never fails at night. If your day is flatter than this one, it even saves more.

The rule for the contract is simple: it's worth it for a server that runs *for a larger share of the time than the price you pay*. With 6.5 instead of 10 cents, that's 65% of the day, 16 hours. The lab tries all numbers and finds 57 servers, which are needed for 17 hours.

But be careful with **the reserve for a lost zone**. On a cost report, it looks exactly like waste: a third of the machines, hardly busy. Write next to it what it's for, or somebody will save it.

## And with ten times the load?

The answer "ten times as much" is wrong in both directions. Go through the bill and ask of each line: **what does it grow with?** The lab does it for a small system with seven services and 1,000 requests per second. The prices are AWS list prices as in [Module 20](../20-system-design/02-building-blocks.md#the-bill-at-three-sizes), the rest are assumptions that you find at the top of the function:

| Dollars per month | Grows with | Today | × 10 | × 10, after 3 years | … changed |
|---|---|---:|---:|---:|---:|
| Servers | requests | 741 | 3,705 | 3,705 | 3,705 |
| Database, a pair | in steps | 1,396 | 5,584 | 5,584 | 5,584 |
| Test environments | nothing | 704 | 704 | 704 | 704 |
| Events, kept forever | **requests × time** | 725 | 725 | **22,485** | 3,881 |
| Traffic between zones | requests × calls | 841 | 8,410 | 8,410 | 841 |
| Logs | requests × lines | 1,577 | **15,768** | **15,768** | 1,577 |
| **Together** | | **5,984** | **34,896** | **56,656** | **16,291** |
| Per million requests | | 2.28 | 1.33 | 2.16 | 0.62 |

- **The servers are 7% of the bill in the end.** It's tempting to start saving there, because servers are what you know.
- **The most dangerous line doesn't show up in the estimate at all.** "Kept forever" costs nothing extra on the day of the growth. It's the largest line three years later, though the load hasn't changed.
- **The last column has three changes:** only one of ten successful requests is logged, calls stay in their zone, and events older than three months go to object storage. Not one of them makes the program faster. Together, they save 71%.

Such a table takes an hour, and it belongs into each design. And it has an owner: the team that writes the log lines should also be the one that sees what they cost.

### A number that you can watch

A bill of $16,291 is neither good nor bad. "**62 cents per million requests**" is a number that you can compare: with last month, with the last release, with the price that your customers pay. Take a unit that people understand (an order, a message, a customer per month), and draw it like a latency. If it jumps after a release, then somebody has built a loop. You find out in one day and not on the invoice.

## What breaks this design?

- **"Percent" of what?** In Kubernetes, 60% CPU means 60% of what the instance has *requested*. **[Guaranteed]** If somebody halves the request to save money, all instances are suddenly twice as busy, and the autoscaler doubles their number.
- **Two controllers for the same number.** One changes the size of the instances according to CPU, and the other their number, also according to CPU. The documentation [warns against it](https://github.com/kubernetes/autoscaler/blob/master/vertical-pod-autoscaler/docs/known-limitations.md).
- **A deployment looks like load.** New instances are busy at first because they start and fill their caches. The autoscaler adds more, which also start.
- **A limit at the provider.** 1,000 machines per account, for example. You read about it on the day on which you need them. Find it out today, and ask for more.
- **The signal itself is gone.** The metrics are behind the network that's broken. What does your autoscaler do without numbers? Kubernetes then doesn't shrink, and that's right. Yours?

## Experiment

```bash
cd projects/labs
# calculation only, at once
go run ./21-production-engineering/scalelab
```

1. Set `ready` to 20 seconds. Which columns get better, and which don't? One value becomes *worse*. Why?
2. In `servers`, give a new server 900 seconds before it gives up. What does the first line of the table show now? What do you learn from that about time limits?
3. Put a system of yours into `tenfold`. Which line is the largest, today and after three years?

## Exercises

1. **Incident.** 9:02: the payment provider answers in 8 seconds instead of 0.2. 9:04: the autoscaler goes from 20 to 60 instances. 9:06: the database refuses new connections. Now browsing doesn't work either. Explain the chain. Which two settings would have stopped it?
2. **Choice of a signal.** For each: (a) resizing pictures, (b) a gateway that only passes requests on, (c) workers that take jobs from a queue and promise a result within ten minutes. Which signal, and what is it blind to?
3. **Calculation.** A contract costs 60% of the normal price. Your service needs 40 servers from 8:00 to 20:00 and 15 for the rest of the day. For how many do you sign? How much do you save per day compared to autoscaling alone, at $0.10 per hour?
4. **A conversation.** "We're only 35% busy. Halve the servers." Write an answer in five sentences: what the reserve is for, what it costs per month, what happens without it, and a cheaper alternative.

## Common misconceptions

- **"Autoscaling makes us resilient."** It helps against more users. Against a slow dependency, it can make things worse.
- **"A higher maximum is safer."** Only if everything behind it can carry it.
- **"Our costs are the servers."** Look at logs, traffic and stored data first.
- **"Cost is a topic for finance."** It's a property of the design, like latency.

## Interview perspective

"How would you scale this?" is often answered with "autoscaling on CPU". Say what CPU is blind to, name a second signal, and give the minimum and maximum a reason. If the interviewer asks about costs, don't guess a sum. Go through the lines and say what each one grows with. The sentence "the servers will be a small part, but we keep every event forever" shows more experience than any price that you know by heart.

## Solution to the prediction

(a) By CPU, it **removes** instances, from 10 down to 3, and 38% of the requests fail. By busy workers, it adds some, up to 60, and that helps here. It would do the same if the database were overloaded, and harm. (b) **200 against 600.** (c) **Logs**, right away. And three years later, the data that you never delete.

## Summary

CPU measures work, busy workers measure crowding, requests measure demand, and each is blind to something. Take the largest of several, shrink slowly, and never below a normal day. New servers need somebody who prepares them, and too many orders at once end in none. A contract for the servers that always run saves about as much as an autoscaler. At ten times the load, ask of each line what it grows with. Logs, traffic and data that's kept forever overtake the servers. And divide the bill by something that people understand, then watch that number.

## Further reading

- [Slack's Outage on January 4th 2021](https://slack.engineering/slacks-outage-on-january-4th-2021/) — Laura Nolan (type: incident report). How several correct reactions become one long outage.
- [Horizontal Pod Autoscaling](https://kubernetes.io/docs/concepts/workloads/autoscaling/horizontal-pod-autoscale/) — Kubernetes (type: documentation). Read "Algorithm details" and "Configurable scaling behavior" completely, once.
- [Unit Economics](https://www.finops.org/framework/capabilities/unit-economics/) — FinOps Foundation (type: framework). How to find the unit by which you divide the bill.
