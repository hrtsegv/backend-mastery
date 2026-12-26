---
title: "One of ten servers died, and a minute later there were none"
sidebar_label: Cascading failures
description: "How the loss of one server spreads to the other nine: load, queues, health checks and restarts, second by second. Which measure stops it at which load, why a limit on removals alone isn't enough, and how to switch on a system again from zero."
---

# One of ten servers died, and a minute later there were none

*This story is constructed. The numbers are simulated below.*

Ten servers, each busy at 95%. "Well used", says the monthly report. At 14:00, a power supply fails. Nine servers are left, and the work of ten.

At 14:01, no server gets requests any more. At 14:15, the other nine are still being restarted, again and again. Nothing was ever wrong with them.

:::tip[Predict first]
Ten servers, one dies. The others are healthy, the health checks work, and hanging processes are restarted automatically. Up to which load (in % of what ten servers can do) does the system survive this? And at 95%, what helps: a rule that at most 20% of the servers may be taken out by the health checks?
:::

## Four good ideas that kill each other

[Module 10](../10-scalability/11-metastable-failures.md) showed a system that is kept down by its own clients' retries. Here there's *no* retry at all at first. What keeps it down is the platform that's supposed to protect it.

`cascadelab` simulates ten servers with 8 workers each, 1,600 requests/s in total. A health check runs every 5 seconds. After 2 failures, the server gets no requests, and after 6 it's restarted, which takes 30 to 40 seconds. At second 60, one dies. The load is 95%:

| Second | Answered | Get requests | Running | Longest queue | Restarts so far |
|---:|---:|---:|---:|---:|---:|
| 50 | 1,475/s | 10 | 10 | 0.3 s | 0 |
| 65 | 1,285/s | 9 | 9 | 1.2 s | 0 |
| 80 | 170/s | **5** | **9** | 3.5 s | 0 |
| 100 | **0/s** | 3 | 9 | 14.3 s | 0 |
| 120 | 0/s | **0** | 9 | – | 0 |
| 130 | 339/s | 7 | 8 | 17.4 s | 1 |
| 240 | 0/s | 1 | 5 | 28.8 s | 7 |
| 400 | 32/s | 2 | 4 | 57.2 s | 28 |
| 899 | 153/s | 2 | 4 | 51.1 s | **93** |

Read it as a chain of reasonable decisions:

1. **Second 65.** Nine servers have to do 1,520/s and can do 1,440. The queues grow slowly.
2. **Second 80.** The health check waits in the same queue, and gets no answer within a second. Four servers are taken out. *All nine are healthy.*
3. **Second 100.** Three servers get the load of ten, and answer nothing in time any more.
4. **Second 120.** The balancer has nobody left. Now the queues empty themselves, all are healthy again, and get the full load at the same moment. It starts from the beginning.
5. **From second 130.** The restarts begin. Now servers are really missing.

A missing 5% has become a missing 100%. And it's stable: at second 899, there are still only 2 of 10 in use, after 93 restarts.

## At which load, and what stops it?

The same death, at different loads, 10 to 14 minutes later:

| Share of the users who get an answer | 60–85% | 90% | 95% |
|---|---:|---:|---:|
| As described | 100% | **2%** | **2%** |
| … and clients try 3 times | 100% | 2% | 2% |
| 3 attempts, at most 40 waiting per server | 100% | 93% | 81% |
| … and the checks don't wait in the queue | 100% | **100%** | **94%** |
| As described, but at most 20% may be out | 100% | **4%** | **1%** |

**There's no gentle slope.** At 85%, nobody notices the death. At 90%, everything is gone. The border is where nine servers can no longer carry the load: 90%. Below it, the system has reserves for one death, and above it there's none for anything.

That's the most important line of the chapter, and it contains no technology: **if you want to survive the loss of one of n servers, the load must stay clearly below (n−1)/n.** With ten servers, that's 90%, with three (or three zones) it's 67%. An alert on "less reserve than one zone" is worth more than all the rest ([Module 10](../10-scalability/02-capacity-planning.md)).

**A short queue does most of the work.** Whoever has to wait for longer than a client waits is refused at once. The servers then do useful work at their limit, and 81 to 93% are served instead of 2%. The missing share is roughly what's really missing.

**Checks through a door of their own** bring the rest. "I'm fully occupied" isn't "I'm sick".

**The limit of 20% helps hardly at all,** and that was a surprise for me. It prevents servers from being taken away. But the queue is still endless, so all nine are working on requests whose clients have already gone. It protects against *one* mechanism, and the overload finds the other.

And retries don't matter in this table, because the system is already dead without them. They matter in the next one.

## Switching it on again

All ten are off, for example after a power failure. Outside, 70% of the normal maximum is waiting. The servers need 30 to 60 seconds to start, each a different time:

| Procedure | Answered after 15 min | Normal at |
|---|---:|---:|
| Each gets requests as soon as it's ready | 100% | 80 s |
| **… and clients try 3 times** | **2%** | **never** |
| Wait until 8 are ready, then all together | 100% | 70 s |
| 10% at the edge for 2 min, then 10% more every 20 s | 100% | 300 s |
| Short queues, checks with their own door | 100% | 60 s |

The first server to be ready receives the load of all ten. With retries, it's three times as much. It drowns, is taken out, and the second one is next. This is why "just start it again" often fails for hours, and it's a reason for some of the longest outages:

