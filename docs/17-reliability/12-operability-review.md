---
title: "Nobody had changed anything, and that was the problem"
sidebar_label: Operability review
description: "Things that fail by the calendar: numbers that run out, certificates, tokens, disks. A review with 24 questions before a service goes live, in which only proofs count as answers, and runbooks that still help at 3 a.m."
---

# Nobody had changed anything, and that was the problem

*This story is constructed. The case of Basecamp further down is real.*

The service has been finished for two years. The team is working on something else. No deployments, no settings, no incidents. "It just runs."

On a Wednesday at 11:26, it stops accepting events. In the log: `nextval: reached maximum value of sequence "events_id_seq" (2147483647)`. The last change was 23 months ago.

:::tip[Predict first]
A table has an `id` of type `integer` (at most 2,147,483,647), and gets 200 new rows per second. After how many days is it full? And how long would it have to take at 20 rows per second for you to notice it in time by yourself?
:::

## What fails by the calendar

2³¹ / 200 = 10.7 million seconds = **124 days**. At 20 per second it's 3.4 years, and that's worse: by then, nobody who built it is there any more.

The usual rule says that outages come from changes. There's a group for which the *opposite* is true. They come because nothing has been changed for too long:

| What runs out | Typical time | Seen in advance by |
|---|---|---|
| IDs of type `integer` | months to years | the query below |
| Certificates | 90 days to a year | check from outside: "expires in less than 21 days" |
| The *root* certificate, or your own CA | 5–10 years | an entry in a calendar that outlives you |
| Tokens and passwords for partners | 1–2 years | a list with a date and an owner |
| Disk | weeks | forecast: "full within 4 days" ([Module 15](../15-observability/08-slo-alerting.md)) |
| Quotas of the cloud account | with growth | share of the quota as a metric, alert at 80% |
| Transaction numbers in PostgreSQL | weeks to months, if `VACUUM` hangs | `age(datfrozenxid)` ([Module 8](../08-databases/index.md)) |
| Versions: Go, PostgreSQL, Kubernetes | 1–5 years | end-of-support dates |
| Domains, credit cards, contracts | years | somebody other than the person who has left |

