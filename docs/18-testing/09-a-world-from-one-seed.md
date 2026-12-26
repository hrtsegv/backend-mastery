---
title: "The customer was told that they hadn't paid, and then the money was taken"
sidebar_label: A world from one seed
description: "Put the whole system into one thread with a simulated clock, network and random numbers from one seed, and two years pass in 18 seconds, exactly repeatable. Seven planted errors, five kinds of weather, why less trouble sometimes finds more, how one loop over a map ruins everything, and what a simulator can't show."
---

# The customer was told that they hadn't paid, and then the money was taken

*This story is constructed. The course of events comes from the simulator below.*

A worker wants to charge an order and gets no answer. It tries again, and a third time. Still no answer. So it does what a careful developer would do: it doesn't guess. It *asks* the provider: "Has order 1 been paid?" The provider says no. The worker marks the order as failed, and the customer gets a message.

```text
 173.28  worker 3 asks for the payment of order 1, attempt 1
 178.28  worker 3 asks for the payment of order 1, attempt 2
 183.28  worker 3 asks for the payment of order 1, attempt 3
 188.41  worker 3 learns that order 1 isn't paid
 188.53  order 1 is failed
 190.57  the provider charges order 1
```

One of the three requests was still on its way. It arrived two seconds after the answer "not paid".

Everybody can understand this story. Hardly anybody would have written it down as a test. In a simulation with faults like in real life, it happened in **1 of 5,000** runs with 20 orders each.

:::tip[Predict first]
A shop with customers, three workers, a database and a payment provider is simulated: messages get lost or are slow, workers crash and stand still, the provider fails. Seven errors have been planted. (1) How many days does this world live through in 20 seconds of computing time on 16 threads? (2) You make all faults ten times as frequent. Are all errors found more often then? (3) A single loop over a Go map gets into the simulation. In how many of 1,000 seeds does a repetition give a different result?
:::

## A world in one thread

The idea is older than its name. Take everything that makes a distributed system unrepeatable: network, clock, disk, scheduler, chance. Replace each of them by a simulation, and let all chance come from *one* number, the seed.

The core is a list of events, sorted by time. You've used it since [Module 10](../10-scalability/index.md); it's in `labs/internal/sim`:

```go
func (s *Sim) Run(end float64) {
	for len(s.heap) > 0 && s.heap[0].at <= end {
		e := s.pop()
		s.now = e.at // the clock jumps
		e.f()        // may add new events
	}
}
```

There's no waiting. If nothing happens for ten minutes, the clock jumps by ten minutes. Everything else is built on top of that:

```go
// a call over a network that loses and delays
func (w *world) call(ask func() string, done func(string, bool)) {
	if w.Rand.Float64() >= w.f.loss {
		w.After(w.delay(), func() { // the request arrives
			a := ask()
			if w.Rand.Float64() >= w.f.loss {
				w.After(w.delay(), func() { done(a, true) })
			}
		})
	}
	w.After(timeout, func() { done("", false) }) // whichever is first
}
```

"The request arrives after the caller has given up" isn't a special case here. It simply happens if `delay()` is large.

What do you get for it?

- **Speed.** `simlab` lives through 200,000 runs in 17.5 seconds. That's **735 days**.
- **Repeatability.** The seed 4711 always gives the same story. You can add log lines and run it again. In a distributed system, that's otherwise a dream.
- **Control.** You decide when a worker crashes, and not whether it crashes.

