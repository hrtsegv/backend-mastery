---
title: "Two candidates drew the same picture, and one of them got the job"
sidebar_label: "The design interview"
description: "What an interviewer writes down while you draw, 45 minutes with the sentence that belongs to each part, two conversations to grade yourself, what interruptions mean, why being watched costs so much, and a program that plays the interviewer with twelve problems that this book doesn't solve."
---

# Two candidates drew the same picture, and one of them got the job

*This story is constructed.*

Two people get the same task on the same day: people draw a number at home and come to the passport office when it's their turn. After 45 minutes, the two whiteboards look nearly the same: an app, a service, a database, a queue for messages, a cache. The interviewer has photographed both. This is what's in their notes:

```text
                   A                         B
questions          none                      one, and it decided a lot
the hard part      -                         minute 6, one sentence
numbers            "say, 100 million users"  six per second: one database
the cache          "for performance"         "from 9,000 reads on"
somebody's absent  "status = NO_SHOW"        "then the next one has to
                                             be in the room already"
last five minutes  still drawing             what to do in week one
```

Nobody grades the picture. It only gives you something to point at.

:::note[Attempt first]
Before you read on, be a candidate for 45 minutes. `go run ./20-system-design/drill -problem 6` in `projects/labs` gives you a problem in one sentence, answers your questions, looks at the clock and interrupts you. Take paper, and speak aloud, even if you feel silly.

Predict as well: (a) How many of your 45 minutes went into the drawing? (b) 48 students solved the same small programming task, one half alone in a room, the other half in front of an interviewer. What did it cost to be watched?
:::

## The hard part

*The interviewer can't see what you know. They only see what changes your mind.*

Knowledge is invisible until it decides something. "I know Kafka" is worth nothing. "At six messages per second, I don't need it, and from about 6,000 on, I would" shows that you know what it's for, what it costs, and when it begins to pay.

That's why this module has practiced one form again and again: *X, because of this number. If it were that number, then Y.* In an interview, each sentence of this form is a point on the other side of the table.

## What's written on the other side

Companies have different forms, but the lines are similar **[Common practice]**:

| They look for | Weak | Strong |
|---|---|---|
| Understanding the problem | many questions from a list | few, and each changes the design |
| Judgment | names of products | two ways, a number, a choice |
| Depth | every box explained for a minute | one part, down to the mechanism |
| Failure | "it's replicated" | "this one dies here. Then …, and we notice it by …" |
| Honesty | an answer to everything | "I don't know. I'd find out like this" |
| Working with others | defends the drawing | takes a hint, and says what it changes |

The third line surprises many people. You can't be deep everywhere in 45 minutes. So choose *one* part, and it had better be the hard one. "I'd like to go into the prediction of the waiting time, because everything else is ordinary. Is that all right for you?" A yes gives you fifteen minutes for your best part.

And if they say, "I'd rather hear about the database," that's a gift too. Now you know what they want to see.

## 45 minutes, and a sentence for each part

These are the twelve steps from [Chapter 1](./01-the-design-method.md), with the words that make them visible:

| Minutes | You do | You say |
|---|---|---|
| 0–5 | at most five questions | "If the answer is A, I'd do this, and with B that. Which one is it?" |
| 5–9 | numbers, then the hard part | "Six per second. One machine is enough, so I won't come back to scale. The hard part is …" |
| 9–17 | the simplest complete system | "This works for the normal day. Now I'll look for where it doesn't." |
| 17–32 | the hard part, in depth | "There are two ways. The first one costs …, the second one …" |
| 32–40 | failures, then ten times as much | "I'll take away one box after the other." |
| 40–43 | how you'd notice, who runs it | "I'd wake somebody up if …, and never because of …" |
| 43–45 | why this one | "Three sentences: …" |

Two of these are special. **Minute 9 to 17:** draw the *whole* system in eight minutes, small and ugly. Whoever begins with perfect details has half a system at the end. **Minute 43:** hardly anybody has time left for the summary. It's the last thing that the interviewer hears, and often the first thing they write.

## Two conversations

Read both, and grade them with the eight questions below: 0, 1 or 2 points for each.

**Candidate A**

