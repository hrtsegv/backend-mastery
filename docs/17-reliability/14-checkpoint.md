---
title: "Checkpoint: 90 seconds of a slow database, and then nothing works any more"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 17: judge eight statements, get a service out of an incident that doesn't end by itself, decide about a release with an empty budget and a promised date, review five designs, and calculate six answers without a computer."
---

# Checkpoint: 90 seconds of a slow database, and then nothing works any more

Set aside 140 minutes. Part A is about single statements, Part B is an incident that you have to end and then prevent, Part C is a decision under pressure, Part D is a design review, and Part E is arithmetic. Write down your answers before you open a solution.

:::warning[Attempt first]
In Part B, predict the effect of each measure *with a reason*, before you look it up. In Part C, write the actual message that you'd send. "It depends" only counts if you say on what, and what follows from it.
:::

The numbers in Part B come from a simulation with the engine of [Chapter 7](./07-cascades.md). Names and the numbers of the other parts are constructed, and where they rest on measurements from this module, the solution says so.

## Part A: eight statements (25 minutes)

For each: what's wrong or missing, and what's the *one* question that brings it to light?

1. "Our availability was 99.97%. There was hardly a 5xx in the server logs, even on the Saturday when the customers complained."
2. "Since the budget is empty, we've stopped all releases. 90 changes are waiting, but quality comes first."
3. "Both databases are in different zones, so they can't fail together."
4. "The order service has three attempts of 10 seconds each. The gateway cuts off after 15 seconds, so nobody waits for too long."
5. "The circuit breaker opened during the disturbance, exactly as planned. The dependency has been fine for two hours. The breaker is probably just careful."
6. "The readiness check now also tests Redis, the database and the payment provider. So only servers that really work get requests."
7. "The backup job was green on all 365 days."
8. "In the experiment, we cut off 5% of the users from the cache. No problem. So we can survive a failure of the cache."

<details>
<summary>Solution to Part A</summary>

1. **Whoever doesn't get through isn't in the server's log.** Question: what does a measurement from *outside* say about this Saturday? Certificate, DNS and load balancer lie in front of it ([Chapter 1](./01-what-do-you-promise.md)).
2. **The changes are piling up**, and will be released together. Question: what's the team working on *instead*? If the answer is "on more changes", the stop makes it worse, in the model by a factor of three ([Chapter 2](./02-error-budgets.md)).
3. Question: **what do both need?** Keys, login, settings, the account, the same version ([Chapter 3](./03-failure-domains.md)).
4. **The third attempt starts after the gateway has left**, and does work for nobody. Question: how long can the order service take in total? More than 30 seconds ([Chapter 4](./04-timeouts-across-the-graph.md)).
5. **It's stuck in half-open.** The test call hangs, because it has no timeout. Question: what does the breaker say, `open` or `too many requests`? ([Chapter 5](./05-breakers-and-bulkheads.md#source-expedition-can-this-breaker-stay-open-for-ever))
6. **Three shared dependencies can now switch off all servers at once.** Question: what happens to requests that don't need the payment provider if it's gone for a minute? ([Chapter 6](./06-health-checks.md))
7. Question: **when was one last restored, and who looked at the newest row?** In the lab, six of six broken backups were green ([Chapter 8](./08-backups.md)).
8. **5% of the users are 5% of the additional load.** The experiment tests the code path, and not whether the database can carry everything. Question: how many queries per second arrive without the cache, and how many can it handle? ([Chapter 10](./10-chaos-experiments.md))

</details>

## Part B: 90 seconds (50 minutes)

A service for tickets. 1,200 requests per second, each needs one query to the database. At 14:02, another team built a new index on the same database server, and for 90 seconds, each query took six times as long. Then the index was finished. That was more than 6 minutes ago. The service is still down.

**1. The settings**, collected from four repositories:

```text
clients       timeout 1 s, 3 attempts, without a pause
service       12 instances with 20 workers each
              requests wait in a queue without a limit
              after a start, the cache is empty for 45 s:
              6 queries per request instead of 1
health check  every 5 s, 1 s for the answer
              waits in the same queue as the requests
              2 failures: no more requests
              3 failures: restart (20 to 30 s)
autoscaler    goal: 50% busy workers in the last minute
              at most 40 instances
database      32 queries at the same time
              15 ms each (90 ms during the disturbance)
              at most 400 connections
              each worker opens one at the start
```

