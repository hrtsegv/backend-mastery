---
title: "One click, 72 calls, and the last one comes 24 seconds after the user has left"
sidebar_label: Timeouts across the call graph
description: "Five services with reasonable timeouts and retries, and what they do together: a wait of 61 seconds, 72 calls to a sick database, attempts whose result nobody can receive. Three numbers for every call chain, a test that finds the mistakes, and a repair that starts at the user."
---

# One click, 72 calls, and the last one comes 24 seconds after the user has left

*This story is constructed. The numbers are measured below.*

After an outage of the database, five teams compare their settings. The app waits 30 seconds and tries twice. The gateway waits 15 seconds, also twice. The order service: three times 10. Payments: three times 5. The database driver: twice 5. Each team can explain its numbers, and each has read somewhere that you need timeouts and retries.

Then somebody multiplies.

:::tip[Predict first]
The database hangs, and a user clicks once. How long does the user look at the spinning wheel, how many queries does the database receive for this click, and how many of them does it receive after the user has already seen the error message?
:::

## Every setting is right, and the sum is wrong

[Module 6](../06-go-production/10-client-resilience.md) dealt with *one* client: which errors it may repeat, how long it pauses, and how a budget limits the retries. [Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md) dealt with one call between two services. This chapter is about the whole chain, because these settings belong to different teams, and nobody looks at them side by side.

`graphlab` does that. It reads the chain as a table and calculates:

| Layer | Attempts × timeout | Pause | Can take in total | Caller waits |
|---|---:|---:|---:|---:|
| App | 2 × 30 s | 1 s | 61 s | – |
| Gateway | 2 × 15 s | – | 30 s | 30 s |
| Orders | 3 × 10 s | 1 s | **32 s** | **15 s** |
| Payments | 3 × 5 s | 1 s | **17 s** | **10 s** |
| Database driver | 2 × 5 s | – | **10 s** | **5 s** |

Three numbers describe every chain:

**1. How long does the user wait at most?** 61 seconds. Hardly anybody stays that long. They reload the page, and a second chain starts next to the first.

**2. How many calls arrive at the end?** Attempts multiply: 2 × 2 × 3 × 3 × 2 = **72**.

**3. Which attempts are pointless?** Look at the last two columns. If a layer can take longer than its caller waits, then the caller has gone before the last attempt has begun. Three of the five layers have this mistake. The third attempt of the order service has never helped anybody. It can only do harm.

