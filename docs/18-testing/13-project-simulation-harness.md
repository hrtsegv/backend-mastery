---
title: "Project P3.6 · Deterministic simulation harness"
sidebar_label: "Project: Simulation harness"
description: "One world from one seed: network, disk and clock are simulated, and your own Raft, WAL and minikv run in it. It has to find ten planted errors before you believe it, shorten each find to a few events, and repeat it exactly. Expect it to find real ones, too."
---

# Project P3.6 · Deterministic simulation harness

**Module:** 18 · Testing & Verification · **Level:** 3 · **Builds on:** P3.2 (Raft), P2.3 (`minikv`) with P2.2 (WAL); P3.1 for the histories · **Code:** `projects/sim`

## Why are we building this?

Your storage engine has tests with crashes, and your Raft has passed six levels in a simulator that was already there. But each of them was tested *alone*. The Raft wrote to a disk made of a Go slice, and the storage engine never had a network.

In a real node, both are together, and that's where the unanswered questions are. What does your Raft do if `fsync` takes 800 ms? What if the last record in the WAL is half written and it contained the vote? What if a node comes back with an older state than the one it had confirmed?

You're building the tool that asks such questions, thousands of times per second, each one repeatable. **It'll find errors in your own projects, and repairing them is part of the project.**

## What concepts does it teach?

- **Determinism as a property that you build**, and that's tested itself
- **Models of faults:** what can a network do, what can a disk do, and what have you left out?
- **Rules instead of examples**, at every moment and after the trouble
- **Plans as data**, so that a find can be shortened and kept
- **Trust in a tool:** a test tool that has never found anything is an assertion

## What are we deliberately NOT implementing?

