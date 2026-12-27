---
title: "For two years, a number was up to 80 percent too high"
sidebar_label: "Case study: event processing"
description: "Three billion clicks per month, a page that shows them now, and an invoice that must be right. The total is stable while single customers change by minus 48 or plus 29 percent. Why a careful stream had more wrong customers than a naive counter, and how one machine counts a whole year again in 52 minutes."
---

# For two years, a number was up to 80 percent too high

In 2016, advertisers learned that Facebook's "average duration of video viewed" was wrong. It should have been the total time that people had watched, divided by everybody who had started the video. In fact, it was [divided only by the views of three seconds or more](https://www.facebook.com/business/news/facebook-video-metrics-update). Whoever left at once was missing below the line, so the average was too high. By 60 to 80 percent, said an advertising agency, and [for two years](https://techcrunch.com/2016/09/22/facebook-miscalculation-significantly-inflated-average-video-view-times-for-years/).

Read that as an engineer. No message was lost. Nothing was counted twice. Every program did exactly what was written in it. The number was fast and precise, and it answered a different question from the one on its label.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). Take the clicks of the [link shortener](./03-url-shortener.md): 3 billion per month. Companies see the clicks on their links while their campaign is running, and at the end of the month they pay for each one. Some clicks come from programs and not from people. Phones without a network send theirs hours later. Messages are repeated. And a year later, somebody asks how a number on an invoice came about. Design both ways: from the click to the page, and from the click to the invoice.

Predict as well: (a) You count one hour correctly a minute after its end, and again three days later. How much does the total change? How much can the number of a single customer change? (b) The definition of a click changes, and a whole year has to be counted again, 36 billion clicks. How long does one machine need: an hour, a day, or a month?
:::

## The hard part

*There's a fast number and a right number, and both have the same name.*

[Module 14](../14-messaging/13-stream-processing.md) has explained windows, late events, and state that survives a crash. All of that makes a stream correct. This chapter is about what's left when the stream *is* correct.

## One hour, seen at four moments

`recountlab` makes three days of clicks for 1,000 customers. Every number in this table was counted correctly, with everything that could be known at the time:

| Clicks from 12:00 to 13:00 | At 13:01 | At 14:00 | Next day | After 3 days |
|---|---:|---:|---:|---:|
| All customers together | 140,175 | 140,506 | 139,736 | 140,010 |
| An ordinary customer | 2,135 | 2,135 | 2,095 | 2,095 |
| One with a phone app | **3,527** | 3,624 | 4,478 | **4,564** |
| One that programs visit | **1,113** | 1,113 | 577 | **577** |

The total changes by 0.1%. You could put it on a wall. But the customer with the app has 29% more in the end, since a quarter of the clicks come from phones that were offline. And the last customer has 48% less: the list of programs that click is only ready the next morning.

None of the early numbers was a mistake. They were what one could know. **A number isn't finished when it's counted. It's finished when nothing new can be learned about it.**

And note where the differences are. Late clicks add, programs subtract, and in the total they cancel out. The total is the worst place to look for mistakes.

## Three ways to count

Now all three days, compared with the final numbers:

| | Total | Worst customer | Customers more than 5% wrong |
|---|---:|---:|---:|
| Plus one for each message | +3.3% | +112% | 10 |
| A careful stream | **+0.4%** | +110% | **110** |
| Counted again after 3 days | 0 | 0 | 0 |

The careful stream recognizes every repeated message, counts by the time of the click, and closes each hour one hour after its end. It's what you would have built after Module 14. Its total is nearly perfect, and it has *eleven times as many* wrong customers as the naive counter.

It closes the hour too early for the phones, and it can't know the programs. In the total, these two mistakes hide each other. For a hundred customers with apps, only one of them applies.

You could keep the hours open for longer. (Try it in the experiment. Something surprising happens to the total.) But no stream can know today what will be learned tomorrow. So stop trying to make it exact. Decide instead **who gets which number**.

## Two numbers, two names

| | The fast number | The final number |
|---|---|---|
| Ready | after 10 seconds | after 3 days |
| For | "is my campaign working?" | the invoice, contracts, reports |
| Counted by | a stream that remembers ten minutes | a job that counts the last 3 days again every night |
| May change | always | never |
| On the page | "about 3,500 so far" | "4,564" |

And in the table, a number never comes alone:

```text
customer  hour         rule  state        counted at      clicks
3         12-14 12:00  4     preliminary  12-14 13:01      3,527
3         12-14 12:00  4     preliminary  12-15 06:30      4,478
3         12-14 12:00  4     final        12-17 06:30      4,564
3         12-14 12:00  5     correction   02-02 11:12       -143
```

