---
title: "What exactly may a reader see?"
sidebar_label: Consistency models
description: "Six short histories, four models, and a program that tries all orders. A consistency model isn't a feeling of strength but a list of permitted results: four small programs show which results sequential, causal and PRAM allow, and which of them your code would never expect."
---

# What exactly may a reader see?

"Is this database consistent?" "Eventually." "And the other one?" "Strongly." In this conversation, no information has been exchanged. Nobody could write a test that shows who is right.

A **consistency model** is something very concrete. It is a set of rules that says which *results* are permitted. You write down what the clients have done and seen, and the model says yes or no. In this chapter, you do that by hand, and then a program checks your answers.

:::tip[Predict first]
Two processes, and both variables are 0 at the beginning. A writes x = 1 and then reads y. B writes y = 1 and then reads x. Can both read 0? Think it through with a single copy of the data first. Then decide: in which systems that you use every day can it happen nevertheless?
:::

## Reading a history

Time runs from left to right. Each bar is an operation, from the moment at which the client sends it to the moment at which the client has the answer. `w x=1` writes, `r x=1` reads and gets 1. All values begin with 0.

Decide for each of the six histories: could they come from a system with *a single copy* of the data? If not, how much would you have to allow?

```text
1   A  [w x=1 ]
    B              [r x=1 ]    [r x=1 ]

2   A  [w x=1 ]
    B              [r x=0 ]    [r x=1 ]

3   A  [w x=1                 ]
    B      [r x=1 ]
    C                  [r x=0 ]

4   A  [w x=1 ]    [w y=1 ]
    B                          [r y=1 ]    [r x=0 ]

5   A  [w x=1 ]
    B              [r x=1 ]    [w y=1 ]
    C                                      [r y=1 ]    [r x=0 ]

6   A  [w x=1 ]
    B  [w x=2 ]
    C              [r x=1 ]    [r x=2 ]
    D              [r x=2 ]    [r x=1 ]
```

## Four models

Each model asks for an **order** of the operations in which every read returns the last write before it. They differ in what this order has to respect, and in whether there is *one* for everybody.

| Model | The order must respect | One order for all? |
|---|---|---|
| **Linearizable** | real time: what had ended before something else began comes first | yes |
| **Sequential** | the order of each single process | yes |
| **Causal** | the order of each process, and "read what was written" | no, everyone may have their own |
| **PRAM** | the order of each process | no |

From top to bottom, each allows everything that the one above allows, and more. (PRAM stands for pipelined RAM: each process sees the writes of another one as if they came out of a pipe.)

`modellab` tries all orders and names the strongest model that permits the history:

| History | Strongest model | Why not a stronger one |
|---|---|---|
| 1 | linearizable | |
| 2 | sequential | A had finished before B began, and B sees the old value. If you ignore the clock, "B's first read, then A, then B's second read" is a valid order |
| 3 | sequential | A is still writing, so both 0 and 1 are fine. But B has *already seen* the 1 when C begins, and C goes back to 0 |
| 4 | **none** | B sees A's second write and not the first. That isn't even PRAM |
| 5 | PRAM | C sees B's answer and not what B had read before. This is the answer without a question |
| 6 | causal | C and D see the two writes in opposite orders. There is no common order, but since A and B didn't know of each other, causality doesn't forbid it |

History 3 surprises most people. While a write is running, either value is correct. But as soon as *anybody* has seen the new one, *nobody* may see the old one any more. This is the whole difference between linearizable and "it will soon be there".

History 4 is what you get when two keys are in two partitions, and each partition has its own replica with its own delay. Each partition works perfectly. Together, they are weaker than everything in the table.

## A model is a list of permitted results

You can also ask the other way round. Here is a small program: which results can come out? `modellab` tries all combinations of values and counts how many each model permits:

| Program | Imaginable | Sequential | Causal | PRAM |
|---|---:|---:|---:|---:|
| **Announce, then look.** A: x = 1, read y. B: y = 1, read x | 4 | **3** | 4 | 4 |
| **Data, then flag.** A: x = 1, y = 1. B: read y, read x | 4 | 3 | 3 | 3 |
| **Question, answer, reader.** A: x = 1. B: read x, y = 1. C: read y, read x | 8 | 7 | **7** | **8** |
| **Two writers, two readers.** A: x = 1. B: x = 2. C and D: read x twice | 81 | **47** | 49 | 49 |

Each of these programs is a pattern in real code, and each result beyond those that "sequential" permits is a bug in it:

- **Announce, then look** is every home-made lock. "I set my flag, then I check whether somebody else has set theirs. If not, I may enter." With a causal store, both see 0, and both enter. This is also the pattern behind write skew in [Module 08](../08-databases/06-isolation-levels.md).
- **Data, then flag** is every "write the file, then mark it as ready". It works with all three models, but only because A does both in one session. With two partitions, you get history 4.
- **Question, answer, reader** is a chain across three participants. It separates causal from PRAM.
- **Two writers, two readers** is every "last write wins". C believes that the final price is 2, D believes it is 1.

So the useful question about a system isn't "how strong is it?" but **"which of these results can I get, and does my code handle it?"**

## The map

```mermaid
flowchart TD
    L[Linearizable] --> S[Sequential]
    S --> C[Causal]
    C --> P[PRAM]
    C --> W[Writes follow reads]
    P --> R[Read your writes]
    P --> M[Monotonic reads]
    P --> MW[Monotonic writes]
    R --> E[Eventual]
    M --> E
    MW --> E
    W --> E
```

