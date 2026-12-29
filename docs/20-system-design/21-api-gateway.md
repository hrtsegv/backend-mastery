---
title: "One customer changed a setting, and 85 percent of a network answered with errors"
sidebar_label: "Case study: API gateway"
description: "Every request of every customer goes through one program, and forty teams change it every day. What each step costs per request, why one line of configuration nearly halves it, and twelve wrong changes against four checks. The best one decides yesterday's requests a second time."
---

# One customer changed a setting, and 85 percent of a network answered with errors

On May 12, 2021, the content delivery network Fastly began to install new software. There was a bug in it, but it needed a certain configuration to show itself. Nobody had one like that.

On June 8, at 9:47, a customer changed their settings. It was [a valid change](https://www.fastly.com/blog/summary-of-june-8-outage), and it was that configuration. 85% of the network answered with errors. The monitoring saw it within a minute. It took 40 minutes to find out *which* change it was. Then somebody disabled it, and at 10:36, nearly everything worked again.

The customer hadn't made a mistake. The bug was old by then. What turned a small thing into a big one was a property of the system: **one person's change reached the whole network within seconds.**

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). 40 teams have 1,200 routes for 1,000 customers. All requests come in through one gateway, 60,000 per second at the peak. It checks who's asking, limits them, and sends the request to the right service. Every team changes its own routes, without asking anybody, about 30 times a day all together. Design the gateway *and the way of a change*. If you've written the [page of requirements](../19-security/14-project-hardening-pass.md) in Module 19, take it. In Module 22, you'll build this one as [project P4.2](../22-advanced-projects/07-project-api-gateway.md).

Predict as well: (a) How much time does the gateway add to a request if it isn't busy: 0.1, 1 or 10 ms? (b) What needs the most CPU time: finding one of 1,200 routes, checking the signature of a token, or writing a line into the log? (c) Teams make twelve wrong changes. How many of them could a strict check of the file find?
:::

## The hard part

*Forty teams change one program every day, and every request of every customer goes through it.*

Easy to change, and never wrong everywhere: these two pull in opposite directions. Everything else about a gateway can be bought.

## What belongs in front, and what never can

| In front of all services | Never, because … |
|---|---|
| Who's asking? | *May they see invoice 4,711?* That needs [the invoice](../19-security/05-authorization.md) |
| How many requests per customer | "Three attempts for this voucher": needs the voucher |
| Size, time limit, [one strict way to read HTTP](../19-security/10-two-parsers.md) | What the content means |
| Which service gets it | Putting three answers together: that's a service |
| One log line and one ID per request | Why the shop has refused an order |

The right column is tempting. "It's only one small rule, and the gateway knows the customer already." After two years, the gateway knows what an invoice is, and 40 teams wait for each other to change it.

So the gateway passes on what it has found out: it deletes whatever the customer has sent in `X-Customer`, and writes its own. The services believe it only from the gateway, because of [its certificate](../19-security/04-service-identity.md).

## What a step costs

`gatelab` starts a service and a gateway as real processes, and adds one step after the other:

| Step | Quiet: median | CPU per request |
|---|---:|---:|
| No gateway | 54 µs | |
| Only forward, with Go's defaults | 135 µs | **341 µs** |
| … keep connections to the services open | 137 µs | 225 µs |
| … find one of 1,200 routes | 136 µs | 220 µs |
| … check the signature of the token | 197 µs | **333 µs** |
| … remember checked tokens for a minute | 139 µs | 213 µs |
| … count, and write a log line | 144 µs | 225 µs |
| … **collect garbage less often** | 147 µs | **132 µs** |

*(Go 1.26.6, 64 clients on the same laptop for the last column, HTTP without encryption.)*

A gateway adds a tenth of a millisecond. That's hardly ever a reason against it. The CPU time is more interesting, because of three lines:

**Connections.** Go's HTTP client keeps [two idle connections](https://pkg.go.dev/net/http#Transport) for each service **[Implementation detail, Go 1.26]**. For a normal program, that's fine. A gateway with 64 requests at a time throws away 62 connections and opens them again. `MaxIdleConnsPerHost` is one line, and a third of the work is gone.

**The signature.** 112 µs, half as much as everything else together. So we remember checked tokens for a minute. That's a security decision: a token that was withdrawn stays valid [a minute longer](../19-security/02-sessions-and-tokens.md).

**The garbage.** A gateway has a tiny heap and creates garbage with each request. Go cleans up whenever the heap has doubled, so here it does that all the time ([Module 4](../04-go-runtime/04-garbage-collector.md)). `GOGC=800` allows it to grow more. The process then takes 57 MB instead of 23, and 40% less CPU time.

Together: 60,000 requests × 132 µs are 8 processors, if they do nothing else. With encryption, half busy, and one of three zones gone, we take 20 gateways with 4 processors each. Finding the route costs nothing measurable, with 1,200 routes or 120,000. Performance isn't the hard part.

## Twelve wrong changes, and four checks

