---
title: "Two owners, or nobody at all"
sidebar_label: Coordinators and single writers
description: "60 shards, six workers, 48 hours with crashes, pauses and deployments. Four ways to say who is responsible, measured by how long two are and how long nobody is. Leases, handover, epochs, and a cron job that must survive the failure of its scheduler."
---

# Two owners, or nobody at all

Six workers share 60 shards. Each calculates by itself which ones are its own: it knows the living workers, and [rendezvous hashing](../10-scalability/06-consistent-hashing.md) gives the same result everywhere. No coordinator, no additional system. Elegant.

But "the living workers" isn't the same list everywhere. During a deployment, worker 2 believes for four seconds that worker 5 is gone, and worker 5 believes that it is fine. For these four seconds, ten shards have two owners. Both have the latest state in memory, both write, and the balance of one customer jumps back and forth.

:::tip[Predict first]
A coordinator assigns shards, and each worker holds a lease of 10 seconds. A worker is silent, and its shards are to go to somebody else. When may the new one begin? And what is the price, compared to simply beginning immediately? Second question: a scheduler starts a nightly job and then notes "done". It fails between the two. Its successor finds no note. Should it start the job?
:::

## Why one owner?

One writer per piece of data is one of the most useful patterns in distributed systems.

- **No locks and no conflicts.** All changes to a shard go through one process, in one order.
- **The state can be in memory.** Nobody else changes it, so nothing has to be read again.
- **Batches.** 500 changes become one write.
- **Things that can't be divided**: assign numbers, keep a limit, control a device.

This is the leader of a Raft group, the partition of a consumer group in Kafka, a controller in Kubernetes, an actor. The price is always the same: what happens when the owner disappears or, worse, only seems to?

There are two errors, and each measure against one makes the other one longer:

| | Means | Result |
|---|---|---|
| **Overlap** | two believe they are responsible | damaged data |
| **Gap** | nobody believes it | requests wait |

## Four ways, measured

`ownerlab` simulates 48 hours. Workers crash every 4 hours on average, stand still every 30 minutes, for 8 s on average, and are deployed one after the other every 6 hours. A coordinator, if there is one, is gone for 30 seconds every 4 hours. The numbers are shard-seconds, of 10.4 million in total:

| | Two owners | Nobody | Late writes after a pause | ... if the storage compares epochs |
|---|---:|---:|---:|---:|
| each worker calculates it | **6,538 s** | 25,643 s | 3,194 | no epoch exists |
| a coordinator publishes a list | 2,714 s | 31,294 s | 2,863 | **0** |
| list, and leases of 10 s | **0 s** | **115,310 s** | 1,534 | 0 |
| ... and living owners say when they let go | **0 s** | 65,012 s | 1,542 | 0 |
| ... and the coordinator is back after 2 s | **0 s** | 48,660 s | 1,561 | 0 |

**The list alone doesn't prevent overlap.** The coordinator has decided, but the workers find out at different times. The new owner begins, and the old one doesn't know about it yet. Or it can't reach the coordinator.

**Leases do prevent it.** A worker stops by itself when it can't renew its lease. And the coordinator waits until the old lease has *certainly* expired before the new one begins. Zero seconds of overlap, and the gap is almost four times as long: 1.1% of the time instead of 0.3%.

**Handover shortens the gap where possible.** If the old owner is alive, for example in a deployment, it doesn't need to be waited out. It finishes its work, writes everything, and says "I've let go". Then the new one begins at once. The waiting time is only for the dead.

**And still there are 1,561 late writes.** A worker stands still in the middle of a write. Its lease expires. It wakes up, and the write goes out. No lease can prevent this, as [Chapter 10](./10-locks-and-leases.md) has shown. Only the **epoch** does, a number per shard that grows with each new owner, and that the storage compares.

So you need all three. The list says who, the lease stops the old one, and the epoch catches what slips through.

## The handover, step by step

```mermaid
sequenceDiagram
    participant K as Coordinator
    participant A as Worker A (old)
    participant B as Worker B (new)
    participant S as Storage
    K->>A: shard 7: let go
    Note over A: accept nothing new,<br/>finish the running work
    A->>S: write everything (epoch 4)
    A->>K: shard 7 is free
    Note over K: writes "shard 7: B, epoch 5"<br/>into the log
    K->>B: shard 7 is yours, epoch 5
    B->>S: claim shard 7 with epoch 5
    Note over S: refuses everything below 5 from now on
    B->>S: read the state
    Note over B: only now: work
```

