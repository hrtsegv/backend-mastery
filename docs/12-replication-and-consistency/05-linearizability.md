---
title: "One copy, or at least nobody can tell"
sidebar_label: Linearizability
description: "The strongest promise for a single object: how to check it by hand, how a program checks it, and a small Jepsen test against a real PostgreSQL with a replica. Reading from the replica fails in every row, remote_apply repairs it, and mixing both servers fails once in 750 rows."
---

# One copy, or at least nobody can tell

A user uploads a new profile picture. The service stores the file, writes the new version number into the database, and puts a message into a queue: "make a thumbnail for user 17". A worker takes the message, reads the version number from a replica, gets the old one, and makes a thumbnail of the *old* picture. It reports success. The user sees the wrong picture forever, or until they upload it once more.

Every part has worked. The database has kept its promises, and so has the queue. But the worker knew something that the replica didn't know yet, because the information had taken *another way*. This is the problem that linearizability solves and that session guarantees don't.

:::tip[Predict first]
Eight clients read and write rows of a PostgreSQL database with one synchronous replica. Which of these setups behave as if there were only one copy: (a) everything on the primary, (b) commits wait until the replica has the log **on disk**, reads go to the replica, (c) commits wait until the replica has **applied** it (`remote_apply`), reads go to the replica, (d) like (c), but the reads alternate between primary and replica? One of them is wrong although hardly any test will show it.
:::

## The definition

A system is **linearizable** if each operation seems to take effect at a single moment, somewhere between its beginning and its end, and each read returns the last value written before this moment.

From this follow two rules that are easier to use:

1. **After a write has been confirmed**, every read that begins later returns this value or a newer one.
2. **After anyone has read a value**, no read that begins later returns an older one.

The second rule is the one that is forgotten. It applies while the write is *still running*, and between clients that don't know each other.

"Later" is measured in real time. It doesn't matter whether the clients have exchanged a message through your system, by telephone, or through a queue. That is why linearizability helps in the story from the beginning, and why a session token doesn't: the token would have had to travel through the queue.

## Checking by hand

You search for one point in each bar so that everything makes sense:

```text
A  [w x=1                    ]
B       [r x=1 ]
C                   [r x=0 ]
```

B reads 1, so A's point must be before B's point, that is, before B's end. C begins after B's end and reads 0, so A's point must be after C's point. Contradiction: **not linearizable.**

The method works for any size: take a read, conclude which writes must be before and after it, and look for a cycle. For three operations, you see it. For a hundred, you need a program.

## Letting a program check it

