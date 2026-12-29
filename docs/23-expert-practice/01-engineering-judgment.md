---
title: "140 services, and a small change took a week"
sidebar_label: "Engineering judgment"
description: "How to judge a design or a piece of code before it hurts: what belongs together according to the history and not the directories, when an abstraction is too early, which promises can't be taken back, and technical debt as a calculation with interest."
---

# 140 services, and a small change took a week

This story is true, and [the company told it itself](https://www.twilio.com/en-us/blog/developers/best-practices/goodbye-microservices).

Segment receives events and forwards them to other companies' APIs, which it calls destinations. At first, there was one queue for all of them. When one destination was slow, its repetitions filled the queue, and everybody waited. So the team gave each destination a queue and a service of its own. That was a good decision, and it solved the problem.

Then a broken test of one destination kept stopping changes to the others. So each destination got its own repository, too. More than 50 destinations were added, and because they all had to do similar things, there were shared libraries.

Now read the sentence that this chapter is about: "Testing and deploying changes to these shared libraries impacted all of our destinations." People in a hurry updated the library in one place only. In the end, every destination used a different version. A change that should have taken an hour or two took days, up to a week, and three full-time engineers mostly kept the system alive.

There were over 140 services when the team put them back into *one*. In their last year with many services, they had made 32 improvements to the shared libraries. A year after the move, it was 46.

Nobody in this story was careless. Every step had a reason. What was missing was a question: **what will have to change together?**

:::tip[Predict first]
Think of etcd. A new command-line flag has to be read, stored, explained and used. (a) In how many Go files does somebody have to change something to *remove* one flag? (b) Of all commits to etcd in four years, how many change files in more than one of its top-level directories, like `server` and `client`: 12%, 40%, or 70%? (c) A shortcut in your code costs two hours whenever somebody works near it. The repair takes 40 hours. Is it worth it? Which number is missing?
:::

## What judgment is made of

"Good judgment" sounds like something that you get with grey hair. But when an experienced engineer says "I wouldn't do that", there's nearly always one of four questions behind it. You can ask them on purpose:

| Question | What it finds |
|---|---|
| What has to change together? | cuts in the wrong place |
| How many cases have we really seen? | abstractions that came too early |
| Can we take it back? | promises that nobody noticed |
| What does it cost, how often? | debt that's worth paying, and debt that isn't |

There's a fifth, and it comes first: **what happens if we don't build it at all?**

## What changes together

You know the words. *Coupling* is how much one part has to know about another. *Cohesion* is how much the things inside a part belong together. As words, they don't settle a discussion, because everybody thinks that their own cut has little of the first and much of the second.

So make it a measurement. If two files belong together, people change them in the same commit. The history knows what the directories only claim. `togetherlab` reads it, here for etcd, from 2023 to December 2026:

| Changed together | How often | By chance, it would be | Of the rarer one's changes |
|---|---:|---:|---:|
| `embed/config.go` and `etcdmain/config.go` | 33 | 3 | **82%** |
| `embed/config.go` and `etcdmain/help.go` | 43 | 4 | **80%** |
| `config/config.go` and `embed/config.go` | 17 | 2 | 77% |
| `config/config.go` and `embed/etcd.go` | 16 | 2 | 73% |
| `config/config.go` and `etcdmain/help.go` | 15 | 1 | 68% |

*(Pairs from different directories below `server/`, 837 commits, without tests and generated code, at commit `f85a0b355`. "By chance" is what you'd expect if the files had nothing to do with each other.)*

These five lines tell one story: **a setting.** Each one is described in several places, in three directories. The commit [`31701e252`](https://github.com/etcd-io/etcd/commit/31701e252) removes a single flag, `--max-snapshots`, and changes six Go files. That's the answer to (a).

Is that bad? Before you say yes, look at the reason. etcd can be started as a program, and it can be embedded into another Go program. Each way in has its own configuration, on purpose. The price for that is visible now: six files per flag. With a few flags per year, I'd pay it, too. **A measurement doesn't replace the judgment. It tells you what you're judging.**

And the big cut? Between top-level directories, there's no pair that changed together ten times, and only **12%** of the commits touch more than one of them (b). If you wanted to divide etcd into two teams, the line between `server` and `client` would be a good one. One level deeper, it's already 24%.

:::note[What the number can't see]
Files that change together have something in common. Files that *never* do may still be coupled: over a table in the database, over an agreement about time, over the order of two messages. And many people cut one change into several commits. So the number is a lower limit.
:::

### Which way the knowledge flows

The second half of coupling is its direction. In a good cut, the part that changes often knows the part that changes rarely, and not the other way round. Your pricing rules may know what an `Order` is. An `Order` that knows about the discount campaign in June has to be changed in July.

David Parnas wrote the rule down in 1972, and it's still the best one that I know: begin with a list of the decisions that are [difficult or likely to change](https://www.win.tue.nl/~wstomv/edu/2ip30/references/criteria_for_modularization.pdf), and give each of them a module that *hides* it from the others. Not: one module per step of the work.

You can test a cut in two minutes. **Write down the next five changes that you expect, and mark for each the parts that it touches.** For Segment, the list would have said "improve the shared library", and next to it "all of them".

## When is an abstraction too early?

Three functions send a message: by mail, by text message, by push. They look alike. Somebody makes a `Notifier` out of them. Everybody's happy.

Then text messages need a shorter text. The `Notifier` gets a parameter. Push messages have no recipient address, but a device, so there's an `if`. Mails need an attachment. After a year, there are nine parameters, and every caller needs a different four of them. Nobody dares to change it, because three teams use it.

Sandi Metz has described this pattern, and her sentence about it is worth learning by heart: ["duplication is far cheaper than the wrong abstraction"](https://sandimetz.com/blog/2016/1/20/the-wrong-abstraction). Her way out is just as valuable. Put the code back into each caller, delete there what this caller doesn't need, and *then* look at what's really the same.

Three questions before you extract something:

1. **Is it the same, or does it only look the same?** Two pieces belong together if they have to change *for the same reason*. The check of an age for an insurance and the one for a cinema ticket are both `>= 18`. They have nothing to do with each other.
2. **Have I seen three real cases?** (**[Common practice]**, the "rule of three".) With one, you're guessing. With two, you know the difference between two.
3. **Can I give it a name that says what it does?** `Manager`, `Helper`, `Processor` and `common` are names for "I don't know".

In Go, there's a practical form of this. An interface belongs to those who *use* it, and it can be added later without touching the implementation. So an interface with a single implementation that was written "for later" costs something today and saves nothing tomorrow. The exception is a border that you need for a test: a clock, a payment provider.

### Patterns that somebody else needed

Queues, caches, services, consensus, event sourcing: this book has a chapter for each of them, and most of these chapters say when *not*. The style guide of this book has a list of labels for such practices, and it's a good question for each new box in a drawing:

| Label | Means | For example |
|---|---|---|
| useful abstraction | hides a decision | `io.Reader` |
| trade-off | you pay, and you get something | a cache |
| workaround | repairs a weakness somewhere else | a pool in front of PostgreSQL |
| convention | only useful because everybody does it | `/healthz` |
| historical artifact | the reason is gone | "keep connections few, a server can only take 100" |

If somebody says "that's best practice", ask which of the five it is. If nobody can say what problem it solves *here*, leave it out. You can add a box later. Taking one out is a project.

## Promises that nobody noticed

Some decisions can be changed on any afternoon. Others can't, and often it's the small ones:

| Decision | Who has to agree to a change |
|---|---|
| the name of a local variable | nobody |
| the interface of an internal package | the callers in this repository. The compiler finds them |
| the format of a message between two services | both, and everything that's still in the queue |
| the format of a file | all versions that will ever read it |
| a field in a public API | people whose names you don't know |

**Spend your care downwards in this table.** A discussion of an hour about line 1 is waste, and a decision in line 5 that nobody has discussed is a debt for years.

And line 5 is larger than it looks. Hyrum's law says it like this: with enough users, ["all observable behaviors of your system will be depended on by somebody"](https://www.hyrumslaw.com/), whatever the contract says. The order of a list that you never promised, an error text, a response time. Go's maps have a random order on purpose, so that nobody can begin to rely on one (**[Guaranteed]**: the specification says that the order isn't specified. **[Implementation detail]**: the runtime mixes it actively).

So a stable API isn't one that never changes. It's one that's *small*, and where each promise was made on purpose. [Go 1's promise](https://go.dev/doc/go1compat) is a good example to read, also because of the list of what it does *not* promise.

## Debt is a calculation

Ward Cunningham used the picture for the first time in 1992: ["Every minute spent on not-quite-right code counts as interest on that debt."](https://c2.com/doc/oopsla92.html) Most teams use only half of the picture. They have a list of debts. But a debt has two numbers, and the list only has one of them: what the repayment costs. The one that decides is the **interest**: how much does it cost us, and how often?

The shortcut from the beginning costs two extra hours whenever somebody works on it. The repair takes 40 hours:

| Somebody works there | Interest per year | The repair pays off after |
|---|---:|---:|
| three times a month | 72 hours | **7 months** |
| twice a year | 4 hours | **10 years** |

It's the same code and the same ugliness. The number that was missing in (c) is *how often*, and you don't have to guess it: it's in the history.

| | Files with changes | The busiest tenth of them got |
|---|---:|---:|
| etcd, since 2023 | 478 | 45% of all changes |
| bbolt, since 2019 | 102 | 52% |
| NATS Server, since 2023 | 133 | **72%** |

*(`togetherlab`, Go files without tests.)*

**A mess in the busy tenth is expensive. The same mess elsewhere is only ugly.** So put the list of debts next to the list of busy files. What's on both, you repair. What's only on the first one, you leave alone, with a comment and without a bad conscience.

Three things don't fit into this calculation, and they go first anyway: what can lose data or money, what's a hole in the security, and what will become impossible after a date (a version without support, a certificate).

## Simple is a decision

"Simple" isn't "quickly made". The simple version is often the second one, after somebody has understood the problem. To argue for it, don't say "that's over-engineered". Say what it saves:

- "Without the queue, there's one system less that can be full at three in the morning."
- "We'd need the second region if an outage of four hours cost more than 9,000 a month. What does one cost?"
- "This handles 50 times today's load. When we've got ten times, we'll have two years of data to decide with."

The last one is the pattern: **a simple design, the number at which it ends, and how you'll notice.** That's not laziness. It's a design with a date for its next version.

## What breaks this approach?

- **"We'll do it properly later."** The calculation with the interest cuts both ways. If you never repay anything in the busy tenth, you've stopped calculating.
- **History only knows the past.** A new product line changes other files than the last one did. The five expected changes on paper are the counterweight.
- **Judgment as a weapon.** "In my experience" ends a discussion. A number and a question begin one.
- **Too small.** Dividing a file with 3,000 lines into 30 files with 100 moves the coupling from inside to between, where it's harder to see.

## Experiment

```bash
git clone --bare --filter=blob:none https://github.com/etcd-io/etcd /tmp/etcd.git
cd projects/labs
go run ./23-expert-practice/togetherlab -repo /tmp/etcd.git \
  -depth 2 -until 2026-12-27
```

1. Take `nats-io/nats-server`, with `-same`, because nearly everything there is in one directory. Two files change together in 79% of the cases: `filestore.go` and `memstore.go`. Which decision is behind that, and would you hide it?
2. Now a repository from work. Write down first which three pairs you expect.
3. Use `-ext ""`, so that all files count. Which configuration, which SQL file belongs to which code?

## Exercises

1. **Design.** A team wants to extract "customer settings" from its monolith into a service. In the last year, 70% of the commits that touched the settings also touched something else. What do you ask, and what do you suggest?
2. **Code review.** Somebody replaces two similar functions of 15 lines each by a generic one with three function parameters. All tests are green. What do you write?
3. **Estimation.** The deployment script needs a manual step of ten minutes, twice a day. Automating it takes three days. Somebody else's error handling costs an hour every time a certain alarm fires, about once a month, and would take two days. Which one first? What have you not calculated?
4. **Decision.** Go through your last project. Which line of the table with promises did you decide in five minutes, although it's in the lower half?

<details>
<summary>Solutions</summary>

1. Which files were the other ones? If it's always the same two or
   three, the cut is in the wrong place, and they belong to the
   settings. If it's a new page each time, it's normal: whoever adds
   a feature adds a setting. Then a service makes *every* feature a
   change in two places with two deployments. Suggestion: first a
   package with a small interface inside the monolith. If the 70%
   fall below 20% after three months, extracting it is easy. If they
   don't, you've saved yourself a service.
2. A question, not a verdict: "What would have to happen for both to
   change at the same time?" If there's a good answer, the function
   is right. If the answer is "nothing, but they look alike", I'd
   suggest leaving them. 15 lines twice are read faster than one
   function with three callbacks.
3. The script: 20 minutes a day are about 80 hours a year, for 24
   hours of work. It pays off after less than four months. The alarm:
   12 hours a year for 16 hours of work. The script, clearly. Not
   calculated: what happens when somebody makes a mistake in the
   manual step, and what it's like to be woken up twelve times.
   Both can turn the order round.
4. Your own answer. Frequent ones: the name of an event, the type of
   an ID (a number that's later too small), the time zone in a
   column, a file format without a version.

</details>

## Common misconceptions

- **"Duplicated code is always debt."** Two things that change for different reasons aren't a duplicate, even if they're identical today.
- **"Microservices reduce coupling."** They make it visible, slow, and partly invisible for the compiler. The coupling is in the problem or in the cut.
- **"Good design can be extended in every direction."** It can be extended in the *expected* direction, and is simple everywhere else.
- **"Debt is bad."** Cunningham's first sentence says that a little debt speeds development. It's bad if nobody knows the interest.

## Interview perspective

"What would you change in your current system?" is a question about judgment. The weak answer lists what's ugly. The strong one has a cost: "Every new country changes four services. We had five last year, and each took three weeks. I'd move the tax rules together, and I'd leave the old report generator as it is, because nobody has touched it since 2023." Follow-up: "Why haven't you done it yet?" An honest answer to that is worth more than a clever one.

## Solution to the prediction

(a) Six Go files for one flag. (b) 12%. The large cut in etcd is a good one, while the settings run across the smaller ones. (c) It's worth it at three times a month, and not at twice a year. What's missing is how often.

## Summary

- Ask what has to change together, and let the history answer.
- Wait for three real cases before you extract something. Going back is allowed.
- Care belongs to what can't be taken back: formats, public fields, names of events.
- Debt has interest. Repay where the work happens.
- A simple design with the number at which it ends beats a large one with none.

## Further reading

- [On the Criteria To Be Used in Decomposing Systems into Modules](https://www.win.tue.nl/~wstomv/edu/2ip30/references/criteria_for_modularization.pdf) — David Parnas, 1972 (type: paper). Six pages. The same program, cut in two ways, and then five changes.
- [Goodbye Microservices](https://www.twilio.com/en-us/blog/developers/best-practices/goodbye-microservices) — Alexandra Noonan, Segment (type: blog). Read the section about the trade-offs: they say what they gave up.
- [The Wrong Abstraction](https://sandimetz.com/blog/2016/1/20/the-wrong-abstraction) — Sandi Metz (type: blog). The eight steps in which it happens, and the way back.
- [Module 20: The decision catalog](../20-system-design/22-decision-catalog.md) (type: chapter in this book). For each box, the number at which it's worth it.