Three details matter.

- **First claim, then read.** B tells the storage its epoch *before* it reads. Otherwise, a late write from A could arrive between reading and the first write, as in [Chapter 10](./10-locks-and-leases.md#checking-only-the-writes-isnt-enough).
- **The coordinator writes first, then speaks.** If it fails in between, its successor finds the decision.
- **Deadline.** If A doesn't let go within 20 seconds, the coordinator waits for the end of its lease and continues without it.

## What if the coordinator is gone?

It's gone for 30 seconds, and what happens? With a good design, almost nothing. The workers have their list and keep working. Only *changes* have to wait.

But there is a trap: the leases. If the workers renew them with the coordinator, all of them expire when it is gone for longer than 10 seconds. Then a small failure stops everything. That is what the difference between the last two lines of the table shows, 65,012 against 48,660 seconds.

Three ways out:

| | |
|---|---|
| the coordinator is replaced quickly | several candidates, with a [leader election](./07-consensus-in-production.md). 2 s instead of 30 |
| leases belong to the *service with consensus*, not to the coordinator | workers renew them with etcd. The coordinator only reads |
| longer leases | the gap after a real crash grows |

The second one is the usual one. Then only the failure of etcd itself stops everything. The rule behind it is called *static stability* ([Module 11](../11-distributed-foundations/10-designing-for-partial-failure.md)): what is running must not need the control plane in order to continue.

**The coordinator itself** is a single writer as well. There can be two of them for a moment. So it writes its decisions with a condition: "only if the list still has version 41". Then an old one can't destroy anything.

## Leader election in Kubernetes

Most controllers use the package `leaderelection` from `client-go`. The defaults: the lease lasts 15 seconds, the leader gives up if it couldn't renew it for 10 seconds, and it tries every 2 seconds. The difference between 15 and 10 is the margin for clocks and pauses.

The first paragraph of the documentation says: "This implementation does not guarantee that only one client is acting as a leader (a.k.a. fencing)." That isn't a weakness of the implementation. It is an honest description of every lease. Controllers can live with it, because their work is idempotent and each change to an object has a condition (`resourceVersion`). If you use this package for something else, you need your own answer to the question of what the resource checks.

## Assigning work instead of shards

With *jobs*, the same thinking applies on a smaller scale. A worker takes a job with a lease, extends it while it works, and somebody else gets it when the lease expires.

| | |
|---|---|
| a job whose worker died | is executed again. So: **at least once** |
| a job whose worker was slow | is executed **twice at the same time** |
| result | written with the number of the attempt: `WHERE attempt = 3` |
| effect outside | an ID that stays the same for all attempts ([Chapter 12](./12-exactly-once-effects.md)) |

A job that always kills its worker (a "poison pill") goes from one to the next. Count the attempts, and put it aside after five. And if a job takes longer than expected, extend the lease from the *work loop*, not from a separate goroutine. The latter still extends it happily when the work has been hanging for hours.

## A cron job that survives

"Every night at 3" on one server is a line in a file. Now the server may fail. Several schedulers, one of them leads. It starts the job, and has to note this somewhere, so that its successor knows. How many times does the job run if the scheduler fails at a certain point?

| | Before everything | After "started" | After the job | After "done" |
|---|---:|---:|---:|---:|
| nothing is stored | **0** | **0** | 1 | 1 |
| not again if "started" is stored | 1 | **0** | 1 | 1 |
| again if "done" is missing | 1 | 1 | **2** | 1 |
| again if "done" is missing, **and the run has a name** | 1 | 1 | 1 | 1 |

There are three answers to the question from the beginning:

- **Rather not at all than twice.** An invoice run, a newsletter. Google's cron service has chosen this as its default. Skipping is easier to repair than sending something twice.
- **Rather twice than not at all.** A backup, cleaning up. Harmless if repeated.
- **Exactly once**, if whoever does the work recognizes the run. For this, it needs a **name**: not a random ID, but `report/2026-12-26T03:00Z`, the planned time. Then every scheduler calculates the same name, and a unique key decides.

Kubernetes describes its `CronJob` accordingly: a job is created "approximately once" per planned time. Two are possible, and none as well. "Therefore, the Jobs that you define should be idempotent."

More questions that everyone has to answer who builds a scheduler:

| Question | Options |
|---|---|
| We were down for six hours. Make up for 72 runs of a job that runs every 5 minutes? | all, only the last one, none. Set a deadline for starting |
| The last run is still going | in parallel, skip, or replace |
| All jobs are at 00:00 | distribute them by a hash of the name over the hour |
| Which time zone? What about 02:30 on the day when the clock changes? | UTC, or define it. 02:30 happens twice or not at all |

## What breaks this design?

- **The coordinator does the work itself.** Then it is the bottleneck, and its failure stops everything. It should only *assign*.
- **Everything moves at once.** One worker is slow for 5 seconds, and all shards are distributed anew. Wait before you react, move only what is necessary, and limit it to a few at a time.
- **All workers are "dead".** If suddenly more than a third don't answer, it's probably the network or the coordinator itself. Stop reassigning, and call a person.
- **New owners without a warm-up.** The shard moves, the memory is empty, everything is loaded, the worker becomes slow, counts as dead, and the shard moves on.
- **The epoch doesn't reach the storage.** It's in the log, in the metrics and in the coordinator. Only the database doesn't know it.
- **Two mechanisms.** The list says B, the lock belongs to A. One of them must decide.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/ownerlab      # 13 seconds, no server needed
```

Double the lease to 20 seconds. Predict both columns, "two owners" and "nobody", for the lines three and four. Then set `margin` to −3: the coordinator waits three seconds *less* than the lease lasts. Which column reports it?

## Exercises

1. **Calculation.** 60 shards, 6 workers, lease 10 s, margin 1 s, and one worker crashes. For how long do how many shards have no owner, at best and at worst? Compare it with the table for one crash every 4 hours per worker.
2. **Code review.** `go func() { for { time.Sleep(3*time.Second); lease.Renew(ctx) } }()`, and in the main loop, `process(job)`. Which failure doesn't this code notice? What is missing after `Renew` returns an error?
3. **Design.** A service sends reminders: 2 million planned times, to the second, some of them in a year. Several instances. How do you divide them, who triggers them, and what happens with a failure for 10 minutes? Not one reminder may be missing, and two for the same one are embarrassing.
4. **Production.** Which cron jobs does your company have? Mark each one: "rather not at all" or "rather twice". Does the system behave accordingly?

## Common misconceptions

- **"Consistent hashing replaces the coordinator."** Only if all have the same list. That is the difficult part.
- **"With leases, there is only one owner."** One that *begins* new work. A write that has begun can still arrive.
- **"The leader must do everything."** It should do as little as possible.
- **"Exactly once for a cron job is a question of the scheduler."** It is a question of the name and the receiver.

## Interview perspective

For "design a job scheduler", the interviewer waits for the failure of a worker *and* of the scheduler. Draw three layers: a leader that assigns, workers with leases, and a storage that compares epochs. Say aloud that you have to choose between overlap and a gap, and which one you choose for this task. For cron, say "rather twice or rather not at all?" before you draw anything. And give the run a name made of the job and the planned time. This one detail solves more than any lock.

## Solution to the prediction

When the old lease has **certainly** expired: the last renewal that the coordinator has seen, plus 10 seconds, plus a margin for the clocks. The price is a longer gap, 115,310 instead of 31,294 shard-seconds in 48 hours. If the old one is still alive, it can let go and shorten it.

It depends on the job. Without the note, the successor doesn't know whether the job has run. Starting it again may mean twice, not starting it may mean not at all. If the run has a name that the receiver recognizes, starting it again is always right.

## Summary

A single writer per shard saves locks and conflicts, and raises the question of what happens when it changes. A list says who is responsible, leases prevent overlap at the price of a gap, a handover shortens the gap if the old owner is alive, and epochs at the storage catch late writes. A new owner first claims, then reads. The coordinator only assigns, writes its decisions down with a condition, and its failure must not stop running work. Jobs are executed at least once, so their effects need a stable ID. With cron jobs, you choose between "maybe not at all" and "maybe twice", or you give the run a name made of the job and the planned time.

## Further reading

- [Distributed Periodic Scheduling with Cron](https://sre.google/sre-book/distributed-periodic-scheduling/) — Google SRE book, chapter 24 (type: book chapter). Why they rather skip a run, and how they store the state with Paxos.
- [Package leaderelection](https://pkg.go.dev/k8s.io/client-go/tools/leaderelection) — Kubernetes (type: documentation). Read the first two paragraphs before you use it.
- [CronJob](https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/) — Kubernetes (type: documentation). Deadlines, overlapping runs, and missed times.
- [Leader election in distributed systems](https://aws.amazon.com/builders-library/leader-election-in-distributed-systems/) — Marc Brooker, AWS (type: article). When one leader helps, and when it is the problem.
