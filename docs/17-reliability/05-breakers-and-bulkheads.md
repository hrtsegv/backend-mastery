---
title: "The stars under the product took down the checkout"
sidebar_label: Breakers, bulkheads, less service
description: "A review service falls silent, and all pages fail, including those that need no reviews. Seven designs measured during the fault and afterwards, a breaker that never closes again, one that needs 1.5 million errors to open, and how to decide what may be missing."
---

# The stars under the product took down the checkout

*This story is constructed. The numbers are measured below.*

The review service has stopped answering. It doesn't report an error. It just says nothing. Reviews are the least important thing on the page: five yellow stars.

Two seconds later, nobody can buy anything any more. All 100 slots of the shop are occupied by requests that wait for stars, and the checkout, which doesn't need any, isn't let in.

:::tip[Predict first]
Four fifths of the requests need no reviews. The service has 100 slots, and gets 60 requests/s *with* reviews. The review service is silent. How long does it take until no request gets through at all? And which helps more: a timeout of 2 seconds, or a limit of 10 calls at the same time without any timeout?
:::

## Seven designs, one fault

The answer is arithmetic. Every request with reviews occupies a slot and never returns it: 100 / 60 = 1.7 seconds.

`bulklab` runs this with real servers. For 6 seconds, the review service accepts connections and says nothing. The columns on the left are during the fault, those on the right afterwards, when it's healthy again:

| Design | Without reviews: OK | Pages with reviews: failed | Median of a page | After: all OK | After: with reviews |
|---|---:|---:|---:|---:|---:|
| No protection | **0%** | 100% | – | **0%** | 0% |
| Timeout 2 s | 85% | 14% | 2,007 ms | 100% | 100% |
| Timeout 1 s | 100% | 0% | 1,007 ms | 100% | 100% |
| Timeout 0.2 s | 100% | 0% | 207 ms | 100% | 100% |
| At most 10 calls, no timeout | 100% | 0% | **6 ms** | 100% | **0%** |
| At most 10 calls, timeout 0.2 s | 100% | 0% | 206 ms | 100% | 100% |
| … and a breaker | 100% | 0% | **6 ms** | 100% | 100% |

**Without protection, it doesn't end by itself.** The review service is healthy again, and the shop is still dead, because the 100 lost requests never come back. That's the row in which somebody has to restart things at night.

**A timeout is a limit in disguise.** 60/s × 2 s = 120 slots, and there are 100. So 2 seconds are too long, and 1 second (60 slots) is short enough. Whether a timeout protects you depends on the *traffic*. At twice the load on Black Friday, the good row becomes the bad one.

**A limit (bulkhead) protects independently of the traffic.** Ten calls may wait for reviews, and the eleventh is told "no" at once and shows a page without stars. But look at the last column: without a timeout, the ten places are lost *for good*. So the limit protects the others, and the timeout gives back the places. You need both.

**The breaker saves waiting time, and not the service.** The last two rows protect equally well. The difference is 206 ms versus 6 ms: with the breaker, a page doesn't wait first to find out what has been known for a while. That's its job. It isn't a replacement for the other two.

```go
// A bulkhead is a channel. More isn't needed.
select {
case places <- struct{}{}:
	defer func() { <-places }()
default: // don't wait: the page is shown without reviews
	return nil, errNoPlace
}
ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
defer cancel()
```

How many places? Normal need times two or three: 60/s × 20 ms = 1.2 calls at the same time. Ten is generous, and it's still only a tenth of all slots.

The name comes from ships, where walls divide the hull so that one leak doesn't sink everything. The walls can be at different places: a channel in the program, a connection pool for each dependency, processes of their own for each kind of work, or [cells](../10-scalability/05-partitioning-and-sharding.md#limit-the-damage-shuffle-sharding-and-cells) with their own databases. The further out the wall, the more kinds of leaks it stops, and the more unused capacity it costs.

## Source expedition: can this breaker stay open for ever?

[Module 6](../06-go-production/10-client-resilience.md) built a breaker and showed that it can be worse than none if only a part of the calls fails. Now read one that's used in production: [`sony/gobreaker`](https://github.com/sony/gobreaker), v2.4.0, a single file of about 400 lines. Go there with a question:

