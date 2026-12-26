---
title: "Four teams had four problems, and they drew the same picture"
sidebar_label: The design method
description: "A design is a list of decisions, and each one needs a reason that could turn out to be wrong. Twelve steps for 45 minutes, a calculation of which questions are worth asking first, a one-page design sheet, and a worked example: tracking for four million parcels a day with one database and no Kafka."
---

# Four teams had four problems, and they drew the same picture

*This story is constructed. The numbers are calculated below.*

Once a year, a company lets its teams present their new designs. This year there are four: tracking for parcels, a tool in which 300 employees ask for their holidays, a store for the temperatures of 40,000 refrigerated trucks, and a live ticker for football.

All four drawings show a load balancer, services, Redis, Kafka, and a database with shards. At the end, somebody from the support team asks: "What would have to be different, so that you could take one of these boxes away?" It's a friendly question. Nobody can answer it.

The boxes may even be right. But nobody has *decided* them. They came from the last conference talk, and not from the problem.

:::tip[Predict first]
You're asked to design the tracking for parcels. Each parcel is scanned about twelve times on its way, and people look at a web page to see where it is. You may ask the client only **five questions**. Write them down in order. Then go through your list: for each possible answer, what would you build differently?
:::

## A design is a list of decisions

A drawing shows what you've decided. It doesn't show why, or what you've decided against. So every box needs a sentence of this form:

> We use *X* because of *this number* or *this promise*. If it were *that* instead, we'd use *Y*.

If you can't finish the second half, you haven't decided anything. You've repeated a habit.

This module practices that on nineteen systems. The method is always the same. It has twelve steps, and the last column divides a conversation of 45 minutes among them, with two minutes to spare:

| | Step | The question | Min. |
|---:|---|---|---:|
| 1 | Requirements | For whom? What must it do, and what not? | 5 |
| 2 | Scale | How many, how large, how fast does it grow? | 4 |
| 3 | Constraints | What's fixed: money, people, laws, old systems? | 2 |
| 4 | Bottleneck | What's the *one* hard thing here? | 3 |
| 5 | Architecture | What's the simplest thing that could do it? | 8 |
| 6 | Alternatives | What else, and why not? | 4 |
| 7 | Failure modes | What breaks, and who notices? | 5 |
| 8 | Consistency | Which answer may be old, and how old? | 3 |
| 9 | Scalability | What's full first at ten times the load? | 3 |
| 10 | Observability | How do you see that it works? | 2 |
| 11 | Operations | Who runs it, and what does it cost? | 2 |
| 12 | Justification | Why this one, in three sentences? | 2 |

Step 4 is the one that people skip, and it's the one that decides the rest. A URL shortener, a chat and a payment system can all have 5,000 requests per second. What's *hard* about them has nothing in common. If you can say the hard part in one sentence, you know where the time has to go. If you can't, you'll spend it on the load balancer.

## Which questions are worth a minute?

"First clarify the requirements", everybody says. But there are dozens of possible questions, and you have time for about six. Which ones?

This can be calculated, if you're willing to guess. `asklab` has twelve open questions about the parcels, each with two to four possible answers and a probability for each answer. That makes 93,312 different worlds. A design consists of eight decisions, such as where the scans are stored, or whether there's a log in front of the database. For each decision, a table says how many weeks it costs if you've built the wrong thing. If you know nothing, you take whatever costs the least on average.

Without a single question, you can expect 10.3 weeks of rework, and all eight decisions are right in 1% of the worlds. Now you may ask *one* question:

| Question | How often another answer means another design | Weeks saved |
|---|---:|---:|
| Do we inform people when something happens? | 100% | **2.2** |
| What if it's down for an hour? | 93% | **1.5** |
| How many parcels per day? | 46% | **1.2** |
| Where are the users? | 100% | 0.7 |
| How old may the status be? | 46% | 0.6 |
| Are there photos? | 100% | 0.5 |
| How long is it kept? | 32% | 0.2 |
| How many scans per parcel? | 15% | 0.1 |
| Do the scans arrive in order? | 50% | 0.0 |
| May a scan get lost? | 40% | 0.0 |
| How high is the peak? | 7% | 0.0 |
| How often do people look? | 4% | 0.0 |

