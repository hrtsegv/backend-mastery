---
title: "Judge a retry policy on four numbers, not one"
sidebar_label: Client resilience
description: Eight strategies against one injected fault — retries buying 4–5 points of success for 4× the p99, a budget cutting amplification to 1.06×, a circuit breaker doing worse than no retry at all, hedging cutting p99 to a third for 5% more load, and why a retried timeout needs an idempotency key.
---

# Judge a retry policy on four numbers, not one

A dependency starts failing 80% of requests for two seconds. Three teams respond. The first adds three retries and reports success: the error rate dropped from 20% to 15%. The second adds a circuit breaker and reports success: the dependency's load fell by a fifth. The third adds nothing and is told it is being careless.

All three reported one number. Measured on four, the first team quadrupled their p99, the second made their *own* success rate worse than doing nothing, and the third was fine. This chapter measures eight strategies against the same fault so that the trade in each is visible, and then deals with the part no retry policy can fix: whether retrying an operation twice is safe at all.

:::tip[Predict first]
A dependency with 551 rps of capacity receives 400 rps (73% utilization) and fails 80% of calls for two seconds. The caller's budget is 400 ms. For each strategy, predict success rate, p99, and the multiple of load the dependency receives:

**A** no retry. **B** three attempts, no backoff. **C** three attempts, exponential backoff with full jitter. **D** as C with a 10% retry budget. **E** a circuit breaker plus C. **F** no retry, but hedge any request still unanswered at 25 ms.

Then: which strategy has the *worst* success rate, and which has the best p99?
:::

## The measurement

`projects/labs/06-go-production/reslab`. Every strategy faces the identical fault at the identical arrival rate; `dep load` is requests the dependency received per request the caller made.

```
reslab: 400 rps for 8s against a dependency whose mean service time is 14.5ms,
  so capacity is 8 concurrent / 14.5ms = 551 rps (73% utilization);
  80% of calls fail between t=2s and t=4s; caller budget 400ms

strategy                       success     p50      p99 dep load  dep shed recovery
no retry                         79.8%    11ms    102ms    1.00x        0        0s
retry x3, no backoff             83.9%    11ms    401ms    1.24x        0        0s
retry x3, fixed 20ms             83.7%    11ms    401ms    1.21x        0        0s
retry x3, exponential            84.8%    11ms    401ms    1.21x        0        0s
retry x3, exp + jitter           85.1%    11ms    401ms    1.22x        0        0s
retry x3, jitter + 10% budget    81.0%    11ms    102ms    1.06x        0        0s
    budget denied 567
breaker + retry x3 jitter        75.3%    11ms    102ms    0.79x        0        0s
    breaker rejected 782 (9 while healthy)
hedge at 25ms, no retry          79.6%    11ms     37ms    1.05x        0        0s
```

Measured with Go 1.26.6 on Linux 6.8 and a Ryzen 7 5800U; the strategy is applied to 3,200 requests per row. Six readings, in order of how often they are got wrong.

**1. Retries cost tail latency, and nobody mentions it.** Success rose from 79.8% to 85.1% at best, about **five points**. The p99 went from 102 ms to **401 ms, a 4× increase**, and 401 ms is the caller's entire budget: the p99 request uses its whole allowance and still fails.

The retries themselves are quick; the backoffs here are 20–40 ms. The time goes into the *queue they build*. During the fault each request makes up to 1 + 0.8 + 0.64 = 2.44 attempts, so 400 requests/s can ask for 976 calls/s from a dependency that serves 551 (**[Approximation]**: it ignores attempts cut short by the deadline). Work piles up, and everyone behind it waits, including requests that would have succeeded first time. If your SLO is a latency percentile — most are — then **retries move you away from it while improving the success-rate graph you were looking at.**

**2. Backoff strategy barely mattered here; the budget did.** No backoff, fixed, exponential and jittered all land between 83.7% and 85.1% with ~1.2× load, within run-to-run noise of each other. That is not a general result; it is a consequence of this fault's shape (a steady 80% failure rate, not a synchronized stampede). Jitter earns its place against *synchronized* retries, which [Module 05, chapter 7](../05-go-concurrency/07-deadlocks-livelocks-starvation.md) measured directly at 902 ms versus 88 ms.

The variable that moved the numbers was the **budget**: amplification 1.22× → **1.06×**, and p99 from 401 ms to **102 ms** in this run, for about four points of success. The reason is the queue again. About 800 requests arrive during the two-second fault. Unlimited retries add roughly 700 calls to them, or 750 calls/s against a capacity of 551. The budget lets through about 190, or 500 calls/s, so no lasting queue forms. That margin is thin, which makes this the least stable number in the table: five runs put the budgeted p99 anywhere from 102 to 272 ms. Every run without a budget hit 401 ms.

