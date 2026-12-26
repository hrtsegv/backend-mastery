---
title: "Project P2.7 · Durable job queue"
sidebar_label: "Project: Job queue"
description: "One interface, one test suite, two implementations: on your own write-ahead log, and on a PostgreSQL table. Leases, retries, dead letters and order per key, and an honest comparison at the end."
---

# Project P2.7 · Durable job queue

**Module:** 14 · Messaging & Event-Driven Systems · **Level:** 2 · **Builds on:** P2.2 (write-ahead log) · **Code:** `projects/jobqueue/`

## Why are we building this?

Almost every service needs to do something later: send a mail, create a PDF, call a slow partner. The two usual answers are "a goroutine", which forgets everything with the next deployment, and "Kafka", which is too much for 20 jobs per second.

You build what's in between, twice. Once on the log from P2.2: then you know what a broker does inside. Once on PostgreSQL: that's what you'd use in most companies. Both have to pass **the same tests**. In the end you know from your own measurements when the simple one is enough.

## What concepts does it teach?

- **State per message**: waiting, in progress, done, given up ([Chapter 2](./02-queues-streams-pubsub.md)). How do you store that durably in a log that can only append?
- **Leases** and what happens to the job of a dead worker.
- **Retry, give up, bring back** ([Chapter 8](./08-retries-and-dead-letters.md)).
- **Order per key** without holding up everybody.
- **One contract for two implementations**: a test suite that knows nothing about the inside.

## What are we deliberately NOT implementing?

- **Several servers.** The log version runs in one process on one machine. Replication was P3.1 and P3.2.
- **Reading back.** What is done is deleted. For a history, there's P3.5.
- **Schedules** ("every night at 3"). That's P3.4. "Not before 14:30", on the other hand, belongs here.
- **Priorities.** They're an extension, and they make the order per key harder than you think.

## What assumptions are we making?

- Workers crash, stand still, and come back after their lease has expired.
- Handlers can be repeated: they get an ID that is the same for every attempt.
- A job is smaller than 256 KB. Larger data are somewhere else, and the job contains the address.
- The clock of the process with the queue decides about leases, never that of a worker.
- The disk keeps what `fsync` has promised.

## What would break at larger scale?

- **PostgreSQL**: every job is an insert, at least two updates, and a delete. From a few thousand jobs per second on, cleaning up dead rows determines the speed.
- **The log version** keeps the state of all open jobs in memory. With 50 million waiting jobs, that no longer works.
- **One hot key** with 90% of the jobs is limited to one worker, by design.

## How could we evolve it?

- [P3.5](./15-project-event-processing.md) uses the same leases for partitions instead of jobs.
- Module 15 ([instrumentation pass](../15-observability/11-project-instrumentation-pass.md)) adds traces from the caller to the worker, and metrics for the age of the oldest job.
- In [Module 18](../18-testing/08-crash-at-every-write.md), simulated crashes in the middle of a write replace your kill test.

---

## Specification

### Interface

```go
// Package jobqueue stores jobs and hands each one to a worker,
// at least once.
package jobqueue

type Job struct {
	ID        string // unique. Enqueue with an existing ID does nothing
	Queue     string // "mails", "pdf"
	Key       string // the same key: one after the other. "": no order
	Payload   []byte
	NotBefore time.Time // zero: at once
}

// A Lease is a job that this worker may work on until Deadline.
type Lease struct {
	Job
	Attempt  int    // from 1. Also counts attempts whose worker has died
	Token    uint64 // new for each lease. Every answer contains it
	Deadline time.Time
}

type Queue interface {
	// Enqueue returns when the jobs survive a crash. All of them or none.
	Enqueue(ctx context.Context, jobs ...Job) error

	// Lease waits until at least one job is free, and returns at most n.
	Lease(ctx context.Context, queue string, n int,
		d time.Duration) ([]Lease, error)

	Extend(ctx context.Context, l Lease, d time.Duration) (Lease, error)
	Done(ctx context.Context, l Lease) error
	// Fail: the job is free again after the given time, or dead.
	Fail(ctx context.Context, l Lease, cause error,
		after time.Duration) error

	Stats(ctx context.Context, queue string) (Stats, error)
	Dead(ctx context.Context, queue string, limit int) ([]DeadJob, error)
	// Redrive brings jobs back from the dead letters.
	Redrive(ctx context.Context, ids ...string) error
}

// ErrLeaseLost: somebody else has this job now, or it's done. Stop working.
var ErrLeaseLost = errors.New("jobqueue: lease lost")
```

