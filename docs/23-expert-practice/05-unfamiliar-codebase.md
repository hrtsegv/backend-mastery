---
title: "25 attempts allowed, and it gave up after one"
sidebar_label: "An unfamiliar codebase"
description: "Reading a large system you've never seen, in one day: the timetable, the map, one path, the central row, predictions proven with the real library, and a written analysis, with River, a job queue on PostgreSQL, as the example."
---

# 25 attempts allowed, and it gave up after one

*This story is constructed. What the software does in it is real, and you can run it.*

A customer didn't get an invoice. Invoices are made by a job queue, [River](https://github.com/riverqueue/river), which keeps its jobs in PostgreSQL. The team chose it because a job is tried up to 25 times. The row says:

```text
kind     state      attempt  max_attempts  errors
invoice  discarded  1        25            Stuck job rescued by JobRescuer
```

Discarded, after one attempt of 25. The log from that hour shows a deploy: the old process was killed. The word "rescued" doesn't sound like losing something, either.

The team has used River for a year. Nobody has read a line of it. Now somebody has to, and there are 50,000 lines and one afternoon.

This is the first of the seven [graduation assessments](../00-orientation/06-graduation.md): a cold read. This chapter does one from beginning to end. **Because it's shown here, you can't use River for your own assessment.**

:::tip[Predict first]
A worker gets `kill -9` in the middle of a job. (a) How does River find out that the worker is dead? (b) With the default settings, when does the job run again: after seconds, after a minute, or after an hour? (c) Another worker isn't dead, only very slow. Its job has been given to a second worker. Now the first one reports "done". Does River believe it?
:::

## The timetable

A cold read fails in one of two ways: you read all day and write nothing, or you write what the README says. A timetable helps against both. For one working day:

| Time | Step | Result |
|---|---|---|
| 0:30 | Map | a list of the parts, with sizes |
| 0:30 | Questions | three, and one of them is the main one |
| 2:00 | One path | a list of functions, with files |
| 1:00 | The center | the main structure and its rules |
| 1:30 | Proof | a program that confirms or refutes you |
| 1:30 | Writing | one or two pages |
| 1:00 | Reserve | it will be used |

The proof is the step that people leave out. It's also the only one that can tell you you're wrong.

## The map: 30 minutes

I use version **v0.51.3** from here on.

```bash
git clone --depth 1 --branch v0.51.3 \
  https://github.com/riverqueue/river
cd river
find . -name '*.go' ! -name '*_test.go' | xargs cat | wc -l
find . -name '*_test.go' | xargs cat | wc -l
ls internal internal/maintenance
```

50,062 lines of Go, and 47,525 lines of tests. That's a good sign and a hint: *the tests are half of the documentation.* The names in `internal/maintenance` tell a story of their own:

```text
job_cleaner.go      job_rescuer.go    job_scheduler.go
queue_cleaner.go    reindexer.go      periodic_job_enqueuer.go
queue_maintainer_leader.go
```

So there are tasks in the background, one of them "rescues", and there's a *leader*. Nobody has read any code yet, and the main question is there:

> **A worker is killed in the middle of a job. Who notices, when, and what happens to the job?**

It's a good question, because its answer leads through the whole system: taking a job, running it, the row, the background tasks, the leader.

## One path: two hours

**Taking the job.** Search for `SKIP LOCKED`, and you're at `JobGetAvailable` in [`river_job.sql`](https://github.com/riverqueue/river/blob/v0.51.3/riverdriver/riverpgxv5/internal/dbsqlc/river_job.sql). Shortened:

```sql
UPDATE river_job
SET state = 'running',
    attempt = river_job.attempt + 1,
    attempted_at = now(),
    attempted_by = array_append(...)
FROM locked_jobs           -- FOR UPDATE SKIP LOCKED
WHERE river_job.id = locked_jobs.id
RETURNING river_job.*;
```

Look at what's *missing*. There's no lease with an end, and no heartbeat. After this statement, the lock on the row is gone. All that's left of the worker is the word `running` and a time.

