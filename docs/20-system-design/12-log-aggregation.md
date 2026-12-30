---
title: "The logs of the outage arrived after the outage"
sidebar_label: "Case study: log aggregation"
description: "10 TB of log lines per day, and nobody knows which one will be needed. The same million lines in a full index, in packed pieces and in columns, with five questions to each. How many searches per day make an index worth its price, and four ways to survive an outage that writes ten times as much."
---

# The logs of the outage arrived after the outage

*This story is constructed. The numbers come from the lab of this chapter.*

At 14:03, payments fail. Five services that call each other try again and again, and each attempt writes a page of errors. The log system was built for twice the usual amount. Now it gets ten times as much. For such moments, it has a queue, so that nothing is lost.

At half past two, an engineer searches for errors. The newest line in the results is from 14:08. Everything that they've tried since then isn't there yet, so they try things blindly. At 14:50, somebody remembers that certificates can expire. The outage is over.

The line that said so had been written at 14:15, by a service that was perfectly healthy: `certificate of payments-db is no longer valid`. It arrived at 15:03. The last lines came at five past nine in the evening. Nothing was lost.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). 1,000 services write 10 TB of lines per day. 500 engineers search about 10,000 times a day, and lines are kept for 30 days. [Module 15](../15-observability/02-structured-logging.md) has shown what a good line looks like, and that there are three kinds of stores for it. Design the way from the process to the store, the form in which the lines are kept, how a search works, and what happens when ten times as much arrives.

Predict as well: (a) You can put every word into an index, or read through the lines when somebody asks. How many searches per day for a single request, in the lines of 30 days, make the index the cheaper choice: 50, 500 or 5,000? (b) Ten times the usual amount arrives for 47 minutes. The system can take in twice the usual amount and must lose nothing. When is the queue empty again?
:::

## The hard part

*Nobody ever reads 99.9% of it, nobody knows which part will be needed, and most of it comes at the worst moment.*

Every other store in this module is asked much more often than it's written to. Here it's the opposite. That changes nearly every answer.

## The same million lines, three times

`needlelab` writes one million lines into three small stores:

- **Every word in an index.** For each word and each field, a list of the lines that contain it. The lines are packed in small blocks.
- **Packed pieces.** Only the service is a label. The lines of a service are collected until there's 1 MB, and then compressed.
- **Columns.** 50,000 lines at a time, but each field for itself: first all times, then all levels, and so on. For each group, a [Bloom filter](../07-storage-engines/06-lsm-trees.md) says whether a request number is "certainly not" or "perhaps" in it.

| | Size | Work to write 1 GB |
|---|---:|---:|
| The raw lines | 259 MB | |
| Every word in an index | 136 MB | 17.0 s |
| Packed pieces | 44 MB | 5.5 s |
| **Columns** | **32 MB** | **1.8 s** |

*(One core of a laptop on battery, with a warm processor.)*

