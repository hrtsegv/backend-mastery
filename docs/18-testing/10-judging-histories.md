---
title: "The leader was killed a hundred times, and every test was green"
sidebar_label: Judging histories
description: "Which faults find which errors in a replicated register, why a check at the end sees nearly nothing, how unique values make checking a thousand times faster, and why shortening a counterexample from 68 events to 3 needs a plan that's data."
---

# The leader was killed a hundred times, and every test was green

*This story is constructed. The numbers are measured below.*

A team tests its replicated store the hard way. A script kills nodes, a hundred times. At the end of each run, it compares: does the store contain the last value that was confirmed? A hundred times yes.

Then a customer complains: they changed their address, saw the new one, reloaded the page, and saw the *old* one. A minute later, everything was right.

The check at the end couldn't see it. At the end, everything was always right. What was wrong happened *on the way*.

:::tip[Predict first]
A register on three nodes has one of five errors, for example "a read believes the first answer" or "a node that restarts has forgotten its data". There are five kinds of trouble: none, one node cut off, one slow, one restarting, all of them. (1) Which errors are visible without any fault? (2) Which one is found *less* often if you add more kinds of faults? (3) A history that proves an error has 68 events. How many of them are needed?
:::

## What's a history?

[Module 12](../12-replication-and-consistency/05-linearizability.md) introduced the tool. Every client writes down when it asked, when the answer came, and what it was. This list is the **history**. A checker such as Porcupine then answers: could *one single copy* have given these answers? If not, the store isn't linearizable. And a write without an answer stays open, because nobody knows whether it will still happen.

This chapter is about the craft around it: which faults, which load, how to check a lot of it, and how to turn a red result into something that a person understands.

## Which faults?

