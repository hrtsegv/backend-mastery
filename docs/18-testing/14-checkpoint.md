---
title: "Checkpoint: red with -race, but there's no race"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 18: judge eight statements, explain a test that only fails in one job, read a story from a simulator, judge a history by hand, design the tests for a ticket shop, and decide about a pipeline that takes 40 minutes."
---

# Checkpoint: red with `-race`, but there's no race

Set aside 160 minutes, or two evenings. Part A is about single statements, Part B is a flaky test with its history, Part C a story from a simulator, Part D a history that you judge by hand, Part E a design, and Part F a decision with numbers. Write down your answers before you open a solution.

:::warning[Attempt first]
In Part B, write down the *order of events* that leads to the red test, and not only a suspicion. In Part E, name for each risk the smallest test that finds it, and how you'd prove that it does. "Integration tests" isn't an answer.
:::

The tables in Part B and the story in Part C come from the labs, and a checker has confirmed the answers of Part D. Parts E and F are constructed.

## Part A: eight statements (25 minutes)

For each: what's wrong or missing, and what's the *one* question that brings it to light?

1. "We have a test for the double payment. It's been green for a year."
2. "I ran the test 1,000 times on my computer. It's deterministic."
3. "All 400 database tests run in a transaction that's rolled back. That way we test against the real thing, in five seconds."
4. "The schema comparison is green, so the consumers aren't affected."
5. "Our generator has compared a million random calls with a map. Each one uses a new UUID as its key, so no case occurs twice."
6. "The fuzzer has been running every night for half a year, without a find."
7. "We killed the process with `kill -9` at every write. No confirmed data was lost, so the store survives a power failure."
8. "The pipeline repeats failed tests up to three times. Since then, we've had hardly any flaky tests."

<details>
<summary>Solution to Part A</summary>

