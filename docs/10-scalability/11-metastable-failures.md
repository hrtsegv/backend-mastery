---
title: "The cause is gone, and the outage stays"
sidebar_label: Metastable failures
description: "Why a system can stay down after its trigger has disappeared: retries as a sustaining loop, hidden capacity as one multiplication, which designs recover and which interventions work, measured in a simulation, and questions to ask at 10× and 100×."
---

# The cause is gone, and the outage stays

At 14:00, a network problem slows a service down to a tenth of its speed. At 14:00:10, the network is repaired. Ten seconds. At 14:05, the service is running at full speed, 1,000 requests per second, and **not one of its users gets an answer**. No component is broken. If you compared the service with its healthy self of 13:59, you would find the same version, the same machines and the same number of users. And it will stay like this until somebody intervenes.

:::tip[Predict first]
A service can do 1,000 requests per second. Its clients try up to three times, with a timeout of one second. Up to which normal load does the system recover from *every* disturbance by itself: 900, 700, or 330 requests per second? Then: the system at 700 is stuck. Somebody restarts the service and throws away all waiting work. Does that help?
:::

## Anatomy

[Module 09](../09-caching/07-load-bearing-caches.md) showed the first example, a cache that can't fill itself any more. The general pattern is called a **metastable failure**, and it has three parts:

1. **A vulnerable state.** The system works well, but only because it isn't disturbed. Everything is green.
2. **A trigger.** A burst, a slow disk, a deployment, a lost node. Often it is small and short.
3. **A sustaining effect.** A loop that keeps the overload alive after the trigger has gone.

```mermaid
stateDiagram-v2
    Stable: Stable<br/>recovers by itself
    Vulnerable: Vulnerable<br/>looks healthy
    Stuck: Metastable failure<br/>busy, nothing useful
    Stable --> Vulnerable: load grows
    Vulnerable --> Stable: load falls
    Vulnerable --> Stuck: trigger
    Stuck --> Stuck: retries keep the queue full
    Stuck --> Stable: load is cut and the queue emptied
```