The program that disturbs is called the *nemesis*, after Jepsen, a [collection of such tests](https://jepsen.io/analyses) for well-known databases. `historylab` runs a register on three nodes that needs no leader: a write asks a majority for the highest version and stores the next one on a majority. A read asks a majority, *writes the newest value back*, and then answers. Five errors can be switched on. 5,000 histories each, how many of them are impossible?

| Trouble | One node is enough | First answer counts | No writing back | Own clock | Forgets |
|---|---:|---:|---:|---:|---:|
| None | 200 | 1,999 | **17** | 3,309 | **0** |
| A node is cut off | 275 | 4,308 | 231 | 2,677 | **0** |
| A node is slow | 241 | 2,956 | 73 | 2,790 | **0** |
| A node restarts | 335 | 4,358 | 321 | 2,710 | **1,057** |
| All of them | 280 | 4,032 | 175 | 2,728 | 223 |

With no error planted, it's 0 everywhere.

- **Four of five errors show themselves without any fault.** That's surprising, and it's a good reason to check histories even in an ordinary test. The network's normal fluctuations are enough.
- **"No writing back" needs the right moment.** One reader sees the new value on one node, and the next reader asks the two others. A node that's cut off or restarts makes this 14 to 19 times as frequent.
- **"Forgets" is only found by a restart.** As in [Chapter 8](./08-crash-at-every-write.md), no amount of other trouble replaces the right one. And if *all* faults are mixed, it's found five times less often, because the total number of faults stays the same. That's the swarm effect from the [last chapter](./09-a-world-from-one-seed.md#faults-hide-faults).

What happens in real systems? A [study of 136 failures](https://www.usenix.org/system/files/osdi18-alquraan.pdf) caused by network partitions in 25 systems says:

- 88% can be triggered by isolating **a single node**.
- 62% were deterministic, so not a matter of luck.
- 64% needed no client access at all, or only to one side.
- 90% were **silent**: nobody got an error or a warning.

You don't need clever scenarios. Isolate one node, best the one with a special role, keep reading and writing on *both* sides, and look at the answers. And connect it again. Many errors only happen when the old leader comes back.

### What to do with real processes

The simulator is the best place for this. Against real processes, you do the same more slowly and with less control:

| Trouble | How |
|---|---|
| Crash | `kill -9` |
| Standing still | `kill -STOP`, later `-CONT` |
| Cut off, slow | the proxy from [Module 17](../17-reliability/10-chaos-experiments.md), `tc netem` |
| Clock jumps | `libfaketime`, or a clock that's passed in |
| Slow disk | an `fsync` that waits, behind an interface |

Use *one* clock for all the clients, the monotonic one of one computer. If the timestamps come from two computers, the history may be impossible just because of that.

## The load decides as much as the faults

A checker only sees what the clients do. If each client uses a key of its own, then every store is correct.

- **Few keys**, on which clients fight. Most old reads don't count, because a write was running at the same moment and both values were allowed.
- **Different values in every write.** If two clients write `5`, then a read of `5` doesn't tell you which one it saw.
- **Short histories, but many.** For each key a few hundred operations, then a new key.

Different values bring a second benefit, and it's a large one.

### Checking faster

In general, the question "is this history possible?" is hard: the checker has to try orders. In [Module 12](../12-replication-and-consistency/05-linearizability.md#no-answer-is-also-an-observation), 20 clients on one key were too many. But if every write has its own value, nobody needs to try anything.

The idea is from [Gibbons and Korach, 1997](https://epubs.siam.org/doi/10.1137/S0097539794279614). All operations with the same value belong together: the write and the reads that saw it. If the first of them ends *before* the last one begins, then the register must have had this value for the whole time in between. Two such times mustn't overlap. That's the main part, plus a rule for values that were there only for a moment: 60 lines of code, and essentially one sort.

| 1,000 operations on one key | Porcupine | Fast check |
|---|---:|---:|
| 2 clients | 0.7 ms | 0.06 ms |
| 5 clients | 1.1 ms | 0.06 ms |
| 10 clients | 21 ms | 0.06 ms |
| 15 clients | 615 ms | 0.06 ms |
| 20 clients | > 1 s | 0.07 ms |
| 50 clients | > 1 s | 0.07 ms |

Both gave the same answer for 20,000 histories, 3,029 of them impossible. You should always do this comparison if you write a checker of your own. A checker with an error is worse than none, because it reassures you.

The general lesson is bigger than registers: **choose the operations of your test so that the answer is easy to check.** [Elle](https://www.vldb.org/pvldb/vol14/p268-alvaro.pdf), the checker for transactions in Jepsen, lets clients append unique numbers to lists. A single read then shows the whole history of the list, in order. The question of isolation levels becomes a search for a cycle in a graph, in linear time. In the general case, it's NP-complete.

What fits your system?

| System | Operation that tells a lot |
|---|---|
| KV store | write unique values |
| Transactions | append to lists |
| Queue | numbered messages per producer |
| Lock | each holder writes its fencing token |
| Accounts | transfers, the sum stays the same |

## Shortening needs a plan

A red run has 68 events: 60 operations and 8 faults. Somewhere in there is the reason. We want to leave out everything that isn't needed, as in [Chapter 5](./05-properties-and-models.md#shortening).

Here it's more difficult. The simulated network takes its delays from a row of random numbers. If you leave out one write, then every message after it gets a *different* number, and a completely different story begins. The error is gone, although the write had nothing to do with it.

The remedy: every message has random numbers of its *own*, derived from the seed and from the number of the event that it belongs to:

```go
// instead of w.Rand.Float64() for everybody
func (c *cluster) delay(event, message int) float64 {
	own := uint64(event)<<16 | uint64(message)
	r := rand.New(rand.NewPCG(c.seed, own))
	return 1 + r.ExpFloat64()*5
}
```

Now event 12 behaves in the same way, whether event 7 exists or not. What's left after shortening (median of 40 runs)?

| Error | One common row | Own numbers |
|---|---:|---:|
| One node is enough | 23 | **3** |
| First answer counts | 8 | **3** |
| No writing back | 26 | **5** |
| Own clock | 3 | **3** |
| Forgets | 7 | **4** |

It takes 24 to 41 repetitions, together a few milliseconds. And 3 events can be understood by a human:

```text
no writing back
  write 22   [----------------------------------------------]
  read → 22                [--]
  read → 0                                       [-----]
```

The write is still running. A reader sees 22. A later reader sees the old value. The address from the beginning of the chapter.

**So: make the plan data.** A list of operations and faults with fixed times, and nothing decided along the way. Such a plan can be shortened, stored and repeated later as a regression test, even if somebody has changed the simulator in between. A seed can't do that.

## What you check besides that

Linearizability isn't always what you've promised, and not every promise is about reads:

- **Nothing confirmed gets lost.** The most important one, and the simplest: note each confirmed write, compare at the end. It's a *part* of the check, not a replacement for it.
- **Weaker promises.** "A client sees its own writes" ([Module 12](../12-replication-and-consistency/03-lag-and-session-guarantees.md)) can be checked in the history of a single client.
- **When it's calm again, everything works.** After the last fault, writes have to succeed again within n seconds.
- **Rules inside.** "At most one leader per term" is found much earlier than its consequences. Your [Raft simulator](../13-consensus-and-coordination/13-project-raft.md#guarantees) checks the rule each time.

## What breaks this design?

- **The history has mistakes.** The client notes the end before the answer arrived, or repeats a request without writing it down (a library with automatic retries!). Then you're judging something that never happened.
- **A timeout is written down as an error.** One wrong line and you get false alarms. An unknown result stays open.
- **The trouble never does any harm.** The node that was cut off wasn't the leader, and the proxy wasn't in the path. Prove that each fault had an effect: requests that failed, a new leader.
- **Green doesn't mean correct.** 17 of 5,000 histories showed the error "no writing back" without faults. If you look at 100, you'll probably see none of them.

## Experiment

```bash
cd projects/labs
go run ./18-testing/historylab     # 28 seconds
```

1. Predict what happens to the column "Forgets" if *two* nodes restart, one after the other. And if both restart at the same time?
2. Reduce the number of different values, so that two writes may have the same one. How does the fast check behave? (It has to refuse, and not guess.)
3. Write the check of the team from the beginning: "the last confirmed value is there at the end". How many of the five errors does it find?

## Exercises

1. **By hand.** A: `write 1` [0–4]. B: `read → 1` [1–2]. C: `read → 0` [3–5]. D: `read → 1` [6–7]. Is this possible? Which group of operations proves it?
2. **Practice.** Take P3.1 and one of its modes. Isolate the leader for 5 seconds, with writes and reads on both sides, and check the history with Porcupine. Before that, write down what you expect for each mode.
3. **Design.** A queue promises "at least once, in order for each key". What do producers and consumers write down? Which three sentences do you check?
4. **Judgement.** "We've replaced the check by a comparison of all replicas at the end. If they're the same, everything's fine." Construct a history in which all replicas are the same and a client was deceived.

## Common misconceptions

- **"If the end result is right, everything was right."** The end is one moment. Clients read in between.
- **"You need complicated scenarios."** For most of the failures in the study, isolating one node was enough.
- **"A longer test is a better test."** Many short ones with a lot of conflicts are better and can be checked faster.
- **"The checker says *impossible*, so the store is broken."** Or the recording. Check the shortest history by hand before you blame anybody.

## Interview perspective

"How do you verify that your replicated store is consistent?" Say *what* you record, *what* you ask the checker, and how an open answer is treated. Then the two points that show experience: the load has to create conflicts, and the choice of the operations decides whether checking is easy. If you can draw the history with three lines from this chapter on the board and explain why it's impossible, that's worth more than any list of tools.

## Solution to the prediction

(1) Four of five. "First answer counts" shows itself in 40% of the histories, "no writing back" in 17 of 5,000. (2) "Forgets": 1,057 with only restarts, 223 if all kinds are mixed. (3) **3 to 5**, if each message has random numbers of its own. With one common row, 3 to 26.

## Summary

Correct at the end isn't correct on the way. Record who asked what and when, and let a checker judge whether one copy could have answered like this. Isolate one node, fight over few keys, use unique values: this makes errors visible and checking fast. Turn the plan into data and give each message its own random numbers. Then 68 events become 3, and those explain the error. An open answer stays open.

## Further reading

- [An Analysis of Network-Partitioning Failures in Cloud Systems](https://www.usenix.org/system/files/osdi18-alquraan.pdf) — Alquraan et al., OSDI 2018 (type: paper). 136 failures, and how little is needed for most of them.
- [Elle: Inferring Isolation Anomalies from Experimental Observations](https://www.vldb.org/pvldb/vol14/p268-alvaro.pdf) — Kingsbury, Alvaro, VLDB 2020 (type: paper). How the right operations make a hard question easy.
- [Jepsen: Analyses](https://jepsen.io/analyses) (type: reports). Choose a database that you use. Read what was found first, and then which faults were enough.
