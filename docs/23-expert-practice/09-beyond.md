---
title: "What you'll have forgotten in a year"
sidebar_label: "Beyond"
description: "After the book: what fades and what stays, a rhythm of a few hours per month, a short reading list in an order that makes sense, how to read a paper in three passes, and how to keep the knowledge map alive."
---

# What you'll have forgotten in a year

In a year, you won't remember what `tcp_max_syn_backlog` does. You'll have forgotten how many bytes a goroutine begins with, and how Raft sends a snapshot.

That's fine. You can look all of that up. The question is what's left, and whether you still notice *when* you should look something up.

:::tip[Predict first]
Researchers examined 198 failures of five large systems, among them Cassandra, HDFS and Redis. A part of these failures brought down the whole system. (a) How many of those came from errors that the program had *noticed*, and then handled wrongly: about 30%, 60%, or 90%? (b) What does that say about what you should read next: another paper about consensus, or something else?
:::

## What stays

| Fades | Stays, if you use it |
|---|---|
| numbers and names | what order of magnitude something has |
| settings of a product | which question to ask about any product |
| the steps of an algorithm | which problem it solves, and what it costs |
| that you once read it | what you built, measured and broke |

The right column has one condition: *if you use it*. So this chapter is mainly about a rhythm.

And the answer to the prediction, because it belongs here: it's **92%**. In [this study](https://www.usenix.org/system/files/conference/osdi14/osdi14-paper-yuan.pdf), almost all of the catastrophic failures were the result of wrongly handled errors that the software had signaled. Not exotic things, but `if err != nil` with the wrong thing behind it. So your next step doesn't have to be something more difficult. It can be the same thing again, more carefully.

## A rhythm

About six hours per month. More doesn't last.

| How often | What | Time |
|---|---|---|
| weekly | one incident report. Stop after the first paragraph and guess | 20 min |
| weekly | one design exercise, on paper: hard part, one number, what breaks it | 30 min |
| monthly | one paper or one long article, in three passes | 2 h |
| quarterly | one [source expedition](./04-source-expeditions.md), with half a page | half a day |
| yearly | one of the seven [assessments](./08-graduation-review.md) with new material | 1 day |

If you can only keep one of these, take the first. It costs the least, and it keeps the most important thing awake: predicting before you know.

**Write it down.** One file, one line per week: what I expected, what it was. After a year, you'll have 50 lines, and you'll see where you're wrong *regularly*. No book can tell you that.

## What to read

It's a short list on purpose. The order is a recommendation, and next to each is *when* it's worth it.

### Three books

