---
title: "Paxos: close the past, then ask about it"
sidebar_label: Paxos
description: "Two phases, three roles, one sentence that everybody gets wrong. Which value may a proposer propose, what happens without each rule, why ten proposers need 490 attempts, and what is missing between the paper and a system."
---

# Paxos: close the past, then ask about it

A developer implements Paxos from the paper. One detail seems needlessly complicated: a proposer has to look at the values that others have accepted, and take over the one with the *highest number*. If somebody has accepted something, any of the values will do, won't it? They take the first one in the list. All tests pass.

Months later, two servers have different configurations. Both are right. Each of them had a majority.

:::tip[Predict first]
In Paxos, a proposer first asks a majority: "Have you accepted anything?" Two answer with different values, one of them from attempt 1 and one from attempt 2. Which may it propose? What can happen if it takes the other one? Second question: ten proposers want to decide *one* value at the same time, and each tries again immediately after a refusal. How many attempts does it take until one succeeds: about 10, 50 or 500?
:::

## Two tasks

[Chapter 1](./01-the-consensus-problem.md#why-voting-again-is-so-hard) ended with two requirements for a new round:

1. Close the older rounds.
2. Find out whether one of them might have a winner, and take over its value.

Paxos does both with a single question to a majority. That is phase 1. Phase 2 is an ordinary vote.

## The roles

- A **proposer** wants a value to be chosen. It uses a **ballot number** that nobody else uses and that is higher than all it has seen.
- An **acceptor** answers, and remembers. There are 3 or 5 of them, and a majority decides.
- A **learner** finds out what was chosen.

In practice, each server has all three roles.

## The two phases

| | Proposer | Acceptor |
|---|---|---|
| **1. Prepare** | "I begin ballot 8. Have you accepted anything?" | If it has promised a higher number: no. Otherwise, it **promises** to refuse everything below 8, and names the value it has accepted last, with its ballot |
| | waits for a majority of promises | |
| **2. Accept** | "In ballot 8, accept this value": the one **with the highest ballot** among the answers. Only if there is none, its own | accepts, unless it has promised something higher in the meantime |
| | a majority has accepted: the value is **chosen** | |

An acceptor writes the promise and the accepted value to its disk *before* it answers.

```mermaid
sequenceDiagram
    participant P as Proposer
    participant A1 as Acceptor 1
    participant A2 as Acceptor 2
    participant A3 as Acceptor 3
    P->>A1: prepare 8
    P->>A2: prepare 8
    P-xA3: prepare 8 (lost)
    A1-->>P: promised. I have nothing
    A2-->>P: promised. I have X from ballot 5
    Note over P: X may have been chosen,<br/>by A2 and A3. So: X
    P->>A1: accept (8, X)
    P->>A2: accept (8, X)
    A1-->>P: accepted
    A2-->>P: accepted
    Note over P: X is chosen
```

The proposer can't know whether X was chosen. A3 doesn't answer. So it assumes the worst: it *might* have been, and it finishes the job. **A proposer serves the past first, and only then itself.** If X hadn't been chosen, nothing is lost, because any proposed value is a valid result.

## Why it is correct

The claim is: if X was chosen in ballot 5, then every higher ballot proposes X.

- "Chosen" means that a majority has accepted X in ballot 5.
- Ballot 6 or higher asks a majority. The two majorities share at least one server.
- This server either had accepted X *before* it was asked, and then it says so. Or it was asked first, and then it has promised to refuse ballot 5, so it couldn't have accepted X. The latter contradicts that it belongs to the majority of ballot 5.
- So the proposer hears about X. Could it also hear about a different value with a *higher* ballot? Only from ballots between 5 and its own, and by the same argument, these had already proposed X.

The last point is the reason for "the highest ballot". A lower ballot may contain any leftover value that never won.

## Leave out one rule

`paxoslab` tries all orders of events with three acceptors, two proposers and four ballots. With all rules, there are 2,836,864 situations, and in none of them are two values chosen. Then it removes one rule at a time:

| Missing rule | Two values chosen after |
|---|---|
| none | never |
| the proposer always takes its own value | 10 steps |
| it takes *any* accepted value instead of the newest | **14 steps** |
| an acceptor accepts although it has promised something higher | 10 steps |
| an acceptor forgets its promises when it restarts | 11 steps |
| one promise is enough, two have to accept | 8 steps |

The second line is the developer from the beginning. It needs the most steps, three ballots in the right order:

```text
ballot 1: A1 accepts X. Nobody else does
ballot 2: A2 and A3 promise. Both have nothing. Y is proposed,
          A2 and A3 accept: Y is CHOSEN
ballot 3: A1 and A2 promise. A1 names X from ballot 1, A2 names Y from ballot 2
          the proposer takes X. A1 and A2 accept: X is chosen as well
```

An error that needs three ballots and one lost message doesn't appear in tests that you write by hand. This is why this module searches through all orders, and why [P3.2](./13-project-raft.md) is tested with a simulator.

## Duels

Paxos is safe with any number of proposers. It isn't necessarily *fast*. Proposer A gets its promises for ballot 1. Before A continues, B gets promises for ballot 2, and A's phase 2 is refused. A begins ballot 3, and with that, B's phase 2 is refused. And so on, possibly forever. That is FLP, live.

Five acceptors, one-way delay 0.5 to 1.5 ms, 2,000 runs each:

| Proposers | After a refusal | p50 | p99 | Ballots |
|---:|---|---:|---:|---:|
| 1 | | 3.0 ms | 3.7 ms | 1.0 |
| 2 | try again at once | 3.7 ms | 13.6 ms | 3.4 |
| 5 | try again at once | 16.2 ms | 82.5 ms | 45.5 |
| 10 | try again at once | 68.6 ms | **450.4 ms** | **489.8** |
| 10 | wait 0 to 10 ms | 8.1 ms | 13.8 ms | 13.6 |
| 10 | wait 0 to 50 ms | 7.6 ms | 10.1 ms | 10.5 |

Without a pause, ten proposers need 490 attempts for one decision. A random pause makes it 33 times faster at p99. The best solution is the one in the paper: **one** distinguished proposer. How do you choose one? With a timeout. If it is wrong, there are two for a while, they disturb each other, and *nothing wrong is decided*. Here, a timeout only costs time.

## From one value to a log: Multi-Paxos

One decision costs two round trips. A log needs thousands of decisions. The observation that makes it usable: phase 1 doesn't depend on the value. So a proposer can do it **once, for all future positions**:

- "I begin ballot 8, for position 100 and *everything after it*."
- Then each new command needs only phase 2: **one round trip** to a majority.
- As long as nobody begins a higher ballot, it stays this way.

This proposer is a leader, and ballot 8 is its term. When a new one takes over, it asks once what the others have accepted, finishes the open positions, and fills gaps with commands that do nothing.

## What the paper leaves out

Lamport's explanation begins with the sentence "The Paxos algorithm, when presented in plain English, is very simple." For one decision, that is true. The developers of Chubby wrote about their implementation that there are "significant gaps between the description of the Paxos algorithm and the needs of a real-world system". What was missing, among other things:

- How does a leader notice that it is one, and that it isn't any more?
- What happens with gaps in the log?
- How do you shorten the log?
- How do you replace a server?
- How do clients read without writing an entry?
- What if a client sends its command twice?

Each team answered these questions differently, and each answer was a new protocol without a proof. This is the reason why Raft exists. It answers all of them in one paper and makes one restriction that simplifies much: **the log has no gaps**.

| Paxos | Raft |
|---|---|
| ballot | term |
| phase 1: prepare, promise | an election: request a vote, vote |
| phase 2: accept | append entries |
| *any* server may lead, and learns what it is missing | only a server that **already has everything** may lead |
| positions are decided independently | position 17 is decided only together with all before it |

The fourth line is the important difference. In Paxos, the new leader asks for the missing values. In Raft, a candidate without them doesn't get elected. Data then flows only in one direction, from the leader to the others.

## You don't always need majorities

`paxoslab` has one more line: *three* have to promise, and *one* has to accept. This is **safe**, in all 65,536 situations. The proof above used only that a group from phase 1 and one from phase 2 share a server. Two groups of phase 2 don't have to.

This is called Flexible Paxos **[Guaranteed]**: with N acceptors, promises Q1 and acceptances Q2, it is enough that Q1 + Q2 > N.

| N = 5 | Each write waits for | A new leader needs |
|---|---:|---:|
| majorities | 3 | 3 |
| fast writes | **2** | **4** |

The normal case gets faster, and the failure gets worse: with two servers missing, nobody can take over any more. It is the same calculation as W + R > N in [Module 12](../12-replication-and-consistency/07-quorums.md), and here it is sufficient, because phase 1 also closes the past.

## What breaks this design?

- **"Highest" replaced by "first" or "most common".** See above.
- **Two proposers with the same ballot number.** Take `round × servers + own ID`, or a pair (round, ID), and store the round on disk.
- **An acceptor with a new, empty disk and its old name.** It has forgotten its promises. It isn't the same server any more, and has to join as a new one ([Chapter 5](./05-raft-snapshots-and-membership.md)).
- **The answer goes out before `fsync`.** This is the line "forgets its promises", after a power failure.
- **All proposers wake up at the same moment.** Use random pauses, and one leader.
- **An implementation of your own, without an exhaustive test.** 14 steps.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/paxoslab      # 8 seconds, no server needed
```

Take the output of "acceptors forget promises when they restart" and mark the step in which the promise would have saved everything. Then change the flexible quorums to "two have to promise, one accepts". Predict the result, with the formula and three acceptors, before you run it.

## Exercises

1. **By hand.** Five acceptors. Phase 1 of ballot 9 returns: A1 nothing, A3 (4, X), A4 (7, Y). What is proposed? Which of X and Y may have been chosen? Which one certainly not, and why?
2. **By hand.** The same, but A1 (4, X), A3 (4, X), A4 (7, Y). X appears twice. Does this change anything?
3. **Design.** Six servers, in three zones with two each. Which Q1 and Q2 do you choose, so that a zone may fail in normal operation? What happens if the leader is in this zone?
4. **Think.** A learner asks all three acceptors: "What have you accepted?" It gets X in ballot 5, X in ballot 5, and Y in ballot 6. What was chosen? And with X in ballot 5, Y in ballot 6, and no answer?

## Common misconceptions

- **"The proposer gets its value through."** It gets *a* value through. Often somebody else's.
- **"An accepted value is a chosen value."** Only once a majority has accepted it in the same ballot.
- **"Paxos needs a leader."** Not for being correct. For being fast.
- **"Raft is something quite different."** It is the same idea, with a stricter rule for who may lead, and a complete description.

## Interview perspective

Nobody expects you to recite Paxos. It is enough if you can explain the two phases with their *purpose*: the first one closes older attempts and asks about their result, the second one is a vote. Then say the sentence that shows understanding: "The proposer must take over the value with the highest ballot, because it might already be chosen, and it can't rule this out." If you are asked why everybody uses Raft: because of the gaps around the algorithm, not because of the algorithm.

## Solution to the prediction

The value from attempt 2. It might already be chosen. The value from attempt 1 certainly isn't, or attempt 2 would have found and repeated it. If the proposer takes the older one, two different values can be chosen.

It takes about **490** attempts. Each new one ruins the one before it. With a random pause of up to 50 ms, it takes 10.5, and the p99 falls from 450 to 10 ms.

## Summary

Paxos decides one value with two questions to a majority. The first closes all older ballots and asks what has been accepted. The second proposes a value: the one with the highest ballot that was named, or one's own if there is none. Two majorities share a server, and so no chosen value is overlooked. If any of the rules is missing, eight to fourteen steps are enough for two different decisions. Several proposers disturb each other, but they never decide wrongly, so one leads and a timeout may choose it. If it does phase 1 once for the whole log, each command costs one round trip. What is missing between the paper and a system is what Raft describes.

## Further reading

- [Paxos Made Simple](https://lamport.azurewebsites.net/pubs/paxos-simple.pdf) — Leslie Lamport, 2001 (type: paper). 14 pages. Read section 2.2 with the table above next to it.
- [Flexible Paxos: Quorum intersection revisited](https://arxiv.org/pdf/1608.06696) — Howard, Malkhi, Spiegelman, 2016 (type: paper). Why the two phases need different majorities.
- [In Search of an Understandable Consensus Algorithm](https://raft.github.io/raft.pdf) — Ongaro, Ousterhout, 2014 (type: paper). Section 3 explains what is wrong with Paxos in practice, with the quote from the developers of Chubby.
