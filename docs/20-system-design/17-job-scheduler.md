---
title: "A bank lost its list of nightly jobs, and it took three weeks to catch up"
sidebar_label: "Case study: job scheduler"
description: "10,000 jobs every night. If they begin when people ask for it, they need 74 machines. If the scheduler knows by when they're needed, five are enough. Why 03:00 isn't after 02:00, how to notice a job that never began, and what to do in the morning after a lost night."
---

# A bank lost its list of nightly jobs, and it took three weeks to catch up

On Sunday, June 17, 2012, the RBS group in the UK installed a new version of its batch scheduler. That's the program that puts the nightly jobs of a bank into the right order: withdrawals, transfers, wages, then the new balances. On Monday night, it was slow, and jobs failed. On Tuesday, the team went back to the old version.

But the two versions weren't compatible, and nobody in the team knew that. [According to the regulator](https://www.bankofengland.co.uk/-/media/boe/files/prudential-regulation/enforcement-notice/en201114.pdf), "a significant number of jobs failed to appear in the batch queues". So people loaded jobs by hand. On Thursday, Ulster Bank was more than a day behind. The next day's jobs began while those of the day before were still running, and the two got in each other's way.

NatWest and RBS had problems until June 26, and Ulster Bank until July 10. At least 6.5 million customers were affected, and companies couldn't pay wages. The fines came to £56 million. What the bank had lost wasn't a machine. It was the list of *what should run*.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). A company has 120 teams with 10,000 jobs each night, and 300,000 small ones during the day. New prices have to be valid at midnight, most reports have to be there at 6:00 or 8:00, and some jobs need the results of others. One night, the scheduler will be gone. [Project P3.4](../13-consensus-and-coordination/15-project-scheduler.md) builds the mechanism: who begins a job, and what if that machine dies? Here, design the night as a whole.

Predict as well: (a) Nearly half of the teams have written "00:00" into their schedule. How many machines do you need if every job begins when it was asked for, and every result is there in time? How many if the scheduler knows by when each result is needed? (b) A job at 02:00 takes 25 minutes, and 1% more each week. The next one begins at 03:00 and uses its result. When does this go wrong for the first time, and who notices?
:::

## The hard part

*People say when a job should begin. What they need is a result at a certain time, and nobody notices a job that didn't begin at all.*

Both halves come from the same mistake: the schedule contains the wrong information. `0 0 * * *` says when to press a button. It doesn't say why.

## Nobody needs 00:00

`nightlab` plays one night with 10,000 jobs and 875 hours of work. A machine runs 16 jobs at the same time. How many machines until every result is there in time?

| Order | Machines | Busy, all day |
|---|---:|---:|
| Begin when it was asked for | **74** | 3% |
| The same, spread over the next hour | 21 | 11% |
| Urgent ones first, the rest as it comes | 8 | 28% |
| **Least time left before the deadline first** | **5** | 46% |

*(The jobs are made up: 45% are asked for at midnight, one in a hundred takes more than an hour, and 5% are urgent.)*

The usual advice is the second line: use a random minute instead of 00:00. It helps you, and it helps everybody else. GitHub writes that scheduled workflows [can be delayed or even dropped](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule) when too many begin at the start of an hour. But it's a repair of a wrong question.

The right question has three parts: *From when on can it run? By when do you need it? How long does it take?* The first two come from the team. The third one doesn't have to be asked: the scheduler has seen the last 30 runs. Then it always takes the job with the least time left, "needed by" minus "takes about".

The estimate may be bad. If it's wrong by a factor of three for many jobs, five machines are still enough. You'll see it in the experiment.

### The night with one machine too few

Now take one of the five machines away:

| With 4 machines | Late | Urgent ones |
|---|---:|---:|
| Begin when it was asked for | 3,043 | 450 |
| Urgent ones first | 2,648 | 0 |
| Least time left first | **2,839** | 0 |
| **The same, but the 72 longest jobs go last** | **46** | 0 |

