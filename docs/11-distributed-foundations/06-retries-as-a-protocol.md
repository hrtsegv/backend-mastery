---
title: "43 charges for one click"
sidebar_label: Retries as a protocol
description: "Retries, timeouts, deadlines and keys across a chain of services, measured by what the users are told and what the bank did: 43 charges for one order, timeouts that cut off their own retries, and the third answer that brings the errors to zero."
---

# 43 charges for one click

An app calls a gateway, the gateway calls the order service, this one calls the payment service, and that one calls the bank. Every team has done its homework. Each service has a timeout of one second and tries up to three times. That is in the company's guidelines.

One afternoon, the bank is slow. For a single click on "Pay", it executes 43 charges.

[Module 10](../10-scalability/11-metastable-failures.md) looked at retries as *load*. This chapter looks at them as a *conversation*: who knows what, who may still act, and what do we tell the user?

:::tip[Predict first]
The bank usually answers in 80 ms, but today 30% of its calls take 1 to 6 seconds. It can't be interrupted. Every one of the four services waits for one second and tries three times. What share of the orders is charged more than once? Somebody improves it: only the last service retries, and the outer ones wait for longer, namely 8, 4, 2 and 1 seconds from the outside to the inside. Does that make it better for the user?
:::

## What users are told, and what happened

`retrylab` sends 20,000 purchases through the chain. Remember that the bank eventually executes *every* call, because hanging up doesn't stop it:

| Design | Told "paid" | Told "failed", but charged | Charged twice or more | Most charges for one order | Bank calls per order |
|---|---:|---:|---:|---:|---:|
| 1 s and 3 attempts in every service | 97.3% | 2.7% | **30.0%** | **43** | 3.73 |
| 3 attempts at the end only; 8, 4, 2, 1 s | 90.8% | **9.2%** | 29.9% | 3 | 1.39 |
| The same with 3.3, 3.2, 3.1, 1 s | 97.2% | 2.8% | 29.9% | 3 | 1.39 |
| A deadline of 4 s for all, 3 attempts at the end | 97.2% | 2.8% | 29.9% | 3 | 1.39 |
| ... and an idempotency key | 97.6% | 2.4% | **0.0%** | 1 | 1.39 |
| **... and the app asks what became of it** | **100.0%** | **0.0%** | **0.0%** | 1 | 1.39 |

Each line repairs one thing. Let's go through them.

## Line 1: everybody helps

All four services have the same timeout. When the bank hangs, all four clocks run out at nearly the same time. Each one then begins the next attempt *without knowing* that the others are doing the same. Up to 3 × 3 × 3 × 3 = **81** calls are possible, and 43 was the worst case in this run.

There is a second effect that no dashboard shows. On average, 1.02 bank calls per order began **after the user had already seen a result**. The app was finished, and inside, the services were still trying to reach a goal that nobody had any more.

> **Rule 1: One layer retries.** All others pass the error on. Choose the layer that knows most about the failure (closest to it), or the one that knows whether the result is still wanted (closest to the user).

## Line 2: a timeout that cuts off its own retries

The second design looks like the textbook: outer timeouts are longer than inner ones. And the result for the user is *worse*. 9.2% instead of 2.7% are told "failed".

Calculate: the payment service tries three times for one second, so it needs up to **3 seconds**. Its caller, the order service, waits for only **2**. The third attempt can never help, because the caller has already gone. The retries are there, they create load and charges, and nobody waits for their result.

> **Rule 2: The timeout of the caller must be larger than attempts × timeout of the callee**, plus the pauses between them.

The third line follows this rule with 3.3, 3.2 and 3.1 seconds, and it returns to 2.8%. This is simply 0.3 × 0.3 × 0.3 = 2.7%: the chance that three attempts in a row are slow.

But look at how fragile it is. Four numbers in four repositories, owned by four teams, have to fit together. If someone changes the attempts from 3 to 4, everything outside has to change, too. In a year, they won't fit any more.

## Line 4: pass on the deadline

It is better to give away *one* number. The user waits for 4 seconds, so this is the budget for everything. Each service passes on what is left and doesn't begin anything that can't be finished in time:

