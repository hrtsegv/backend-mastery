---
title: "Two teams decided the opposite, and both were right"
sidebar_label: "The decision catalog"
description: "Ten classic decisions, each with the number at which the answer changes, and the calculation behind it. If every guess is wrong by a factor of two, 21 of 26 decisions of this module stay the same. The others hardly matter. What to do near the number, how to write it down, and eight sentences that came back in nearly every design."
---

# Two teams decided the opposite, and both were right

*This story is constructed. The numbers come from the chapters before.*

The logging team has no search index. If somebody looks for a request, a program reads through the files. The team for documents runs an expensive search cluster. A new architect sees both on one page and writes: "One company, one standard for search."

Two meetings follow, with eight people. There are links to the blogs of large companies, and there's experience from former jobs. In the second meeting, somebody asks how often they search at all. The logging team: 100 times per day. The other one: 500 times per second.

At about 5,000 searches per day, both ways cost the same. One team is 50 times below, the other one 8,500 times above. Both had decided correctly, and it wasn't even close. But nobody had written the number down. So it looked like a question of taste.

:::note[Attempt first]
Take 20 minutes. Write down *the number at which you'd change your mind* for each of these ten, with its unit: a function or a server, a database per request or your own, a cache or not, polling or an open connection, collecting or a copy for each reader, reading through logs or an index, a table or a queue, one machine or a cluster, buying or running it yourself, one region or two.

Predict as well: (a) In this module, these ten decisions came up 26 times. All our guesses about prices and times may be wrong by a factor of two. In how many of the 26 cases is the answer clear all the same? (b) The short links have 12,000 reads per second, and a cache is worth it from 9,000 on. How much money does the wrong decision cost per month: $80, $800 or $8,000?
:::

## A decision has a number

"Kafka or PostgreSQL?" can't be answered. "How many jobs per second until the table is too slow?" can. So we write every decision in this form:

> **A** until ***N***. Then **B**, because … is used up.

There's a reason to begin with the simple way. It's nearly always right for small numbers, you understand it, and you can leave it later. The complicated way needs a reason, and *N* is that reason.

## The catalog

`fliplab` calculates ten of them. The third column shows how far the number moves if every guess in the calculation is wrong by up to a factor of two:

| The simple way is right | until about | nine of ten times between | then |
|---|---:|---:|---|
| A function per request | 65 requests/s | 32 and 110 | two servers |
| A database paid per request | 510 requests/s | 220 and 1,100 | your own |
| Only the database | 9,000 reads/s | 2,900 and 28,000 | a cache in front |
| Ask again and again | 78 times/hour | 33 and 190 | an open connection |
| Collect when somebody reads | 0.4 looks per message | 0.2 and 1.1 | a copy for each reader |
| Read through the logs | 5,100 searches/day | 2,000 and 13,000 | an index |
| Jobs in a table | 6,400 jobs/s | 3,400 and 12,000 | a queue or a log |
| One machine counts | 43 billion events/h | 23 and 81 billion | a cluster |
| Buy it (logs) | 270 GB/day | 100 and 700 | run it yourself |
| One region | $36,000 per hour without it | 16,000 and 84,000 | a second one |

**Where they come from** (list prices of AWS, December 2026, and measurements on my laptop):

- **Function:** a request of 50 ms with 512 MB costs $0.62 per million. Two small servers cost $106 per month, busy or not.
- **Database per request:** two rows read and a tenth of a row written, against a small PostgreSQL with a standby for $252 ([Chapter 2](./02-building-blocks.md)).
- **Cache:** a read costs the database 90 µs. Two cache machines cost as much as the processors for 9,000 reads per second.
- **Open connection:** 20 KB of memory and a sign of life per minute, against 100 µs for each question ([Chapter 6](./06-feature-flags.md)).
- **Copy for each reader:** writing a row costs 38 µs, and looking into a source 90. In a channel with 5,000 messages per day, you look 0.001 times per message. In a family group, it's more than once ([Chapter 18](./18-chat.md)).
- **Index:** $24,500 more per month, against $0.16 for each search through everything ([Chapter 12](./12-log-aggregation.md)).
- **Table:** 38,400 commits per second, three for each job, half busy.
- **One machine:** 12 million events per second, and you want to count again within an hour ([Chapter 13](./13-event-processing.md)).
- **Buy:** $0.50 per GB, against a quarter of an engineer.
- **Region:** $9,000 more per month for machines and people, against three hours of outage per year ([Module 17](../17-reliability/09-losing-a-region.md)).

