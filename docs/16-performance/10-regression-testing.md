---
title: "Nothing was changed, and the benchmark is 89% faster"
sidebar_label: Regression testing
description: "A laptop doubles its speed after eight seconds, and a benchmark calls it progress. Eight rules that decide whether a change made a program slower, with their false alarms and their misses, on a quiet and on a busy computer. And what you can count instead of timing it."
---

# Nothing was changed, and the benchmark is 89% faster

This story isn't constructed. It happened while this module was being written.

A server with four busy cores finished 29 reports per second. According to the processor, 20 were possible. The first suspicion was the counter, the second was the clock, the third was the calibration of the work. All three were repaired or refuted, and the number remained. Then somebody looked at the speed of the processor, second by second, in steps of the calculation per nanosecond on four busy cores:

| Second | 1 | 3 | 5 | 6 | 7 | 8 | 9 | 10 | 12 | 14 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Speed | 0.34 | 0.35 | 0.35 | 0.35 | 0.37 | 0.58 | **0.67** | 0.66 | 0.66 | 0.66 |

The charger wasn't plugged in. On battery, this laptop calculates at half its speed for the first seven seconds, and then it decides that the matter is serious. With the charger, the same line reads 0.61 to 0.64 for all 16 seconds. (The lab prints it with `-clock`.)

Now imagine a benchmark: the old version for six seconds, two seconds for switching, then the new version for six seconds. The new one is 89% faster (0.66 instead of 0.35). Each of the two series is precise to within 3%, and `benchstat` would report p = 0.002, the lowest value that's possible with six runs each. The two versions are the same file.

:::tip[Predict first]
A function has become 5% slower. You measure the old and the new version ten times each, on a computer on which other jobs are running too. The rule is: alarm if p < 0.05. In how many of 100 cases do you notice the regression? And you compare 100 benchmarks with each pull request, with 2.5% false alarms for each one. How many pull requests are red although nothing is wrong?
:::

## Two ways of being wrong

A check that says "this change makes the program slower" can fail in two directions:

- **False alarm**: nothing has changed, and it's red. After the third one, everybody presses "repeat", and after the tenth, somebody removes the check.
- **Miss**: it's 5% slower, and it's green.

You can reduce either of them easily, at the expense of the other. So you need both numbers. `gatelab` determines them: it measures three functions 150 times each, always one after the other in turn. The old version, *the same version again*, and one that does 5% more work. Then each rule decides 10,000 times, on randomly chosen parts of these measurements. Once on a quiet computer, and once with neighbors that calculate at random times:

| Rule: alarm if … | Quiet: false alarms | … 5% found | Neighbors: false alarms | … 5% found |
|---|---:|---:|---:|---:|
| 1 run each, more than 5% slower | 4–9% | 39–42% | **27–31%** | 49–58% |
| 10 runs each, mean more than 5% slower | 0% | 27–36% | 3% | 24–65% |
| 10 runs each, median more than 3% slower | 0–2% | 90–95% | 12–26% | 48–85% |
| … but the old 10 are from another time | **4–22%** | 64–86% | **31–38%** | 55–72% |
| 10 pairs, median of the *ratios* above 3% | 0–4% | 86–94% | 15–21% | 71–89% |
| **30 pairs**, median of the ratios above 3% | **0%** | **84–100%** | **0%** | **87–100%** |
| 10 runs each, p < 0.05 | 0% | 69–87% | 0–2% | **15–37%** |
| 10 runs each, p < 0.05 and more than 3% slower | 0% | 67–83% | 0–2% | 15–37% |

The two values are from two runs of the whole lab, a few minutes apart, on mains power. How far they differ is a result in itself: even the quality of a rule can only be stated roughly.

What's the same in both:

- **One run is worthless.** With neighbors, it raises an alarm in almost a third of the cases in which nothing has changed, and it still misses about half of the regressions. That's the most common way of comparing: "I ran it before and after."
- **Old numbers are the worst idea.** Same rule, same computer, but the ten old runs are from a different minute: up to 22% false alarms on a quiet computer, and a third with neighbors.
- **A p-value protects you from false alarms, and not from misses.** With neighbors, it finds only 15 to 37 of 100 regressions. So "no significant difference" means very little if the measurement is noisy.
- **Pairs and patience win.** Each new run is divided by the old run right next to it. If a neighbor starts to calculate, it hits both. With 30 pairs, there was no false alarm in either run, and at least 84% were found, *even on the busy computer*.

