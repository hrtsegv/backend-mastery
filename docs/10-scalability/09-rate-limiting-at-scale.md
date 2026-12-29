---
title: "A distributed limit is exact, fast, or independent: choose two"
sidebar_label: Rate limiting at scale
description: "What a rate limit is for, a limiter in one atomic Redis script, four ways to share one limit among 50 instances with their measured errors, what to do when the store fails, and a design exercise at three scales."
---

# A distributed limit is exact, fast, or independent: choose two

A customer writes: "Your API has been refusing me for two days." The limit is 1,000 requests per minute, and the customer sends 40. This is the limiter:

```go
// FLAWED: do not copy
n, err := rdb.Incr(ctx, "limit:"+customer).Result()
if err != nil {
    return false
}
if n == 1 {
    rdb.Expire(ctx, "limit:"+customer, time.Minute)
}
return n <= 1000
```

Two days ago, an instance was restarted exactly between `Incr` and `Expire`. The counter has had no expiry since then. It only grows, and it passed 1,000 long ago. In this limiter there are two more mistakes, and one of them can take down the whole API.

:::tip[Predict first]
A customer may send 1,000 requests per second. You have 50 instances, and each gets 1/50 of the limit: 20 per second. The customer sends 900 per second. How many get through, if they are spread at random over all instances? And how many if the customer uses only 4 connections, so that they reach only 4 instances?
:::

## What a rate limit is for

A rate limit answers the question "how much may *this customer* have?" It is a contract, a protection against abuse, and a way to keep one customer from using what belongs to others. It does **not** protect you against overload. If 5,000 customers each stay just below their limit, you are overloaded, and every single one is within their rights. [Chapter 10](./10-admission-control.md) is about that. You need both:

| | Rate limit | Admission control |
|---|---|---|
| Question | How much may this customer have? | How much can we do *now*? |
| Depends on | the contract | our current state |
| Answer | 429, "you are too fast" | 503, "we are too busy" |
| Active | always | only under overload |