**2. The course of events** (the disturbance lasts from second 120 to 210). Users, attempts and answers are per second. Instances: wanted / running / receiving requests. DB busy: of 32

| Second | Users | Attempts | Answered | Instances | DB busy | Conn. | Restarts |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 100 | 1,191 | 1,191 | 1,197 | 12 / 12 / 12 | 14 | 240 | 0 |
| 125 | 1,177 | 3,659 | **0** | 12 / 12 / 12 | 32 | 240 | 0 |
| 135 | 1,247 | 3,705 | 0 | 12 / 1 / 0 | 19 | 20 | 11 |
| 180 | 1,236 | 4,764 | 0 | 14 / 3 / 0 | 32 | 60 | 21 |
| 230 | 1,192 | 3,570 | 0 | 19 / 0 / 0 | 0 | 0 | 38 |
| 260 | 1,183 | 3,532 | 20 | 26 / 16 / 9 | 32 | 320 | 42 |
| 400 | 1,216 | 3,614 | 0 | 40 / 20 / 12 | 32 | 400 | 171 |
| 599 | 1,146 | 3,605 | 20 | 40 / 16 / 10 | 32 | 320 | 367 |

**3. From the call**

> "The database is at 100%, so it's too small." – "No, the index has been finished for a long time." – "We only have 16 of 40 instances. We need more." – "The autoscaler is already trying. They don't start." – "Then let the database accept more connections." – "Let's restart everything." – "That's what it's been doing for six minutes."

**Your tasks**

1. How many requests per second could the service answer *at most* during the disturbance, and how many right after a restart, with empty caches? What do you notice?
2. Describe the loop in at most six steps. Which four protective mechanisms are involved, and what does each of them do that's wrong?
3. It's second 600. Predict for each suggestion whether the service is back 15 minutes later:
   - (A) The autoscaler may start up to 80 instances.
   - (B) The database accepts 1,000 connections.
   - (C) At the edge, let in 20% of the users for 3 minutes, then slowly more.
   - (D) The same with 5%.
4. Calculate the largest share that you may let in at the edge, so that it recovers.
5. Now the redesign. Predict what each change *alone* would have achieved, during the disturbance and afterwards: (1) no retries, (2) checks have a door of their own, (3) at most 20 may wait per instance.
6. With (2) and (3) together, *nothing* is answered during the disturbance, although the database can manage some of it. Why? Calculate how many may wait per instance at most.
7. Write the message to the customers for second 600, and the first three lines of the log of the incident.

<details>
<summary>Solution to Part B</summary>

**1. Two numbers.** During the disturbance: 32 / 0.090 s = 355 queries per second, so **355 requests/s**, 30% of the load. After a restart: 32 / 0.015 s = 2,133 queries, but each request needs 6: again **355 requests/s**. (The factor is 6 both times.)

So *a restart has exactly the same effect as the disturbance.* The platform repeats the fault that it's trying to repair.

**2. The loop**

1. The queries become slow, the workers are occupied, the queues grow.
2. No request is finished within a second. The clients try three times: 1,200 become 3,600.
3. The health check waits in the same queue and also gets no answer. After 10 s, no more requests, after 15 s, a restart, for *healthy* instances.
4. The new ones begin with an empty cache, need six times as many queries, and get the load of all the missing ones.
5. The database is fully occupied, with queries for clients that have gone. Back to 1.
6. In addition, the autoscaler sees busy workers and orders up to 40 instances. 40 × 20 = 800 connections, and 400 are allowed. So 20 can start at most, and the others fail and are restarted again.

| Mechanism | Meant for | Does here |
|---|---|---|
| Retries | single lost requests | triple a permanent overload |
| Health check | sick instances | removes the busy ones |
| Restart | processes that hang | empties the caches |
| Autoscaler | more users | takes connections away from the instances that could work |

Each one is reasonable by itself. And after second 210, there's no fault any more. That's a [metastable state](../10-scalability/11-metastable-failures.md).

**3. The suggestions**

| | 15 minutes later | Why |
|---|---:|---|
| Do nothing | 2% | |
| (A) up to 80 instances | **1%** | the instances aren't what's missing. The database is |
| (B) 1,000 connections | **1%** | more queries at the same time, and still only 32 work. Each one waits longer |
| (C) let in 20% | **1%** | see 4 |
| (D) let in 5% | **100%** | |