Your prices are different, and so are your people. Take the form, and not the numbers.

## Most decisions are easy

These ten came up 26 times in this module. How far away from the number were we?

| System | Decision | Distance |
|---|---|---:|
| One log line in 30 days | read through | 51× |
| Search in documents | an index | 8,500× |
| Nightly jobs | a table | 21,000× |
| Clicks of a month | one machine | 14× |
| Payments | a second region | 3.3× |
| **Short links** | **a cache** | **1.3×** |
| **Page of a parcel** | **ask again** | **1.3×** |

**In 21 of 26 cases, the answer is clear,** even if every guess is wrong by a factor of two. If they're wrong by a factor of ten, it's still 14. This has two consequences.

*Far away, a rough calculation is enough.* If you're 50 times below, you need no benchmark, no comparison of products and no meeting. You need three lines.

*Close to it, the decision hardly matters.* Take the short links, with 12,000 reads per second. A cache costs $256 per month, and it saves $339 of processors. The difference is $83, about $1,000 per year. Eight people in a meeting for two hours cost more than that.

And yet the long discussions happen exactly there. That's no accident: both sides have good arguments, because both are nearly right. If a discussion doesn't end, ask for the number. Often, it's a sign that you may stop.

## Near the number: which way leads back?

Amazon's founder [divided decisions](https://s2.q4cdn.com/299287126/files/doc_financials/annual/2015-Letter-to-Shareholders.PDF) into two kinds: doors that open in both directions, and doors through which you can't return. Most are of the first kind, he wrote, and large companies treat them like the second one.

| There's a way back | There's hardly one |
|---|---|
| a cache, an index, compression | the key by which data is divided |
| a function or a server | IDs and addresses that others have stored |
| one queue or another, if your code hides it | an interface that customers use |
| one machine, then a cluster | everything that you *didn't* store |
| a tool that you've bought, with an export | money that has left, and mails that have been sent |

So near the number, **take the side with the cheaper way back.** The left column doesn't deserve a meeting. The right one deserves two.

Sometimes, you can buy a way back, and it's cheap at the beginning. Keep the raw events, and you can still change what you count. Put an ID of your own in front of the provider's. Write a version into the first message that you ever store.

## Write it down, and let it call you

A decision is only right as long as its number is. So the number belongs into the record of the decision, and the record belongs into the monitoring:

```text
Decision 7: we read through the log files, without an index    2026-12-27
  Because      100 searches per day. An index is worth it from 5,100 on
               (between 2,000 and 13,000, if our guesses are wrong)
  Look again   at 2,000 searches per day, or if one takes over 60 s
  Measured by  logsearch_total, alert "decision 7"
  Way back     two weeks: build the index from the archive
  Rejected     search cluster: $24,500 more per month
```

"Look again at" is the line that's missing in most records. In two years, the people who decided this may be gone. The alert will still be there. It doesn't say that something is broken. It says: *the reason for decision 7 isn't true any more.*

When should it call? Before the number, because moving takes time. If you double every six months, and the move takes three, then begin at 70% of *N*.

## Eight sentences that came back

The ten numbers are one half of this module. The other half are ideas that solved a problem again and again, in systems that have nothing else in common:

| The sentence | Where it was the answer |
|---|---|
| Show from a copy, decide at the original | parcels (1), hotel rooms (19) |
| A message is a hint. The list is the truth | chat (18), payments (20), addresses (7) |
| If the center is gone, go on with what you know | flags (6), addresses (7), gateway (21) |
| Write down what should be there, and look for what's missing | jobs (17), payments (20), clicks (13) |
| The first step must be large enough to show a mistake | campaigns (16), gateway (21) |
| Don't decide before you have to | room numbers (19), what a click is worth (13) |
| Many small things are expensive. Pack them | files (14), logs (12), samples (11) |
| The strongest limit doesn't trust your program | payouts (20), messages per person (16) |

