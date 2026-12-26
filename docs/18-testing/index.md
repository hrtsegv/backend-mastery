---
title: "18 · Testing & Verification"
description: Testing for confidence — strategy by risk, testability, real dependencies, contracts, properties and models, fuzzing, controlled interleavings, crash testing, deterministic simulation, history checking, load and soak tests, and flaky tests.
---

# 18 · Testing & Verification

<span class="status status--draft">draft</span> · Stage 5 · Size L · Prerequisites: [13](../13-consensus-and-coordination/index.md), [17](../17-reliability/index.md); recommended: [05](../05-go-concurrency/index.md), [06](../06-go-production/index.md), [12](../12-replication-and-consistency/index.md)

## Why this module exists

A shop has 46 green checks, and the first customer pays 22 cents instead of €22.90. A store has 200 tests, and a deleted customer comes back. A test for a double payment is green in 200 of 200 runs, although the error is in the code. A race shows itself 14 times in a million runs. And a build is red so often for no reason that nobody looks any more when it's red for a good one.

In all these cases, more tests of the same kind don't help. Examples only check what somebody has thought of. The errors that remain are in orders, crashes, faults and combinations that nobody has thought of.

This module treats testing as *buying confidence*: what can go wrong, where does it live, and which test finds it at the lowest price? Then it teaches the tools that search by themselves: generators with models, fuzzers, a scheduler of your own, a disk that forgets, a world in one thread, and a judge for histories. Everything is measured with planted errors, so you see what each tool finds, and what it never can.

## You should be able to

- Choose tests by risk: name what must never happen, where this error lives, and the smallest test that passes through that place. Judge the pyramid by its assumptions.
- Find hidden inputs, pass them in, and separate deciding from doing so that all courses of events can be tested.
- Test against a real database for tens of milliseconds per test, say what a rollback hides, and keep a fake honest with a common suite.
- Check the agreement between services by schema and by contract, and name what each of the two can't see.
- Write a model test for a component with state, choose keys and lengths so that it finds something, and shorten what it finds.
- Build fuzz targets that get past checksums and see more than crashes, and maintain a corpus in CI.
- Force the order of steps, at random, with priorities or systematically, and make a race in the database visible in every run.
- Let the power fail at every write, twice, let syncs fail, and define what a store may contain afterwards.
- Build a deterministic simulation, choose its weather, prove that it's repeatable, and list what it can't show.
- Choose faults and load for a history check, make checking fast, and turn 68 events into 3.
- Turn soak and load tests into tests with a yes or no answer, and calculate when a leak will hurt.
- Bring out the cause of a flaky test with the right lever, calculate what repeating costs, and run a quarantine.

## Chapters

