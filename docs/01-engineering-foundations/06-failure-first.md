---
title: "Failure first"
description: The habit of deriving mechanisms from what goes wrong — partial failure, the ambiguity of a timeout, why idempotency comes before locks — worked through a job that must run once an hour on twenty instances.
---

# Failure first

A monthly-invoice job used to run on one box. The box was retired and the job moved into the main service, which runs on twenty instances. On the first of the month, every customer receives twenty invoices. The retrospective concludes: "we need a distributed lock." Six weeks later, with the lock in place, a garbage-collection pause causes the lock to expire mid-run, a second instance takes over, and customers receive two invoices — the same bug, one order of magnitude rarer, and now with a lock to blame.

The team never asked the question this chapter is about. Not "what mechanism do we need?" but "**what can go wrong, at every step, and what must be true for that to be acceptable?**" Strong engineers ask it reflexively, before the happy path is designed. This chapter builds the habit by deriving a design from its failures, one at a time, until the remaining failures are ones you can name and accept.

:::tip[Predict first]
Twenty instances of a service. A job must run once an hour. Sketch a solution in three lines. Then list every way your solution can produce *zero* runs in an hour, and every way it can produce *two*. Aim for at least three of each. Write them down.
:::

## What partial failure means

Inside one process, failure is mostly total and mostly visible: a panic, an error return, a crash. Between two processes connected by a network, a call can fail in three ways that look identical to the caller:

1. The request never arrived (the network dropped it, the server was down).
2. The request arrived and was executed, and the *reply* was lost.
3. The request arrived and is still executing — the server is slow, or paused, or partitioned from you but not from its database.

The caller sees the same thing in all three cases: nothing, until its timeout fires. **A timeout is not a failure signal; it is the absence of a signal**, and the only tool a caller has. After a timeout, the caller does not know whether the operation happened. Every mechanism in distributed systems — retries, idempotency keys, leases, fencing tokens, consensus, transactional outboxes — exists to make some action safe *despite* that ambiguity. Module 11 makes this formal. For now, the operational rule:

> After a timeout, assume the operation may have happened, may not have, and may still be happening — and design the next step to be correct in all three cases.

The one property that makes retry safe under this rule is **idempotency**: performing an operation twice has the same effect as performing it once. Most of the design work in this chapter is making side effects idempotent; the coordination mechanism is secondary.

## The derivation

We want: a job runs once per hour across twenty instances, and its side effects (send invoices) happen once per invoice. We will build it up from the naive version, breaking each version with a failure, until what remains is a design whose residual failures we can state.

### Attempt 1: every instance runs a timer

Each instance runs the job at the top of the hour. **Failure:** twenty runs. This is the opening incident, and the "fix" people reach for is a lock. Hold that thought.

### Attempt 2: only one designated instance runs it

Configure instance `0` (or the one with the lowest ID, or a `LEADER=true` environment variable) to run the job. **Failures:** if that instance is restarting, deploying, or crashed at the top of the hour — zero runs. After an autoscaling event, which instance is `0`? During a rolling deploy there are two instances that both believe they are `0` for thirty seconds. This attempt trades "always too many" for "sometimes none, sometimes two", which is not obviously better.

### Attempt 3: claim a row in the database

The instances already share a database. Use it as the coordinator: a row per job, and an atomic update that succeeds for exactly one claimant.

```sql
CREATE TABLE job_leases (
  name            text PRIMARY KEY,
  holder          text,
  generation      bigint      NOT NULL DEFAULT 0,
  expires_at      timestamptz NOT NULL DEFAULT '-infinity',
  last_started_at timestamptz NOT NULL DEFAULT '-infinity',
  finished_hour   timestamptz NOT NULL DEFAULT '-infinity'  -- used by Attempt 4
);
INSERT INTO job_leases (name) VALUES ('invoices');
```

```sql
-- Attempt 3: claim the hourly slot. Exactly one concurrent caller sees one row updated.
UPDATE job_leases
   SET holder = $1, last_started_at = now()
 WHERE name = 'invoices'
   AND last_started_at < date_trunc('hour', now());
```

A transactional database serializes concurrent updates to the same row: twenty instances issue this at 10:00:00 and exactly one gets "1 row updated" — **[Guaranteed]** by row-level locking and the atomicity of a single-statement update in any serious relational database. The others get "0 rows" and stand down. This is a compare-and-set, and it is the primitive under every lock you will ever build.