The unit matters as well. If one search costs as much as 200 lookups, then a limit in *requests* limits nothing. Charge what it costs: a lookup takes one token, a search takes 200. For very expensive operations, a limit for *simultaneous* requests is often better than one per second, since it needs no estimate at all. Stripe runs [both kinds](https://stripe.com/blog/rate-limiters) side by side.

## One limiter, done right

[P1.7](../05-go-concurrency/14-project-rate-limiter.md) builds a token bucket in one process. In Redis, the same thing needs two properties. It has to be **atomic**, because between reading and writing, another instance can do the same. And the entry has to **disappear by itself**, in the same step in which it is written.

A token bucket can be stored as a single number: the *moment at which it will be full again*. That makes the script short. (The method is known as GCRA.)

```lua
-- KEYS[1]: the customer.
-- ARGV: microseconds per token, size of the bucket, tokens wanted.
-- Returns 0 if allowed, otherwise the milliseconds until it is worth trying again.
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local per, size, want = tonumber(ARGV[1]), tonumber(ARGV[2]), tonumber(ARGV[3])
local full = math.max(now, tonumber(redis.call('GET', KEYS[1]) or now)) + want * per
local wait = full - size * per - now
if wait > 0 then
  return math.ceil(wait / 1000)
end
local ttl = math.ceil((full - now) / 1000)
redis.call('SET', KEYS[1], string.format('%.0f', full), 'PX', ttl)
return 0
```

- **The clock is the one of Redis.** 50 instances have 50 clocks, and with those, a limit would depend on who is asking.
- **The TTL is set by `SET`**, so there is no moment without one. A bucket that is full needs no entry. 200 ms after the last request, Redis is empty again.
- **A refusal says how long to wait.** That goes into the header `Retry-After` of the 429.

In the lab, 32 clients asked as fast as they could for five seconds, with a limit of 1,000 per second and a burst of 100. Exactly 5,098 and 5,100 requests were allowed in two runs, and 5,100 is what the contract says. One Redis answered between 29,000 and 64,000 of these scripts per second on our laptop, compared with 51,000 to 83,000 plain `GET`s.

The flawed version has its second mistake here: a *fixed window* allows 1,000 requests at 11:59:59 and another 1,000 at 12:00:00. That is twice the limit in one second.

## Fifty instances and one limit

One call to Redis for each request is simple. It also costs a round trip for each request, a server that has to take all requests of all customers, and one more thing that can fail. What are the alternatives? In the simulation, the limit is 1,000 per second with a burst of 100, for 50 instances. The customer first sends 900 per second (allowed), then 10,000 (far too much):

| Method | 900/s, spread over all instances | 900/s on 4 instances | 10,000/s: allowed in the first second | ... later, per second | Calls to the store per second |
|---|---:|---:|---:|---:|---:|
| Each instance allows 1/50 | **688** | **80** | 1,050 | 1,000 | 0 |
| Central bucket, asked each time | 900 | 900 | 1,089 | 1,000 | **10,020** |
| Local count, exchanged every 100 ms | 900 | 899 | 1,148 | 1,009 | 502 |
| Local count, exchanged every second | 900 | **627** | **7,785** | 1,013 | 52 |
| Leases of up to 10 tokens | 899 | 900 | 1,088 | 1,000 | 1,587 |
| Leases of up to 50 tokens | 885 | 900 | 1,089 | 1,000 | 1,591 |

**Dividing the limit is wrong for honest customers.** With 900 requests per second, this customer is within the contract and loses a quarter of them. By chance, some instances get more than 20 in a second, and others fewer. With 4 connections, 91% are refused. This method only works if every customer reaches all instances evenly and *in large numbers*. In general, that is the case for the total, and not for one customer.

**The central bucket is exact.** Its load is the load of the whole API, *including everything that is refused*. An attack with a million requests per second is an attack on your Redis. This was the third mistake in the flawed limiter. If Redis fails, it returns `false` for everybody.

**Exchanging totals is nearly exact**, with 502 calls per second instead of 10,020. Each instance decides alone with the last known total plus its own requests, and it reports ten times per second. So 50 instances make 500 calls for this customer, however many requests arrive. The price is an error, and you can estimate it:

> possible excess ≈ requests that arrive during one interval

With 100 ms, that is hardly noticeable. With one second, 7,785 get through in the first second, because each of the 50 instances believes that the whole bucket belongs to it.

There is a second, less obvious error in this line: 627 instead of 900 with four instances. In one second, each of them uses 225 tokens and reports them all at once, but the bucket only holds 100. So it goes into debt, and the customer is refused until the debt has been paid. **The burst must be larger than what is used in one interval.**

**Leases** turn this around. An instance fetches ten tokens at once and spends them without asking. It never allows too much. In return, tokens may lie unused in the wrong place, as you can see with 50 per lease. For a customer below the limit, it saves about 90% of the calls. If the store says no, the instance remembers that for 50 ms, so an attack doesn't reach the store.

So the three properties of the title are: **exact** (never above the limit), **fast** (no round trip), and **independent** (works without the store). The central bucket is exact. The shares are fast and independent. Counting and exchanging is fast, and somewhat independent. Leases are exact and mostly fast. There is no solution with all three, because an exact limit *is* a common number, and a common number has to be asked for.

**[Common practice]** For most APIs, being wrong by 10% for a second is harmless. The limit was a round number that somebody chose. Exactness matters when money is attached to every request, and then it is not a rate limit but a **quota**. That belongs in a database, with a transaction.

## When the store fails

Decide this before it happens:

- **Fail open:** allow everything. The normal choice for limits that ensure fairness. Admission control must then hold the line.
- **Fail closed:** refuse everything. Right where the limit *is* the protection, for example ten login attempts per hour.
- **Fail to local:** each instance continues alone, with a generous share, such as three times 1/50. Usually the best one, and the least code if you use totals or leases anyway.

In all cases, the call to the store needs a very short timeout, such as 5 ms. A limiter that waits for a slow Redis for two seconds is itself the outage.

## Which key?

The hardest question is not how to count, but *what*:

- **Per IP address:** behind one address there may be a whole company or a mobile network, and an attacker has thousands. Only useful as a rough first filter.
- **Per user or API key:** the normal case. It requires that you know who it is *before* the expensive part.
- **Per customer and endpoint:** so that a nightly export doesn't block the checkout of the same customer.
- **Total per customer, over all keys:** otherwise a customer just creates ten of them.

And tell the customers. Send `Retry-After` with every 429 ([RFC 6585](https://www.rfc-editor.org/rfc/rfc6585#section-4)), and the remaining budget with every *successful* answer as well. An [IETF draft](https://datatracker.ietf.org/doc/draft-ietf-httpapi-ratelimit-headers/) defines headers for this. Clients that know their limit don't run into it.

## Design exercise: one limiter at three scales

Work in writing, 45 minutes. For each scale: the method, where the state is, how large the error can be, what happens on a failure, and the load on the store.

1. **One region**, 10 instances, 2,000 requests per second, 500 customers. The limits are in the contract.
2. **One region**, 500 instances, 500,000 requests per second, one million API keys. A single customer may use up to 5% of the total. Attacks happen.
3. **Five regions**, 100 to 250 ms apart, 2 million requests per second. The contract promises *one* worldwide limit per customer.

<details>
<summary>Solution</summary>

**Scale 1: the central bucket.** 2,000 scripts per second are less than a tenth of what one Redis can do. The result is exact, and the round trip within the zone costs less than a millisecond. Timeout 5 ms, then fail to local with three times the share. Error: none in normal operation. During a failure of Redis, up to 3 × the limit. A second system for this scale would be a mistake.

**Scale 2: leases, or totals exchanged every 100 ms.** With a central bucket, the store would need 500,000 scripts per second, plus the attacks. That is ten or more Redis nodes only for counting, and the largest customer (25,000 per second) would be a [hot key](./05-partitioning-and-sharding.md) that half fills one node alone.

- Divide the keys among several Redis nodes by hash. Lease size = what one instance uses for this customer in about 100 ms: 25,000 / 500 × 0.1 = 5 tokens for the largest one. For small customers, 1.
- So the large customer causes 25,000 / 5 = 5,000 calls per second instead of 25,000.
- Refusals are remembered locally for 50 ms. An attack with one key then costs at most 500 instances × 20 = 10,000 calls per second, however large it is.
- Most of the million keys send a request every few minutes. They go directly to the central bucket, and need no lease.
- Error: with leases, never too many. Unused tokens: at most 500 × 5 = 2,500, a tenth of a second for this customer.
- For attackers without a valid key, a limit per IP address at the edge, before all of this.

**Scale 3: a budget for each region, rebalanced slowly.** A question to another continent costs up to 250 ms, more than most requests. So no request may wait for one.

- Each region has a share of the limit and enforces it as in Scale 2. The shares start in proportion to yesterday's use of this customer.
- Every few seconds, the regions report their use, and a central process moves shares to where they are needed. It can fail for minutes without anyone noticing.
- Error: a customer who suddenly moves to another region gets too little for some seconds. To avoid that, let each region go to 120% of its share for a short time. Then the worldwide total can be 20% too high for those seconds.
- **Change the contract.** "1,000 per second worldwide, measured over 10 seconds, with a tolerance of 20%" can be implemented. "Exactly 1,000 at each moment" can't be, at this distance, without the round trip.

**What weak answers miss.** At Scale 1, they build Scale 2. At Scale 2, they forget the refused requests and the hot customer. At Scale 3, they look for a technique and don't see that the promise is the problem.

</details>

What's still missing is the number itself. [Module 20](../20-system-design/05-rate-limiter.md) shows how to find it, and why three limits with the same average refuse 71, 524 or 3,659 good customers.

## What breaks this design?

- **The limiter behind the expensive part.** If you check the limit after authentication, parsing and a database query, a refused request costs nearly as much as an accepted one.
- **The retries of your own clients.** A library that immediately repeats a 429 doubles the traffic that you wanted to limit. Respect `Retry-After`, with jitter, or all come back in the same second.
- **Changing the limit.** A customer pays for more, and 50 instances have the old number in their cache. Decide how long that may take.
- **Counting twice.** A request passes through the gateway and three services, and each one takes a token from the same bucket.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/limitlab     # less than 1 second, no server needed

# 10 seconds, the script on a real Redis:
(cd 09-caching && docker compose up -d --wait redis)
go run ./10-scalability/limitlab -redis 127.0.0.1:56379
(cd 09-caching && docker compose down)
```

Change the burst from 100 to 1,000. Predict which of the errors in the table disappear, and which one becomes worse. (The measurements used Redis 8.12.2, Go 1.26.6 and a Ryzen 7 5800U on battery, with a direct connection to the container.)

## Exercises

1. **Implementation.** Extend the script by a second bucket that must allow the request as well: 100 per second *and* 10,000 per day. Neither may lose tokens if the other one refuses.
2. **Estimation.** 80 instances exchange totals every 250 ms. A customer with a limit of 200 per second suddenly sends 5,000. How many get through in the first second at most?
3. **Production.** Look at the 429 responses of an API that you operate. How many customers get them, and how many of these *noticed*? Do your own clients respect `Retry-After`?
4. **Security.** Design the limit for password attempts. Which keys, which numbers, and what happens when the store fails? How do you prevent an attacker from locking out a real user?

## Common misconceptions

- **"The rate limit protects us from overload."** Only from single customers. The sum of all allowed requests is usually far above your capacity.
- **"An accurate limiter is a better limiter."** Exactness costs a round trip per request. Ask who needs it.
- **"`INCR` is atomic, so the limiter is correct."** Each command is atomic. Two of them are not.
- **"A share for each instance is good enough."** For the total, perhaps. For a customer with four connections, it is 4/50 of what they pay for.

## Interview perspective

"Design a rate limiter" is one of the most frequent questions, and a token bucket in Redis is the expected answer. Give it in two minutes, including the atomic script and the TTL. Then use the rest of the time for the interesting part: how exact it must be, what the refused requests cost, what happens when Redis fails, and at which scale you would switch to leases. Say what the error is *in numbers*. Hardly anybody does.

## Solution to the prediction

Spread over all instances, **688** of 900 get through, although the customer stays below the limit. With 4 connections, it is **80**.

## Summary

A rate limit enforces a contract with one customer. It doesn't protect against overload. In one store, a short atomic script with the clock of the store and a TTL is enough. Among many instances, you choose: ask each time and be exact, exchange totals and accept an error of one interval, or lease tokens in advance. Dividing the limit equally punishes honest customers. Remember refusals locally, decide what happens without the store, count by cost, and tell the customers where they stand.

## Further reading

- [Scaling your API with rate limiters](https://stripe.com/blog/rate-limiters) — Paul Tarjan, Stripe (type: article). Four limiters for four purposes, in the order in which to build them.
- [RFC 6585, Section 4](https://www.rfc-editor.org/rfc/rfc6585#section-4) — IETF (type: standard). The definition of 429.
- [Handling Overload](https://sre.google/sre-book/handling-overload/) — Site Reliability Engineering, Google (type: book chapter). Limits per customer, in CPU seconds instead of requests.
