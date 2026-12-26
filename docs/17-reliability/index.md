---
title: "17 · Reliability Engineering"
description: Reliability as a measurable property — SLIs, SLOs, error budgets, failure domains, timeouts across a call graph, circuit breakers and bulkheads, health checks, cascading failure, backups and disaster recovery, chaos experiments, incident response, and an operability review.
---

# 17 · Reliability Engineering

<span class="status status--draft">draft</span> · Stage 5 · Size M · Prerequisites: [10](../10-scalability/index.md), [11](../11-distributed-foundations/index.md), [15](../15-observability/index.md); recommended: [06](../06-go-production/index.md), [08](../08-databases/index.md)

## Why this module exists

"The service is running" and "the system is reliable" are different claims. A monitoring system reports 99.91%, and in the same month, 4,400 customers saw an error. Five services with sensible retries turn one click into 72 queries to a sick database. A health check that asks the database takes every server out of rotation when the database blinks for three seconds. The backup job has been green for a year, and the file is empty. Six good engineers look for the cause for 50 minutes, and the way back would have taken seven.

Earlier modules taught the single mechanisms: retries, breakers, admission control, failover, alerts. This one is about what they do *together*, which of them turn against you, and how to find that out before your users do. It covers the measurable side (what do you promise, and what follows from it), the design (what fails together, and what stops it from spreading), and the practice (restores, drills, experiments, incidents).

## You should be able to

- Define service level indicators from what users want to do, name what each of them doesn't see, and choose a goal by the consequences of missing it.
- Write an error-budget policy that doesn't make things worse, calculate how many incidents fit into a goal, and explain what an SLA adds.
- Find common failure domains (settings, login, keys, accounts, versions) and circles at startup, and calculate what another copy is worth.
- Design timeouts and retries over a whole call graph, and calculate the longest wait, the largest number of calls, and the attempts that nobody sees.
- Limit a silent dependency with bulkheads and timeouts, use a breaker without its known traps, and decide with the product what may be missing.
- Design health checks that find one sick instance and don't switch off all of them.
- Recognize a cascade by its course, calculate the reserve that prevents it, and start a system again from zero.
- Prove that a backup can be restored, repair wrong data without losing new data, and choose a strategy for the loss of a region by its costs.
- Run an experiment with a normal state, a hypothesis, a small radius and an abort condition.
- Run an incident with clear roles and mitigation before diagnosis, and write a report whose measures also help with the next, different fault.
- Review a service for operability with proofs instead of assurances, including the things that fail by the calendar.

## Chapters

1. [99.91% available, and 4,400 customers had a bad month](./01-what-do-you-promise.md) — one month, eight definitions; where to measure, what's good, what to count.
2. [The team stopped releasing, and the outages tripled](./02-error-budgets.md) — error budgets as a decision, a policy that works, how many nines a person can hold, SLAs.
3. [Two gateways, two databases, one login](./03-failure-domains.md) — what copies are worth, finding what fails together, settings as deployments, starting from zero.
4. [One click, 72 calls, and the last one comes 24 seconds after the user has left](./04-timeouts-across-the-graph.md) — timeouts and retries over five layers, a budget from the user inwards, hidden defaults.
5. [The stars under the product took down the checkout](./05-breakers-and-bulkheads.md) — limits, timeouts and breakers compared, a breaker that never closes, what may be missing.
6. [The database was away for three seconds, and so were all servers](./06-health-checks.md) — liveness, readiness, and who may believe them.
7. [One of ten servers died, and a minute later there were none](./07-cascades.md) — the course of a cascade, reserves, short queues, switching on again.
8. [Six broken backups, and the job said ok six times](./08-backups.md) — seven checks, durations, repairing to the side, who can delete what.
9. [The plan for the second region had 16 steps, and step 3 no longer existed](./09-losing-a-region.md) — why plans decay, the decision, four strategies, the way back.
10. [Everybody was sure that the shop can do without its cache](./10-chaos-experiments.md) — six faults with predictions, and how to ask with little risk.
11. [They found the cause after 50 minutes. The way back would have taken 7](./11-incidents.md) — undo first, roles, messages, reports without blame.
12. [Nobody had changed anything, and that was the problem](./12-operability-review.md) — what runs out by the calendar, 24 questions with proofs, runbooks.
13. [Project: Reliability pass](./13-project-reliability-pass.md)
14. [Checkpoint](./14-checkpoint.md) — eight statements, an incident that doesn't end by itself, a decision with an empty budget, five designs to review, six calculations, and a rubric.