There are three kinds of questions in this table.

**Some decide.** "Do we inform people?" doesn't sound like architecture. But it's the difference between a page that shows something and a system that *acts*, with an outbox, a provider, bounced addresses, and mails at the wrong time. "What if it's down for an hour?" separates an annoying evening from drivers who can't unload.

**Some don't matter within the plausible range.** Whether people look twice per parcel or thirty times, the database isn't impressed. So don't ask. Say "I'll assume eight", write it down, and go on.

**Some can be made irrelevant.** The order of the scans changes the design in half of the cases, and asking still saves nothing. Why? Because there's an option that's right in both worlds and costs hardly more: store every scan, and *calculate* the status from all of them. If a question has such an answer, take it, and ask something else.

Then the lab asks one question after the other. On the left, somebody begins with the numbers, as many guides recommend. On the right, each question is the one that helps most after the previous ones:

| Asked | Numbers first | Weeks left | Most useful next | Weeks left | All right |
|---:|---|---:|---|---:|---:|
| 1 | parcels per day | 9.1 | do we inform? | 8.1 | 1% |
| 2 | looks | 9.1 | down for an hour? | 6.8 | 1% |
| 3 | scans per parcel | 8.8 | where are the users? | 3.8 | 7% |
| 4 | peak | 8.4 | parcels per day | 2.6 | 25% |
| 5 | how long kept | **8.1** | how old? | **2.0** | 30% |

Five questions about numbers save 2.2 weeks. One question about the purpose saves the same. Notice the third row, too: alone, "where are the users?" is worth 0.7 weeks. After "what if it's down for an hour?", it's worth 3.0, because only the two together tell you whether you need a second region.

The probabilities and the weeks are our guesses, so don't trust the decimals. The lab repeats everything 300 times, with every guess multiplied by something between 0.5 and 2. The question about informing people is among the best three in 92% of the runs, and the hour of downtime in 85%. The peak gets there in 1%. **[Approximation]**

So the rule isn't "ask about requirements" or "ask about numbers". It's this: **before you ask, say what you'd do with each answer. If it's the same, don't ask.**

## The design sheet

Every case study in this module ends in one page. This is the empty one. Copy it into your `notes/`:

```text
 1  What is it for, for whom? What is it NOT?
 2  Numbers: per second, peak, size, growth. Which guess decides most?
 3  Fixed: money, people, laws, existing systems
 4  The hard part, in one sentence
 5  Drawing, tables, API
 6  Promises: available how often, how old, what is never lost?
 7  Rejected: what, why, and what would change our mind?
 8  Five failures: what happens, and who notices?
 9  At 10 x: what is full first? At 100 x?
10  Who attacks it, and what stops them? (five lines)
11  What do we watch, who is woken up, what does it cost a month?
```

:::note[Attempt first]
Stop here, and fill it in for the parcels: 4 million per day in one country, twelve scans each, 90 days of history. Take 45 minutes. The worked version below is only useful if you can compare it with your own.
:::

## Worked example: where's my parcel?

**What it's for.** Drivers and depots scan parcels. People see on a page where their parcel is, and get a mail on the morning of the delivery. Shops ask for the status by API. It is *not* route planning, invoicing, or a live map of the van. An hour of downtime is annoying, but the parcels keep moving, because the scanners keep their scans until somebody confirms them.

**Numbers.** 250 bytes per scan, eight looks per parcel, and a peak of six times the average, because everything happens in a few hours:

| | Per day | Average | Peak |
|---|---:|---:|---:|
| Scans | 48 million | 555/s | 3,300/s |
| Looks | 32 million | 370/s | 2,200/s |
| New data | 12 GB | | |
| After 90 days | 1.1 TB | | |

On our laptop, one PostgreSQL made [34,000 small commits per second](../08-databases/10-connection-pooling.md) and answered 238,000 lookups by key. So the peak needs a tenth of one server. The guess that decides most is the [number of parcels](../01-engineering-foundations/03-estimation.md), and it would have to be wrong by a factor of ten to change the design.

**The hard part.** *Scans arrive late, twice, and in the wrong order, because scanners work in basements without a network. And nobody should ever see a parcel move back from "delivered" into the van.*

