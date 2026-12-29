---
title: "They stopped the cause, and nothing got better"
sidebar_label: "Incidents across systems"
description: "Incidents that cross several systems: trigger, weak spot, amplifier and loop, why removing the cause often doesn't help, how to search without knowing everything, and how to come back slowly, with Slack's outage of February 22, 2022 and a simulation of its form."
---

# They stopped the cause, and nothing got better

This story is true. [Slack described it](https://slack.engineering/slacks-incident-on-2-22-22/) in detail.

On February 22, 2022, just after 6 a.m. Pacific time, many people can't connect to Slack. A part of the database is overloaded. Why? Nobody knows at first.

At that time, a maintenance job is running: the agent of the *service discovery* is being updated, on a quarter of the servers. Two quarters were done the week before, without any problem. The team pauses the job early, although nobody suspects it yet.

**It was the cause. And pausing it changed nothing.**

Here is the chain, in four systems:

1. An agent restarts, so its server briefly leaves the list. If it's a *cache server*, a spare one takes its place. The spare one is empty.
2. So with each restart, a piece of the cache is lost, and the hit rate falls.
3. One query is harmless with a full cache. Without it, it goes to *every* part of the database. The database is overloaded.
4. Queries run into their timeout. So their results never reach the cache. So the cache stays empty.

Step 4 feeds itself. It doesn't need step 1 any more.

This chapter is about such incidents. [Module 17](../17-reliability/11-incidents.md) covers the roles, the first minutes and the report. Here, it's about **finding your way through several systems, and out of them again**.

:::tip[Predict first]
In a simulation of this form, the database is stuck: 19% of the requests are answered, and the maintenance is long over. (a) Which of these help: clients stop repeating, the database is restarted, the database becomes twice as fast? (b) You let in only 10% of the users for 30 seconds, and then everybody. Does that heal it? (c) Which *single number* in the settings could have prevented all of it?
:::

## Four roles

People ask for "the root cause" as if there were one. In an incident across systems, there are four roles, and they need different answers:

| Role | In Slack's case | What to do |
|---|---|---|
| **Trigger** | the agents restart | stop it, but don't expect much |
| **Weak spot** | an expensive query behind a cache | repair it in the following weeks |
| **Amplifier** | retries, the busiest hour | turn it down |
| **Loop** | timeouts keep the cache empty | **break it: this is the way out** |

The weak spot had been there for a long time. The trigger was harmless twice. What was new was the *combination*, together with the peak of the day. That's why "but we did the same thing last week" proves nothing.

And note what didn't fail: Slack writes that the program that replaces cache servers was better than the one before it. It worked *faster*, and so the cache changed more quickly.

**The question that finds the loop:** "If I remove the trigger now, what keeps it going?" If you have an answer, the trigger isn't your way out any more. [Module 10](../10-scalability/11-metastable-failures.md) explains such states.

## The same form in a simulation

`chainlab` is a small model: ten cache servers, 20,000 keys, and a database for 250 queries per second. A rollout replaces one cache server every 8 seconds. If a query takes longer than a second, its caller is gone, but the database finishes it anyway. Clients repeat twice.

| Traffic | Lowest hit rate | Answered, worst 10 s | At the end |
|---:|---:|---:|---:|
| 1,000/s | 76% | 99% | 100% |
| 2,400/s | 7% | 18% | **19%** |

The same rollout. On an ordinary day, nobody notices anything. At the peak, it never ends:

| Time | Hit rate | Answered | Queries/s | For nobody |
|---:|---:|---:|---:|---:|
| 50 s | 100% | 100% | 0 | 0% |
| 60 s | 92% | 99% | 172 | 0% |
| 70 s | 90% | 99% | 229 | 5% |
| 80 s | 65% | 83% | 250 | **100%** |
| 100 s | 31% | 57% | 250 | 100% |
| 130 s | 8% | 21% | 250 | 100% |
| 1,190 s | 7% | 19% | 250 | 100% |

The rollout begins at 60 seconds and ends at 132. Look at the last column. The database works at full speed until the end, and **all of its work is for callers that have already left.** On a dashboard, it looks busy. And at 70 seconds, nearly everything still looks normal: 99% are answered. Ten seconds later, no query arrives in time any more.

*(A simulation with virtual time and a fixed seed. It shows the form and not Slack's numbers. "Answered" is higher than the hit rate because each request has three chances.)*

### What helps?

At 240 seconds, somebody intervenes:

| Action | Well again after |
|---|---|
| nothing, the rollout is over | never |
| clients stop repeating | never |
| restart the database, with an empty queue | never |
| a database that's twice as fast | never |
| 10% for 30 s, then everybody | never |
| 5%, then +20% per minute | never |
| **the same, and clients don't repeat** | **280 s** |
| **a query that's 10 times cheaper** | **at once** |

Four of the usual reflexes don't help. And even the careful return fails if the clients keep repeating.

Slack found the same two ways out. They let in fewer clients, and they changed the query so that it only read what was missing. Their first attempt at letting in more was too much, and they had to go back and take smaller steps.

**Coming back is a phase of its own.** Its rule: *open further only while the number that keeps the loop alive gets better.* Here, that's the hit rate, not the number of errors.

## Finding your way through

You can't know all the systems. You need a way to divide the search. Three tools do most of the work.

### 1. Changes, from all teams, on one time line

In most incidents, something was changed. The person who changed it often doesn't know that it matters, as in Slack's case. So don't ask "did *we* change something?". Write down everything of the last 24 hours, *including* what "has nothing to do with it": other teams' rollouts, flags, certificates, migrations, a customer's campaign, the time of day.

### 2. Who waits for whom?

Draw arrows for "waits for", and go along them to the end. The pain is at the beginning of the chain, and the cause is usually further along. One question per system, with an answer in two minutes:

| System | The first question |
|---|---|
| Gateway | are requests *arriving* in a different number, or just taking longer? |
| Service | is it working (CPU), or waiting? For whom? |
| Connection pool | how many are waiting for a connection? |
| Cache | hit rate: now, and an hour ago? |
| Database | which query uses the most time in total, and since when? |
| Queue | is the oldest message getting older? |
| Network, names | is it one zone, one server, or everywhere? |
| Clients | how many of the requests are repeats? |

### 3. Observations against explanations

With three or more explanations in the room, make a table. A plus if the observation fits, a minus if it *contradicts* it:

| Observation | Traffic is higher | Database is broken | Cache is losing data |
|---|:-:|:-:|:-:|
| requests arriving: as usual | − | + | + |
| database: 100% busy | + | + | + |
| each single query: as fast as always | + | − | + |
| hit rate: from 100% to 65% | − | − | + |

**Only the minuses decide.** The second line fits everything, so it's worth nothing, and it's exactly the one that everybody talks about. Before you look for the next piece of evidence, ask: *which explanation would it rule out?*

## Practice: a queue at the ticket office

*Constructed.* A concert goes on sale at 10:00. At 10:20, half of the buyers see an error. You get these five observations:

```text
1  10:05  gateway: requests as planned for a sale, 3 times normal
2  10:06  payment provider: answers in 1.9 s instead of 0.3 s,
          and says "all fine" on its status page
3  10:08  service: CPU 15%, 400 of 400 connections to the
          database in use, 1,900 requests waiting for one
4  10:09  database: CPU 11%, 380 sessions "idle in transaction"
5  10:12  a colleague doubles the service from 10 to 20
          instances. The database now refuses connections
```

Before you go on: name the four roles. What do you do in the next five minutes?

<details>
<summary>Solution</summary>

**The chain:** the provider is slower. The service calls it
*inside* a database transaction ("idle in transaction" with 11%
CPU says so). Each transaction holds its connection for 2 s
instead of 0.3 s. So the connections run out, and everybody waits,
also people who only want to look at the seats.

- **Trigger:** the provider becomes slower. Perhaps because of
  your own sale.
- **Weak spot:** a call to somebody else inside a transaction.
- **Amplifier:** three times the traffic. At normal traffic, 400
  connections might have been enough even with 1.9 s.
- **Loop:** from the evidence, you can't prove one. Buyers who
  reload the page are the likely candidate. Ask for the share of
  repeats.

Doubling the service was the wrong direction. It added people who
wait, and not the thing that was missing, and now the database
has a problem too.

**The next five minutes:** undo the doubling. Limit how many
payments may run at once, for example to 100, and refuse the rest
quickly with an honest message. That gives the others their
connections back. Shorten the timeout to the provider. *Careful:*
a payment that ran into the timeout may have been made
(Module 13), so don't simply repeat it.

**In the following weeks:** the call moves out of the transaction.
An alarm on "idle in transaction". A sale is tested with a
provider that takes 2 s.

</details>

## Experiment

```bash
cd projects/labs
go run ./23-expert-practice/chainlab
```

1. Try `-peak 1400`, 1800 and 2400. For which of them does "10% for 30 s, then everybody" heal it? Why does it depend on how far the thing has gone?
2. Now the most important one. In `main.go`, `maxWaiting` is 1,000: so many queries may wait at the database. Set it to 200 and predict first.

<details>
<summary>What you'll see</summary>

1. Only for 1,400. There, the hit rate never fell below 57%, and
   with 2,400 it was 7%. So a short pause is enough to repair
   what's missing. The less has been lost, the simpler the means
   may be.
2. **The incident doesn't happen.** At 2,400/s, the worst ten
   seconds have 97% instead of 18%, and at the end it's 100%,
   without anybody doing anything.

   The reason is one division. 1,000 waiting queries at 250 per
   second are 4 seconds of waiting. The callers leave after one.
   So *every* query comes too late. With 200, it's 0.8 seconds:
   some are refused, and the others arrive, and fill the cache.

   **A queue must be shorter than the patience of those who wait
   in it.** Setting the timeout to 5 seconds has the same effect.
   Then, however, the users wait up to 4 seconds.

</details>

## Exercises

1. Take an incident of your own, or [one from this collection](https://github.com/danluu/post-mortems), and fill in the four roles. Which one does the report not mention?
2. Calculate for one of your services: the longest queue, divided by what's processed per second. Is it longer than the callers' timeout?
3. Write the measures for the simulated incident: one for each role. Which one would you do first, if you only got one?

<details>
<summary>Solutions</summary>

1. Usually the loop is missing, or it's hidden in a sentence such
   as "after that, recovery took another two hours". Two hours of
   *what*? And sometimes, the trigger is called the root cause, and
   the weak spot is only listed under "also".
2. For a connection pool: people waiting ÷ (connections ÷ time per
   use). If the result is above the timeout, then in an overload
   you'll work only for people who have left. Shorten the queue,
   or check on taking something out whether anybody still wants it
   (Module 10 shows that this alone isn't enough).
3. Trigger: replace cache servers only while the hit rate is
   above 95%, and stop automatically. Weak spot: make the query
   cheaper. Amplifier: a budget for repeats. Loop: a short queue at
   the database. I'd begin with the queue: it's one number, and it
   also helps against triggers that nobody has thought of. The
   query comes right after it.

</details>

## Common misconceptions

- **"We've found the cause, so it'll get better now."** Only if nothing keeps the state alive.
- **"It can't be that, we did it twice last week."** At another time of day, with another load.
- **"More servers can't hurt."** They can, if what's missing is behind them.
- **"The database is at 100%, so it's the database."** Ask who it's working for.

## What breaks this approach?

- **Too many people search in the same place.** Give each explanation to one person, with a time limit.
- **The tools depend on what's broken.** If the dashboard needs the same service discovery, you're blind. Know a way without it.
- **You restrict the wrong ones.** Letting fewer people in is a decision about *people*. Decide before the incident who comes first.
- **It looks healthy and isn't.** If you open fully too soon, you're back at the start. The first return should be slower than feels right.

## Interview perspective

"Tell me about your worst incident" is a question about how you think, not about drama. Weak: a story in which you find the bug at the end. Strong: the four roles in four sentences, then what you did *before* you knew the cause, and what you got wrong. With a hypothetical incident, say which explanation each question would rule out: "I'd like the hit rate, because if it hasn't changed, it isn't the cache." Follow-up: "You've stopped the rollout and it doesn't get better. What now?" Now you know the answer: look for the loop.

## Solution to the prediction

(a) None of the three. (b) No. After 30 seconds, the cache is still nearly empty, and everybody comes at once. (c) The length of the queue in front of the database. With 200 instead of 1,000, nothing gets stuck.

## Summary

- Trigger, weak spot, amplifier, loop: four roles, four different answers.
- If something keeps itself going, removing the trigger doesn't help. Break the loop.
- Put the changes of *all* teams on one time line.
- Only evidence that contradicts an explanation decides.
- Come back in steps, and watch the number that feeds the loop.
- Queues must be shorter than the patience of the callers.

The grand checkpoints of the stages contain more such incidents, with evidence and a rubric: [Stage 1](../03-networking/19-grand-checkpoint-stage-1.md) and [Stage 2](../06-go-production/17-grand-checkpoint-stage-2.md) are written, the others follow after this module.

## Further reading

- [Slack's Incident on 2-22-22](https://slack.engineering/slacks-incident-on-2-22-22/) — Laura Nolan and others, 2022 (type: incident report). One of the clearest descriptions of a loop.
- [Metastable Failures in Distributed Systems](https://sigops.org/s/conferences/hotos/2021/papers/hotos21-s11-bronson.pdf) — Bronson and others, 2021 (type: paper). Where the terms trigger and sustaining effect come from.
- [How Complex Systems Fail](https://how.complexsystems.fail/) — Richard Cook (type: essay). 18 short points. Why "the" root cause doesn't exist.