The clever rule has fallen off a cliff: from 0 to 2,839. If there isn't enough time for everybody, it always works on what's nearly too late, and so everything becomes late.

The last line isn't a better algorithm. It's a decision about whom to disappoint. 72 jobs of 10,000 need more than an hour and a half each, and if they wait, all the others are in time. A program can't know whether that's right. Maybe the board's report is one of them. So this list is written on a quiet day, by people: *what can wait until noon if the night is too short?*

## 03:00 isn't after 02:00

The most common dependency in the world looks like this:

```text
0 2 * * *   collect-sales       # takes 25 minutes
0 3 * * *   calculate-margins   # needs the sales
```

35 minutes of reserve, and that seems generous. But the shop is growing, and the first job takes 1% more every week. On an average night, the reserve would last for 88 weeks. Not every night is average, though: after about 43 weeks, the job isn't finished at 03:00 for the first time. In the second year, that happens on 128 nights, and in the third one nearly always.

What does the second job do? It takes the sales that it finds: *yesterday's*. It reports success, and the margins are wrong. Both jobs are green in every dashboard. **A gap in the clock isn't a dependency. It's a hope with a time zone.**

Two rules help. **Every run has the day that it's about.** It isn't "the run at 03:00", it's `margins for 2026-12-26`. Its result carries this name, and it reads only inputs with the same one. Airflow calls it the [data interval](https://airflow.apache.org/docs/apache-airflow/stable/core-concepts/dag-run.html). And **a run waits for data and not for a time**: as soon as `sales for 2026-12-26` is complete, `margins` may begin. If the sales come late, the margins come late. Late is visible. Wrong isn't.

## The job that didn't begin

A job that fails sends a message. A job that never began sends nothing, and that's what a healthy quiet night looks like too. So you can't wait for messages. You have to know what should be there.

That's why the scheduler writes down **the runs of the next 48 hours in advance**, as rows with the state *expected*. Then everything that didn't happen is a row that anybody can count. At 02:10, the table says:

```text
result for Dec 26    state      waits for         ready at   needed by
sales                running                      03:05      06:00
exchange rates       expected                     ?          05:00
margins              expected   sales             03:50      06:00
board report         expected   margins, rates    ?          08:00
```

Nothing has failed. But you can already see that the board report isn't going to be there, because it needs rates that nobody is calculating.

The column "ready at" is a forecast: when are the inputs there, plus the usual time. It turns the alarm around. An alarm at 08:00 says that it's too late. **Raise it when the forecast goes past the deadline.** Then it's 02:10, and there are six hours left to do something.

And who notices that the scheduler itself is gone? Somebody else. Every five minutes, it reports to a small service outside of the company. If the report is missing, that service calls. For the bank, that wouldn't have been enough: the scheduler was alive, and its list was incomplete. So compare the number of *expected* rows with yesterday's, too.

## The morning after

One night is lost. How long do you need to catch up? It only depends on how full your nights are:

| The night is so full | 50% | 70% | 80% | 90% | 95% |
|---|---:|---:|---:|---:|---:|
| Nights until everything is as before | 1 | 3 | 4 | 9 | 19 |

It's a simple division: *u* / (1 − *u*). A company that uses its machines "efficiently" at 95% needs almost three weeks for one lost night. That's also why a night should count as full at about 75%.

You needn't catch up on everything, though. What does a missed run mean? P3.4 has three answers, and we need a fourth one:

| Kind | Example | After three missed nights |
|---|---|---|
| A sum for a day | revenue for Dec 24, 25, 26 | run all three, in any order, also at the same time |
| A new picture | search index, stock list | **only the latest one** |
| A chain | balance = yesterday's balance + today | all three, **one after the other**, the oldest first |
| A message | "your parcel arrives today" | **none** |

The third line is the one that hurt the bank. A chain can't be made faster with more machines. And if the next day begins before the one before is finished, both are wrong. So the rule belongs into the scheduler and not into the runbook: *a chain never has two days in progress at the same time.*

