---
title: "Time is a concurrency primitive"
description: What tickers do to slow receivers, what changed in Go 1.23's timers and what it fixed (measured against the old behaviour), wall versus monotonic clocks, and how to make time-dependent code testable with an injected clock or testing/synctest.
---

# Time is a concurrency primitive

A service's memory grew by about 250 MB every time it processed a million messages, then fell back when the process restarted. The consumer loop was four lines — a `select` on the message channel and on `time.After(time.Minute)` as an idle timeout. A separate team's cache refresher ran every 30 seconds on a ticker; when the refresh started taking 45 seconds, they expected one refresh per minute, on every second tick, and instead saw the refresher run without any pause, all day, against a database that was slow already. A third team's retry logic reset a timer after each attempt and occasionally fired a retry immediately, with no delay at all.

All three are timer semantics. The first and the third are fixed in current Go — in a way that depends on a line in `go.mod`. The second is how a ticker works. Timers are how goroutines wait for *time* instead of for each other, which makes them a concurrency primitive with the same questions as channels and locks: what blocks, what is dropped, what leaks, what is visible to whom. This chapter measures the answers, then shows the one piece of time-dependent code that matters most — its tests — running an hour of simulated time in 58 milliseconds.

:::tip[Predict first]
(1) A 10 ms ticker is read by a goroutine that takes 25 ms per tick. Over one second, how many ticks does it receive — about 100, about 40, or something else? (2) A loop runs a million iterations of `select { case <-ch: … case <-time.After(time.Minute): }`, and `ch` is always ready. How much heap is still in use after a GC? (3) A timer fires, nobody receives from its channel, and you call `Stop` then `Reset(time.Hour)`. Is a value immediately available on the channel?

For (2) and (3), answer twice: for current Go, and for Go before 1.23.
:::

## Tickers drop, and keep one

`projects/labs/05-go-concurrency/timelab`, lab container:

```
== ticker: 10 ms interval, receiver takes 25 ms, 1 s ==
  ticks received: 39 (a fixed-rate clock would have sent 100); max gap 26ms
```

**39 ticks, not 100.** The documentation is explicit: "The ticker will adjust the time interval or drop ticks to make up for slow receivers." A ticker keeps **at most one** missed tick; the others are gone. That ticks may be dropped is **[Guaranteed]** by the documentation, that exactly one waits for you is how it's built. The same result held under both timer implementations below.

The one tick that waits explains the refresher of the opening story. The same thing in small, a 30 ms ticker and 45 ms of work per run:

```
== ticker: 30 ms interval, each run takes 45 ms: when do the runs start? ==
  30 76 121 166 212 257 302  (ms)
```

A run starts every 45 ms. When a run ends, a tick from the meantime is already there, so the next run starts at once. No tick is skipped to give you a rest. Two consequences you have to design for:

- **A ticker is not a scheduler.** "Every 30 s" becomes "all the time" as soon as the work takes longer than 30 s. That is a trap with a feedback loop: the database gets slower, so the refresh takes longer, so the refresher never stops asking. If you want a pause between two runs, make the pause yourself: `time.Sleep`, or a timer that you `Reset` *after* the work. If work must happen on a fixed schedule regardless of duration, run it in its own goroutine with its own bound (Chapter 3), and decide what happens when runs overlap.
- **You cannot count ticks to measure time.** A tick count is a count of *receptions*. Use `time.Since` for elapsed time.

## The Go 1.23 timer change

Before Go 1.23, a `time.Timer`'s channel had a buffer of one, and the runtime held on to every timer until it fired or was stopped. Go 1.23 changed both. The `time` package documentation now says, of `NewTimer`: "As of Go 1.23, the garbage collector can recover unreferenced timers, even if they haven't expired or been stopped" and "the channel is synchronous (unbuffered, capacity 0), eliminating the possibility of those stale values." The old behaviour is still available with `GODEBUG=asynctimerchan=1`, which makes it possible to measure what changed. Same program, same container:

```
                                                   Go 1.23+     asynctimerchan=1
time.After(1 min) in a select loop, 1M iterations  +0.1 MiB     +263.6 MiB
stale values after Stop+Reset, of 1000             0            1000
```

**The `time.After` leak is gone.** Under the old behaviour each iteration created a one-minute timer that stayed reachable from the runtime's timer heap until it fired — a million timers, **264 MiB**, released a minute later. That is the first opening story exactly. Under current semantics an unreferenced timer is garbage as soon as the `select` moves on. `time.After` is now fine inside loops; the documentation says so directly ("There is no reason to prefer NewTimer when After will do"). You no longer need `defer t.Stop()` for garbage collection, only when you actually want the timer not to fire.

