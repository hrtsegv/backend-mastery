---
title: "Refuse 500 requests, or fail 1,450"
sidebar_label: Admission control
description: "Load shedding in a simulation: queue orders, CoDel, dropping expired work, priorities, adaptive concurrency limits and fair queues; what a refusal may cost, and where to decide."
---

# Refuse 500 requests, or fail 1,450

A service can do 1,000 requests per second, and 1,500 arrive. In the review, somebody asks: "Do we really want to *refuse* customers?" It sounds unfriendly. So nobody is refused. All 1,500 are accepted, they wait, and after half a second the callers give up.

The result: **48** of the 1,500 get an answer in time. The service is 100% busy and works 95% of the time for people who have already left. With a limit of 50 waiting requests, 993 would have got their answer. The other 500 would have received an error, within a millisecond, and could have tried something else.

You can't choose *whether* to refuse. You can only choose who, when, and how expensively.

:::tip[Predict first]
Same service, same overload, and the callers wait for 0.5 seconds. Somebody improves the queue: requests whose caller has already given up are thrown away before the work begins. How many of the 1,000 possible answers per second are now in time: about 200, 600 or 1,000? And if the *newest* request is served first, what is the median response time?
:::

## Which request is next?

All variants are the same service with the same overload for 30 seconds. **Goodput** is the number of answers that arrive in time:

| Queue | Goodput | Work for nobody | p50 | p99 | Normal again after |
|---|---:|---:|---:|---:|---:|
| First come, first served, no limit | **48/s** | 953/s | 275 ms | 492 ms | 47 s |
| ... expired requests are left out | **201/s** | 795/s | 498 ms | 500 ms | 0.1 s |
| ... also those with less than 50 ms left | 994/s | 5/s | 455 ms | 489 ms | 0 s |
| At most 50 waiting | 993/s | 0 | 57 ms | 98 ms | 0 s |
| Newest first | 998/s | 0 | **9 ms** | 55 ms | 0 s |
| CoDel | 998/s | 0 | 20 ms | 67 ms | 0 s |

**The second line is the surprise.** It is a reasonable idea: check the deadline before you begin. But under overload, the front of the queue always contains the request that is *just about* to expire. It is still valid, so the work begins, and it ends too late. The service has found a way to waste its time precisely. The third line repairs that with one number: don't begin unless there is enough time to *finish*. Pass on the deadline ([Module 05](../05-go-concurrency/02-cancellation-in-practice.md)), and compare it with your usual p95.

But everyone waits for 455 ms there, although the result is good. All the others keep the queue short:

- **A limit on the length** is the simplest. It needs a number, and the number is only right as long as the speed doesn't change ([Chapter 8](./08-backpressure-and-flow-control.md)).
- **Newest first (LIFO).** Under overload, most get an answer as if there were no overload, and the rest gets none. It is unfair, and it is very good. In normal operation the queue is empty, and the order makes no difference.
- **CoDel** measures how long the queue has *existed*. If it was empty within the last 100 ms, it is a burst, and requests may wait for up to 100 ms. If not, it is an overload, and each may only wait for 5 ms. Both numbers are the usual values of the original algorithm. Neither depends on the throughput of the service, so they rarely need to be tuned.