- **No own runtime, and no real goroutines in the core.** What runs in the simulator is a state machine: messages in, outputs out. The [Raft interface](../13-consensus-and-coordination/13-project-raft.md#the-interface) already has this form.
- **No measuring of speed.** Time is simulated ([Chapter 9](./09-a-world-from-one-seed.md#what-a-simulator-cant-show)).
- **No malicious nodes.** They crash, forget what wasn't synced, and are slow. They don't lie.
- **No general framework.** It has two users, your Raft and your storage engine. Build what these two need.

## What assumptions are we making?

- P2.2 and P2.3 access files through a small interface, or you'll rebuild them so that they do. That's the largest piece of preparation.
- Everything that a node does happens in one goroutine, as a reaction to an event.
- A run is short (seconds of simulated time, a few hundred events). You get depth from many runs, not from long ones.

## What would break at larger scale?

- **The number of possible stories.** Five nodes, compaction, snapshots and membership changes: chance alone won't find the rare combination any more. Then you need targets: count which states were reached, and prefer seeds that reach new ones.
- **Every library in the core** has to be deterministic as well. With each dependency, this becomes harder. That's why FoundationDB has hardly any.
- **The computing time.** 10,000 seeds per change are minutes. TigerBeetle runs its simulator on 1,024 cores, day and night.

## How could we evolve it?

- [Module 22](../22-advanced-projects/index.md): the broker of the capstone is written for this harness from its first day.
- A search led by coverage: the plan as bytes, and Go's fuzzer changes them ([Chapter 6](./06-fuzzing.md#fuzzing-or-properties)).
- The same plans against real processes, with a proxy, as a check for the model.

---

## Specification

### The world

```go
// Everything that happens, happens in Run, one event after the other.
type World struct{ /* … */ }

func New(p Plan) *World
func (w *World) Now() time.Duration
func (w *World) After(d time.Duration, f func())
func (w *World) Run(until time.Duration)
func (w *World) Rand(owner string) *rand.Rand // a row of its own
func (w *World) Trace(format string, args ...any)
func (w *World) Hash() uint64                 // of the whole trace
```

`Rand(owner)` is there on purpose. If all parts of the world share one row of random numbers, then leaving out one event changes everything after it, and shortening doesn't work ([Chapter 10](./10-judging-histories.md#shortening-needs-a-plan)).

### The plan

```go
// A plan is data: it can be printed, shortened, stored, repeated.
type Plan struct {
	Seed   uint64
	Nodes  int
	Events []Event // operations and faults, each with a time
}
```

### Faults

Everything in this table has to be possible, on its own and combined:

| Where | Faults |
|---|---|
| Network | delay, loss, **twice**, overtaking, cut off in one or in both directions |
| Disk | power failure with parts left over, `Sync` reports an error, **stands still** for a time, a byte is wrong when it's read, full |
| Node | crash with restart, pause, a clock that runs 10% too fast |
| Client | gives up and repeats |

Which of them occur in a run is chosen *per run* (swarm, [Chapter 9](./09-a-world-from-one-seed.md#faults-hide-faults)).

### Guarantees

About the harness itself:

| Guarantee | Verified by |
|---|---|
| The same plan gives the same trace | 1,000 plans, each run twice, `Hash` compared |
| … also in another process, and on another computer | the hash of 10 plans is stored in a test |
| It notices errors | ten planted ones, table below |
| A shortened plan violates the *same* rule | comparison of the rule in each step of shortening |

About the systems in it:

| System | At every moment | When it's calm |
|---|---|---|
| WAL + `minikv` | what was confirmed is there after a restart; an unanswered call: both are allowed | it starts, and accepts writes |
| Raft + WAL + `minikv` | the [rules from P3.2](../13-consensus-and-coordination/13-project-raft.md#guarantees); a node that restarts knows its term and its vote | one leader within 20 s; all nodes have the same state |
| The store for its clients | the history is linearizable (Porcupine, or the fast check) | every call gets an answer |

**A damaged record is a special case.** What a node *should* do if a synced record is wrong is your decision, and it has to be in `DESIGN.md`. "Doesn't start and says why" is allowed. "Starts, and has quietly forgotten a vote" isn't.

### Ten planted errors

Without this table, the project isn't finished. For each error, note the number of seeds until it's found (median of 11 searches):

| | Planted error | In |
|---|---|---|
| 1 | no `Sync` before the answer | WAL |
| 2 | no sync of the directory after a new file | WAL |
| 3 | half a record at the end isn't cut off | WAL |
| 4 | after a failed `Sync`, it goes on | WAL |
| 5 | compaction forgets deletions too early | `minikv` |
| 6 | the vote is sent before it's on the disk | Raft |
| 7 | after a restart, the term is one too old | Raft |
| 8 | a leader answers reads without asking the others | Raft |
| 9 | a repeated command is executed twice | sessions |
| 10 | one of your own: an error that you've really made | |

If one isn't found with 10,000 seeds, the *harness* has an error: a fault that never occurs, a rule that's too weak, or a state that's never reached. Finding out which one is the most instructive part of the project.

## Design

```mermaid
flowchart TB
    P["Plan (data)"] --> W["World: events, clock, random rows"]
    W --> N["Network"]
    W --> D["Disk per node"]
    W --> C["Clients"]
    N --> R["Node: Raft → WAL → minikv"]
    D --> R
    C --> N
    R --> I["Rules at every moment"]
    C --> H["History"]
    H --> K["Checker"]
    I --> S["Shorten the plan"]
    K --> S
    S --> T["testdata/plans: regression tests"]
```

**The disk needs time.** In the lab, `Sync` returns at once. Here, `Sync` takes simulated time, and the node mustn't answer in the meantime. The easiest way is the one that your Raft interface already has: the node returns "write this", and the world tells it later that it's finished. So a disk that stands still is simply an event that comes late.

**What about code that calls `Sync()` and waits?** `minikv` is probably written like this. Two ways: let it run to completion within *one* event, and charge the time afterwards (simple, but nothing can happen in between), or split it into steps. Start with the first one. Write down what you can't find this way.

**Where do background jobs run?** Flush and compaction must not have goroutines of their own in the simulator. Give the store a method `Work()` that does one piece and returns, and let the world decide when it's called. In production, a goroutine calls it in a loop.

**What belongs in the trace?** Everything that you need in order to understand a story, and nothing that changes between two runs: no addresses, no real time, no map printed in random order.

## Build guide

### Milestone 1: the world, and the proof that it's deterministic

`World` with a toy: three nodes that send each other numbers. Write the hash test *first*. Then build in a loop over a map, and see it turn red. This test will save you a dozen times.

### Milestone 2: the disk, with the WAL

Take [`internal/disk`](./08-crash-at-every-write.md#a-disk-that-forgets) from the labs as an example, write your own, and compare afterwards. Put your WAL (P2.2) onto it. Every crash point for 100 sequences, then a second crash. Plant errors 1 to 4.

### Milestone 3: `minikv` against a map

The [model test](./05-properties-and-models.md), now with crashes. Set the limits low: memtable of 256 bytes, tables of 1 KB. Count how many compactions, levels and snapshots a run really contains. Plant error 5.

### Milestone 4: the network, with Raft in memory

First with your old disk made of a slice, so that you only change one thing. All the levels from P3.2 have to pass here as well. Then the new faults: messages that arrive twice, and the clock that's too fast.

### Milestone 5: everything together

Raft on the WAL on the simulated disk. Now what neither of the two tests could see: the slow disk, the half vote, the snapshot that's written while the power fails. Errors 6 and 7. **Plan the most time for this milestone.** This is where real errors turn up.

### Milestone 6: clients and histories

Clients with a timeout and repetition, sessions, a history per key, a checker. An open answer stays open. Errors 8 and 9.

### Milestone 7: shorten and keep

Leave out events, first halves, then single ones, then shorten the durations of faults. Same rule violated? Then keep it. Print the trace of the shortest plan as text. Store it in `testdata/plans`, and let `go test` run all the stored ones.

### Milestone 8: into CI

Stored plans and 1,000 fixed seeds with every change (under a minute), new seeds all night. If a night finds something, it reports the shortened plan, and not the seed alone.

## Testing

- **The harness has tests, too.** Does a message really get lost if the loss is 100%? Does a cut in one direction let the other one through? Does a crash forget exactly what wasn't synced?
- **An unchanged version has to be green** for 100,000 seeds. A single false alarm costs more trust than ten finds create.
- **Compare it with reality once.** Take three shortened plans, and carry them out against real processes, with a proxy and `kill`. Does the same thing happen? If not, what does the model get wrong?

## Measurement

`REPORT.md` contains:

1. The table of the ten errors: seeds and seconds until found, events before and after shortening.
2. Simulated time per second of computing time, for one node and for five.
3. How often each fault occurred in 10,000 runs, and how often each interesting state was reached (leader change with an open write, compaction during a snapshot, …).
4. Swarm against "everything, strong": which of the ten errors does each of them find faster?
5. **The real errors that it found in your projects**, each as a story in at most eight lines, with the repair.

## Definition of done

- [ ] 1,000 plans give the same hash twice, and the test for that has been red once, on purpose
- [ ] All faults in the table exist, and a counter proves that each one occurs
- [ ] Your WAL and `minikv` pass 10,000 seeds with crashes at arbitrary points
- [ ] Your Raft on your WAL passes 10,000 seeds with everything
- [ ] All ten planted errors are found, or `REPORT.md` explains exactly why not
- [ ] Each find is shortened to at most 15 events and stored as a plan
- [ ] An error that was repaired has a stored plan which was red before the repair
- [ ] `DESIGN.md` lists what the world *can't* do, with at least five entries
- [ ] `go test ./...` needs less than a minute; the long search has a flag of its own

## Extensions

- **Change the members** of the Raft group during a run ([Module 13](../13-consensus-and-coordination/05-raft-snapshots-and-membership.md)).
- **P3.3 or P2.7 in the same world.** A lock service whose clients stand still; a job queue whose workers crash.
- **Search instead of chance.** Prefer plans that reached a new state, and change these. Compare the ten errors.
- **Two versions at once.** Half of the nodes run the version of last month, and one after the other is updated.

## Interview perspective

"I've built a simulator for my own Raft" is a sentence that nobody doesn't ask about. Have one story ready: what did it find, how long was the shortened plan, and why would no other test have found it? Then the honest part: what can your world not do, and which error got past it for that reason? Whoever only tells the first half sounds like an advertisement.

## Further reading

- [FoundationDB: A Distributed Unbundled Transactional Key Value Store](https://www.foundationdb.org/files/fdb-paper.pdf) (type: paper). Section 4: the model for this project, including its limits.
- [TigerBeetle: Safety](https://docs.tigerbeetle.com/concepts/safety/) (type: documentation). What a young database checks in its simulator, and why it needs damaged disks for that.
- [Protocol-Aware Recovery for Consensus-Based Storage](https://www.usenix.org/conference/fast18/presentation/alagappan) — Alagappan et al., FAST 2018 (type: paper). What a Raft node may do if a record on its disk is damaged. Read it before you decide this in `DESIGN.md`.
