---
title: "Eighteen warnings, and six people got through"
sidebar_label: Production readiness
description: "A readiness review that asks 'is there a timeout?' gets sixteen honest answers of yes, and all sixteen are wrong. A review that starts the program, breaks something and looks needs 13 seconds. What only people can show, who decides, and the review of your own flag service."
---

# Eighteen warnings, and six people got through

On October 1, 2013, the United States opened a website on which people were to choose their health insurance. 250,000 came at the same time, five times as many as expected. The first outages began within two hours. At the end of the day, [six people](https://oig.hhs.gov/reports/all/2016/healthcaregov-case-study-of-cms-management-of-the-federal-marketplace/) had managed to choose a plan.

Had nobody noticed anything beforehand? The government's inspectors looked into it. Between July 2011 and July 2013, the agency had received **18 documented warnings**. One report from April 2013 had a list of the ten greatest risks, and too little planning for the load was on it.

But the reports of one consulting firm only went to the technicians. Those of another only went to the top, and the technicians never learned what it had found. A complete test from beginning to end never took place, because the parts were finished too late. **There had been enough reviews. But nothing depended on their results.**

A year later, the same agency opened the site for the second time. On the first day, 60,000 applications came in, and the site stayed up.

:::tip[Predict first]
The author of a small service answers 16 questions, all with "yes". "Is there a timeout for the store?" – "Yes, 1 second." "Are panics caught?" – "Yes, by the server." Then a program starts the service, breaks something, and looks.

(a) How many of the 16 answers are right? (b) If all the faults are in the same program, does one round of the review find them all? (c) A repaired version allows at most 10 connections to the store. 300 writes arrive at once, and each gives up after a second. How many connections does the store see at the same time?
:::

## "Is there …?" and "show me"

`readylab` contains a flag service like your [`flagsvc`](../06-go-production/15-project-config-service.md), only smaller. Its author isn't lying. They've thought of everything, and each answer describes a line that's really in the code. The review starts the program for each question, and does what the question is about:

| Question | The author | The program |
|---|---|---|
| Does it say when it's ready? | yes, `/readyz` | ready after 0.0 s, each flag a 404 |
| Does it start while the store is away? | yes, it tries again | the store comes back, the flags don't |
| What if the store is gone? | readiness notices it | reads work, but *all* instances are "not ready" |
| Is there a timeout for the store? | yes, 1 second | no answer after 5 s |
| Is the number of connections limited? | yes, 10 | 300 writes: 300 connections |
| Are there timeouts for clients? | yes, two | half a header: open after 6 s |
| Is the body limited? | yes, 1 MB | 64 MB in chunks: 169 MB of memory |
| Are settings checked at the start? | yes, with a warning | `MAX_BODY=1O48576`: it runs |
| Are secrets kept out of the log? | yes, we never log them | 5 failed writes: the key, 5 times |
| Is every request counted? | yes, by route and code | 50 failed writes: 0 counted |
| Do the metrics stay small? | yes, one row per route | 2,000 keys: 2,000 series |
| Does it clean up after itself? | yes, load-tested | 200 clients leave early: 200 goroutines stay |
| Is a write saved before the answer? | yes, it's sent at once | 20 confirmed, 0 in the store |
| Does it stop in an orderly way? | yes, on `SIGTERM` | 10 writes on their way: 0 answered |
| Are panics caught? | yes, by the server | the body `null` ends the program |
| Can you see which version runs? | yes, `/version` | `dev` |

I built these faults in, so 16 of 16 isn't a statistic. What matters is how *plausible* each answer is. Go through some of them, because you'll meet them again:

- **The timeout covers the wrong part.** `net.Dialer.Timeout` limits how long it takes to *connect*. A store that accepts the connection and then says nothing isn't covered. The timeout belongs to the whole request.
- **The limit has a similar name.** `MaxIdleConnsPerHost: 10` says how many *unused* connections are kept. **[Guaranteed]** The limit is called [`MaxConnsPerHost`](https://pkg.go.dev/net/http#Transport.MaxConnsPerHost), and its default means "no limit".
- **The check believes the sender.** `r.ContentLength > max` is false if the sender doesn't announce a length: then it's −1. [`http.MaxBytesReader`](https://pkg.go.dev/net/http#MaxBytesReader) counts what really arrives.
- **The panic happens elsewhere.** **[Guaranteed]** The server [catches a panic](https://pkg.go.dev/net/http#Handler) in the goroutine that runs your handler. The write is saved in a goroutine of its own, and there a panic [ends the whole program](https://go.dev/ref/spec#Handling_panics).
- **The secret is in an error.** Nobody logged it on purpose. The store's key was a parameter in the URL, and an error from `http.Client` contains the URL.
- **The counter comes after the `return`.** Requests that succeed are counted. The dashboard shows an error rate of 0% while nothing works.

What do they have in common? A normal day shows none of them, a load test that only measures speed doesn't either, and a reader of the code sees that "there's something there". They only show up **if somebody does the thing that they're about**.

> A review doesn't ask whether something exists. It asks to be shown. What can't be shown is "no" for the time being.

### One fault hides another

If all sixteen faults are in the same program, the first round only finds **12**. The other four look healthy:

- The program stops without losing a request. Of course: writes are confirmed before they're saved, so none is on its way.
- The metrics stay small, because requests that fail aren't counted at all.

You repair the twelve, everything's green, and the next day the metrics grow. So after each repair, the *whole* review runs again. That's only realistic if it runs by itself. This one takes 13 seconds.

### The repair didn't hold

My first repair of the connections was the one that you'd expect: `MaxConnsPerHost: 10`. The review said no again. The store saw between 17 and 156 connections at the same time.

The reason is worth remembering. 300 writes want to go through 10 connections, and each write takes 200 ms. Most of them give up after their second. Then the pool closes the connection and gives the place to the next one. But **the store doesn't know that nobody's waiting any more. It's still working on the old request**, and now it gets a new one as well. The limit applies to what your program believes, and not to what the store has to do.

What helps is letting in only as many as can be served in time: 10 on their way and 20 waiting, and everybody else gets a 503 at once. Then the store sees exactly 10, and 30 people get an answer. That's the admission control from [Module 10](../10-scalability/10-admission-control.md), and the review made it necessary.

## What no program can show

`readylab` only sees the process. Three groups of questions stay with people:

- **What it depends on, and who depends on it.** Which users notice, and after how long?
- **What runs out by the calendar.** Certificates, contracts, the disk, the ID of type `integer`.
- **Who does what at night.** Does the person on call have the rights? Has anybody restored the backup?

The [24 questions from Module 17](../17-reliability/12-operability-review.md#a-review-in-which-only-proofs-count) cover them, with a proof for each. So a readiness review has two parts: one that a machine carries out for *every change*, and one that people go through *twice a year*, with somebody who doesn't know the service.

The second part finds what the authors don't see. When Google hands a service over to a specialized team, [that team does the review](https://sre.google/sre-book/evolving-sre-engagement-model/), because it's the one that will be woken up. If you don't have such a team, exchange with the neighbors: you do theirs, they do yours.

## What depends on it?

A review without consequences is a document. HealthCare.gov had 18 of them. There are three ways to deal with a "no", and a fourth isn't allowed:

1. **Repaired** before the first user comes.
2. **Later**, with a date and one name.
3. **Accepted**, with a sentence on what happens then, signed by the person who's responsible for the launch.

The fourth would be "noted".

For this to work, both sides need to see the same page: those who know what's broken, and those who decide whether to go live. One page per service, and it says at the top what it's ready *for*:

```markdown
# flagsvc: ready for 5 internal services, 300 reads/s
Not for: browsers, more than 200 watchers, a second region.

| Question | Shown by | Result | On |
|---|---|---|---|
| Stops in order   | readylab, in CI     | 10 of 10     | each change |
| Silent store     | readylab, in CI     | 503 in 1.0 s | each change |
| Restored a backup | by hand            | 11 min       | Nov 3 |
| Load at twice the peak | no           | by Jan 15, Mira | – |
| One region only  | accepted            | flags freeze | signed: Jon |
```

The first line is the most important one. "Ready" without "for what" isn't an answer. Your service is ready for 300 requests per second, and it won't be for 30,000.

### How much for which service?

If a tool for ten colleagues has to go through 40 questions, people will hide their tools from you. Decide on levels beforehand:

| | Tool for a team | Normal service | Everybody needs it |
|---|---|---|---|
| Questions to the program | start, stop, settings, version | all 16 | all, plus your own |
| Questions to people | backup, owner, how to switch it off | all 24 | all, twice a year |
| Load test | no | before the launch | every three months |
| Reviewed by | the author | another team | whoever is on call for it |

### When does it start?

Not at the end. "Can it be moved to a second region?" is a question that costs an afternoon during the design and three months in the week before the launch. Three moments are cheap:

- **When it's designed:** the questions about dependencies and load. They're part of the [design sheet](../20-system-design/index.md).
- **At the first deployment, even if it's empty:** the 16 questions, in CI. From then on, they can't become red without anybody noticing.
- **Before the first real user:** the questions to people, the load test, and one complete run from the outside through *all* parts. That's what was missing in 2013.

And then not everybody at once. A launch is a deployment, and the [next chapter](./02-deployment-strategies.md) shows how small the first step should be.

## Your flag service

`readylab` can review your own program. Print the description of the example, and change it:

```bash
cd projects/labs
go build -o /tmp/readylab ./21-production-engineering/readylab
/tmp/readylab -print > /tmp/flagsvc.json
/tmp/readylab -target /tmp/flagsvc.json
```

The file says how your program is started, and which paths it has. `{addr}` becomes a free port, and `{store}` becomes the address of a proxy that the review puts in front of your real store. It can delay it, silence it, or cut it off, and it works with PostgreSQL just as with anything else that uses TCP.

The specification of P2.1 promises more than these 16 questions cover. Add a check for each:

| Promise | Show me |
|---|---|
| The SDK never blocks | freeze the service with `kill -STOP`, then 1,000 lookups in less than 1 ms each |
| A client starts while the service is down | once with the file from the last run, once without |
| A change reaches everybody | 100 watchers, and the time of the *last* one |
| No more than `MaxWatchers` | one more than allowed: it's refused, and the others stay |

`kill -STOP` is the most useful command in this chapter. The process still exists, its port accepts connections, and it never answers. Most programs aren't prepared for that.

## What breaks this design?

- **It becomes a form.** After the third time, people know which answers are accepted. Every question needs an output, and the output is newer than the last change.
- **It's about the program from March.** Whatever isn't checked automatically gets old. Give each line an end date, after which it counts as "no".
- **It only checks what's easy to check.** 16 green lines, and nobody has asked whether the service does something useful. The first question in Module 17 is what users want to do, and it comes first for a reason.
- **"Accepted" becomes the usual answer.** Count the signatures. If one person has accepted 30 risks, they've accepted none.
- **A check that has never been red.** Does yours find the fault at all? `readylab -each` puts in one fault at a time and looks at which question finds it. Do the same with each check that you add.

## Experiment

```bash
cd projects/labs
# 13 seconds, Linux
go run ./21-production-engineering/readylab
# which question finds which fault?
go run ./21-production-engineering/readylab -each
```

1. In `service.go`, set `room` to 1,000. How many connections does the store see now? Run it several times. Why is the number different each time?
2. One fault is found by three questions in `-each`. Which one, and why?
3. Add a seventeenth question: "What happens if the disk is full?" You can give a program a tiny disk with `docker run --tmpfs /data:size=1m`. First predict what your own service does.

## Exercises

1. **Review.** Take a service that you've worked on. Answer the 16 questions from memory, in two minutes. Then show five of them. How many answers were right?
2. **Calculation.** 40 questions, 20 minutes each if a person shows them, 12 services, twice a year. How many working days is that? Which questions would you automate first, and how many days are left?
3. **Incident.** A service was reviewed in March, everything green. In June, a deployment cuts off 300 requests. What are three ways in which this can happen, and what would have shown each one in time?
4. **Decision.** Two weeks before the launch, the review finds: no load test, no restored backup, a log with personal data. The date is in the newspaper. What do you do about each one? Write the three lines for the page.

## Common misconceptions

- **"We have a checklist."** A list with "yes" in every line says what people believe. That's worth knowing, and it isn't the state of the program.
- **"Our tests are green."** They run with a store that answers, with clients that behave, and with settings without a typo.
- **"It has been running for a year without a problem."** Then it's been a year without a silent store. You don't know more than that.
- **"The review slows us down."** The part for the machine takes 13 seconds per change. What slows people down is a review *after* everything's finished.

## Interview perspective

"How do you know that a service is ready for production?" Many people list tools: monitoring, tests, CI. Better: "I ask what it should be ready *for*, and then I want to be shown a few things. Stop it under load. Silence its database. Start it with a wrong setting. Restore its backup." Then say what depends on it: each gap is repaired, gets a date, or is accepted by somebody with a name. If you're asked for an example, take the pool that's limited to 10 connections while the store sees 150. It shows that you've looked.

## Solution to the prediction

(a) **None.** Each answer describes something that exists in the code and doesn't work when it's needed. (b) **No, 12 of 16.** Four are hidden by others. (c) **More than 10**, between 17 and 156 in my runs, because the store is still working on requests that nobody is waiting for.

## Summary

A review that asks "is there …?" collects opinions. One that says "show me" finds the timeout that only covers connecting, and the limit that's called something else. Let a machine do this part, for every change, and repeat all of it after each repair, because one fault hides another. People look after the rest: dependencies, calendar, night duty. And something has to depend on the result: repaired, with a date, or accepted with a name.

## Further reading

- [HealthCare.gov: Case Study of CMS Management of the Federal Marketplace](https://oig.hhs.gov/reports/all/2016/healthcaregov-case-study-of-cms-management-of-the-federal-marketplace/) — Office of Inspector General, 2016 (type: report). The best description I know of how warnings disappear in a large project. Read the ten lessons at the end.
- [Reliable Product Launches at Scale](https://sre.google/sre-book/reliable-product-launches/) — Google, SRE book, chapter 27 (type: book), with the [checklist](https://sre.google/sre-book/launch-checklist/) in the appendix.
- [Operational Readiness Reviews](https://docs.aws.amazon.com/wellarchitected/latest/operational-readiness-reviews/wa-operational-readiness-reviews.html) — AWS (type: guide). How questions grow out of incidents.