Ask for the kind when a job is created. On the morning after, nobody has time to find it out for 10,000 jobs.

## The architecture

```mermaid
flowchart LR
  S["Schedules:<br/>what, by when,<br/>needs what"] --> P["Plan: one row for<br/>each expected run"]
  P --> Q["Order: least<br/>time left"]
  Q --> W["Workers"]
  W -->|"result for<br/>this day"| P
  P --> F["Forecast<br/>and alarm"]
```

**The plan is a table in PostgreSQL.** 310,000 runs per day are four per second, with three commits each. That's [nothing](./02-building-blocks.md#the-column-to-take-with-you). A worker takes the first row that's ready with `FOR UPDATE SKIP LOCKED`, and it holds a lease ([Module 13](../13-consensus-and-coordination/10-locks-and-leases.md)). The order is one column: the latest moment to begin.

**The result belongs to the run, and not to the attempt.** `margins for 2026-12-26` can be calculated twice, and the second one replaces the first in one step. Then a repetition is harmless, and nobody has to be afraid of the button "run again" ([exactly-once effects](../13-consensus-and-coordination/12-exactly-once-effects.md)).

| Rejected | Because | What would change our mind |
|---|---|---|
| cron on one machine | nobody knows what should have run | 50 jobs, plus something that notices silence |
| Each team has its own | the night is shared, and so are the results | teams that don't share anything |
| A queue with delayed messages | it only knows what's still in it, not what's missing | jobs that nobody waits for |
| A workflow engine for everything | most of the jobs have one step | long chains with branches. Then buy one, and keep the rules of this chapter |

**Promises.** Every expected run ends as *done*, *failed* or *left out*, each with a reason. Five minutes after the forecast has gone past a deadline, the owner knows it. A result never mixes two days.

**Five failures.**

1. *The scheduler is gone for two hours.* The rows for tonight have existed since yesterday, so you can see what's missing. When it's back, it goes on with the least time left.
2. *A job hangs.* After three times its usual duration, it's stopped and begun again. After the second time, a person gets a call.
3. *An input was wrong.* Somebody corrects the exchange rates of Tuesday. Each result knows its inputs, so there's a list of what has to be calculated again.
4. *The new version of the scheduler is broken.* The bank had tested the way back only without the last patch, and with queues that didn't look like the real ones. So the new version runs next to the old one for two weeks, writes its plan and starts nothing. Compare the two lists. Then move one team.
5. *The clocks are changed.* One night per year has no 02:30, and another one has two. `margins for 2027-03-28` exists exactly once in both cases.

**Attackers.** Whoever may write a schedule runs code in your network every night, while nobody's looking. So each job has the identity and the rights of its team, and not those of the scheduler ([Module 19](../19-security/05-authorization.md)). A change to a schedule is reviewed like code. The history shows parameters, but no secrets.

**What we watch.** The smallest reserve of tonight: forecast against deadline. Expected runs that haven't begun. How full the night is. And for each job, how its duration has changed since last month, because of the 43 weeks.

## Ten times, a hundred times

At **10×**, there are 3 million runs per day, 36 per second. One database still does that easily. What's full first is the night itself: the data grows, and eight hours stay eight hours. Then jobs that calculate everything again have to become jobs that only take what's new ([Chapter 13](./13-event-processing.md)).

At **100×**, divide the plan by team, so that one bad change doesn't empty all lists. Between the parts, there's only one kind of message: "*sales for Dec 26* is complete".

At **a hundredth**, 100 jobs, take one machine with cron. But let every job write a row at the beginning and at the end, and let a service outside call you if the last one hasn't reported by 6:00. That's an afternoon of work, and it's most of what's in this chapter.

## What breaks this design?