Each team has a file with its routes. Here's what happens to twelve mistakes that people really make:

| Check | Finds | For example |
|---|---:|---|
| 1. Read the file strictly | 2 | `"timeout": "30"` without a unit; the field `pubic` |
| 2. Do the names exist, and do they belong to this team? | 3 | a service of the test system; a route in the area of another team |
| **3. Decide yesterday's requests again** | **4** | an old route that's still in use; a route that suddenly needs no login |
| 4. One gateway of twenty first | 3 | a service that's too slow; **a bug in the gateway itself** |

Reading strictly finds two of twelve. Seven pass both of the cheap checks: valid files, with names that exist.

**Check 3 is the best idea of this chapter.** What the gateway decides depends only on two things: the table of routes, and the request. So take a million requests of yesterday, decide each one with the old table and with the new one, and count the differences. No request is sent, nothing can break, and it takes 0.2 seconds. The person who reviews the change sees this:

```text
team00, change 1,312: 1 route removed
  38,311 of yesterday's 1,000,000 requests would be refused with 404.
```

Nobody could see that in the difference between two files. And for the change that opens a route to everybody, it says: "38,311 wouldn't need a login any more". A correct change has 0 differences, or exactly those that the team wanted.

This only works because deciding and acting are separate. Write the decision as a function without side effects. If it asks a database, or looks at the clock, you can't repeat it.

**Check 4 finds what isn't written anywhere:** that a service is slow, that a path is cut in the wrong place, and that the gateway has a bug. Fastly's change would have passed the first three. The new table goes to *one* of 20 gateways, for five minutes. If its errors go up compared with the 19 others, it goes back by itself. In the lab, this costs 1,870 failed requests. Without it, it's everything, everywhere.

## The architecture

```mermaid
flowchart LR
  T["One file<br/>per team"] --> K["Checks 1 to 3,<br/>table no. 1,312"]
  K --> E["1 gateway,<br/>5 minutes"]
  E --> A["All 20"]
  A --> S["Services"]
  C["Customers"] --> A
```

**A gateway needs nobody in order to work.** It has the table in memory, and the last good one on its disk. It has the keys for the tokens, and new keys are announced a day before they're used. If the system that distributes the tables is gone, nobody can change anything, and all requests go on. That's the rule from [Chapter 6](./06-feature-flags.md) and [Chapter 7](./07-service-discovery.md), and here it matters most.

**The way back doesn't use the way there.** Each gateway keeps the table before this one, too. "Back to 1,311" is a command to the gateways themselves. It works even if Git, the build system or the review is the thing that's broken.

**One slow service mustn't take the others with it.** If team 7's service hangs, all its requests stay open for two seconds. So each gateway has at most 200 open requests for one service. Number 201 gets an error at once ([bulkheads](../17-reliability/05-breakers-and-bulkheads.md)).

| Rejected | Because | What would change our mind |
|---|---|---|
| A gateway for each team | the token is checked in 40 ways, and one of them is wrong | teams that are companies of their own |
| Write all of it ourselves | Envoy and NGINX forward better than we do. What's missing there is the way of a change | learning, as in [P4.2](../22-advanced-projects/07-project-api-gateway.md) |
| Ask a database for each request | then the gateway is at most as available as the database | – |
| The central team changes all routes | 30 tickets per day, and nobody there knows the services | three teams |

**Promises.** The gateway adds less than a millisecond in 99% of the cases, if it isn't overloaded. A change is everywhere within ten minutes. A team can't change what happens to another team's requests. Without the central part, everything goes on with the last table.

**Five failures.**

1. *A valid change triggers a bug.* One gateway of 20 is affected for five minutes, and then it goes back by itself.
2. *The gateway's own new version is bad.* It takes the same way: one, five minutes, all. And never on the same day as a big change of routes.
3. *One gateway has an old table.* Each reports the number of its table. If one is more than ten minutes behind, it's taken out.
4. *The shared counters of the limiter are gone.* Then each gateway counts for itself, with a twentieth of the limit ([Chapter 5](./05-rate-limiter.md)).
5. *An attack is running, and somebody needs a rule now.* There's a fast way without the five minutes. But it can only *refuse* or *limit*, only for one customer or address, and it ends by itself after a day.

**Attackers.** Wrong tokens cost us 112 µs each and the attacker nothing, so addresses are limited *before* the signature is checked. The path `/team07/../team00/` is cleaned before the route is looked for, and the services get the cleaned one. And whoever can change a file can open a route: check 3 shows it, and a route without a login needs a second person.

**What we watch.** For each route: requests, errors, and two times. The total, and the part that the service took. The difference is ours. Without these two numbers, the gateway is to blame for everything. And next to every graph, the last ten changes. Fastly searched for 40 minutes.

## Ten times, a hundred times

