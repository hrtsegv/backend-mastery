---
title: "Judge a retry policy on four numbers, not one"
description: Eight strategies against one injected fault — retries buying 4 points of success for 4× the p99, a budget cutting amplification to 1.06×, a circuit breaker doing worse than no retry at all, hedging cutting p99 to a third for 5% more load, and why a retried timeout needs an idempotency key.
---

# Judge a retry policy on four numbers, not one

A dependency starts failing 80% of requests for two seconds. Three teams respond. The first adds three retries and reports success: the error rate dropped from 20% to 15%. The second adds a circuit breaker and reports success: the dependency's load fell by a quarter. The third adds nothing and is told it is being careless.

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
no retry                         80.1%    10ms    101ms    1.00x        0        0s
retry x3, no backoff             85.2%    11ms    401ms    1.24x        0        0s
retry x3, fixed 20ms             84.4%    11ms    401ms    1.20x        0        0s
retry x3, exponential            83.6%    11ms    401ms    1.22x        0        0s
retry x3, exp + jitter           84.5%    16ms    401ms    1.22x        0        0s
retry x3, jitter + 10% budget    81.2%    11ms    180ms    1.06x        0        0s  budget denied 569
breaker + retry x3 jitter        72.5%    10ms    101ms    0.74x        0        1s  breaker rejected 878
hedge at 25ms, no retry          79.7%    11ms     37ms    1.05x        0        0s
```

Six readings, in order of how often they are got wrong.

**1. Retries cost tail latency, and nobody mentions it.** Success rose 80.1% → 85.2%, about **five points**. The p99 went 101 ms → **401 ms, a 4× increase**, and 401 ms is the caller's entire budget: the p99 request now spends its whole allowance retrying and still fails. A retry does not make a request succeed faster; it makes a *failing* request take as long as the budget allows. If your SLO is a latency percentile — most are — then **retries move you away from it while improving the success-rate graph you were looking at.**

**2. Backoff strategy barely mattered here; the budget did.** No backoff, fixed, exponential and jittered all land between 83.6% and 85.2% with ~1.2× load — within run-to-run noise of each other. That is not a general result; it is a consequence of this fault's shape (a steady 80% failure rate, not a synchronized stampede). Jitter earns its place against *synchronized* retries, which [Module 05, chapter 7](../05-go-concurrency/07-deadlocks-livelocks-starvation.md) measured directly at 902 ms versus 88 ms. Here the variable that moved the numbers was the **budget**: amplification 1.22× → **1.06×**, and p99 401 ms → **180 ms**, for 3.3 points of success. Denied retries fail immediately instead of consuming the budget, so capping retries improved both the dependency's load *and* the caller's tail.

**3. The circuit breaker was worse than doing nothing.** 72.5% success against no-retry's 80.1%, and a recovery that took **1 s longer** than every other strategy. It rejected 878 requests without calling — and outside the two-second fault window, the dependency was serving 100% of requests, so most of those rejections were requests that would have succeeded. What the breaker did deliver is the one thing it is for: **dependency load of 0.74×, the only strategy below 1.0×.** It is a *load-shedding* device that protects the dependency at the caller's expense, and calling it a reliability improvement is a category error. It pays when the dependency's failure is caused by load — then shedding helps it recover and everyone wins — and costs when the failure is independent of load, which is the case measured here.

**4. Hedging bought the best tail of any strategy, cheaply.** p99 **101 ms → 37 ms**, a third, for **1.05×** load — the same tail reduction retries failed to deliver at 1.22×. The separate measurement against a *healthy* dependency with a 5% tail at 100 ms shows the shape of the trade:

```
  hedge delay             p50      p99     p99.9  dep load
  none                   11ms    101ms     101ms     1.00x
  80ms                   11ms     92ms      92ms     1.05x
  25ms                   11ms     37ms     100ms     1.05x
  11ms                   11ms     23ms     100ms     1.12x