- AWS Kinesis, 2020: the servers could only be restarted at a rate of [a few hundred per hour](https://aws.amazon.com/message/11201/), out of many thousands. Any faster, and the new ones would have competed for the same resources as the requests.
- Google Cloud, 2025: the program was repaired within 40 minutes. But in the largest region, all instances started at once and overloaded the database behind them, [without random pauses](https://status.cloud.google.com/incidents/ow5i3PPK96RduMcb1SsW). There, it took until 2 h 40 min.

**The slowest row is often the right one.** Letting in 10% and then more takes five minutes and assumes *nothing*: not that queues are short, not that caches are warm, not that you've understood the cause. The other rows are only faster if everything is as you think.

The simulation leaves out one thing: caches. An empty cache makes each request more expensive, so that servers which can carry 100% in normal operation only manage 30% now. Then the ramp isn't only the careful way but the only one.

## How failures spread

Load is one of the ways. If you're looking for the next cascade in your system, go through all of them:

| Way | Example | What stops it |
|---|---|---|
| **Load** moves to the survivors | this chapter | reserves, short queues, load shedding |
| **Waiting** moves upwards | the silent review service | timeouts, limits ([Chapter 5](./05-breakers-and-bulkheads.md)) |
| **Retries** multiply it downwards | 72 calls per click | one layer, budgets ([Chapter 4](./04-timeouts-across-the-graph.md)) |
| **Automatic repair** removes healthy parts | health checks, autoscalers | an upper limit, per time |
| **The same poison** hits one after the other | a request that crashes the server is retried on the next | limit attempts, put it aside, limits for input |
| **The same change** reaches everybody | settings within seconds | steps ([Chapter 3](./03-failure-domains.md)) |
| **People** | everybody opens the dashboard, and the database behind it dies | a system for observing that doesn't depend on the observed one |

The fourth line deserves a rule: **no automatic system may remove more than x% within y minutes.** Above that, it stops and calls a person. After the outage in October 2025, AWS announced exactly this limit for its load balancers. A machine that repairs one server is useful. One that "repairs" half of all servers has misunderstood something.

The fifth line is the nastiest. A queue consumer (P2.7) crashes on a certain message. The message becomes visible again, the next consumer takes it, and also crashes. Ten consumers, ten seconds. That's why a queue counts attempts *before* it hands out the message, and not afterwards.

## What breaks this design?

- **The reserve is used up.** It's there in January, and in November, somebody has "optimized" it. So measure it: once a month, take one server out on purpose, at the busiest time ([Chapter 10](./10-chaos-experiments.md)).
- **The autoscaler is slower than the cascade.** Here, 20 seconds passed between the death and the collapse. A new server needs a minute. Scaling helps against growth, and not against a loss.
- **Refusing needs capacity too.** If 90% are to be refused, the refusal has to be cheap, and happen at the edge ([Module 10](../10-scalability/10-admission-control.md#a-refusal-has-a-price)).
- **The edge has no switch.** "Let in 10%" is a good plan, if somebody can do it within a minute and has done it before.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/cascadelab            # 10 seconds
go run ./17-reliability/cascadelab -seed 3    # another day
```

1. Set `Every` to 1: the checks notice a dead server five times faster. Predict whether this makes the 90% column better or worse.
2. Use 100 servers instead of 10, with the same share of load. At which load does it collapse now, if one dies? And if 10 die?
3. Combine "at most 20% may be out" with "at most 40 waiting". Is that enough without the separate door?

## Exercises

1. **Calculation.** Three zones, 12 servers each, at most 200 requests/s per server. How many requests per second may arrive so that you survive the loss of one zone? And if one more server is always being deployed in each zone?
2. **Design.** Write the runbook "Everything is off, and we switch it on again" for P3.1 or P2.7. Which step needs which switch? Do you have it?
3. **Debugging.** A graph shows: the number of healthy servers goes up and down in waves, every 30 to 40 seconds, and no deployment is running. What's going on, and what do you do first?
4. **Design review.** "We run at 90% CPU, because the autoscaler adds servers within 90 seconds." Your answer?

## Common misconceptions

- **"One of ten is 10% less."** At 85% load, it's nothing, and at 90% it's everything.
- **"More servers stop a cascade."** If they come after the collapse, they're the next ones to be flooded.
- **"The health checks remove the sick ones."** In an overload, they remove those that work the most.
- **"After a restart, everything's back to normal."** Empty caches, all connections at once, and the whole crowd at the door.

## Interview perspective

"What happens if one server fails?" The weak answer: "The balancer sends the requests to the others." Continue the sentence: *and what's the load there then?* Calculate (n−1)/n, and explain what happens above that. Then name the automatic systems in your design and ask of each one: what's the most it can break? And if you can describe the way back from zero, step by step, you're better prepared than most teams.

## Solution to the prediction

Up to **85%**, nobody notices anything. At 90%, only 2% of the users got an answer. The border is what nine servers can carry. The rule "at most 20% may be out" **doesn't help** at 95%: 1% instead of 2%. It keeps the servers in, but these work through endless queues for clients who have gone. Only a limit for the queue, together with checks that don't wait in it, leads to 94%.

## Summary

In a cascade, the reaction to a fault is larger than the fault. Lost servers move load to the others, full queues look like illness, and automatic repair removes the rest. The first protection is a reserve: stay below (n−1)/n. Then short queues, checks through their own door, and an upper limit for everything that removes capacity automatically. For the way back, you need a switch at the edge: let in a little, wait, and then more.

## Further reading

- [Addressing Cascading Failures](https://sre.google/sre-book/addressing-cascading-failures/) — Mike Ulrich, Site Reliability Engineering (type: book). The standard chapter, including tests for how a service behaves beyond its limit.
- [Summary of the Amazon Kinesis Event](https://aws.amazon.com/message/11201/) — AWS, November 2020 (type: postmortem). A limit of the operating system, and a restart that took most of a day.
- [Multiple GCP products experienced Service issues](https://status.cloud.google.com/incidents/ow5i3PPK96RduMcb1SsW) — Google Cloud, June 2025 (type: postmortem). A quick repair and a slow recovery.