FoundationDB was developed like this from the beginning, and its [documentation](https://apple.github.io/foundationdb/testing.html) tells about tens of thousands of simulations each night. TigerBeetle runs its [simulator](https://docs.tigerbeetle.com/concepts/safety/) day and night on 1,024 cores.

## What's checked?

A simulation without a rule is a film. You need sentences that must be true ([Chapter 5](./05-properties-and-models.md)), of two kinds:

- **At every moment:** nobody pays twice. As soon as it's broken, the run ends.
- **When it's calm again:** each order is either paid once and shipped once, or neither paid nor shipped. And it isn't "in progress" for ever.

The second kind needs a phase without faults at the end. While messages are being lost, you can't demand that anything gets finished. So every run has a time of trouble (400 s here) and a time of calm. Whoever leaves out the second phase only finds wrong results, and never finds what got *stuck*.

## The weather

Seven errors, five kinds of faults, 5,000 runs each. In how many runs is the error seen?

| Planted error | No faults | Only crashes | As in real life | Strong | Swarm |
|---|---:|---:|---:|---:|---:|
| New key for each attempt | 0 | 151 | 647 | 4,413 | 2,919 |
| Timeout counts as "not paid" | 0 | 0 | 3 | 1,985 | 1,242 |
| Cancel while charging | **407** | 446 | 569 | 1,850 | 1,276 |
| Crash after paying, nobody goes on | 0 | 267 | 1,131 | 4,931 | 3,284 |
| Ask, then "failed" (the story) | 0 | 0 | **1** | 174 | 82 |
| Provider forgets keys after 2 min | 0 | 0 | 1 | 2,550 | 1,550 |
| Connection never given back | 0 | 0 | 113 | **121** | **1,737** |
| none | 0 | 0 | 0 | 0 | 0 |

**Without faults**, there's one error out of seven. That's your ordinary integration test.

**As in real life** (1% of the messages are lost, a crash now and then) finds all seven, but two of them once in 5,000 runs. Whoever simulates reality has to wait as long as in reality. So make everything that's rare frequent.

**Strong** faults find nearly everything often. And then comes the last row.

### Faults hide faults

In the last error, a call without an answer never gives its connection back. After eight of them, the worker has none left and does nothing any more. "Strong" finds this in 121 runs, hardly more often than mild weather.

The reason: with strong faults, a worker crashes about every 20 seconds. And a crash *repairs* the leak. The new process has eight fresh connections. The strongest fault covers up the traces of the others.

**Swarm** is the answer to that. For each run, a coin is tossed for each kind of fault: is it there at all? And how strong? One run has losses but no crashes, another has only pauses. This finds the leak 14 times as often. It finds the others somewhat less often than "strong", but it has no blind spot. In the [paper](https://users.cs.utah.edu/~regehr/papers/swarm12.pdf) that introduced the idea, the same trick found 42% more different crashes in C compilers, in the same time.

**[Common practice]** Never test with only *one* setting. Choose at random *which* faults occur, and not only when.

FoundationDB's developers held a small competition for the most effective kind of fault. The winner is called *swizzle-clogging*: cut off the network connections of some nodes one after the other, and restore them in a *different* order. The return is just as important as the failure.

## One loop over a map

A simulator is worth as much as its repeatability. If seed 4711 tells another story today than yesterday, then you've found an error and lost it again.

So the lab runs every seed twice and compares a checksum of the whole course of events:

| | Seeds with two different courses |
|---|---:|
| As written | 0 of 1,000 |
| With *one* `for … range` over a Go map | **805 of 1,000** |

A single hidden input ([Chapter 2](./02-hidden-inputs.md)), and four fifths of all seeds are worthless. The most frequent sources in Go: the order of maps, `select` with several ready channels **[Guaranteed]** (chosen at random), `time.Now`, goroutines, addresses as keys, a global `rand`.

**Make this check a test of its own**, and run it in CI. It takes a second, and it's the only thing that notices when somebody adds a map loop.

### Is a `synctest` bubble enough?

In a bubble, the clock is simulated. So is a run repeatable? We ran three goroutines with a common random generator and a fixed seed, 1,000 times each:

| | Different courses |
|---|---:|
| All timers fire at the same moment | **938** of 1,000 |
| Each goroutine has its own offset of 1 µs | 1 |

If two goroutines wake up at the same time, then Go's scheduler decides who goes first, and it's not simulated. As long as only one is awake at any time, everything's repeatable. **[Implementation detail]** (measured with Go 1.26.6). So `synctest` tests your *assumptions about time*. It isn't a deterministic simulator. You can get close to one if you make sure that no two events happen at exactly the same time.

## How does your code get in there?

The simulator of this chapter doesn't run *real* code. It runs a model of the workers, written for the simulator. It finds errors in the **design**. That's worth a lot, and it's not everything. To run the real code, there are four ways:

| | What it takes | Example |
|---|---|---|
| The core is a state machine without I/O | designed like this from the start | your [Raft](../13-consensus-and-coordination/13-project-raft.md#the-interface), etcd's library |
| Everything asynchronous goes through your own runtime | your own runtime | FoundationDB, TigerBeetle |
| `synctest` plus fake network and disk | fakes, no simultaneous events | most Go services |
| The whole computer or the Go runtime is made deterministic | a tool from others | [`gosim`](https://github.com/jellevandenhooff/gosim) (experimental), [Antithesis](https://antithesis.com/) (commercial) |

For a new component, choose the first one. It costs little if you do it from the beginning: `Step(message)`, `Tick()`, `Output()`. Building it in later is a rewrite.

And help the simulator: **rare paths need a switch.** If your store merges files only after 64 MB, the simulator will never see a merge. FoundationDB goes further and builds deliberate disturbances into the program itself, which are only active in simulation: a buffer that's suddenly small, an unnecessary error, an additional delay. They call it *buggification*.

## What a simulator can't show

- **Whatever isn't in the model.** Our network loses and delays. It never delivers a message *twice*. An error that needs this stays hidden, and nobody warns you. So list what your world can do, and compare it with [Module 11](../11-distributed-foundations/index.md).
- **Speed.** Time is simulated, so nothing takes long. The FoundationDB paper names this as the first limit.
- **Other people's code.** The real PostgreSQL, the real kernel, the real TLS library behave as they do, and not as your fake does.
- **The configuration.** Wrong time limit, wrong address, missing permission.

If something gets through in production nevertheless, FoundationDB's developers have a remarkable habit: they *first* extend the simulator until it shows the error, and only then do they repair it.

## What breaks this design?

- **Every change in the code changes all stories.** One more random number at the beginning, and seed 4711 tells something else. A seed is a bookmark for *this* version, not an archive. If you want to keep a story, keep the list of events ([Chapter 10](./10-judging-histories.md#shortening-needs-a-plan)).
- **The simulated world is too kind.** After three months without finds, plant an error. If it isn't found, the simulator is the problem. And count whether rare states are reached at all: FoundationDB's code contains markers such as `TEST(buffer.is_full())`, and a report says in how many runs each one was true.
- **Rules that are too weak.** "No panic" is found quickly and says little. Most of the work goes into the rules, and not into the faults.
- **Two implementations.** If the model of the workers is separate from the real ones, they drift apart. Then you have a correct model and a broken program.

## Experiment

```bash
cd projects/labs
go run ./18-testing/simlab                      # 20 seconds
go run ./18-testing/simlab -bug askThenFail     # the story
go run ./18-testing/simlab -bug cancelLate      # and another one
go test -v ./18-testing/simlab                  # the bubble
```

1. Let the network deliver 1% of the messages twice. Predict which of the seven errors become more frequent, and whether the *correct* version still survives.
2. How would you repair the story from the beginning? Write down two ways, build one of them, and prove it with 100,000 seeds.
3. In "swarm", each fault is switched on with 50%. What do you expect at 20% and at 80%?

## Exercises

1. **Practice.** Read the shortest story of `lostShip` (`-bug lostShip`). In which of your projects could the same thing happen?
2. **Design.** Your job queue (P2.7) should run in a simulator. Which three interfaces do you need? What must always be true, and what only when it's calm?
3. **Debugging.** The simulator finds an error with seed 812. You add a log line, run it again, and it passes. Name three possible reasons, and how you'd find out which one it is.
4. **Calculation.** An error shows itself in 1 of 5,000 runs, and a run takes 1.4 ms of computing time per thread. How long do 16 threads need until it has been seen with 99%?

## Common misconceptions

- **"That's only for databases."** An order that goes through three services is a distributed protocol. Most of the errors in the table come from everyday business code.
- **"The simulator should be as realistic as possible."** It should be as *nasty* as possible. A realistic one needs as much time as reality.
- **"More faults find more."** Not the leak. Too much of one fault covers up another one.
- **"I have the seed, so I have the error."** Only as long as nobody changes the program.

## Interview perspective

"How would you test a distributed system?" If you describe the simulated world here (one thread, a virtual clock, all chance from a seed, rules, trouble and calm), you give one of the best answers there is. Explain why less trouble sometimes finds more. And say by yourself what it can't find, before somebody asks.

## Solution to the prediction

(1) **735 days** in 17.5 seconds. (2) No. Six errors are found much more often. The leak isn't: 121 instead of 113, because a crash gives the worker new connections. With randomly chosen kinds of faults, it's 1,737. (3) In **805** of 1,000.

## Summary

A deterministic simulation puts network, time, crashes and chance into one thread and one seed. Years pass in seconds, and each error can be repeated. What makes it good is the weather: not realistic but nasty, and with a random choice of *which* faults are there. The rules make it useful, and need a phase of calm for whatever must get finished. One hidden input destroys its repeatability, so test that as well. And whatever the model doesn't know, it can't show.

## Further reading

- [FoundationDB: A Distributed Unbundled Transactional Key Value Store](https://www.foundationdb.org/files/fdb-paper.pdf) — Zhou et al., SIGMOD 2021 (type: paper). Section 4 has two pages about the simulator, buggification and its limits.
- [Swarm Testing](https://users.cs.utah.edu/~regehr/papers/swarm12.pdf) — Groce et al., ISSTA 2012 (type: paper). Why it helps to leave things out.
- [Simulation and Testing](https://apple.github.io/foundationdb/testing.html) — FoundationDB (type: documentation). One page, with swizzle-clogging.
