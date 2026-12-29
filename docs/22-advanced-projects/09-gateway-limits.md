---
title: "The rule was for the attacker, and it hit 600 employees"
sidebar_label: "P4.2: Identity and limits"
description: "Milestone 3 of the API gateway. In which order to check when somebody sends 200,000 wrong tokens per second, why a limit per address hits an office and not the attacker, and how places, time, repeats and broken instances work together without getting in each other's way."
---

# The rule was for the attacker, and it hit 600 employees

*This story is constructed. The numbers below are from the lab.*

On Tuesday, somebody sends wrong tokens to the gateway, a few thousand per second. Each one has to be checked, and the processors are busy with signatures. So on Tuesday evening, there's a new rule, right at the entrance: at most 20 requests per second from one address.

On Wednesday at 9:00, the largest customer calls. In their office, 600 people start to work, and nine of ten clicks end with "too many requests". For the internet, the whole office has *one* address.

The attacker noticed nothing. They had enough addresses.

Two rules would have been right, and it was the order that made them wrong: the gateway counted people before it knew who they were.

:::tip[Predict first]
The gateway can do four things: check a *signature* (50 µs), look up a *token that it has checked before*, *count per address*, *count per customer*. (a) Write down your order. (b) 200,000 wrong tokens per second come from 500 addresses. How many processors are busy with signatures if you check them first? (c) And now from 200,000 addresses, one per second each. Which order helps?
:::

## What does an order cost?

`doorlab` measures the steps, and then plays 10,000 honest requests per second from homes, 300 from an office with one address, and 200,000 wrong tokens. 1% of the honest customers have a new token that nobody has checked before.

One signature takes about 50 µs. Looking up a token that's known takes 0.2 µs, and counting 0.1 µs. So a wrong token costs 250 times as much as a good one. That's the attacker's lever.

**From 500 addresses:**

| Order | Processors busy | Office refused |
|---|---:|---:|
| 1. signature first | **about 10** | 0% |
| 2. count each address, then the rest | 0.7 | **91%** |
| **3. known token, then count *failures* per address, then signature** | **0.2** | **0%** |

*(Ryzen 7 5800U, Go 1.26.6. The first line was between 9.6 and 11.8 in six quiet runs, and 14.4 right after another program had kept the processor busy. In all three orders, no home was refused.)*

Order 2 is the story. Order 3 is better in *both* columns, because of two ideas:

**Whoever is already known doesn't stand in line.** Nearly all honest requests have a token that was checked a moment ago. They're through before anything is counted.

**Count what's wrong, not what's there.** An office with 600 people sends many requests and hardly any wrong tokens. An attacker sends nothing else. So the bucket of an address isn't emptied by requests, only by failures.

**From 200,000 addresses:**

| Order | Processors busy | Known customers refused | New tokens refused |
|---|---:|---:|---:|
| 1. to 3., each of them | about 10 | 0% | 0% |
| 4. like 3., and at most 2 processors for signatures | **2.1** | 0% | **about 80%** |

One wrong token per second and address. No counter per address notices that, and the first three orders are all equally helpless. Only a limit for the *work itself* helps: whatever happens, signatures get two processors.

That has a price, and it's in the last column. Four of five people who log in now don't get in. Everybody who's already logged in notices nothing. **It's a choice between "some can't log in" and "nobody can do anything".** Write it into your `DESIGN.md`, because somebody will ask you on the day itself.

(There's a way to improve the last column a lot. It's exercise 1.)

:::note[One more place where time disappears]
Before the first check, there's already the connection. A handshake with TLS costs twenty times as much as a signature ([Chapter 11](./11-gateway-in-operation.md)). Somebody who opens a new connection for each wrong token has a better lever than the token. So limit new connections per address, too.
:::

## Remembering a token

Remembering is what makes order 3 possible, and it's a promise about security. The specification allows one minute, and four details decide whether you keep it:

- **Never beyond `until`.** A token that ends in 10 seconds is remembered for 10 seconds. One of the planted errors forgets that.
- **Remember a hash, not the token.** The table of remembered tokens is a list of keys to all customers. A memory dump shouldn't contain it.
- **Don't remember wrong tokens**, or only in a small table of its own. Otherwise the attacker fills your memory with rubbish and pushes the good ones out.
- **Many requests with the same new token at once** need one check, not fifty: [single flight](../09-caching/06-stampedes-and-hot-keys.md).

