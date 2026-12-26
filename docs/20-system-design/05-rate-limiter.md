---
title: "The limiter worked perfectly, and refused the best customers"
sidebar_label: "Case study: rate limiter"
description: "Counting requests is solved. Choosing the number isn't. Eight limits replayed against an hour of traffic from 5,000 customers: three with the same average refuse 71, 524 or 3,659 good customers. Then rules as data, a dry run, exceptions that end, and an answer that customers can use."
---

# The limiter worked perfectly, and refused the best customers

*This story is constructed. The numbers are calculated below.*

A company has an API that checks and corrects addresses. A few customers copy everything they can get, so there's going to be a limit. Somebody asks what others do, and "100 per minute" sounds sensible. The code is tested. It counts exactly, and it even survives a failure of Redis. On Tuesday morning, it's switched on.

At nine o'clock, 746 of the 750 customers who fetch their new addresses once an hour have errors. So does every third website. The support team turns off the phone. In the afternoon, the limiter is switched off again, and the ones who copy everything are back as well.

Nobody had made a mistake in the code. The mistake was the number.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). The company has 40 teams with their own APIs, 500,000 requests per second, and wants one limiter for all. [Module 10](../10-scalability/09-rate-limiting-at-scale.md) has shown how to count: the script, 50 instances with one limit, and what to do without Redis. Use that, and design the rest.

Predict as well: (a) "1,000 per minute" and "17 per second" allow the same amount. Which one refuses more good customers? (b) No customer may have more than 40 requests open at the same time. How much of the bad traffic disappears?
:::

## The hard part

*Find a number that stops one customer and that 4,950 others never notice. And know that before it's switched on.*

A limiter is one of the few parts of a system whose job is to refuse paying customers. So this design isn't about counting. It's about the way from "we need a limit" to a number that you can defend.

## An hour of traffic

`replaylab` plays one hour of 5,000 customers. Try to guess from the table who's going to be a problem:

| | Customers | Requests | Per second, median | In the busiest second |
|---|---:|---:|---:|---:|
| Websites, people click | 3,000 | 3.3 million | 0.14 | **58** |
| Servers, evenly | 1,200 | 3.2 million | 0.43 | 5 |
| Exports, once an hour | 750 | 1.8 million | 0.45 | **258** |
| A loop by mistake | 40 | 18.5 million | 78 | 421 |
| Copies everything | 10 | 23.6 million | 659 | 748 |

The last two groups are 1% of the customers, and they make 84% of the requests. That's usual for APIs. It's a reason for a limit, and it's also 84% of the bill.

Now look at the last column. Good customers aren't steady. A page sends dozens of requests at the same moment, and then there's nothing for four minutes. An export sends everything as fast as the answers come. On average, these two are the *smallest* customers. In their busiest second, they look like an attack.

## Eight limits, the same hour

| Limit | Websites hit | Servers hit | Exports hit | Bad requests refused |
|---|---:|---:|---:|---:|
| 100 per minute | 1,051 | 154 | 746 | 100% |
| 1,000 per minute | 0 | 0 | **524** | 96% |
| 17 per second | **2,903** | 6 | 750 | 96% |
| Bucket: 17/s, 17 at once | 2,893 | 0 | 750 | 96% |
| Bucket: 17/s, 200 at once | 3 | 0 | 730 | 96% |
| **Bucket: 17/s, 5,000 at once** | 0 | 0 | **71** | 96% |
| 40 in parallel | 0 | 0 | 0 | 8% |
| Bucket with 5,000, and 40 in parallel | 0 | 0 | 71 | 96% |

"1,000 per minute", "17 per second" and "a bucket with 17 per second that holds 5,000" are the same average. They protect you equally well, 96%. But they refuse 524, 3,659 and 71 good customers.

That's the most useful result in this chapter: **the rate decides how well you're protected, and the burst decides who suffers.** Most discussions are only about the first number.

The limit for requests in parallel hurts nobody. It also removes only 8%, because somebody who copies everything does it with 30 connections, patiently. It's the right tool for something else: requests that are expensive. If one search needs two seconds of CPU, then "20 at the same time" is a limit that you can explain without any estimate.

GitHub combines all three kinds in [its API](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api): 5,000 requests per hour, at most 100 at the same time, and 900 *points* per minute for one endpoint, because not every request costs the same.

### How large should the bucket be?

Ask the traffic. For each good customer, the lab calculates the smallest bucket with which nothing would have been refused:

| Rate | Half of them need | 99% | 99.9% | All |
|---|---:|---:|---:|---:|
| 1 per second | 65 | 11,593 | 29,698 | 37,991 |
| 17 per second | 53 | 5,772 | 14,609 | 20,071 |
| 200 per second | 8 | 2,252 | 5,190 | 13,791 |

