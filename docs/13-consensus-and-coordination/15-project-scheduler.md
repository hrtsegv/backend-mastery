---
title: "Project P3.4 · Distributed scheduler"
sidebar_label: "Project: Scheduler"
description: "A leader assigns shards, workers run jobs under a lease, and cron schedules survive the failure of any process. Every job runs at least once, and its result counts once, proven by a test that kills everything that can be killed."
---

# Project P3.4 · Distributed scheduler

**Module:** 13 · Consensus & Coordination · **Level:** 3 · **Builds on:** P3.2, P3.3 · **Code:** `projects/scheduler/`

## Why are we building this?

Every company has a server on which the nightly jobs run. One day it's gone, and nobody knows which of the 300 jobs have run. The obvious repair, two such servers, sends every invoice twice.

Here you put the pieces of the module together: an elected leader, leases, epochs, stable names, idempotent effects. Each one is simple. The project is about how they fit together, and about the test that kills any part at any time and then *counts*.

## What concepts does it teach?

- **A single writer** that assigns and doesn't work ([Chapter 11](./11-coordinators-and-single-writers.md)).
- **Overlap or gap** as a decision, with a measurement of both.
- **At least once, plus an idempotent effect** ([Chapter 12](./12-exactly-once-effects.md)).
- **Cron semantics**: missed runs, overlapping runs, time zones.
- **Chaos as a test** with a clear criterion: a list of what should have happened, compared with what did.

## What are we deliberately NOT implementing?

- **Workflows** with dependencies between jobs. That would be a saga engine ([Chapter 9](./09-sagas.md)). How a whole night of 10,000 jobs with deadlines is planned is the subject of a [case study in Module 20](../20-system-design/17-job-scheduler.md).
- **Running foreign code safely.** Jobs are Go functions that are registered in the worker.
- **Placement by CPU and memory.** Every worker can do everything.
- **A user interface.** An API for the status is enough.

## What assumptions are we making?

- PostgreSQL holds schedules, runs and results. It is one database with its own replication. The *coordination* comes from `lockd` (P3.3), or from etcd if you haven't built it.
- Workers and schedulers crash, stand still, and are cut off from the coordination, from the database, or from both.
- Jobs can be repeated: they use the name of the run for every effect outside. The scheduler can't enforce this. It can make it easy.
- Clocks of the schedulers differ by less than a second. If they are worse, runs begin too early or too late, but not twice.

## What would break at larger scale?

- **One table for all runs.** 10 million runs per day need partitions by day, and a rule for deleting.
- **The leader calculates all due times.** With a million schedules, it can only look at the next minutes, or schedules have to be divided into shards too.
- **Midnight.** People like round times, so very many schedules begin at 00:00.

## How could we evolve it?

- [Module 14](../14-messaging/02-queues-streams-pubsub.md) shows when a log should replace the queue in the database.
- Module 15 ([instrumentation pass](../15-observability/11-project-instrumentation-pass.md)) adds traces from the schedule to the effect.
- In [Module 17](../17-reliability/10-chaos-experiments.md), the chaos test becomes a regular exercise.

---

## Specification

### Interface

```go
// Package scheduler runs functions on a fleet of workers: once, or by a schedule.
package scheduler

type Run struct {
    Name    string    // "invoices/2026-12-26T03:00:00Z": the same for every attempt
    Planned time.Time
    Attempt int       // the epoch for every write of the result
    Payload []byte
}

// A Handler runs at least once per Run. ctx ends as soon as the lease
// isn't certain any more. Use run.Name as the ID for every effect
// outside of the database.
type Handler func(ctx context.Context, run Run) (result []byte, err error)

type Schedule struct {
    Name     string
    Cron     string         // "0 3 * * *"
    Zone     *time.Location // no default. Whoever creates a schedule has to decide
    Handler  string
    Deadline time.Duration  // a run that couldn't begin for so long is skipped
    Missed   MissedPolicy   // RunAll, RunLatest, RunNone
    Overlap  OverlapPolicy  // Allow, Skip, Replace
    Retry    RetryPolicy    // attempts, and the pause in between
}

func (c *Client) Apply(ctx context.Context, s Schedule) error
func (c *Client) RunOnce(ctx context.Context, name, handler string,
    payload []byte, at time.Time) error
func (c *Client) History(ctx context.Context, schedule string,
    limit int) ([]RunStatus, error)
```

### Three roles

| Role | How many | Does | If it fails |
|---|---|---|---|
| **Leader** | one of several schedulers, elected with `lockd` | creates due runs, assigns shards to workers, notices expired leases | another one takes over. Running jobs don't notice |
| **Worker** | many | has shards, takes due runs from them, executes them under a lease | its shards and runs go to others after the lease |
| **Database** | one | schedules, runs, results, epochs | everything waits. Running jobs continue |

### Rules

| Rule | Reason |
|---|---|
| A run is created with `INSERT ... ON CONFLICT (name) DO NOTHING` | two leaders for a moment create it once |
| The leader writes the assignment with `WHERE version = $n` | an old leader changes nothing |
| A worker takes a run with a lease and `attempt = attempt + 1` | this is the epoch |
| The result is written with `WHERE name = $1 AND attempt = $2` | the first, slow attempt can't overwrite the second one |
| A worker without a certain lease begins nothing and cancels the context of what is running | a gap instead of an overlap |
| A schedule remembers up to which planned time runs have been created | after an outage, the leader knows what is missing |

### Guarantees