[Porcupine](https://github.com/anishathalye/porcupine) is a checker written in Go. You describe the system as if it were a simple variable, and record what the clients have seen:

```go
var Register = porcupine.Model{
	Init: func() any { return 0 },
	Step: func(state, input, output any) (ok bool, next any) {
		in := input.(Input)
		if in.Write {
			return true, in.Value
		}
		return output.(int) == state.(int), state // a read must return the state
	},
}

ops = append(ops, porcupine.Operation{
	ClientId: 3, Input: in, Call: t0, Output: out, Return: t1,
})
ok := porcupine.CheckOperations(Register, ops)
```

The model doesn't mention replicas, quorums or locks. It only says how *one copy* would behave. That is the beauty of this kind of test: the same model tests a map, etcd, and your own database in P3.1.

## A small Jepsen test

`jepsenlab` applies it to a real PostgreSQL 18.7 with a streaming replica. Eight clients work at the same time on each of 250 rows, 64 operations per row, a fifth of them writes. Two other clients insert rows in the background, so that the replica has something to do:

| Commit waits until ... | Reads go to | Rows that one copy can't explain | Write, median |
|---|---|---:|---:|
| the primary has it on disk | primary | **0** | 1.7 ms |
| the primary has it on disk | replica | **250** of 250 | 1.7 ms |
| the replica has it **on disk** (`on`) | replica | **167** | 5.4 ms |
| the replica has **applied** it (`remote_apply`) | replica | **0** | 6.5 ms |
| the replica has applied it | both, in turns | **1** | 6.3 ms |

The lab reduces each impossible history to the operations that are really needed. For the third line, it prints:

```text
write 50 [0.00-1.70 ms], read 0 [1.70-1.90 ms]
```

The commit was confirmed, the replica had it on disk, and the replica's queries didn't see it yet. **"Synchronous" is a statement about durability, and not about what readers see.** This is the most common misunderstanding of synchronous replication.

The last line is the interesting one:

```text
write 49 [0.00-1.83 ms], read 49 [1.27-1.62 ms], read 0 [1.62-1.83 ms]
```

The first read went to the replica, which had already applied the change. The second one went to the primary, which *was still waiting* for the replica's answer and didn't show the change yet. The new value was seen, and then the old one again: rule 2 is broken. In three runs, this happened in **one of 750 rows**. In the other two runs, the test was green.

Take two things from this. First, the setup with two readers is wrong, always, even if nearly every test passes. [Chapter 6](./06-isolation-vs-consistency.md) shows the same thing without luck. Second: **a checker can prove that a system is broken. It can never prove that it is correct.** A green result means "not in this history".

## No answer is also an observation

In a real test, you break things, and then operations get no answer. How do you record them? `linlab` checks 1,000 histories of a store that is *correct*, but in which 5% of the writes get no answer. (Half of those have happened, some of them only after the client had given up.)

| A write without an answer is recorded as | False alarms with a correct store | Alarms if 1% of the reads are old |
|---|---:|---:|
| not there, "it failed" | **47.5%** | 53.3% |
| done at the moment of the timeout | **14.2%** | 25.1% |
| **still running, forever** | **0%** | 14.1% |

Only the third is honest: the client doesn't know whether it has happened, or whether it is *still going to happen*. Its bar has no right end. This is the unknown outcome from [Module 11](../11-distributed-foundations/01-partial-failure.md), in the form of a test. A read without an answer can simply be left out, because it doesn't tell anybody anything.

Look at the last column as well. In a store that returns old values in 1% of the reads, only 14% of the histories raise an alarm. Most old reads can't be recognized, because a write was running at the same time and the old value was allowed. So you need many histories, and clients that *fight over few keys*.

There is a limit, however. The check tries orders, and in general it is NP-complete. What makes it slow isn't the length, but how much happens *at the same time* on one key:

| 1,000 operations on one key | Time, median |
|---|---:|
| 2 clients | 1 ms |
| 5 clients | 2 ms |
| 10 clients | 26 ms |
| 15 clients | 434 ms |
| 20 clients | no result after 1 s |

(Go 1.26.6 on a Ryzen 7 5800U, on battery.) Two tricks help. If every key is independent, check each alone. **[Guaranteed]** A history is linearizable exactly if the part for each object is. (Sequential consistency doesn't have this property.) And change the key after a few hundred operations.

## Where do you need it?

It is expensive, and most data doesn't need it. But these do:

| Situation | Why nothing weaker is enough |
|---|---|
| **Locks and leaders** | two holders because of an old read are two holders |
| **Uniqueness**: user names, seat 14C | "is it still free?" must not be answered with old data |
| **Compare-and-set, idempotency keys** | the whole point is to see whether somebody was faster |
| **Several ways for information**: queue plus database, telephone plus website | the second way overtakes the replication |
| **A limit that must hold**: credit, stock | with old data, everyone thinks there is something left |

One warning about the last three. Linearizable reads and writes alone aren't enough for them. "Read, then decide, then write" are three moments, and somebody else fits in between. You need an operation that does all of it at one moment: `UPDATE ... WHERE version = 7`, `INSERT ... ON CONFLICT`, a transaction. Remember [Module 11](../11-distributed-foundations/09-cap-and-pacelc.md): a perfect register still lost 2% of the updates.

And the thumbnail? You can solve it without linearizability by making the information travel with the message: "make a thumbnail for user 17, *version 5*". If the replica only has version 4, the worker knows that it has to wait. Often a version number in the right place is worth more than a stronger database.

## What does it cost?

**[Guaranteed]** Nobody can offer it without asking others. A server that answers alone can't know whether another one has accepted a newer write. So either reads or writes must wait for a message, in the general case for a majority. Within a region this is about a millisecond, and between continents about 100. During a partition, the smaller side can't answer.

This is true even for a *leader* that reads its own data. It must be sure that it is still the leader. The usual ways are to ask a majority for confirmation before each read (etcd does this for many reads at once), or a lease and a trust in clocks. The source expedition of this module looks at the first.

## What breaks this design?

- **You check only what the clients report.** If the client library repeats writes by itself, the test sees one operation and the server two.
- **The clock of the test.** All times must come from *one* clock. Start and end from two machines give false alarms, or hide real ones. Run all clients in one process.
- **Failover isn't tested.** On a good day, nearly everything is linearizable. Jepsen tests cut the network and stop processes *while* the clients are working.
- **The model is wrong.** If the store returns an error and has done the work anyway, this must be recorded as unknown as well.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/linlab          # 18 seconds, no server needed
(cd 08-databases && docker compose up -d --wait primary replica)
go run ./12-replication-and-consistency/jepsenlab       # 45 seconds
(cd 08-databases && docker compose down)
```

Remove the background load from `jepsenlab` (`loaders = 0`) and predict the third line. In a run without this load, it had 0 impossible rows: the wrong configuration passed the test, because the replica had nothing to do. How long would it have survived in production?

## Exercises

1. **By hand.** Are these linearizable? (a) A: w x=1 [0, 4]. B: w x=2 [1, 3]. C: r x=2 [5, 6]. D: r x=1 [7, 8]. (b) The same, but D: r x=2.
2. **Modeling.** Write `Init` and `Step` for a counter with `Add(n)` and `Get()`, and for a lock with `TryLock()` and `Unlock()`.
3. **Design.** You test your service with 50 clients and 1,000 keys. The checker never finds anything. Name three changes that make the test sharper.
4. **Production.** Look for a place in your system in which information travels in two ways, such as event plus database. What happens if the second one is slower?

## Common misconceptions

- **"Synchronous replication means that replicas are current."** Ask what is awaited: received, on disk, or applied.
- **"Linearizable means that operations don't overlap."** They may. They only have to be explainable without an overlap.
- **"The test was green for an hour, so the setup is right."** One of 750 rows. Think first, then test.
- **"With a linearizable store, I don't need transactions."** It concerns single operations.

## Interview perspective

Give the two rules, and add that the second applies during a running write. If you are asked where it is needed, begin with uniqueness and locks and with information on two ways, and say where it is *not* needed. If you are asked how you would test it: few keys, many clients, one clock, broken network, unknown outcomes with an open end, and a checker. That answer shows experience, and it is short.

## Solution to the prediction

**(a) and (c)** behave like one copy. (b) doesn't, because "on disk" isn't "visible": 167 of 250 rows. **(d)** is wrong as well, although it hardly ever shows: one row in three runs. The replica already shows the change while the primary is still waiting.

## Summary

Linearizable means: explainable with one copy, in real time. After a confirmed write and after *any* read of a new value, nobody sees the old one. A checker such as Porcupine finds violations in recorded histories, if you record unknown outcomes with an open end and let many clients fight over few keys. It can only find errors and never prove correctness. You need it where a decision depends on the newest state, and where information can overtake the replication. It always costs a message to others.

## Further reading

- [Testing Distributed Systems for Linearizability](https://anishathalye.com/testing-distributed-systems-for-linearizability/) — Anish Athalye, 2017 (type: article). By the author of Porcupine. The best introduction to P3.1.
- [Linearizability: A Correctness Condition for Concurrent Objects](https://cs.brown.edu/~mph/HerlihyW90/p463-herlihy.pdf) — Herlihy, Wing, 1990 (type: paper). Sections 1 and 2 are enough.
- [Linearizability](https://jepsen.io/consistency/models/linearizable) — Jepsen (type: reference).
