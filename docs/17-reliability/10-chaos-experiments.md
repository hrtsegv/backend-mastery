---
title: "Everybody was sure that the shop can do without its cache"
sidebar_label: Chaos experiments
description: "Six faults in a small real shop, each with a prediction. Four predictions were wrong, and one repair turned out not to be possible. How to ask a system a question: normal state, hypothesis, small radius, abort condition. And what comes before the chaos."
---

# Everybody was sure that the shop can do without its cache

*This story is constructed. The numbers are measured below.*

"What happens if the cache fails?" – "Then we read from the database. It's a bit slower." Everybody in the room nods. It's in the design document, and in the code there's an `if` for it.

Then somebody asks: "Has anybody ever tried it?"

:::tip[Predict first]
A shop page shows 12 products. Each is looked up in the cache, one after the other, and if it's not there, in the database (10 ms, at most 8 queries at the same time). 80 pages per second, 95% of the lookups are hits. Normal means: complete within 300 ms. Which share of the pages is normal if (a) the cache is gone, (b) the cache is only 30 ms slower? Write down both numbers.
:::

## Six questions

`chaoslab` starts this shop as real servers. Between the shop and the cache, the database and the review service, there's a small proxy that can misbehave: refuse, stay silent, or answer later. Each fault lasts two seconds. The team's predictions were all "nearly 100%":

| Fault | Pages normal, during | Median | One second after |
|---|---:|---:|---:|
| Reviews refuse connections | 100% | 12 ms | 100% |
| Reviews are silent | 100% | 101 ms | 100% |
| **Cache 30 ms slower** | **13%** | 370 ms | 100% |
| **Cache refuses connections** | **12%** | 712 ms | 100% |
| **Cache is silent** | **9%** | 1,067 ms | 100% |
| **Database is silent** | **54%** | 22 ms | 100% |

The two at the top are right. Reviews have a timeout of 100 ms and may be missing ([Chapter 5](./05-breakers-and-bulkheads.md)). The others:

**30 ms are 360 ms.** 12 products, one after the other, each 30 ms later. Nobody had thought of the multiplication, because each lookup is "only" 30 ms. A cache in another zone, a busy network, and the shop is gone. No error in any log.

**"Then we read from the database" needs 12 times the queries.** 80 pages × 12 = 960 queries per second. The database can do 8 at a time, 10 ms each: 800. The `if` in the code works perfectly, and overloads the database.

**Silence is the worst.** Refusing takes a millisecond. Silence takes as long as the timeout, and there wasn't one.

A review would have been able to find all of this. But it didn't, because everybody nodded. That's the purpose of the experiments: **they find the difference between the system in your head and the real one.**

## Repair, and ask again

The repaired version asks the cache *once* for all 12 products, with a limit of 60 ms, and the database once for everything that's missing. At most 4 pages at a time may use the database because of a missing cache. The same six questions:

| Fault | Before | After the repair | Median now |
|---|---:|---:|---:|
| Reviews refuse connections | 100% | 100% | 1 ms |
| Reviews are silent | 100% | 100% | 101 ms |
| Cache 30 ms slower | 13% | **100%** | 32 ms |
| Cache refuses connections | 12% | **100%** | 21 ms |
| Cache is silent | 9% | **100%** | 72 ms |
| **Database is silent** | 54% | **57%** | 170 ms |

Three are repaired. The last one isn't, and it can't be, not in this way: with 12 products and 95% hits, 0.95¹² = 54% of the pages find everything in the cache. The others *need* the database.

I had hoped for a better number. In a first version of this program, there was one, 96%, and it was wrong: the cache's one answer for 12 products had the same hit rate as that for a single product. The number looked so good that I calculated it by hand. Do the same with your experiments: **a surprisingly good result is also a surprise.**

What's left is a decision about the product. Show an expired price from the cache, marked as such? Show 11 of 12 products? Or accept it? That's a good result for an experiment too: you know now which failure really hurts, and that the replica of this database is worth its money.

## How to ask a question

An experiment isn't "let's break something". Five lines, written *before*:

```text
Normal:      at least 99% of the pages complete within 300 ms
             (the indicator from Chapter 1)
Hypothesis:  if the cache is silent for 30 s, it stays above 99%,
             because there's a limit of 60 ms
Radius:      5% of the users, one zone, Tuesday 10:30,
             both teams at the table
Stop if:     more than 3 broken pages among the 5%,
             or below 98% in total. By itself
Way back:    `chaos stop`, takes 1 s. Tried out before the start
```

