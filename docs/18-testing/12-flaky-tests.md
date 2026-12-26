---
title: "The build is red in one of five runs, and nobody looks any more"
sidebar_label: Flaky tests
description: "Eight flaky tests and the conditions that bring each of them out: alone, in another order, 110 times, with -race, twice at once, in another time zone. What repeating does to real errors, how often a repaired test has to pass, why bisecting fails with a flaky test, and a quarantine that doesn't become a graveyard."
---

# The build is red in one of five runs, and nobody looks any more

*This story is constructed. The numbers are calculated and measured below.*

A project has 1,000 tests. 20 of them fail in one of a hundred runs for no apparent reason. That's one failure in 5,000 test results. Everybody would call this a good suite.

But the build is red if *one* test is red. That happens in 18% of the runs. After a few weeks, everybody knows what to do: press "repeat". One day, a test turns red because of a real error. Somebody presses "repeat", it's green, and it's merged.

A test that's wrong now and then doesn't only cost time. **It teaches people to ignore red.**

:::tip[Predict first]
(1) The pipeline repeats failed tests automatically and only reports those that fail three times in a row. How does this change the chance of noticing a *real* error that shows itself in 10% of the runs? (2) A test failed in 1% of the runs. You've repaired it. How often must it pass in a row until you may be 95% sure? (3) You're looking for the guilty commit among 1,000 with a test that fails in half of the runs, one run per step. How likely is it that you'll find the right one?
:::

## What's behind it?

A test is **flaky** if it gives different results for the same code. The code didn't change, so something else did: an input that nobody has declared ([Chapter 2](./02-hidden-inputs.md)).