On top of it, a `Worker` that you write **once** for both implementations: a number of goroutines, it extends leases while a handler is running, cancels the context when a lease is lost, waits between attempts, and stops cleanly.

### States

```mermaid
flowchart LR
    S(( )) -- "Enqueue" --> W[waiting]
    W -- "Lease:<br/>attempt + 1, new token" --> L["leased<br/>(Extend: stays here)"]
    L -- "Fail, or the lease<br/>has expired" --> W
    L -- "Done" --> E(((gone)))
    L -- "attempts<br/>used up" --> D[dead]
    D -- "Redrive" --> W
```

### Guarantees

| Guarantee | Condition | Verified by |
|---|---|---|
| A job confirmed by `Enqueue` is done at some point, or is in `Dead` | a worker lives for long enough | `TestCrash_NothingMissing` |
| The same ID twice is one job | as long as the ID is remembered. Say for how long | `TestEnqueueTwice` |
| `Done` and `Fail` with an old token change nothing | always | `TestLateWorker` |
| Two jobs with the same key are never leased at the same time | always | `TestKey_OneAtATime` |
| Jobs with the same key begin in the order in which they were stored | also after a failure: those behind it wait | `TestKey_Order` |
| A job with a poisonous payload that kills the *process* ends up in `Dead` | after the maximum number of attempts | `TestPoison_KillsWorker` |
| **Not guaranteed**: that a handler runs only once | | `TestSlowWorker_RunsTwice` must find it |

One decision is yours, and it has to be in `DESIGN.md`: a job with key `K` is given up. What happens to the jobs behind it with the same key? Go on (order lost), or stop the key until somebody acts (customer blocked)? Offer both, and choose a default.

## Design

### On PostgreSQL