**And if there are many?** With 2.5% false alarms per benchmark and 100 benchmarks, at least one of them is red in 1 − 0.975¹⁰⁰ = **92%** of all pull requests. So: few benchmarks, for what really matters. Require a minimum size in addition to the p-value. And repeat a red one automatically, once.

### Alternate

If you take only one thing from this chapter, take this: **old, new, old, new**, and never ten times old and then ten times new. Whatever changes slowly (clock, temperature, neighbors) then hits both sides equally.

```bash
git worktree add /tmp/base main
(cd /tmp/base && go test -c -o /tmp/old.test ./internal/render)
go test -c -o /tmp/new.test ./internal/render

for i in $(seq 10); do
  /tmp/old.test -test.run '^$' -test.bench . -test.benchmem >> old.txt
  /tmp/new.test -test.run '^$' -test.bench . -test.benchmem >> new.txt
done
benchstat old.txt new.txt
```

That's also the reason why a baseline in a file ("last month, it was 41 µs") is worthless as a limit. It comes from another computer, or from the same one on another day. Always measure both sides *now*.

## Better: count

Time is the noisiest quantity that you can measure. Much of what makes programs slow can be *counted*, and then there's neither noise nor a p-value:

| Count | Finds | How |
|---|---|---|
| allocations and bytes per call | garbage, a pool that no longer works | `testing.AllocsPerRun`, `B/op` |
| queries per request | N+1 | a wrapper around the driver |
| round trips | a batch that has fallen apart | a counter in the test proxy |
| system calls, `fsync` | lost `sendfile`, lost group commit | `strace -c`, an `fsync` function that can be replaced |
| bytes of an answer | a field that nobody needs | the length in the test |
| growth | loops within loops | see below |

```go
func TestRender_Allocs(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { render(io.Discard, orders) }); n > 2 {
		t.Errorf("%.0f allocations, allowed are 2", n)
	}
}
```

Such a test takes milliseconds, runs with every `go test`, and is either right or wrong. **Everything that can be counted belongs here. Time is for the rest.**

### Growth

The most expensive regressions aren't the ones with 5%. They're loops within loops, which nobody notices with ten test records. To find them, you don't have to know how fast the function should be. You only have to compare it *with itself*, with eight times as much data:

| Time for 8,000 IDs, divided by the time for 1,000 | Quiet | With neighbors |
|---|---:|---:|
| Duplicates found with a map | 8.9 | 8.3 |
| Duplicates found by searching a slice | **61** | **60** |

About 8 means: grows with the data. About 64 means: with its square. The gap is so large that a limit of 20 is never wrong by chance, on any computer, on battery or not. Take the shortest of several runs, because disturbances can only make it longer.

```go
if g := growth(dedupe, 1000); g > 20 {
	t.Errorf("8 times the data takes %.0f times as long", g)
}
```

This one test would have prevented more incidents than all the benchmarks together.

## Three places

| | Every pull request | Every night | Every deployment |
|---|---|---|---|
| **What** | counts, growth, 5 to 10 benchmarks in alternation | load test in steps ([Chapter 2](./02-load-testing.md)) | **the new version next to the old one**, with real traffic |
| **Finds** | your own mistakes, at once | interactions, limits, slow drifts | what no test imitates |
| **Duration** | under 5 minutes | hours | 15 to 60 minutes |
| **Red means** | doesn't go in | somebody looks at it in the morning | automatically back |