| Guarantee | Condition | Verified by |
|---|---|---|
| Each planned time creates exactly one run, or it is recorded as skipped | always | `TestEveryPlannedTime` |
| Each run is executed at least once, or ends as failed after all attempts | some worker is alive for long enough | `TestChaos_NothingMissing` |
| The result of a run is written by exactly one attempt | always | `TestLateAttempt` |
| An effect with the ID of the run happens once | the receiver recognizes IDs | `TestChaos_EffectsOnce` |
| Two workers don't *begin* a run of the same shard at the same time | clocks run at about the same speed | `TestNoOverlap` |
| **Not guaranteed**: that a handler never runs twice at the same time | | `TestPausedWorker_RunsTwice` must find it |

## Design

**What needs a leader at all?** Creating runs is idempotent thanks to the name, and taking runs works with `SKIP LOCKED`. So a version without any leader is possible, and good for a small system. Build it *first*, measure the load on the database with 50 workers, and write into `DESIGN.md` from which point on shards are worthwhile.

**Moving shards.** Handover if the old worker is alive, the end of the lease if not. Never move more than 10% at once. Do nothing if more than a third of the workers disappear at the same time.

**Cron expressions.** Write the function `next(expression, zone, after) time.Time` as a pure function. Test it with the two days of the year on which the clock changes. On the one in spring, 02:30 doesn't exist. Decide, and document it. (Which rule does Kubernetes follow?)

**Distribute midnight.** Offer a kind of time that is distributed over the hour by a hash of the name, as `H` does in Jenkins.

```mermaid
flowchart TB
    L["lockd: who leads,<br/>who is alive"] --- S1["scheduler 1: leader"]
    L --- S2["scheduler 2: waits"]
    S1 -- "creates due runs,<br/>assigns shards" --> D[("PostgreSQL:<br/>schedules, runs, shards")]
    W1["worker 1"] -- "takes runs of its shards,<br/>renews, writes results" --> D
    W2["worker 2"] --> D
    W1 -- "effect with ID run.Name" --> X["outside world"]
    W2 --> X
```

## Build guide

1. **`next`** for cron expressions, with tests for months, leap years and changes of the clock.
2. **A single process**: schedules, runs, handlers, results. `Missed` and `Overlap` belong here.
3. **Several workers** without a leader, with `SKIP LOCKED`, leases and attempts.
4. **The leader** creates runs. Kill it between any two steps. The table from [Chapter 11](./11-coordinators-and-single-writers.md#a-cron-job-that-survives) is your test plan.
5. **Shards**: assignment, handover, epochs.
6. **The chaos test.**
7. **Operations**: metrics, a list of stuck runs, a button to repeat a run.

## Testing

The chaos test is the heart of it. For an hour (or for a minute in CI):

- 200 schedules, from every second to every minute. Each handler sends its `run.Name` to a receiver, which counts and removes duplicates, and writes down *all* arrivals separately.
- Every few seconds, chance kills, stops (`SIGSTOP`) or cuts off a scheduler, a worker, or the connection to `lockd`.
- **At the end, calculate**: which names should exist? The schedule says so. Compare: missing, skipped with a reason, more than once at the receiver.
- The criterion: **nothing is missing without a reason, and each effect counts once.** Report how many runs were *executed* twice. That number isn't zero, and it is interesting.

Mutations: name the run with a random ID. Write the result without `attempt`. Create the run after "done" instead of before. Renew the lease in a separate goroutine while the handler hangs. At least one test must fail each time.

## Measurement

1. The delay between the planned time and the beginning, p50 and p99: in quiet times, during a change of leader, and at "midnight" with 5,000 runs in the same second.
2. The gap when a worker is killed, compared with a deployment with handover.
3. Load on the database per 1,000 workers without work, once with polling every second and once with a notification.
4. The share of runs that were executed twice in the chaos test, for leases of 5, 10 and 30 seconds. Explain the curve.

## Definition of done

- [ ] The chaos test runs for an hour, nothing is missing without a reason, and each effect counts once
- [ ] All tests from the table exist, including the one that has to find a double execution
- [ ] Every mutation is found
- [ ] Killing the leader delays runs by less than 15 seconds, and no running job is interrupted
- [ ] A deployment of all workers, one after the other, loses nothing and executes no run twice
- [ ] The README tells the author of a handler in five sentences what they have to pay attention to
- [ ] `DESIGN.md` answers: overlap or gap, and why? What happens if `lockd` is gone for ten minutes? What if PostgreSQL is?
- [ ] `REPORT.md` contains the four measurements and the results of the chaos test

## Extensions

- **Priorities and limits** per customer, so that one of them can't block all the workers.
- **Long jobs** that store their progress, and continue after a failure instead of beginning again.
- **Schedules in shards**, with a leader for each.
- **Etcd instead of `lockd`**, behind the same interface.

## Interview perspective

"Design a distributed job scheduler" is one of the most common questions of all. With this project, you can answer it from experience: which part needs a leader and which doesn't, why the name of a run solves more than any lock, and how many runs were executed twice in an hour of chaos although not one effect was doubled. If you are asked about exactly-once, show the difference between these two numbers.

## Further reading

- [Distributed Periodic Scheduling with Cron](https://sre.google/sre-book/distributed-periodic-scheduling/) — Google SRE book, chapter 24 (type: book chapter). The same system, with Paxos.
- [CronJob](https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/) — Kubernetes (type: documentation). Which questions somebody else has already asked: deadlines, overlaps, time zones.
- [Kubernetes: cronjob_controllerv2.go](https://github.com/kubernetes/kubernetes/blob/master/pkg/controller/cronjob/cronjob_controllerv2.go) — (type: source code). How the name of a job is made from the planned time, and why that is enough against duplicates.