**The stale value is gone.** Under the old behaviour, a timer that had fired put its value in the one-slot buffer; `Stop` did not remove it, `Reset` did not remove it, and the next receive got the *old* expiry immediately — **every one of 1,000 trials**. That is the third opening story: an "immediate" retry. The pre-1.23 fix was a notorious idiom:

```go
if !t.Stop() {
    <-t.C      // drain the stale value; blocks forever if somebody has read it
}
t.Reset(d)
```

With a synchronous channel there is nothing to drain: after `Stop` or `Reset` returns, no stale value can be received. You can delete the idiom from code in modules that have the new semantics.

What happens if you leave it in? The internet says "it blocks forever in Go 1.23". The lab tried it, 200 times each:

```
if !t.Stop() { <-t.C }              Go 1.23+     asynctimerchan=1
timer fired, nobody has read        0 blocked    0 blocked
timer fired, value already read     200 blocked  200 blocked
```

So the danger is the same as it always was. If the value was already received, for example in a `select` some lines above, the drain waits for a value that never comes, in the old semantics as in the new one. And in the harmless case the new `Stop` returns `true` for a timer that has fired but was never read, so the receive isn't even tried. Upgrading `go.mod` doesn't break the idiom. It makes it superfluous, and with it the bug it always could cause.

**Which semantics you get is decided by `go.mod`.** GODEBUG defaults are selected by the `go` line of the main module (the go.dev GODEBUG documentation), so a module still declaring `go 1.21` gets the old timers even when compiled with Go 1.26 — the same mechanism as Chapter 8's loop-variable change. And the documentation warns that `asynctimerchan` "may be removed in Go 1.27 or later", after which the old behaviour will not be available at all. **[Implementation detail]** of the transition; the new semantics are the documented behaviour going forward.

## Wall clock and monotonic clock

Computers have two clocks, and code that confuses them has bugs that appear once a year.

- The **wall clock** is the time of day. It can jump — backwards when NTP corrects a fast clock, forwards and backwards when an administrator or a VM migration sets it, and by a repeated second at a leap second unless the time source smears it. Use it for *timestamps*: when did this happen, in human time.
- The **monotonic clock** only moves forward, at a steady rate, from an arbitrary origin. It is meaningless as a date and exactly right for *durations*: how long did this take, has this deadline passed.

Go puts both in one `time.Time`. `time.Now()` returns a value carrying a wall reading and a monotonic reading, and subtraction (`Sub`, `Since`, `Until`), comparisons (`Before`, `After`), and deadlines use the monotonic reading when both values have one. You can see it:

```
time.Now():                2026-09-27 03:32:42.127506155 +0000 UTC m=+3.016848781
t.Round(0) (reading gone): 2026-09-27 03:32:42.127506155 +0000 UTC
after JSON round trip:     2026-09-27 03:32:42.127506155 +0000 UTC
t.Equal(back): true   t == back: false
```

The `m=+3.016…` suffix is the monotonic reading (seconds since the process started). Three rules follow:

- **Durations measured with `time.Since(start)` are safe against clock jumps** — as long as `start` came from `time.Now()` in this process. **[Guaranteed]**.
- **The monotonic reading does not survive leaving the process.** Serialization (JSON above, a database, a log line, gob) and `t.Round(0)` strip it. A duration computed between a deserialized time and `time.Now()` uses the wall clock and can be negative after a clock correction. Deadlines that cross a process boundary are wall-clock deadlines and must tolerate skew; Module 11 is about exactly how much.
- **Compare times with `t.Equal(u)`, never `==`.** `==` compares the struct fields, including the monotonic reading and the `Location` pointer, so the same instant compares unequal to itself after a round trip — `t == back` is `false` above. The documentation's own advice: "prefer t.Equal(u) to t == u". The same applies to using `time.Time` as a map key: strip it with `Round(0)` and normalize with `UTC()` first.

## Making time-dependent code testable

A batcher that flushes every 100 ms, a cache with a TTL, a circuit breaker with a cool-down, a rate limiter (P1.5) — all of them read the clock and wait on timers, which makes them slow to test and flaky when tested with real time. There are two ways out.

**Inject a clock.** Code depends on a small interface instead of calling `time` directly:

```go
type Clock interface {
    Now() time.Time
    NewTimer(d time.Duration) Timer   // Timer wraps C(), Stop(), Reset()
}
```