At **10×**, 600,000 requests per second and 200 gateways, the number of changes grows as well: 300 per day, one every five minutes. Now they can't wait for each other any more. Several go together, and if something's wrong, all of them go back. And divide the gateways into cells with a part of the customers each ([Module 17](../17-reliability/03-failure-domains.md)), so that no change is ever everywhere at the same moment.

At **100×**, you're a content delivery network, with gateways in 100 cities, and customers who change something every second. Then the most important number of the design is a speed limit: *how fast may a change travel around the world?* Valid ones, too.

At **a hundredth**, 600 per second and three teams, take two machines with NGINX and a file in Git. Write check 3 all the same. It's a script that reads yesterday's log.

## What breaks this design?

- **Yesterday was a Tuesday.** The last day of the month isn't in the list, and neither is concert day. Keep a sample of the requests of the last 35 days. (A sample also misses small routes. [Module 22](../22-advanced-projects/10-gateway-changes.md#yesterdays-requests-but-which-ones) shows how many, and what to keep instead.) In the lab, a limit of 1,000 instead of 2,000 passes all four checks, because nobody needed more yesterday.
- **The exception for team 12.** "Just this one header, just for us." Every exception is a field in the table that all teams could use, or it isn't made.
- **Long connections.** A chat or a stream lives for hours. A new table only affects new requests, and a new version of the gateway cuts all of them ([Chapter 18](./18-chat.md)).
- **Everybody repeats.** The app tries three times, the gateway three times, the service three times: 27 requests. Repeat in one place only ([Module 17](../17-reliability/04-timeouts-across-the-graph.md)).

## Experiment

```bash
cd projects/labs
go run ./20-system-design/gatelab             # 45 s, Linux
go run ./20-system-design/gatelab -changes    # 2 s, only the changes
```

1. Set `perTeam` to 3,000, that's 120,000 routes. Predict the line "finds one of". Then look at all the *other* lines: they've become cheaper. Why?
2. Take away `DisallowUnknownFields` in `changes.go`. Who finds the field `pubic` now? What does the team believe afterwards, and what's true?
3. Add a thirteenth wrong change to `wrong` that none of the four checks finds. What would a fifth check have to know?

## Exercises

1. **Calculation.** 200,000 requests per second, 132 µs each, processors half busy, three zones, and one may be gone. How many processors? How many would it be with Go's defaults and a signature check each time (450 µs)?
2. **Decision.** Gateway or service: (a) "only employees may use this", (b) "at most five wrong PINs per card", (c) compressing answers, (d) "customers in Switzerland see prices in francs", (e) removing internal headers from answers?
3. **Debugging.** Since 14:10, one request in 20 fails, for all customers and all routes, and a second attempt nearly always works. No service has a problem. What's going on, and which number on your dashboard should have shown it?
4. **Design.** Check 3 for a change of the *limits*: 40 gateways count for themselves, and the log has only seconds. What can you predict exactly, what only roughly, and what would you show to the team?

## Common misconceptions

- **"A gateway is a bottleneck."** It adds 0.1 ms. The danger isn't its speed, it's its reach.
- **"The configuration is validated."** Seven of twelve wrong changes were valid in every detail.
- **"Configuration isn't code, so it can go out faster."** It changes what a program does for all customers. It needs the same steps as code.
- **"The gateway does the security."** It knows who's asking. Whether they may see *this* invoice, it can't know.

## Interview perspective

"Design an API gateway" is usually answered with a list: routing, authentication, rate limiting, caching, logging. Everybody has this list. Say it in one minute, and then name the hard part: 40 teams change it, and all requests go through it. Draw the way of a change next to the way of a request. Then explain how you'd decide yesterday's requests a second time. That's the moment at which most interviewers begin to write. If you're asked about Fastly, say that validating the change would have been useless: it was valid.

## Solution to the prediction

(a) **0.1 ms**: 54 µs become 144. (b) **The signature**, with 112 µs. Finding the route costs nothing measurable, and the log line about 10 µs. (c) **Two.** With the names, five. Four more are found by deciding yesterday's requests again, and three only show up in real traffic.

## Summary

- A gateway knows who's asking and where the request goes. It never knows the object.
- It costs 0.1 ms. Keep connections, remember tokens, and collect garbage less often: 341 µs become 132, with more work done.
- Separate deciding from acting. Then you can decide yesterday's requests with a new table, and nobody gets hurt.
- A valid change can still trigger a bug. First one gateway, then all, and back without help from anybody.
- The gateway works with its last table, even if everything around it is gone.

## Further reading

- Fastly, [*Summary of June 8 outage*](https://www.fastly.com/blog/summary-of-june-8-outage), 2021 (type: incident report). One page. Read the timeline, and ask at each step what would have made it shorter.
- Envoy, [*xDS configuration API overview*](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/operations/dynamic_configuration) (type: documentation). How a real gateway gets its tables while it's running, and what it does with one that it can't use.
- Google, [*Canarying Releases*](https://sre.google/workbook/canarying-releases/), The Site Reliability Workbook, Chapter 16 (type: book chapter). How large the first step has to be, and what you compare.