The arrows mean "includes". The session guarantees from the [last chapter](./03-lag-and-session-guarantees.md) are the building blocks: PRAM is three of them together, and causal consistency is all four. The [map of Jepsen](https://jepsen.io/consistency) is larger and also contains the models for transactions, to which we come in [Chapter 6](./06-isolation-vs-consistency.md).

A border goes through this picture. Above it, a server that is cut off from the others can't answer. **[Guaranteed]** Linearizable and sequential consistency aren't possible if every server has to keep answering during a partition. Causal consistency is, as long as each client stays with "its" server. That makes it the strongest thing you can have without waiting for others, and it is the reason why it is interesting for apps that work offline and for several regions.

**Eventual** consistency is at the bottom, and it is different in kind. It says: *if* there are no more writes, all copies will be equal *at some time*. No finite history can ever violate this, because "at some time" hasn't come yet. So it isn't something that you can test, and it isn't a promise on which you can build a page. If someone offers it to you, ask for a second promise: a bound for the age, or one of the session guarantees.

## Where are the systems that you know?

| System and setting | Model for single keys | Source of the weakness |
|---|---|---|
| A map with a mutex in one process | linearizable | |
| Two variables in Go **without** synchronization | not even PRAM | the compiler and the processor reorder ([Module 04](../04-go-runtime/08-atomics-and-the-memory-model.md)) |
| etcd, default reads | linearizable | |
| etcd, `serializable` reads | old values, and backward in time if you change the member | each member answers alone |
| PostgreSQL, primary only | linearizable for single rows | |
| PostgreSQL, primary and replicas mixed | reads may go back in time | lag |
| Cassandra with `ONE` | eventual | any copy answers |
| Cassandra with `QUORUM` | nearly, but not linearizable | [Chapter 7](./07-quorums.md) |
| DNS | eventual, with a TTL | caches |

The answer to the prediction is hidden in the second line. The program "announce, then look" gives 0 and 0 on *your laptop*, with two threads and without any network. A processor core puts its own write into a buffer, and reads the other variable before the write is visible to others. The hardware engineers had this discussion 20 years before the database people, and many of the terms come from there. In Go, the memory model gives you sequential consistency only if you use the synchronization of the language.

## What breaks this design?

- **The model holds for the store, not for the system.** The database is linearizable, the cache in front of it isn't. What your users see is the weakest link in the chain.
- **It holds for one key.** Many systems promise something per key and nothing across keys. History 4 consists of two keys that are each perfect.
- **The client library reads ahead.** A client that caches, repeats requests or changes the server in between can weaken the guarantee of the server.
- **"Strong" on the website.** There is no model with this name. In one product, it means linearizable, and in another, "the majority has it". Read which *histories* are excluded.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/modellab      # 1 second, no server needed
```

Cover the table with the solutions and classify the six histories by hand. Then add three histories to the lab: one in which a process doesn't see its own write, one that is causal but not sequential and that uses two keys, and one with three processes that is linearizable although it looks wrong at first. The package `internal/history` draws them.

## Exercises

1. **By hand.** A: writes x = 1 (from 0 to 10). B: reads x = 0 (from 2 to 4). C: reads x = 1 (from 3 to 6). B: reads x = 0 (from 7 to 9). Linearizable? If not, which is the first operation that makes it impossible?
2. **Theory.** Show that linearizable implies sequential. Then find the sentence in the definition of causal consistency that permits history 6.
3. **Design.** Two instances want to elect a leader with two rows: each writes "I want to" into its own row and then reads that of the other. Which model does the store need at least?
4. **Production.** Take a claim about consistency from the documentation of a system that you use. Write the shortest history that it excludes. If you can't find one, the claim is empty.

## Common misconceptions

- **"Consistent means correct."** It means: explainable by a certain kind of order.
- **"Eventual consistency means a few milliseconds."** It contains no number.
- **"Sequential is nearly the same as linearizable."** A sequential store may show you yesterday's state, as long as everybody sees the same sequence.
- **"That's only theory for databases."** Two goroutines without a mutex are enough.

## Interview perspective

If you are asked for the consistency of a system, never answer with an adjective. Answer with something that a client can or can't observe: "After a confirmed write, every read returns this value or a newer one", or "a user sees their own changes, others after about a second". If you are asked for the difference between linearizable and sequential, draw history 2. For sequential and causal, history 6. Two drawings replace ten minutes of definitions.

## Solution to the prediction

With a single copy, both can't read 0. One of the two writes comes first, and whoever reads last sees it. That is why there are only three results in the column "sequential".

It can happen in every store that is causal or weaker, so with nearly every replicated database that answers locally. And it happens between two threads on a normal processor, if they don't synchronize.

## Summary

A consistency model says which histories are permitted. Linearizable demands one order that respects real time, sequential one order without real time, causal an own order for everyone that respects causes, and PRAM only the sequence of each process. The difference is visible in tiny programs: a home-made lock works with the first two and fails with the others. Causal is the strongest that a server can offer alone. "Eventual" excludes nothing that you could ever observe. So don't ask how strong a system is, but which result it excludes.

## Further reading

- [Consistency Models](https://jepsen.io/consistency) — Jepsen (type: reference). The clickable map. Each model has a page with a definition and what it means for availability.
- [Consistency in Non-Transactional Distributed Storage Systems](https://arxiv.org/abs/1512.00168) — Viotti, Vukolić, 2016 (type: survey). More than 50 models, ordered. For reference, not for reading.
- [Highly Available Transactions: Virtues and Limitations](https://www.vldb.org/pvldb/vol7/p181-bailis.pdf) — Bailis et al., 2014 (type: paper). What can be offered during a partition, and what can't.