```go
// Attempt calls op up to n times, each for at most `each`, and never beyond
// the deadline in ctx. It doesn't begin an attempt that has less than `least`
// left.
func Attempt(ctx context.Context, n int, each, least time.Duration,
	op func(context.Context) error) error {
	var err error
	for range n {
		if end, ok := ctx.Deadline(); ok && time.Until(end) < least {
			return errors.Join(context.DeadlineExceeded, err)
		}
		// The earlier of the two limits wins.
		attempt, cancel := context.WithTimeout(ctx, each)
		err = op(attempt)
		cancel()
		if err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}
```

(From `retrylab/attempt.go`, with tests.) Inside one process, `context` passes the deadline on for you. Across the network, somebody has to put it into the request. gRPC does it, with the header `grpc-timeout`. Plain HTTP doesn't: if you call with `net/http`, the other side learns nothing about your deadline. It only notices, with luck, that the connection is closed.

Notice what gRPC sends: "you have 800 ms", not "until 14:03:07.200". With a point in time, a server whose clock is one second fast would refuse everything ([Chapter 3](./03-time.md)). The price is that the time on the network is missing from the calculation, so each hop thinks that it has a little more than it really has.

In the table, the deadline doesn't change the percentages compared with line 3. What it changes is that you don't need to coordinate four numbers any more, and that nobody works for a user who has gone. Under overload, this is the more important half ([Module 10](../10-scalability/10-admission-control.md)).

> **Rule 3: Pass on the remaining time.** And check it before each expensive step.