**3. The circuit breaker was worse than doing nothing.** 75.3% success against no-retry's 79.8%, even though this strategy also retries. The usual explanation is that a breaker keeps rejecting after the dependency has recovered. That is the small part here: over four runs, 67 of 3,122 rejections (2%) came while the dependency was healthy. The cooldown is only 300 ms, so there is little time to reject wrongly after the fault ends. Most of the cost was paid *during* the fault. The dependency was still answering 20% of calls correctly, and an open breaker throws those away along with the other 80%.

What the breaker did deliver is the one thing it is for: **dependency load of 0.79×, the only strategy below 1.0×.** It is a *load-shedding* device that protects the dependency at the caller's expense, and calling it a reliability improvement is a category error. It pays when the dependency's failure is caused by load, because shedding then helps it recover. When the dependency is completely down it costs only the cooldown, because there are no successes to throw away. It costs you when the failure is partial and independent of load, which is the case measured here.

**4. Hedging bought the best tail of any strategy, cheaply.** p99 **102 ms → 37 ms**, about a third, for **1.05×** load. No retry strategy improved the p99 at all. A separate measurement against a *healthy* dependency, where 5% of calls take 100 ms, shows the shape of the trade. Each row pools ten independent runs, 37,500 requests in total:

```
  hedge delay             p50      p99     p99.9  dep load
  none                   11ms    101ms     101ms     1.00x
  80ms                   11ms     92ms     101ms     1.05x
  25ms                   11ms     37ms     101ms     1.05x
  11ms                   11ms     22ms     101ms     1.16x
```

At 25 ms the hedge fires only for the slow 5% of calls, so it costs 5% extra load and removes most of the p99. At 11 ms, right next to the median, it also fires for ordinary requests: p99 improves by another 15 ms and the extra load triples. The rule: **hedge at a high percentile of your own latency distribution (p95–p99), never near the median**, and only where a duplicate request is harmless.

**The p99.9 never moves**, however early the hedge fires. Both copies are slow for 5% × 5% = 0.25% of requests, and that is more than the 0.1% that lies beyond p99.9. One hedge cannot reach that percentile here; a third copy (0.0125%) could.

:::note[Check the sample size before you read a tail]
An earlier version of this lab used 450 requests per row. With 450 samples, p99.9 is simply the second-slowest request, and it reported differences between these rows that were pure chance. A percentile needs many samples *beyond* it: 37,500 requests leave about 37 past p99.9.
:::

**5. Amplification showed up as latency, not as shedding.** `dep shed` is zero everywhere. The dependency's queue is 2,048 deep, so two seconds of overload *queues* rather than overflows, and that queue is what turned a 102 ms p99 into 401 ms. Amplification becomes shedding, and then collapse, once multiplier × arrival rate exceeds capacity for long enough, which is a property of your headroom and not of the retry policy. The less headroom you have, the smaller the multiplier that gets you there; Chapter 1's 1.79× against a dependency already shedding was that outage.

**6. Nothing recovered slowly.** With a fault that simply stops, every strategy was back above 95% success within the first full second. The breaker needed a second one in some runs, when its 300 ms cooldown started just before the fault ended. Slow recovery — the metastable failure where retries keep a recovered dependency saturated — needs overload that outlasts the fault, which this configuration deliberately avoids so the other effects are visible.

## What to retry, and what retrying means

Before any policy, two questions that are not about policy.

**Is this error retryable?** This is where Chapter 4's taxonomy pays: `Throttled`, `Unavailable`, and `Timeout` are retryable; `Invalid`, `NotFound`, `Conflict` and `Internal` are not — retrying them burns budget to fail again, slower. A service that returns bare `500`s has made its callers' retry policy undecidable, which is the practical argument for the taxonomy.

**Did the operation happen?** A timeout tells you nothing about effects ([Module 01](../01-engineering-foundations/06-failure-first.md)'s timeout ambiguity, and Chapter 7's `DeadlineExceeded`). Retrying a non-idempotent operation after a timeout is how a customer is charged twice. The three available answers:

- **Make the operation idempotent.** `PUT /orders/{id}` with a client-chosen id, `UPDATE ... WHERE version = n`, "set state to paid" rather than "add a payment". The best answer when the data model allows it.
- **Idempotency keys.** The client generates a key per logical operation and sends it with every attempt; the server records key → result and returns the recorded result for a repeat. The details that matter: the key must be stored **in the same transaction as the effect** (otherwise a crash between them loses the record and permits a double effect), it must be retained longer than any client will retry, and a repeat arriving while the first is still in flight must wait or return `409` rather than starting a second effect.
- **Do not retry.** Entirely respectable for an operation whose effects you cannot deduplicate. Surface the ambiguity to the caller instead of guessing.