- **Everybody needs it by 6:00.** After a year, all deadlines look the same, and "least time left" is a fancy word for "first come, first served". So measure when a result is *read* for the first time. It's often at 10:30.
- **The chain grows in the middle.** Each team adds one small job, and nobody owns the sum. Give the *last* result an owner who has to agree to each new link.
- **The last day of the month.** Everything takes three times as long. The estimate must come from the last ends of the month, and not from yesterday.
- **"Run again" for something that isn't repeatable.** A job that sends mails or pays money needs an ID for each effect. The scheduler can offer the name of the run. It can't force anybody to use it.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/nightlab     # 1 s
```

1. Make the estimates bad: replace `0.25+0.2*` with `0.25+1.0*`. Now many are wrong by a factor of three. How many machines does the last plan need?
2. Set `long` to 20 minutes. Now 710 jobs go last instead of 72. Predict whether more or fewer jobs are late with four machines.
3. The first job grows by 0.3% per week instead of 1% (`1.01`). When does it go wrong for the first time? Is that better?

## Exercises

1. **Calculation.** 20 machines with 16 slots each, a night from 22:00 to 6:00, 1,900 hours of work. How full is the night? How many nights do you need after a lost one? How many more machines would do it in two?
2. **Decision.** Sum, picture, chain or message: (a) interest on savings, (b) the list of the 100 most popular products, (c) deleting files older than 90 days, (d) invoices for December, (e) "your subscription ends tomorrow"?
3. **Debugging.** The revenue report shows exactly the same number for Tuesday and Wednesday. All jobs are green. Name three explanations. What do you look at first, and why?
4. **Design.** Describe the exchange of the scheduler from this chapter in detail: when do both run, what do you compare, which number has to be zero, and how do you get back *after* the new version has written rows of its own?

## Common misconceptions

- **"If something had failed, we'd have got a mail."** The job that never began doesn't write mails.
- **"More machines make the night shorter."** Not for chains, and not for the longest job.
- **"We'll run the lost night tomorrow."** If tomorrow has room for two nights.
- **"The hard part is running each job exactly once."** That's [solved](../13-consensus-and-coordination/12-exactly-once-effects.md) with a name and an idempotent result. The bank's jobs didn't run twice. They didn't appear.

## Interview perspective

"Design a distributed job scheduler" is a popular question, and most candidates spend 40 minutes on leader election. Take five minutes for it: one table, `SKIP LOCKED`, leases, results under the name of the run. Calculate that 300,000 runs per day are four per second. Then ask: "By when are the results needed, and what do we do in the morning after a lost night?" Now you're talking about deadlines, forecasts, four kinds of missed runs and the size of the reserve. Very few candidates get there, and everybody who has worked with such a system will recognize it.

## Solution to the prediction

(a) **74 machines**, and they'd be busy for 3% of the day. If the scheduler knows the deadlines, **5**. (b) **After about 43 weeks**, and **nobody notices**. Both jobs report success, and the numbers are those of the day before.

## Summary

- Ask by when a result is needed and what it needs. The beginning follows from that.
- Name each run after the day that it's about, and let it wait for data and not for a time.
- Write down in advance what should run. Then a job that didn't begin is a row, and not a silence.
- After a lost night, you need *u* / (1 − *u*) nights. Decide for each job now whether missed runs mean all, one, none, or one after the other.
- If there isn't enough time for all, no order helps. Decide on a quiet day what may be late.

## Further reading

- Prudential Regulation Authority, [*Final Notice: Royal Bank of Scotland, National Westminster Bank and Ulster Bank*](https://www.bankofengland.co.uk/-/media/boe/files/prudential-regulation/enforcement-notice/en201114.pdf), 2014 (type: enforcement notice). Read 4.7 to 4.14: how an upgrade and its way back became three weeks.
- Google, [*Data Processing Pipelines*](https://sre.google/sre-book/data-processing-pipelines/), Site Reliability Engineering, Chapter 25 (type: book chapter). Why periodic jobs work well at first and get fragile as they grow.
- Apache Airflow, [*Dag runs*](https://airflow.apache.org/docs/apache-airflow/stable/core-concepts/dag-run.html) (type: documentation). Data intervals, and how missed runs are made up for ("catchup" and "backfill").
