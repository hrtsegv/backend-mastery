---
title: "Project P4.2 · API gateway"
sidebar_label: "Project: API gateway"
description: "One program in front of all your services: it finds the route, asks who the customer is, limits, forwards, repeats only what may be repeated, and gets new tables while it's running. A finished test bench plays customers that cheat and services that die in the middle of an answer."
---

# Project P4.2 · API gateway

**Module:** 22 · Advanced Projects & Capstone · **Level:** 4 · **Builds on:** P1.2 (HTTP server), P1.5 (rate limiter), the [hardening pass](../19-security/14-project-hardening-pass.md); the [design in Module 20](../20-system-design/21-api-gateway.md) · **Code:** `projects/gateway`

## Why are we building this?

In [Module 20](../20-system-design/21-api-gateway.md), you designed a gateway: 40 teams, 1,200 routes, 60,000 requests per second. The lab there measured what each step costs, and the answer was calming: a tenth of a millisecond.

But that gateway only had good days. Its service always answered. Nobody left in the middle of a request, no table changed at the wrong moment, and it was never stopped.

You know every part of this project. You've built a limiter, a pool, a server that stops cleanly. What's new is that all of them hold the *same request* at the same time:

- A connection breaks. Was the order carried out? May you send it again, and what do you tell the customer?
- The new table arrives while a request is on its way. Which one decides?
- A service hangs. Whose places does it take?
- Somebody sends wrong tokens, 200,000 per second. In which order do you check?

A gateway is the place where an unclear answer to one of these questions hits *all* services.

## What concepts does it teach?

- **Honest answers.** Every request gets exactly one, and it says whether a service may have seen it
- **Deciding and acting are separate.** The decision is a function of a table and a request, so you can repeat it, test it, and try it on yesterday's traffic
- **One request, one table**, from the first byte to the line in the log
- **What a library does without telling you.** Go's `ReverseProxy` and `Transport` are good, and they have opinions
- **Refusing cheaply**, in an order that hits attackers and not customers
- **Limits that work together**: time, places, repeats, connections

## What are we deliberately NOT implementing?

