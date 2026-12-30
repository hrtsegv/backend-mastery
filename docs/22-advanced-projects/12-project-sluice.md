---
title: "Project P4.3 · Capstone: sluice"
sidebar_label: "Capstone: sluice"
description: "The capstone: a distributed, replicated log with consumer groups, controllers and producers that may repeat. Six numbers and the rules by which they move, a broker as a state machine, a finished test bench with six levels, and the plan for the first six of eleven phases."
---

# Project P4.3 · Capstone: sluice

**Module:** 22 · Advanced Projects & Capstone · **Level:** 4 · **Builds on:** P2.2 (WAL), P3.1 (replication), P3.2 (Raft), P3.6 (simulation); the [proposal](../00-orientation/05-capstone.md) and the [design in Module 20](../20-system-design/10-message-log.md) · **Code:** `projects/sluice`

## Why are we building this?

You know this system from both sides. In [Module 14](../14-messaging/index.md), you used Kafka, killed its brokers, and counted what was missing. In Module 20, you designed a platform of a hundred clusters. In between, there's a program that you've never written: the broker.

It's the best final project that I know, because it leaves out nothing. It's a storage engine, a replicated system, a user of consensus, a server for thousands of connections, and a contract with programs that make mistakes. You've built each of these *alone*. A log is where they meet, and where the question changes from "does my Raft work?" to this:

> The follower has the record, but not on its disk. The leader has confirmed it. The controllers think that the leader is dead. It isn't. **What may a reader see now?**

That's one sentence with four parts, and each part is a chapter that you've already read. Whoever can answer it at the whiteboard, and then show the test that proves the answer, can defend a design in front of anybody.

## What concepts does it teach?