> Under which sequence of events does this breaker never close again?

Read `beforeRequest`, `afterRequest` and `currentState`. Take 15 minutes before you go on.

<details>
<summary>What you find</summary>

- *Open* has an end: `expiry = now + timeout`. Then it's *half-open*.
- *Half-open* has **none**: `expiry = zero`. It ends only when a test call reports back.
- In half-open, at most `MaxRequests` calls are allowed, by default 1. Everybody else gets `ErrTooManyRequests`.

So: the breaker opens, waits, and lets one test call through. If this call *hangs*, nobody reports back. The state stays half-open, and all other calls are refused. **For ever**, even if the dependency has been healthy for hours.

</details>

`breakerlab` does exactly that. The dependency is healthy again, and 200 calls follow:

| The test call | Succeed | Refused | State afterwards |
|---|---:|---:|---|
| has no timeout | **0** | 200 | half-open |
| has a timeout of 50 ms | 186 | 14 | closed |

That isn't a bug in the library. A breaker counts results, and a call without a result doesn't exist for it. The rule: **no breaker without a timeout inside it.**

### Two more settings that decide

**What it counts.** `ReadyToTrip: failures/requests >= 0.6` looks like a rule for the present. But if `Interval` isn't set, the library counts [since the start](https://github.com/sony/gobreaker), and never forgets:

| Good calls before the fault | Failures until it opens, counted since the start | In a window |
|---:|---:|---:|
| 0 | 10 | 10 |
| 1,000 | 1,500 | 10 |
| 1,000,000 | **1,500,000** | 10 |

In the test, the breaker opens after 10 errors, and everybody is satisfied. After a week in production, it's decoration. The window also has to be short enough. My first version of `bulklab` had one of 10 seconds, and in a fault of 6 seconds, the good calls from before outvoted the bad ones for most of the time. With 2 seconds, the breaker had the effect that you see in the table.

**What it's responsible for.** One of ten shards is dead, and 20,000 calls in 5 seconds are spread evenly:

| | Calls to healthy shards that succeed | Wasted calls to the dead one |
|---|---:|---:|
| One breaker, opens at 50% | 100% | 1,984 |
| One breaker, opens at 8% | **21%** | 403 |
| One breaker *per shard*, 50% | 100% | 113 |

With one breaker for all, you can choose between "never opens" and "takes down nine healthy shards as well". A breaker needs exactly the scope that fails together: a shard, an instance, a customer's endpoint. That's [Chapter 3](./03-failure-domains.md) again.

## What may be missing?

A limit and a breaker say "no" quickly. What does the user see then? That's a decision about the product, and it can't be made at 3 a.m. Go through the page piece by piece:

| Part | If it's missing | What the user sees |
|---|---|---|
| Stars | nobody is hurt | nothing, no gap, no error message |
| Recommendations | less revenue | bestsellers, from a file that's updated daily |
| Stock | wrong promise | "we'll confirm the delivery date by email" |
| Price | wrong price | the last known price, if it's younger than an hour. Otherwise no purchase |
| Search | hardly usable | categories, and "search is back soon" |
| Payment | no revenue | accept the order, charge later, up to €100 |
| Login | | who is logged in stays so. New logins fail |

Three questions help with each line:

1. **Is it allowed to be missing, or only to be old, or neither?**
2. **Who decided that?** For price and payment, not the developer.
3. **Does the page say that something is missing?** An empty list looks like "you have no orders", and frightens people. "We can't show your orders at the moment" doesn't.

### The way back has to be simple

Every fallback is code that runs only during a fault, so it's the least tested code that you have. [Module 11](../11-distributed-foundations/10-designing-for-partial-failure.md#the-plan-b-that-nobody-has-tried) showed what follows from that. A few rules:

- **Leaving something out is better than replacing it.** Without stars, there's nothing that can go wrong.
- **The replacement must not need more than the original.** "If the cache is missing, ask the database" is the classic. It turns the failure of a cache into the failure of a database. [Chapter 10](./10-chaos-experiments.md) shows it.
- **Use it every day.** Send 1% of the pages through the simple way all the time. Then you know that it works, and how much it costs.
- **Have a switch.** If recommendations are slow without being broken, somebody has to be able to turn them off. By hand, in one minute, without a deployment.

## What breaks this design?

- **The sum of the limits is larger than the whole.** Ten dependencies with 20 places each, and 100 slots. If one fault hits several of them (the network), all the slots are occupied again.
- **The limit is per instance.** 200 instances × 10 = 2,000 calls to a service that can take 50. The limit protects *you*. The other side needs [its own](../10-scalability/10-admission-control.md).
- **All breakers close at the same moment,** and the weakened service gets the full load. Let more calls through step by step.
- **Hard dependencies.** If nothing works without the database, a breaker for the database only changes the error message, and how fast it arrives. That can be useful, but it isn't availability.
- **Nobody notices.** With good degradation, the stars can be missing for three weeks. Count how many pages were incomplete, and alert on it.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/bulklab       # 12 seconds
go run ./17-reliability/breakerlab    # 11 seconds
```

1. In `bulklab`, increase `reviews` to 120 per second. Predict which rows change.
2. Reduce the limit from 10 to 1. Is it still enough in normal operation? Calculate it first.
3. In `breakerlab`, set `MaxRequests` to 3 and let one of the three test calls hang. What happens?

## Exercises

1. **Calculation.** A service has 200 slots, gets 500 requests/s, and 30% of them call a partner that normally needs 80 ms. Choose a timeout and a limit, and justify both.
2. **Design.** Make the table "What may be missing?" for a product that you know. Which line do you have to ask somebody else about?
3. **Code review.** `breaker.Execute(func() { return db.Query(...) })`, one breaker for the whole database. It opens as soon as a single slow report runs into its timeouts. What happens to the rest of the application? Suggest something better.
4. **Reading code.** Look at how `gobreaker` treats a panic in the function, and an error that isn't the dependency's fault (a `404`, or a context canceled by the user). What do you have to set, and what happens if you don't?

## Common misconceptions

- **"The breaker protects us."** The timeout and the limit do. The breaker saves waiting time and gives the other side a break.
- **"The dependency isn't critical, so it can't hurt us."** Unimportant things take slots, connections and memory in the same way as important ones.
- **"A silent service is like a broken one."** An error costs a millisecond. Silence costs a slot. Test with silence.
- **"We have a fallback."** When did it last run?

## Interview perspective

"How do you protect a service against a slow dependency?" Many candidates begin with the circuit breaker, because it has a nice name. Begin with the slots: how many are there, how long is each one occupied, and what else needs them? From this follow timeout and limit, with numbers. Then the breaker as an improvement. If you can explain why the test call needs a timeout, it's clear that you've operated one. And say what the user sees.

## Solution to the prediction

After about **1.7 seconds** nothing gets through any more: 60 requests per second each occupy one of 100 slots and don't return it. The **limit** helps more. With it, 100% of the other requests got through, and with a 2-second timeout only 85%, because 60 × 2 = 120 slots would have been needed. But without a timeout, the ten places stay occupied after the fault, and the stars never come back. So the right answer is "both".

## Summary

A dependency that says nothing uses up what all requests share: slots, connections, memory. A limit for each dependency protects the others independently of the traffic, a timeout gives the places back, and a breaker saves the waiting. A breaker needs a timeout inside, a short window, and exactly the scope that fails together. Decide beforehand, together with the product, what may be missing. Leaving something out is better than replacing it.

## Further reading

- [gobreaker](https://github.com/sony/gobreaker) — Sony (type: source code). Small enough to read completely.
- [Avoiding fallback in distributed systems](https://aws.amazon.com/builders-library/avoiding-fallback-in-distributed-systems/) — Jacob Gabrielson, Amazon Builders' Library (type: article). The case against plan B, with a fallback that took down a whole website.
- [CircuitBreaker](https://martinfowler.com/bliki/CircuitBreaker.html) — Martin Fowler (type: article). The origin of the picture, and its states.