And if `Check` itself needs the network, and that network is away? Then known tokens go on for up to a minute, and new ones get a 503 and not a 401. "I can't check that at the moment" and "this is wrong" are two different answers. An app that gets a 401 throws its token away, and then a million people log in again.

## Four limits, and how they get in each other's way

You have built each of these before. In a gateway, all of them see the same request:

| Limit | Protects | From |
|---|---|---|
| per customer: `PerSecond`, `Burst` | the other customers | one that asks too often |
| per service: `MaxOpen` | the other services | one that hangs |
| per service: a budget for repeats | the service itself | the gateway |
| per instance: a break after failures | the customers | an instance that's away |

**`MaxOpen` in numbers.** A service gets 100 requests per second and normally needs 20 ms. Two are open at a time. Now it hangs, and `Timeout` is 4 s: 400 are open. If the gateway allows 1,000 altogether, three such services are enough to block everybody. With `MaxOpen: 50`, the first one fills its places after half a second. From then on, its customers get a 503 *immediately*, and nobody else notices anything ([Module 17](../17-reliability/05-breakers-and-bulkheads.md)).

**A place has to be given back, always.** After an answer, an error, the end of the time, a customer who leaves, and a panic. If one path is missing, the service loses places for ever, and only a restart helps. Take the place and write the `defer` in the next line.