My index is a polite one. With real tools and real logs, [the authors of CLP](https://www.usenix.org/conference/osdi21/presentation/rodrigues) measured that Elasticsearch needs 57% of the raw size and takes in 38 MB per second on eight cores. That's 210 seconds of work for one gigabyte.

Columns are small because similar things lie together. One million levels need 0.1 MB. And then there's one field that takes half of the whole store: the 16 random bytes of the request number, 16 of 32 MB. Randomness can't be compressed. **The most expensive field of a line is usually the one that no human ever reads.**

Now the questions. How much is read, and how long does one core need?

| | Index of every word | Packed pieces | Columns |
|---|---:|---:|---:|
| One request by its number, anywhere | 3 KB, 0.0 ms | 44.5 MB, **267 ms** | 2.8 MB, 2.0 ms |
| Errors of one service, 10 minutes | 0.1 MB, 0.7 ms | 0.4 MB, 1.7 ms | 1.5 MB, 2.2 ms |
| "connection refused", 1 hour | 1.5 MB, 7.1 ms | 14.7 MB, 71 ms | 1.5 MB, 13 ms |
| How many of each status, 1 hour | 0.3 MB, 6.0 ms | 14.7 MB, 109 ms | 0.03 MB, 5.7 ms |
| The slowest 1% of each route, 4 hours | 52 MB, **425 ms** | 44.5 MB, 315 ms | 2.5 MB, **48 ms** |

The index wins where it knows the word. The pieces win nowhere. (They're the simplest to operate, though, and that's worth something.) The columns are never bad, and they're far ahead as soon as you *calculate* instead of searching. A log line isn't a text. It's a row in a table with ten columns, and one of them happens to be text.

## When does an index pay?

Take the measured numbers to 10 TB per day and 30 days:

| | Stored | Per month | One request in 30 days | A text, one hour |
|---|---:|---:|---:|---:|
| Index, on SSDs, two copies | 158 TB | **$25,359** | nearly free | nearly free |
| Pieces, in object storage | 52 TB | $1,151 | 516,000 core-seconds, $5.19 | 947, $0.0095 |
| Columns, in object storage | 37 TB | **$815** | 16,000 core-seconds, **$0.16** | 94, $0.0009 |

**[Approximation]** AWS list prices from December 2026, and 100 MB per second and core from object storage.

An index is a bet that somebody will ask. You pay when you write, for every word, and you win a little with each search. Here the difference is $24,500 per month. For that, you can look for a single request in all 30 days 152,000 times, 5,000 times *every day*. If you know the hour, it's 900,000 times a day.

For a product catalog, the bet is won a million times a day, and [Chapter 15](./15-search.md) makes it. For logs, it's lost.

"But then every search is slow." No: 94 seconds of work are *one* second for 100 cores. They don't belong to anybody. They work for this search, and then for the next. That's the idea behind most newer systems: [cheap storage, and many hands for a moment](https://www.datadoghq.com/blog/engineering/introducing-husky/).

## Ten times as much

An outage from 14:03 to 14:50. Five services out of 1,000 write 90 times as much as usual. Twice the usual amount can be taken in. At 14:30, you search in everything since 14:03. What do you find?

| | Lines of healthy services | Lines of the broken ones | Newest line | Complete at | Lost |
|---|---:|---:|---:|---:|---:|
| One queue, in order | **20%** | 20% | 14:08 | **21:05** | 0 |
| Newest first | 20% | 20% | 14:30 | 21:05 | 0 |
| A share for each service, the rest sampled | **100%** | 12% | 14:30 | 14:50 | 80% |
| The same place in the code: count, don't send | 100% | 100% | 14:30 | 14:50 | 0 |

**The queue** keeps its promise. Nothing is lost, and nothing is there when you need it.

**Newest first** looks better, and is a trap. You see the present, but four of five lines are missing, and no search tells you so.

**A share for each service** protects the innocent. Five loud services can't push away the other 995, and one of those had written the line that mattered. The loud ones are sampled: one line in eight, with a note that says "stands for 8".

**Counting** is the best one, because it works before anything travels. In an outage, the same few places in the code write nearly everything (95% of the additional lines in the lab **[our assumption]**). So the first ones are sent, and after that only: "this one again, 4,312 times in ten seconds". Then 1.4 times the usual amount arrives instead of ten. It needs one thing from the programmers: the text is constant, and what changes [is in fields](../15-observability/02-structured-logging.md).

Use both. Counting makes the bad day small. The shares are for the day when counting isn't enough.

And here the cheap form helps a second time. Ten times the amount needs 2 cores for the columns and 20 for the index, or a few hundred with a real one. So for columns, you simply *plan* for ten times. **What's cheap to write also survives the worst day.**

## The architecture

```mermaid
flowchart LR
  H["Every host<br/>file, then agent:<br/>counts, cleans"] --> L["Log, cheap class<br/>a share for<br/>each service"]
  L --> W["Writers<br/>new columns<br/>every 10 s"]
  W --> O[("Object storage<br/>30 days")]
  O --> S["Searchers<br/>100 cores for<br/>one second"]
```

The process writes to a file on its own machine and never waits for anybody. An agent reads the file, counts repeats, removes what looks like a password, and sends the rest to the cheap class of the [message log](./10-message-log.md). Writers have no state besides their position in the log, so more of them can start within a minute. A small table knows for each file which times and services are in it. A search asks this table first, then the filters, and only then reads columns.

| Rejected | Because | What would change our mind |
|---|---|---|
| Every word in an index | 30 times as expensive, and the first to give up on a bad day | 5,000 searches per day for single requests, or only the errors of one day |
| Packed pieces with labels | a request number without a service means reading everything | a small team, plain text without fields |
| PostgreSQL | 450,000 rows per second | a few hundred. Then it's pleasant, and you know it already |
| A provider at $0.50 per GB | $150,000 per month | less than 200 GB per day. That's $3,000, and nobody has to get up at night |

**Promises.** A line can be found after 30 seconds, on a bad day too, as long as its service stays within its share. If lines were left out, the answer says how many. And logs *may* lose something. What must never be lost, like a payment or a new permission, isn't a log line. It's [a row in a database](../15-observability/02-structured-logging.md).

**Five failures.**

1. *The writers fall behind.* Start more. They only need to know where they were.
2. *Object storage is away.* The log keeps everything for a day. A search shows the older files and says what's missing.
3. *The way to the center is broken.* Each agent keeps 2 GB on its disk. Then it throws away debug and info first, and counts what it threw away.
4. *Somebody searches 30 days without a service.* The page shows the price before it starts. Each person has a limit per hour.
5. *The log system itself is down, in the middle of an outage.* The last hour is still on the machines. Everybody on call has practised reading it there.

**Attackers.** Lines contain tokens, addresses and whole requests, so the agent cleans them, and reading is allowed per service. Every search is recorded: who looked for which customer? And somebody who wants to hide writes a lot. The share for each service helps here as well.

**What we watch.** One number above all: *how old is the newest line that can be found*, for each service. In the story, it would have said "22 minutes" at half past two, and nobody would have trusted the results. Then: lines left out, and dollars per team.

## Ten times, a hundred times

At **10×**, 100 TB per day, storage costs $8,000 per month, and one hour is ten seconds of work for 100 cores. That's still fine. The number of small files isn't. Writers that produce one every ten seconds make millions per month, so a second program merges them into large ones at night.

At **100×**, 1 PB per day, you're where eBay was [in 2018](https://www.usenix.org/conference/osdi21/presentation/rodrigues). Now the time is divided: errors for 30 days, everything else for three. And the budgets of each team become more important than any format.

At **a hundredth**, 100 GB per day, one machine with a column store does all of it. Or a provider, for $1,500 per month.

## What breaks this design?

- **The share is smallest for the one you want to see.** The broken service only gets 12% through. So inside a share, there's an order: first of each kind, then errors, then the rest.
- **"Perhaps" only works for whole values.** Somebody searches for the second half of a request number, and no filter helps. Then everything is read.
- **Clocks.** A machine whose clock is wrong by a day puts its lines where nobody looks. The agent adds the time of arrival as a second field.
- **People stop trusting it.** After one incomplete answer that didn't say so, engineers go back to `kubectl logs`. The note "1 of 8 shown" is the most important feature of the page.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/needlelab     # 22 s, 1.4 GB of memory
```

1. Make the request number half as random: delete the line that fills `e.trace[8:]`. Predict for each of the three stores how many percent smaller it gets.
2. Only half of the additional lines come from the same places (`same` = 0.5). What arrives now if the agents count? Which second measure do you need?
3. For the second store, make the pod a label too, so that each pod has its own piece. (Give `open` and `from` 800 places instead of 20.) Predict the size, and the search for "connection refused". Then find out why more labels make it *slower*.

## Exercises

1. **Calculation.** A service writes 40 lines of 250 bytes per request, at 2,000 requests per second. How much is that per day? What does it cost per month in columns, and at a provider for $0.50 per GB?
2. **Decision.** Index, columns, or not a log at all: (a) all lines of one customer over 30 days, five times a day, (b) how often did each kind of error occur per hour, over a year, (c) who gave this person access to the invoices, (d) a word in 200,000 support letters?
3. **Debugging.** You search for a request number from a customer's screenshot, and find nothing. Name five reasons, in the order in which you check them.
4. **Design.** Draw the search page. What does a person have to fill in before the button works? What does the page say above the results on a bad day?

## Common misconceptions

- **"Nothing may be lost."** Then everything is late. For logs, "there now, and one in eight" is better.
- **"Without an index, it's slow."** 94 seconds of work are one second for 100 cores.
- **"Logs are text."** They're a table. Treat them like one, and they shrink to an eighth.
- **"It's the volume that kills us."** It's the volume on one day of the year.

## Interview perspective

"Design a log system" is usually answered with a queue and Elasticsearch. Ask first how often somebody searches, and say what that means: thousands of times more is written than read, so the work belongs to the search and not to the writing. Then bring up the bad day before the interviewer does. "At half past two, how old is the newest line I can find?" shows that you've been on call.

## Solution to the prediction

(a) **About 5,000 searches per day**, each one through all 30 days. With a time range of an hour, it would be 900,000. (b) **More than six hours after the outage**, at 21:05. During the 47 minutes, eight times the usual amount is left over every minute, and afterwards only one is worked off.

## Summary

- An index is a bet on being asked. Logs are hardly ever asked, so read when it's needed, with many cores for a moment.
- A line is a row. Columns were smaller, cheaper to write, and good at every question.
- A queue in front of a log system moves the outage into the evening.
- Count repeats at the source, and give each service its share.
- Watch how old the newest findable line is, and say it when lines are missing.

## Further reading

- Kirk Rodrigues, Yu Luo and Ding Yuan, [*CLP: Efficient and Scalable Search on Compressed Text Logs*](https://www.usenix.org/conference/osdi21/presentation/rodrigues), OSDI 2021 (type: paper). It separates the constant text from the variables, and searches without unpacking. Section 7 has the numbers for real tools.
- Datadog, [*Introducing Husky*](https://www.datadoghq.com/blog/engineering/introducing-husky/) (type: article). Why a provider threw away shards and replicas, and kept only a small database and object storage.
- Grafana Loki, [*Label best practices*](https://grafana.com/docs/loki/latest/get-started/labels/bp-labels/) (type: documentation). The second store in production. Compare its warnings with your third experiment.
