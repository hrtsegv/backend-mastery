---
title: "Green for ten minutes, dead after forty"
sidebar_label: Soak and load tests
description: "Five leaks in a small service, and a soak test that finds none of them as long as all requests succeed. Which numbers to watch, how to calculate from ten seconds to three days, why healthy services grow too, and how a month passes in 50 milliseconds."
---

# Green for ten minutes, dead after forty

*This story is constructed. The numbers are measured below.*

A service passes its load test: ten minutes at 20 requests per second, no errors, p99 in the green. It goes live on Friday at 10:00. At 10:40, every request fails: `too many open files`.

The cause is one missing line. When another service answers with a 500, the code returns early and forgets `res.Body.Close()`. The connection stays open. In production, 1% of the answers are 500s. In the load test, the other service was a fake, and the fake never failed.

:::tip[Predict first]
A small service has five leaks, one at a time: a metric label per customer, sessions that nobody cleans up, a goroutine that waits forever after a timeout, an answer that isn't closed after a 500, and a place in a pool that isn't given back after an error. You send 12,000 requests and look at memory, goroutines, open files and busy places. (1) How many of the five do you find if all requests succeed? (2) The version *without* a leak: does its memory grow? (3) Which leak kills the service first, and after how long?
:::

## Three things that a leak can depend on

A leak is something that grows and shouldn't. The useful question isn't "what?", but **"with what does it grow?"**:

| Grows with … | Example | Your test needs |
|---|---|---|
| every request | a label per customer | many *different* requests |
| **certain errors** | body, goroutine, place in the pool | these errors |
| time | sessions, tickers, certificates | time |

A classic soak test ("three days with normal load") covers the first row and part of the third. The most expensive leaks are in the second one.

## Five leaks

`soaklab` sends 12,000 requests in rounds of 1,000, and looks at four numbers after each round: memory after a garbage collection, goroutines, open files, busy places in the pool. The first two rounds don't count, because caches and pools are being filled.

**If all requests succeed**, growth per 1,000 requests:

| Leak | Memory | Goroutines | Files | Busy places |
|---|---:|---:|---:|---:|
| **none** | **+105 KB** | · | · | · |
| labels | +130 KB | · | · | · |
| sessions | +94 KB | · | · | · |
| waiting | +92 KB | · | · | · |
| bodies | +91 KB | · | · | · |
| slots | +92 KB | · | · | · |

It finds **nothing**. All six rows look the same, including the healthy one.

**If 3% of the requests end in an error** (1% timeout, 1% a 500 from the other service, 1% invalid):

| Leak | Memory | Goroutines | Files | Busy places |
|---|---:|---:|---:|---:|
| none | +91 KB | · | · | · |
| labels | +133 KB | · | · | · |
| sessions | +92 KB | · | · | · |
| **waiting** | +97 KB | **+9** | · | · |
| **bodies** | +345 KB | **+33** | **+22** | · |
| **slots** | – | – | – | **full after 5,921 requests** |

Same program, same load, 3% errors. Three of five leaks are now unmistakable. "Slots" is the most dramatic: after 50 invalid requests, the pool is empty, and nothing works any more.

**So a load test without errors tests the half of your code that's least likely to leak.** Mix in what really occurs: timeouts, 500s, invalid requests, callers that hang up. Take the rates from production ([Module 15](../15-observability/index.md)), and multiply the rare ones by ten.

### Memory is the worst of the four numbers

The healthy version grows by 100 KB per 1,000 requests. That's no leak: each customer gets a session that's valid for 30 minutes. After half an hour, as many expire as are created, and the curve becomes flat. A test of ten seconds can't know that.

Two rules follow:

1. **The test has to be longer than the longest expiry**, two or three times. Sessions of 30 minutes need more than an hour. Or make the expiry a setting, and test with 30 seconds.
2. **Count things, not bytes.** Goroutines, files, connections, busy places, entries in a map. These numbers have a value that you know: after the load, they must be *back where they were*. For memory, there's no such value.

The sessions leak and the healthy version can't be told apart here at all. The number that would do it is `len(sessions)`, as a metric. For everything in your program that grows and shrinks (maps, queues, caches, pools), publish its size.