That sentence decides more than the table does. The status can't be a field that the last message overwrites. It has to be calculated from all scans, sorted by the time at which each was *made*. A scan has an ID that the scanner chooses, so the same scan counts once, however often it arrives ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)).

**The architecture.**

```mermaid
flowchart LR
  S["Scanners<br/>keep each scan<br/>until it's confirmed"] -->|batches| A[API servers]
  W[Web page, shops] --> A
  A --> P[("PostgreSQL<br/>scans by day, outbox")]
  P --> R[(Standby)]
  P --> M[Mail worker] --> E[Mail provider]
  S -->|photos| O[(Object storage)]
```

One database with a standby, a few API servers, one worker, object storage. Five of the usual things are missing, and each has its sentence:

| Not here | Because | What would change our mind |
|---|---|---|
| Kafka in front | the scanner already *is* a buffer that waits for a confirmation | three teams need every scan; or more than 30,000 per second |
| Redis for the status | 2,200 lookups/s are 1 or 2% of what the database can do | 50,000 lookups/s, or readers on another continent |
| Shards | 1.1 TB, one partition per day, and old days move to object storage | ten times the parcels *and* a year that must stay fast |
| WebSockets | the status changes twelve times in two days | a live map of the van |
| A second region | one country, and an hour is bearable | the scanners can't store anything |

**Promises, one per operation** ([Module 12](../12-replication-and-consistency/11-choosing.md)). A confirmed scan is never lost: it's on two machines before the scanner gets its answer. The page may be 60 seconds old. 99.9% of the page views take less than 500 ms. A mail is sent at least once, and never after 8 p.m.

**Five failures.**

1. *The primary dies.* The standby takes over. Scanners repeat what hasn't been confirmed. Nobody loses a scan.
2. *The mail provider is away for two hours.* The outbox grows, and no scan fails. But "your parcel arrives this morning" is wrong at 9 p.m., so each mail has a time after which it's thrown away.
3. *A scanner's clock is a year ahead.* Its scan wins every sort from now on. So the server refuses scans from the future, and stores its own time next to the scanner's.
4. *A depot was offline for a day.* It sends 50,000 scans at once. They come in batches, and each depot has a limit.
5. *The calculation of the status has a bug.* Repair it and calculate again. That's the quiet advantage of storing what happened instead of what follows from it.

**Attackers.** Parcel numbers that count up can be counted by anybody, so the page asks for the postcode and limits wrong attempts. Photos show front doors: their links expire. A stolen scanner has its own key, which can be blocked. Employees who look up a celebrity leave a trace. And mails that look like ours will be sent by others, so ours never ask for money.