From the second number follows a fourth. If each request can become 72, then the system only gets out of an overload by itself below 1/72 = **1.4%** of its capacity ([hidden capacity](../10-scalability/11-metastable-failures.md#hidden-capacity-is-one-multiplication)). **[Approximation]**: that's the worst case, in which every call fails and every layer uses all its attempts.

## One click, measured

The second half of the program starts the five layers as real HTTP servers and clicks once. The times run 20 times faster, and are converted back here:

| | User waits | Calls to the database | After the user has gone | Last call after |
|---|---:|---:|---:|---:|
| Today, database refuses connections | 34.4 s | 72 | 0 | 34.4 s |
| **Today, database hangs** | **61.0 s** | **72** | **15** | **85.2 s** |
| … services stop when the caller has gone | 61.0 s | 12 | 0 | 57.1 s |
| Repaired, database refuses | 0.6 s | 3 | 0 | 0.6 s |
| Repaired, database hangs | 3.4 s | 3 | 0 | 2.4 s |

The third row is worth a second look. Nothing was changed about the numbers. The services only pass on `r.Context()`, so that a call ends when its caller leaves. That alone reduces 72 calls to 12. In Go, it's one argument, and it's forgotten in one place in nearly every service: at a `context.Background()` in the middle.

But the user still waits for 61 seconds. No service can repair that alone.

## The repair starts at the user

**Step 1: how long does the user wait?** That's a decision about the product. Here: 4 seconds, and then a clear message. This is the budget of the *whole* chain.

**Step 2: each layer gets less than its caller.** 4.0 → 3.8 → 3.6. The difference is the time that a layer needs to turn an error into an answer. So the innermost one always gives up first, and the error says which layer it was. If it's the other way round, the app only ever reports "timeout".

**Step 3: only one layer retries.** Which one? The one that's closest to the fault, *and* that knows whether repeating is allowed. Here it's payments, because it has the [idempotency key](../11-distributed-foundations/06-retries-as-a-protocol.md#line-5-the-key): three attempts of 1.1 seconds each. All the others pass the error on, with the note "I've already tried".

| Layer | Attempts × timeout |
|---|---|
| App | 1 × 4 s |
| Gateway | 1 × 3.8 s |
| Orders | 1 × 3.6 s |
| Payments | 3 × 1.1 s, pause 0.1 s |
| Database driver | 1 × 1 s |

Now it's 3 calls instead of 72, and the system recovers below 33% of its capacity and not only below 1.4%.

**Step 4: send the deadline along.** Fixed numbers are only right for one way through the graph. If payments is also called by a nightly job, 3.6 seconds are wrong there. So the caller sends how much time is *left*, and each layer takes the smaller one: its own limit, or what's left. gRPC does this [by itself in Go](https://grpc.io/docs/guides/deadlines/), if you pass on the context. With HTTP, you need a header of your own ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md#line-4-pass-on-the-deadline) has the code). Send a duration and not a time of day, because the clocks differ.

## How long is long enough?

A timeout is a bet: whoever hasn't answered by now isn't going to. Too short, and you cut off healthy calls and create load. Too long, and it protects nobody.

Amazon's teams [turn the question around](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/): how many healthy calls may be cut off by mistake? With 0.1%, the timeout is the p99.9 of the latency. Then add a reserve if p99.9 lies close to p50, because otherwise a tiny slowdown makes all calls fail at the same moment.

Two checks afterwards:

- **Does it fit into the budget?** If p99.9 is 3 seconds and there are only 1.1, then it's not the timeout that's wrong but the call. Make it faster, make it asynchronous, or make it optional.
- **What happens in the worst case with your slots?** 100 requests/s × 1.1 s = 110 calls at the same time ([Little's law](../10-scalability/02-capacity-planning.md)). If the pool has 50, the timeout is too long, whatever p99.9 says. The [next chapter](./05-breakers-and-bulkheads.md) measures this.

## The retries you haven't written

In the table at the top there's a layer that nobody had listed: the driver. Many components repeat calls or wait without limits, and don't mention it.

| Component | Default |
|---|---|
| `http.Client` in Go | waits **without a limit** |
| `http.Transport` in Go | repeats if a *reused* connection was dead and the request may be repeated |
| `database/sql` in Go 1.26 | up to 2 more attempts after `driver.ErrBadConn` |
| gRPC | [no deadline](https://grpc.io/docs/guides/deadlines/) |
| AWS SDK for Go v2 | [3 attempts](https://pkg.go.dev/github.com/aws/aws-sdk-go-v2/aws/retry) |
| nginx | 60 s; after an error or timeout [tries the next server](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_next_upstream), but not with a `POST` that has already been sent |
| Envoy | [15 s](https://www.envoyproxy.io/docs/envoy/latest/faq/configuration/timeouts) per route |
| Service mesh, API gateway | often retries of their own. Look it up |
| People | reload after a few seconds |

**[Implementation detail]**: these are defaults, and they change with versions. For each component on the way, look up two things: how often, and how long.

## A test instead of a meeting

Such a table is right on the day on which it's written. So let a test check it. `graphlab/chain.go` does the calculation in about 100 lines, and it finds the three mistakes above without a single server:

```text
- orders may take 32s, but gateway waits only 15s:
  attempt 3 is never seen by anybody
- payments may take 17s, but orders waits only 10s:
  attempt 3 is never seen by anybody
- database driver may take 10s, but payments waits only 5s:
  attempt 2 is never seen by anybody
- 5 of 5 layers retry: one click can become 72 calls
```

For this, the settings have to be readable as *data*: a file per service with "I call X, with n attempts of t seconds each". If they're scattered through the code, start with traces ([Module 15](../15-observability/05-tracing.md)). Search for traces with a client span that ends *before* its server span does. Each one of them is work for somebody who has already gone.

## What breaks this design?

- **The work can't be interrupted.** The context has ended, but the query in the database continues, if the driver doesn't cancel it. Set a limit there too (`statement_timeout`).
- **The single retrying layer sits on the broken instance.** Then all three attempts fail for the same reason. One retry at the balancer, to *another* instance and only if the connection failed, is a reasonable exception. Count it in the product.
- **Everything has the same timeout after all.** If two layers have 4 seconds each, chance decides which one gives up first, and the error messages contradict each other.
- **A long operation in a short chain.** An export takes a minute, and no table repairs that. Accept the job, answer `202`, and let the client ask later ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md#if-it-takes-longer-than-anybody-waits)).

## Experiment

```bash
cd projects/labs
go run ./17-reliability/graphlab      # 5 seconds
go test ./17-reliability/graphlab
```

1. Change only *one* line of today's chain. Predict which change reduces the 72 the most, and which one reduces the user's waiting time the most. Is it the same line?
2. Move the three attempts from payments to the gateway. What changes for the user, and what for the services in the middle?
3. Enter a chain from your own work. Look up the defaults. How large is the product?

## Exercises

1. **Calculation.** A page asks 4 services at the same time, each has 3 attempts, and each of them asks the login service, with 2 attempts. How many calls reach the login service in the worst case?
2. **Design.** The mobile app has a budget of 4 seconds, and a partner's API has one of 30 seconds. Both use the same order service. How does the order service know how long it may take?
3. **Code review.** A colleague adds "3 attempts" to the gateway: "The order service had errors 0.1% of the time, and now they're gone." What do you answer? (They're right about the effect. What does it cost, and when?)
4. **Debugging.** The gateway reports a timeout after 15 seconds. The log of the order service says "success" for the same request. How can both be right, and what has happened to the order?

## Common misconceptions

- **"Each service should protect itself with retries."** Then they multiply. One layer retries, and the others pass on the error.
- **"A long timeout is on the safe side."** For the caller's patience, maybe. For its connections, memory and slots, it's the dangerous side.
- **"We have no retries."** You have a driver, an SDK and a proxy.
- **"If the caller hangs up, the work stops."** Only if somebody has passed on the context, down to the last layer.

## Interview perspective

If you draw a chain of services, expect the question "what if the last one hangs?" Work from the user inwards: total budget, less for each layer, one place for retries. Then do the multiplication aloud, because the number surprises most people. Strong candidates mention what happens *after* the user has left, and how they'd find out about it: spans that live longer than their parents.

## Solution to the prediction

The user waits for **61 seconds**. The database gets **72 queries**, and **15 of them after the user has already seen the error**. The last one arrives after 85 seconds, 24 seconds after the end. With the same settings, but services that stop when their caller has gone, it's 12 queries.

## Summary

Timeouts and retries belong to the whole chain. Attempts multiply, and a layer that can take longer than its caller waits does work that nobody receives. Start with how long a user waits, give each layer a bit less than its caller, and let only one layer retry. Pass on the context and the remaining time. Look up the defaults of drivers, SDKs and proxies, and let a test do the calculation.

## Further reading

- [Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/) — Marc Brooker, Amazon Builders' Library (type: article). How to choose a timeout, and why five layers with three attempts each are 243.
- [Deadlines](https://grpc.io/docs/guides/deadlines/) — gRPC (type: documentation). Short, with the reason why a duration is sent and not a time.
- [Addressing Cascading Failures](https://sre.google/sre-book/addressing-cascading-failures/) — Mike Ulrich, Site Reliability Engineering (type: book). The section on deadlines and the one on retries.