The [principles](https://principlesofchaos.org/) behind it come from Netflix. Three points decide whether it's an experiment or an accident:

**Measure what users notice**, and not whether the fault has arrived. "The cache is down, and the alert has fired" isn't a result.

**Begin small.** The third part of the lab asks the same question three times, with a cache that's silent for 5 seconds:

| | Broken pages | Over after |
|---|---:|---:|
| All users | 365 | 5.0 s |
| 5% of the users | 24 | 5.0 s |
| 5%, and stop after 3 broken pages | **4** | **1.7 s** |

All three give the same answer: "no, it doesn't work". The first one costs 90 times as much as the last.

But there's a trap. With 5%, the database gets only 5% of the additional load. So the small experiment would *not* have found the overload of the database, only the missing timeout. Faults that arise through load only show up at full size. For these, you need a test environment with artificial load, or you go up in steps: 5, 25, 100%.

**The abort condition is a machine.** A person looks at the graph after ten seconds, and discusses for a minute.

## Where do the questions come from?

A tool that switches off random servers is well known, and it answers just one question: do we survive the loss of a server? You already know more interesting ones:

1. **From the design:** each `~soft` line in the [file from Chapter 3](./03-failure-domains.md#finding-what-isnt-in-the-picture) is a claim. Try it.
2. **From old incidents:** would it happen again? That's the only real proof that a measure works.
3. **From the reviews:** each sentence with "then it simply…".
4. **From the settings:** each timeout, each limit, each breaker. Has it ever fired?

Begin with *slow* and *silent*, and not with *gone*. Gone is the fault that everybody has thought of.

| Fault | How, without a tool |
|---|---|
| refuse, silent, slow | a proxy like [`internal/fault`](#experiment) (150 lines), or `toxiproxy` |
| the network: delay, loss | `tc qdisc add dev eth0 root netem delay 100ms` ([Module 3](../03-networking/index.md)) |
| server gone | `kill -9`, not `kill` |
| server frozen | `kill -STOP`: connections remain open, nobody answers |
| disk full | `fallocate -l 50G /data/ballast` |
| wrong answers | a proxy that returns a 200 with an empty body |

`kill -STOP` is my favorite. Hardly any system is prepared for a server that's still there and says nothing.

## First the simple things

An [investigation of 198 failures](https://www.usenix.org/conference/osdi14/technical-sessions/presentation/yuan) in five large distributed systems (Cassandra, HBase, HDFS, MapReduce, Redis) gives a sober picture. Almost all could be reproduced with three nodes or fewer. And most of the catastrophic ones could have been prevented by simple tests of the *error handling*: code that ignores an error, or contains only a comment such as `TODO`.

So the order is:

1. **Test each error branch** in a normal unit test. It costs seconds and nobody is awake for it.
2. **The proxy in the integration test**, for each dependency: refuse, silent, slow. Runs with each change.
3. **An experiment in the test environment**, with load.
4. **In production**, small. For what only exists there: real data, real settings, real traffic, real people.

Whoever starts with step 4 finds in production, with real customers, what a unit test would have found.

And if you already *know* that something will break, don't do an experiment. Repair it. An experiment is for things that you're convinced of.

## What breaks this design?

- **No budget left.** If the error budget is empty, no experiments with real users ([Chapter 2](./02-error-budgets.md)). If a lot is left, that's exactly what it's for.
- **The fault doesn't go away.** The proxy has crashed and doesn't pass anything on any more. Practice the way back first, and limit each fault in time, by itself.
- **Data.** An experiment that aborts writes can leave behind half-finished orders. Begin with reading paths.
- **It becomes a ritual.** The same server is switched off every Tuesday, and it works every Tuesday. Then it's a test. Automate it, and look for a new question.
- **Findings without consequences.** Four wrong predictions and no ticket: then it was a show.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/chaoslab       # half a minute
```

1. Before you change anything: write down your hypothesis for `Fault{Rate: 500}` at the cache (the connection only carries 500 bytes per second), for both versions. Add it.
2. In the first version, repair only *one* thing: a timeout of 60 ms per lookup. Predict the row "silent".
3. Take `internal/fault` into a project of your own and ask the question that worries you the most.

## Exercises

1. **Design.** Write three experiments for P2.7 (job queue) with all five lines. At least one of them must have a hypothesis that you're really *sure* of.
2. **Calculation.** A page asks 20 services at the same time, and each is slower than 300 ms with a probability of 1%. How many pages are "normal"? What does that mean for the definition of normal in your experiment?
3. **Decision.** The head of the department forbids experiments in production. Which arguments do they have, which do you have, and what do you suggest?
4. **Debugging.** During an experiment (cache silent, 5% of the users), the errors rise for *all* users. The experiment is aborted, and it gets better. Name two ways in which the 5% can have an effect on the rest.

## Common misconceptions

- **"Chaos" means at random.** It's a precise question with an expected answer.
- **"We have to do it in production."** Only for what can't be found anywhere else.
- **"The experiment has failed."** If the hypothesis was wrong, it was a success. You learned it on a Tuesday morning and not on a Saturday night.
- **"The fallback exists, it's in the code."** It's a hypothesis in the code.

## Interview perspective

"How do you know that your system survives the failure of X?" The honest answer has three levels: it's in the design, there's a test for it, we did it last month. Say which level applies. If you suggest an experiment, name the hypothesis, the radius and the abort condition without being asked, because this distinguishes it from vandalism. A good story contains a prediction that was *wrong*.

## Solution to the prediction

**(a) 12%, and (b) 13%.** Without the cache, the shop needs 960 queries per second, and the database can do 800. With the slower cache, 12 × 30 = 360 ms are added, and that's more than the 300 ms. So a cache that's a bit slower is just as bad as one that doesn't exist, and no error appears anywhere.

## Summary

An experiment compares the system in your head with the real one. Write down beforehand: normal state, hypothesis, radius, abort condition, way back. Begin with "slow" and "silent". The questions come from soft dependencies, old incidents and settings that have never fired. Test error branches first with normal tests, then with a proxy, and only then in production, small. What only breaks under load isn't found by a small experiment.

## Further reading

- [Principles of Chaos Engineering](https://principlesofchaos.org/) — (type: article). One page.
- [Simple Testing Can Prevent Most Critical Failures](https://www.usenix.org/conference/osdi14/technical-sessions/presentation/yuan) — Ding Yuan and others, OSDI 2014 (type: paper). 198 failures and what they have in common. Read section 4 and then search your code for ignored errors.
- [Toxiproxy](https://github.com/Shopify/toxiproxy) — Shopify (type: source code). The large brother of `internal/fault`, in Go.