*Rule* is the version of the definition. *Final* means that nobody changes this row, ever. If it turns out to be wrong, there's a new row with a reason, and the next invoice contains it. Accountants have worked like this for 500 years. They're right.

## Counting everything again

This only works if you can count again. So keep every click in an archive: its number, the person, the two times, the customer. In compressed columns, that's 13.8 bytes.

| | Archive | Per month | Counting, one machine |
|---|---:|---:|---:|
| A month, 3 billion clicks | 42 GB | $1 | 4 min |
| **A year, 36 billion** | 498 GB | $11 | **52 min** |
| A year, 100 times as many | 50 TB | $1,146 | 87 h, or an hour on 100 machines |

*(A laptop with 16 threads, on battery, 11 to 12 million clicks per second. Reading the archive at 1 GB/s comes on top: 8 minutes for the year.)*

"36 billion" sounds like a cluster and a team. It's one machine during a lunch break, because only 14 bytes of a click matter.

**That's the most important number of this design.** If you can count everything again in an hour, you don't have to be right the first time. A mistake in the program, a new definition, a question from a lawyer: run it again, with the rule of that time. Everything except the archive can be thrown away.

There's one condition. The stream and the nightly job have to use *the same function*. If one is written in SQL and the other in Go, you have two definitions. After a year, they differ by 2%, and nobody can say why. In the lab, `rule.count` is this one place. The list of programs has a version too, or you can't repeat what you knew at the time.

## Recognizing a repeated message

Every click gets its number at the very beginning, before the first message is sent. To recognize a repeated one, you have to remember these numbers. For 100 million per day:

| | Memory | Mistakes |
|---|---:|---|
| All of them in a map | 3,026 MB | none |
| Only the last ten minutes in a map | 21 MB | blind for older ones |
| A Bloom filter, 10 bits for each | 125 MB | throws away 0.13% of the *real* clicks |

The filter looks clever, and it errs in the wrong direction. "Perhaps I've seen this" means that a new click disappears, and nobody will ever notice. So the stream remembers ten minutes, because nearly all repeats come within seconds. And the nightly job needs no memory at all: it sorts, and what's the same lies side by side.

## The architecture

```mermaid
flowchart LR
  C["Click<br/>gets its number<br/>at once"] --> L["Log,<br/>cheap class"]
  L --> S["Stream<br/>remembers<br/>10 minutes"]
  L --> A[("Archive<br/>14 bytes<br/>per click")]
  S --> F[("Fast numbers<br/>may change")]
  A --> R["Every night:<br/>the last 3 days<br/>again"]
  R --> N[("Final numbers<br/>never change")]
```

A click may be a few seconds old when it arrives, so the cheap class of the [message log](./10-message-log.md) is enough. From there, two readers go their own ways. The stream keeps its fast numbers in memory and writes them down every ten seconds. The archive gets one file per hour in object storage. The nightly job reads the last three days, counts them with the same function, and marks everything older as final.

| Rejected | Because | What would change our mind |
|---|---|---|
| Only a stream, as exact as possible | programs are known tomorrow, and a new definition would have no past | something must be decided in this moment, like stopping a campaign when its budget is used up |
| Only the nightly job | customers want to see now whether it works | nobody looks before the next day. Then this is the best design: one program |
| Stream and job, written separately | two definitions with one name | nothing |
| `n = n + 1` in the database for each click | repeats aren't recognized, nothing can be counted again, and one row gets all the clicks of a popular link | fewer than 100 clicks per second, and nobody pays by them |
| A cluster for big data | 52 minutes on one machine | 100 times as many, or questions that combine everything with everything |

**Promises.** The fast number is ten seconds old. It says "about", and the page explains why. A final number never changes. For three years, we can show how it came about.

**Five failures.**

1. *A network problem repeats millions of messages.* The final number isn't affected. The fast one is only wrong by the repeats that come after ten minutes.
2. *The archive has a gap.* Three numbers are compared for every hour: sent, arrived, archived. If they differ, nothing becomes final.
3. *The nightly job crashes halfway.* It replaces its own preliminary rows in one transaction, so it can simply start again.
4. *The list of programs is wrong* and contains a whole telephone company. If a customer's number changes by more than 10% overnight, a person looks at it before it becomes final.
5. *A device has a wrong clock,* and sends a click from tomorrow. The time of arrival is the limit. What's older than three days goes into a row of its own.

**Attackers.** Somebody lets programs click on the links of a competitor, so that they pay, or on their own, so that they earn. Here, the three days are a protection: the attacker learns too late which clicks were recognized, and can't learn from trying.