At Google, [1.5% of all test runs](https://testing.googleblog.com/2016/05/flaky-tests-at-google-and-how-we.html) were affected in 2016. And when a test turned from green to red, a flaky test was involved in **84%** of the cases. Imagine a smoke detector like that.

A [study of 161 repairs](https://mir.cs.illinois.edu/marinov/publications/LuoETAL14FlakyTestsAnalysis.pdf) in open-source projects says where it comes from:

| Cause | Share |
|---|---:|
| Doesn't wait properly for something asynchronous | 45% |
| Concurrency | 20% |
| Depends on the order of the tests | 12% |

Two more numbers from this study are worth remembering. 78% of the flaky tests had been flaky **since they were written**. So look closely when a test is *new*: run it a few hundred times before it's merged. And 24% of the repairs changed the *program*, and nearly all of those repaired a real error in it. **A flaky test is a report about an error.** You just don't know yet whether it's in the test or in the program.

## Each cause has its condition

"Can't reproduce it" usually means: repeated the same thing a few times. But a cause only shows itself if you change what it depends on. `flakelab` has eight flaky tests and runs each of them under different conditions. In how many percent of the runs does it fail?

| Test | As usual | Alone | Shuffled | 110 times | With race | Two at once | Other zone |
|---|---:|---:|---:|---:|---:|---:|---:|
| Waits for a fixed time | · | · | · | · | **100** | · | · |
| Needs another test | · | **100** | **46** | · | · | · | · |
| Order of a map | 12 | 16 | 6 | **100** | 16 | 14 | 20 |
| Fixed port | · | · | · | · | · | **42** | · |
| Date and time zone | · | · | · | · | · | · | **50** |
| Chance | 2 | · | · | **90** | 2 | 2 | · |
| Data race in the program | · | · | · | · | **100** | · | · |
| Never gives something back | · | · | · | **100** | · | · | · |

"·" is 0 of 50 runs (10 for "110 times", which is `-count=110`). "Shuffled" is `-shuffle=on`, "with race" is `-race`.

**In the first column, there are two of eight.** Six of these tests are perfectly green on your computer. That's how they got through the review.

**Each lever finds different ones.** So the table is a tool. Read it from right to left: if a test only fails if two builds run on the same machine, then look for something that both share. A port, a file in `/tmp`, a name in a database.

| Lever | What it changes | Finds |
|---|---|---|
| `-run '^TestX$'` | no predecessors | needs another test |
| `-shuffle=on` | order; the seed is printed | dependence on order |
| `-count=200` | many times in *one* process | leftovers, chance, map |
| `-race` | reports data races, and makes everything slower | data races, tight time limits |
| `-cpu=1,2,16` | number of processors | orders of goroutines |
| twice at once | shared machine | ports, files, database names |
| `TZ=…`, faked date | place and time | zone, end of month, leap year |

We also tried running all processors at full load, and here it found nothing new. The test that waits for 4 milliseconds failed in 4% of the runs once, and in none the next time. `-race` found the same test at once, for another reason: it reads a variable that somebody else writes.

**[Common practice]** Run new and changed tests with `-race -shuffle=on -count=50` in CI, only those. That finds most of them before they're merged.

## Pressing "repeat"

Many pipelines repeat failed tests by themselves. Let's calculate what this does, with the 20 flaky tests at 1% and one *real* error that shows itself in 10% of the runs:

| It's reported as red after … | Red for no reason | The real error is noticed |
|---|---:|---:|
| 1 failure | 18.2% | 10% |
| 2 failures in a row | 0.2% | **1%** |
| 3 failures in a row | 0.002% | **0.1%** |

The build is wonderfully green. And an error that occurs in every tenth run is noticed in every thousandth. Errors that depend on time and order, exactly the ones that this module is about, always look like flaky tests.

So repeating isn't forbidden, but it has rules:

- **Every failure is counted**, even if the repetition was green. "Passed at the second attempt" is a result of its own, with a list and a trend.
- **It's stored with everything that's needed**: seed, `-shuffle` seed, log, duration. Since Go 1.26, `t.ArtifactDir()` with `-artifacts` gives the test a directory for this.
- **Red the first time in a changed package isn't repeated**, but looked at.

## Quarantine without a graveyard

If a test is flaky, there's pressure to switch it off. But a deleted test doesn't notice anything any more, and one with `t.Skip("flaky")` won't be looked at again. A quarantine that works has five rules:

1. **It goes on running.** Its result is recorded, but doesn't block anything.
2. **It has an owner and a date**, two weeks at most.
3. **After this date, a decision is due**: repair, replace by a smaller one, or delete *with a sentence about which risk is now uncovered*.
4. **There's an upper limit.** If there are more than ten in quarantine, new features stop. The same idea as with the [error budget](../17-reliability/02-error-budgets.md).
5. **Who writes "flaky" writes down the suspicion.** "Fails only with two builds at once: port?" is worth more than any label.

## Repaired?

"I ran it ten times, it's fixed." If it had failed in 1% of the runs, it would have passed ten times in a row even without a repair, in 90% of all cases.

How often must it pass in a row until you can be 95% sure?

| It had failed in | Runs without a failure |
|---:|---:|
| 50% | 5 |
| 10% | 29 |
| 1% | **299** |
| 0.1% | 2,995 |

A rule of thumb: **three divided by the old rate.** Better still, find the lever that makes it fail *often*, and then a few runs are enough. That's why reproducing comes before repairing.

### Searching for the guilty commit

`git bisect` halves the range with each step. 1,000 commits need 10 steps. But the method believes every answer. With a flaky test, a bad commit looks good now and then, and from then on, the search is in the wrong half.

| The test fails in … of the runs with the error | Right with one run per step | Runs per step for 95% |
|---:|---:|---:|
| 100% | 100% | 1 |
| 50% | **5.6%** | 7 |
| 10% | 0.3% | 44 |
| 2% | 0.1% | 227 |

With a test that fails every second time, you find a wrong commit in 94 of 100 cases, and somebody gets the blame for nothing. So let the script repeat before it answers:

```bash
git bisect run bash -c 'go test -run "^TestX$" -count=7 ./pkg'
```

`-count=7` fails if *one* of the seven fails. That's exactly what's needed here.

## Tests over several services

End-to-end tests are the flakiest of all, because each part contributes its share. If 12 services are available 99.5% of the time each, then a test over all of them is red for no reason in 6% of the runs. (0.995¹² = 0.94)

What helps:

- **An environment for each run**, instead of a shared one. In a shared "staging", you test the current state of 12 teams. Start only the services that the test needs, in fixed versions, with fakes at the edge ([Chapter 4](./04-contracts.md) keeps these honest).
- **Data of its own.** Each test creates its customer with a unique name. Never "the test customer", never "delete all orders".
- **Wait for conditions.** Not `sleep(5)`, but "until the order has been shipped, at most 30 s". A generous upper limit costs nothing as long as everything works.
- **The test can explain itself.** It prints the trace ID ([Module 15](../15-observability/index.md)). Then a red run contains the way through all services, and "refused: 500" becomes a cause.
- **Few.** One per important path of a user. Everything else belongs further down ([Chapter 1](./01-what-does-a-test-buy.md)).

If the environment is broken, then the result isn't "red" but **"not tested"**. Check the environment first, and report the two separately. Otherwise, a full disk looks like an error in the checkout.

## What breaks this design?

- **The rate grows unnoticed.** Each of the 1,000 tests is "nearly always green". Measure the share of builds that were red and then green with the same code. That's the only number that you need.
- **The levers become a ritual.** `-count=50` for everything takes hours and still doesn't find the time zone. Choose the lever by the suspicion.
- **It was the computer.** Too little memory, a full disk, a neighbor on the same machine. Compare failures by *machine* before you look for them in the code.
- **Repaired by a longer `sleep`.** It fails more rarely and takes longer. From now on, nobody finds it any more.
- **The test was right.** You've made it green, and it was the program. For each repair, answer the question: could this happen in production?

## Experiment

```bash
cd projects/labs
go run ./18-testing/flakelab     # 15 seconds
```

1. Look at `flaky_test.go`, and repair all eight tests. For which one do you have to change the *program*?
2. Add a ninth flaky test with a cause of your own (a file in `/tmp`? a goroutine from the previous test?). Predict its row.
3. Run the tests of one of your projects with all seven levers. Write down which ones turned red.

## Exercises

1. **Diagnosis.** For each one: which lever do you try first? (a) Fails only in CI, only on Mondays. (b) Fails only if the whole package runs. (c) Fails only on the new, faster machines. (d) Fails since somebody added `t.Parallel()`.
2. **Calculation.** 3,000 tests, target: at most 2% of the builds red for no reason. Which failure rate per test is allowed on average? With the 1.5% of Google's test runs, how many failures would there be in each build?
3. **Practice.** Write a script that runs the tests of the last merge 50 times every night and sorts the failures by test, machine and seed. Which three columns do you need in order to see a pattern?
4. **Judgement.** "We only repeat end-to-end tests, never unit tests." What's in favor of this rule, and what against it?

## Common misconceptions

- **"Flaky tests are a problem of the tests."** In a quarter of the cases in the study, the program was changed, and nearly always because of a real error.
- **"It has passed 100 times, so it's repaired."** At a rate of 1%, that happens by luck in 37% of the cases.
- **"Repeating costs nothing."** It costs the errors that only show themselves sometimes.
- **"Parallel tests are flaky."** They *show* that something is shared. It was shared before as well.

## Interview perspective

"Your CI is red all the time because of flaky tests. What do you do?" Weak answers: "repeat" or "delete". Strong answers have an order: first measure the rate, then bring out the causes with the right levers, then a quarantine with a deadline. If you calculate how repeating hides real errors (from 10% to 0.1%), you've made the most important point in one sentence.

## Solution to the prediction

(1) It drops from 10% to **0.1%**, by a factor of 100. (2) **299** times. (3) **5.6%**. One run per step is right only if the test is right each time. With 7 runs per step, it's 95%.

## Summary

A flaky test depends on something that nobody has written down. Each cause has a condition that brings it out: alone, in another order, often, with `-race`, twice at once, in another time zone. Repeating makes the build green and hides real errors that show themselves only sometimes. Count every failure, put tests into quarantine only with an owner and a date, and prove a repair with three divided by the old rate. And always ask whether the test was right.

## Further reading

- [An Empirical Analysis of Flaky Tests](https://mir.cs.illinois.edu/marinov/publications/LuoETAL14FlakyTestsAnalysis.pdf) — Luo, Hariri, Eloussi, Marinov, FSE 2014 (type: paper). The causes, with examples, and what the repairs looked like.
- [Flaky Tests at Google and How We Mitigate Them](https://testing.googleblog.com/2016/05/flaky-tests-at-google-and-how-we.html) — John Micco, 2016 (type: article). The numbers above, and an honest discussion of repeating.
- [`go help testflag`](https://pkg.go.dev/cmd/go#hdr-Testing_flags) (type: documentation). `-shuffle`, `-count`, `-cpu`, `-artifacts` in the original.