Now break it.

**Failure 3a — the claimer dies after claiming, before running.** The row says this hour is taken; nobody runs the job; at 11:00 it runs again. Zero runs for that hour. Is that acceptable? For a cleanup job, yes. For invoices, a late run is probably acceptable and a missed one is not. We need the claim to *expire* if the work does not complete.

**Failure 3b — the job takes longer than an hour.** The 10:00 run is still going at 11:00; another instance claims 11:00 and starts a second run alongside it. Two concurrent runs. We need the claim to represent *ownership for a duration*, not a timestamp.

**Failure 3c — the claim itself times out.** The instance sends the `UPDATE`, the connection drops, and it never learns whether it got the row. If it retries, the retry sees `last_started_at` is now this hour and returns 0 rows — *because the first attempt succeeded* — and the instance concludes someone else has it. Nobody runs the job. This is the timeout ambiguity from the first section, and the fix is to be able to *ask who holds it*: use a holder ID that is unique per attempt (instance ID plus a random suffix), and after an ambiguous failure, read the row back — if `holder` is ours, we own it.

**Failure 3d — clocks.** Twenty instances with twenty clocks decide when "the top of the hour" is. Use the database's clock (`now()`) for every time comparison, as above, so there is one clock. This does not make the database's clock correct; it makes it *consistent*, which is what matters here.

### Attempt 4: a lease with renewal

Ownership for a duration, renewed while the work continues, expiring if the holder dies. And one more change: the row now says which hour is *finished*, not only which one was *started*. If a claim asked for "not started yet", then after a crash nobody could take over in the same hour, because the dead holder has started it.

```sql
-- Attempt 4: claim the lease if it is free or expired, and this hour is
-- not finished. Returns the new generation and the hour that the run is for.
-- No rows: somebody else holds it, or this hour is done.
UPDATE job_leases
   SET holder          = $1,
       generation      = generation + 1,
       expires_at      = now() + ($2 * interval '1 second'),
       last_started_at = now()
 WHERE name = $3
   AND expires_at < now()
   AND finished_hour < date_trunc('hour', now())
RETURNING generation, date_trunc('hour', now());

-- Renew: only if we still hold it at the same generation and it has not expired.
UPDATE job_leases
   SET expires_at = now() + ($2 * interval '1 second')
 WHERE name = $3 AND holder = $1 AND generation = $4 AND expires_at >= now()
RETURNING generation;

-- Finish: this hour is done, and the lease is free for the next one.
UPDATE job_leases
   SET finished_hour = $4, expires_at = now()
 WHERE name = $1 AND holder = $2 AND generation = $3;
```

The hour is remembered at the claim and written at the end. A run for 10:00 that ends at 11:05 marks 10:00 as finished, so the run for 11:00 is late and not lost.

In Go, the shape of the runner — claim, heartbeat, run, stop the job if the heartbeat fails, record the end:

```go
// lease is a claimed run: its fencing token, and the hour it is for.
type lease struct {
	gen  int64
	hour time.Time
}

// claim tries to take the lease for name. ok is false if someone else
// holds it, or if this hour's run is already finished.
func claim(ctx context.Context, db *sql.DB, name, holder string,
	ttl time.Duration) (l lease, ok bool, err error) {

	err = db.QueryRowContext(ctx, claimSQL, holder, ttl.Seconds(), name).
		Scan(&l.gen, &l.hour)
	if errors.Is(err, sql.ErrNoRows) {
		return lease{}, false, nil
	}
	return l, err == nil, err
}

// runLeased claims the lease, keeps it renewed while job runs, and cancels
// job if renewal ever fails: a job that cannot prove it holds the lease
// must stop making side effects.
func runLeased(ctx context.Context, db *sql.DB, name, holder string,
	ttl time.Duration, job func(ctx context.Context, gen int64) error) error {

	l, ok, err := claim(ctx, db, name, holder, ttl)
	if err != nil || !ok {
		return err // nil error + !ok means "not ours this hour"
	}

	jobCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	go func() {
		t := time.NewTicker(ttl / 3)
		defer t.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-t.C:
				var g int64
				err := db.QueryRowContext(jobCtx, renewSQL,
					holder, ttl.Seconds(), name, l.gen).Scan(&g)
				if err != nil { // lost the lease, or cannot reach the database
					cancel(fmt.Errorf("lease renewal failed: %w", err))
					return
				}
			}
		}
	}()

	if err := job(jobCtx, l.gen); err != nil {
		return err // not finished: after ttl, somebody tries this hour again
	}
	_, err = db.ExecContext(ctx, finishSQL, name, holder, l.gen, l.hour)
	return err
}
```