- **A promise is an order between two numbers.** The whole broker has [six of them](#six-numbers)
- **Two kinds of agreement.** Expensive and small for the question "who decides?", cheap and large for the data
- **A core without a clock**, that you can run a thousand times per second in a world full of accidents
- **What one disk, one leader, one list can promise**, and what they can't
- **Trust in your own work**: a green test isn't a proof, and you'll see where the difference is

## What are we deliberately NOT implementing?

- **No transactions over several partitions.** Repeating without duplicates, yes. "All or nothing" over ten partitions, no. [Chapter 18](./18-sluice-delivery.md) says what it would cost.
- **No compaction by key.** Only deleting old files.
- **No tiered storage and no second region.** Module 20 calculated both.
- **No compatibility with Kafka.** Your own protocol, and small.
- **No processing inside the platform.** Consumers are ordinary programs.
- **No new members of the cluster while it's running.** Three to five brokers, and the list is fixed. It's an [extension](#extensions), and a hard one.

## What assumptions are we making?

- One region, three to five similar machines, each with its own disk.
- Programs die, machines lose power, also all at once. **One machine may be lost for ever, with its disk.**
- After a failed `Sync`, nobody knows what's on the disk.
- Messages between brokers get lost, arrive twice, late, and in the wrong order.
- Clocks are only good for waiting. Nothing is ever *decided* by a time.
- Clients repeat, disappear, and come back with an old idea of the world.

## What would break at larger scale?

- **One loop per broker.** The core handles one thing after the other. From about ten thousand partitions on, you need several cores, each with its own partitions.
- **All brokers know everything.** With a million partitions, each change of the metadata is still small, but a new broker has to read all of it.
- **Repair.** A dead machine with 40 TB needs [hours](../20-system-design/10-message-log.md#what-a-machine-weighs), and that isn't a question of code.
- **One slow reader of old data** pushes everybody else's records out of the page cache.

## How could we evolve it?

[Part 4](./index.md#part-4-the-capstone-sluice-second-half) does exactly that: observability and performance, chaos, security, deployment, an application on top, and the defense.

---

## Specification

### The parts

```mermaid
flowchart LR
  P["producers"] --> L["leader of<br/>a partition"]
  L -->|"followers fetch"| F["followers"]
  L --> G["groups of<br/>consumers"]
  K["controllers<br/>(Raft)"] -.->|"who leads,<br/>who's in sync"| L
```

One program, `sluiced`, contains everything on the server's side. Each broker leads some partitions and follows in others, and three of the brokers (or all of them) are controllers too. Then there's a Go client and a small command line tool, `sluice`.

| Package | Phase | Knows nothing about |
|---|---:|---|
| `log` | 1 | networks, brokers, groups |
| `wire`, `client` | 1 | files |
| `groups` | 2 | records |
| `meta` | 3 | records |
| `broker` | 4 and 5 | sockets, clocks |
| `cmd/sluiced` | 1 | decisions |

### Six numbers

Everything that this system promises can be said with six numbers. Each phase adds one or two, and each one answers a question that you could ask at the counter of a post office:

| Number | The question | Who moves it | It may only move when |
|---|---|---|---|
| **end** of the log | What's here? | each broker, for its copy | `Sync` has returned |
| **bookmark** | How far has the group got? | a member of the *current* generation | the work is done |
| **epoch** | Who may speak? | the controllers | a majority of them agrees |
| **high watermark** | What's final? | the leader | everybody who might lead next has it on the disk |
| **next number** of a producer | Was that here before? | whoever appends the batch | together with the batch, never alone |
| **start** of the log | What has been forgotten? | each broker | it's final, and there's enough left |

So a promise is always a sentence like "this number doesn't pass that one". *Confirmed means final* is: an answer leaves only when the high watermark has passed the batch. When you search for a bug later, don't begin with the code. Ask which number was wrong first.

### The core

The interface is in `projects/sluice/sluicesim/sluicesim.go`, and that file is a part of the specification:

```go
type Broker interface {
    Tick()                         // 10 ms have passed
    Step(from int, message []byte) // from another broker
    Ask(id uint64, q Question)     // from a client
    Output() Output                // messages and answers
}

func New(c sluicesim.Config) (sluicesim.Broker, error)
```

You know this form from [your Raft](../13-consensus-and-coordination/13-project-raft.md#the-interface): no goroutine, no clock, no socket. The only thing that the core touches is its disk, through the small file system of [P4.1](./02-project-metrics-database.md). Around it, `sluiced` is a loop:

```go
for {
    handle(<-events)            // wait for one …
    for more(events) {          // … and take all that are there
        handle(<-events)
    }
    send(broker.Output())       // the Sync is in here
}
```

This loop is group commit, without a single line for it. While the disk works, new events pile up, and the next `Sync` is for all of them. **`Output` is the only door.** What goes through it is true: nothing is promised that isn't on the disk yet.

What brokers say to each other is up to you. The bench only sees bytes.

### Questions and answers

| Question | Answer | It means |
|---|---|---|
| `Produce` | `Appended{Offset}` | it's on every disk that counts, and on at least `MinInSync` |
| `Fetch` | `Fetched{Records, High}` | these are final. Empty only after `Wait` |
| `Join`, `Leave` | `Joined{Generation, Partitions}` | also a sign of life |
| `Commit` | `Done` | the bookmark is moved, and it stays there |
| `Position` | `Positioned{Offset}` | not older than any confirmed bookmark |
| `Describe` | `Described{Version, Partitions}` | what this broker knows. Every broker answers |

Four errors, and each one tells the client what to do next:

| Error | Was it written? | What the client does |
|---|---|---|
| `Moved{To}` | no | asks somebody else |
| `ErrGap` | no | sends the batch before it first |
| `ErrStale` | no | joins the group again |
| `ErrMaybe`, or no answer | **nobody knows** | repeats, *with the same number* |

There's a fifth one, `OutOfRange{First}`, for records that were deleted. And there's one that's missing on purpose: "this offset is after the end". A broker can't say that. Perhaps it led until a second ago, and is now the one that's behind.

### Guarantees

With three copies and `MinInSync: 2`:

| | Guarantee | Verified by level |
|---|---|---|
| G1 | What's confirmed stays at its offset, for everybody and for ever, until it's deleted for its age. Any number of crashes, power failures of all machines at once, **and one machine lost with its disk** | `log`, `replication` |
| G2 | A reader only sees what's final | `replication` |
| G3 | If A was confirmed before B was sent, A is before B | `replication` |
| G4 | A producer that numbers its batches has each record in the log once, in its order | `producers` |
| G5 | In one generation, each partition belongs to one member. A confirmed bookmark isn't lost, and nobody from an old generation moves it | `consumers` |
| G6 | One epoch has one leader. The same version of the metadata is the same everywhere | `controller` |
| G7 | Twelve seconds after the trouble, everything works again, also with one broker less | all levels |
| G8 | Whoever waits hears of a new record soon, and nobody is told "nothing there" before their time is over | `consumers` |

**No guarantee:** that a consumer handles a record once. A member may die between the work and the bookmark. That's the consumer's half of the contract, and [Chapter 18](./18-sluice-delivery.md#the-consumers-half) is about it.

### Targets for the first half

On your own computer. Write down the machine, and whether it runs on battery.

| | Target |
|---|---|
| One broker, 100 partitions, 256 producers, 1 KB per batch | 30,000 confirmed batches per second, 99% within 30 ms |
| Start after `kill -9` with 10 GB of records | 5 s |
| From "confirmed" to a reader who's waiting | 5 ms in 99% of the cases |
| 1,000 partitions, one of three brokers dies | all have a new leader one second after the timeout |
| `kill -9` for the leader, 100 times under load | nothing missing, nothing twice |

**[Approximation]** They're set from the labs of the next chapters, with room for a network and a protocol. Real tuning comes in Part 4.

## The test bench

`projects/sluice/sluicesim` is finished. It runs one to five of your brokers in virtual time, with simulated disks and a bad network, and compares every answer with everything that anybody has been told before.

```go
func TestLog(t *testing.T) {
    sluicesim.Suite(t, "log", 200, sluice.New)
}
// ... "consumers", "controller", "replication",
// "producers", "everything"
```

| Level | Brokers | What happens |
|---|---:|---|
| `log` | 1 | a program dies in the middle of a write, power fails, `Sync` reports an error, old files are deleted |
| `consumers` | 1 | members die, hang, leave, and come back with old bookmarks |
| `controller` | 3 | brokers die, stand still, and are cut off, also in one direction only |
| `replication` | 3 | the same with records, and in every second run, one machine burns |
| `producers` | 3 | every batch is repeated until it's confirmed, while old files disappear |
| `everything` | 5 | everything |

A failure tells the end of the story:

```text
seed 1, after 6.884 s: B2 confirms P1/38 at offset 0 of
partition 0. When it was sent, somebody knew offset 60 already
   …
   6.108 s  B1 confirms P3/25 to 27 at offset 56 of partition 0
   6.112 s  B1 confirms P2/25 to 26 at offset 59 of partition 0
   6.112 s  B1 dies
   6.292 s  B1 starts
   6.849 s  B2 leads partition 0 in epoch 4, in sync: [1 3 2]
```

`P1/38` is record 38 of producer 1. B1 has confirmed up to offset 60 and died. B2 leads now, and begins at 0. So B1 was the only one that had them. That's `acks=1`, the error from [Module 14](../14-messaging/04-broker-replication.md).

Two rules make failures repeatable. Your broker takes chance only from `Config.Rand`, and it never walks through a map in Go's order. Each level runs its first seed twice and tells you if you've forgotten that.

**Why should you believe it?** A correct broker passes 1,000 runs of every level, with 86,000 crashes and 8 million confirmed records. And 39 errors were planted in it, one at a time. All are found: 23 of them in the first run, the slowest after 456.

**Why shouldn't you believe it completely?** Because I planted two more, and it hasn't found them in 4,000 runs. Both lose confirmed records. [Chapter 17](./17-sluice-replication.md#what-4000-runs-didnt-find) shows them, and the other tool that finds them in seconds.

The reference broker is in the files ending with `_test.go`. Don't open them before your own passes.

## Build guide

| Phase | Chapter | Finished when |
|---:|---|---|
| 0 | [Paper](./13-sluice-decisions.md) | design with three decisions, one page of numbers |
| 1 | [The log on one machine](./14-sluice-log.md) | `log`, a protocol, a client |
| 2 | [Consumers](./15-sluice-consumers.md) | `consumers` |
| 3 | [Controllers](./16-sluice-controllers.md) | `controller` |
| 4 | [Replication](./17-sluice-replication.md) | `replication` |
| 5 | [Delivery](./18-sluice-delivery.md) | `producers`, `everything` |
| 6 | [Performance](./19-sluice-performance.md) | a table of measured steps |
| 7 | [Chaos](./20-sluice-chaos.md) | nine kinds of accidents, five errors of your own found |
| 8 | [Operation](./21-sluice-operation.md) and [upgrades](./22-sluice-upgrades.md) | everybody restarted under load, forward and back |
| 9 | [The application](./23-sluice-application.md) | a view that can be calculated again |
| 10 | [Looking back](./24-sluice-defense.md) | the defense |

**Don't jump over phase 2.** It's tempting to go directly to replication, because that's the famous part. But with consumers, you have a system that you can *use* after the second phase: one broker, one client, real programs on it. Everything after that is an improvement of something that works. That's the [thin version first](./01-documents-that-help.md#the-order-of-the-work), again.

**How long?** I can't tell you honestly. It depends on how much of P2.2 and P3.2 you can take over. So measure it: write down before each phase how many evenings you expect, and compare. The list of your five errors belongs in `LOOKING-BACK.md`.

## Testing

- `go test -race -timeout 30m ./...`, each level with 200 seeds per change, and 5,000 before you call a phase finished. (Go's normal limit is 10 minutes, and the tests of the bench alone need 11 with the race detector.)
- **Planted errors of your own**, two per phase. If the bench doesn't find one of them, find out why before you go on.
- **Property tests for the formats** ([Module 18](../18-testing/05-properties-and-models.md)): what's encoded can be decoded, and any bytes at all lead to an error and not to a panic. That's a fuzz test, both for files and for the wire.
- **Real processes.** The bench knows nothing about your loop, your sockets and your client. Three processes, a producer that numbers its records, and `kill -9` in a loop. `sluice check` reads everything at the end and compares.

## Definition of done, first half

- [ ] `DESIGN.md` with the table G1 to G8, and a named test for each line
- [ ] At least six decision records, one of them about something that you decided differently from this book
- [ ] All six levels with 5,000 seeds, all with `-race`
- [ ] Three real processes survive 100 times `kill -9`, and your own checker agrees
- [ ] The table of targets in `REPORT.md`, with a prediction for each line
- [ ] Fuzz tests for the file format and for the protocol, one hour each
- [ ] The six numbers can be asked for at any moment, for each partition: `sluice describe`
- [ ] You can draw the [18 steps](./17-sluice-replication.md#what-4000-runs-didnt-find) on a piece of paper, without looking

## Extensions

- **`acks=1` and `acks=0`**, per request. What does the bench say, and which of the guarantees would you have to write differently?
- **New brokers.** Move a partition to another machine while it's being written to. Your list of copies becomes a part of the metadata that changes, and [Module 13](../13-consensus-and-coordination/05-raft-snapshots-and-membership.md) told you why that's dangerous.
- **Without a `Sync` before confirming**, as Kafka does it. Then a broker that comes back after a power failure can't be believed. What does it have to do before it may be on the list again?
- **Read from the nearest copy.** What may a follower show, and how does it know?

## Interview perspective

This is the project for "tell me about something you've built". Don't begin with features. Begin with the six numbers, and draw them on one line: start, bookmark, high watermark, end. Then take the question from the top of this page and answer it: the reader sees nothing new, because the high watermark counts disks, and the old leader can't move it any more, because nobody asks in its epoch. If somebody then says "and how do you know that it's right?", you have the best answer of all: "The simulator was green, and it was wrong in two places. Let me show you."

## Further reading

- [Kafka: Design](https://kafka.apache.org/44/design/design/) (type: documentation). Sections 4.6 and 4.7. Read them before phase 0, and again after phase 5. The second time, you'll disagree with something.
- Martin Kleppmann, [Using logs to build a solid data infrastructure](https://martin.kleppmann.com/2015/05/27/logs-for-data-infrastructure.html) (type: talk with a transcript). Why the same simple structure is inside databases, Raft and Kafka. An hour, and good for a phase in which nothing works.
- [KIP-500: Replace ZooKeeper with a Self-Managed Metadata Quorum](https://cwiki.apache.org/confluence/display/KAFKA/KIP-500%3A+Replace+ZooKeeper+with+a+Self-Managed+Metadata+Quorum) (type: design document). The step from an outside service to controllers of its own. You begin where Kafka arrived after ten years.
