---
title: "One million runs, and the error showed itself 14 times"
sidebar_label: Every interleaving
description: "Concurrency errors depend on the order of steps, and the scheduler hardly ever chooses the bad one. Choose the order yourself: at random, with priorities, or all of them. Six scenes measured, plus the same question for a database, where a test for a race was green in 200 of 200 runs."
---

# One million runs, and the error showed itself 14 times

*This story is constructed. The numbers are measured below.*

A shop has a cache in front of its database. When a price changes, the writer updates the database and then deletes the entry from the cache. Once every few weeks, an old price stays in the cache for hours.

It takes five steps in this order:

1. The reader asks the cache: nothing there.
2. The reader reads the *old* price from the database.
3. The writer writes the new price.
4. The writer deletes the entry from the cache. (There's none.)
5. The reader puts the old price into the cache.

A test starts both at the same time and checks the cache afterwards. It's green. The team runs it a thousand times, and it's green. We've run it a million times: the error showed itself **14 times**.

:::tip[Predict first]
You write a small scheduler that lets only one goroutine run at a time and decides after each step who goes next. (1) If it chooses *at random* each time, how often does this scene show the error? (2) Suppose the writer makes 20 more harmless steps between 3 and 4. How often then? (3) How many different orders are there for two goroutines with 3 steps each? With 20 each?
:::

## Why more runs don't help

[Module 5](../05-go-concurrency/12-testing-concurrent-code.md) showed the problem: the window is a few nanoseconds wide, and the scheduler has no interest in hitting it. `-race` stays silent, because each access is protected by a mutex. It's a *race condition* and not a *data race*.

The remedy there was a seam: hold a goroutine at exactly the right place. This works very well if you **already know** the place. This chapter is about finding the order that you haven't thought of.

## The scheduler is you

`internal/sched` is a scheduler of about 200 lines. Every goroutine calls `t.Step("…")` before it touches something that's shared. `Step` hands over control and waits until it's allowed to continue. So exactly one goroutine is running at any time, and an order is nothing but a list of numbers: `0 0 1 1 0`.

```go
r.Go("reader", func(t *sched.Thread) {
	t.Step("ask the cache")
	if cache == 0 {
		t.Step("read the database")
		v := db
		t.Step("fill the cache")
		cache = v
	}
})
r.Go("writer", func(t *sched.Thread) {
	t.Step("write the database")
	db = 2
	t.Step("empty the cache")
	cache = 0
})
```

A list of numbers can be repeated, varied, and searched through. That gives you three ways of choosing.

**At random.** At each step, one of the goroutines that can continue.

**With random priorities (PCT).** Each goroutine gets a random priority, and the one with the highest *always* runs. At one or two randomly chosen steps, whoever is running falls to the last place. This sounds clumsy, and it comes with a [proof](https://people.cs.rutgers.edu/~sn349/papers/asplos2010.pdf): with n goroutines, k steps and an error that needs d steps in the right order, *each run* finds it with a probability of at least 1 / (n · k^(d−1)). **[Guaranteed]** (as a mathematical statement)

**All of them.** One after the other, like counting.

### Random or priorities?

How often does *one* run show the error? 20,000 runs each:

| Scene | Random | Priorities | Promise of PCT |
|---|---:|---:|---:|
| Old value in the cache | 5.9% | 9.8% | 10% |
| … the writer has 5 more steps | **0.1%** | 5.1% | ≥ 5% |
| … the writer has 20 more steps | **0** | 2.1% | ≥ 2% |
| A connection survives `Close` | 13.0% | 7.4% | ≥ 7.1% |
| Deadlock with two locks | 75% | 25.5% | ≥ 6.2% |
| Two workers, one job | 3.3% | **23.7%** | ≥ 0.3% |

(9.8% against a promise of 10% is within the accuracy of 20,000 runs.)

Any controlled order beats the real scheduler by a factor of thousands: 5.9% against 0.0014%.

The second and third rows show the weakness of random choice. The reader has to *stand still* while the writer makes seven steps. If a coin is tossed at each step, that's 1/2⁷. With 22 steps, it practically never happens. In real life, however, it's perfectly normal that one goroutine pauses for a long time: a garbage collection, a slow network, a container without CPU time. Priorities create exactly these long pauses, because whoever is at the end of the queue waits until all others are finished.

**[Common practice]** Use both. Random choice finds errors that need many quick changes, and priorities find those that need long pauses.

### All of them

| Scene | 1 switch | 2 switches | All orders |
|---|---:|---:|---:|
| Old value in the cache | 1 of 5 | 1 of 9 | 1 of 10 |
| … 5 more steps | 1 of 10 | 1 of 34 | 1 of 120 |
| … 20 more steps | 1 of 25 | 1 of 109 | 1 of 2,300 |
| Survives `Close` | 1 of 6 | 1 of 7 | 1 of 7 |
| Deadlock | 4 of 6 | 6 of 8 | 6 of 8 |
| Two workers, one job | 12 of 54 | 15 of 94 | 15 of 168 |

A "switch" means here: taking a goroutine away from the processor although it could go on. If it waits or is finished, changing is free.

The number of all orders explodes. For two goroutines with n steps each:

| Steps each | 3 | 5 | 10 | 20 | 40 |
|---|---:|---:|---:|---:|---:|
| Orders | 20 | 252 | 184,756 | 1.4 × 10¹¹ | 1.1 × 10²³ |

But look at the column "1 switch". **Every one of the six errors shows itself with a single switch at the right place.** With only one switch allowed, the number of orders grows roughly like the number of steps: 25 instead of 2,300. That's no accident of our examples. The authors of PCT expect the same of real errors, and their experiments support it: the depth is small, often 1 or 2. **[Approximation]**

So the systematic search has an order: first all runs with no switch, then all with one, then with two. What you find first is also the simplest explanation:

```text
two workers, one job, switches: 1
  w1: take the job
  w1: work
  w1: am I still the owner?          ← yes
  clock: the lease expires
  w2: take the job
  w2: work, … , write the result
  w1: write the result               ← overwrites
```

You know this one from [Module 13](../13-consensus-and-coordination/10-locks-and-leases.md). The check and the write are two steps, and between them there's room for a whole other life.

## How do you get this into your own code?

Nobody writes `t.Step()` into their production code. It isn't necessary either. In a backend, most shared state is behind an *interface*: the cache, the database, the queue, the clock. Wrap the fake:

```go
// Every call is a step. The program doesn't know about it.
type steppingCache struct {
	Cache
	t *sched.Thread
}

func (c steppingCache) Get(k string) (string, bool) {
	c.t.Step("cache.Get " + k)
	return c.Cache.Get(k)
}
```

Each goroutine gets its own wrapper. So all orders of the *outside calls* are tested, and these are the ones that matter for service code. What happens between two calls, with mutexes and atomics inside a data structure, isn't covered. For that you still need `-race`, seams and stress.

Three ways, and where they reach:

| | Finds | Doesn't see |
|---|---|---|
| `-race` with real load | data races that occur | wrong orders without a data race |
| `synctest` | wrong assumptions about *time* | the order of goroutines that wake up at the same moment ([Chapter 9](./09-a-world-from-one-seed.md#is-a-synctest-bubble-enough)) |
| Your own scheduler | wrong orders between steps | everything between two steps |

## Races in the database

In [Chapter 1](./01-what-does-a-test-buy.md#the-one-that-nobody-found), one error was found by none of the five suites, although there was a test for it. The code pays for an order:

```sql
SELECT status FROM orders WHERE id = $1;  -- open?
-- … call the payment provider …
UPDATE orders SET status = 'paid' WHERE id = $1;
```

The condition `AND status = 'open'` is missing in the `UPDATE`. Two payments at the same time both read "open". The test starts two goroutines and expects exactly one success:

| How the test is built | Error found |
|---|---:|
| As it was | **0 of 200** |
| All connections of the pool are already open | 200 of 200 |
| One connection open, and the row is locked | 200 of 200 |

What was going on? The pool had *one* open connection. The first payment took it. The second had to open a new one, and that takes several milliseconds. By then, the first one had long been finished. The two were never at the same time, in no run at all. **The test had a queue in it that nobody saw.**

The second row repairs that, and it's fragile. It depends on the settings of the pool and on both being about equally fast. The third row depends on nothing:

```go
lock := must(admin.Begin(ctx))
lock.Exec(ctx, "SELECT FROM orders WHERE id = $1 FOR UPDATE", id)

for range 8 {
	go pay(id) // all read "open", then get stuck at their UPDATE
}
for waiting := 0; waiting < 8; { // ask on ANOTHER connection
	db.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		WHERE wait_event_type = 'Lock'`).Scan(&waiting)
}
lock.Rollback(ctx) // now everybody at once
```

The test itself holds the lock. Reading isn't blocked, writing is. So all of them pass the check, and all stop directly before the write. The test waits until it *sees* that all are waiting, and lets go. There's no `sleep` and no luck in it. This works for each "read, then write" in a relational database.

Pay attention to one detail: `pg_stat_activity` has to be asked outside of the transaction that holds the lock. Inside a transaction, PostgreSQL shows the same picture of the activity again and again **[Implementation detail]** (it's kept until the end of the transaction), and your loop never ends.

**The repair** puts check and write into one step: `UPDATE … WHERE id = $1 AND status = 'open'`, and looks at the number of rows changed ([Module 8](../08-databases/06-isolation-levels.md)). And the call to the provider needs an idempotency key, because no lock reaches that far.

## What breaks this design?

- **A step is too large.** If you don't call `Step` between "am I still the owner?" and "write", they're one step for the scheduler, and the error doesn't exist in your test. Model each access to shared data as a step of its own.
- **Real memory is stranger.** The scheduler executes one step after the other, so everybody sees each write at once. Code without synchronization has additional results ([Module 4](../04-go-runtime/08-atomics-and-the-memory-model.md)). That's what `-race` is for.
- **A goroutine blocks outside.** It waits for a real mutex or a real channel, and the scheduler waits for the goroutine: everything's stuck. All waiting has to go through the scheduler.
- **A bad estimate for PCT.** k is the number of steps, and if it's much too large, the change usually happens after the end. Measure the length in a first run.
- **The check in the test is too weak.** "Both calls returned without an error" isn't a check. The state afterwards has to be right: one payment, one entry, no old value.

## Experiment

```bash
cd projects/labs
go run ./18-testing/interlab     # 3 seconds
```

1. Repair the scene "old value in the cache", for example with a version number: the reader may only fill the cache if nobody has deleted the entry in between. Prove it with *all* orders.
2. In the scene "two workers", put the check of the owner and the write into one step. Predict the row, and then check.
3. Three goroutines with 5 steps each: how many orders are there? Calculate it first (15! / (5!)³), then have a look with `sched.All`.

## Exercises

1. **Practice.** Take the pool (P1.3) or the lock service (P3.3), and write a scene for "`Put` and `Close` at the same time" or for "lease expires during the work". Search with 1 and 2 switches.
2. **Test design.** A user name must be unique. The code asks with `SELECT` and then inserts. Write the test with the trick from this chapter. (The row to be locked doesn't exist yet. What do you lock instead?)
3. **Calculation.** PCT with 3 goroutines, 50 steps, d = 2. What's the smallest probability per run? How many runs do you need to find such an error with 99%?
4. **Review.** "We've run the test 10,000 times with `-race`, so the class is thread-safe." Which two statements are justified, and which one isn't?

## Common misconceptions

- **"If it hasn't occurred in a million runs, it's practically impossible."** With 20 million requests a day, "14 in a million" is 280 times a day.
- **"`-race` finds race conditions."** It finds data races. All six scenes are clean for it.
- **"Two goroutines started one after the other run at the same time."** In the payment test, they never did. Prove that both were in the critical place.
- **"You'd have to try all orders, and there are too many."** One or two switches are enough for most errors, and there are few of those.

## Interview perspective

"How do you test concurrent code?" Weak answers: "with `-race`" and "run it many times". Strong answers say what `-race` *can't* see, and describe how to force an order: a seam, a lock held by the test, a controlled scheduler. If you add that nearly all errors need only one or two unlucky switches, you've said why this works at all.

## Solution to the prediction

(1) **5.9%**, compared with 0.0014% for Go's scheduler. (2) Practically **never**: 0 of 20,000 at random, and 2.1% with priorities. (3) 6! / (3! · 3!) = **20**, and with 20 steps each, 138 billion.

## Summary

Errors in the order of steps aren't rare because they're complicated. They're rare because the scheduler doesn't choose this order. Take over the choice: at random for quick changes, with priorities for long pauses, systematically for few switches. In service code, the calls to cache, database and queue are the steps, and they can be wrapped. In the database, a lock held by the test brings everybody to the same point. And if a test for a race has never been red, find out whether the two were ever there at the same time.

## Further reading

- [Module 22: Replication in the capstone](../22-advanced-projects/17-sluice-replication.md#what-4000-runs-didnt-find) (type: chapter in this book). The same idea for a protocol between three machines: all orders, and an error that needs 18 steps.
- [A Randomized Scheduler with Probabilistic Guarantees of Finding Bugs](https://people.cs.rutgers.edu/~sn349/papers/asplos2010.pdf) — Burckhardt, Kothari, Musuvathi, Nagarakatte, ASPLOS 2010 (type: paper). PCT. Sections 1 and 2 are enough for the idea.
- [Explicit Locking](https://www.postgresql.org/docs/18/explicit-locking.html) — PostgreSQL (type: documentation). Which lock blocks whom. You need the table for tests like the one above.
- [The Go Memory Model](https://go.dev/ref/mem) (type: specification). What's guaranteed between two steps, and what `-race` checks.