An investigation of [22 such failures at 11 organizations](https://www.usenix.org/conference/osdi22/presentation/huang-lexiang) found that at least 4 of the 15 major outages of AWS in a decade were of this kind. In more than half of the cases studied, the loop was the same: **retries**.

## The loop, second by second

The service can do 1,000 per second. 700 arrive. A client waits for one second, and tries up to three times. From second 20 to 30, only a tenth of the capacity is there:

| Second | 10 | 21 | 25 | 29 | 31 | 35 | 60 | 299 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Attempts sent | 667 | 1,361 | 1,973 | 1,954 | 2,022 | 2,049 | 2,080 | 2,088 |
| **Answered in time** | 666 | 18 | 0 | 0 | **0** | **0** | **0** | **0** |
| Finished for nobody | 0 | 76 | 83 | 104 | 957 | 988 | 954 | 1,055 |

From second 31 on, the service completes 1,000 requests per second again. All of them have been waiting for more than a second. Their callers have given up and sent a new attempt, which is now at the end of the queue. So 700 users cause 2,100 attempts per second. More than 1,000 can't be done, the queue grows, and the wait gets longer. *Nothing in this loop needs the network problem any more.*

The dashboard of the service shows a high throughput, no errors, and a CPU at 100%. The conclusion is obvious and wrong: "too much traffic, we need more machines."

## Hidden capacity is one multiplication

At which load does this happen? Seconds until everything is normal again after a trigger of a certain length. "Stuck" means that after five more minutes the queue is still growing:

| Normal load | 1 s | 2 s | 5 s | 10 s | 30 s | 120 s |
|---|---:|---:|---:|---:|---:|---:|
| *One attempt* | | | | | | |
| 300/s | 0 | 0 | 1 | 2 | 8 | 34 |
| 500/s | 0 | 1 | 3 | 7 | 23 | 95 |
| 700/s | 0 | 2 | 8 | 20 | 58 | 241 |
| 900/s | 0 | 7 | 33 | 69 | 223 | more than 300 |
| *Three attempts* | | | | | | |
| 300/s | 0 | 0 | 21 | 55 | 226 | more than 300 |
| 400/s | 0 | 1 | **stuck** | stuck | stuck | stuck |
| 500/s | 0 | **stuck** | stuck | stuck | stuck | stuck |
| 700/s | 0 | **stuck** | stuck | stuck | stuck | stuck |
| 900/s | 0 | **stuck** | stuck | stuck | stuck | stuck |

Without retries, the system always recovers. It takes a while, because the backlog has to be worked off with the capacity that is left over, and this time is predictable.

With three attempts, there is an edge between 300 and 400. It isn't a coincidence:

> The system recovers by itself if **normal load × highest number of attempts < capacity**.

700 × 3 = 2,100 > 1,000. 300 × 3 = 900 < 1,000. So the **hidden capacity** of this system is 1,000 / 3 = 333 requests per second. Above that, it is in the vulnerable state, and the load only decides how small the trigger may be: one second is survived everywhere, two seconds are too much from 500 on.

Now look at real systems. "70% utilization" sounds like a comfortable reserve. With three attempts, everything above 33% is vulnerable. And attempts multiply across layers. If the app, the gateway and the service each try three times, then the highest factor is 3 × 3 × 3 = **27**, and the hidden capacity is less than 4%.

Nobody runs a service at 4%. So the solution can't be a larger reserve. It has to be a smaller factor.

## Which designs recover?

Now a trigger of two minutes, at 700 requests per second, with different designs:

| Design (each with up to 3 attempts) | Normal again after | Answered during the trouble | Attempts per request |
|---|---:|---:|---:|
| No pause between attempts | **stuck** | 0/s | 3.00 |
| Pauses of 2 s on average, random | **stuck** | 0/s | 3.00 |
| Retry budget of 10% | more than 300 s | 0/s | 1.10 |
| Server leaves out expired requests | **stuck** | 1/s | 3.00 |
| ... also those with less than 100 ms left | **0 s** | 63/s | 2.91 |
| At most 100 requests waiting | **0 s** | 25/s | 2.96 |
| Budget, expired ones left out, at most 100 waiting | **0 s** | 45/s | 1.10 |

**Backoff alone doesn't help.** That is the most important line, because "exponential backoff with jitter" is the standard answer. A pause distributes the attempts over time, and so it helps against a *short* disturbance and against synchronized clients. But in a permanent state, 700 users who each try three times are 2,100 attempts per second, whatever the pauses are. Backoff changes *when*, not *how many*.

**The retry budget breaks the loop**, and the queue gets shorter after the trigger. A client may add at most 10% of retries to its normal requests ([Module 06](../06-go-production/10-client-resilience.md)). 700 × 1.1 = 770 < 1,000. But the two minutes left a backlog of more than 80,000 requests, and working it off, one useless request after the other, takes longer than five minutes.

**A short queue removes the backlog.** No request waits for more than a tenth of a second, so what is finished is also useful. Then retries *succeed*, and stop by themselves.

**The last line is the design to build**: a budget at the client, a short queue and a deadline check at the server. Each part protects against the failure of the others. You don't control all clients, for example, and a new team will forget the budget. You do control the entrance of your own service ([Chapter 10](./10-admission-control.md)).

More rules for retries:

- **At one layer only**, the one closest to the failure or the one closest to the user. All others pass the error on.
- **Say when it is pointless.** An answer such as "overloaded, don't retry" (gRPC has [server pushback](https://github.com/grpc/proposal/blob/master/A6-client-retries.md#pushback)) stops the layers above.
- **Only what can be repeated safely** ([idempotent operations](../06-go-production/10-client-resilience.md)).

## Getting out

The system with the first design is stuck. Two minutes after the trouble has ended, somebody acts:

| Action | Result |
|---|---|
| Nothing | stuck |
| 50% more capacity | **stuck** (1,500 < 2,100) |
| Three times the capacity | normal after 409 s |
| Restart, the waiting work is lost | **stuck** |
| Refuse 50% at the edge for 60 s | stuck |
| Refuse 90% at the edge for 60 s | **stuck** |
| **Restart, and refuse 50% for 60 s** | **normal** as soon as the 60 s are over |
| Switch off the retries | the queue shrinks, but that takes more than 10 minutes |

Two things keep the system down: the *backlog* and the *multiplied arrivals*. You have to remove both.

- A **restart** removes only the backlog. In the next second, 2,100 attempts arrive, because the clients are still in their loops. Within a few seconds, the wait is longer than the timeout again.
- **Refusing 90%** removes only the arrivals. But there are more than 300,000 requests waiting, and at 1,000 per second, it takes over five minutes until the first useful one is reached. After 60 seconds, the traffic was let in again, much too early.
- **More machines** help only if the capacity exceeds the *multiplied* load. This is the most expensive attempt, and the most common.

So the runbook for a stuck system has four steps:

1. **Confirm.** High throughput and hardly any useful answers? Attempts per user request far above one? Waiting time longer than the timeout? Then the cause is gone, and you can stop looking for it.
2. **Reduce the load** to below the hidden capacity, at the edge. If in doubt, let in 10%.
3. **Empty the queues:** restart, or throw away whatever is older than the timeout.
4. **Ramp up slowly:** 10%, 25%, 50%, 100%. Go to the next step only when the goodput is equal to what you let in, the queues are empty and the caches are warm. If a step fails, go back one step, not to zero.

You need the switch for step 2 *before* the incident: a percentage at the edge that one person can change within a minute, and which has been tested.

## More loops

Retries are the most common one. Whenever the *result* of an overload creates more load, there is another one:

| Loop | What breaks it |
|---|---|
| Cache empty → slow queries → timeouts → cache stays empty | limit queries, finish what was started ([Module 09](../09-caching/07-load-bearing-caches.md)) |
| Instance overloaded → fails its health check → removed → others overloaded | an upper limit for removals ([Chapter 7](./07-load-balancing.md)) |
| Slow answers → more requests in progress → more memory → more garbage collection → slower | a concurrency limit |
| Connections break → everybody reconnects with TLS → CPU at 100% → connections break | random delay, limit on handshakes |
| Queue too long → consumer exceeds its visibility timeout → message is delivered again → queue longer | check the age before the work, extend the time |
| Users see an error → press "reload" | an honest message, and a page that reloads itself, slowly |

To find yours, take each limit and each timeout of the system and ask: *when this happens, does somebody do more work than before?*

## Thinking at 10× and 100×

The same way of thinking works before the incident. Take the numbers of your system, multiply them by 10, and look for the first thing that breaks. It isn't about building for this size today. It is about knowing the order in which the limits will be reached. For the shop of [Chapter 2](./02-capacity-planning.md), with 40,509 requests per second at its planned peak:

| | Today | 10× | 100× |
|---|---|---|---|
| Application | 81 instances | 760, expensive but possible | a separate team that reduces the 6 ms |
| Database connections, 20 per instance | 1,620 | 15,200: not without a pooler | the connection is the wrong unit |
| Largest customer, 5%, with 3,000 reads/s per partition | 2,025/s: fits into one | 20,250/s: seven times too much for one key | needs a cell of its own |
| A deployment, 10% at a time | 8 instances | 76 at the same time, with 76 cold caches | one cell after the other |
| Everything comes back at once | noticeable | takes the login down | must not be able to happen |
| One in a million | once in 25 s | once in 2.5 s | 4 times per second: normal operation |

Two observations apply almost everywhere. **At 10×, the first limits are usually numbers:** connections, partitions, quotas. You can prepare for them. **At 100×, they are assumptions:** one database, one region, one list that everybody knows, one team. Up to there, you will rebuild the system anyway. That is why it is right not to build for 100× today, and wrong not to know where 10× breaks.

## What breaks this design?

- **The budget is per client, and clients are short-lived.** A function that lives for one request has no history, so it always has budget. Put the budget into something that lives longer, such as the gateway.
- **Hedging** is a retry *before* the error. It needs the same budget.
- **The test was too kind.** A load test at 100% of the traffic shows that the good state exists. Only a test with a *disturbance* shows whether you return to it. Take away 90% of the capacity for ten seconds, at the peak load, and look at what happens *afterwards*.
- **The metrics count the wrong thing.** Throughput was excellent during the whole incident. Measure answers *in time*, and attempts per user request.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/metalab      # about 8 seconds, no server needed
```

The model has one service and simple clients. Real edges are less sharp. Change the number of attempts to two, and calculate which cells of the second table will then be stuck, before you start it. Then find the smallest share that must be refused after a restart (instead of 50%) for the system to recover.

## Exercises

1. **Estimation.** An app tries twice, the gateway three times, the service calls the database twice. The database can do 6,000 queries per second. Up to which number of user requests per second does the system recover by itself? Which *one* change helps most?
2. **Diagnosis.** The throughput is at its maximum, the error rate at the gateway is 98%, and the error rate in the service itself is 0%. Explain. Which two metrics do you want to see next?
3. **Production.** Calculate the hidden capacity of a service that you operate, with all layers of retries, including the libraries whose defaults you have never looked up. Is it above your peak load?
4. **Architecture.** Write the runbook for your own system. Who may reduce the traffic? How? When was it last tried?

## Common misconceptions

- **"We have exponential backoff, so retries are safe."** Backoff spreads the load. A budget limits it.
- **"When the cause is fixed, the system recovers."** Only below the hidden capacity.
- **"Restarting always helps."** It empties the queue and leaves the clients as they are.
- **"70% load leaves a reserve of 30%."** Against growth, yes. Against a disturbance with three attempts, the reserve ended at 33%.

## Interview perspective

If an interviewer asks "what happens after a two-minute outage of this component?", they want to hear about this chapter. Say that the return is the dangerous moment: backlog, retries, cold caches, reconnecting clients. Then calculate load × attempts, and compare it with the capacity. Explain why backoff alone doesn't solve it. Finish with the way out: cut the load, empty the queue, ramp up. Someone who has experienced such a night recognizes this order immediately.

## Solution to the prediction

Up to **333 requests per second**: 1,000 divided by three attempts. Above that, there is a trigger from which the system doesn't recover.

A restart **doesn't help**. It throws away the backlog, but the clients immediately send 2,100 attempts per second again. Together with a limit at the edge, it does.

## Summary

A metastable failure is an overload that sustains itself after its cause has gone, usually through retries. Compare normal load × attempts with the capacity: above it, the system is vulnerable, however green it looks. Backoff doesn't change this product. A retry budget, a short queue and a check of the remaining time do. To get out, cut the load, empty the queue, and ramp up slowly. Test the return from a disturbance, not only the load. And multiply your numbers by ten once a year, to know which limit comes first.

## Further reading

- [Metastable Failures in the Wild](https://www.usenix.org/conference/osdi22/presentation/huang-lexiang) — Huang et al., OSDI 2022 (type: paper). 22 incidents, a model, and how to measure the vulnerable region.
- [Metastable Failures in Distributed Systems](https://sigops.org/s/conferences/hotos/2021/papers/hotos21-s11-bronson.pdf) — Bronson et al., HotOS 2021 (type: paper). The paper that gave the pattern its name.
- [Addressing Cascading Failures](https://sre.google/sre-book/addressing-cascading-failures/) — Site Reliability Engineering, Google (type: book chapter). Triggers, tests and immediate steps.
- [Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/) — Marc Brooker, Amazon Builders' Library (type: article). Token buckets for retries, and why layers multiply.