**What we watch.** For each customer, the difference between yesterday's fast number and the final one. It's usually steady, 2% for most and 25% for those with apps. If it jumps, something has changed, out there or in our program. That's the alarm that Facebook didn't have.

## Ten times, a hundred times

At **10×**, the nightly job counts three days in four minutes. Nothing changes.

At **100×**, the 300 billion clicks from [Chapter 3](./03-url-shortener.md), three days are 30 billion clicks and 45 minutes on one machine. Even that fits into a night. Only a whole year needs a hundred machines for an hour, and you rent them for that hour.

At **a hundredth**, 30 million per month, everything is one table in PostgreSQL and one query with `count(DISTINCT id)`. Even then, write down which numbers are final.

## What breaks this design?

- **Somebody builds a machine on the fast number.** A budget that stops the campaign by itself, for example. Now "about" isn't good enough any more. Such a decision needs a design of its own, with a [limit that errs on the safe side](./05-rate-limiter.md).
- **The archive knows people.** Someone wants to be deleted. After that, a new count gives another result than the invoice. That's why final numbers are *kept*, and not calculated again when somebody asks for them.
- **Customers count themselves,** and get other numbers, because their page didn't load for some visitors. A public page with the definition and examples answers half of these letters.
- **The definition has no owner.** This was the actual problem in 2016. Every number needs one sentence, one owner, and one test: five events, and the result calculated by hand, by somebody who hasn't written the code.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/recountlab     # 20 s, 2 GB of memory
```

1. The stream closes an hour only after a day (`closed` = 25). Predict two numbers for its line: the total, and the customers that are wrong. Then explain why one gets better and the other one worse.
2. The network problem lasts for all three days. (Remove the two conditions with `e.at` after `k == region`.) Which of the three ways notices it?
3. Run it with `GOMAXPROCS=1`, then with 4. How long does a year take? At which size would you stop using one machine?

## Exercises

1. **Calculation.** 500 million events per day, 14 bytes each. How large is the archive after a year, and what does it cost per month in object storage at $0.023 per GB? How long does counting the year take at 12 million per second?
2. **Decision.** Fast number, final number, or neither: (a) stopping a campaign when the budget is used up, (b) the monthly invoice, (c) the ten most popular links of today, (d) "your link gets unusually many clicks"?
3. **Debugging.** Since Tuesday, one customer's fast number is 30% above the final one. Before, it was 2%. Nobody has deployed anything. Name three explanations, and what in the archive decides between them.
4. **Design.** Write down what a click is, in at most five sentences, so that a customer, a lawyer and a programmer understand the same. Then add five events and the correct result.

## Common misconceptions

- **"Exactly once solves it."** It solves repeats. It knows nothing about programs, late phones, or a wrong definition.
- **"The total is right, so the numbers are right."** 110 customers would disagree.
- **"A stream is the modern way."** It's the fast way. Being right takes three days, with any technology.
- **"Billions of events need a cluster."** Count the bytes that matter first.

## Interview perspective

"Count the clicks on ads" is one of the most popular questions, and most answers consist of a log, a stream engine and "exactly once". Begin with another question: "Who decides what by this number, and when?" That leads to two numbers with two names. Then add the archive, and calculate how long it takes to count a year again. If the interviewer asks how you'd find a mistake in the *definition*, tell the story from 2016.

## Solution to the prediction

(a) The total changes by **0.1%**. A single customer changes by **+29%** (phones that were offline) or **−48%** (programs that were recognized later). (b) **About an hour**: 52 minutes for counting on a laptop, and 8 for reading.

## Summary

- A number is finished when nothing new can be learned about it. Before that, it's preliminary, and it should say so.
- Mistakes cancel out in the total. Look at single customers.
- Keep what matters of every event, and be able to count it all again. Then you don't have to be right the first time.
- One rule, one function, one version number, for the stream and for the job.
- Final numbers aren't changed. They're corrected, with a reason.

## Further reading

- Interactive Advertising Bureau, [*Click Measurement Guidelines*](https://www.iab.com/guidelines/click-measurement-guidelines/) (type: guideline). 28 pages that define a click: double clicks, programs, and what has to be published about the method. See how much work is in one word.
- Jay Kreps, [*Questioning the Lambda Architecture*](https://www.oreilly.com/radar/questioning-the-lambda-architecture/) (type: article). Why two programs for one number are a mistake, and how a log can be read again instead. Compare it with our archive.
- Facebook, [*An Update on Facebook Video Metrics*](https://www.facebook.com/business/news/facebook-video-metrics-update) (type: announcement). One page. As a customer, which of your questions does it answer, and which not? Write the version that you'd have wanted to read.