A good place for a break is after Chapter 7. Chapters 1 and 2 are about the promise, 3 to 7 about the design, and 8 to 12 about the practice.

## Experiments

Only one lab needs Docker. Commands and running times are in `projects/labs/17-reliability/README.md`.

| Experiment | What it shows |
|---|---|
| `slilab` | One month with six faults, seen by eight definitions of "available" (simulation) |
| `budgetlab` | Eight policies for an empty error budget, over 4,000 years (simulation) |
| `fatelab` | Reads a list of dependencies: what falls with what, which copies fail together, what can't start any more. Also for your own system |
| `graphlab` | Checks the timeouts and retries of a call chain, and then runs one click through five real servers |
| `bulklab` | A silent dependency, and seven ways to deal with it |
| `breakerlab` | Three traps in the settings of a circuit breaker |
| `healthlab` | Eight servers, five health checks, two faults |
| `cascadelab` | The death of one of ten servers, at six loads, and a start from zero (simulation) |
| `restorelab` | Seven backups and seven checks, durations, and the repair of a wrong `UPDATE` (Docker) |
| `drlab` | How long a move to another region takes, depending on the last drill (simulation) |
| `chaoslab` | Six experiments with a small shop, before and after the repair |
| `incidentlab` | An incident to play, and three strategies compared (simulation) |
| `blackoutlab` | The incident of the checkpoint, with repairs. **Gives the solution away** |

`internal/fault` is a small TCP proxy that can refuse, stay silent and delay. You may copy it into your own projects.

The measured numbers come from Go 1.26.6, PostgreSQL 18.7 and `gobreaker` 2.4.0 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U with 8 cores and 14 GB of memory, on mains power. The simulations give the same results on every computer. Their assumptions are at the top of each program, and they're there to be replaced by yours.

## Projects

[**Reliability pass**](./13-project-reliability-pass.md): the job queue (P2.7), the replicated KV store (P3.1) and Raft (P3.2) get a promise with alerts, limits for everything that waits, at least six experiments each with predictions, runbooks for the three most important faults, and a proven restore. At least two predictions have to turn out wrong; that's part of the deliverable.

## Source expedition

[`sony/gobreaker`](https://github.com/sony/gobreaker), v2.4.0, a circuit breaker whose core is one file. The question: **under which sequence of events does this breaker never close again?** [Chapter 5](./05-breakers-and-bulkheads.md#source-expedition-can-this-breaker-stay-open-for-ever) guides you through it, and `breakerlab` contains the proof.

For more, read [grpc-go's retry throttling](https://github.com/grpc/grpc-go/blob/master/clientconn.go) (search for `retryThrottler`): how does it count, and why does a success give back less than a failure takes away?

## Interview perspective

"What is your availability and how do you know?", "what happens when X fails?", "tell me about an incident" are reliability questions in disguise. Strong answers define the measurement first, name what fails together, describe mitigation before root cause, and contain a prediction that was wrong. Weak answers list patterns without their failure modes.

## Checkpoint

The [checkpoint](./14-checkpoint.md) contains an incident that doesn't end by itself: a database is slow for 90 seconds, and then retries, health checks, restarts and the autoscaler keep the service down for good. You get the settings and the course of events. Explain the loop, get the service back, and redesign it. Then comes a decision: the error budget is empty, and the date of the release has already been announced.