Facebook has described the last two [together](https://queue.acm.org/detail.cfm?id=2839461): this variant of CoDel, and an order that changes to "newest first" when a queue builds up. The original [CoDel](https://www.rfc-editor.org/rfc/rfc8289) comes from routers and is more careful. A router can't answer "come back later", and it wants to slow TCP down gently.

```go
// The core of the variant above. lastEmpty is updated whenever the queue is empty.
allowed := 100 * time.Millisecond
if now.Sub(q.lastEmpty) > 100*time.Millisecond {
    allowed = 5 * time.Millisecond // the queue has not been empty for a while: overload
}
if now.Sub(req.arrived) > allowed {
    req.refuse()
}
```

## Who is refused?

So far, chance decided. With 1,500 per second and a capacity of 1,000, everybody loses a third, the customer who is paying as well as the job that fills a report:

| Share answered in time | Checkout (20%) | Pages (50%) | Background (30%) |
|---|---:|---:|---:|
| One queue for all | 65% | 66% | 66% |
| One queue for each class, important ones first | **100%** | **93%** | **1%** |

Total goodput is the same. The first line is a disturbance for everybody, and the second is one that most people never notice.

**[Common practice]** Google uses [four classes](https://sre.google/sre-book/handling-overload/) for all internal calls: `CRITICAL_PLUS`, `CRITICAL` (the default for production), `SHEDDABLE_PLUS` (partial failure is expected) and `SHEDDABLE`. Three rules make such classes useful:

- **Few classes, given at the edge.** With ten classes, nobody can say what the difference between 6 and 7 is. The class travels with the request through all services, like the trace ID.
- **The important ones alone must be less than the capacity.** Checkout and pages together are 1,050 per second here, so the pages lose 7%. If everything is critical, then nothing is.
- **Users stay together.** If a page needs five calls and each succeeds with 66%, only one page in eight is complete. So don't throw dice for each *request*. Decide by *user*, for example with a hash that changes every hour. WeChat's [overload control](https://arxiv.org/abs/1806.04075) combines both: the business priority of the action, and within it a user priority.

### One customer among many

A special case: the overload comes from *one* customer. One sends 1,400 requests per second, and 20 others send 20 each:

| | The large one | The twenty small ones |
|---|---:|---:|
| One queue | 56% | **56%** |
| One queue per customer, served in turns | 42% | **100%**, p99 50 ms |

With **fair queuing**, each customer has a short queue of their own, and the workers go around. Whoever sends less than a fair share never waits long. The large one gets everything that is left. Unlike a rate limit, this needs no numbers, and it doesn't restrict anyone while there is free capacity. With weights (three requests for a large customer per turn, one for a small one), it becomes *weighted* fair queuing.

## How much is too much? Limits that adapt

"At most 50" was right for this service on this day. What if its database becomes four times slower? In the simulation, a backend falls from 1,000 to 250 requests per second for 30 seconds. 800 arrive, and each one may take 200 ms. The limit applies to requests in progress:

| Limit | Healthy: goodput | Slow: goodput | Slow: p99 | Limit while slow |
|---|---:|---:|---:|---:|
| None | 812/s | **3/s** | 198 ms | |
| 100 | 795/s | **9/s** | 200 ms | 100 |
| 40 | 798/s | 220/s | 197 ms | 40 |
| Adapts to timeouts (AIMD) | 806/s | 245/s | 188 ms | 21 |
| Adapts to latency (gradient) | 787/s | 248/s | 180 ms | 16 |

A limit of 100 was generous and harmless while everything was healthy. When the backend is slow, 100 requests at 250 per second take 0.4 s each, twice as long as allowed. So nearly none is finished. [Little's law](../01-engineering-foundations/04-littles-law-and-queues.md) gives the right number, but it contains the capacity, and that is what has changed:

> limit = throughput × time per request

The adaptive variants find it by themselves:

- **AIMD** (additive increase, multiplicative decrease), as in TCP: for each success a little more, for each timeout 10% less. It is simple and robust, and needs failures to learn.
- **Gradient:** compare the current latency with the best that has been seen. If it rises, a queue has formed somewhere, so reduce. It reacts *before* something fails. Its weakness is the reference value: if the requests simply become more expensive, it holds this for a queue. Netflix's [concurrency-limits](https://github.com/Netflix/concurrency-limits) and Envoy's [adaptive concurrency](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/adaptive_concurrency_filter) work in this way.

Both need a lower and an upper bound that a human has set, and a graph of the current limit. Otherwise nobody understands at night why the service is refusing requests at 30% CPU.

**A limit on concurrency beats a limit on the rate**, if you want to protect a system. It needs no knowledge of the costs. Ten expensive requests occupy ten places for a long time, and ten cheap ones for a short time.

## A refusal has a price

If refusing costs a share *r* of the work of a normal request, and *L* times the capacity arrives, then the goodput that remains is (1 − r × L) / (1 − r):

| Cost of a refusal | Load 1.5× | 3× | 10× |
|---|---:|---:|---:|
| 1% of a request | 99% | 98% | 91% |
| 10% | 94% | 78% | **0%** |
| 30% | 79% | 14% | **0%** |

A refusal after the TLS handshake, authentication and a look at the session can easily cost 10%. At ten times the load, such a service only refuses. So:

- **Decide as early as possible:** before parsing the body, before the database, best of all in the proxy. The *order* of the middleware is part of the design.
- **Make the error cheap.** No stack trace, no line in the log for each one. Count them in a metric, and log a sample.
- **Let the clients stop by themselves.** In Google's *adaptive throttling*, each client counts requests and accepted requests for two minutes. If fewer than half are accepted, it begins to refuse locally with probability (requests − 2 × accepts) / (requests + 1). The overloaded service then doesn't even see them.

## Where to put it

| Place | Knows | Does |
|---|---|---|
| Edge, API gateway | customer, class | rate limits, refuses whole classes in an emergency |
| Entrance of each service | its own state | concurrency limit, CoDel, priorities |
| Before each dependency | how this one is doing | bulkhead, [circuit breaker](../06-go-production/10-client-resilience.md) |
| In the client | its share of refusals | throttling, retry budget |

**The entrance of each service is the most important one.** Only the service itself knows how it is doing. It protects itself against everyone, including colleagues with a loop in their code. If you build only one of these, build this.

The status code matters too. Use 503 for "we are overloaded" and 429 for "you are over your limit" ([Chapter 9](./09-rate-limiting-at-scale.md)). Clients, dashboards and the on-call engineer react differently. For gRPC, the usual codes are `UNAVAILABLE` and `RESOURCE_EXHAUSTED`.

## What breaks this design?

- **The health check is refused as well.** Then the orchestrator restarts the overloaded instance, and the others get its load. Health checks need a way around the limit.
- **The autoscaler doesn't see the overload.** With good shedding, the latency is fine and the CPU is at the target. Scale on *arriving* requests, or on refusals.
- **The refused work comes back.** With three attempts, 500 refusals become 1,500 additional requests. Without a retry budget, shedding isn't finished ([Chapter 11](./11-metastable-failures.md)).
- **The lowest class starves for hours.** In the table, the background jobs get 1%. If they include deleting old data, the disk is full next week. Guarantee each class a minimum, such as 5%.
- **No one has ever tested it.** Shedding is code that only runs on the worst day of the year. Run a load test with 300% every month.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/shedlab      # less than 1 second, no server needed
```

Raise the overload from 1,500 to 5,000 requests per second. Which lines of the first table stay the same, and why? What would be different in reality? Then give the queue with a limit 400 places instead of 50, and calculate the p50 before you start it.

## Exercises

1. **Implementation.** Write an HTTP middleware with a concurrency limit, two classes and CoDel for the waiting requests. The critical class may use all places, the other at most 70%. Test it with the injected clock of [Module 05](../05-go-concurrency/12-testing-concurrent-code.md).
2. **Estimation.** Your service answers 4,000 requests per second at 25 ms. What is the concurrency limit without a reserve? The database becomes three times slower. What happens with this limit, and to which value should it fall?
3. **Architecture.** Divide the requests of a system that you know into three classes. Which share of the load does the highest one have? Would the system survive with only this class if half of the capacity were gone?
4. **Production.** How much does a refusal cost in your service? Measure the CPU time of a request that is refused with 429 or 503, and one that is answered. Which load can you survive according to the formula?

## Common misconceptions

- **"Refusing is bad for the customers."** An error after 1 ms can be handled. An error after 30 s, together with an outage for all others, can't.
- **"The timeout protects us."** It protects the caller. The service continues to work unless the cancellation arrives and is respected.
- **"First come, first served is fair."** Under overload, it is equally bad for everyone.
- **"The autoscaler solves this."** In two minutes. The queue is full in two seconds.

## Interview perspective

Many candidates mention rate limiting. Few say what the service does when *all* customers are within their limits and there is too much anyway. Describe it in this order: refuse at the entrance, limit concurrency, decide by class, keep the queue short with CoDel or LIFO, make refusals cheap. If someone asks for proof that shedding helps, you have it: 48 answers per second without, 993 with. And if you point out that checking the deadline alone isn't enough, you will have an interesting conversation.

## Solution to the prediction

About **200**. Whoever is at the front of the queue has almost no time left, and the work ends too late.

With the newest first, the median is **9 ms**, as if there were no overload. A third gets no answer at all.

## Summary

Under overload, somebody always gets no answer. Without a decision, it is nearly everybody. Refuse early, cheaply and by importance. Keep the queue short by its *age*, not only by its length, and don't begin what you can't finish in time. Limit the requests in progress, and let this limit follow the real capacity. Every service protects its own entrance, and clients that notice refusals send less.

## Further reading

- [Handling Overload](https://sre.google/sre-book/handling-overload/) — Site Reliability Engineering, Google (type: book chapter). Criticality, adaptive throttling, retry budgets.
- [Using load shedding to avoid overload](https://aws.amazon.com/builders-library/using-load-shedding-to-avoid-overload/) — David Yanacek, Amazon Builders' Library (type: article). Goodput, the cost of refusing, and testing beyond the limit.
- [Overload Control for Scaling WeChat Microservices](https://arxiv.org/abs/1806.04075) — Zhou et al., SoCC 2018 (type: paper). Priorities by business and user, and the waiting time in the queue as the signal.
- [Fail at Scale](https://queue.acm.org/detail.cfm?id=2839461) — Ben Maurer, ACM Queue 2015 (type: article). Facebook's CoDel and adaptive LIFO, with a few lines of code.