- **No own HTTP parser.** Use `net/http`. (You've written a parser in [P1.2](../03-networking/16-project-http-server.md), and you may use it: the bench doesn't care. It's an [extension](#extensions).)
- **No WebSockets and no streams that last for hours.** An `Upgrade` isn't passed on. [Chapter 11](./11-gateway-in-operation.md) says what they'd change.
- **No cache, no compression, no changes of content.** What a service answers arrives as it is.
- **No rules about objects.** "May customer 7 see invoice 4,711?" belongs into the service ([Module 19](../19-security/05-authorization.md)).
- **No place where tokens are issued.** `Check` is given to you.
- **No service discovery.** The instances are in the table. [P2.6](../11-distributed-foundations/11-project-service-discovery.md) could write them there.

## What assumptions are we making?

- The services are ours, but they have bugs, and they're restarted at any time.
- The customers aren't ours. Some of them make mistakes, and a few do it on purpose.
- `GET` and `HEAD` change nothing. A service that deletes something on `GET` breaks this promise, not you.
- There are several gateways. Each one works alone, with the last table that it got.
- Tables change about 30 times a day, and everybody can make a mistake.

## What would break at larger scale?

- **The memory for quiet connections**, long before the processor: 28 KB each with TLS ([Chapter 11](./11-gateway-in-operation.md)).
- **The limit per customer**, once there are 20 gateways and each one sees a twentieth ([Module 10](../10-scalability/09-rate-limiting-at-scale.md#fifty-instances-and-one-limit)).
- **The speed of a change.** With 300 changes a day, they can't wait for each other any more.
- **One gateway for everybody.** At some point, its failure is too large, and you divide the customers into cells ([Module 17](../17-reliability/03-failure-domains.md)).

## How could we evolve it?

- It distributes "5% to the new version" for your [deployment pass](../21-production-engineering/12-project-deployment-pass.md).
- It sends its numbers to your [metrics database](./02-project-metrics-database.md).
- In the [capstone](../00-orientation/05-capstone.md), it stands in front of the application.

---

## Specification

### The parts

```mermaid
flowchart LR
  C["customers"] --> G["gateway<br/>decides, forwards"]
  G --> S["services,<br/>several instances each"]
  F["one file<br/>per team"] --> T["tablecheck<br/>yesterday's requests"]
  T -->|table 1,312| G
```

| Program | Does | Does not |
|---|---|---|
| `gateway` | everything that happens to a request | ask anybody before it can answer |
| `tablecheck` | builds a table from the files of the teams, and decides yesterday's requests again | send a single request |

### The core

It's in `projects/gateway/gatetest/gatetest.go`, and that file is a part of the specification:

```go
type Table struct {
    Version  int
    Services []Service // name, instances, MaxOpen
    Routes   []Route   // prefix, service, public, strip, timeout, size
    Limit    Limit     // for each customer, over all routes
}

type Gateway interface {
    Serve(l net.Listener) error
    Load(t Table) error                 // while it's running
    Shutdown(ctx context.Context) error
}
```

You write `func New(c gatetest.Config) (gatetest.Gateway, error)`. The configuration contains the first table and three functions: `Dial` is **the only way to the services**, `Check` says whose token this is, and `Log` gets one record per answer. The bench replaces all three.

### The decision

In exactly this order. The first line that applies wins:

| | Condition | Answer |
|---|---|---:|
| 1 | the message or the path can be read in two ways | 400 |
| 2 | no route. The longest prefix wins | 404 |
| 3 | the route isn't public, and the token isn't good | 401 |
| 4 | the body is larger than `MaxBody` | 413 |
| 5 | the customer has used up the limit | 429 |
| 6 | the service already has `MaxOpen` open requests | 503 |

**A path can be read in two ways** if it contains `//`, `\`, a part that's `.` or `..`, or one of `%2e`, `%2f`, `%5c`, `%00`. Don't clean it. Refuse it: whoever cleans has to clean exactly like all services do ([Module 19](../19-security/10-two-parsers.md#paths-which-page-is-meant)).

A chunked body has no length in front. You only notice line 4 while you're reading, and that's allowed.

A 429 has a `Retry-After`. Both 429 and 503 come *at once*. Nobody waits in line inside the gateway.

### What goes to the service

- The method, the path and the query **as the customer has sent them**, byte for byte. Only `Strip` is cut off. `caf%c3%a9` stays `caf%c3%a9`, and `?a;b` stays `?a;b`.
- All headers, except those that belong to one connection: `Connection` and what it names, `Keep-Alive`, `Te`, `Upgrade`, `Proxy-Authorization`.
- **Not** `Authorization`. The services don't need the token, so they can't lose it.
- `X-Customer`, `X-Request-Id` and `X-Forwarded-For` come from the gateway only. What the customer has written there is deleted. On a public route, there's no `X-Customer`.
- Nothing else is added, except `Via` if you like.

The answer goes back as it is, plus the `X-Request-Id`.

### What may be repeated

| What happened | `GET`, `HEAD` | All others |
|---|---|---|
| No connection to this instance | the next instance | the next instance |
| Something was sent, and no answer came | once more | **never** |
| The answer broke off in the middle | never | never |
| The time is over | never | never |

At most two instances get a byte of the same request. `Timeout` counts for all attempts together, and connecting gets a limit of its own (one second is good). If the customer leaves, the request at the service is cancelled within a second.

**`PUT` and `DELETE`** may be repeated by the letter of [RFC 9110](https://www.rfc-editor.org/rfc/rfc9110#section-9.2.2). The bench allows it, and doesn't demand it.

### What the customer hears

Each answer that comes from the gateway itself has the header `X-Gateway-Sent`:

- **`no`**: no service has got a single byte. Everybody may send it again, a payment too.
- **`maybe`**: nobody knows whether it was carried out.

504 means that the time is over, and never anything else. 502 is for all other failures. If an answer breaks off in the middle, the customer has to be able to *see* that: break off their connection, too. A half answer that looks complete is the worst result of all.

### Guarantees

| Guarantee | Verified by |
|---|---|
| Every request gets one answer, and it's in the log, with the ID that the service got | all levels |
| What arrives is what was sent, in both directions | level `forward` |
| No service ever sees a request that the gateway has read differently | level `readers` |
| Nobody can claim to be another customer. A withdrawn token is dead after a minute, an expired one at once | level `identity` |
| Something that isn't `GET`, `HEAD`, `PUT` or `DELETE` never reaches two instances | level `faults` |
| `X-Gateway-Sent: no` is never wrong | `faults` |
| One customer, or one hanging service, doesn't slow down the others | level `limits` |
| One request is decided by one table, and the log names it. A wrong table changes nothing | level `changes` |
| Stopping loses no request that has reached a service | level `stopping` |

**No guarantee:** that an order is carried out once. That needs a key and a service that knows it ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md#line-5-the-key)). The gateway only promises not to make it worse.

### Targets

On your own computer. Write down the machine, and whether it runs on battery.

| | Target |
|---|---|
| Added by the gateway, quiet | less than 0.3 ms in 99% of the cases |
| CPU time per request | at most 200 µs, with everything switched on |
| Decision alone | at most 2 µs with 1,200 routes, without a token check |
| A new table under full load | no failed request, no visible step in p99 |
| 10,000 quiet connections with TLS | at most 400 MB |
| `tablecheck` | 1 million shapes in at most 10 s |

The [lab in Module 20](../20-system-design/21-api-gateway.md#what-a-step-costs) needed 132 µs per request with one good service. You have more to do, so you get more.

## The test bench

`projects/gateway/gatetest` is finished. It runs your gateway in virtual time on a network in memory, between 12 customers and 9 instances of 3 services. Each customer secretly tells the service what it should do wrong. The bench knows what every instance really got, and compares that with what the customer heard.

```go
package gateway_test

import (
    "testing"

    "backend-mastery/gateway"
    "backend-mastery/gateway/gatetest"
)

func TestForward(t *testing.T) {
    gatetest.Suite(t, "forward", 100, gateway.New)
}
// ... "readers", "identity", "faults", "limits",
// "changes", "stopping", "everything"
```

| Level | What happens |
|---|---|
| `forward` | strange paths and queries, empty, large and packed answers, errors, a `103` before the answer |
| `readers` | 29 messages that can be read in two ways |
| `identity` | wrong, expired, withdrawn tokens; customers who write `X-Customer: root` |
| `faults` | services that break off before, in or after an answer, hang, or send rubbish; instances that are away or silent; customers who leave |
| `limits` | one customer asks 160 times per second, one service hangs, and a polite customer mustn't notice |
| `changes` | a new table every second, some of them wrong, and requests in the same moment |
| `stopping` | `Shutdown` at a random moment |
| `everything` | everything except the limits |

A failure tells the story of one request:

```text
level faults, seed 1:
[2-5] POST /mail/v1/news/x;y=1, sent at 3.349s with a token of
customer-2 and 0 bytes; the service's plan: reset/once
  mail-1:80 got POST /mail/v1/news/x;y=1 at 3.349s, carried out
  mail-2:80 got POST /mail/v1/news/x;y=1 at 3.349s, carried out
  at 3.349s, the customer got 200 from a service
=> a POST was sent to 2 instances. It may only be sent again if
no byte of it has reached a service
```

**Why should you believe it?** A correct gateway passes 1,000 runs of every level. And 34 errors were planted in it, one at a time: a token that's remembered for an hour, a place that isn't given back after a timeout, a table that's looked at twice. All 34 are found, 32 of them in the very first run, and the other two in the second. That gateway is in `gatetest/gateway_test.go`. Don't open it before your own passes.

**What it doesn't find:** everything about speed and memory, TLS, HTTP/2, and an operator who can't see what's going on. That's what milestones 6 to 8 are for.

## Build guide

| | Milestone | Finished when |
|---|---|---|
| 0 | [Paper](#milestone-0-paper) | design, numbers, three decisions |
| 1 | [The thin version](#milestone-1-the-thin-version) | one of your projects is reachable through it |
| 2 | [Forwarding](./08-gateway-forwarding.md) | `forward`, `readers`, `faults` |
| 3 | [Who's asking, and how often](./09-gateway-limits.md) | `identity`, `limits` |
| 4 | [New tables](./10-gateway-changes.md) | `changes` |
| 5 | [Stopping](./11-gateway-in-operation.md#milestone-5-stopping) | `stopping`, `everything` |
| 6 | [Yesterday's requests](./10-gateway-changes.md#milestone-6-tablecheck) | `tablecheck` shows what a change would do |
| 7 | [Load](./11-gateway-in-operation.md#milestone-7-the-load-test) | the table of targets |
| 8 | [The exam](./11-gateway-in-operation.md#milestone-8-the-exam) | seven accidents, with predictions, and a report |

### Milestone 0: Paper

Take the page of requirements from the [hardening pass](../19-security/14-project-hardening-pass.md#milestone-7-requirements-for-a-gateway) and your design from Module 20. Write `DESIGN.md` from both, in the [form of Chapter 1](./01-documents-that-help.md#designmd), and records for the first three decisions:

1. Do you build on `httputil.ReverseProxy`, on `http.Transport` alone, or on something of your own?
2. Who may repeat a request: the app, the gateway, or the service? Only one of them.
3. What does the gateway do if `Check` doesn't work any more?

Then the page with the shared numbers. It's a list of time limits this time: customer, gateway, connecting, service, idle connections on both sides, stopping. Each one has a neighbour that has to be larger or smaller. [Chapter 8](./08-gateway-forwarding.md#the-last-moment-of-a-connection) shows what happens if one pair is the wrong way round.

### Milestone 1: The thin version

One evening. A fixed table, `ReverseProxy`, no limits. Put it in front of two of your projects, for example the [flag service](../06-go-production/15-project-config-service.md) and [`minikv`](../07-storage-engines/12-project-minikv.md) with a small HTTP server.

Then run the bench against it, all levels, and keep the output. It's the list of what you'll do in the next three weeks.

## Testing

- `go test -race ./...`, with `everything` for 200 seeds. In the last week 5,000.
- **Planted errors of your own.** For each level, break your finished gateway in two ways, and write down how many seeds the bench needs.
- **A fuzz test for the decision** ([Module 18](../18-testing/06-fuzzing.md)): any path at all. Your decision and `cleanPath` in `truth.go` have to agree, and nothing may panic. A panic in the decision is the one bug that stops all gateways at once ([Chapter 10](./10-gateway-changes.md)).
- **The programs together:** real processes, real sockets, `kill -9` for a service in the middle of an answer.

## Definition of done

- [ ] `DESIGN.md` with no promise without a test, and at least five decision records
- [ ] All levels pass with 1,000 seeds, `everything` with 5,000, all of them with `-race`
- [ ] TLS and HTTP/2 to the customers, with limits for headers, streams and time
- [ ] `tablecheck` with yesterday's shapes, and the way back without `tablecheck`
- [ ] The table of targets in `REPORT.md`, with a prediction for each line
- [ ] Seven accidents from [Chapter 11](./11-gateway-in-operation.md#milestone-8-the-exam), with the runbook that was missing
- [ ] One dashboard that answers "is it us or the service?" in ten seconds
- [ ] It has stood in front of your other projects for a week
- [ ] `LOOKING-BACK.md`

## Extensions

- **Your own parser** from P1.2 as the front, and the bench's level `readers` as its exam.
- **A share for the new version.** Two groups of instances per service, with weights, and the same customer always in the same group.
- **One limit over several gateways** ([Module 20](../20-system-design/05-rate-limiter.md)).
- **HTTP/2 to the services.** One connection for all requests. What does "the connection has broken" mean now, and for how many customers?
- **WebSockets.** Which of your guarantees survive?

## Interview perspective

"I built a gateway" sounds like a weekend with `ReverseProxy`. So begin with the header: "Every error of mine says whether a service may have seen the request." Then explain why that's hard, and why the honest answer is sometimes `maybe`. The second story is the table: decided once, by one version, and named in the log. And if somebody asks why you didn't take Envoy: you would. But now you know which of its 40 settings you'd look at first.

## Further reading

- [RFC 9110, section 9.2.2: Idempotent Methods](https://www.rfc-editor.org/rfc/rfc9110#section-9.2.2) (type: specification). Half a page. It contains the sentence that forbids a proxy to repeat a `POST`.
- [Envoy: Circuit breaking](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/circuit_breaking) (type: documentation). The same limits as here, in a gateway that carries a large part of the internet. Compare the list with yours after milestone 3.
- [`httputil.ReverseProxy`](https://pkg.go.dev/net/http/httputil#ReverseProxy) (type: documentation). Read every sentence of the comment about `Rewrite`. Each one is there because of a bug.