**Running it.** `execute` in [`job_executor.go`](https://github.com/riverqueue/river/blob/v0.51.3/internal/jobexecutor/job_executor.go) puts a timeout on the context (default: one minute) and calls your `Work`. The timeout is a *request*. If your code doesn't look at the context, it goes on.

**The death.** The process is gone. Nobody writes anything. So who notices? `running` appears in one more place:

```sql
SELECT * FROM river_job
WHERE state = 'running'
  AND attempted_at < @stuck_horizon   -- shortened
```

That's `JobGetStuck`, called by [`job_rescuer.go`](https://github.com/riverqueue/river/blob/v0.51.3/internal/maintenance/job_rescuer.go). So River **doesn't notice a death at all. It notices that a job is old.** The limit is `RescueStuckJobsAfter`, by default one hour, and it's checked every 30 seconds.

**The decision.** `makeRetryDecision` begins like this (shortened):

```go
workUnitFactory := s.Config.WorkUnitFactoryFunc(job.Kind)
if workUnitFactory == nil {
	// "Attempted to rescue unhandled job kind, discarding"
	return jobRetryDecisionDiscard, time.Time{}
}
```

There's the invoice. The rescuer runs only in the *leader*. The leader is any one of the processes. If it was the one that sends mails, it doesn't know the kind `invoice`, and it throws the job away. The number of attempts isn't even looked at.

Is it a bug? No, and here comes the lesson. In [`client.go`](https://github.com/riverqueue/river/blob/v0.51.3/client.go), above another setting, there's this comment:

> A leader's rescuer still handles stuck jobs across all queues and discards those whose kinds it doesn't know. Clients with partial worker registries should use LeaderElectionDisabled […]

The authors knew it and wrote it down, at a place that you only read if you're looking for `FetchOnlyKnownKinds`.

## The center: one hour

Every system has one structure around which everything turns. Here it's the row in `river_job`, and its heart is `state`. Write down who may change it, and *under which condition*:

| Who | From → to | Condition |
|---|---|---|
| fetch | available → running | row lock, skip locked |
| worker's report | running → any end | **state is running** |
| rescuer | running → retryable, discarded | running, *and* old enough |

Look at the second line. This is the condition with which a worker reports its result (shortened):

```sql
WHERE river_job.id = job_input.id
  AND river_job.state = 'running'
```

It asks "is this job running?", and not "is it *my* attempt that's running?". Now think of [fencing](../13-consensus-and-coordination/10-locks-and-leases.md): a slow worker, whose job has been given to somebody else, comes back. The state is `running` again, because of the second worker. **So the report of the first one counts for the second one.**

That's a prediction. It comes from reading, so it may be wrong.

## Experiment

`rescuelab` uses the real library, a real PostgreSQL and a real `kill -9`. To avoid waiting an hour, it lets jobs be rescued after 3 seconds.

```bash
docker run -d --rm --name rescuelab-pg \
  -e POSTGRES_PASSWORD=lab -p 127.0.0.1:55439:5432 postgres:18
export DATABASE_URL=postgres://postgres:lab@127.0.0.1:55439/postgres
cd projects/labs
go run ./23-expert-practice/rescuelab
docker stop rescuelab-pg
```

| Case | What was predicted | What happened |
|---|---|---|
| the worker is killed, another one knows the job | runs again, late | second attempt after 33 to 36 s |
| killed, and the leader doesn't know the kind | discarded | `discarded`, attempt 1 of 25 |
| slow worker reports success during attempt 2 | its report counts | `completed` while attempt 2 is running |
| slow worker reports an error during attempt 2 | a third one begins | attempts 2 and 3 ran *at the same time* |

*(Three runs on Linux 6.8 with Go 1.26.6, PostgreSQL 18.7 and River v0.51.3, always with the same outcome. The last case was added after the first run, so it has run twice.)*

Two results deserve a second look.

**More than 30 seconds, although the limit was 3.** The background check runs every 30 seconds, and the first round came too early. So the real waiting time is the limit *plus* up to one interval.

**In the third case, attempt 2 failed afterwards, and nobody learned about it.** The row stayed `completed`, and its error wasn't recorded. If attempt 1 had really done the work, that's fine. The point is that two were working at the same time, so **the job itself has to stand being run twice.** River says that openly, in the comment on `RescueStuckJobsAfter`.

1. Set `rescueAfter` to 1 second and `jobTimeout` to 2. What does River say, and at what moment?
2. Give `partial` a second client that knows `invoice`, and use `LeaderElectionDisabled: true` for the mailer. What happens to the job now?

## The analysis

This is what you hand in: one or two pages that a person who knows the system would sign. The [assessment](../00-orientation/06-graduation.md) asks for six things and three worries. Try it yourself with the notes above before you open mine.

<details>
<summary>An example</summary>

**River v0.51.3: what happens to a job whose worker dies**

*Responsibility.* River runs jobs from a PostgreSQL table, at
least once. It doesn't protect a job from running twice.

*Data flow.* Insert → `JobGetAvailable` (`river_job.sql`) sets
`running` → `JobExecutor.execute` calls `Work` with a timeout →
the result is written with `JobSetStateIfRunningMany`.

*Concurrency.* Fetching is protected by `FOR UPDATE SKIP LOCKED`,
only for the moment of fetching. After that, there's no lock and
no lease. Background tasks run in one elected leader.

*Persistence.* Everything is in the row: state, attempt, time,
errors. A dead process loses nothing except its progress.

*Failure.* Death isn't detected. `JobRescuer` (`job_rescuer.go`)
looks every 30 s for jobs that have been `running` for longer than
`RescueStuckJobsAfter` (default: 1 h). It sets them to `retryable`
or `discarded`.

*Where the rules are enforced.* In the `WHERE` conditions of the
SQL. The rescuer checks state *and* age. The worker's report
checks only the state, not the attempt.

**Three worries in production**

1. *A leader that doesn't know a kind discards the job*, on
   attempt 1 of 25. Proven. Remedy: `LeaderElectionDisabled` for
   every process that doesn't know all kinds, and an alarm on
   `discarded` with `attempt < max_attempts`.
2. *A slow worker can finish the attempt of another one, or start
   a third.* Proven. Remedy: jobs look at their context, and
   effects have a key per job (Module 14).
3. *After a crash, a job rests for up to an hour.* Partly
   measured: with a limit of 3 s, it took 33 to 36 s. Remedy:
   short timeouts and a lower limit, and an alarm on the age of
   the oldest `running` job.

*Not examined:* the other databases, unique jobs, periodic jobs,
what happens when the leader itself dies.

</details>

The last line matters. **What you didn't look at belongs in the analysis.** It's what a reader would otherwise believe you had checked.

## Exercises

1. The invoice team wants to be sure that this can't happen again. Which *one* query do you put on the dashboard?
2. How would you change the SQL so that a late report no longer counts? What could it break?
3. A colleague reads your analysis and says: "A lease with a heartbeat would be better, so that a death is noticed in seconds." Give one reason for it and two against it.
4. Do a cold read of your own, half a day, with a system you use and have never read. Hand in one page. Don't use one that the book has already dissected.

<details>
<summary>Solutions</summary>

1. The jobs that were given up before their attempts were used:

   ```sql
   SELECT kind, count(*)
   FROM river_job
   WHERE state = 'discarded'
     AND attempt < max_attempts
     AND finalized_at > now() - interval '1 day'
   GROUP BY kind;
   ```

   It finds the *effect*, so it also helps if the cause is a
   different one next time.
2. Compare the attempt: `AND river_job.attempt = @my_attempt`. The
   attempt goes up with every fetch, so it's already a fencing
   number. It could break features that change `attempt` on
   purpose, such as putting a job back without counting it: look
   for all writers of `attempt` first. It also doesn't prevent two
   from *working* at once, only the wrong bookkeeping. And before
   you propose it: search the project's issues. Perhaps it was
   discussed.
3. For: a dead worker is noticed in seconds instead of an hour.
   Against: every running job costs regular writes, and in
   PostgreSQL each one leaves an old row version behind
   (Module 8). And a process that pauses for longer than its lease
   counts as dead, so you still get two at once, only sooner. The
   job has to stand running twice in both designs.
4. Check yourself: does every claim have a file and a function? Is
   the version there? Have you run at least one of the three
   worries? Is there a sentence about what you didn't look at? If
   you can, show it to somebody who works on the system.

</details>

## Common misconceptions

- **"First I'll read the architecture document."** Skim it for the map. It describes what was planned.
- **"I've found a bug in a famous project!"** Search for the comment and the issue first. In most cases it's known, and written down where you didn't look.
- **"The proof takes too long."** It took one program here, and it's what separates "I think" from "I've seen it".
- **"More pages show more work."** They show that you couldn't choose.

## What breaks this approach?

- **The question is chosen so that it's easy.** "How is a job inserted?" has an answer and no value. Ask about death, slowness, or two at once.
- **The main path is generated or in SQL.** If you only search `.go` files, you miss the most important conditions. In River, they were in one `.sql` file.
- **You believe names.** "Rescuer" may discard.
- **No reserve.** The first path is often the wrong one. In a system with several languages or drivers, first make sure which one you use.

## Interview perspective

Some companies give you an unknown repository and an hour. They watch how you *begin*. Weak: open `main.go` and read down. Strong: "I'd like to answer one question: what happens to a job if the process dies. I'll look for where the state is written." Say your guesses aloud, and mark them as guesses: "I expect a heartbeat here. There isn't one, so there must be a search by age." Being visibly wrong and correcting yourself makes a good impression. Typical follow-up: "What would worry you if you were on call for this?"

## Solution to the prediction

(a) It doesn't. It finds jobs that have been running for too long. (b) After about an hour: one hour is the limit, and it's checked every 30 seconds. (c) Yes. It checks that the job is running, not whose attempt it is.

## Summary

- A cold read has a timetable, one main question, and a page at the end.
- Ask about death, slowness, and two at once. The answer leads through the whole system.
- Find the central structure, and write down who may change it, under which condition.
- Reading gives predictions. Run the important ones.
- Write down what you didn't examine.

## Further reading

- [River's documentation](https://riverqueue.com/docs) — (type: documentation). Read it *after* the code this time, and note what would have saved you an hour.
- [How to Read Code](https://github.com/aredridel/how-to-read-code/blob/master/how-to-read-code.md) — Aria Stewart (type: article). Which kinds of code there are, and why each is read differently.
- [Reading large codebases](../01-engineering-foundations/08-reading-large-codebases.md) — Module 1 of this book. The ten steps that the timetable is built on.