Production passes a real clock; tests pass a fake whose `Advance(d)` moves time forward and fires due timers. This works everywhere and makes time explicit in the design, which is sometimes valuable. Its costs are real: every time-using dependency must accept the clock (including third-party code that won't), and a fake that advances time must coordinate with goroutines that are about to wait on it, which is where fake clocks usually go wrong.

**Or use `testing/synctest`** (Go 1.25), which removes the need for injection. The test body runs in a *bubble*; inside it, the `time` package uses a fake clock that starts at midnight UTC 2000-01-01 and **advances only when every goroutine in the bubble is durably blocked** — at which point it jumps straight to the next timer. `synctest.Wait()` blocks until every other goroutine in the bubble is durably blocked, which is the synchronization point fake clocks lack. The lab's test drives a batcher that flushes on a 100 ms ticker:

```go
synctest.Test(t, func(t *testing.T) {
    b := &batcher{}
    in, done := make(chan int), make(chan struct{})
    go b.run(in, 100*time.Millisecond, 1000, done)

    for i := range 3 { in <- i }
    time.Sleep(99 * time.Millisecond)
    synctest.Wait()
    // assert: nothing flushed yet
    time.Sleep(time.Millisecond)            // the 100 ms tick
    synctest.Wait()
    // assert: exactly one batch of 3
    time.Sleep(time.Hour)                   // an hour of idle ticks
    synctest.Wait()
    // assert: still one batch -- idle ticks flush nothing
    close(done)
})
```

```
=== RUN   TestBatcherFlushesOnInterval
    timelab_test.go:88: simulated 1h0m0.1s
    timelab_test.go:90: real time taken: 58.321468ms
--- PASS: TestBatcherFlushesOnInterval (0.06s)
```

**An hour and 100 ms of simulated time in 58 ms of real time**, with no injected clock and exact assertions at the 99 ms and 100 ms boundaries. Chapter 12 builds on this; here, the constraints that matter for time:

- **"Durably blocked" is a precise list.** Channel operations on channels created in the bubble, `select` over such channels, `time.Sleep`, `sync.Cond.Wait`, and `WaitGroup.Wait` count. **Mutex locking, network I/O, and system calls do not** — a goroutine blocked on a `sync.Mutex` held by another goroutine in the bubble does not let time advance. Code that waits on a mutex or a socket needs restructuring or a fake at that boundary.
- **The race detector knows nothing about the fake clock.** After a `Wait`, no other goroutine is running, so reading the batcher's fields without its lock looks safe. But a later tick takes the lock again, and nothing in the [memory model](../04-go-runtime/08-atomics-and-the-memory-model.md) orders your read before that. `-race` reports it, so the lab's test reads through a method that takes the lock.
- **Everything must happen inside the bubble.** Channels and timers created in a bubble panic if used from outside it. Shared package-level state (a global cache, a real network client) breaks the isolation.
- **If every goroutine is blocked and no timer is pending, `synctest.Test` panics with a deadlock** — which, unlike the runtime detector in Chapter 7, is exactly what you want in a test.

## What breaks this design

- **Tickers drop ticks and keep one**, so any logic that counts ticks is wrong, and work that takes longer than the interval runs without a pause.
- **Old modules get old timers.** A `go.mod` still at `go 1.22` or earlier keeps the leak and the stale-value bug, and the drain idiom must stay there, only where nobody else can have received the value.
- **Wall-clock durations go negative.** Anything computed from a deserialized time, a database timestamp, or another host's clock can jump backwards.
- **Timeouts are not guarantees.** A 100 ms timer fires *at least* 100 ms later; under GC assist or oversubscription (Module 04), later still. Timeouts bound waiting; they do not bound work.
- **Fake time and real I/O do not mix.** Both fake clocks and `synctest` stop at the process boundary; tests that touch the network are back to real time.

## Experiment

The claims under test: *tickers drop; Go 1.23 fixed the timer leak and the stale value, controlled by `go.mod`; the monotonic reading does not survive serialization; `synctest` runs simulated time exactly.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab sh -c '
  go build -o /tmp/timelab ./05-go-concurrency/timelab &&
  /tmp/timelab && GODEBUG=asynctimerchan=1 /tmp/timelab &&
  go test -count=1 -v -run TestBatcher ./05-go-concurrency/timelab'
```

Predict, then measure:

1. Change the ticker's receiver from 25 ms to 9 ms. Predict the tick count, and the maximum gap. Then make the refresher rest for 30 ms after every run. What did you have to change?
2. Run `afterInLoop` under `asynctimerchan=1` and sample heap every 10 s for 70 s. Predict the shape of the curve.
3. `drain` runs the old idiom in both semantics. Print what `Stop` returned in each of the four cases, and explain with it why the unread timer never blocks.
4. Put the timelab in its own module with `go 1.22` in `go.mod` (as Chapter 8's `testdata` did) and run it without any `GODEBUG`. Which behaviour do you get?
5. In the synctest test, protect `pending` with a `sync.Mutex` held across the flush and add a goroutine that blocks on that mutex while the ticker waits. What happens to the fake clock, and why? Read the "durably blocked" list before you guess.

## Exercises

1. **Diagnose.** The three opening stories. For each, name the mechanism, say whether current Go fixes it, and if so, what the service must change in `go.mod` to get the fix.
2. **Design.** A job must run every 5 minutes, takes between 30 s and 8 minutes, and must never run two instances at once. Write the scheduling loop and say what happens when a run takes 8 minutes.
3. **Review.** What goes wrong, and when?

   ```go
   type Session struct{ Expires time.Time }

   func (s Session) Valid() bool { return time.Now().Before(s.Expires) }

   // s is loaded from Redis, where Expires was stored as JSON by another host.
   ```

4. **Reasoning.** Explain why `synctest` refuses to advance time while a goroutine is blocked on a `sync.Mutex`, but will advance it while a goroutine is blocked on an unbuffered channel.
5. **Design.** Write the `Clock` interface and fake for a token-bucket rate limiter (P1.5), and a test that checks it allows a burst of 10 and then one request per 100 ms. Then write the same test with `synctest` and compare them.

## Common misconceptions

- **"A ticker delivers a tick every interval."** At most one per interval; missed ticks are dropped. Measured: 39 of 100 with a slow receiver.
- **"If the work takes longer than the interval, the ticker skips and waits for the next one."** One missed tick is kept, so the next run starts at once. Measured: 45 ms of work on a 30 ms ticker runs every 45 ms.
- **"`time.After` in a loop leaks."** It did before Go 1.23: 264 MiB per million iterations, measured. Not in modules at `go 1.23`+.
- **"After `Stop`, drain the channel before `Reset`."** Required before Go 1.23 (1,000 of 1,000 stale values without it). Unnecessary after. In both, it blocks forever if the value was already received.
- **"`time.Since` is affected by NTP adjustments."** Not when both times come from `time.Now()` in the same process — it uses the monotonic reading.
- **"`t == u` compares instants."** It compares struct fields, including the monotonic reading and the location; the same instant can compare unequal. Use `Equal`.
- **"Time-dependent code needs sleeps in its tests."** An injected clock or `synctest` tests an hour of behaviour in milliseconds, exactly.

## Interview perspective

Timer questions are a quick depth check: "what happens with `time.After` in a `select` loop?" has a version-dependent answer, and saying "it used to retain every timer until it fired; since Go 1.23 they're collectable, and `go.mod` selects the behaviour" shows you track the language. "How would you test a component with a TTL?" should get an injected clock or `synctest`, not sleeps. Wall-versus-monotonic comes up in distributed-systems interviews as "why can a lease expire early?" — Module 11 continues that thread.

## Solution to the prediction

(1) **39 ticks** — the ticker keeps one tick for a slow receiver and drops the others; the gap between receptions is set by the 25 ms of work. (2) **+0.1 MiB** in current Go, because unreferenced timers are collectable; **+263.6 MiB** before Go 1.23 (reproduced with `GODEBUG=asynctimerchan=1`), because each one-minute timer stayed in the runtime's heap until it fired. (3) **No** in current Go — the timer channel is synchronous, so no stale value can be received after `Stop` or `Reset` returns; **yes, every time** before Go 1.23 (1,000 of 1,000), because the fired value sat in the channel's one-slot buffer. Which semantics a program gets is decided by the `go` line in its main module's `go.mod`.

## Summary

- Tickers drop ticks for slow receivers and keep at most one (measured: 39 of 100). Work that takes longer than the interval runs back to back. A ticker is not a scheduler; don't count ticks as time.
- Go 1.23 made timers collectable when unreferenced and their channels synchronous. Measured against the old behaviour: `time.After` in a loop went from +264 MiB to +0.1 MiB per million iterations, and stale values after `Stop`+`Reset` from 1,000/1,000 to 0. The `go.mod` `go` line selects the behaviour; after the upgrade the old drain idiom isn't needed any more.
- `time.Time` carries a wall and a monotonic reading; durations within a process are safe against clock jumps, but serialization and `Round(0)` strip the monotonic reading. Compare with `Equal`, never `==`.
- Make time-dependent code testable with an injected clock or `testing/synctest`, whose fake clock advances only when every goroutine in the bubble is durably blocked — measured: an hour simulated in 58 ms. Mutex waits and I/O are not durably blocking.

## Further reading

- [`time` package documentation for `NewTimer`, `NewTicker`, and `Time`](https://pkg.go.dev/time#NewTimer) (docs). The Go 1.23 change is documented in place, including the `asynctimerchan` setting and its planned removal.
- [Go, Backwards Compatibility, and GODEBUG](https://go.dev/doc/godebug) — go.dev (documentation). How `go.mod`'s `go` line selects defaults like `asynctimerchan`, and how to override them.
- [Testing concurrent code with testing/synctest](https://go.dev/blog/synctest) — The Go Blog (article, 2025). The design of bubbles and durable blocking, by the package's author.