> **I:** People should wait less at the passport office. They draw a number at home. Design that.
>
> **A:** So we need a mobile app, an API gateway, and then microservices: users, tickets, notifications. For storage, I'd take Cassandra, because it scales horizontally.
>
> **I:** How many people is that?
>
> **A:** Let's say 100 million. So we'd partition by user ID.
>
> **I:** What if somebody doesn't come?
>
> **A:** The ticket has a state in the database, and that becomes NO_SHOW. That's an event, so I'd put Kafka here.
>
> **I:** Why Kafka?
>
> **A:** It's durable, and it decouples the services.

**Candidate B**

> **I:** People should wait less at the passport office. They draw a number at home. Design that.
>
> **B:** One question first. Is the goal that people wait less, or that an office gets through more people? If it's the second one, I'd design a calendar with appointments.
>
> **I:** That they wait less.
>
> **B:** 200 offices, 900 people per day in each, eight hours. That's six per second. One database, and I won't come back to scale unless you want me to. The hard part is something else: I tell somebody at home "leave now", and they need 40 minutes. If I'm wrong in one direction, they wait. In the other one, a counter is empty.
>
> **I:** How do you know when to tell them?
>
> **B:** At first, simply: the people in front of you, times the minutes that each took today, divided by the open counters. And I'd store each prediction and what really happened. After two weeks, I know how wrong we are, and I'd show a range instead of a minute.
>
> **I:** Somebody doesn't come.
>
> **B:** Then the next one has to be in the room already. So we always need a few people waiting, perhaps five. That's a number that each office can change. It's the price for never having an empty counter.
>
> **I:** Your system is down at ten o'clock.
>
> **B:** The office has today's list on its own computer and goes on. People have their number on the phone. What they don't get is the message "leave now". So they come too early, as they do today.

The eight questions: Did each question change something? Was the hard part named before the drawing? Did a number decide something? Would they know what takes each box away? What's never lost, and what may be old? Failures before being asked? Time left at the end? Could somebody who only listened draw it?

<details>
<summary>Our grades</summary>

**A: 1 of 16.** One point for the last question: you could draw it. No question was asked. 100 million is a number, but it's invented, and it leads to a partition that nobody needs: a country has 200 offices. "Durable" and "decouples" are true for every queue. The worst moment is a quiet one. For *somebody doesn't come*, A has a name for the state, and no idea of what happens in the room.

