---
title: "8.5 million computers in 78 minutes"
sidebar_label: Deployment strategies
description: "Eight ways to bring out a new version, six kinds of faults, and between 6 and 2 million failed requests. Why a canary without a comparison is theater, how many requests it needs until its silence means something, what Kubernetes calls 'successfully rolled out', and whether you need it."
---

# 8.5 million computers in 78 minutes

On July 19, 2024, at 04:09 UTC, the security company CrowdStrike published an update for Windows computers. Whoever loaded it crashed, started again, and crashed again. At 05:27, the update was [withdrawn](https://www.crowdstrike.com/en-us/blog/falcon-content-update-preliminary-post-incident-report/). By then, [8.5 million computers](https://blogs.microsoft.com/blog/2024/07/20/helping-our-customers-through-the-crowdstrike-outage/) were down, and many of them had to be repaired by hand, one at a time.

Did the company not know about careful releases? It did. Its *software* first goes to its own employees, then to a few customers who want to have it early, and then to everybody. Customers can even choose to stay one or two versions behind. But this update wasn't software. It was "content": a file with patterns, "not code or a kernel driver". And content went to everybody at once.

One of the six points in the [later investigation](https://www.crowdstrike.com/wp-content/uploads/2024/08/Channel-File-291-Incident-Root-Cause-Analysis-08.06.2024.pdf) is a single sentence: such files should be deployed in stages as well.

:::tip[Predict first]
2,000 requests per second, 100 instances. In the new version, 2% of all calls fail.

(a) You replace everything at once, or 25 instances at a time, and wait each time until the new ones are ready. How large is the difference in failed requests? (b) You give the new version 1% of the traffic for ten minutes and watch the error graph of the service. What does that change? (c) You have 4 instances in Kubernetes with the default settings, each at 80% load. What's the load of each one *during* an update?
:::

## Eight ways, six faults

`rolloutlab` brings a new version to 100 instances and counts how many requests fail until the old one is back. An alarm goes off if more than 1% of all requests fail over five minutes. Then a person needs ten minutes to look, to understand and to decide. If nobody notices anything, it stays like that for a day.

| | Doesn't start | 2% of calls fail | Errors 0.1 → 0.3% | Dies after 3 h | If 60% are new | Hurts the old |
|---|---:|---:|---:|---:|---:|---:|
| Everything at once | 1,988,000 | 39,800 | 346,000 | 704,000 | 586,000 | 60 |
| Rolling, 25% at a time | 0 | 36,200 | 345,000 | 634,000 | 514,000 | 3,700 |
| Blue/green | 0 | 36,400 | 346,000 | 619,000 | 544,000 | 0 |
| 1% for 10 min, one graph | 0 | 33,600 | 343,000 | 629,000 | 413,000 | 4,300 |
| 1% for 10 min, **compared** | 0 | **11** | **6** | 629,000 | 413,000 | 4,300 |
| 1, 5, 25, 50%, compared | 0 | 11 | 6 | 76,000 | 413,000 | 1,100 |
| … and back **by itself** | 0 | 10 | 8 | 14,000 | 54,000 | 1,100 |
| … and 4 hours at 5% | 0 | 11 | 6 | **310** | 54,000 | 1,100 |

(Medians of 400 runs. The way back takes 3 minutes, and with blue/green 10 seconds.)

**A rolling update protects you from one thing:** a version that doesn't start. "Ready" isn't "right". In the second column, it's hardly better than replacing everything at once, because it's finished after three minutes, and the alarm only comes later.

**Blue/green has the fastest way back.** Two complete fleets stand next to each other, and one switch decides which one gets the requests. But look at the numbers: 36,400 instead of 36,200. The way back took 3 minutes and takes 10 seconds now. The *ten minutes before it* have stayed.

**A canary that nobody compares is theater.** 1% of the traffic, 2% errors in it: that's 0.02% in the graph of the whole service. Nobody sees that. After ten minutes, the rollout continues, and everybody has the feeling of having been careful.

**Compared with the others, the same 1% finds the fault after 11 failed requests.** Not the step is what helps. It's the question "are the new ones worse than the old ones?", asked by a program, every ten seconds.

### What a small step can't see

The last three columns are faults that a small canary doesn't show, and each of them needs something else:

- **It takes time.** A leak that kills the process after three hours can't be seen in ten minutes. You need *one* step that lasts longer. It costs hours, and it turns 629,000 failed requests into 310.
- **It takes many.** The new version opens twice as many connections, and the database refuses them when 60% of the fleet is new. No comparison helps here, because the old instances suffer just as much. What helps is going back **without asking**: whoever changes something and gets an alarm in the next minutes goes back first and thinks afterwards.
- **Others suffer.** The new version writes something that the old one can't read. The errors are in the *old* instances, and the canary looks better than ever. So compare in both directions: "suspiciously good" is an alarm, too. [Chapter 3](./03-compatibility.md) is about this case.

And the price? A good version now takes 40 minutes instead of 3, or four and a half hours. And in 1 to 3% of all cases, the comparison stops a version that was fine. Somebody then has to look at it and start again. That's cheap.

## How large, and for how long?

The canary is silent. Does that mean that everything's fine, or that it hasn't seen enough? This can be calculated. If the usual error rate is *p* and you want to notice a rise to *q*, you need about

> (4 √p + 1.3 √q)² / (q − p)² requests on the new version

(4 standard deviations, so that there are few false alarms, and 1.3 so that you find it nine times out of ten. **[Approximation]**, for small error rates.) With 0.1% on an ordinary day:

| Errors rise to | Requests | 2,000/s, 1% of it | 50/s, 1% of it | 50/s, 25% of it |
|---|---:|---:|---:|---:|
| 0.15% | 124,000 | 2 h | **3 days** | 3 h |
| 0.2% | 34,000 | 28 min | **19 h** | 45 min |
| 0.3% | 9,600 | 8 min | 5 h | 13 min |
| 1% | 800 | 40 s | 27 min | 64 s |
| 5% | 70 | 3 s | 2 min | 5 s |

The right side matters more than the left one, because **most services have 50 requests per second, and not 2,000**. For them, "1% for ten minutes" is 300 requests. That finds a crash and nothing else. If your service is small, take a larger share or more time. The percentage in a blog post from a large company isn't a recommendation for you.

[Module 20](../20-system-design/16-notifications.md) had the same result for messages to people: 10,000 of them were a step that couldn't show anything.

## Compared with what?

"With the old instances" sounds obvious. Let's test it: we roll out *the same version again*, 200 times, and compare the response times. Each instance has a cache with 20,000 entries, which is empty after the start.

| The new one is compared with … | False alarms |
|---|---:|
| the old instances that have been running for days | **100%** |
| an old one, started at the same moment | **0%** |

In the first minute, the new instance needs 15.7 ms per request, the old one 8.4. After ten minutes, it's still 9.8. A new process is slower because it's *new*: empty cache, no open connections, a small heap.

So start *two* instances: one with the new version and one with the old. They're equally cold, get equally many requests, and differ only in the version. **[Common practice]** The guide for Netflix's tool says it in one sentence: compare the canary [with a baseline, and not with production](https://spinnaker.io/docs/guides/user/canary/best-practices/). Whoever leaves this out gets false alarms, raises the limits until there's silence, and then has a canary that never sings.

What should be compared? A few things that hurt users: errors, slow answers (p95), and one number from the business, such as orders per minute. Add memory and restarts for the long step. Twenty metrics find a difference in every rollout, by accident.

## What Kubernetes does of this

`k3slab` runs a real Kubernetes 1.37 in a container. The new version starts, says it's ready, and dies after ten seconds. 4 instances, 200 requests per second:

| Setting | Failed, of 6,400 | Kubernetes says |
|---|---:|---|
| the defaults | **1,590** | after 2 s: "successfully rolled out" |
| `minReadySeconds: 15` | 188 | it's still waiting |
| … and `maxUnavailable: 0` | 89 | it's still waiting |

"Successfully rolled out" after two seconds, and eight seconds later, all of them are dead. By default, an instance only has to be ready for *a moment* to count. Then the next old one goes. **[Guaranteed]** [`minReadySeconds`](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#min-ready-seconds) is the time that it has to survive first, and its default is 0. A single line in your manifest makes the difference between one dead instance and four.

Two more defaults that you should know:

**You lose capacity during the update.** `maxUnavailable` is 25%, [rounded down](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#max-unavailable). With 4 instances, that's one, so 3 have to carry the load of 4. If they were at 80%, they're now at **107%**. With 2 or 3 instances, it rounds to 0, and nothing happens. So the problem arrives on the day on which you add the fourth. Set it to 0, and let `maxSurge` add new ones first.

**It doesn't go back.** **[Guaranteed]** If a rollout is stuck, Kubernetes [reports it and does nothing](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment). Your pipeline has to wait for the result and call `kubectl rollout undo`.

And it doesn't know anything about *errors*. It sees processes, not answers. The upper half of the table above ends here. For the lower half, you need something that reads metrics: [Argo Rollouts](https://argo-rollouts.readthedocs.io/en/stable/features/analysis/), Flagger, or a program of your own with 150 lines. You'll write it in the [deployment pass](./12-project-deployment-pass.md).

## Do you need Kubernetes for this?

Write down what a careful rollout needs:

1. Both versions run at the same time.
2. Something in front of them can split the traffic.
3. An instance says when it's ready, and stops without losing anything ([Chapter 6](./06-graceful-shutdown.md)).
4. Something compares, and can go back.

Nothing in this list is called Kubernetes. Two containers and a proxy on one machine can do it. [Kamal](https://kamal-deploy.org/) does it in this way on ordinary servers, and so does a shell script with nginx and 60 lines.

| You have | Then this is enough |
|---|---|
| up to 5 services, one team, 2 or 3 machines | two versions behind a proxy, a script |
| a platform that does steps and the way back for you | use it, and test the way back |
| dozens of services, several teams, load that moves | Kubernetes, and somebody whose job it is |

What does it cost? An *empty* k3s, the smallest variant that I know, takes 400 MB of memory and 10% of one processor on my laptop. That's nothing for a server. The real price is another one: a second system that has to be updated three times a year, with rules of its own, like the four in this chapter. Pay it if you need what it's good at: many programs on many machines, and a description of the desired state in one place. Don't pay it for a rolling update.

## Which ways lead to your production?

Back to CrowdStrike. The process for software was good. The fault came in by the other door. So make a list of *all* the ways by which something in your production can change, and next to each one, whether it has steps, a comparison and a way back:

| Way | Typical state |
|---|---|
| New version of the program | steps, checks, a way back |
| Settings, flags | everywhere after five seconds ([Chapter 5](./05-flags-and-configuration.md)) |
| Data: rules, prices, block lists, models | "that's only data" |
| Schema of the database | once, for everybody ([Chapter 4](./04-online-migrations.md)) |
| Certificates, keys | at midnight, by a script ([Chapter 8](./08-secrets-and-certificates.md)) |
| Operating system, base image, managed database | whenever the provider thinks so |

**The fastest way usually has the fewest checks, and so it's also the most dangerous one.** You don't have to make it slow. Even one minute at 1% would have been enough here, because the computers crashed at once.

## What breaks this design?

- **It's night.** At 3 a.m., the canary gets 20 requests per minute and finds nothing. Count requests, and not minutes.
- **One customer makes 40% of the traffic,** and isn't among the 1%. Choose the canary so that every kind of customer is in it, or give the largest ones a step of their own.
- **Two rollouts at the same time.** Now each one is compared with a moving target, and nobody knows which one it was.
- **The emergency exit.** There's a way without steps, "only for emergencies". Look at how often it was used last month. If the normal way takes four hours, every fix is an emergency.
- **The forgotten canary.** It's been at 5% for three weeks. By now, the difference is no longer one version, but nine. A rollout needs an end date, after which it goes back by itself.
- **Going back isn't always safe.** If the new version has written data, then the old one may not be able to read it. [Chapter 7](./07-rollbacks.md) is about that.

## Experiment

```bash
cd projects/labs
# 10 seconds, a simulation
go run ./21-production-engineering/rolloutlab
# 1 minute, needs Docker
go run ./21-production-engineering/k3slab rollout
```

1. In `rolloutlab`, set `rate` to 50. Which lines of the table collapse, and why? Then change the first step until they work again.
2. `limit` is 4 standard deviations. Set it to 3 and to 6. What happens to the false alarms, and to the first two faults?
3. In `k3slab`, let the version die after 20 seconds instead of 10 (`DIE_AFTER`), and keep `minReadySeconds: 15`. Predict first. What does this say about how to choose the number?

## Exercises

1. **Calculation.** Your service has 120 requests per second and an error rate of 0.2%. You want to notice a rise to 0.5%. How many requests do you need, and how long does it take at 10%? The team wants to be done in 15 minutes. What do you suggest?
2. **Design.** Write down the plan for a rollout as a table: share, duration, what's compared with what, what stops it. For (a) an internal tool with 5 requests per minute, (b) the payment service, (c) an app on phones, which you can't take back.
3. **Incident.** The canary ran for an hour, all green. Two minutes after 100%, the database refuses connections. Explain it with numbers: 40 instances, 10 connections each in the old version, 25 in the new one, and at most 800 at the database. At which share does it fail? What would have warned you?
4. **Decision.** A colleague wants to move your three services from two virtual machines to Kubernetes, "because of zero-downtime deployments". Write five sentences for or against it. Which question would you ask first?

## Common misconceptions

- **"We have rolling updates, so our deployments are safe."** They're safe from versions that don't start.
- **"The canary was green."** For how many requests? For fewer than a few thousand, that sentence says little.
- **"Blue/green is the best way, because you can go back at once."** You can, as soon as you've noticed. That's the part that takes ten minutes.
- **"Kubernetes rolls back if something's wrong."** It waits. Forever, if you let it.

## Interview perspective

"How do you deploy without downtime?" A weak answer is "blue/green". A strong one begins with the faults: "Which fault do I want to notice, and how many requests do I need for that?" Then the plan: one instance with the new version and one *fresh* one with the old, compared by a program, one longer step for slow faults, and back without asking if there's an alarm. Say what each part needs: both versions have to be able to run at the same time, so the data must fit both. If you're asked about Kubernetes, name the two settings, `minReadySeconds` and `maxUnavailable`, and say that it never goes back by itself.

## Solution to the prediction

(a) **Hardly any**: 39,800 against 36,200. (b) **Hardly anything**: 33,600. As soon as you *compare* the 1% with the others, it's 11. (c) **107%**, because one of the four may be missing.

## Summary

A small first step only helps if somebody compares, with an instance that's just as fresh, and if it sees enough requests to say something. For most services, 1% isn't enough. Some faults need time, some need many instances, and some only show up in others. For the rest, there's going back without asking. Kubernetes gives you steps, but its defaults call a version successful that lives for ten seconds. And every way into production needs steps, also the ones that carry "only data".

## Further reading

- [Automating safe, hands-off deployments](https://aws.amazon.com/builders-library/automating-safe-hands-off-deployments/) — AWS Builders' Library (type: article). How one of the largest operators spaces its steps, from one box to waves of regions.
- [Canarying Releases](https://sre.google/workbook/canarying-releases/) — Google, SRE workbook, chapter 16 (type: book). Choosing metrics, and why comparing with "before" is risky.
- [Canary best practices](https://spinnaker.io/docs/guides/user/canary/best-practices/) — Spinnaker (type: guide). Short, and everything in it was learned the hard way.
- [Root cause analysis of Channel File 291](https://www.crowdstrike.com/wp-content/uploads/2024/08/Channel-File-291-Incident-Root-Cause-Analysis-08.06.2024.pdf) — CrowdStrike, 2024 (type: report). 21 fields were promised and 20 delivered, and six safety nets had a hole at the same place.