One table `jobs`, and the query from [Module 8](../08-databases/07-locking.md#job-queues-locking-on-purpose). Think about these points:

- **The lease isn't a row lock.** A transaction that is open for the duration of the work holds back the cleanup of the whole database. So: take with `FOR UPDATE SKIP LOCKED`, write `lease_until` and `token` into the row, commit, *then* work.
- **Order per key.** "The oldest job of a key of which no job is leased." Write the query, and look at its plan with 1 million waiting jobs. Two workers that ask at the same moment must not get two jobs of the same key: which lock prevents this?
- **Which index?** A partial one on what is waiting. What does it cost when a job changes its state?
- **Waiting for work.** `LISTEN/NOTIFY` wakes up workers, and a slow poll catches what was missed.
- **In the same transaction.** Offer `EnqueueTx(ctx, tx, jobs...)`. This is the most important argument for this implementation: the job and the order become permanent together, and nobody needs an outbox ([Chapter 10](./10-outbox-and-cdc.md)).

### On the log

The log can only append. So store *what happens*: `enqueued`, `leased`, `extended`, `done`, `failed`, `dead`, `redriven`. The state is in memory and is calculated again at the start by reading the log. It's event sourcing ([Chapter 11](./11-event-sourcing-and-cqrs.md)) on a small scale.

- **What has to be on the disk before the answer?** `Enqueue`: yes. `Done`: think about what happens if it gets lost. `Leased`: does it have to be stored at all? (Think of `TestPoison_KillsWorker`, and then of the token.)
- **Cleaning up.** The log grows although all jobs are done. A checkpoint writes the open jobs, and old segments can go. How often? What does it cost with 1 million open jobs?
- **Three structures in memory**: what is free now, what becomes free later (a heap by time), and a queue per key.
- **Group commit** from P2.2 decides about the throughput. 1,000 `Enqueue` calls per second must not need 1,000 calls of `fsync`.

## Build guide

1. **The test suite first**: `func RunSuite(t *testing.T, open func(t *testing.T) Queue)`. Begin with an implementation in memory, 100 lines, without durability. It shows whether the interface is right.
2. **PostgreSQL**, without keys. Then the worker.
3. **Keys**, first as a test, then in both implementations.
4. **The log version**: events, state, start-up.
5. **Checkpoints** and deleting old segments.
6. **Crash tests** for both (see below).
7. **Dead letters** and `Redrive`, with a small command-line tool. You'll need it at 3 a.m.
8. **The comparison.**

## Testing

- **`RunSuite` runs for all three** implementations, with `-race`.
- **Time is a parameter.** Expired leases in tests mustn't need real seconds (`testing/synctest`, [Module 5](../05-go-concurrency/12-testing-concurrent-code.md)).
- **Crash test.** A second process fills and empties the queue, and writes to a file what has been *confirmed* to it. The test kills it with `SIGKILL` at random moments, 200 times. At the end: every confirmed job has been done at least once or is dead, and no job that was reported as done comes back. (Is the second one true for your implementation? For which decision isn't it?)
- **A model.** Random sequences of operations against your queue and against the simple one in memory. The results have to match.

Mutations, at least one test must fail each time: `Done` doesn't check the token. The attempts are only counted with `Fail`. `Enqueue` answers before the `fsync`. The key is only released when the lease has *expired*. A checkpoint forgets jobs with a `NotBefore` in the future.

## Measurement

Both implementations on the same machine, with a payload of 500 bytes. Name the machine, the disk and the versions.

1. **Throughput** of `Enqueue` with 1, 16 and 256 callers, and of the complete way through with 1, 8 and 32 workers.
2. **Latency** from `Enqueue` to the start of the handler, p50 and p99, at 10% and at 80% of the maximum load.
3. **With a backlog**: the same with 1 million waiting jobs. Which of the two gets slower, and why?
4. **Start-up** of the log version after a crash with 10,000, 100,000 and 1 million open jobs.
5. **PostgreSQL after an hour under load**: size of the table and the index, dead rows. Then open a transaction in another session, leave it open for ten minutes, and measure again.

Then write one page: *for which load and which team would I use which one?* With your numbers, not with opinions.

## Definition of done

- [ ] One test suite, three implementations, all green with `-race`
- [ ] The crash test runs 200 times for both durable implementations without a missing job
- [ ] Every mutation is found
- [ ] `TestSlowWorker_RunsTwice` exists and shows a double execution, and the README tells the author of a handler what follows from it
- [ ] A deployment of all workers loses no attempt: jobs in progress are finished or given back, and don't wait for the lease to expire
- [ ] `Dead` shows the payload, the last error, the number of attempts and all times, and `Redrive` has been tested
- [ ] `Stats` contains the age of the oldest waiting job
- [ ] `DESIGN.md` answers: what is on the disk before which answer? What happens to a key whose job is dead?
- [ ] `REPORT.md` contains the five measurements and the page with the recommendation

## Extensions

- **Groups.** Several groups read the same queue, and each job is done once *per group*. What does that change in the table and in the log? The [capstone](../00-orientation/05-capstone.md) needs the answer.
- **Priorities**, without letting the unimportant ones starve.
- **Fairness between customers**: one of them stores 500,000 jobs, and the others don't notice.
- **A limit** for how many jobs may be waiting, and what `Enqueue` does then ([Chapter 9](./09-lag-and-backpressure.md)).
- **A third implementation** on NATS JetStream. Which guarantees from the table are difficult there?

## Interview perspective

"Design a job queue" is asked often, and most answers stop at "a table with a status". You can go on: the lease with a token, the attempt that also counts dead workers, order per key and what happens if a key is stuck, one open transaction that slows down the queue. And you have numbers: up to which load PostgreSQL was enough for you. That's worth more than any opinion about Kafka.

## Further reading

- [What is `SKIP LOCKED` for in PostgreSQL 9.5?](https://www.2ndquadrant.com/en/blog/what-is-select-skip-locked-for-in-postgresql-9-5/) — Craig Ringer (type: article). Why it exists, and in how many ways queues in SQL were wrong before.
- [River](https://riverqueue.com/docs) — (type: documentation and source code). A job queue for Go on PostgreSQL. Compare its table and its decisions with yours, *after* you've made them.
- [Amazon SQS visibility timeout](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/sqs-visibility-timeout.html) — Amazon (type: documentation). The lease in the most used queue in the world.