```go
// Retry is deliberately small: the policy is the caller's, the classification is
// the error's, and the budget is shared across the process.
func Retry(ctx context.Context, p Policy, op func(context.Context) error) error {
    var err error
    for attempt := 1; ; attempt++ {
        err = op(ctx)
        if err == nil {
            return nil
        }
        if !Retryable(err) || attempt >= p.MaxAttempts || !p.Budget.Allow() {
            return err
        }
        // Full jitter, and never sleep past the deadline we already have.
        wait := time.Duration(rand.Int64N(int64(p.Base) << min(attempt-1, 10)))
        if dl, ok := ctx.Deadline(); ok && time.Now().Add(wait).After(dl) {
            return err          // the budget is spent; fail now rather than at the deadline
        }
        t := time.NewTimer(wait)
        select {
        case <-t.C:
        case <-ctx.Done():
            t.Stop()
            return errors.Join(err, ctx.Err())
        }
    }
}
```

Two details in that function do different jobs. **`!p.Budget.Allow()`** is what held amplification to 1.06× and produced the p99 improvement above. **Checking the deadline before sleeping** refuses a retry that cannot finish in time, so the caller hears sooner and the dependency is spared a doomed call. It is good hygiene, but do not expect it to fix the tail: it is not in the measured lab, and adding it there left the p99 at 401 ms in all three runs. With 20–40 ms backoffs and a 400 ms budget, the deadline is spent in the dependency's queue, not in the sleep.

## Budgets, and where the deadline comes from

A per-request attempt cap does not bound fleet-wide amplification: three attempts per request is 3× fleet-wide at the moment everything fails, which is when the dependency can least afford it. A **budget** caps retries as a fraction of attempts over a sliding window — 10% is the common starting point and the figure measured above. **[Common practice]** gRPC's `retryThrottling` and Envoy's retry budgets exist for exactly this; implement one per dependency, shared across the process, and export the denial count, because a rising denial rate is the earliest signal that a dependency is in trouble.

Deadlines are the other half, and the rule is the one Chapter 7's transport made possible:

> **The deadline comes from the caller and is spent, not reset.** Each attempt gets a slice of what remains, retries happen only if there is room, and the deadline propagates to the dependency.

The per-attempt timeout must be derived from the dependency's measured latency distribution — above its p99, not near its median. Chapter 1 measured what happens when it is too tight: 2,584 abandoned attempts cost 2,584 connections, because an abandoned request cannot return its connection to the pool. A timeout tuned to healthy latency converts a slowdown into a dial storm.

## Choosing

| mechanism | fixes | costs | use when |
|---|---|---|---|
| **timeout** | unbounded waiting | abandons work that might have succeeded; destroys connection reuse if too tight | always; derive from the dependency's p99 |
| **retry** | independent transient failures | p99 up to the budget (measured 4×); 1.2× load | the error is retryable *and* the operation is idempotent |
| **jitter** | synchronized retry storms | nothing | always, with any retry |
| **budget** | fleet-wide amplification | a few points of success (measured 85.1% → 81.0%) | always, per dependency; measured 1.22× → 1.06× |
| **circuit breaker** | load-induced failure; wasted calls to a dead dependency | rejects the calls that would still succeed (measured 79.8% → 75.3%) | the dependency's failure is caused by load, or it is hard-down |
| **hedging** | latency tails from stragglers | duplicate work, rising steeply as the delay nears the median | idempotent reads, hedge above p95 (measured p99 102 → 37 ms at 1.05×) |
| **idempotency key** | the timeout ambiguity | storage, and a transaction that includes the key | any non-idempotent operation you intend to retry |

The order to apply them: **timeouts and deadline propagation first** (they are unconditional), **then classification** so retries are even decidable, **then a budget**, **then retries**, and only then breakers and hedging, which are both situational and both capable of making things worse.

## What breaks this design?