**B: about 11 of 16.** Full points for the question, the hard part, the number, and for the last one. One point for the boxes (we don't know what would make the simple prediction not good enough). One for promises: the list in the office is one, but B never says how old the time on the phone may be. One for failures, because the interviewer had to ask. None for the end, since the conversation stops there.

**What B could still win:** "What about people without a phone?" In a passport office, that's not a detail. And: "Some draw five numbers and use one. I'd notice it by …"

If you've given A more than 4 points, look at what for. It was probably for words.

</details>

## When they interrupt you

Many candidates take an interruption for a criticism. Mostly, it's help:

| They say | It usually means | Do |
|---|---|---|
| "Why not X?" | show me the other side | a number, and where X would win |
| "What if this one dies?" | here's the depth that I want | step by step: who notices, who waits, what's lost |
| "And with 100 times as much?" | does your design have a limit? | "The first thing that's full is …" |
| "Are you sure?" | perhaps you're wrong. Perhaps not | calculate again, aloud |
| "Let's assume that works" | this part is good enough | leave it at once |
| nothing | go on, or they're writing | go on |

**If you don't know something,** say it, and say what you do know: "I don't know how Cassandra repairs that. I know what I need: after a failure, both copies have to agree again, without a person. I'd look that up first." This costs you little. An invented answer can cost you the whole interview, because then they can't believe the others either.

**If you're stuck,** go back to your sentence for the hard part, and read it aloud. In most cases, you've left it ten minutes ago.

## Being watched

In [a study with 48 students](https://chrisparnin.me/pdf/stress_FSE_20.pdf), everybody got the same small programming task. One half worked in front of an interviewer and thought aloud, the other half was alone in the room. In front of somebody, 61.5% failed. Alone, it was 36.3%. The median went down from three passed test cases to one.

It's a small study, with students, and about code and not design. But nearly everybody knows the feeling. And there's a practical conclusion: **thinking aloud in front of somebody is a skill of its own, and you don't practice it by reading.** You can know this whole module and lose half of it on the way to the whiteboard.

A plan for four weeks, about three hours each:

| Week | What | With whom |
|---|---|---|
| 1 | the first ten minutes only, for all twelve problems in `drill`: questions, number, hard part | alone, aloud |
| 2 | three complete problems, and after each the weakest of the eight questions | alone, recorded. Listen to it on the next day |
| 3 | three complete problems | with a person who interrupts. They needn't know anything about computers |
| 4 | two problems that you don't like, in 30 instead of 45 minutes | with somebody who scares you a little |

Better eight conversations with a person than fifty designs alone.

## If you're the one who asks

You'll sit on the other side soon, if you don't already. Four rules make it fair **[Common practice]**:

- **The same problem for everybody,** one that you've solved three times yourself. Otherwise, you compare problems and not people.
- **Write the lines of the form before the first conversation.** After it, you'd write what you liked about them.
- **Offer five minutes alone** at the beginning: "I'll get a coffee. Read it, and make notes." That's the cheapest answer to the study above.
- **Write down what they said, not how it felt.** "Named the double mail without being asked" is a fact. "Seemed senior" is a feeling, and it's mostly about how similar they are to you.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/drill                           # the list
go run ./20-system-design/drill -problem 9                # 45 minutes
go run ./20-system-design/drill -problem 9 -minutes 30    # a week later
```

1. Do the same problem twice, a week apart. Compare the *times*: when did you say the hard part, and when did you draw the last box?
2. For all twelve problems, write only the sentence for the hard part. Ten minutes for all of them. Then look into the source, where our sentences are. Where is yours better?
3. Add a problem of your own to `problems`, from your own work, with four facts and two nasty questions. Whoever can write the questions has understood the problem.

## Exercises

1. **Speaking.** Take a design from this module. Explain it in three minutes to somebody who doesn't program. Which of your boxes disappeared, and did anybody miss them?
2. **Review.** Take three of your designs from the chapters before, and write next to each box what would take it away. Every box without a sentence is a habit. How many are there?
3. **Role play.** Be the interviewer for a colleague, with problem 2. You may only say sentences from the table of interruptions. What was hard to bear?
4. **Decision.** The interviewer insists on microservices and Kafka for six requests per second. Do you follow, do you argue, or do you leave? Write down the two sentences that you'd say.

## Common misconceptions

- **"There's a right solution, and they're waiting for it."** They're waiting for reasons. Two opposite designs can both get the job.
- **"More boxes show more knowledge."** Every box without a reason is a question that you haven't answered.
- **"I have to fill the silence."** "Give me a minute, I want to calculate this" is a good sentence. Then really take the minute.
- **"It's about large companies' systems."** It's about yours. A small, honest calculation is rarer than a drawing with Kafka.

## Interview perspective

At the end, it's your turn to ask. Good questions show the same way of thinking, and the answers tell you where you'd work: "Which decision in your system would you make differently today?" "What was the last thing that woke somebody up?" "What do you do by hand that everybody thinks is automatic?" If nobody can answer the first one, that's an answer.

## Solution to the prediction

(a) Only you know that. In the plan above, the first drawing gets **eight**, and it grows while you talk about the hard part. If yours took more than twenty, you know what to practice. (b) **61.5% instead of 36.3% failed**, and the median fell from three passed test cases to one.

## Summary

- Nobody grades the picture. They grade what changes your mind.
- Say the hard part by minute nine. Draw the whole system small, and go deep in one place.
- An interruption is usually help. "I don't know, but I'd find out like this" costs little.
- Being watched is a skill of its own. Practice it with people, and record yourself.
- When you ask others: the same problem, the form first, and facts instead of feelings.

## Further reading

- Behroozi, Shirolkar, Barik, Parnin, [*Does Stress Impact Technical Interview Performance?*](https://chrisparnin.me/pdf/stress_FSE_20.pdf), ESEC/FSE 2020 (type: paper). Read the method, too. It shows how you'd test your own hiring.
- *The Site Reliability Workbook*, Chapter 12, [*Introducing Non-Abstract Large System Design*](https://sre.google/workbook/non-abstract-design/) (type: book chapter). A complete design conversation at Google, with every calculation.
- [*The Architecture of Open Source Applications*](https://aosabook.org/en/) (type: book, free). Dozens of real designs by the people who built them. Read only the problem, design it yourself, and then compare.
