---
title: "\"And then?\""
sidebar_label: "Interviews"
description: "Interviews about system design, debugging, concurrency, databases, networks, distributed systems and performance: one question in six layers, the first sentence for each kind, four anti-patterns, and a training plan with about 200 questions from this book."
---

# "And then?"

*This conversation is constructed.*

> **What happens if you put an index on a table?**
> Queries become faster.
>
> **And then?**
> Writing becomes slower, because the index has to be updated too.
>
> **And then?**
> In PostgreSQL, updates to that column can't be "HOT" any more. So every update of it writes a new entry into *all* the indexes of the table.
>
> **And then?**
> More WAL, more work for vacuum, and the replica gets more to do. For a table that's updated often, I'd measure that before.
>
> **How?**
> `n_tup_hot_upd` against `n_tup_upd` in `pg_stat_user_tables`, before and after.
>
> **And if the table has 500 million rows and the shop is open?**
> `CREATE INDEX CONCURRENTLY`. It can fail and leave an invalid index behind, so I'd check that afterwards.

The first answer is correct. So is the second. Many people stop there, and the interviewer writes: "knows the basics". There were no difficult questions in this conversation. It was the *same* question, six times.

Everything you need for this is in the book already. Nearly every chapter ends with an interview perspective. This chapter puts them together. For system design, [Chapter 23 of Module 20](../20-system-design/23-interview-perspective.md) has the 45 minutes, the notes of the other side, and a study about being watched. I won't repeat that.

:::tip[Predict first]
(a) At which layer do *you* stop, for the question "what happens if a server crashes?"? Say it aloud before you read on. (b) You don't know an answer. Which of these is best: guess, say "I don't know", or something else? (c) Which of the seven kinds of interview below would you like least? Remember it. You'll need it in the training plan.
:::

## Six layers

"And then?" always goes along the same way:

| Layer | Question | Example: "a server crashes" |
|---|---|---|
| 1 | What? | requests to it fail |
| 2 | How exactly? | connections get a reset, or hang until the timeout |
| 3 | What does it cost? | the others get its load; caches are cold |
| 4 | When does it break? | at 80% before, the others are overloaded now |
| 5 | How would you see it? | errors for seconds, then latency for minutes |
| 6 | What would you do, and what not? | 30% reserve, and no retries without a budget |

A senior answer isn't longer. It *starts* at layer 2 or 3 and offers the next one: "Shall I go into what happens to the open connections?" That gives the other person the choice, and it shows that you know there's more.

**Where your knowledge ends** is part of the answer. Not "I don't know", and never a guess that sounds like knowledge, but: "I'm sure up to here. I *assume* that the kernel does the rest, and I'd check it with `ss`." The book has asked for it before, with [claims](../01-engineering-foundations/01-reasoning-over-tools.md) and in [the cold read](./05-unfamiliar-codebase.md), because it's the same skill.

## Seven kinds, and the first sentence

The first minute decides about the direction. For each kind, there's a beginning that nearly always fits:

| Kind | First, say | Typical trap |
|---|---|---|
| **System design** | "What must never go wrong here?" | drawing before asking |
| **Debugging** | "Since when, and for whom?" | the first idea becomes the only one |
| **Concurrency** | "Who owns this data, and who ends this goroutine?" | adding a mutex until it looks safe |
| **Databases** | "Which queries, how often, which rule must hold?" | "serializable, to be safe" |
| **Networks** | "What does this error rule out?" | "the network is unreliable" |
| **Distributed systems** | "What does each side know when no answer comes?" | "then we use Raft" |
| **Performance** | "Is it working or waiting?" | optimizing before measuring |

### Debugging: a conversation

*Also constructed.* Read only the bold lines first, and answer them yourself.

> **The p99 of our API has gone from 80 to 900 ms. Go.**
> Since when, and for everybody?
>
> **Since yesterday afternoon. All customers.**
> And the median?
>
> **Nearly unchanged.**
> Then it's a part of the requests, or something that happens from time to time. Was anything released yesterday?
>
> **Yes, but it was rolled back at night. No change.**
> So probably not the code itself, but I'll keep in mind that it may have left something behind: data, or a setting. Are the slow requests one kind of request, or all kinds?
>
> **All that write.**
> Then I'd look at what writes have in common: the pool, locks, the disk, a replica that has to confirm. My first look would be at sessions that wait for a lock, because that would rule out the disk.
>
> **There's one transaction that has been open for 19 hours.**
> That fits yesterday afternoon. Who does it belong to?

What was good? Every question had a purpose, and it was said aloud. The rolled-back release wasn't dropped *and* wasn't believed. And there's no "I'd check the logs", which can mean anything.

What would you ask next, and why is an open transaction by itself not yet a complete explanation?

<details>
<summary>One answer</summary>

An open transaction slows others down in two ways: it *holds
locks*, or it prevents vacuum from cleaning up, so that tables and
indexes grow. The first makes certain writes hang completely. The
second makes everything a little slower, and gradually.

Here, p99 rises while the median stays the same, and only writes
are affected. That speaks for locks on some rows. The next
question: "Which sessions wait for this one?"
(`pg_blocking_pids`). If there are none, my explanation is wrong,
and I go back.

Before ending it: ask who owns it. It could be a migration that
has been running for 19 hours and would begin again.

</details>

### Concurrency at the whiteboard

You get 20 lines and the question "is this correct?". Go through them in a fixed order, aloud:

1. Which data do two goroutines use? What protects each of them?
2. For every channel: who closes it? Can somebody still be sending?
3. For every goroutine: what makes it end?
4. What happens if the caller leaves early?
5. Is there a call to somebody else while a lock is held?