**4. The share.** With empty caches, 355 requests/s are possible. As long as nothing works, each user makes three attempts. So at most 355 / 3 = 118 users per second may be let in: **10%**. With a reserve: 5%. 20% are 240 users with 720 attempts, twice what's possible, so it never begins to recover.

And why slowly afterwards? The caches need 45 seconds of quiet operation, and each step has to prove that it holds.

**5. The redesign**

| Change | During the disturbance | 5 min later |
|---|---:|---:|
| As it was | 0% | 1% |
| (1) no retries | 0% | **1%** |
| (2) checks with a door of their own | 0% | **0%** |
| (3) at most 20 waiting | 13% | **100%** |
| (2) + (3) | 0% | 100% |
| (2), and at most 5 waiting | 19% | 100% |
| (1) + (2), at most 5 waiting, no autoscaler | **27%** | 100% |

*Without retries*, 1,200 requests per second still arrive, and with empty caches, only 355 are possible. *Checks with their own door* prevent the restarts, but the queues have no end: all 12 instances work through old requests for clients that have gone. **Only the limit for the queue ends the loop**, because it makes sure that whatever is finished is also still needed.

If you'd predicted that the retries were the culprit: they contribute, but they aren't the *cause* here. That's the difference between this incident and the one in Module 10.

**6. Little's law.** 12 instances × (20 workers + 20 waiting) = 480 requests in the system. At 355 per second, each one stays for 480 / 355 = **1.35 s**. The clients leave after 1 s. So everything is finished, and everything too late.

For less than one second, there may be at most 355 in the system. 355 / 12 = 29 per instance, minus 20 workers: **at most 9 waiting**, and rather fewer. With 5, it's 300 / 355 = 0.85 s, and in the simulation, 27% are answered of the 30% that are possible at all.

(That (3) *alone* reaches 13% is an accident: the checks remove a few instances, and so there are fewer requests in the system.)

**7. Writing**

> Since 14:02, tickets can't be bought or displayed. Tickets that have already been bought remain valid, and no payments are lost. We know what's keeping the system down, and are starting it again step by step. From 14:15 on, some of you will be able to buy again, and all by about 14:25. The next message comes at 14:20.

Is the time a promise that you shouldn't make? Yes, strictly speaking. If you left it out, that's the more careful version. "We know the cause" would be wrong as long as you only suspect it.

```text
14:02 Alert: 0% answered. Lead: … Hands: … Voice: …
14:10 Known: DB was slow 14:02–14:03, now normal
      Attempts 3x, instances restart in a loop
14:12 DECISION: edge to 5% for 3 min, autoscaler fixed at 12
      Next look 14:15
```

**What belongs in the report.** One queue with a limit, checks with their own door, an upper limit for restarts per minute, a maximum for the autoscaler that fits the database (400 / 20 = 20, and not 40), and a test: once a month, the database becomes six times slower for 90 seconds in the test environment. The index that started it all comes last. The next trigger will be a different one.

You can run it yourself: `go run ./17-reliability/blackoutlab` in `projects/labs`, 10 seconds.

</details>

## Part C: the budget is empty, and the date is fixed (25 minutes)

You lead the team "checkout". The goal is 99.9% in 28 days. Today is Thursday, November 19. Yesterday evening, the budget became empty: 108% used.

| When | What | Used |
|---|---|---:|
| Nov 3 | faulty release, everybody, 11 min until it was rolled back | 27% |
| Nov 9 | payment provider disturbed, 45 min, half of the payments failed | 56% |
| Nov 18 | faulty release, everybody, 10 min | 25% |

The policy, signed in March: *"If the budget is empty, new features stop, and the team works on the causes. Allowed: security, repairs, changes that reduce risk. The head of product may allow an exception, in writing."*

"Buy now, pay later" is finished. It's been announced for November 26, the day before Black Friday, with advertising worth €80,000. It changes the payment path. Product expects €400,000 of additional revenue on the weekend. The message from the head of product:

> "The two bugs have been repaired, and we can't do anything about the provider. So the risk is gone, and we can go live on the 26th as planned, right?"

**Your tasks**

1. What's right in this message, and what isn't?
2. Name three options, with their price and their risk. Which one do you recommend?
3. What exactly do you do until the 26th? Name at most four things, sorted by what they save, using the table.
4. What are the conditions for switching it on, and for switching it off again?
5. Write the answer. At most 120 words.