1. [46 checks were green, and the first customer paid 22 cents](./01-what-does-a-test-buy.md) — 24 errors against five suites, the pyramid's assumptions, from the risk to the test.
2. [The test fails every evening, but only for the colleague in Lima](./02-hidden-inputs.md) — clock, zone, map and chance as parameters; deciding and doing; `synctest`.
3. [Every test rolled back, and the constraint never fired](./03-the-fake-that-lies.md) — what isolation costs, what a rollback hides, one suite for fake and original.
4. [Both teams had green tests, and the bill said 23 cents](./04-contracts.md) — 13 changes to an API, schema comparison against contracts.
5. [Two hundred tests, and a deleted customer came back](./05-properties-and-models.md) — a map as a model, few keys, long sequences, shortening.
6. [Two million attempts, and all of them failed at the checksum](./06-fuzzing.md) — targets that get somewhere, corpus, CI, and a race in Go's own fuzzer.
7. [One million runs, and the error showed itself 14 times](./07-every-interleaving.md) — a scheduler of your own, few switches, races in the database.
8. [We pulled the plug once, and everything was fine](./08-crash-at-every-write.md) — a disk that forgets, every crash point, two crashes, failed syncs.
9. [The customer was told that they hadn't paid, and then the money was taken](./09-a-world-from-one-seed.md) — deterministic simulation, swarm, repeatability, limits.
10. [The leader was killed a hundred times, and every test was green](./10-judging-histories.md) — which faults, which load, fast checks, plans as data.
11. [Green for ten minutes, dead after forty](./11-soak-and-load.md) — leaks by request, error and time; a month in 50 milliseconds.
12. [The build is red in one of five runs, and nobody looks any more](./12-flaky-tests.md) — levers for each cause, the price of repeating, quarantine, bisecting.
13. [Project P3.6: Deterministic simulation harness](./13-project-simulation-harness.md)
14. [Checkpoint](./14-checkpoint.md) — eight statements, a flaky test, a story from a simulator, a history, a test strategy, a decision about a slow pipeline, and a rubric.

Good places for a break are after Chapter 4 and after Chapter 8. Chapters 1 to 4 are about ordinary tests, 5 to 8 about searching instead of thinking up, 9 and 10 about whole systems, and 11 and 12 about time and everyday work.

## Experiments

`suitelab` and `dblab` need Docker. Commands and running times are in `projects/labs/18-testing/README.md`.

| Experiment | What it shows |
|---|---|
| `suitelab` | 24 errors in a small shop, and which of five test suites finds each one (Docker) |
| `hiddenlab` | Six hidden inputs, and all 1,821 courses of a retry |
| `dblab` | The price of isolation, what a rollback hides, nine questions to a fake (Docker) |
| `contractlab` | 13 changes to an API, three checks, two real consumers |
| `proplab` | Five errors in a store, by number of keys and length of the sequence; shortening |
| `fuzzlab` | Four fuzz targets for a parser with four errors |
| `interlab` | Six races with a scheduler of its own: random, priorities, all orders |
| `powerlab` | A power failure at every write, six errors, seven ways of testing |
| `simlab` | An order system in one thread: 735 days, seven errors, five kinds of weather |
| `historylab` | A replicated register, five kinds of trouble, two checkers, shortening |
| `soaklab` | Five leaks, with and without errors in the load; 30 days in a bubble |
| `flakelab` | Eight flaky tests under eight conditions, and the statistics of repeating |
| `mysterylab` | The flaky test and the histories of the checkpoint. **Gives the solution away** |

You may copy `internal/disk`, `internal/sched` and `labs/internal/sim` into your own projects. For P3.6, write your own first.

The measured numbers come from Go 1.26.6 and PostgreSQL 18.7 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U with 8 cores and 14 GB of memory, on mains power. Simulations with a fixed seed give the same results on every computer. Everything that depends on real time varies a little from run to run.

## Projects

- [**P3.6 — Deterministic simulation harness**](./13-project-simulation-harness.md): network, disk and clock from one seed. Your Raft (P3.2), your WAL (P2.2) and your `minikv` (P2.3) run in it, together. It has to find ten planted errors before you trust it. Expect it to find real ones in your projects; repairing them is part of the deliverable.
- The histories of your replicated store (P3.1) are checked in the same harness.

## Source expedition

[`internal/fuzz`](https://go.dev/src/internal/fuzz/fuzz.go) in Go's standard library. The question: **how can a fuzzing run end with `FAIL` although nothing was found?** [Chapter 6](./06-fuzzing.md#the-fuzzer-can-be-wrong-as-well) guides you to the place, two lines in `CoordinateFuzzing` and a loop in `context.go`.

For more, read [Porcupine's checker](https://github.com/anishathalye/porcupine/blob/master/checker.go): how does it remember what it has already tried, and why is it still slow with 20 clients?

## Interview perspective

"How would you test this?" for a distributed component is a question for experienced people. Strong answers begin with what must never happen, name the faults that they'd inject, and describe how a find can be repeated. Weak answers list unit tests and "a staging environment".

## Checkpoint

The [checkpoint](./14-checkpoint.md) begins with a test that's red in the `-race` job and nowhere else, although the race detector reports nothing. You get the code, the test and the history of its runs. After that, you read a story from a simulator, judge a history by hand, design the tests for a described system, and decide what to do with a pipeline that takes 40 minutes.