1. Question: **has it ever been red?** Plant the error and look. In the lab, such a test was green in 200 of 200 runs with the error in the code, because the two payments never met ([Chapter 7](./07-every-interleaving.md#races-in-the-database)).
2. Question: **on another day, in another time zone, on another computer?** Clock, zone and host name are the same in all 1,000 repetitions ([Chapter 2](./02-hidden-inputs.md)).
3. Question: **what happens at `COMMIT`?** Nothing, because there's none. Deferred constraints, `now()`, a second connection: all invisible ([Chapter 3](./03-the-fake-that-lies.md#what-the-rollback-hides)).
4. **It compares the form.** Question: has the *meaning* of a field changed, its unit, its order? ([Chapter 4](./04-contracts.md#what-the-comparison-of-schemas-cant-know))
5. **It hardly tests anything.** Errors in a store need the *same* key several times. Question: how often did a call meet a key that had been written before? ([Chapter 5](./05-properties-and-models.md#how-many-keys))
6. Question: **how many inputs were accepted by the parser?** If the answer is "hardly any", they die at a checksum ([Chapter 6](./06-fuzzing.md)).
7. **`kill -9` leaves everything that the kernel already has.** A missing `fsync` can't be found this way. Question: what's left if you throw away everything that wasn't synced? ([Chapter 8](./08-crash-at-every-write.md#kill--9-isnt-a-power-failure))
8. **You hardly *see* any.** Question: how many tests were green only at the second attempt last week? An error that shows itself in 10% of the runs is reported in 0.1% ([Chapter 12](./12-flaky-tests.md#pressing-repeat)).

</details>

## Part B: this test is flaky. Why? (45 minutes)

A component collects items and sends them together: when there are `max` of them, or after `wait` at the latest. The documentation promises: *"When `Close` returns, everything has been sent."*

```go
type Batcher struct {
	max  int
	wait time.Duration
	send func([]int)

	mu    sync.Mutex
	items []int
	timer *time.Timer
}

func (b *Batcher) Add(item int) {
	b.mu.Lock()
	b.items = append(b.items, item)
	if len(b.items) == 1 {
		b.timer = time.AfterFunc(b.wait, b.flush)
	}
	full := len(b.items) >= b.max
	b.mu.Unlock()
	if full {
		b.flush()
	}
}

func (b *Batcher) flush() {
	b.mu.Lock()
	items := b.items
	b.items = nil
	b.mu.Unlock()
	if len(items) > 0 {
		b.send(items)
	}
}

func (b *Batcher) Close() {
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	b.flush()
}
```

The test:

```go
func TestCloseSendsEverything(t *testing.T) {
	var mu sync.Mutex
	var got []int
	b := New(100, 3*time.Millisecond, func(items []int) {
		time.Sleep(time.Millisecond) // like a network call
		mu.Lock()
		got = append(got, items...)
		mu.Unlock()
	})
	for i := range 250 {
		b.Add(i)
	}
	b.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 250 {
		t.Errorf("%d of 250 items were sent", len(got))
	}
}
```

What's known about its runs:

| Command | Red | `DATA RACE` reported | Items in the message |
|---|---:|---:|---|
| `go test -count=3000` | 0 | – | |
| `go test -race -count=1000` | **273** | **0** | between 200 and 249 |
| `go test -race -cpu=1 -count=1000` | 0 | 0 | |

And somebody measured when `Close` is called, counted from the first `Add`:

| | Median | After more than 3 ms |
|---|---:|---:|
| without `-race` | 2.2 ms | 32% of the runs |
| with `-race` | 3.1 ms | 86% |

In every red run, `Close` was called after more than 3 ms.

From the pull request:

> "`-race` makes everything slow, it's a timing problem in the test. I've raised `wait` in the test from 3 ms to 1 s, and now it's green 10,000 times in a row. Can be merged."

**Your tasks**

1. Is the error in the test or in the program? Reason with the promise, not with a feeling.
2. Write down the order of events that leads to a red run, with times. Which timer is it?
3. Why does the message always say 200 to 249, and never less than 200?
4. Why does `-race` report nothing, and why is the test red with it nevertheless?
5. What does the suggestion in the pull request achieve? What happens in production?
6. Write a test that finds the error *in every run*, without luck. (`send` takes 1 ms, `wait` is 10 ms. At which moments must `Close` be called?)
7. Repair `Batcher`. Then a trap: your test from 6 *hangs* now, if you've used a mutex. Why?

<details>
<summary>Hint for task 2</summary>

`Add` stores the timer when the first item of a batch arrives. Who stops it when the batch is full?

</details>

<details>
<summary>Solution to Part B</summary>

**1. In the program.** The promise says: when `Close` returns, everything has been sent. The test checks exactly this sentence, and it's red. Test and promise fit together, so the program is wrong. That's the first question for each flaky test.

**2. The order of events**

| Time | What happens |
|---|---|
| 0 | `Add(0)` starts timer 1, for 3 ms |
| 0 | `Add(99)`: full, `flush` sends, 1 ms. **Timer 1 keeps running** |
| ~1.1 ms | `Add(100)` starts timer 2. `Add(199)`: full, sends, 1 ms |
| > 2.2 ms | `Add(200)` starts timer 3, and more items follow |
| **3.0 ms** | **timer 1 fires**, a leftover from the first batch. `flush` takes the items that are there, say 30, and begins to send |
| 3.0 ms | `Close` stops timer 3, takes the remaining 20, sends them |
| 4.0 ms | `Close` returns. The 30 items from timer 1 may still be on their way |

There are two mistakes. **`Close` doesn't wait** for a `flush` that's already running: that's what breaks the promise. And a full batch doesn't stop its timer, so old timers send small batches too early. The second one only makes the first one more frequent. Whoever repairs only the timer has made the test green and left the error in.

**3.** The first 200 items are sent by `Add` itself, which waits until it's done. Only the last 50 can be split up between the timer and `Close`. The timer takes 1 to 50 of them, so 200 to 249 have arrived.

**4.** Each access to `items` and `got` is protected by a mutex, so there's **no data race**. It's a race condition: the order is wrong, and the accesses are fine. `-race` changes the *speed*. The program is slower, so `Close` comes after the 3 ms more often (86% instead of 32%), and the 50 calls to `Add`, during which the timer has to fire, take longer. The window opens further. So the detector found the error without reporting it.

With `-cpu=1`, the goroutine of the timer only runs when the main one gives way. That's in `Close`, while it's sending, and by then the list is empty.

**5.** Nothing but silence. The order "a timer fires just before `Close`" can't occur in the test any more. In production, `wait` and the rate of the items are different, and there, a timer that fires shortly before `Close` is completely normal: every shutdown with a half-full batch. Items are lost, exactly when the service is stopped. That's the repair with the longer `sleep` from [Chapter 12](./12-flaky-tests.md#what-breaks-this-design).

**6.** One item is enough. The timer fires after 10 ms and sends until 11 ms. If `Close` is called in between, it finds nothing to send and returns too early:

```go
for i := range 57 { // up to 14 ms, in steps of 250 µs
	wait := time.Duration(i) * 250 * time.Microsecond
	synctest.Test(t, func(t *testing.T) {
		sent := 0 // with a mutex in the real test
		b := New(100, 10*time.Millisecond, func(items []int) {
			time.Sleep(time.Millisecond)
			sent += len(items)
		})
		b.Add(1)
		time.Sleep(wait)
		b.Close()
		if sent != 1 {
			t.Errorf("Close after %v: not sent", wait)
		}
		time.Sleep(time.Second) // the timer's goroutine ends
	})
}
```

Red at 10.25, 10.5 and 10.75 ms, in every run, after a few milliseconds of computing time. At exactly 10 and 11 ms, two things happen at the same moment, and Go's scheduler decides. Those two are sometimes red and sometimes not ([Chapter 9](./09-a-world-from-one-seed.md#is-a-synctest-bubble-enough)).

**7.** `Close` has to wait until every send has finished. For example, with a lock around "take *and* send", so that whoever comes second waits:

```go
func (b *Batcher) flush() {
	b.sending <- struct{}{}        // a channel with one place
	defer func() { <-b.sending }()
	// … take the items and send them, as before
}
```

Now `Close` can't return while a timer is still sending. With it, `-race` is green 1,000 out of 1,000 times. A `sync.WaitGroup` for running sends works as well, if `Add(1)` is called under the lock. And stop the timer when a batch is full, to avoid small batches.

**The trap:** if `sending` is a `sync.Mutex`, then in the test one goroutine sleeps while holding it, and the other waits for it. In a `synctest` bubble, waiting for a mutex isn't "durably blocked", so the clock doesn't move on, and the test hangs forever. In production, both are correct. We ran into this ourselves while writing the lab.

You can run it yourself: `go run ./18-testing/mysterylab` in `projects/labs`, 30 seconds. Your share of red runs will be different. On the same computer, we've seen everything from 8% to 29%, depending on what else was going on. The test from task 6 doesn't care.

</details>

## Part C: a story from the simulator (20 minutes)

The order system from [Chapter 9](./09-a-world-from-one-seed.md). A worker takes an order for 30 seconds (a lease). After that, another worker may take it. All attempts to charge an order use the same idempotency key: the number of the order. The simulator reports:

```text
  47.33  order 1 is placed
  48.00  worker 3 takes order 1 (charging)
  48.10  worker 3 asks for the payment of order 1, attempt 1
  48.10  the provider charges order 1
  78.14  worker 2 takes order 1 (charging)
 113.93  worker 2 takes order 1 (charging)
 144.04  worker 3 takes order 1 (charging)
 176.23  worker 3 takes order 1 (charging)
 176.26  worker 3 asks for the payment of order 1, attempt 1
 176.28  the provider charges order 1
→ order 1 was paid 2 times
```

"But that's impossible", says a colleague. "We *have* an idempotency key."

**Your tasks**

1. What happened? What must be true about the provider? What probably happened between 78 and 176?
2. In 5,000 runs with everyday faults, this occurred once, and in 2,550 of 5,000 with strong ones. The real provider keeps keys for 24 hours. Is the story relevant for production?
3. Name two repairs. Which one doesn't depend on the provider's memory?
4. Which rule would you add to the simulator, so that this kind of error is noticed *earlier*?

<details>
<summary>Solution to Part C</summary>

1. **The provider has forgotten the key.** Between the two charges lie 128 seconds, and in this world it remembers keys for 120. In between, workers took the order and never got as far as asking the provider: the answer from the database got lost on its way to them, or they crashed or stood still. Each time, the lease of 30 seconds had to run out first. Each attempt was correct on its own.
2. **Yes, more than the 1 in 5,000 suggests.** 24 hours are longer than 2 minutes, but there are also longer gaps: an order that hangs in a dead-letter queue over the weekend and is started again on Monday, a restored backup, a repair script. These are exactly the cases in which somebody presses "repeat" by hand.
3. (a) **Ask before charging**, if the first attempt was longer ago than the provider remembers: "is there a payment for order 1?" And if the answer isn't clear, a human looks at it. (b) After a time that's safely shorter than the provider's memory, *don't charge any more*, but go into a state "unclear" that only a comparison with the provider's list can resolve. (b) needs only your own clock and the time of the *first* attempt, so this has to be stored. The lab does (a), and there it's enough, because no message is on its way for longer than 40 seconds, and it only asks when the first attempt was more than 60 seconds ago. In reality, nobody promises you that: the story from Chapter 9 shows a request that arrives *after* the question.
4. **"No attempt to charge starts later than 100 seconds after the first one."** This is a rule about what the worker *does*. It's broken in many runs, even if nobody pays twice. As in [Module 13](../13-consensus-and-coordination/13-project-raft.md#guarantees): check the rule, and not its damage.

</details>

## Part D: judge a history (20 minutes)

Five operations on one key of a replicated store. At the beginning, the value is 0.

```text
time          0    1    2    3    4    5    6    7    8
A  write 1    [---------]
B  write 2         [------------------------]
C  read → 2                  [----]
D  read → 1                         [-----]
E  read → 2                                      [----]
```

(A: 0–2, B: 1–6, C: 3–4, D: 4.5–5.5, E: 7–8)

**Your tasks**

1. Could one single copy have given these answers? Reason in at most three sentences.
2. Which operations can be left out so that it's still impossible?
3. Suppose that B never got an answer. Does this change anything?
4. Suppose that D had been from 2.5 to 3.5. And now?
5. Which error in the store do you suspect? Which question would you ask about its reads?
6. After the test, all three replicas contain the value 2. What does this say?

<details>
<summary>Solution to Part D</summary>

1. **No.** C has read 2, so write 2 took effect before C ended. D begins after C has ended, and reads 1. So write 1 would have to take effect *after* C's read, but A had already ended at 2, before C began. The value went from 2 back to 1, and nobody wrote 1 again.
2. Only **E** is superfluous. Without C or D, there's no contradiction any more. Without A or B, it stays impossible, but for another reason: somebody has read a value that nobody wrote. So the smallest honest story has four operations.
3. **No.** Without an answer, B may take effect at any time after 1, or never. But C has *seen* the 2. So it took effect before 4, and the contradiction remains.
4. **Then it's possible.** D and C overlap: first D reads 1, then write 2 takes effect, then C reads 2.
5. **A read sees a write that isn't confirmed yet, and the next one asks a different node.** Either reads go to any replica, or the "writing back" is missing ([Chapter 10](./10-judging-histories.md#which-faults), column "No writing back"). Question: what does a read do if the nodes that it asks give different answers?
6. **Nothing** about this. At the end, everything's right. The client who saw 2 and then 1 was still deceived. That's why the check at the end isn't enough.

</details>

## Part E: a test strategy (30 minutes)

A ticket shop for concerts:

- 20,000 seats per event. A seat can be reserved for 10 minutes and then has to be paid.
- PostgreSQL holds seats and orders. A service in Go, 12 instances.
- Payments go to an external provider: by HTTP, with an idempotency key, and it reports the result by webhook, sometimes twice and sometimes late.
- After the payment, an event goes to Kafka through an outbox. A second team writes the tickets as PDF and sends them by mail.
- At the start of a sale: 40,000 people within the first minute.

There are 600 unit tests and 3 end-to-end tests. The team has three weeks before the next big sale.

**Your tasks**

1. Write down the five to seven things that must never happen, sorted by damage.
2. For each one: where does the error live, which is the smallest test that passes through this place, and how do you prove that the test can turn red?
3. What do you deliberately *not* test, and how would you notice it instead?
4. Three weeks: what comes first?

<details>
<summary>Solution to Part E</summary>

One good solution among several. What matters is that each row has a place, a tool and a proof.

| Must never happen | Where it lives | Smallest test | Proof |
|---|---|---|---|
| One seat is sold twice | two transactions at once | real PostgreSQL, 8 goroutines, the test holds the lock ([Ch. 7](./07-every-interleaving.md#races-in-the-database)) | remove the condition from the `UPDATE`, or the unique index: red 100 of 100 |
| Paid, and no ticket | crash between payment, database and outbox; a late webhook | the order as a state machine in a simulator: crashes, losses, webhook twice and late ([Ch. 9](./09-a-world-from-one-seed.md)) | leave out the step that continues after a crash |
| Paid twice | repetition with the provider | same simulator, rule "at most one charge" | new key per attempt |
| Paid **after** the reservation has expired, and the seat is gone | time: the webhook comes after 10 minutes | same simulator, or `decide` with all orders of *expires*, *paid*, *cancelled* ([Ch. 2](./02-hidden-inputs.md#deciding-and-doing)) | leave out the case, see whether it's found |
| Wrong amount at the provider | the border to the provider | contract test against their sandbox, nightly, with a known example ([Ch. 4](./04-contracts.md)) | send euros instead of cents |
| The PDF team can't read our events | the border between the teams | contract of the consumer in our pipeline | rename a field |
| The start of the sale brings everything down, and it doesn't recover | load | peak, then normal: 40,000 in a minute, then "after 2 minutes, everything's normal again" ([Ch. 11](./11-soak-and-load.md#the-load-test-as-a-test)) | remove the limit for waiting requests |

**Not tested:** the layout of the PDF, the text of the mails, admin pages. A person sees them, and they can be repaired in minutes. And the *unknown* rest: a comparison every hour "paid at the provider / order paid / ticket sent". It finds errors that nobody has thought of, also in production. If you had time for only one thing, it might be this one.

**Order:** (1) the double seat, half a day, with the largest damage. (2) The hourly comparison, two days: it protects at once, even without a single test. (3) The state machine with its simulator, one week: three rows of the table in one tool. (4) The load test with the peak, three days, because the date is fixed. (5) Contracts, two days. The 600 unit tests stay as they are.

Things that should make you suspicious of your own answer: "more end-to-end tests" as a main point, a row without a proof, or no word about the time after the peak.

</details>

## Part F: 40 minutes (20 minutes)

The pipeline of a team, 400 runs in the last month:

| Stage | Duration | Runs red | … because of a real error |
|---|---:|---:|---:|
| Build, vet, lint | 3 min | 40 | 40 |
| 2,100 unit tests | 2 min | 31 | 30 |
| 600 database tests, one after the other, each with a container of its own (1.3 s) | 14 min | 24 | 21 |
| 64 end-to-end tests in a shared environment | 21 min | 96 | 5 |

The stages run one after the other. Suggestions from the team:

- (A) Repeat red end-to-end tests up to three times.
- (B) Run the end-to-end tests only at night.
- (C) Delete the end-to-end tests.
- (D) Buy a computer that's twice as fast.

**Your tasks**

1. An end-to-end run is red. How likely is it that there's a real error? What does this do to the people?
2. The 64 tests fail independently of each other for no reason. How often does *one* of them fail? (Leave out the five real ones: 91 of 395 runs.)
3. What does (A) achieve, and what does it cost? Assume that the five real errors were visible in each run. And if one of them only shows itself in 30% of the runs?
4. How long would the database stage take with a copy per test (65 ms)? With 8 at the same time (3.3 times as many copies)?
5. Decide. At most five steps, in order, with the expected duration.

<details>
<summary>Solution to Part F</summary>

1. 5 / 96 = **5%**. In 19 of 20 cases, there's nothing. Everybody learns to press "repeat". Compare this with the unit tests: 30 of 31.
2. Without a real error, 91 / 395 = 23% are red. Per test: 1 − (1 − 0.23)^(1/64) = **0.41%**. Every single test is "nearly always green". That's how it happens.
3. False alarms become practically zero (each test would have to fail three times in a row: 0.0041³). The cost: an error that's always visible is still found, after a repetition of the red tests. But one that shows itself in 30% of the runs is reported in only 0.3³ = **2.7%**. And nobody repairs the causes any more. So: allowed as a bridge, if every failure is counted.
4. 600 × 65 ms = **39 s**, plus the queries themselves and one container. In parallel 39 / 3.3 = **12 s**. That's 14 minutes that nobody needs. The slowest stage that can be repaired easily isn't the one that everybody's talking about.
5. One possible decision:
   1. **Database stage:** one container, a copy per test. 14 min → about 1 min. Two days of work, no risk.
   2. **Stages next to each other**, not one after the other: build first, then all the rest in parallel. The pipeline now takes as long as its slowest stage: 3 + 21 = 24 min.
   3. **Which of the 64 tests has ever found something that no other stage would have found?** Keep about 8 for the most important paths. For the rest, move the question down: contracts, database, handlers. (C) is too much: the lab showed errors that only end-to-end tests find ([Chapter 1](./01-what-does-a-test-buy.md)).
   4. **An environment for each run** with fixed versions, and fakes at the edge. 8 tests with 0.41% each: red for no reason in 3% of the runs instead of 23%. And about 4 min instead of 21.
   5. **The rate becomes a number** that somebody looks at every week: builds that were red and then green with the same code.

   In total: 3 + 4 = **about 7 minutes**. (B) moves the problem to the next morning, when nobody knows which of 20 changes it was. (D) helps with 5 of the 40 minutes, because the other 35 are waiting.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least six of eight, with a question | You name how the question can be answered in ten minutes |
| B | Error in the program, order of events with the timer, a test without luck | Sees that there are *two* mistakes, and that only one breaks the promise; explains the 200 to 249; knows why the test hangs with a mutex |
| C | The key was forgotten; a repair with a time limit | Sees when asking isn't enough, and formulates a rule about what's done instead of about the damage |
| D | "Impossible", with the right four operations | Explains why an open answer from B changes nothing |
| E | Five risks, each with a place and a test | Each row has a proof; includes the time after the peak and a comparison in production |
| F | 5%, 39 seconds, a decision with an order | Notices that the database stage is the easiest win, and that "at night" makes searching harder |

**Ready to go on:** solid in all parts, and strong in B or E. If B was hard, run `interlab` and `flakelab`, and write down for three tests of your own when both sides are *really* there at the same time. If E was hard, repeat it with a system that you work on, and let somebody ask for the proof in each row.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then start [P3.6](./13-project-simulation-harness.md), with the hash test as the very first thing.

All tools in this module look for errors that *happen*. Nobody in it wanted to do any harm: the network loses messages, but it doesn't forge any. [Module 19](../19-security/index.md) adds an opponent who reads your code, chooses the worst order on purpose, and has more patience than any scheduler.