- **Every mechanism here is client-side, and the problem is usually systemic.** A budget per service does not bound a chain: three services that each try twice make 8 calls at the leaf. Deadline propagation and budgets have to hold across the whole call graph, which is an architectural property (Modules 10 and 17), not a library setting.
- **Shedding moves the problem up.** Chapter 1's hardened variant answered 2,251 requests with `504`; if its caller retries those without a budget, the amplification reappears one level up and is worse because it is spread across a fleet.
- **Breakers need a failure signal they can trust.** Tripping on timeouts conflates "the dependency is broken" with "we are slow", and a breaker that opens because *our* pool is exhausted (Chapter 9) will keep a healthy dependency unreachable.
- **Hedging multiplies load exactly when load is the problem.** Under overload every request becomes slow, so every request hedges, and the hedge rate goes from 5% to 100% at the worst moment. Production hedging needs its own budget.
- **Idempotency keys move the hard problem rather than solving it.** The key store becomes a dependency on the write path with its own availability and its own retention policy, and "the same key with a different payload" is a design decision nobody makes until it happens.
- **Retrying is only safe if the error classification is right.** One misclassified error — a validation failure returned as `Unavailable` — turns the retry policy into an amplifier for a condition that will never succeed.
- **These measurements come from one fault shape.** A steady 80% failure rate at 73% utilization is not a stampede, a hard-down dependency, or a slow-and-recovering one, and the ranking changes for each. That is the argument for running this experiment against *your* dependency's actual failure mode rather than adopting a ranking.

## Experiment

The claims under test: *retries buy 4–5 points of success for 4× the p99; a 10% budget cuts amplification to 1.06× and improves p99; a circuit breaker can be worse than no retry; hedging at a high percentile cuts p99 to about a third for 5% more load; one hedge cannot move p99.9 when 5% of calls are slow.*

```bash
cd projects
go run ./labs/06-go-production/reslab
```

Predict, then measure:

1. Raise `arrivalRate` to 520 (94% utilization) and re-run. Predict which strategies now shed, and whether recovery is still 0 s. This is the configuration where amplification becomes collapse.
2. Change the fault from 80% failures to a 500 ms *slowdown* with no errors. Predict what each strategy does; several that looked good above are actively harmful here.
3. Make the fault last 10 s of a 16 s run. Predict whether the breaker catches up with no-retry or falls further behind. Then set `faultPct` to 100 and predict again. What is left of the gap in the second case, and which breaker setting controls it?
4. Set the hedge delay to the dependency's p50 and the attempt count to 3 simultaneously. Predict the dependency load before running; this is the combination that produces incidents.
5. Add a second dependency in series, each with its own retry policy and budget, and measure the end-to-end amplification. Compare with the product of the two multipliers.
6. The lab's `doCall` has no deadline check. Add the one from `Retry`, predict the change in p99, then measure. Explain the result using reading 1.

## Exercises

1. **Design.** A checkout service calls payments (non-idempotent), inventory (idempotent read), and email (fire-and-forget). Specify timeout, retry, budget, breaker and hedging policy for each, with the reasoning, and say what the user sees in each failure mode.
2. **Code review.** Name the defect and the symptom: `for i := 0; i < 5; i++ { if err = call(); err == nil { break } }`; a retry loop around a `POST` with no idempotency key; `time.Sleep(backoff)` with no context check; a breaker shared across every dependency; a hedge at the p50; retrying on `codes.InvalidArgument`.
3. **Estimation.** A service makes 3,000 calls/s to a dependency sized for 4,000 rps. A fault makes 50% of calls fail. With three attempts and no budget, compute offered load and say whether the dependency survives. Then compute the budget that keeps offered load under 4,000, and what success rate it gives up.
4. **Debugging.** During an incident the dependency's owners say their error rate is 5% while yours is 40% and your p99 equals your timeout exactly. Give the mechanism, the two measurements that confirm it, and the change that helps within minutes.
5. **Implementation.** Implement `Retry` from this chapter with a shared budget and a retryability predicate driven by Chapter 4's `ClassOf`, plus tests for: a non-retryable error attempted once, a budget denial, and a retry declined because the deadline leaves no room.
6. **Failure injection.** Add an idempotency-key store to a non-idempotent operation, then kill the process between the effect and the key write. Observe the double effect. Then move the key write into the same transaction and repeat.

## Common misconceptions