The third column is the strongest one. Two versions, at the same time, in the same data center, with the same customers. That's once again *alternating*, only with instances. The best quantity for it is **CPU per request**: it hardly depends on the load, it has little noise, and it's meaningful after minutes. For a p99, you need a thousand requests per window and version ([Module 15](../15-observability/04-histograms.md#how-many-requests-does-a-p99-need)).

## Budgets

A regression check only compares with yesterday. If each week brings 1%, no rule ever fires, and after a year it's 68% (1.01⁵²).

So there's a second question: not "slower than before?" but **"still good enough?"** A budget is a number with an owner:

| Quantity | Budget | Today | Who decides about exceptions |
|---|---:|---:|---|
| p99 of `POST /orders`, at the client | 250 ms | 180 ms | the team `orders` |
| Queries per order | 6 | 5 | the team `orders` |
| CPU per request | 4 ms | 3.1 ms | platform |
| Answer of `GET /orders`, compressed | 50 KB | 41 KB | the team `app` |

If a change needs more, that isn't forbidden. It only becomes a decision instead of an accident: somebody raises the number, in the same pull request, with a reason.

Divide a budget for a chain among its members *before* they're built: 250 ms for the customer, of which 40 for the edge, 120 for `orders`, 60 for the payment service, and 30 in reserve. Percentiles can't be added exactly ([Module 01](../01-engineering-foundations/05-latency-is-a-distribution.md#you-cannot-average-percentiles)), but their sum is a cautious estimate.

## What breaks this design?

- **The runner in the cloud.** Shared machines have neighbors that you can't see, and today's runner has a different processor from yesterday's. There, count, compare ratios, and leave out times. Or use one machine of your own.
- **The benchmark measures something that no longer exists.** The function is no longer called in production, but it's still being defended. Look through the list every few months, together with a profile.
- **The change makes one thing slower and another one faster.** Then no rule decides, but a person with the budget.
- **An improvement that nobody notices.** If the limit stays at 41 µs after you've reached 20, there's now room for 100% regression. Lower the limits when you've gained something.
- **The test data is too small.** 5% slower with 10 records, and 100 times with 10,000. That's why growth is on the list.

## Experiment

```bash
cd projects/labs
go run ./16-performance/gatelab           # 40 seconds, no server needed
go run ./16-performance/gatelab -clock    # 16 seconds: does your clock stay the same?
```

1. Start `-clock` twice on a laptop, with and without the charger. Then look at how long your usual benchmarks take. Which of them have finished before the clock changes?
2. Predict what the rule with 30 pairs finds if the new version is only 2% slower. Change `work` accordingly.
3. Add the rule "10 runs each, compare the *fastest* one". When is it better than the median, and when is it worse?
4. Write the growth test for a function of your own project that loops over a list. Did you know the result?

## Exercises

1. **Calculation.** A rule has 4% false alarms and is applied to 12 benchmarks. How many pull requests are red without a reason? How many, if a red one is repeated once and must be red twice?
2. **Design.** You have only shared runners in the cloud. Write down which five checks you'd set up for a service with a database, and what remains undetected.
3. **Debugging.** The nightly test has been showing 12% more CPU per request since Tuesday. On Tuesday, there were 31 changes. How do you find the one, and how many test runs does that take?
4. **Decision.** A security update of a library makes each request 6% more expensive. The check is red. What happens next, and who decides?

## Common misconceptions

- **"A tiny p-value means that the change is the cause."** It means that the two *series* differ. Here, the cause was a charger.
- **"More runs help against everything."** Against noise, yes. Not against a clock that changes in between.
- **"We have a performance test."** How often is it wrong? If nobody knows, nobody will believe it when it matters.
- **"±1% is precise."** Each of the two halves was, too.

## Interview perspective

"How do you prevent a service from slowly getting slower?" Many people say: benchmarks in CI. Good answers mention the problem right away: benchmarks in CI are noisy, and noisy checks get switched off. Then the order: count what can be counted, alternate what has to be timed, compare new and old in production at the same time, and a budget against the slow drift. If you're asked for a number, name the 92%.

## Solution to the prediction

With neighbors, the rule with p < 0.05 and ten runs found only **15 to 37 of 100**, although a 5% regression was really there. It raised hardly any false alarms in return.

With 100 benchmarks at 2.5% each, **92%** of the pull requests are red without a reason.

## Summary

A check for regressions can raise false alarms and miss things, and you have to know both rates. Never compare with a number from another time: alternate between old and new, and compare each run with its neighbor. Whatever can be counted (allocations, queries, bytes, growth) needs no statistics at all and finds the worst mistakes. In production, the new version next to the old one is the best test, measured by the CPU per request. Budgets protect against the many small steps that no comparison notices. And before you measure: plug in the charger.

## Further reading

- [The Use of Change Point Detection to Identify Software Performance Regressions in a Continuous Integration System](https://arxiv.org/abs/2003.00584) — David Daly and others, MongoDB (type: paper). How a large project got away from limits and false alarms.
- [Package `benchstat`](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat) — Go (type: documentation). Read the tips at the end: how many runs, and why you shouldn't repeat until it fits.
- [Producing Wrong Data Without Doing Anything Obviously Wrong!](https://dl.acm.org/doi/10.1145/1508244.1508275) — Todd Mytkowicz and others (type: paper). The size of an environment variable changes the speed of a program by more than many optimizations do.