Half of the customers need a bucket of 53, and the last one needs 20,071. There's no number that fits everybody. So take the line for 99.9%, and *talk* to the five who are left. You know their names.

Then ask the more important question: why do 750 customers fetch thousands of addresses one by one? Because there's nothing else. One endpoint that returns all changes since yesterday in a file would replace 1.8 million requests per hour. **[Common practice]** The best limiter is often a better endpoint.

## From a number to a rule

What the company needs isn't a library that counts. It needs a *procedure* for rules, for 40 teams. So a rule is data, with an owner and a mode:

```yaml
- name: addresses-read
  owner: team-addresses
  match: {method: GET, route: /v1/addresses/*}
  key: customer              # and not the API key: they'd make ten
  rate: 17/s
  burst: 15000
  mode: dry-run              # later: enforce
  without_redis: allow
- name: addresses-read-acme
  exception_to: addresses-read
  customer: acme
  burst: 60000
  until: 2027-03-31
  reason: "moves to the new export, ticket 4711"
```

And every rule takes the same way:

1. **Replay.** Take a week of the access log and let the rule decide. That's this lab with your data. It takes an hour, and it would have saved the Tuesday.
2. **Dry run.** The rule runs in production and decides, but it refuses nobody. It only writes down whom it *would* have refused. Stripe does this for [each of its limiters](https://stripe.com/blog/rate-limiters).
3. **Read the list, with names.** "0.3% of the requests" says nothing. "Our second largest customer, every night at two" does.
4. **Tell them**, with a date, their own numbers, and what they should do.
5. **Switch it on in steps**, for new customers first. They have no old habits.
6. **Look again after a year.** Customers grow. If somebody reaches 70% of a limit, call them before the limiter does.

The exception in the example has an end and a reason. Without those, half of the large customers have an exception after two years, and nobody knows why.

## What does the customer see?

A refusal is a message to a developer who's looking for a bug at the moment. So tell them everything:

```http
HTTP/1.1 429 Too Many Requests
Retry-After: 12
RateLimit-Policy: "addresses-read";q=15000;w=882
RateLimit: "addresses-read";a=0;w=12
Content-Type: application/problem+json

{"title": "Too many requests",
 "detail": "Rule addresses-read: 17 per second, up to 15000 at once.",
 "help": "https://docs.example/limits#export"}
```

The two `RateLimit` headers come from an [IETF draft](https://datatracker.ietf.org/doc/draft-ietf-httpapi-ratelimit-headers/) that isn't a standard yet; version 12 names the quota, the window in seconds, and what's available. Send them with *successful* answers as well. A client that sees its limit coming doesn't run into it.

The second part is a page for the support team: one customer, the last 24 hours, their requests as a curve, the limit as a line, and what was refused by which rule. Without this page, every refusal turns into a question to the team that built the limiter. Forty teams have many customers.

## The architecture

```mermaid
flowchart LR
  C[Customer] --> G["Gateway or library<br/>in every instance:<br/>decides alone"]
  G --> T[API of the team]
  G <-->|"small portions,<br/>not every request"| R[("Redis<br/>per region")]
  D["Rules<br/>checked, with history"] -->|within seconds| G
  G -.->|whom, how often,<br/>which rule| S[("Statistics<br/>dry runs, support page")]
```

The decision is made in the instance, before the expensive part and after the login. Redis only connects the instances, with [leases or totals](../10-scalability/09-rate-limiting-at-scale.md#fifty-instances-and-one-limit). The rules are distributed like feature flags, and the [next chapter](./06-feature-flags.md) is about that.

| Rejected | Because | What would change our mind |
|---|---|---|
| A central service that's asked for each request | a round trip for everybody, and its failure is the failure of 40 APIs | money depends on each request. Then it's a quota, in a database |
| Each team builds its own | 40 answers to "why was I refused?" | only two teams |
| Only the limits of the CDN, per IP address | it doesn't know customers. A company behind one address is hit, and a scraper with 10,000 addresses isn't | an API without a login |
| No limit, more servers instead | 84% of the servers would work for 50 customers | the traffic is what you sell |

**Promises.** The limiter adds less than a millisecond. If it fails, requests get through. A customer below the limit is *never* refused; one above may get a few percent more. That order is on purpose: the wrong refusal is the expensive mistake.

**Five failures.**

1. *Redis is away.* Each instance continues with its own share, multiplied by three.
2. *Somebody writes 17 per minute instead of per second.* A rule that would refuse more than 5% of all requests goes back to "dry run" by itself and calls its owner. This one safeguard is worth more than any review.
3. *Customers repeat at once.* Refusing costs CPU too. Whoever ignores `Retry-After` for minutes gets the connection closed.
4. *Everybody comes back at the same second.* 750 exports start at the full hour, and all read "try again in 12 seconds". Add a random part.
5. *The limiter itself is slow.* It has 5 ms, and then it says yes.

**Attackers.** They make new accounts, so there's a limit for *new accounts*. They use many addresses, so there's a rough limit before the login. And they try to find out which requests are expensive ([Module 19](../19-security/11-replay-and-abuse.md)).

**What we watch.** Refused requests per rule and customer; the share that would have been refused in the dry run; how often the limiter was too slow. An alert if a *paying* customer is refused for the first time.

## Ten times, a hundred times

The counting scales with the leases, and [Module 10](../10-scalability/09-rate-limiting-at-scale.md#design-exercise-one-limiter-at-three-scales) calculates it up to five regions. What grows here is something else: the number of rules. With 40 teams and three rules each, one person can read them. At 400 teams with exceptions, nobody can. Then you need a rule for rules: a default for everybody, a check for each change, and exceptions that end by themselves.

## What breaks this design?

- **The replay only knows the past.** The customer who starts tomorrow isn't in the log. A generous burst is the only answer to what you don't know.
- **The average customer doesn't exist.** The websites had a median of 0.14 requests per second and a burst of 58. A limit from averages always hits the ones with the bursts.
- **Limits become prices.** One day, sales sells "higher limits". From then on, your limiter is a billing system, and "a few percent more" isn't good enough any more.
- **One key for two purposes.** The customer's nightly export uses up the bucket, and then their checkout page is refused. Separate rules for separate endpoints.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/replaylab     # 3 s
```

1. Find a rule that hits fewer than ten good customers and still refuses 90% of the bad requests. Which of the three numbers did you have to change most?
2. All exports start exactly at the full hour, and not at a random minute. (Change `r.Float64() * 1800` to 0.) Predict how much the table changes, and then look. What do your servers notice that no line of the table shows?
3. Replace the generated traffic with one hour of your own access log: customer, time, duration. Try the limit that's in production right now.

## Exercises

1. **Calculation.** A bucket holds 5,000 and fills with 17 per second. An export needs 20,000 requests and sends 250 per second. When is the first one refused? How long does the export take if it always waits as long as it's told?
2. **Decision.** Rate, burst, or parallel requests: which limit fits (a) a login, (b) a search that costs 2 seconds of CPU, (c) sending text messages, (d) reading single articles?
3. **Debugging.** Since the limiter was switched on, the number of requests has *doubled*. All servers are healthy. What do you suspect, and which three lines do you look for in the log?
4. **Design.** Write the letter to the customer from the exception above. It says what changes, when, why, and what they should do. At most eight sentences.

## Common misconceptions

- **"Others have 100 per minute, so we take that."** They have other customers. Look at yours.
- **"Per second is stricter than per minute, so it's better."** It's equally strict for the bad ones, and much stricter for browsers.
- **"A limit protects us from overload."** 4,950 customers below their limit can overload you as well. That's what [admission control](../10-scalability/10-admission-control.md) is for.
- **"429 is an error of the client."** Often it's an error of the number.

## Interview perspective

"Design a rate limiter" usually turns into a talk about token buckets and Redis. Do that in ten minutes, and then ask: "How do we choose the numbers?" Hardly anybody does. Explain the dry run, and why the burst matters more to customers than the rate. If you're asked about failure, say which mistake is worse: letting through too much for a minute, or refusing a paying customer. The whole design follows from that answer.

## Solution to the prediction

(a) **"17 per second"**, by far. It hits 3,659 good customers, and "1,000 per minute" hits 524. Both let the same amount through, and both refuse 96% of the bad requests. (b) **Only 8%.** Those who copy everything do it with few connections, but all day long. A limit for parallel requests protects expensive endpoints. It doesn't stop a patient scraper.

## Summary

- Counting is the easy part. The number has to come from your own traffic.
- The rate protects you. The burst decides which good customers you lose.
- Replay, dry run, a list with names, a letter, small steps. In this order.
- Rules are data with an owner. Exceptions have an end and a reason.
- A refusal says which rule, how much, and when to try again.

## Further reading

- Paul Tarjan, [*Scaling your API with rate limiters*](https://stripe.com/blog/rate-limiters) (type: article). Four kinds of limiters in one company, the dry run, and the switch to turn them off.
- GitHub, [*Rate limits for the REST API*](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api) (type: documentation). Read it as a customer. What do you still not know after a refusal?
- [*RateLimit header fields for HTTP*](https://datatracker.ietf.org/doc/draft-ietf-httpapi-ratelimit-headers/) (type: draft of a standard). The section about security considerations explains what the numbers tell an attacker.