**The budget for repeats.** One attempt more for 1% of the requests is nothing. But if a service fails for *everybody*, the second attempt doubles its load. So a budget: one repeat for every five requests ([Module 6](../06-go-production/10-client-resilience.md#budgets-and-where-the-deadline-comes-from)). And a minimum, or a service with two requests per minute will never get a second attempt. Envoy uses [20%, and at least three at a time](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/circuit_breaker.proto). For the bench: a stock of 50, and at least 10 new ones per second.

**A break for an instance.** If you can't connect, don't ask this instance for the next two seconds. That saves every customer the second that connecting may take. But if *all* of them have a break, ask all of them anyway:

> Never let your own opinion about the instances take the last one away.

A wrong opinion is common: the network of the *gateway* has a problem, and suddenly all services look dead. Envoy calls it [panic](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/outlier), and normally removes only a small part.

### How they get in each other's way

- **The 429 comes before the place.** Otherwise a greedy customer takes places only to be refused afterwards.
- **A repeat keeps its place.** It doesn't take a second one. If it did, a service at its limit would never get a second attempt.
- **503 isn't an error of the service.** If your break for instances, or your alarm, counts your own refusals, the gateway will declare a service dead that it doesn't even ask.
- **Twenty gateways, one limit.** 10 per second for a customer is half a request per gateway and second, and a `Burst` of 20 is one. Then a page that loads ten pictures fails by chance. Either the limit is large enough to be divided, or the gateways have to share their counters ([Module 10](../10-scalability/09-rate-limiting-at-scale.md#fifty-instances-and-one-limit), [Module 20](../20-system-design/05-rate-limiter.md)). `MaxOpen` is per gateway, too.

## What does a refusal say?

| Status | Whose fault? | What should the app do? |
|---|---|---|
| 401 | the customer's | get a new token, once |
| 429 | the customer's | wait for `Retry-After`, then again |
| 503 with `no` | ours | try again a little later, with chance |
| 502 with `no` | ours | try again |
| 502 or 504 with `maybe` | ours | ask for the result, or use a key |

An app has to be able to react without a person reading the text. If your 429 and your 503 look the same, a customer who's asking too often thinks that you're broken, and opens a ticket.

## Milestone 3: `identity`, `limits`

1. **`identity`** first. Delete what the customer has sent in *your* headers before you write your own, on public routes, too. There, nobody was asked, so there's no `X-Customer`.
2. **The table of remembered tokens** needs an upper limit, and something that throws out old ones. Test it with a million different tokens.
3. **`limits`.** Take a fixed clock from `time.Now()`. In the bench, time is virtual and works by itself.
4. **Then order 4**, with your own numbers. The bench knows nothing of it. Write a test that sends 100,000 wrong tokens and looks at the time that a good one needs.
5. **An alarm for each limit.** A limit that's reached and that nobody sees is a riddle for the support team.

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/doorlab   # 12 s, on battery and quiet
```

1. In the office, one old app sends a wrong token with every tenth request (`wrong = true` for a tenth of `case x < honest+office`). Predict the columns "office" and "new tokens" for order 3 with 500 addresses. Whom does the counter for failures hit now?
2. Give order 4 half a processor instead of two. Who pays for it?
3. Double the number of strangers, `strange`. Which numbers double, and which ones don't move at all?

## Exercises

1. **Design.** Improve order 4. 80% of the people with a new token can't get in, although most of them were here yesterday. The gateway knows something about them that it doesn't use yet. What is it, and how would you divide the two processors?
2. **Calculation.** A service answers 200 requests per second in 50 ms each. How many places does it need on average? What do you choose for `MaxOpen` if there are four gateways? And for how long does a hanging service with `Timeout` 4 s get requests until it's full?
3. **Debugging.** After a restart of the token service, the gateway is fine again, but for one route, all requests get a 503. The service behind it is healthy and has *no* open requests. What has happened, and which test finds it?
4. **Decision.** Customers with an expensive contract want to get through during an attack. Where in the order does the contract come in, and why can't it be further ahead?

<details>
<summary>Solutions</summary>

1. The **address**. If a good token has come from it before, it's
   probably a home and not an attacker. Give one processor to
   signatures from addresses like that, and one to all others. In
   `doorlab`, this lowers the last column from about 80% to 18%, and
   only one processor is busy instead of two. An attacker with
   *one* good token can spoil one address, not all of them. The
   list needs a limit and an end (a day).
2. 200 × 0.05 = **10** at a time, over all gateways, so 2.5 each. For
   peaks, take four times as much: `MaxOpen: 10` for each. When it
   hangs, 50 requests per second arrive at each gateway, and 10
   places are full after **0.2 s**. After that, 2.5 requests per
   second get in, whenever a place becomes free after 4 s.
3. Places weren't given back. The path was probably "`Check` returned
   an error after the place was taken", which also means that the
   order is wrong: 401 comes before 503. A test: 1,000 requests with
   every kind of failure, then the counter of open requests has to
   be 0. The level `limits` does that for timeouts.
4. After the customer is known, so after the known token or the
   signature. It can't be further ahead, because before that, anybody
   could *say* that they have an expensive contract. For known tokens,
   that's early enough: they don't stand in line anyway.

</details>

## What breaks this design?

- **An attacker with good tokens.** Somebody creates 10,000 accounts. All checks pass. Then only the limit per customer helps, and one per *new* customer.
- **IPv6.** One home has billions of addresses. Count networks (/64), not addresses. **[Common practice]**
- **A proxy in front of you.** Then all requests come from *its* address. You need the real one, from a header that only this proxy may write ([Module 19](../19-security/10-two-parsers.md#whose-address-is-this)).
- **A limit that nobody has looked at for two years.** The customer has grown. Report who has reached 80%.

## Common misconceptions

- **"Check cheap things first."** Counting is cheap, and as the first step it was the worst one for honest customers. Cheap *and right* is what you want.
- **"A limit per address stops attackers."** It stops those with few addresses, and every office.
- **"A circuit breaker protects the service."** In a gateway, it mostly protects the *others*: the places, the connections, the time.
- **"More attempts mean fewer errors."** Until the service is slow because of the attempts.

## Interview perspective

"In which order does your gateway check things?" It sounds like a small question. Draw the two attacks, few addresses and many, and show that no order survives the second one. Then the sentence that interviewers remember: "I limit the *work*, not the requests, and I've decided who pays for it: people who log in during an attack." If they ask for a circuit breaker, explain the last-instance rule before they do.

## Solution to the prediction

(a) Known token, failures per address, signature, then count per customer. (b) 200,000 × 50 µs = **10 processors**. (c) **None.** Only an upper limit for signatures helps, and then most people with a new token are refused.

## Summary

- Known customers first, then count failures, then the expensive check.
- Against many addresses, no counter helps. Limit the expensive work, and decide who pays.
- A 401 for "I can't check" makes a small outage large.
- A place that's taken has to be given back on *every* path.
- Repeats get a budget with a minimum. And your own opinion must never take away the last instance.

## Further reading

- [Envoy: Outlier detection](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/outlier) (type: documentation). How many ways there are to consider an instance broken, and what keeps the gateway from removing all of them.
- [Envoy: Circuit breakers](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/circuit_breaker.proto) (type: reference). Read only `RetryBudget`: three fields, and each one is a paragraph of this chapter.
- [Using load shedding to avoid overload](https://aws.amazon.com/builders-library/using-load-shedding-to-avoid-overload/) — David Yanacek (type: article). What a refusal costs, and why it has to be cheap.