```

A hedge **just above the tail** costs about 5% extra load and removes most of the tail. Hedging near the median improves p99 further, costs more, and **makes p99.9 worse** — the extra load lands on the same dependency it is trying to out-run. The rule: **hedge at a high percentile of your own latency distribution (p95–p99), never near the median**, and only where a duplicate request is harmless.

**5. Amplification showed up as latency, not as shedding.** `dep shed` is zero everywhere. At 73% utilization a 1.2× multiplier over a two-second fault *queues* rather than overflows (the queue is 2,048 deep), and that queue is exactly what turned a 101 ms p99 into 401 ms. Amplification becomes shedding, and then collapse, once multiplier × arrival rate exceeds capacity for long enough — which is a property of your headroom, not of the retry policy. At 90% utilization the same 1.2× is an outage; Chapter 1's 1.79× against a dependency already shedding was that outage.

**6. Nothing recovered slowly except the breaker.** With a fault that simply stops, recovery is immediate for every strategy whose load stayed within capacity. The breaker's extra second is its cooldown plus probe cycle. Slow recovery — the metastable failure where retries keep a recovered dependency saturated — needs amplification large enough to exceed capacity, which this configuration deliberately stays under so the other effects are visible.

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

Two details in that function are the whole chapter. **`!p.Budget.Allow()`** is what held amplification to 1.06×. And **checking the deadline before sleeping** is what turned the budgeted strategy's p99 from 401 ms into 180 ms: a retry that cannot complete before the deadline is pure cost, and declining it fails fast instead of failing late.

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
| **budget** | fleet-wide amplification | a few points of success | always, per dependency; measured 1.22× → 1.06× |
| **circuit breaker** | load-induced failure; wasted calls to a dead dependency | rejects requests that would succeed (measured 80.1% → 72.5%); slower recovery | the dependency's failure is caused by load, or it is hard-down |
| **hedging** | latency tails from stragglers | duplicate work; worse p99.9 if set too low | idempotent reads, hedge above p95 (measured p99 101 → 37 ms at 1.05×) |
| **idempotency key** | the timeout ambiguity | storage, and a transaction that includes the key | any non-idempotent operation you intend to retry |

The order to apply them: **timeouts and deadline propagation first** (they are unconditional), **then classification** so retries are even decidable, **then a budget**, **then retries**, and only then breakers and hedging, which are both situational and both capable of making things worse.

## What breaks this design?

- **Every mechanism here is client-side, and the problem is usually systemic.** A budget per service does not bound a chain: three services each retrying twice is 8× at the leaf. Deadline propagation and budgets have to hold across the whole call graph, which is an architectural property (Modules 10 and 17), not a library setting.
- **Shedding moves the problem up.** Chapter 1's hardened variant answered 2,251 requests with `504`; if its caller retries those without a budget, the amplification reappears one level up and is worse because it is spread across a fleet.
- **Breakers need a failure signal they can trust.** Tripping on timeouts conflates "the dependency is broken" with "we are slow", and a breaker that opens because *our* pool is exhausted (Chapter 9) will keep a healthy dependency unreachable.
- **Hedging multiplies load exactly when load is the problem.** Under overload every request becomes slow, so every request hedges, and the hedge rate goes from 5% to 100% at the worst moment. Production hedging needs its own budget, and the measured p99.9 regression is the small version of this failure.
- **Idempotency keys move the hard problem rather than solving it.** The key store becomes a dependency on the write path with its own availability and its own retention policy, and "the same key with a different payload" is a design decision nobody makes until it happens.
- **Retrying is only safe if the error classification is right.** One misclassified error — a validation failure returned as `Unavailable` — turns the retry policy into an amplifier for a condition that will never succeed.
- **These measurements come from one fault shape.** A steady 80% failure rate at 73% utilization is not a stampede, a hard-down dependency, or a slow-and-recovering one, and the ranking changes for each. That is the argument for running this experiment against *your* dependency's actual failure mode rather than adopting a ranking.

## Experiment

The claims under test: *retries buy ~5 points of success for 4× the p99; a 10% budget cuts amplification to 1.06× and improves p99; a circuit breaker can be worse than no retry; hedging above the tail cuts p99 to a third for 5% more load; hedging near the median makes p99.9 worse.*

```bash
cd projects
go run ./labs/06-go-production/reslab
```

Predict, then measure:

1. Raise `arrivalRate` to 520 (94% utilization) and re-run. Predict which strategies now shed, and whether recovery is still 0 s. This is the configuration where amplification becomes collapse.
2. Change the fault from 80% failures to a 500 ms *slowdown* with no errors. Predict what each strategy does; several that looked good above are actively harmful here.
3. Make the fault last 30 s instead of 2 s. Predict the breaker's success rate relative to no-retry now, and explain the crossover — that is the condition under which a breaker pays.
4. Set the hedge delay to the dependency's p50 and the attempt count to 3 simultaneously. Predict the dependency load before running; this is the combination that produces incidents.
5. Add a second dependency in series, each with its own retry policy and budget, and measure the end-to-end amplification. Compare with the product of the two multipliers.
6. Implement the deadline check before sleeping, then remove it. Measure the p99 difference; that single `if` is most of the budgeted strategy's tail improvement.

## Exercises

1. **Design.** A checkout service calls payments (non-idempotent), inventory (idempotent read), and email (fire-and-forget). Specify timeout, retry, budget, breaker and hedging policy for each, with the reasoning, and say what the user sees in each failure mode.
2. **Code review.** Name the defect and the symptom: `for i := 0; i < 5; i++ { if err = call(); err == nil { break } }`; a retry loop around a `POST` with no idempotency key; `time.Sleep(backoff)` with no context check; a breaker shared across every dependency; a hedge at the p50; retrying on `codes.InvalidArgument`.
3. **Estimation.** A service makes 3,000 calls/s to a dependency sized for 4,000 rps. A fault makes 50% of calls fail. With three attempts and no budget, compute offered load and say whether the dependency survives. Then compute the budget that keeps offered load under 4,000, and what success rate it gives up.
4. **Debugging.** During an incident the dependency's owners say their error rate is 5% while yours is 40% and your p99 equals your timeout exactly. Give the mechanism, the two measurements that confirm it, and the change that helps within minutes.
5. **Implementation.** Implement `Retry` from this chapter with a shared budget and a retryability predicate driven by Chapter 4's `ClassOf`, plus tests for: a non-retryable error attempted once, a budget denial, and a retry declined because the deadline leaves no room.
6. **Failure injection.** Add an idempotency-key store to a non-idempotent operation, then kill the process between the effect and the key write. Observe the double effect. Then move the key write into the same transaction and repeat.

## Common misconceptions

- **"Retries improve reliability."** They improve the success rate against *independent transient* failures and cost tail latency — measured, 4× the p99 — and they add load to a dependency precisely when it is failing.
- **"Exponential backoff with jitter is the important part."** Measured here, backoff shape changed little; the **budget** moved amplification from 1.22× to 1.06× and the p99 from 401 ms to 180 ms. Jitter matters for synchronized retries specifically.
- **"A circuit breaker makes a service more reliable."** Measured: 72.5% success against 80.1% with no retry at all, plus a second of extra recovery. It protects the *dependency* (0.74× load) by rejecting requests that would mostly have succeeded.
- **"Hedging is just retrying early."** A retry follows a failure; a hedge races a success. Hedging above the tail cut p99 to a third for 5% more load — something no retry configuration achieved.
- **"Hedging lower is better."** p99 keeps improving and p99.9 gets worse, because the extra load lands on the dependency you are trying to out-run.
- **"A per-request attempt cap bounds the load."** It bounds one request's contribution. Fleet-wide, three attempts is 3× at the moment everything fails; only a budget bounds the aggregate.
- **"Retrying a timeout is safe."** A timeout says nothing about whether the operation happened. Without idempotency, the retry is a second effect.
- **"We have timeouts, so we are protected."** A timeout that is too tight destroys connection reuse (Chapter 1: 2,584 dials for 2,584 abandoned attempts) and converts a slowdown into a dial storm.

## Interview perspective

Resilience questions are where "I added retries and a circuit breaker" is the weak answer and naming the trade is the strong one. The highest-signal moves: judging a policy on four numbers (caller success, tail latency, dependency load, recovery time) rather than the error rate; knowing that retries raise the p99 toward the budget; distinguishing a budget from a per-request cap and explaining why only the budget bounds fleet-wide amplification; and being willing to say that a circuit breaker is a load-shedding device that can make your own success rate worse — with the condition under which it pays (load-induced failure, or a hard-down dependency). Hedging is a good differentiator: that it races rather than follows, that it belongs above p95, and that it must have its own budget because under overload every request hedges. Expect "how do you retry a payment", where the only correct answer involves idempotency keys written in the same transaction as the effect.

## Solution to the prediction

**A** no retry: **80.1%**, p99 **101 ms**, 1.00×. **B** three attempts, no backoff: **85.2%**, p99 **401 ms** (the caller's whole budget), 1.24×. **C** jittered exponential: 84.5%, p99 401 ms, 1.22× — statistically the same as B here, because this fault is a steady failure rate rather than a stampede. **D** with a 10% budget: **81.2%**, p99 **180 ms**, **1.06×**, 569 retries denied. **E** breaker plus C: **72.5%**, p99 101 ms, **0.74×**, 878 rejected, and **1 s slower to recover**. **F** hedge at 25 ms: 79.7%, p99 **37 ms**, 1.05×.

The **worst success rate is the circuit breaker** (72.5%) — worse than adding nothing at all — and the **best p99 is hedging** (37 ms, a third of the baseline), which no retry configuration came close to.

## Summary

- Judge a policy on four numbers: caller success, tail latency, load delivered to the dependency, and recovery time. One number is how dangerous policies get adopted.
- Retries bought ~5 points of success for **4× the p99** and 1.2× dependency load. They help against independent transient failures and move you away from a latency SLO.
- A **10% budget** was the highest-value single change: amplification 1.22× → 1.06× *and* p99 401 ms → 180 ms, because declined retries fail fast. A per-request attempt cap does not bound fleet-wide amplification; a budget does.
- A **circuit breaker was worse than no retry** (72.5% vs 80.1%) while being the only strategy to reduce dependency load (0.74×). It is load shedding, and it pays when failure is load-induced or the dependency is hard-down.
- **Hedging above the tail** gave the best p99 of any strategy — 101 ms → 37 ms for 1.05× load. Hedging near the median improves p99 and worsens p99.9.
- Amplification appears as latency first and shedding later; which one you get depends on headroom, not on the retry policy.
- Retry only what is classified retryable, and only what is idempotent — or carry an idempotency key written in the same transaction as the effect. A timeout says nothing about whether the operation happened.
- Apply in order: timeouts and deadline propagation, classification, budget, retries, then (situationally) breakers and hedging.

## Further reading

- *Timeouts, retries, and backoff with jitter* — Marc Brooker, Amazon Builders' Library (blog). The clearest treatment of jitter and budgets, and of why retries are a capacity decision.
- *Site Reliability Engineering*, ch. 22 "Addressing Cascading Failures" — Google (book). Retry amplification and metastable failure at fleet scale, with the per-client and server-side budget patterns.
- *The Tail at Scale* — Dean & Barroso, CACM 2013 (paper). Where hedged requests come from, including the tied-request refinement that bounds the duplicate work.
- *gRPC retry policy and `retryThrottling`* — gRPC (docs). A production budget implementation with its parameters named, worth copying rather than inventing.
