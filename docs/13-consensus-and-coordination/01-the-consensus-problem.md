---
title: "Eight ways to agree, and none of them works"
sidebar_label: The consensus problem
description: "Three servers have to agree on one value. Eight obvious protocols fail: four decide twice, the other four wait forever. What consensus promises, what FLP leaves open, why two-phase commit solves a different problem, and which everyday tasks are consensus in disguise."
---

# Eight ways to agree, and none of them works

Three servers have to agree on who leads. That sounds like an afternoon of work. The first version goes: everybody tells everybody their proposal, and the smallest one wins. In a test with a lost message, two servers have different leaders.

The second version waits until all three have answered. Now nobody is ever wrong. But when one server is replaced, the other two wait for it, and wait, and wait.

The third version votes. Two votes win. In the first test, each server votes for itself. One vote each. Nobody has won, and nobody may vote again.

:::tip[Predict first]
Three servers exchange messages, at most one of them crashes, and messages can take any time but don't get lost. Is there a protocol in which two servers never decide differently and nobody ever has to wait forever? Second question: "Everybody has one vote. If nobody wins, all vote again in a new round." What goes wrong with this?
:::

## What exactly is required

Each server begins with a proposal. In the end, each has *decided* on a value. Four conditions:

| | Means | Kind |
|---|---|---|
| **Agreement** | no two servers decide differently | safety |
| **Validity** | the value was proposed by somebody | safety |
| **Integrity** | a decision is final. Nobody decides twice | safety |
| **Termination** | every server that doesn't crash decides at some point | liveness |

Validity looks superfluous. Without it, "always decide 7" would be a perfect protocol.

The word *final* carries the weight. Reading a value that two others have at the moment is easy. Being sure that nobody *will ever* decide differently, including the server that is just coming back from a pause, is the whole difficulty.

## Eight attempts

`decidelab` runs eight protocols with three servers, with all inputs, in all orders of events, and with at most one crash. It doesn't guess. It visits every situation that can occur.

| Protocol | Situations | Two different decisions | Somebody waits forever |
|---|---:|---|---|
| 1. tell everybody, wait for *one* other, take the smallest | 20,424 | **yes** | no |
| 2. the same, but wait for *all* | 7,440 | no | after a crash |
| 3. A decides, everybody asks A | 540 | no | after a crash |
| 4. the same, and B decides if A is silent | 1,116 | **yes** | no |
| 5. one vote each, two votes win | 125,848 | no | **even without a crash** |
| 6. the same, and vote again if nobody has won | 3,745,636 | **yes** | after a crash |
| 7. two-phase commit | 26,016 | no | after a crash |
| 8. the same, and participants abort if A is silent | 30,816 | **yes** | no |

Read the last two columns together. Every line has a "yes" in at least one of them. Some protocols are sometimes wrong, the others sometimes stand still. The repairs only move the problem from one column to the other: 1 → 2, 3 → 4, 5 → 6, 7 → 8.

Attempt 4 is the one that most teams build. The shortest way to two decisions has two steps:

```text
inputs: A 1, B 2, C 1
1. A decides 1
2. B waits no longer and decides 2
```

A wasn't dead. It was only quiet. [Module 11](../11-distributed-foundations/02-failure-models.md) gave the question for this: *if this timeout is wrong, may we become slow, or may we become wrong?* Here, a timeout decides on correctness.

### Why voting again is so hard

Attempt 6 looks right. Everybody votes for the first proposal that they see. A majority has to agree, so there can only be one winner per round. The shortest counterexample needs eleven steps:

```mermaid
sequenceDiagram
    participant A as A (wants 1)
    participant B as B (wants 1)
    participant C as C (wants 2)
    A->>B: round 1: my vote is 1
    Note over B: has seen the proposal of C first
    B->>A: round 1: my vote is 2
    B--)C: the same message, but slowly
    Note over A,B: one vote each. New round
    A->>B: round 2: my vote is 1
    B->>A: round 2: my vote is 1
    Note over B: two votes in round 2:<br/>decides 1
    Note over C: now B's vote of round 1 arrives.<br/>C votes for 2 in round 1 too
    Note over C: two votes in round 1:<br/>decides 2
```

Round 1 wasn't over. A and B believed that nobody could win it any more. But C hadn't voted yet, and C's vote completes it later.

So a new round needs two things that a simple "again!" doesn't have:

1. It must **close the older rounds**. Nobody may complete them afterwards.
2. It must **find out whether an older round might already have a winner**, and if so, adopt its value.

Remember these two sentences. Paxos is these two sentences. So is Raft.