In an interview, or in front of an empty page, go through this list. One of the eight nearly always fits, and it's usually more useful than the name of a product.

## What breaks this design?

The design is a list of numbers. This makes them wrong:

- **An average instead of a peak.** 9,000 reads per second on the busiest evening, not over the year. Write next to each number which one it is.
- **The bad day isn't in it.** If the cache is gone, all reads go to the database. If it has to survive that, you can't make it smaller, and then the cache saves nothing ([Chapter 9](./09-distributed-cache.md)). It's only faster.
- **People.** A team that has run Kafka for five years has another number than yours. In "buy" and "region", people are the largest item.
- **Old prices.** Calculate once a year again. It takes a second if the calculation is a program and not a slide.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/fliplab     # 1 s
```

1. Add your own system to three of the ten decisions (`systems`). How far away is it? Which decision of yours was a discussion, and shouldn't have been one?
2. The guesses are now wrong by up to a factor of ten: replace `math.Pow(2, …)` with `math.Pow(10, …)`. Predict how many of the 26 cases stay clear.
3. Your database costs three times as much per processor (`dbCPU`). Predict how many systems change their side. Which one is clear now that wasn't before, and which one is the other way round?

## Exercises

1. **Calculation.** Compressing an answer of 5 KB takes 20 µs of CPU time and leaves 1.2 KB. A second of CPU time costs $0.00002. From which price per GB of traffic on is it worth it? Compare that with the internet ($0.09), another zone ($0.02) and the same zone ($0).
2. **Decision.** Which of these doors opens in both directions: (a) numbers that count up as customer IDs, (b) PostgreSQL 18 instead of 17, (c) prices in the public interface as a decimal fraction, (d) one table for all customers, (e) logs only for seven days? What would a cheap way back look like?
3. **Debugging.** A record from 2024 says: "We take Kafka, because it scales and is the industry standard." Today, there are 40 events per second, and two people look after it. What's missing in the record? Write it again. Would you go back now, and which number decides that?
4. **Design.** Take three decisions from a project that you've built in this book. Write for each the record with the number, the metric, and the alert. Which of your three numbers can't you measure today?

## Common misconceptions

- **"Best practice."** That's somebody else's decision, without their number.
- **"We need an exact calculation."** A factor of two is good enough for 21 of 26 decisions.
- **"We should be ready for growth."** Be ready to *move*. That's cheaper, and you know when.
- **"The better technology wins."** Both are good. One of them is on your side of the number.

## Interview perspective

"Why not Kafka?" is a test, and the wrong answer is an opinion. Say: "We have 1,000 jobs per second. A table is good for about 6,000, if every job commits three times. Above that, I'd take a log." Now you've shown a calculation, a limit, and that you're not in love with your design. The interviewer will change the number: "And with 50,000?" That was the real question. You've answered it already.

## Solution to the prediction

(a) **21 of 26.** The five others are less than a factor of two away from their number. (b) **$83 per month.** So close to the number, there's no wrong decision.

## Summary

- A decision has the form "A until N, then B, because … is used up".
- Most systems are far away from N. Then three lines are enough. Near N, it hardly matters.
- Near the number, take the side with the cheaper way back. Spend your time on doors without one.
- Write N into the record and into the monitoring, and let it call you before you get there.
- The eight sentences are worth more than the names of products.

## Further reading

- Amazon, [*2015 Letter to Shareholders*](https://s2.q4cdn.com/299287126/files/doc_financials/annual/2015-Letter-to-Shareholders.PDF) (type: letter). The section "Invention Machine": one page about doors that open in both directions.
- McKinley, [*Choose Boring Technology*](https://mcfunley.com/choose-boring-technology), 2015 (type: essay). Why every new technology costs something that isn't on the bill.
- Nygard, [*Documenting Architecture Decisions*](https://cognitect.com/blog/2011/11/15/documenting-architecture-decisions), 2011 (type: blog post). The short form of a decision record that most teams use today. Add the line "look again at".