<details>
<summary>Solution to Part C</summary>

**1. The message.** It's right that both bugs have been repaired. But "the risk is gone" isn't. The table doesn't contain two bugs. It contains **twice the same course of events**: a faulty release reaches *everybody*, and needs 10 minutes to be taken back. The next release has the same path, and the payment path is the most sensitive one. And the provider: you can't repair it, but whether half of the payments fail along with it is your own decision ([Chapter 5](./05-breakers-and-bulkheads.md#what-may-be-missing)). It's even the largest item.

**2. Options**

| | Price | Risk |
|---|---|---|
| (a) As planned, for everybody on the 26th | none at first | an outage on the most expensive day of the year, on a new path that has never seen load |
| (b) Postpone until December | the advertising, up to €400,000 | in December, it's the same discussion |
| (c) **Exception under conditions:** behind a switch, first 1%, then 10%, then everybody, only if the way there is safe by then | the other features stop. The team works on these conditions only | medium, and it's limited: at 1%, a complete failure of 10 minutes costs 0.25% of the budget and not 25% |

I recommend (c). The policy allows it: a switch and steps are "changes that reduce risk", and for the rest, there's the exception *in writing*. (b) is defensible, if the switch can't be finished by then. (a) isn't: it breaks the policy in the first case in which it hurts, and then it's worth nothing any more.

**3. Until the 26th**

1. **Releases go to 5% first, for 30 minutes.** Would have reduced 52% (Nov 3 and 18) to under 3%.
2. **A switch for the new path**, tried out, effective within a minute. Without a deployment.
3. **If the provider fails: accept the order, charge later**, up to a limit agreed on with finance. Saves most of the 56%, and helps with every later disturbance.
4. **A load test of the new path** at twice the load expected on Friday, with the new provider being *silent* once.

If there isn't enough time for all of it, 3 can wait, but not 1 and 2.

**4. Conditions**

- *On:* 1 and 2 have been proven by the 24th: the switch was used in production, and a release was stopped at 5%. Then 1% on the 24th, 10% on the 25th, everybody on the 26th in the *morning*, when everybody's there.
- *Off, automatically:* if the new path has more than 2% errors for 5 minutes, or the *old* one gets worse than 99.9%.
- *Not reached by the 24th:* it stays at 10%, or off. This has been agreed on *today*.

**5. The answer**

> We can make the date, but not as planned. Both bugs are repaired. But what made them expensive was that they reached everybody at once, and this is still the case. If that happens on Black Friday, 10 minutes cost us more than the feature brings.
>
> My suggestion: from today, we only work on three things: releases to 5% first, an off switch for Pay Later, a load test. If they're proven by Tuesday, we start with 1% on Tuesday, 10% on Wednesday, everybody on Thursday morning. If not, it stays at 10%.
>
> Everything else stops until then. This needs your exception in writing. Can you give it to me today?

What makes it good isn't the wording: it offers a way, names a date for the decision, and leaves the exception with the person who, according to the policy, has to take responsibility for it.

</details>

## Part D: five designs (20 minutes)

You're reviewing. What do you say, in two or three sentences?

**1.** *Liveness check for a queue worker:*

```go
func livez(w http.ResponseWriter, r *http.Request) {
	if time.Since(lastJobFinished.Load()) > 5*time.Minute {
		http.Error(w, "stuck", http.StatusInternalServerError)
	}
}
```

**2.** *Fallback:* "If the recommendations don't answer within 100 ms, we calculate them ourselves from the order history."

**3.** *Backup:* "Every night a snapshot in a second bucket, in another region. The service's own role writes and rotates it, so that we need no additional account."

**4.** *Experiment:* "On Friday at 16:00, we switch off a random database node in production and see what happens."

**5.** *Runbook:* "Alert `HighLatency`: 1. Check whether the system is overloaded. 2. If yes, scale up. 3. Otherwise, inform the developers."

<details>
<summary>Solution to Part D</summary>

1. **An empty queue kills all the workers**, every five minutes, and at night. And if all jobs fail because a dependency is gone, it also restarts everybody. Better: "has the loop that fetches work gone round in the last minute?", regardless of whether there was any ([Chapter 6](./06-health-checks.md#what-breaks-this-design)).
2. **The replacement costs more than the original**, and it runs exactly when something is already slow, and then for all pages at once. Leave it out, or show a list from a file. And if the calculation is so fast that it works: why is there a service for it? ([Chapter 5](./05-breakers-and-bulkheads.md#the-way-back-has-to-be-simple))
3. **Whoever takes over the service, or a bug in the rotation, deletes the original and all backups.** Another account, in which the service can only add, and a period in which nobody can delete. And who has restored one? ([Chapter 8](./08-backups.md#who-can-delete-the-backup))
4. **That isn't an experiment.** There's no hypothesis, no definition of normal, no abort condition, and it's Friday afternoon. Tuesday morning, first in the test environment, with a number: "Writes fail for at most 5 seconds" ([Chapter 10](./10-chaos-experiments.md#how-to-ask-a-question)).
5. **No step can be carried out.** "Overloaded" by which number, on which graph? Scale what, with which command, up to how much? (In Part B, step 2 was the wrong one.) Who are "the developers" at 3 a.m.? Rewrite it with yes/no questions, and have somebody else try it ([Chapter 12](./12-operability-review.md#a-runbook-for-3-am)).

</details>

## Part E: calculate first (20 minutes)

Without a computer. Two significant digits are enough.

1. The goal is 99.95% in 30 days. An incident hits 20% of the users for 40 minutes. How much of the budget does it use?
2. A call goes through 4 layers. Each makes 3 attempts. How many calls arrive at the end at most, and below which load does the system recover by itself in the worst case?
3. Each zone is available 99.9% of the time. You estimate that 4% of the failures hit all zones together. How many minutes per year are both of two zones gone? And with a third one?
4. Six instances per zone, three zones, 150 requests/s per instance. What load is allowed so that the loss of one zone doesn't overload the rest? What if one instance per zone is being replaced at the same moment?
5. A database has 1.2 TB. Restoring runs at 200 MB/s, and then 90 GB of log have to be replayed at 50 MB/s. How long does it take?
6. A table has 900 million rows with an `integer` id and grows by 40 per second. Converting it needs 5 weeks including preparation. In how many days is it full, and at which percentage does the alert have to fire at the latest?

<details>
<summary>Solution to Part E</summary>

1. Budget: 0.05% × 43,200 min = 21.6 min. Used: 40 × 0.2 = 8 min. **37%**.
2. 3⁴ = **81**. Below 1/81 = **1.2%** of its capacity.
3. 526 min × 4% = **21 min**, plus the independent part (0.001² × 526,000 = 0.5 min). With a third zone: still **21 min**.
4. After the loss, 12 instances × 150 = **1,800/s**, 67% of the total of 2,700. With one replaced in each zone, 10 remain: **1,500/s**. In both cases, minus a reserve for the queues.
5. 1,200,000 / 200 = 6,000 s = 1.7 h. 90,000 / 50 = 1,800 s = 0.5 h. **2.2 hours**, without the time for noticing and deciding.
6. (2,147 − 900) million / 40 = 31 million s = **360 days**. 5 weeks at 40/s are 121 million rows. So at (2,147 − 121) / 2,147 = **94%** at the latest. But growth can speed up, and people go on vacation: an alert at 50 to 70% costs nothing.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least six of eight, with a question that reveals the mistake | The question can be answered in five minutes |
| B | The loop with all four mechanisms, (A) and (B) rejected, the 10% calculated | Notices that a restart has the same effect as the disturbance; calculates the 9 waiting; sees that the retries aren't the cause here |
| C | An option between "yes" and "no", with conditions and a date for the decision | Recognizes the same pattern in both bugs, and treats the provider as your own item |
| D | At least four of five, with something better | Sees in 3 *two* ways to lose everything |
| E | At least five within 10% | Doubts the assumption in 3 and 6 |

**Ready to go on:** solid in all parts, and strong in B or C. If B was hard, run `cascadelab` and `blackoutlab` one after the other, and explain in two sentences why "at most 20% may be out" doesn't help in the first one. If C was hard, write the policy from [Chapter 2](./02-error-budgets.md#a-policy-that-works) for your own team, and let somebody from product read it.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then start the [reliability pass](./13-project-reliability-pass.md), with the project that you'd least like to be on call for.

In Part B, every single mechanism had been tested, and all the tests were green. Nobody had tested what they do *together*, and in which order. Finding such orders by hand, with a proxy and a stopwatch, is laborious, and it's never the same twice. [Module 18](../18-testing/index.md) is about letting the computer look for them: thousands of sequences per second, and each one repeatable.