Practice on the ten bugs in [Chapter 2](./02-code-review.md). Five questions, and you never have to stare at the code and hope.

## Four anti-patterns

**The lecture.** Five minutes without a break about everything you know on the topic. Stop after 60 seconds and offer a choice.

**The product.** "I'd use Kafka." The next question is always "why?", so begin with the property that you need: "I need to read the same events again a week later."

**The perfect past.** "In my project, everything worked." Nobody believes it. A decision that you'd make differently today is worth more than three successes.

**The surrender.** The interviewer says "are you sure?", and you change your answer. That's often only a test. Go through your reasoning once more aloud. Then stay with it, or correct it *with a reason*.

## A training plan

Reading doesn't help here. `asklab` draws questions from all the interview sections of this book, at the moment 207:

```bash
cd projects/labs
go run ./23-expert-practice/asklab -n 5 -seed 1
go run ./23-expert-practice/asklab -module 08 -n 3 -seed 7
```

```text
1. Why do you replicate here?
   afterwards: docs/12-replication-and-consistency/01-why-replicate.md
2. What do you do by hand that everybody thinks is automatic?
   afterwards: docs/20-system-design/23-interview-perspective.md
3. An order touches three services. How do you keep them consistent?
   afterwards: docs/13-consensus-and-coordination/09-sagas.md
```

Some are follow-up questions without their context, such as "And if this one is slow?". Then say first what "this one" could be. That's practice too.

| Weeks | What | Time |
|---|---|---|
| 1–2 | every day 3 questions, aloud, 2 minutes each. Then read the section, and note the *layer* you reached | 15 min |
| 3 | one kind per day, beginning with the one you like least | 30 min |
| 4 | three conversations with a person who only says "and then?" | 45 min each |
| always | one incident report per week, stopped after the first paragraph: what would you ask? | 20 min |

In the fourth week, the other person needs no technical knowledge. "And then?" is enough.

**Your own stories.** Prepare five, two minutes each: a decision that was right, one that was wrong, an incident, a disagreement, something you explained to somebody without technical knowledge. Your projects from this book count. You have measurements for them, and few people can say that.

## Experiment

Record yourself with the question "what happens when I enter a URL and press Enter?", for exactly three minutes. Then listen, and count:

1. How many statements were on layer 1, and how many on layer 3 or deeper?
2. How often did you say something you weren't sure about, without saying so?
3. When did you offer the other person a choice for the first time?

Do the same recording again in four weeks. Don't delete the first one.

## Exercises

1. Take the question "what does a cache do?" through all six layers, in writing, one sentence per layer.
2. Somebody says: "I'd use a distributed lock so that the job runs only once." You're the *interviewer*. Write three follow-up questions that go deeper without helping.
3. You're asked about something you've never used: "How does Cassandra repair its data?" Write an honest answer that's still good.

<details>
<summary>Solutions</summary>

1. For example: (1) It answers without asking the source. (2) By
   key, in memory, until a time runs out or space is needed.
   (3) Data can be old, and there are two truths. (4) If it's
   suddenly empty and the source can't carry the full load.
   (5) By the hit rate, and by the load of the source. (6) First
   calculate whether the source can do it alone. If so, no cache.
2. "What happens if the holder of the lock stops for 30 seconds?"
   "How does the job notice that it has lost the lock?" "Would it
   be bad if it ran twice?" The last one is the most important:
   perhaps no lock is needed.
3. "I haven't run Cassandra. I know that it writes to several
   replicas and doesn't wait for all of them, so they *must* be
   able to differ. So it needs a comparison that's cheaper than
   sending everything: I'd expect a tree of hashes, as in the
   Dynamo paper. And I'd expect that one can also correct
   differences while reading. I'd look it up before I rely on it."
   That's thinking from the need, with the border clearly marked.

</details>

## Common misconceptions

- **"I have to know everything."** You have to show how you think where you *don't* know.
- **"The interviewer wants to catch me out."** Mostly they want to be able to write something good. Give them material.
- **"Preparation means more topics."** From layer 2 to layer 4 in ten topics is worth more than ten new topics.

## What breaks this approach?

- **Six layers for everything.** For "do you know Go?", one sentence is enough. Watch the other person.
- **It sounds rehearsed.** Learned sentences are noticed at the first "and then?". Learn the ways, not the words.
- **The company tests something else.** Many also have programming tasks with algorithms. This book doesn't prepare you for those. Ask beforehand what will come.
- **You only answer.** They're also applying to you. "What was your last incident, and what did you change?" tells you more than any website.

## Interview perspective

This whole chapter is one. If you take only one thing with you: an interview is a conversation about a problem, and the other person could be your colleague soon. Weak candidates wait for the question that they can answer. Strong ones make every question a little more precise before they answer it. So the best preparation is what you've done in this book anyway: predict, check, and say what you were wrong about.

## Solution to the prediction

(a) and (c) are yours. (b) Something else: say how far your knowledge goes, what you assume from there on, and how you'd check it.

## Summary

- One question has six layers: what, how, cost, limit, how to see it, what to do.
- Begin at layer 2 and offer the next one.
- Seven kinds, seven first sentences.
- Mark where your knowledge ends.
- Practice aloud, with somebody who says "and then?".

## Further reading

- [The interview perspective of system design](../20-system-design/23-interview-perspective.md) — Module 20 of this book. The clock, the notes, and being watched.
- [Does Stress Impact Technical Interview Performance?](https://chrisparnin.me/pdf/stress_FSE_20.pdf) — Behroozi and others, 2020 (type: paper). Read it if you *hold* interviews too.
- [A List of Post-mortems](https://github.com/danluu/post-mortems) — Dan Luu and others (type: collection). Material for the weekly 20 minutes.
