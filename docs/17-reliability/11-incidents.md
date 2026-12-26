---
title: "They found the cause after 50 minutes. The way back would have taken 7"
sidebar_label: Incidents and postmortems
description: "What to do in the first 20 minutes: undo first, understand later, with a simulation of 20,000 incidents and a game to play yourself. Who does what, what you write to customers, and how a report prevents the next incident instead of finding somebody to blame."
---

# They found the cause after 50 minutes. The way back would have taken 7

*This story is constructed. The numbers are from a simulation with stated assumptions.*

14:07, payments fail. Six good engineers are in the call. Somebody suspects the database, somebody else the new library. They read logs and form theories. At 14:57, one of them has it: a rounding error in the deployment of 13:53, which only occurs with amounts above 1,000. Everybody's relieved. Then the deployment is rolled back. That takes seven minutes.

It could have been rolled back at 14:10. They *knew* that there had been a deployment. But nobody had *proof* that it was the cause.

:::tip[Predict first]
Two strategies: (A) first understand the cause, then repair precisely. (B) first undo the last change on suspicion, and if that doesn't help, look at what stands out in the dashboard. How do the median durations compare? And in what share of the incidents is the cause known with (B) at the moment when the errors stop?
:::

## Undo first, understand later

`incidentlab` plays 20,000 incidents. 70% come from a change of your own, as in [Google's experience](https://sre.google/sre-book/introduction/). Finding the cause takes 40 minutes (median), a rollback 7. The assumptions are in the program **[Approximation]**:

| Strategy | Median | 9 of 10 within | Damage | Cause known |
|---|---:|---:|---:|---:|
| Understand first, then repair | 48 min | 94 min | 30 min | 100% |
| **Undo first**, then the dashboard | **10 min** | 41 min | 9 min | **12%** |
| The same, after: shed load, call help, tell people | 18 min | 37 min | **8 min** | 12% |

(Damage: minutes × share of the users that are affected.)

**In 88% of the cases, it was over before anybody knew why.** That feels unprofessional, and it's right. The incident is there for the users, and not for our curiosity. The cause can still be found tomorrow, in peace, and with everything that you've saved.

The third row costs 8 minutes at the beginning and is nevertheless slightly better in the damage and in the bad cases. If it's quickly over, calling somebody was unnecessary. If it isn't, somebody is already there.

So there are two different questions, and in the first 20 minutes, only the first one counts:

1. **What makes it stop hurting?** Roll back, switch off, move away, let in less, restart.
2. **Why did it happen?** Later.

### Seven levers

Which of these can you use *today*, within five minutes, without asking anybody?

| Lever | Helps with | Beware |
|---|---|---|
| Roll back the last deployment | the most common case | if the database schema has changed, the old version may not fit any more |
| Undo the last setting, switch off a flag | the second most common | is there a list of who changed what, and when? |
| Take traffic away from a zone or server | hardware, network | do the others have reserves? ([Chapter 7](./07-cascades.md)) |
| Let in less at the edge | overload of any kind | everybody notices it |
| Leave out a feature | a sick dependency | the switch has to exist already ([Chapter 5](./05-breakers-and-bulkheads.md#what-may-be-missing)) |
| Restart | memory leaks, stuck states | save the evidence *first*. One instance is enough ([Module 15](../15-observability/09-debugging-distributed-systems.md)) |
| More capacity | real growth | makes some things worse ([Chapter 7](./07-cascades.md)) |

If something is getting worse because of data (wrong amounts, deleted rows), then *stopping* is better than continuing with errors. An outage is over when it's over. Wrong data stays.

## Who does what

With one person, everything's in one head. From the third person on, two people restart the same server, and nobody answers the customers. What has proven itself is a [structure from the fire service](https://sre.google/workbook/incident-response/). Three tasks, and they may be one person at the beginning:

- **The lead** decides and distributes, and touches *nothing*. Has the overview, asks "what do we know, what are we doing, until when?" That doesn't have to be the most experienced one. They're needed elsewhere.
- **The hands** carry out. *Only* they change anything in the system, and they say beforehand what they're going to do.
- **The voice** writes to customers, support and management. It keeps everybody else away from the hands.

And everything is written down in one place, with times. Not for the report later, but for whoever joins at 14:30 and would otherwise have to ask six people:

```text
14:07 Alert: payments 38% errors
      Lead: Mira. Hands: Tom. Voice: open
14:09 Known: only POST /payments, all zones
      Deployments: 13:53 payments
14:10 DECISION Mira: roll back 13:53 on suspicion. Tom starts
      Next look 14:18
14:12 Voice: Ada. First message is out. Next one 14:40
14:17 Rolled back. Errors 38% → 2% → 0.1%
14:30 Stable for 13 min. Lead ends the incident
      Report: Tom, until Friday
```

**Declare it early.** If you're wondering whether this is an incident, then it is one. Ending one after ten minutes costs nothing.

**Hand it over loudly.** After about four hours, the lead changes: "Ada, you have the lead now." – "I have the lead."

### What you write to the outside

The first message goes out within 15 minutes, even if you know nothing. Four sentences:

> Since 14:07, about one in three payments has failed. Orders and accounts aren't affected, and no payment is charged twice. We're working on it, and are currently rolling back a change. The next message comes at 14:40, or earlier if anything changes.

What's affected, *what isn't*, what's being done, when the next message comes. No cause that you don't know for sure, no "only a few users", and no promise of when it'll be over. And keep the 14:40, even if there's nothing new.

The status page must not depend on the system that it's reporting on ([Chapter 3](./03-failure-domains.md#four-real-ones)).

## Afterwards: what does the report have to do?

A postmortem has one purpose: that the next incident is shorter, smaller or doesn't happen. It doesn't clear up who was at fault.

That isn't kindness, but usefulness. If somebody is punished for typing the wrong command, then the next person doesn't say that they've typed it. You lose exactly the information that you need. And *somebody else* will type it, because the command is still there.

**"Human error" is where the analysis begins.** Why was the wrong command possible? Why did it look right at that moment? At GitLab ([Chapter 8](./08-backups.md#it-has-happened)), an engineer deleted a directory on the wrong server. It was late, the replication was broken, and both servers looked the same in the terminal. The report names this, and not a person who should've been more careful.

**There's no single root cause.** For an outage, several things usually have to come together, and each one alone is harmless. The method of the "five whys" leads you along a single chain, and you stop where you'd suspected it. Ask in width instead:

| Question | In the case above | Measure |
|---|---|---|
| Why did it *happen*? | rounding above 1,000, no test with it | a test with amounts at the limits |
| Why did it reach *so many*? | everybody got the new version at once | first 5% for an hour |
| Why did it take so long to *notice*? | 14 min: the alert waits for 5% over all requests | an indicator just for payments ([Chapter 1](./01-what-do-you-promise.md)) |
| Why did it take so long to *end*? | nobody was sure if they may roll back | the rule: a deployment in the last hour is rolled back without asking |
| What went *well*, by luck? | it was in the afternoon and not at night | |

The first line is the one that everybody writes. The third and fourth lines would also have helped with *any other* bug. As a rule, they're worth more.

**Three measures that will be done** are better than fifteen that aren't. Each needs one name, one date, and a place in the normal planning. "Be more careful", "improve the documentation" and "add monitoring" aren't measures. The proof that one works is the experiment from the [previous chapter](./10-chaos-experiments.md): trigger the same fault again.

### Repair this report

Attempt it before you look at the solution. What's wrong here, and which questions are missing?

> **Outage on March 3.** At 9:40, a colleague accidentally deployed a wrong setting for the cache (TTL 6 instead of 600). The database was overloaded. At 11:05, the setting was corrected. *Root cause:* human error. *Measures:* 1. Colleagues are reminded to be more careful. 2. Add more monitoring. 3. Rewrite the cache layer.

<details>
<summary>One possible solution</summary>

- **No effect on users.** How many, what did they see, how much of the budget?
- **"Accidentally" and "human error"** end the thinking. Why does the system accept 6? (No limits for settings.) Did it look different from 600 in the review? (No unit: `ttl: 6` would be right in minutes.)
- **85 minutes without a word.** When was it noticed, by whom, what was tried? That's where the largest part of the damage is. Going back would've taken a minute.
- **Why everybody at once?** Settings without steps ([Chapter 3](./03-failure-domains.md#data-is-a-deployment)).
- **Why does the database fail if the cache is missing?** That's the hypothesis for the next experiment.
- **Measures:** 1 doesn't do anything. 2 isn't defined. 3 is a project for a quarter and wouldn't have prevented this. Better: a lower limit of 60 s for the TTL, with a unit in the name (one day). Settings go to one instance first (a week). The list of the last changes is the first link in every alert (an hour). Each with a name and a date.

</details>

## What breaks this design?

- **Rolling back isn't possible.** Then the most important lever is missing, and you should know this beforehand. Try it out once a month, on a normal day.
- **The rollback hides the bug.** It's over, and nobody looks for the cause any more. The report has a date, and until then the new version stays locked.
- **The wrong thing was undone,** and now there are two changes. Write down each step, and take it back if it hasn't helped. One change at a time.
- **Everybody follows the first theory.** After 15 minutes without progress, the lead asks: "What speaks *against* it?"
- **The same people every time.** Then the knowledge goes with them when they leave.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/incidentlab -play      # you're on call
go run ./17-reliability/incidentlab            # 20,000 incidents
```

1. Play five times. Write down your damage each time. Do you follow a strategy, or your curiosity?
2. In the program, set the share of your own changes to 30% instead of 70%. Which strategy is now better?
3. What if a rollback takes 45 minutes instead of 7? What does this say about the value of a fast deployment system?

## Exercises

1. **Writing.** Write the report for the last incident that you experienced, with the five lines of the table. Which line was missing at the time?
2. **Practice.** One person thinks up an incident and answers questions ("what does the dashboard show?"), and the others work on it with the real tools, but change nothing. 45 minutes. Afterwards: which access was missing, which link was dead?
3. **Reading.** Read the report on the [AWS disruption of October 2025](https://aws.amazon.com/message/101925/). Fill in the five lines. Which of the measures would help even with a completely different trigger?
4. **Decision.** At 2:20, the error rate is at 0.8%, and the goal is 99.9%. The last deployment was yesterday at 16:00. Do you wake somebody up? Do you roll back? Justify it with the budget.

## Common misconceptions

- **"We have to understand it first, or we make it worse."** A rollback leads to a state that worked an hour ago. It's one of the few steps that you *do* understand.
- **"The most experienced one leads."** They're needed as the hands. Leading is a different skill, and it can be practiced.
- **"Blameless means without consequences."** The consequences are the measures. They hit the system, and not the person.
- **"We don't write reports about near misses."** They're the cheapest ones that you can get.

## Interview perspective

"Tell me about an incident" is asked in nearly every interview for senior positions. Tell it in this order: what did users notice, what did you do *first*, what was the cause, what's different today. If you begin with the interesting technical cause, the interviewer will ask why it took 50 minutes. Name your own part without being asked, and name a measure that would also have helped with a different bug. "We were more careful afterwards" is the answer they're waiting for, to reject you.

## Solution to the prediction

**48 minutes against 10** (median). The cause is known in only **12%** of the cases when the errors stop with strategy B. The numbers come from assumptions, but the relation is robust as long as most incidents come from your own changes, and going back is much quicker than understanding. If one of the two doesn't apply to you, that's the first thing to work on.

## Summary

First end the damage, then look for the cause. The most important lever is the way back from the last change, so it has to be fast, practiced and allowed without asking. From three people on, separate leading, doing and speaking, and write everything down with times. Tell the customers early what's affected and when you'll write again. In the report, ask not only why it happened, but also why it hit so many, was noticed so late and took so long. These answers help with the next bug too, which will be a different one.

## Further reading

- [Incident Response](https://sre.google/workbook/incident-response/) — Google, The SRE Workbook (type: book). Roles, with a good and a bad example.
- [Postmortem Culture: Learning from Failure](https://sre.google/sre-book/postmortem-culture/) — John Lunney, Sue Lueder, Site Reliability Engineering (type: book). With a complete example in the appendix.
- [How Complex Systems Fail](https://how.complexsystems.fail/) — Richard Cook (type: article). 18 short theses by a doctor. Number 7 is about the "root cause".