Renewing every `ttl/3` gives two chances to renew before expiry, so a single slow query does not lose the lease. The runner cancels the job's context the moment it cannot prove ownership; a well-behaved job checks its context between side effects.

Break it.

**Failure 4a — the holder crashes mid-run.** The lease expires after `ttl`; another instance claims and runs. The job ran *at least once*, and the second run may repeat side effects the first run completed before crashing: some customers get two invoices. **The lease did not, and cannot, prevent this.** No coordination mechanism can, because the crash happened after the side effect and before any record of it. The only fix is at the side effect: make it idempotent.

```sql
-- The side effect carries its own idempotency key. A second run is harmless.
INSERT INTO invoices_sent (invoice_id, sent_at) VALUES ($1, now())
ON CONFLICT (invoice_id) DO NOTHING;
```

If the invoice email goes through an external provider, the same rule applies there: pass the invoice ID as the provider's idempotency key (most support one), or record "sent" in your database *before* calling the provider and accept a rare lost email over a rare duplicate — a trade-off to make explicitly, not by accident.

This is the central lesson of the chapter: **idempotent side effects are the primary mechanism; the lock is an optimization** that reduces wasted work and narrows race windows. A design with idempotent side effects and no lock is *correct* (just wasteful); a design with a perfect lock and non-idempotent side effects is *wrong*.

**Failure 4b — the lease expires while the holder is still running.** A 40-second garbage-collection pause, a network partition between the holder and the database, a stop-the-world during a VM migration: the holder does not renew, the lease expires, a second instance claims it. The first instance wakes up, has not yet seen its context cancelled, and continues making side effects. Two runners. Idempotency at the side effect handles the *duplicate* problem, but there is a subtler one: the two runners may now interleave their writes in an order that corrupts state — the stale runner overwriting something the new runner computed.

This is what the `generation` column is for. It is a **fencing token**: every claim increments it, every write the job makes can carry it, and the *destination* of the write rejects tokens older than the newest it has seen. Within the same database, do the check in the same transaction as the write:

```sql
-- Fenced write: refuse to act on behalf of a stale generation. FOR SHARE makes
-- a new claim wait until this statement has committed, so none slips in between.
WITH lease AS (
  SELECT generation FROM job_leases WHERE name = 'invoices' FOR SHARE
)
INSERT INTO invoices_sent (invoice_id, sent_at, generation)
SELECT $1, now(), $2 FROM lease WHERE lease.generation = $2
ON CONFLICT (invoice_id) DO NOTHING;
```

If the insert affects zero rows and the invoice was not already sent, the runner has been fenced out and must stop. For side effects *outside* the database — the email provider — fencing only works if the destination checks the token, which it will not; there, you are back to idempotency keys and a stated acceptance of the race. [Module 13](../13-consensus-and-coordination/10-locks-and-leases.md) revisits fencing when the coordinator is a consensus system and the stakes are higher.

**Failure 4c — the database is down.** Nobody can claim; the job does not run; it runs when the database returns. The database was already the service's single point of failure; the job has not added a new one. This is a feature of using the thing you already depend on as the coordinator — and a reason to be suspicious of a design that adds Redis or ZooKeeper *only* for this job, because it adds a failure domain for a problem the existing one could solve.

### What remains

The design: a lease row with a generation, a runner that renews and cancels, idempotent side effects keyed by invoice ID, fenced writes inside the database, and idempotency keys at the external provider. Its residual failures, stated:

- A run can be **late** by up to `ttl` after a crash. Acceptable for invoices; choose `ttl` accordingly.
- Two runners can **overlap briefly** after a pause; their database writes are fenced and their external calls are idempotent; the overlap wastes work and cannot produce duplicates or corrupt state *in the database*. External systems without idempotency keys can still see duplicates in this window; that is a known, bounded risk.
- If the **database is unavailable**, the job waits. That was already true of the service.

Everything else — twenty runs, zero runs from a single bad instance, two runs from a long job, silent loss from a claim timeout — has been designed out, and we can say why.

### And the alternative