## From ten seconds to three days

You don't have to wait until it breaks. Measure the slope, and calculate. At 20 requests per second:

| Leak | What's exhausted | After |
|---|---|---:|
| slots | 50 places in the pool | **5 minutes** |
| bodies | 1,024 open files | **40 minutes** |
| labels | 512 MB of memory | 2.3 days |
| sessions | 512 MB of memory | 3.3 days |
| waiting | a million goroutines | 63 days |

It explains why some leaks are found on the first day and others only in the first quiet week without a release. A service that's deployed daily never lives long enough for its leaks. Then comes the Christmas break.

An extrapolation assumes that the growth stays the same. **[Approximation]** So test the *assumption* as well: does it grow in each round, or only in the first three? The lab demands that the number has gone up in at least two thirds of the steps. A single difference between before and after says nothing, because one round with many garbage collections is enough to fool you.

## A month in 50 milliseconds

What depends on time can be tested without waiting. In a `synctest` bubble, the clock is simulated ([Chapter 2](./02-hidden-inputs.md#or-leave-the-code-as-it-is)), and the program with its real timers lives through 30 days:

```go
synctest.Test(t, func(t *testing.T) {
	s := newService()
	for range 30 * 24 * 60 {
		s.request(t.Context(), randomCustomer(), mix())
		time.Sleep(time.Minute)
	}
	if n := len(s.sessions); n > 100 {
		t.Errorf("%d sessions after 30 days", n)
	}
})
```

| Sessions in memory after | 1 day | 7 days | 30 days | Computing time |
|---|---:|---:|---:|---:|
| healthy | 32 | 32 | 32 | 52 ms |
| with the leak | 1,440 | 10,079 | 43,194 | 41 ms |

What can't be seen in the 30-second test is obvious here. And the bubble finds the leak "waiting" without being asked: if goroutines are left at the end that can never continue, the test panics with `deadlock: main bubble goroutine has exited but blocked goroutines remain`.

What doesn't work in the bubble: real sockets, files, other processes. So "bodies" isn't found this way. The two kinds of tests complement each other: **the bubble for time, the real load for resources.**

## The load test as a test

A load test that creates a diagram that somebody looks at is an investigation. A *test* turns red by itself. [Module 16](../16-performance/10-regression-testing.md) explained how to compare two versions without being fooled by noise. Here it's about the other questions, those with a yes or no answer:

| Course of the load | Question | Condition |
|---|---|---|
| Steady for a while | Does it leak? | slopes as above |
| **Steady, then nothing** | Does it clean up? | after 30 s, goroutines, files and pool are the same as before the test |
| Steps upwards | Where's the limit, and what happens there? | above the limit, it refuses quickly instead of getting slow ([Module 10](../10-scalability/index.md)) |
| **Peak, then normal** | Does it recover? | n seconds after the peak, everything's normal again |
| Steady, with one fault | What does a fault cost? | the promise from [Module 17](../17-reliability/01-what-do-you-promise.md) |

The two in bold are the cheapest and the most neglected. "Steady, then nothing" needs one minute and finds most leaks of the second kind. "Peak, then normal" finds systems that stay down after an overload ([Module 17](../17-reliability/14-checkpoint.md)).

```go
before := look()
load(t, 60*time.Second, withErrors)
eventually(t, 30*time.Second, func() bool {
	now := look()
	return now.goroutines <= before.goroutines+2 &&
		now.files <= before.files+2 && now.busy == 0
})
```

Note the two decisions in it. It waits for a *condition*, and not for a fixed time ([Chapter 12](./12-flaky-tests.md)). And it has a small tolerance, because an idle connection may be open now and not before.

**When?**

| | Duration | How often |
|---|---|---|
| The bubble (30 days) | milliseconds | with each `go test` |
| "Steady, then nothing" with errors | 1–2 minutes | every pull request, or every merge |
| Steps, peak | 10–20 minutes | every night |
| Real time, days | days | continuously, in the test environment |

For the last row, there's a simple trick: let one instance in the test environment run *without being replaced*, with a constant light load including errors, and put the same alerts on it as in production. It costs hardly anything and is always running.

## What breaks this design?

- **The load generator is the bottleneck, or leaks itself.** Look at its numbers, too.
- **The fakes are too good.** The other service that never answers with a 500 was the mistake at the beginning. Use the proxy from [Module 17](../17-reliability/10-chaos-experiments.md) in front of a real one.
- **Always the same 100 customers.** "Labels" and "sessions" stay flat then. The number of *different* values has to be like in production.
- **The limits are different.** `ulimit -n` is 1,024 in one place and 1,048,576 in the other. With the large limit, nothing breaks, and the leak lives for years.
- **One measurement after `GC()`.** The memory after a garbage collection jumps around. Take the slope over many points, and prefer things that you can count.
- **It's caused by the test.** The connection pool of your *client* grows, in the same process. Separate the two, or the leak is in the wrong half.

## Experiment

```bash
cd projects/labs
go run ./18-testing/soaklab         # 27 seconds
go test -v ./18-testing/soaklab     # 30 days, twice
go test ./18-testing/soaklab -waiting    # the bubble finds it alone
```

1. Add a sixth leak: a `time.Ticker` per request that nobody stops. Predict which column shows it. (Look up what has changed for timers since Go 1.23.)
2. Set `sessionLength` to 5 seconds. Can the first test now tell "sessions" from "none"? How long does it have to run at least?
3. Build "steady, then nothing" for one of your services, with 3% errors. Note the numbers before, directly after, and 30 seconds later.

## Exercises

1. **Calculation.** A service leaks one goroutine (about 4 KB with everything attached) for each request whose caller hangs up. 300 requests per second, 0.5% hang up. When are 2 GB full? Would you notice it if there's a release every Tuesday?
2. **Debugging.** A pod is killed for using too much memory after 9 days, and the heap profile only shows 80 MB in use. Name three things that use memory and aren't on the heap ([Module 16](../16-performance/index.md)).
3. **Design.** Which sizes would you publish as metrics for the job queue (P2.7)? For each one: what's the value after the load is gone?
4. **Decision.** The three-day soak test costs €400 per month and has found nothing in a year. What do you do before you switch it off?

## Common misconceptions

- **"The memory grows, so it's a leak."** The healthy version grew as well. Growth without an end is a leak.
- **"Go has a garbage collector, so there are no leaks."** All five are in Go. The collector removes what nobody can reach. A map entry can be reached.
- **"A longer test finds more."** Without errors, even a week finds only two of the five.
- **"In production, everything's restarted anyway."** Until the week in which nobody releases.

## Interview perspective

"Your service needs a restart every few days. How do you proceed?" Ask with *what* it grows: requests, errors, time. Then: which number that can be counted is growing with it? Calculate when it will be exhausted, and compare with the observed time. If the numbers fit, you've probably found the right leak. That's a better answer than "take a heap profile", even though you'll do that as well.

## Solution to the prediction

(1) **None.** Without errors, all rows look like the healthy one. With 3% errors, three are found immediately. The two in memory can't be told apart from normal growth in such a short time. (2) Yes, by about 100 KB per 1,000 requests, because sessions are valid for 30 minutes. (3) The places in the pool: after **5 minutes** at 20 requests per second. The open files last for 40 minutes.

## Summary

Leaks depend on requests, on errors, or on time. A load test without errors misses the worst ones, and a short one can't distinguish healthy growth from a leak. Count things that have to go back to their old value, measure slopes, and calculate when the limit is reached. For time, use the bubble, and 30 days pass with each `go test`. And turn the load test into a real test, with conditions for "after it" and not only for "during it".

## Further reading

- [Testing Time (and other asynchronicities)](https://go.dev/blog/testing-time) — Go blog (type: article). What the bubble can do, and what it can't.
- [Software Engineering at Google, Chapter 14: Larger Testing](https://abseil.io/resources/swe-book/html/ch14.html) — Joseph Graves (type: book chapter). Load, soak, chaos and production tests, with the question of who looks after them.
- [Package `runtime/metrics`](https://pkg.go.dev/runtime/metrics) (type: documentation). The numbers that every Go program can publish without any effort.