## Why a majority

How many servers have to take part, so that two groups can't decide independently? Any two groups must have at least one server in common. The smallest groups with this property are majorities.

| Servers | Majority | Survives |
|---:|---:|---:|
| 1 | 1 | 0 |
| 2 | 2 | **0** |
| 3 | 2 | 1 |
| 4 | 3 | **1** |
| 5 | 3 | 2 |
| 7 | 4 | 3 |

To survive *f* crashes, you need 2*f* + 1 servers **[Guaranteed]**. Two servers are worse than one: each of them can stop the system. Four survive no more than three, and one more has to answer. That is why the groups are odd.

And there is no trick that avoids it. Cut five servers into 2 and 3. If the two could decide alone, so could the three, and they couldn't know about each other.

This counts for servers that crash, stand still, or come back with their disk intact. Servers that lie need 3*f* + 1 and other protocols. Inside of one company, you normally assume that they don't lie, and check with checksums that disks don't either.

## What FLP says, and what it doesn't

[Module 11](../11-distributed-foundations/02-failure-models.md#what-flp-says-and-what-follows) introduced the result of Fischer, Lynch and Paterson: if messages may take any time and one server may crash, no deterministic protocol can guarantee agreement *and* termination **[Guaranteed]**. The table above is an illustration of it, not a proof.

It doesn't say that consensus is impossible. It says that you can't have *always* in both columns. All protocols that are used in practice make the same choice:

- **Agreement holds always.** With any delay, any pause, any clock.
- **Termination holds when the network behaves for a while.** Then one round gets through. Chance helps, because each server waits for a different, random time, and so they stop disturbing each other.

This gives you a precise expectation. A good system without a majority gives **no** answer. It doesn't give a wrong one. When etcd says `context deadline exceeded`, it does exactly what it was built for.

## Two-phase commit is a different problem

Attempt 7 is atomic commit: a transaction over several databases. A asks all of them "can you?", and if all say yes, it tells them "do it". The two problems are often confused, and it matters:

| | Consensus | Atomic commit |
|---|---|---|
| Which value may be chosen | any that was proposed | "commit" only if **all** have said yes |
| Who has to answer | a majority | **everybody**. Each has a veto |
| One server is missing | goes on | stops, or aborts |
| The leader is missing | another one takes over | those who have said yes **wait** |

Whoever has said yes has given up the right to say no, and doesn't know what the others have said. So it waits. In attempt 8, it loses patience, and the result is a transfer that was debited and never credited.

The way out isn't a better atomic commit. It is *one decision, stored in a consensus group*, so that the coordinator can't be lost. [Chapter 8](./08-distributed-transactions.md) does this.

## From one decision to a log

Agreeing on *one* value once is of little use. Systems need a sequence: decision 1, decision 2, decision 3. If each decision is a command, and each server executes the same commands in the same order, then all of them have the same state. This is a **replicated state machine**, and it is how etcd, ZooKeeper, CockroachDB and many others work.

```mermaid
flowchart LR
    C["Clients"] --> L["the log: 1 x=1 · 2 y=5 · 3 x=2 · 4 lock a"]
    L --> S1["Server 1<br/>x=2, y=5, a locked"]
    L --> S2["Server 2<br/>x=2, y=5, a locked"]
    L --> S3["Server 3, a little behind<br/>x=1, y=5"]
```

One condition is easy to forget: the commands must be **deterministic**. `expires = now() + 10s` gives a different result on each server. So does a random number, or the iteration order of a Go map. The leader calculates such values *once* and writes the result into the log. In [Chapter 12](./12-exactly-once-effects.md), three copies diverge because of exactly this.

## Consensus in disguise

Many everyday tasks are the same problem. A safe solution for one of them is normally enough to build the others:

| The task | Consensus on |
|---|---|
| exactly one leader | "who leads in term 8?" |
| a lock | "who has it now?" |
| a unique user name | "whom does `kim` belong to?" |
| compare-and-set on a replicated value | "which change came first?" |
| the same order of messages everywhere | "what is number 17?" |
| a list of members or shards | "what is version 9 of the list?" |
| commit or abort | "how did transaction 4711 end?" |

This is useful in both directions. If a design needs one of these, it needs consensus somewhere. And if somebody says that they have built a lock or a unique name over several servers *without* it, then you know where to look for the error.

The reverse is just as important. You **don't** need it if operations may happen in any order: [counters and sets that can be merged](../12-replication-and-consistency/08-conflict-resolution.md), caches, metrics, or anything that belongs to one database that already decides. One PostgreSQL server solves all seven lines of the table, with an index and a transaction. Consensus starts when this one server must not be a single point of failure.

## What does it cost?

- At least **one round trip to a majority** per decision, and a write to the disk on each of these servers.
- A **pause** when the leader fails, until the others have noticed it and chosen a new one.
- **No answer at all** on the side that has no majority.
- It doesn't get faster with more servers. Every decision goes to all of them. Five are slower than three.

[Chapter 3](./03-raft-elections-and-replication.md) measures these, and [Chapter 7](./07-consensus-in-production.md) does it with a real etcd.

## What breaks this design?

- **A timeout decides.** "No answer after 5 seconds, so I take over" is attempt 4. A timeout may *begin* an election. It must not replace one.
- **Two servers, or four.** Two halves, and no majority after a split.
- **A majority in the same place.** Three of five servers in one zone survive as much as that zone does.
- **Servers that forget.** Agreement assumes that a server remembers what it has said. With the vote only in memory, attempt 5 isn't safe either.
- **Consensus for everything.** Each view counter goes through a majority. It is correct, slow, and pointless.
- **The state machine isn't deterministic.** The log is identical, the servers aren't, and nobody notices for months.

## Experiment

```bash
cd projects/labs
go run ./13-consensus-and-coordination/decidelab      # 8 seconds, no server needed
```

Look at the four counterexamples and draw them as timelines. Then try a ninth protocol: "one vote each. After a timeout, A decides alone." Predict which column gets the "yes". Add it to the file. The existing ones have 20 to 40 lines each.

## Exercises

1. **By hand.** Five servers, "one vote each, three votes win", five different proposals. Find the situation without a winner. How many servers could still turn it into a decision if each may change its vote once?
2. **Think.** Somebody proposes: "Two servers and a third small one that only votes and has no data." Which failures does it survive? What happens if one of the two data servers has failed for good, and then the other one's disk breaks?
3. **Code review.** `if time.Since(lastHeartbeat) > 10*time.Second { db.Exec("UPDATE cluster SET leader = $1", me) }`. Two servers run this code with the same database. Is this safe? What does it depend on? Improve it with one condition.
4. **Production.** Find three places in your system in which "exactly one" is required. Who decides there? What happens if this one is gone?

## Common misconceptions

- **"Consensus means that all servers agree."** A majority is enough. The rest learns it later.
- **"FLP proves that consensus is impossible."** Only guaranteed termination is. Agreement can be guaranteed.
- **"More servers make it faster."** Slower. They make it survive more.
- **"2PC is a simple form of consensus."** It needs everybody, and it blocks if one is missing. That is the opposite.

## Interview perspective

"Why is it hard for three servers to agree?" Don't begin with Paxos. Show the dilemma: whoever waits for everybody gets stuck after a crash, and whoever doesn't wait may have only been impatient. Then say what a new round has to do: close the old ones, and learn their value. If you can also say which everyday tasks are consensus, and when you would avoid it, you have answered better than most who can recite the roles in Paxos.

## Solution to the prediction

No. With any delays and one crash, no deterministic protocol can guarantee both (FLP). All eight attempts fail in one of the two columns.

Voting again goes wrong because the old round isn't closed. In the shortest case, B decides 1 in round 2, and then a late vote completes round 1 with value 2. A new round has to stop the old one *and* ask whether it might already have been decided.

## Summary

Consensus means that several servers decide on one proposed value, finally, and never on two. Whoever waits for all of them is stuck after a crash. Whoever decides after a timeout is sometimes wrong. The solution consists of majorities, because two of them always share a server, and of rounds that close older rounds and adopt their value. Agreement can be guaranteed always, progress only when the network behaves for a while. Atomic commit is a different problem, in which everybody has a veto. A sequence of decisions is a log, and with it, several servers behave like one. You need this for leaders, locks and unique names, and not for things that can be merged.

## Further reading

- [Impossibility of Distributed Consensus with One Faulty Process](https://groups.csail.mit.edu/tds/papers/Lynch/jacm85.pdf) — Fischer, Lynch, Paterson, 1985 (type: paper). Read the introduction, which says very clearly what is assumed.
- [Implementing Fault-Tolerant Services Using the State Machine Approach](https://www.cs.cornell.edu/fbs/publications/SMSurvey.pdf) — Fred Schneider, 1990 (type: paper). Why a common log is enough for almost everything.
- [Consensus on Transaction Commit](https://www.microsoft.com/en-us/research/uploads/prod/2004/01/twophase-revised.pdf) — Gray, Lamport, 2004 (type: paper). Two-phase commit is the special case that tolerates no failure.