**The bill**, with the [list prices](https://aws.amazon.com/pricing/) of AWS in us-east-1 in December 2026:

| | Per month |
|---|---:|
| PostgreSQL, 8 CPUs, 64 GB, with standby | $1,400 |
| 1.5 TB of database storage, twice | $350 |
| Three API servers and the balancer | $330 |
| Photos: 9 TB, 30 million uploads | $360 |
| Traffic: 20 KB per look, 19 TB | **$1,680** |
| **Together** | **about $4,100** |

That's 0.003 cents per parcel. And the largest line is neither the database nor the servers. It's 20 KB per page view. Whoever wants to save money here makes the page smaller. You don't see that in the drawing.

## Ten times, a hundred times

> "Right design at X may be very wrong at 10X or 100X … design for ~10X growth, but plan to rewrite before ~100X."

That's from a [talk by Jeff Dean](https://research.google.com/people/jeff/WSDM09-keynote.pdf) about ten years of Google's search. It means two things. Your design should survive ten times the load. And it shouldn't already contain what a hundred times would need.

**At ten times**, there are 33,000 scans per second at the peak. With one commit per scan, that's the limit of our one database. But scanners send batches. With 100 rows per commit, the same PostgreSQL took [120,000 rows per second](./02-building-blocks.md). So it isn't the rate that hurts first. It's 11 TB in 90 days, and the hours that a restore of 11 TB takes. Keep 14 days in the database, and the rest in object storage. It's *still* one database.

**At a hundred times**, there are 400 million parcels per day. In 2021, thirteen large markets, including China and the USA, shipped [436 million per day](https://www.pitneybowes.com/us/blog/parcel-shipping-index-2021.html) together. If you aren't planning to be all of them, don't prepare for it. Some orders of magnitude never come, and it's part of the method to say so.

## What breaks this design?

This time, the question is for the method itself.

- **The answers are wrong.** The client says "a few thousand" and means the pilot. Write down who said it, and what would happen if it were ten times as much.
- **The hard part is the wrong one.** Then everything after step 4 is careful work on the wrong problem. Read the sentence to somebody else *before* you draw.
- **The first drawing is too beautiful.** Whoever has only one idea defends it. The column "rejected" needs at least one entry that you've seriously considered.
- **The sheet becomes a form.** Eleven fields are filled in, and nothing has been decided. The test: does it contain a number that would remove a box if it were different?

## Experiment

```bash
cd projects/labs
go run ./20-system-design/asklab     # 10 s
```

1. It's a hospital now, and samples instead of parcels: `down` gets the probabilities `{0, 1}`. Which question is the best one now? Predict it first.
2. Your platform makes a second region cheap. Divide the weeks of the decision "regions" by five. What happens to "where are the users?"
3. Add a question from your own work, with a rule in one of the decisions. Is it worth a minute?

## Exercises

1. **Decision.** Write the hard part of the other three problems from the beginning in one sentence each: holidays, refrigerated trucks, live ticker. Which box of the common drawing disappears in each case?
2. **Calculation.** 40,000 trucks send six temperatures every ten seconds, 16 bytes each. How much is that per second, per day, and per year? Which guess decides most? Does it need a special database?
3. **Reasoning.** A colleague wants to store only the current status, "to save a terabyte". What does that save per month? Which of the five failures can't be repaired any more?
4. **Design.** Take a system that you've built yourself. Fill in the sheet from memory in 45 minutes. Mark every decision for which you can't finish the sentence "if it were … instead, we'd use …".

## Common misconceptions

- **"First the numbers."** First the purpose, then the *one* number that decides. Five numbers whose range changes nothing are only a delay.
- **"More boxes make it scalable."** Each box adds a way to fail, and most of them solve a problem that you've just calculated away.
- **"A good design has no disadvantages."** Then you haven't found them yet. Somebody else will.
- **"We'll need it later."** Maybe. Write down the number at which you'll need it, and measure it. That's cheaper than building it now.

## Interview perspective

The interviewer isn't waiting for a certain drawing. They want to see how you get there. Strong candidates ask few questions, and each one visibly changes what comes next: "If shops need to know at once, we need webhooks and retries. Do they?" They say the hard part aloud before they draw. They choose the simplest thing that works, name the number at which it stops working, and attack their own design before somebody else does. Weak candidates ask ten questions from a list and then draw what they'd have drawn anyway.

If you're told "assume a billion users", calculate first. It's often less than it sounds.

## Solution to the prediction

In our model, the most useful five are: do we inform people, what if it's down for an hour, where are the users, how many parcels per day, how old may the status be. They reduce the expected rework from 10.3 weeks to 2.0. Five questions about numbers only get it down to 8.1. Your order may be different and still be good. What counts is the second part of the task. If a question on your list leads to the same design for every answer, cross it out.

## Summary

- A design is a list of decisions with reasons that could turn out to be wrong. A drawing alone isn't one.
- Say the hard part in one sentence before you draw.
- Before you ask, say what each answer would change. Some questions decide, some don't matter, and some can be made irrelevant by storing what happened.
- Leave boxes out, and write down the number that would bring them back.
- Design for ten times the load, and know what you'd rebuild at a hundred times.

## Further reading

- Jeff Dean, [*Challenges in Building Large-Scale Information Retrieval Systems*](https://research.google.com/people/jeff/WSDM09-keynote.pdf) (type: slides). Ten years of one system, rebuilt again and again. Look at what forced each change.
- *The Site Reliability Workbook*, chapter 12, [*Introducing Non-Abstract Large System Design*](https://sre.google/workbook/non-abstract-design/) (type: book chapter). The same method at Google, with numbers down to the disk.
- Malte Ubl, [*Design Docs at Google*](https://www.industrialempathy.com/posts/design-docs-at-google/) (type: article). What a design document is for, and when you shouldn't write one.