Notice what was never asked: *should this job run inside the twenty-instance service at all?* A single scheduled task — a Kubernetes `CronJob`, a systemd timer, a managed scheduler — runs one process, retries on failure, and needs none of the above except idempotent side effects. It needs those anyway: it retries, and [Kubernetes itself promises](https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/#job-creation) a run only "approximately once" per scheduled time. At twenty instances and one job, that is probably the right design, and the lease is the right design when the job is one of many, must run in the service's process, or must fail over in seconds rather than minutes. Deriving the complex design is how you learn what the simple one is giving up; choosing the simple one when it suffices is judgment, and Module 23 is about that.

## The walkthrough, as a method

The derivation above is one instance of a general procedure. For any sequence of steps that has side effects, build this table before writing code:

| Step | Fails *before* | Fails *after* (reply lost) | Is slow / hangs | Is retried | Process dies here |
|---|---|---|---|---|---|
| Claim lease | no run this hour → acceptable (late) | we hold it but do not know → read back holder | other claimers wait `ttl` | idempotent via holder ID | lease expires; another claims |
| Send invoice N | not sent; next run sends | sent but unrecorded → dup on retry unless keyed | job cancelled by renewal failure | keyed by invoice ID → harmless | as "fails after" |
| Record sent | recorded? no → resend → keyed | recorded; retry hits conflict → harmless | holds a transaction; keep it short | harmless | as "fails after" |
| Finish the hour | hour still open → run again → keyed | finished, but we do not know → a repeat finds it done | next claim waits for `ttl` | same values → harmless | as "fails before" |

Every cell must contain either "harmless", "acceptable because …", or a mechanism. A cell you cannot fill is a bug you have not met yet.

Apply the same table to a familiar flow — *user signs up: create account, send welcome email, add to CRM* — and the "fails after" column immediately exposes the dual-write problem (account created, CRM call lost, retry creates a duplicate CRM contact) that [Module 14](../14-messaging/10-outbox-and-cdc.md) resolves with the transactional outbox. The method finds the problem before the mechanism is known; that is the point of learning it first.

## The questions, for this design

The ten questions from Chapter 1, applied to the lease, briefly — because you should now be able to answer them yourself:

*Why does it exist?* To make one of twenty instances responsible for a job without a single point of failure. *What does it assume?* One database, one clock, jobs that check their context, `ttl` longer than a GC pause and shorter than an acceptable delay. *What does it cost?* One row, a few queries an hour, and a runner that is more complex than a timer. *When it fails?* Late runs, brief overlaps, and it waits when the database is down. *At 10×?* Two hundred instances hitting one row at the top of the hour is a burst of two hundred row-lock waits — fine. *At 100×?* Ten thousand jobs on one table is a hot table and a design smell; partition by job, or use a coordination service built for it. *Alternatives?* A single scheduler; a consensus-backed lock service; a queue with one consumer. *When not?* When a single scheduled task suffices; when the side effects cannot be made idempotent (then no design is safe, and the problem is upstream).

## Experiment

The claim under test: *the lease survives the failures it was designed for, and idempotency — not the lease — prevents duplicates.*

This experiment needs PostgreSQL in Docker; the lab chapter shows the setup. Build a small program from the code above (this is the implementation exercise below) and:

1. Run five copies with a 5-second `ttl` and a job that "sends" 100 invoices at 50 ms each, recording each in `invoices_sent`. Confirm exactly one copy runs the job per hour (use a one-minute "hour" for the test — `date_trunc('minute', now())` — and start at the beginning of a minute).
2. Kill the running copy with `kill -9` after 2 seconds. Observe: the lease expires after `ttl`, another copy claims, and `invoices_sent` ends with exactly 100 rows: in our run, 38 from the first copy and 62 from the second.
3. Remove the primary key of `invoices_sent` and the `ON CONFLICT` clause, and repeat step 2. Count the duplicates (138 rows for 100 invoices in our run). This is the failure the lock was supposed to prevent and cannot.
4. Pause the running copy with `kill -STOP` for longer than `ttl`, let another copy claim, then `kill -CONT` the first. It stops by itself almost at once, because its heartbeat fires on waking up. So take that away: a job that ignores its context. Without the `generation` check, it goes on writing next to the new holder (62 more rows in our run). With the check, all of these writes have no effect. Verify both.

## Exercises

1. **Design.** Build the failure table for *charge the customer's card, then send a receipt, then mark the order paid*. Identify the step at which a crash produces a charged customer with an unpaid order, and design the flow so every cell is filled.
2. **Debugging.** A colleague's job claim is `UPDATE jobs SET last_run = now() WHERE name = $1 AND last_run < now() - interval '59 minutes'`, retried up to three times on any error. Explain precisely how it produces an hour with zero runs, and how it produces two runs in one hour.
3. **Design.** Three jobs: a one-time data migration that must run *at most once, ever*; a temp-file cleanup that must run *at least once* a day; the invoice job that must run *exactly once* per invoice. For each, state which of the mechanisms in this chapter are necessary, which are optional, and which are impossible.
4. **Implementation.** Implement `runLeased` against PostgreSQL as a runnable program and perform the experiment above. Keep it; it becomes part of the [durable job queue](../14-messaging/14-project-job-queue.md) in Module 14.
5. **Estimation.** Two hundred instances each attempt the claim at the top of every hour, plus renewals every 3 seconds from the holder. Estimate the database load. Then estimate it for 5,000 jobs with the same pattern. At which point does the design need to change, and to what?

## Common misconceptions

- **"We need a distributed lock."** Usually you need idempotent side effects; the lock is an optimization on top. A lock without idempotency is wrong; idempotency without a lock is merely wasteful.
- **"Exactly-once is possible if we are careful."** Exactly-once *delivery* is impossible under the timeout ambiguity; exactly-once *effect* is achievable by making the effect idempotent. The distinction is the whole subject of Module 11.
- **"A timeout means it failed."** A timeout means you do not know. Design the next step to be safe in all three cases.
- **"The database is a single point of failure, so we should not use it for coordination."** It is already your single point of failure. Adding a second system for coordination adds a second failure domain and a consistency problem between them.
- **"The lease expiring while the holder is running is a rare edge case."** It is the *normal* case under a GC pause, a VM migration, or a partition, and it is the reason fencing tokens exist. Rare is not never; at scale, rare is daily.

## Interview perspective

"How would you make sure a job runs exactly once?" is asked to see whether you reach for a mechanism or for the failure analysis. A strong answer starts with "exactly once *what* — the run or the effect?", makes the side effects idempotent first, then adds a lease with a fencing token, then names the residual failures and their acceptability, and finally asks whether a single scheduler would do. A weak answer says "Redis `SETNX` with a TTL" — which is Attempt 3 with a worse clock story, and which loses under Failure 4b in exactly the way this chapter derived. Follow-ups: "what if the job takes longer than the TTL?", "what if the process is paused?", "what if the lock service is down?", and "what if the side effect is an external API?" — every one is answered above.

## Solution to the prediction

If your three-line solution was a database claim or a lock, the zero-run cases you should have found: the claimer crashes after claiming; the claim times out and the retry sees it as taken; the designated instance is down at the hour. The two-run cases: the job outlasts the hour or the TTL; a pause makes the holder lose the lease without noticing; a crash after side effects but before recording them triggers a re-run. If you found the retry-after-timeout case (3c), you are already reasoning failure-first.

## Summary

- Between processes, a call can be lost, executed with a lost reply, or still running; a timeout does not distinguish them; design the next step for all three.
- Idempotent side effects are the primary mechanism for correctness under retry and crash; locks and leases reduce waste and narrow races but cannot prevent duplicates after a crash.
- A lease is a compare-and-set with an expiry and a renewal; it needs a fencing token to be safe under pauses and partitions, and fencing works only where the destination checks the token.
- Use the coordinator you already depend on before adding another failure domain; ask whether a single scheduler makes the whole problem disappear.
- Build the failure table — before, after, slow, retried, dies here — for every side-effecting flow, before writing the happy path.

## Further reading

- [How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html) — Martin Kleppmann (blog, 2016). The fencing-token argument in full, written as a critique of Redlock; the reply from Redis's author, and the reply to the reply, are worth reading for the shape of the disagreement.
- [Designing Data-Intensive Applications](https://dataintensive.net/) — Martin Kleppmann (book). Chapter 8, "The Trouble with Distributed Systems", is the long form of this chapter's first section; read it before Module 11.
- [Idempotency Keys](https://docs.stripe.com/api/idempotent_requests) — Stripe API documentation (docs). A production example of an external system that accepts idempotency keys, and what it promises about them; the pattern to demand from any provider you call.