It happened to Basecamp, a project management service, in [November 2018](https://signalvnoise.com/svn3/update-on-basecamp-3-being-stuck-in-read-only-as-of-nov-8-922am-cst/). A table for tracking had reached 2,147,483,647. Changing the column to `bigint` meant rewriting a very large table, and until it was done, for almost five hours, customers could only read. The problem was well known, and even their own framework had used the larger type for new tables for two years.

For certificates, it's becoming stricter. The maximum lifetime of public ones is being [reduced step by step](https://cabforum.org/2025/04/11/ballot-sc081v3-introduce-schedule-of-reducing-validity-and-data-reuse-periods/) from 398 days to 47 in March 2029. By then at the latest, nobody can renew them by hand. That's good news: whatever happens every month is practiced. Whatever happens every two years is an outage.

```sql
SELECT c.relname AS table, a.attname AS column,
       round(100.0 * s.last_value / CASE a.atttypid
             WHEN 'int2'::regtype THEN 32767
             WHEN 'int4'::regtype THEN 2147483647
             ELSE 9223372036854775807 END, 1) AS percent
FROM   pg_sequences s
JOIN   pg_depend d ON d.classid = 'pg_class'::regclass
       AND d.objid = format('%I.%I', s.schemaname, s.sequencename)::regclass
       AND d.deptype IN ('a', 'i')
JOIN   pg_class c     ON c.oid = d.refobjid
JOIN   pg_attribute a ON a.attrelid = c.oid AND a.attnum = d.refobjsubid
ORDER  BY percent DESC NULLS LAST;
```

It looks at the type of the *column* and not only that of the sequence, because a sequence with room for 9 billion billion numbers doesn't help if the column is an `integer`. The columns that *refer* to this one also have to be checked, and the query doesn't find these.

For everything in the table, the same rule applies: the alert must come early enough for the *slowest* way to repair it. If it takes three weeks to convert the table, then 95% is too late.

## A review in which only proofs count

Before a service goes live, and once a year afterwards, somebody from *another* team asks these questions. (Sixteen of them can be asked [by a program](../21-production-engineering/01-production-readiness.md).) The special thing about it is the third column. "Yes, we have that" isn't an answer. An answer is something that you can look at.

| | Question | Proof |
|---|---|---|
| **Promise** | | |
| 1 | What do users want to do, and what's the goal for each? | the definition from [Chapter 1](./01-what-do-you-promise.md), numbers of the last 28 days |
| 2 | What happens if the budget is empty? | the signed policy |
| **Dependencies** | | |
| 3 | What does it need to run, to start, to be repaired? | the file from [Chapter 3](./03-failure-domains.md) |
| 4 | Which of these may be missing? | date of the last experiment |
| 5 | How long may a call take, over all layers? | the table from [Chapter 4](./04-timeouts-across-the-graph.md) |
| **Load** | | |
| 6 | At what load does it break, and *how*? | the curve of a load test ([Module 16](../16-performance/index.md)) |
| 7 | What happens at twice that? | the same test, continued |
| 8 | Is there enough left without one zone? | peak of the last month ÷ capacity |
| 9 | Can one customer use up everything? | the limit, and what the customer sees |
| **Change** | | |
| 10 | How long does the way back take? | duration of the last rollback, with date |
| 11 | Do code *and settings* go out in steps? | the log of the last change |
| 12 | Does the old version fit the new database schema? | the test for it |
| **Seeing** | | |
| 13 | How do you find out that users have a problem? | the last alert: before or after the first complaint? |
| 14 | Does each alert have something that you can do? | the runbook behind each one |
| 15 | Can somebody who doesn't know the service follow a single request? | they do it now, during the review |
| **Calendar** | | |
| 16 | What runs out, and when? | the list, with owners |
| 17 | What grows, and when is it full? | the forecast |
| **Data** | | |
| 18 | When was the backup last restored, how long did it take? | the alert on its age ([Chapter 8](./08-backups.md)) |
| 19 | Who can delete data *and* backup? | the list of rights |
| 20 | How do you repair wrong data? | the last case, or a drill |
| **People** | | |
| 21 | Who's called at 3 a.m., and who if they don't answer? | a test call |
| 22 | Can this person do what they have to? | rights tried out with *their* account |
| 23 | How often is somebody woken up? | number per week |
| 24 | How do you switch the service off? | the switch, and who's affected |

For each answer: **proof** (2 points), **said but not shown** (1), **no** (0). The interesting ones are those with one point. A "no" is known. A "yes, surely" is a surprise that's waiting.

Not everything has to be green. An internal tool with ten users needs 1, 10, 16 and 18. Decide beforehand which ones are necessary for which kind of service. And for each gap, there's a date or a signature: "We accept this." Google does something similar before a specialized team [takes over a service](https://sre.google/sre-book/evolving-sre-engagement-model/).

## A runbook for 3 a.m.

According to the [SRE book](https://sre.google/sre-book/introduction/), a prepared instruction roughly triples the speed of a repair. But most of them are written for the author, at 3 *p.m.*

| Bad | Good |
|---|---|
| "Check whether the database is overloaded" | "Open [this graph]. Above 200 → step 3. Below → step 5" |
| "Restart the service if necessary" | `kubectl rollout restart deploy/orders` "takes 90 s. Harmless, up to twice" |
| "Contact the database team" | "Call +49 …, day and night. Tell them: …" |
| Explains the architecture for two pages | The first line says what users notice at the moment |
| Last changed: 2023 | Last *used*: November 14, by Ada, step 4 corrected |

The structure:

```text
PAYMENTS: ERROR RATE ABOVE 2%                               As of: 2026-12
Users see: "payment failed". Orders aren't lost.
1. Was there a deployment or a setting in the last hour? [list]
   Yes → roll back: `deploy back payments` (4 min). Don't ask anybody.
         Then step 5
2. Is it one zone? [graph]
   Yes → `traffic drain zone-2` (1 min)
3. Is it the provider? [their page, our graph per provider]
   Yes → `flag set pay-later on`. Allowed up to 4 h.
         Tell customer service
4. None of these after 15 minutes → call the second person: [number]
5. Over when: below 0.1% for 10 minutes.
   Then write what you did here: [link]
```

Each step has a question that can be answered with yes or no, a command that can be copied, how long it takes, and whether it's dangerous. The test: a person who doesn't know the service carries it out, and you watch in silence.

And if a runbook contains no decision at all, only steps, then it's a **program that nobody has written yet**. Write it. Then the alert can start it by itself.

## Is it bearable?

The last group in the review is the one that's most often left out. A service that wakes somebody up three times per week isn't operable, whatever its availability. People who are tired make more mistakes, and the good ones leave.

Google plans with [at most two incidents per shift of 12 hours](https://sre.google/sre-book/being-on-call/), because each one, with its follow-up work, costs about six hours. That's for a paid full-time team. For a team that also has to develop, one per *week* is a lot. If it's more, treat it like an empty error budget: new features stop.

Count how much time per week goes into work that's repeated and changes nothing (restarting, cleaning up, granting rights by hand). It grows with the number of users, and your team doesn't.

## What breaks this design?

- **The review becomes a form.** Everybody ticks the boxes, and nobody asks for proofs. Better 8 questions with proofs than 24 with ticks.
- **It comes too late.** One day before the launch, the answer "we can't roll back" changes nothing any more. Do questions 3 to 9 with the design, and the rest before going live.
- **It's a gate, and not help.** Then teams avoid it. The reviewer writes at least one of the missing things *together* with the team.
- **Once is enough.** Two years later, the limits, the people and the load are different.

## Experiment

There's no program for this chapter, because the experiment object is a system of yours.

1. Run the query above on a database that you have. Is there a column above 10%? In which year is it full?
2. Certificates: `openssl s_client -connect example.com:443 </dev/null 2>/dev/null | openssl x509 -noout -enddate`. Do it for all addresses that you're responsible for, *including* internal ones. How many did you have to search for?
3. Take one runbook, and carry it out word for word on a test system. At which step do you get stuck?

## Exercises

1. **Review.** Answer the 24 questions for a service that you operate, or for P2.7, with points. Which three "ones" worry you the most?
2. **Writing.** Write the runbook for "the job queue is growing" (P2.7) in the form above. Give it to somebody who doesn't know the project.
3. **Calculation.** 40 certificates with 90 days, renewed by a job 30 days before the end, which fails in 1% of the attempts and tries once per day. How probable is it that one of them expires in a year? And if the job itself doesn't run any more?
4. **Decision.** A table has 1.4 billion rows with an `integer` id, 300 more per second. Conversion takes a weekend with a read-only system, or six weeks without one. When do you have to start at the latest, and which way do you choose?

## Common misconceptions

- **"It's been running for two years without a problem."** Then the things that last two years are just about to run out.
- **"The certificate is renewed automatically."** And who notices if *that* stops?
- **"There's a runbook."** Has anybody who didn't write it ever used it?
- **"Operability is the job of operations."** The questions about rollback, limits and data are decided in the design.

## Interview perspective

"What do you need before this goes live?" Don't list tools. Name five questions with the proofs that you'd want to see: the goal, the way back with its duration, the behavior beyond the limit, the last restore, the person who's called. Then add something that fails by the calendar, because hardly anybody does. In a design interview, two sentences at the end are enough: "What runs out first here is …, and I'd see it … weeks in advance."

## Solution to the prediction

**124 days** at 200 rows per second. At 20 per second, it's 3.4 years. The second part is a trick question: no time is long enough for you to notice it by yourself. The slower it is, the more certain it is that the person who knew about it is gone. Only an alert with a date helps.

## Summary

Some outages come because nothing was changed: IDs, certificates, tokens and quotas run out by the calendar. Make a list with dates and owners, and alert early enough for the slowest repair. Before a service goes live, somebody from outside asks questions for which only proofs count, and "yes, surely" is the most dangerous answer. A runbook consists of yes/no questions, commands and durations. And if it wakes people up too often, it isn't finished.

## Further reading

- [Update on Basecamp 3 being stuck in read-only](https://signalvnoise.com/svn3/update-on-basecamp-3-being-stuck-in-read-only-as-of-nov-8-922am-cst/) — David Heinemeier Hansson, 2018 (type: postmortem). A number that ran out, told while it was happening.
- [Being On-Call](https://sre.google/sre-book/being-on-call/) — Andrea Spadaccini, Site Reliability Engineering (type: book). How much is bearable, with reasons.
- [Launch Coordination Checklist](https://sre.google/sre-book/launch-checklist/) — Google, Site Reliability Engineering (type: book). Another list of questions. Compare: what's missing in this one, what in that one?