:::note[What a deadline can't do]
It ends the *waiting*, not the *work*. In line 4, still 29.9% are charged more than once, because the bank can't be interrupted. `context canceled` in your log means "I have stopped listening". It never means "it didn't happen".
:::

## Line 5: the key

With an idempotency key, the bank executes each order once, however often it is asked. The double charges fall from 29.9% to 0.0%.

The key must be created **at the beginning of the chain**, by the app, and every service must pass it on or derive the next one from it: `order-17`, then `order-17/payment`, then `order-17/payment/capture`. If the payment service creates its own key for each request that it receives, the chain is broken at this point, and duplicates from further outside are new payments.

> **Rule 4: One key from the user to the last effect.** Without a key at the end, don't retry.

## Line 6: the third answer

One line is left, and it is the most unpleasant one: 2.4% of the customers are told "failed", and **every single one of them is charged**. More attempts make the number smaller, never zero.

The solution isn't a technical trick. It is an honest answer. After the deadline, the app doesn't know the result, so it says that: "We are checking your payment." And it asks, *with the same key*, until there is an answer. All the uncertainty of [Chapter 1](./01-partial-failure.md) is in this state, and it is resolved a moment later. In the lab, the p99 rises from 3.0 to 3.5 seconds, and the wrong answers disappear completely.

```mermaid
stateDiagram-v2
    [*] --> Pending: key created and stored
    Pending --> Paid: answer "charged"
    Pending --> Declined: answer "refused"
    Pending --> Checking: timeout or broken connection
    Checking --> Paid: asked with the same key
    Checking --> Declined: asked with the same key
    Checking --> Human: no answer for a day
```

There must be **no arrow from a timeout to "Declined"**. If your order model has only `paid` and `failed`, this arrow exists in your code, somewhere in an `if err != nil`.

> **Rule 5: A timeout leads to a state, not to a result.** Somebody has to resolve this state, even if the user closes the app: a job that asks for all orders that have been "checking" for more than a minute.

## The contract of a call

All of this belongs into the documentation of an interface. When you offer an endpoint that others will call, write down:

| Question | Example |
|---|---|
| May I repeat it? | yes, with the same `Idempotency-Key`, for 24 hours |
| Which errors are worth a retry? | `503` and `429` after the time in `Retry-After`; `500`, `502`, `504` and broken connections with the same key |
| Which are final? | all other `4xx` |
| How long does it take at most? | after 5 s we stop, and the state is then "started" |
| How do I find out the result? | `GET /payments?key=...` |
| How often may I ask? | once per second |

Five of these six lines are usually missing. Then every client invents its own answers, and you get the first line of the table.

## If it takes longer than anybody waits

Some work doesn't fit into a request: a bank transfer, a report, an order that needs a human. Then a longer deadline is the wrong direction. Accept the *intention*, store it, answer `202 Accepted` with an ID at once, and do the work in the background. The third answer is then the normal one. How to store the intention and send the message in *one* step is the subject of [Module 14](../14-messaging/10-outbox-and-cdc.md) (transactional outbox), and how to undo a chain of steps that has got stuck halfway is a part of [Module 13](../13-consensus-and-coordination/09-sagas.md) (sagas).

## What breaks this design?

- **A retry that you don't see.** Service meshes, SDKs and drivers have their own defaults. Count the attempts at the *last* service and divide them by the user requests. If the result isn't close to 1, someone is helping.
- **The status request fails as well.** Of course it does, it uses the same network. Repeat it, it changes nothing.
- **The user is a second retry layer.** Somebody who sees nothing for four seconds presses again. The key must be the same: create it when the page is shown, not when the button is pressed.
- **Deadlines that end in the middle.** The payment service has stored its result, and has no time left to answer. That is a normal, correct state, if the key exists.
- **Compensation as an excuse.** "We'll simply refund it" is a second distributed operation, which can fail as well, and customers see both on their statement.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/retrylab      # 2 seconds, no server needed
```

First calculate, then try: what happens with 5 attempts at the end and a deadline of 4 seconds? And if the bank isn't slow in 30% of the cases but in 5%? Which line of the table improves the most, and does that change your decision?

## Exercises

1. **Estimation.** A (3 attempts) calls B (2 attempts) calls C (4 attempts). C needs up to 500 ms per attempt. How many calls can one request cause at D, behind C? Which timeouts would A and B need for the last attempt to have a chance?
2. **Code review.** Find all places in your system where a timeout becomes a final state. What would the third state be called?
3. **Production.** Draw one important request in your system with all layers, and write the timeout and the attempts next to each. Do you find line 2 of the table?
4. **Design.** Write the contract of a call for "create a refund". Then give it to a colleague and ask what they would do after a timeout.

## Common misconceptions

- **"Retries make a system more reliable."** They make *answers* more likely. Without a key, they make the data less reliable.
- **"Outer timeouts just have to be longer."** Longer than all inner attempts together.
- **"If the context is canceled, the work stops."** Only in the places that look at the context, and never at the bank.
- **"The error rate is only 2.4%."** Of *these* 2.4%, one hundred percent were charged. Percentages hide what an error means.

## Interview perspective

You are drawing three services, and the interviewer asks: "And if this one is slow?" Don't say "timeout and retry" and stop there. Say *where* the retry is and why only there, pass on a deadline, calculate 3 × 3 × 3 aloud, and carry the key through the picture with a colored pen. The best moment is the last one: "After the deadline we don't know, so the order goes to *checking*." This sentence shows that you have been on call.

## Solution to the prediction

**30%** of the orders are charged more than once: exactly those whose first call was slow. One was charged 43 times.

The improvement limits the damage to 3 charges, but for the user it gets **worse**: 9.2% instead of 2.7% are told "failed", although they were charged. The order service waits for 2 seconds, and the three attempts behind it need up to 3.

## Summary

Retries, timeouts, deadlines and keys are one protocol that all services in a chain speak together. One layer retries. The remaining time travels with the request. A caller must wait for longer than all attempts behind it. One key goes from the user to the last effect. And after a timeout, the state is "checking", until someone has asked. The first four rules reduce load and damage. Only the fifth one makes the answer true.

## Further reading

- [Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/) — Marc Brooker, Amazon Builders' Library (type: article). How to choose a timeout from latency percentiles.
- [gRPC and Deadlines](https://grpc.io/blog/deadlines/) — gRPC (type: article). Why every call should have one, and how it is passed on.
- [gRPC over HTTP2](https://github.com/grpc/grpc/blob/master/doc/PROTOCOL-HTTP2.md) — gRPC (type: specification). Look for `Timeout`: a duration with a unit, not a point in time.
