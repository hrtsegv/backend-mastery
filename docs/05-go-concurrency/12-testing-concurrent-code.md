---
title: "Testing concurrent code without flakes"
description: Why sleep-based concurrency tests pass locally and flake in CI (measured), how testing/synctest removes the sleeps, how a test seam turns a one-in-never interleaving into an every-run failure, how to check for leaks without being fooled, and a stress strategy for the race detector.
---

# Testing concurrent code without flakes

A team has a test suite that fails about one CI run in three. Nobody can reproduce any individual failure; every failing test passes when rerun. They add retries to CI, and the suite goes green. Six months later, a check-then-act bug in their balance service overdraws a real account — a bug that a test *could* have caught, if anything in the suite ever produced the interleaving that triggers it, which nothing did.

These are the two failures of concurrent testing, and they are opposites: **tests that fail when the code is correct** (flakes), and **tests that pass when the code is wrong** (untriggered interleavings). This chapter measures both in the lab, then gives the tools that fix each: `testing/synctest` for tests that wait on time and goroutines, test seams for forcing interleavings, leak checks that do not fool themselves, and a strategy for the race detector. The lab's own leak check turned out to be flaky, which the chapter uses as its example.

Chapters 1, 8, and 9 introduced leak checks, the race detector, and `synctest`. This chapter is the discipline that puts them together into a suite you can trust.

:::tip[Predict first]
(1) A test does `c.Inc(); time.Sleep(d); assert c.Value() == 1`, where the increment is applied by another goroutine. On an idle machine and on a loaded one, how often does it fail for `d` = 50 µs, 1 ms, 10 ms? (2) Two goroutines call a `Withdraw(80)` with a check-then-act bug on a balance of 100. Left to the scheduler, how often does the account end up overdrawn in 20,000 runs?
:::

## Why sleep-based tests flake