- **"Retries improve reliability."** They improve the success rate against *independent transient* failures and cost tail latency — measured, 4× the p99 — and they add load to a dependency precisely when it is failing.
- **"Exponential backoff with jitter is the important part."** Measured here, backoff shape changed little; the **budget** moved amplification from 1.22× to 1.06× and the p99 from 401 ms to between 102 and 272 ms. Jitter matters for synchronized retries specifically.
- **"A circuit breaker makes a service more reliable."** Measured: 75.3% success against 79.8% with no retry at all. It protects the *dependency* (0.79× load) by rejecting every call, including the 20% that would have succeeded.
- **"Hedging is just retrying early."** A retry follows a failure; a hedge races a success. Hedging the slowest 5% cut p99 to about a third for 5% more load, which no retry configuration achieved.
- **"Hedging lower is better."** Each step buys less and costs more: moving from 25 ms to 11 ms took p99 from 37 to 22 ms and the extra load from 5% to 16%, while p99.9 did not move.
- **"A per-request attempt cap bounds the load."** It bounds one request's contribution. Fleet-wide, three attempts is 3× at the moment everything fails; only a budget bounds the aggregate.
- **"Retrying a timeout is safe."** A timeout says nothing about whether the operation happened. Without idempotency, the retry is a second effect.
- **"We have timeouts, so we are protected."** A timeout that is too tight destroys connection reuse (Chapter 1: 2,584 dials for 2,584 abandoned attempts) and converts a slowdown into a dial storm.

## Interview perspective

Resilience questions are where "I added retries and a circuit breaker" is the weak answer and naming the trade is the strong one. The highest-signal moves: judging a policy on four numbers (caller success, tail latency, dependency load, recovery time) rather than the error rate; knowing that retries raise the p99 toward the budget; distinguishing a budget from a per-request cap and explaining why only the budget bounds fleet-wide amplification; and being willing to say that a circuit breaker is a load-shedding device that can make your own success rate worse — with the condition under which it pays (load-induced failure, or a hard-down dependency). Hedging is a good differentiator: that it races rather than follows, that it belongs above p95, and that it must have its own budget because under overload every request hedges. Expect "how do you retry a payment", where the only correct answer involves idempotency keys written in the same transaction as the effect.

## Solution to the prediction

**A** no retry: **79.8%**, p99 **102 ms**, 1.00×. **B** three attempts, no backoff: **83.9%**, p99 **401 ms** (the caller's whole budget), 1.24×. **C** jittered exponential: 85.1%, p99 401 ms, 1.22× — the same as B within noise, because this fault is a steady failure rate rather than a stampede. **D** with a 10% budget: **81.0%**, p99 **102 ms** (up to 272 ms in other runs), **1.06×**, 567 retries denied. **E** breaker plus C: **75.3%**, p99 102 ms, **0.79×**, 782 rejected. **F** hedge at 25 ms: 79.6%, p99 **37 ms**, 1.05×.

The **worst success rate is the circuit breaker** (75.3%) — worse than adding nothing at all — and the **best p99 is hedging** (37 ms, about a third of the baseline), which no retry configuration came close to.

## Summary

- Judge a policy on four numbers: caller success, tail latency, load delivered to the dependency, and recovery time. One number is how dangerous policies get adopted.
- Retries bought 4–5 points of success for **4× the p99** and 1.2× dependency load, because the extra calls built a queue. They help against independent transient failures and move you away from a latency SLO.
- A **10% budget** was the highest-value single change: amplification 1.22× → 1.06× *and* p99 401 ms → 102–272 ms across five runs, because the calls it let through stayed within the dependency's capacity. A per-request attempt cap does not bound fleet-wide amplification; a budget does.
- A **circuit breaker was worse than no retry** (75.3% vs 79.8%) while being the only strategy to reduce dependency load (0.79×). It is load shedding, and it pays when failure is load-induced or the dependency is hard-down.
- **Hedging the slowest 5%** gave the best p99 of any strategy: 102 ms → 37 ms for 1.05× load. Hedging near the median costs three times the extra load for a smaller gain, and neither moves p99.9.
- Amplification appears as latency first and shedding later; which one you get depends on headroom, not on the retry policy.
- Retry only what is classified retryable, and only what is idempotent — or carry an idempotency key written in the same transaction as the effect. A timeout says nothing about whether the operation happened.
- Apply in order: timeouts and deadline propagation, classification, budget, retries, then (situationally) breakers and hedging.

## Further reading

- [Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/) — Marc Brooker, Amazon Builders' Library (blog). The clearest treatment of jitter and budgets, and of why retries are a capacity decision.
- [Site Reliability Engineering](https://sre.google/sre-book/addressing-cascading-failures/), ch. 22 "Addressing Cascading Failures" — Google (book). Retry amplification and metastable failure at fleet scale, with the per-client and server-side budget patterns.
- [The Tail at Scale](https://research.google/pubs/the-tail-at-scale/) — Dean & Barroso, CACM 2013 (paper). Where hedged requests come from, including the tied-request refinement that bounds the duplicate work.
- [gRPC retry policy and `retryThrottling`](https://grpc.io/docs/guides/retry/) — gRPC (docs). A production budget implementation with its parameters named, worth copying rather than inventing.
