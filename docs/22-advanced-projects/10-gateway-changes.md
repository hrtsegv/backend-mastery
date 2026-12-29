---
title: "The new code was everywhere for two weeks, and it had never run"
sidebar_label: "P4.2: New tables"
description: "Milestones 4 and 6 of the API gateway. How a table is replaced while thousands of requests are on their way, why a sample of a million requests misses a quarter of all routes, what to keep instead, and how a gateway survives a table that kills it."
---

# The new code was everywhere for two weeks, and it had never run

Each request to an API of Google Cloud passes a check: is it allowed, is there still quota? The program that does this is called Service Control, and it runs in every region.

On May 29, 2025, it got a new feature. It was installed carefully, one region after the other. Nothing bad happened. Nothing *could* happen: the new code only runs if there's a certain kind of policy, and nobody had one.

On June 12, at about 10:45 in the morning, somebody inserted a policy with fields that were empty by mistake. Policies are copied to all regions within seconds. The new code ran for the first time, everywhere at once, found an empty field, and crashed. Then it started again, read the same policy, and crashed.

[The report](https://status.cloud.google.com/incidents/ow5i3PPK96RduMcb1SsW) is worth reading. The cause was found within ten minutes, and there was a switch for exactly this feature. After 40 minutes, it had been turned off everywhere. In the largest region, it still took nearly three hours: all instances started together and overloaded the database from which they read their policies. And the first public message came after an hour, because the page for such messages was down as well.

In [Module 20](../20-system-design/21-api-gateway.md), you've seen Fastly: a valid change met an old bug. This is the same story four years later, at another company. The careful rollout was for the *program*. The data took another way, and it was faster.

:::tip[Predict first]
Your gateway keeps a sample of a million of yesterday's 2.5 billion requests to try new tables on them. There are 1,200 routes, and 1,095 of them were used yesterday. (a) How many of these are missing in the sample completely? (b) A team removes a route that two customers use, 40 times a day. How likely is it that the review notices it? (c) A new table makes your gateway crash. It starts again. What does it load?
:::

## Milestone 4: `changes`

A table is replaced while requests are on their way. In Go, the heart of it is one line:

```go
s := g.state.Load() // atomic.Pointer: once per request
```

Everything else follows from taking the "once" seriously.

**Once per request.** Whoever looks a second time, deep in some function, may find another table. Then the request was allowed by the old one and forwarded by the new one, and a route that needed a login for five years is open for one request. The bench sends requests in the same moment as `Load` to find this. Give the *state* to your functions, never the gateway.

**Build it completely, then swap.** Check, copy, build the index of prefixes, prepare connections. If one of these fails, nothing has happened yet. After the swap, nothing may fail.

**Copy what you get.** The caller is allowed to change their slices after `Load`. If you've kept them, your table changes without a new number.

**What belongs to a table, and what doesn't?**

| | With the table | Longer than a table |
|---|---|---|
| Routes, limits, addresses | ✓ | |
| Buckets of the customers | | ✓ |
| Open requests of each service | | ✓ |
| Remembered tokens | | ✓ |
| Connections | | as long as the instance is in the table |

If a new table also means new buckets, every change gives all customers a full `Burst`, 30 times a day. And if the counter for open requests starts at 0, a hanging service gets all its places a second time.

**Connections to instances that are gone** have to be closed: the idle ones at once, the busy ones after their request. Otherwise the gateway keeps something alive that others want to switch off. That's the planted error that the bench needs two runs for.

**The number is in every log record.** `Record.Table` looks like a detail. During an outage, it's the difference between "since 14:10" and "since table 1,312".

## Yesterday's requests, but which ones?

Now the best idea from Module 20: decide yesterday's requests with the old and with the new table, and count the differences. It said "take a million". `shapelab` asks what a million sees. It invents a day with 2.5 billion requests, where a few routes and customers have most of the traffic, as in real life:

| What you keep | Routes missing, of 1,095 | Customer and route missing | Room |
|---|---:|---:|---:|
| 100,000 requests | 546 | 98% | 20 MB |
| 1 million | **254** | **94%** | 200 MB |
| 10 million | 104 | 82% | 2 GB |
| **one of each shape** | **0** | **0%** | **152 MB** |

*(Simulated with a fixed seed. 200 bytes for each request.)*

A sample is good for questions about *most* requests. But nobody breaks the route that everybody uses. That one is noticed after ten seconds anyway. What a review has to find is the small route with two customers, and a sample is blind exactly there:

| Somebody removes a route with | The sample of a million notices it | The shapes say |
|---|---:|---|
| 40 requests per day, 2 customers | in 2% of the cases | "40 requests, 2 customers" |
| 2,000 requests, 42 customers | 55% | "1,980 requests, 42 customers" |
| 100,000 requests, 126 customers | 100% | "100,010 requests, 126 customers" |

### A shape

What can a table decide by? The path, the customer, the method, whether there's a good token, the size of the body. Nothing else. Two requests that agree in all of these are decided in the same way, always. So keep one of them, and a counter:

```go
type Shape struct {
    Path     string // the first 3 parts, numbers as *
    Method   string
    Customer string // "" on public routes
    Token    bool
    Body     uint8  // 0, up to 1 KB, 10 KB, 100 KB, …
}
// map[Shape]int64, written to the disk every hour
```

2.5 billion requests become 760,000 shapes. (The lab has the route in a shape, and not the path.) That's less than the sample, it misses nothing, and the answer has *customers* in it: "team 12 breaks something for 2 customers, and these are their names".

There's a second advantage. A list of real requests contains what's in URLs: search words, addresses, sometimes passwords. A shape doesn't. You can keep it for 35 days and sleep well, and then the last day of the month is in it, too.

**Three limits.** Know them before you trust it:

- **The path has to be shortened, and that's a decision.** With all numbers in it, each request has its own shape. With only the *route* in it, you couldn't decide by a new, longer prefix. Three parts are a compromise. Whoever uses longer prefixes needs more.
- **Size steps are coarse.** A new `MaxBody` between two steps can't be decided exactly. Make the steps fit the limits that you allow.
- **Shapes have no time.** They say *that* somebody asked 40 times, not whether it was within a second. For a new *limit*, you need the busiest second of each customer as well.

And limit the map itself. An attacker who invents paths would fill it. Requests with a 404 get one shape for all of them.

## Milestone 6: `tablecheck`

A program for the review, not a part of the gateway. But it uses the *same function* `decide`, from the same package. If you write it a second time, you check a different gateway.

1. The gateway counts shapes and writes them away every hour. Twenty gateways write twenty files, and adding them up is easy.
2. `tablecheck old.json new.json shapes/*` reads the files of the teams strictly (`DisallowUnknownFields`), builds both tables, and decides all shapes twice.
3. It prints differences as a person needs them, the most dangerous first:

```text
table 1,311 → 1,312, team-07: 1 route changed, 1 removed
  OPENED   /billing/export/   needs no login any more
           3 customers, 1,204 requests in 35 days
  REFUSED  /v1/legacy/        404 instead of team-07
           2 customers, 40 requests per day: acme, initech
  0 other differences in 760,000 shapes
```

4. **"OPENED" needs a second person.** All others need a reason in a sentence.
5. Fields that don't change a decision (`Timeout`, `MaxOpen`, instances) are listed separately. The shapes can't judge them. Only the first gateway can.

Your target is a million shapes in 10 seconds. Deciding isn't the problem: the lab needs 1.5 ms for 760,000, without looking for the route. Most of the time goes into reading the files.

## The table that kills

Back to Google. What if a table gets through everything, and your gateway crashes?

**A crash is worse than an error.** With an error, one request fails. With a crash, all connections are gone, the gateway starts again, loads the same table, and crashes again. And it does that on every machine that has the table.

Five lines of defence. Each one is short:

1. **Try it before you use it.** `Load` decides a few thousand shapes with the new table *inside the gateway* before it swaps, with a `recover` around it. If something panics, `Load` returns an error. That's the only check that uses the program which will really run.
2. **A panic costs one request.** `net/http` catches panics of a handler. **[Guaranteed]** by the documentation of `http.Handler`. But not those in goroutines that you've started yourself. There, one panic ends everything.
3. **One gateway of twenty first.** For five minutes, with an automatic way back.
4. **A note on the disk.** Before the gateway uses table 1,312, it writes "trying 1,312". After a minute without a crash, it deletes the note. If it finds the note *while starting*, 1,312 has killed it, and it takes 1,311 and shouts. That's the answer to (c), and it's perhaps ten lines.
5. **A new field needs a table that uses it, on the day of the release.** That was the gap: the new code had never run. If your new version understands `Mirror`, then a test table with `Mirror`, and also one with an *empty* `Mirror`, has to be a part of its rollout.

And if all gateways start at the same moment, they shouldn't ask the same place at the same moment. The table is on their own disk. New ones are fetched [with chance](../11-distributed-foundations/06-retries-as-a-protocol.md) in the time between two questions.

:::warning[Open or closed?]
Google's report says that a check that fails should let requests through in the future. That's right for a *quota*. For the question "whose token is this?", it would be a catastrophe. Decide it for each check separately, and write it down: the limit fails open, the identity fails closed.
:::

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/shapelab   # 1 s, always the same result
```

1. Take 100 million requests as a sample instead of 10 million. Predict how many routes are still missing, and how much room it takes.
2. Leave out the kind of request (method, token, size), so that a shape is only route and customer (`[]float64{1}`). How much smaller does it get? Which of the wrong changes from [Module 20](../20-system-design/21-api-gateway.md#twelve-wrong-changes-and-four-checks) would you no longer notice?
3. How many different shapes does one of *your* projects have? Take its log for a week, `cut`, `sort`, `uniq -c`.

## Exercises

1. **Debugging.** In the log, there's a request with table 1,312, which was refused with 401. In 1,312, this route is public. The team is sure that the table is right. Name two possible reasons in the gateway.
2. **Design.** Teams want to try a route before everybody gets it: "only for customer `acme-test`". Do you add a field `Customers` to the route? What happens to the shapes and to check 3?
3. **Decision.** After an attack, somebody wants a rule that's everywhere within ten seconds, without `tablecheck` and without the first gateway. What may this fast way do, and what never?
4. **Reasoning.** Why does the specification refuse a wrong table completely, instead of taking the 39 good teams and leaving out the bad one?

<details>
<summary>Solutions</summary>

1. The request looked at two tables: decided by the old one, and the
   number was read from the new one afterwards. Or the public field
   was read correctly, but the token was checked *before* the route
   was known, and a wrong token gave a 401 at once. In both cases,
   the record has to come from the same state as the decision.
2. It's a good field: it's a part of the decision, and the shape
   already contains the customer. So check 3 works with it. But the
   rule "the longest prefix wins" isn't enough any more, because two
   routes can have the same prefix. Write the new rule down, and into
   `truth.go`. And give the field an end date.
3. It may *refuse* or *limit*, for one customer, one address or one
   route, and it ends by itself after a day. It may never open
   something, or send requests to another place. The worst that it
   can do is then an outage for a few, not a hole for everybody.
   Test the fast way every month. Otherwise it's new code on the
   day of the attack.
4. Because nobody can say what "leaving out" means. Without the routes
   of team 7, the requests to `/team07/open/` may fall to a shorter
   prefix that belongs to someone else. And the number 1,312 would
   mean something different on each gateway. The old table was good
   until a minute ago. It's good for another hour.

</details>

## What breaks this design?

- **A route that's used once a year.** It isn't in 35 days of shapes. If a team removes a route without requests, `tablecheck` should say "nobody has used it for 35 days", and not "no differences".
- **The same decision, another result.** The new instances of a service are slow. The path is cut in the wrong place. No shape shows that. That's why there's the first gateway.
- **The function `decide` learns to ask.** One look at a database, one look at the clock, and yesterday can't be repeated. Somebody will want it. Say no.
- **The way back needs what's broken.** If "back to 1,311" needs Git, the build and a review, then it takes an hour. Each gateway has the last tables on its disk. Practise it.

## Interview perspective

"How do you roll out configuration?" If you say "like code, step by step", you're better than most. Then tell the Google story in three sentences, and make the point: the rollout of the code was perfect, and it proved nothing, because the code never ran. So the *first use* of a feature is a release, too. If they ask how you test a table, don't say "with a sample". Say what a sample can't see, and what you keep instead.

## Solution to the prediction

(a) **254**, nearly a quarter. (b) **2%.** (c) If you've done nothing about it: **the same table**, and it crashes again.

## Summary

- One request looks at the table once. The number is in the log.
- Build completely, then swap. Counters, tokens and places live longer than a table.
- A sample shows what most requests do. Changes break what few people use. Keep shapes: 760,000 instead of 2.5 billion, and nothing is missing.
- Code that never ran hasn't been rolled out.
- A gateway has to survive a table that kills it: try it first, and leave a note on the disk.

## Further reading

- [Google Cloud incident report, June 12, 2025](https://status.cloud.google.com/incidents/ow5i3PPK96RduMcb1SsW) (type: incident report). Read the list of measures at the end, and mark which of them your gateway already has.
- [`sync/atomic.Pointer`](https://pkg.go.dev/sync/atomic#Pointer) (type: documentation). The example in `atomic.Value` shows exactly this pattern: configuration that's read often and replaced rarely.
- [Canarying Releases](https://sre.google/workbook/canarying-releases/) — The Site Reliability Workbook, Chapter 16 (type: book chapter). For the first gateway of twenty: how long, how much, and compared with what.