`projects/labs/05-go-concurrency/testlab`, command `flakerate`, lab container. The "loaded" rows run 4× as many spinning goroutines as there are Ps — a busy CI runner (Module 04, Chapter 5's oversubscription):

```
idle machine    sleep 50µs    failed    0 of 2000 (0.00%)
idle machine    sleep 1ms     failed    0 of 2000 (0.00%)
idle machine    sleep 10ms    failed    0 of 2000 (0.00%)
loaded machine  sleep 50µs    failed    3 of 2000 (0.15%)
loaded machine  sleep 1ms     failed    0 of 2000 (0.00%)
loaded machine  sleep 10ms    failed    0 of 2000 (0.00%)
```

**Zero failures on the developer's machine, 0.15% on a loaded one.** That is the whole anatomy of a flaky test: the `Sleep` is a bet that the other goroutine will have run within *d*, the bet is almost always won on an idle laptop, and it is lost occasionally when the scheduler has more runnable goroutines than Ps. Longer sleeps lose less often (0 of 2,000 here at 1 ms and 10 ms) — and never zero in principle, and they make the suite slower on every run to buy that.

The per-test rate looks negligible until you multiply. A suite with 300 such assertions at 0.15% each fails at least once per run with probability `1 − 0.9985³⁰⁰ ≈ 36%` — one CI run in three, the opening story exactly. And retries make it worse, not better: they hide the flakes, and they hide the *real* failures that look like flakes.

**The rule: a test must never wait for a concurrent event by waiting for time.** It must wait for the event.

## Waiting for the event: `synctest`

Chapter 9 used `testing/synctest` for fake time. Its second half is exactly what the sleep was trying to approximate: `synctest.Wait()` blocks until every other goroutine in the bubble is *durably blocked* (**[Guaranteed]** by the package documentation, which lists exactly which operations count). For the counter, that is the moment the owner goroutine has applied the increment and is waiting on its channel for the next one:

```go
func TestCounter_Synctest(t *testing.T) {
    synctest.Test(t, func(t *testing.T) {
        c := NewCounter()
        defer c.Close()
        c.Inc()
        synctest.Wait()                    // not a guess: the goroutine is done and parked
        if got := c.Value(); got != 1 {
            t.Fatalf("Value() = %d, want 1", got)
        }
    })
}
```

No sleep, no timeout, and no dependence on load: the condition `Wait` checks is a fact about the goroutines, not about the clock. The lab ran the whole suite containing this test 3,000 times under `-race` without a failure.

Where `synctest` does not reach, use an explicit signal instead of a sleep: the component exposes a hook, a callback, or a channel that fires when the event happens, and the test waits on it (with a *generous* timeout that only fires on a real bug). And for conditions that must *eventually* hold — a background goroutine exiting — poll with a deadline, which converges quickly when the code is right and fails only when it is wrong. The difference from a sleep is that the deadline is an upper bound for failure, not a guess for success.

## Forcing the interleaving: test seams

The other half of the problem is worse because it is silent. The lab's `Account.WithdrawBuggy` has the check-then-act bug from Chapter 8: check the balance under the lock, release it, then deduct under the lock again. Two concurrent withdrawals of 80 from 100 overdraw the account **if** both pass the check before either deducts:

```
left to the scheduler:       0 of 20000 (0.000%)
forced with a test seam:  1000 of 1000 (100.0%)
```

**Zero in 20,000.** The window between the check and the act is a few nanoseconds; the scheduler practically never puts both goroutines in it at once. Any number of ordinary tests — and any amount of `-race`, since there is no data race here — pass. Production, with millions of calls a day and a different load profile, will eventually find it.

The fix for the test is a **seam**: a hook, nil in production, that the test uses to hold one goroutine at exactly the point where the dangerous interleaving happens:

```go
type Account struct {
    mu         sync.Mutex
    balance    int
    afterCheck func()          // test seam; nil in production
}

// in the test: a barrier -- neither goroutine proceeds until both have checked
var arrived atomic.Int32
release := make(chan struct{})
a.afterCheck = func() {
    if arrived.Add(1) == 2 {
        close(release)
    }
    <-release
}
```

Now the bug reproduces **1,000 times out of 1,000**. The test documents the bug deterministically, and once the fix moves check and act under one lock, the same seam becomes the regression test: it cannot let two goroutines in at once any more, so it *measures* how many are inside the window simultaneously (the answer must be 1), and holds the window open for a millisecond to give a regression every chance to show. Its assertion does not depend on that millisecond; the pause only makes a future regression more likely to be caught.

Seams cost a field and a nil check. They are worth it at exactly the places the design makes a concurrency claim — "these two steps are atomic", "this callback never runs concurrently with Close" — because those are the places no scheduler will test for you. An alternative that needs no production field is a hand-written fake at a dependency boundary (the store, the clock) that blocks on a channel the test controls.

## Leak checks that do not fool themselves

Chapter 1 recommended checking for leaked goroutines in tests. The obvious implementation — count goroutines before, count after, compare — is itself a concurrency test, and it has a concurrency bug. The lab's first version of its leak test started a counter without closing it and asserted that the count had risen by at least one. Under `-race`, stress-run 1,500 times:

```
--- FAIL: TestLeakCheckCatchesALeak (0.01s)
    testlab_test.go:55: Leaked = 0, want >= 1
```

Once in 1,500. The baseline had counted a goroutine from the *previous* test that was on its way out; it exited a moment later, cancelling out the new one. The check was correct about the code and wrong about the world, which is the definition of a flake.

The fix is to stop counting the world and count the thing: **match goroutines by what they are running.** The lab's `Running(fn)` parses `runtime.Stack(buf, true)` and counts goroutines whose stack contains a function name — `testlab.NewCounter.func1` — so unrelated goroutines starting or exiting cannot affect it. After that change the suite passed 3,000 `-race` iterations. This is, in miniature, what `go.uber.org/goleak` does properly (**[Implementation detail]** of that library): it takes a snapshot of goroutine stacks, filters out known runtime and test-framework goroutines, retries with backoff while goroutines finish exiting, and reports the stacks of whatever remains. Use it (`goleak.VerifyTestMain(m)` covers a whole package); understand why it has to be that careful.

And Chapter 1's goroutine leak profile (experimental in Go 1.26) gives a third option for tests that can run with `GOEXPERIMENT=goroutineleakprofile`: rather than comparing counts, ask the runtime which goroutines are *provably* stuck.

## A strategy for the race detector

Module 04 measured the detector's cost (8–27×) and its guarantee (no false positives, false negatives on anything not executed). Chapter 8 showed the class it cannot see (race conditions without data races). The strategy that follows:

1. **`go test -race ./...` on every change, in CI.** A report is a bug; the test fails.
2. **Tests must actually run things concurrently.** A thread-safe type exercised from one goroutine proves nothing to the detector. Every type that claims to be safe for concurrent use gets a test that uses it from many goroutines at once.
3. **Stress to find the rare interleavings.** `go test -race -count=N -cpu=1,4,16` reruns every test *N* times at several `GOMAXPROCS` values; different P counts produce different schedules. This lab's own flake appeared once in 1,500 iterations and never in the first 900 — a single run of a suite tells you little about its flake rate. Run a stress job nightly, not on every change.
4. **`-race` builds under realistic load** — a load test, a canary — for the interleavings unit tests do not produce.
5. **Seams for the interleavings that matter and that nothing will produce by chance**, as above. The detector cannot help here; only a forced schedule can.

`-count` also fights one of the subtler flake sources: tests that pass alone and fail after another test, because of shared state (a package-level cache, a registered HTTP handler, an unclosed goroutine). `-shuffle=on` randomizes test order and prints the seed, so an order-dependent failure becomes reproducible.

## What breaks this design

- **`synctest` stops at the process boundary and at mutexes.** Real network I/O and goroutines blocked on a `sync.Mutex` are not durably blocked (Chapter 9); such code needs a fake at the boundary or restructuring.
- **Seams are production code.** A nil check per call is negligible; a seam that grows logic, or is set outside tests, is a bug. Keep them to one line and set them only from `_test.go` files in the same package.
- **Stress testing finds flakes probabilistically.** 3,000 clean iterations bound the flake rate; they do not prove zero.
- **Leak checks can only see goroutines, not held resources.** A goroutine that exited without releasing a pool slot or a file descriptor passes every leak check; test the resource counts too.
- **Retries in CI hide both flakes and real bugs.** If you must retry, record every retry and treat the list as a bug queue.

## Experiment

The claims under test: *sleep-based tests flake under load; `synctest` removes the flake; a seam forces an interleaving the scheduler never produces; count-based leak checks are themselves flaky.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab sh -c '
  go run ./05-go-concurrency/testlab/cmd/flakerate &&
  go test -c -race -o /tmp/tl.test ./05-go-concurrency/testlab/ &&
  for r in 1 2 3 4 5; do /tmp/tl.test -test.count=300 || echo "run $r failed"; done'
```

Predict, then measure:

1. Increase the load in `flakerate` to 16× as many spinners as Ps. Predict the failure rate at 50 µs and 1 ms before running.
2. Rewrite `TestLeakCheckCatchesALeak` with the original count-based check and run it 3,000 times under `-race`. How many failures? Compute the per-run flake rate and the probability that a 200-test suite with that rate per test fails at least once.
3. Add a third `Withdraw` implementation that uses `sync.Map` and `CompareAndSwap` (Chapter 8). Write its forced-interleaving test. Where does the seam go, and what does it prove?
4. Run the testlab suite with `-shuffle=on -count=50`. Then add a package-level variable that one test sets and another reads, and watch the shuffle make it fail — and print the seed that reproduces it.
5. Replace the counter's buffered channel with a `sync.Mutex`-protected slice that the owner goroutine drains. Does `TestCounter_Synctest` still work? Explain from the "durably blocked" list.

## Exercises

1. **Diagnose.** The opening story's two failures. For the flaky suite, compute what per-test flake rate produces one failing run in three across 300 tests; for the overdraft, explain why no amount of ordinary testing or `-race` would have caught it, and write the seam-based test that would have.
2. **Review.** What is wrong with this test, how will it fail, and how should it be written?

   ```go
   func TestCacheExpires(t *testing.T) {
       c := NewCache(50 * time.Millisecond)
       c.Set("k", "v")
       time.Sleep(60 * time.Millisecond)
       if _, ok := c.Get("k"); ok {
           t.Fatal("expected expiry")
       }
   }
   ```

3. **Design.** A connection pool (P1.3) claims that `Get` never hands out a connection that `Close` is concurrently closing. Design a seam and a test that forces the dangerous interleaving, and say what the test proves and what it doesn't.
4. **Reasoning.** Explain why a stress run of 900 clean iterations followed by a failure on iteration ~1,200 is not surprising for a flake rate of 1 in 1,500, and what number of clean iterations you would need to claim the rate is below 1 in 10,000 with 95% confidence.
5. **Policy.** Write the testing policy for a team's concurrent Go code: what runs on every change, what runs nightly, what every concurrent type must have, what is banned in tests (with the reason), and how flakes are handled.

## Common misconceptions

- **"A longer sleep fixes a flaky test."** It lowers the rate and slows every run. Measured: 0.15% at 50 µs under load, 0 of 2,000 at 1 ms — never zero in principle, and 300 such tests at 0.15% fail one run in three.
- **"If it passes a thousand times, it's correct."** The check-then-act bug passed 20,000 of 20,000 runs left to the scheduler, and failed 1,000 of 1,000 with a seam.
- **"`-race` covers concurrency testing."** It finds data races on executed paths. It does not produce interleavings, and it cannot see race conditions without data races.
- **"Counting goroutines before and after is a leak check."** It is a flaky one. Measured: failed once in 1,500 runs because an unrelated goroutine exited mid-test. Match goroutines by their stack, as `goleak` does.
- **"Retrying flaky tests in CI is harmless."** It hides flakes and real intermittent bugs in the same place.
- **"`synctest` only helps with time."** Its `Wait` also replaces every "sleep until the goroutine has probably run" — the most common flake in Go.

## Interview perspective

"How do you test concurrent code?" is asked at every level, and the strong answer has structure: never synchronize on time; wait for events with `synctest` or explicit signals; force the interleavings that matter with seams, because no scheduler will produce them; check for leaks by stack, not by count; run `-race` on every change and stress it nightly across `-cpu` values. An anecdote with a number — "a sleep-based test that failed 0.15% of the time under load, which is one run in three across the suite" — is far more convincing than a list of tools.

## Solution to the prediction

(1) On an **idle** machine, **0 failures in 2,000** at every sleep — which is why the test is written and merged. On a **loaded** machine, **3 of 2,000 (0.15%) at 50 µs**, and 0 of 2,000 at 1 ms and 10 ms here — rare enough to pass review and frequent enough that 300 such tests fail one CI run in three. (2) **Zero in 20,000.** The window between check and act is nanoseconds, and the scheduler practically never puts both goroutines in it. The same bug reproduces **1,000 times in 1,000** when a test seam holds both goroutines between the check and the act.

## Summary

- Sleep-synchronized tests bet on scheduling and lose under load: 0 of 2,000 idle, 0.15% loaded, measured — enough to fail a 300-test suite one run in three. Never wait for a concurrent event by waiting for time.
- `synctest.Wait` waits for the event itself — every goroutine in the bubble durably blocked. Elsewhere, wait on an explicit signal, or poll with a deadline that only fires on a real bug.
- Dangerous interleavings are practically never produced by the scheduler (0 of 20,000, measured). Force them with a one-line test seam (1,000 of 1,000), and reuse the seam as the regression test for the fix.
- Count-based leak checks are themselves flaky (failed once in 1,500 `-race` runs, measured). Match goroutines by stack; use `goleak`.
- Run `-race` on every change with genuinely concurrent tests; stress nightly with `-count` and several `-cpu` values; use `-shuffle` for order dependence; treat every retry as a bug.

## Further reading

- [`testing/synctest`](https://pkg.go.dev/testing/synctest) — package documentation (docs). The bubble, durable blocking, and the isolation rules, stated precisely.
- [`go.uber.org/goleak`](https://pkg.go.dev/go.uber.org/goleak) — source and documentation (source). How a production leak checker filters, retries, and reports; compare it with this lab's twenty lines.
- [Flaky Tests at Google and How We Mitigate Them](https://testing.googleblog.com/2016/05/flaky-tests-at-google-and-how-we.html) — John Micco, Google Testing Blog (article, 2016). How common flaky tests are at very large scale, and why rerunning them is a cost rather than a fix.