| Book | When |
|---|---|
| [Designing Data-Intensive Applications](https://dataintensive.net/) by Martin Kleppmann | now. You'll know a lot of it, and see it from another side |
| [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html) by Brendan Gregg | when a machine puzzles you. A reference, not to be read from beginning to end |
| [A Philosophy of Software Design](https://web.stanford.edu/~ouster/cgi-bin/book.php) by John Ousterhout | when you're doing many reviews. Short, and good for arguing with |

[Google's books on SRE](https://sre.google/books/) can be read online for free. [Database Internals](https://www.databass.dev/) by Alex Petrov is a good choice if you liked Modules 7 and 12 best.

### Twelve papers, one per month

1. [End-to-End Arguments in System Design](https://web.mit.edu/Saltzer/www/publications/endtoend/endtoend.pdf) — where does a check belong? Read it first: you'll see it everywhere.
2. [Time, Clocks, and the Ordering of Events](https://lamport.azurewebsites.net/pubs/time-clocks.pdf) — short, and older than most programming languages you use.
3. [Life beyond Distributed Transactions](https://www.cidrdb.org/cidr2005/papers/P12.pdf) — how to build without a transaction over everything.
4. [Dynamo](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) — read it as a list of decisions, and ask which you'd make differently today.
5. [The Tail at Scale](https://research.google/pubs/the-tail-at-scale/) — why the slowest one decides.
6. [Raft](https://raft.github.io/raft.pdf) — again, now that you've built it.
7. [Simple Testing Can Prevent Most Critical Failures](https://www.usenix.org/system/files/conference/osdi14/osdi14-paper-yuan.pdf) — the study from above.
8. [Spanner](https://research.google.com/archive/spanner-osdi2012.pdf) — what you can do if you *know* how wrong your clock is.
9. [Metastable Failures in Distributed Systems](https://sigops.org/s/conferences/hotos/2021/papers/hotos21-s11-bronson.pdf) — a short paper that belongs to [Chapter 6](./06-incidents-across-systems.md).
10. [FoundationDB](https://www.foundationdb.org/files/fdb-paper.pdf) — pay attention to how it was *tested*.
11. [Delta Lake](https://www.vldb.org/pvldb/vol13/p3411-armbrust.pdf) — a database on top of an object store, which many new systems are.
12. One that you choose yourself, from the references of the eleven others.

### For a change

- [Jepsen's analyses](https://jepsen.io/analyses): what databases promise and what they do. Always pleasant to read, except for the vendor.
- [Amazon's Builders' Library](https://aws.amazon.com/builders-library/): from people who've operated it.
- [The collection of incident reports](https://github.com/danluu/post-mortems) for the weekly 20 minutes.
- [MIT's course on distributed systems](https://pdos.csail.mit.edu/6.824/), with tasks in Go, and [Gossip Glomers](https://fly.io/dist-sys/), a series of small tasks that are checked automatically.
- [Learn TLA+](https://learntla.com/): if you liked `cardlab` in [Chapter 3](./03-design-review.md), this is the grown-up version.
- [How Complex Systems Fail](https://how.complexsystems.fail/): 18 points. Read it once a year, preferably after an incident.

## A paper in three passes

Papers aren't written to be read from front to back.

1. **Ten minutes.** Title, abstract, headings, figures, conclusion. Afterwards: what's the problem, and what's new? If you don't care about it, stop. That's a result.
2. **An hour.** Read it without the proofs. Mark what you don't understand, and go on. Afterwards: explain it to somebody in three sentences.
3. **Only if you need it.** Work as if you had to build it. At every step, ask why it isn't simpler. The interesting things are often in the part "lessons" or "limitations", at the end.

Then the same question as with everything in this book: **which measurement would have proven them wrong, and did they do it?** Look at what they compare themselves with, on which machine, and what's missing in the table.

## New technology

Every few months, somebody will ask: "Shall we use X?" [Graduation](../00-orientation/06-graduation.md) names what you can do now: place something unknown within an hour. Six questions, and they're the same for everything:

1. Which problem does it solve, and *do we have it*?
2. What does it have to do inside? There's no way around a disk, a network and a majority.
3. What does it give up? Every advantage has been paid for with something.
4. What happens if it's killed, slow, or full?
5. Who repairs it at night?
6. How do we get out again?

If question 3 has no answer in its documentation, that's an answer.

## Passing it on

You notice what you've really understood when you explain it. Three things work even in a small team:

- **An hour per month with an incident of others.** One person knows the report and plays it, and the rest ask. That's assessment 5, with coffee.
- **Half pages in a shared place.** After every search in somebody else's code. The next person will be grateful, and it's often you.
- **Predict together.** Before every load test and every migration, everybody writes down a number. Nobody laughs at wrong ones. That one rule changes a team more than any tool.

## The map

The [knowledge map](../00-orientation/08-knowledge-map.md) isn't finished when everything is marked. Three rules keep it alive:

- **Mark with a date.** What's older than a year becomes a question again.
- **Add lines of your own.** What you meet at work and don't find in it belongs in it.
- **Delete, too.** If you'll never need something, cross it out. A map with everything on it shows no way.

The [checklist](../00-orientation/09-engineering-checklist.md) grows in the same way. The best new line comes out of an incident, on the same day.

## Experiment

Today, write a letter to yourself, to be opened in a year. Three predictions: which part of your system will cause the worst incident? Which technology that everybody's talking about now will be forgotten? What will you be able to do that you can't do today? Put it into your calendar.

## Exercises

1. Choose the first paper and the date. Now, not later.
2. Take a technology that your team is discussing, and answer the six questions in 60 minutes.
3. Go back to the [first chapter](../01-engineering-foundations/01-reasoning-over-tools.md) of this book and read it again. What do you see in it now that you didn't see then?

There's no solution for these.

## Common misconceptions

- **"I have to keep up with everything."** Most news is a new product for an old problem. You know the old problem.
- **"Experts know the answer."** They know sooner that they don't have it, and what to try.
- **"Now I need a certificate."** A repository with measurements and an honest list of mistakes says more.

## What breaks this approach?

- **Too much at once.** Ten good intentions last two weeks. Take one.
- **Only reading.** If a quarter goes by without anything that you've run, the rhythm is broken.
- **Alone.** Curiosity lasts longer in company.

## Interview perspective

"How do you stay up to date?" Weak: a list of websites. Strong: one example from the last month, with what you'd expected and what you learned. If you've kept your one line per week, you only have to open it.

## Solution to the prediction

(a) 92%, so "about 90%". (b) Something else, for now: how your own programs handle errors that they notice. That's less exciting than consensus, and closer to your next incident.

## Summary

- Details fade. Questions stay, if you use them.
- Six hours per month, and the weekly 20 minutes are the most important.
- One paper per month, in three passes.
- Six questions for everything new.
- Mark, date, add, delete: then the map lives.

---

This book began with a chapter called "Reasoning over tools". It has tried not to ask you for belief: most of its numbers come from programs that you can run, and some of the predictions in it were wrong. Do it the same way. Predict, try it, write down what surprised you, and tell others how they can check it.

Then go and break something. In a test environment.

## Further reading

It's all above. If you only take one: [End-to-End Arguments in System Design](https://web.mit.edu/Saltzer/www/publications/endtoend/endtoend.pdf) (type: paper, 1984).
