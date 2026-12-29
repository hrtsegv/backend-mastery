---
title: "Project P3.1 · Replicated KV store with a linearizability checker"
sidebar_label: "Project: Replicated KV store"
description: "A store with one leader and two followers that can confirm writes in three ways and answer reads in four, a failover, and a test bench that breaks the network and proves for every combination what it guarantees, and what it doesn't."
---

# Project P3.1 · Replicated KV store with a linearizability checker

**Module:** 12 · Replication & Consistency · **Level:** 3 · **Builds on:** P2.3, P2.6 · **Code:** `projects/replkv/`

## Why are we building this?

You could write "supports asynchronous, synchronous and quorum replication" into a README in an afternoon. This project is about the sentence that comes after it: *"... and this is what you can lose with each of them, here is the test."*

You build a small replicated store **and** the machine that refutes your claims about it. Half of the work goes into the test bench. That is intentional: it stays with you for Raft (P3.2), and it finds errors there that no review would find.

## What concepts does it teach?

- **The log as the center**: one leader orders, everybody applies the same ([Chapter 2](./02-topologies-and-failover.md)).
- **W + F > N** as the connection between confirming and failing over, and the newest term instead of the longest log ([Chapter 9](./09-leader-election-without-consensus.md)).
- **Models as tests**: a history, a checker, and an unknown outcome that stays open ([Chapter 5](./05-linearizability.md)).
- **Sessions with positions** ([Chapter 3](./03-lag-and-session-guarantees.md)).
- **Fencing** of a leader that doesn't know that it has been replaced ([Module 11](../11-distributed-foundations/08-partitions-and-split-brain.md)).
- **Demonstrating errors on purpose**: a guarantee is only interesting if you can show the setting in which it fails.

## What are we deliberately NOT implementing?

- **Consensus.** The followers don't elect anybody. A small *controller* decides who leads. It is a single point of failure, and it is allowed to be one. P3.2 replaces it.
- **Changing the members.** There are always three (or five) nodes.
- **Partitioning.** One log. (P2.5 has shown how to divide keys.)
- **Conflict resolution and several leaders.**
- **Your own storage engine.** Use `minikv` from P2.3. If it isn't finished yet, begin with a map and a file, behind the same interface.

## What assumptions are we making?

- Nodes crash and come back **with their disk**. What was confirmed as written to disk is there.
- Messages get lost, are delayed, duplicated and reordered. Connections break in one direction.
- Nodes stand still for any length of time and continue as if nothing had happened.
- Nobody lies.
- The controller is alone and has a reliable disk. (Write down what happens if this isn't true.)

## What would break at larger scale?

- **The leader sends everything to everybody.** With 1 kB per write, 50,000 writes per second and two followers, that is 100 MB/s.
- **One log** means one order for keys that have nothing to do with each other. From some size on, there have to be many small groups.
- **A follower that was away for long** needs a snapshot instead of the log.
- **The controller** decides for one group. With 10,000 groups, it needs more than a loop.

## How could we evolve it?

- **P3.2** replaces the controller with elections. The log, the test bench and the checker stay.
- [**P3.6**](../18-testing/13-project-simulation-harness.md) makes the test bench deterministic.
- The [capstone](../22-advanced-projects/17-sluice-replication.md) uses the same mechanism for each partition, with a list of copies that gets shorter and longer.

---

## Specification

### Interface

```go
// Package replkv is a key-value store on several nodes. What a confirmed write or a read
// guarantees depends on the modes. The table in README.md is part of the contract.
package replkv

type WriteMode int

const (
    LeaderOnly WriteMode = iota // confirmed when the leader has it on disk
    OneFollower                 // ... and one follower
    AllFollowers                // ... and all followers
)

type ReadMode int

const (
    AnyNode      ReadMode = iota // whatever the node has
    AtPosition                   // the node has at least the client's position
    Leader                       // the leader, without asking anybody
    LeaderChecked                // the leader, after a majority confirmed its term
)

// Position is a place in the log. It includes the term, because the same index can
// exist in two histories.
type Position struct{ Term, Index uint64 }

type Client struct{ /* knows all nodes and carries a position */ }

func (c *Client) Put(ctx context.Context, key, value []byte) error
func (c *Client) Get(ctx context.Context, key []byte, mode ReadMode) (
    value []byte, found bool, err error)
// CompareAndSet is evaluated by the leader, in the order of the log.
func (c *Client) CompareAndSet(ctx context.Context, key, old, new []byte) (
    swapped bool, err error)

// ErrUnknown means: it may have happened, or may still happen. Never return anything
// else after a timeout or a broken connection.
var ErrUnknown = errors.New("replkv: outcome unknown")
// ErrNotLeader and ErrRefused mean: it has certainly not happened.
```

The difference between `ErrUnknown` and the other two is the most important part of this interface. The checker depends on it, and so does every user.

### The log

| Rule | Reason |
|---|---|
| Each entry has a term, an index and an operation with the ID of the client request | terms recognize old leaders, IDs recognize repetitions |
| The leader sends entries together with the position of the entry *before* them. A follower accepts only if it has exactly this one | otherwise, there are gaps or two mixed histories |
| If the follower has another entry at this place, it discards it and everything after it | the branch of an old leader |
| A follower refuses messages with a smaller term than the highest one it has seen, and stores this number on disk | fencing |
| An entry is applied to `minikv` only when it is confirmed. The applied position is stored in the *same* batch | after a crash, nothing is applied twice |

### The failover

The controller gets a list of living nodes from P2.6. This list is only a *hint*. When the leader seems to be gone:

1. Increase the term, and store it on disk **first**.
2. Ask the nodes for the position of their last entry. Each node that answers promises not to accept a smaller term any more.
3. Wait for as many answers as the write mode requires: W + F > N. Not enough answers: **wait, don't guess.**
4. Choose the newest: the highest term in the last entry, then the highest index.
5. Inform the new leader. It first writes an empty entry with its own term, and confirms nothing until this one is replicated.

### Guarantees

| Combination | Claim | Proved or disproved by |
|---|---|---|
| `LeaderOnly` + failover | confirmed writes **can be lost** | `TestLeaderOnly_LosesConfirmedWrites` must *find* a loss |
| `OneFollower` + failover that asks both | no confirmed write is lost | `TestOneFollower_KeepsConfirmedWrites` (1,000 seeds) |
| `OneFollower` + failover that asks only one | confirmed writes **can be lost** | `TestPromoteFirst_LosesConfirmedWrites` |
| `OneFollower` + `AnyNode` | not linearizable, not even reading your own writes | `TestAnyNode_StaleReads` |
| `OneFollower` + `AtPosition` | the four session guarantees | `TestAtPosition_Sessions` |
| `OneFollower` + `Leader` | linearizable, **except** when an old leader doesn't know that it has been replaced | `TestOldLeader_ServesStaleReads` must find it |
| `OneFollower` + `LeaderChecked` | linearizable | `TestLinearizable` (1,000 seeds with all faults) |
| Any combination, repeated requests | one ID takes effect once | `TestRetriesTakeEffectOnce` |
| Any combination | after the faults end, all nodes have the same content | `TestConverges` |

Four of these nine tests have to *find an error*. A test bench that finds nothing with a wrong configuration isn't good enough for the right one either.

**No guarantee:** progress. If too few nodes answer, writes and reads wait or fail.

## Design

**One goroutine per node owns the state.** Requests, messages from others, finished disk operations and timers are events for it. This makes the behavior reproducible, and it is a condition for P3.6.

**Pull or push?** The leader can send, or the followers can ask ("give me everything after 5,017"). With pull, a follower that comes back needs no special treatment, because its question contains its position. With push, the delay is smaller. Decide, and write the reason into `DESIGN.md`.

**Group the writes.** While a disk write is running, collect the next ones and write them together, as in [P2.2](../07-storage-engines/11-project-wal.md). Do the same with messages to followers.

**Reads at the leader.** `LeaderChecked` remembers the current confirmed position, asks a majority "am I still the leader of term 7?", waits until the position is applied, and then answers. One question can be used for all reads that are waiting at this moment.

**Network and clock are interfaces.** The tests pass in a network that they control. If you only add this later, you will rewrite half of it.

```mermaid
flowchart LR
    C[Clients of the test] -- Put, Get --> N[Faulty network]
    N <--> A[Node A, leader]
    N <--> B[Node B]
    N <--> D[Node C]
    K[Controller] <--> N
    C -- start, end, result --> H[(History)]
    H --> P[Porcupine]
    X[Fault generator<br/>with a seed] --> N
```

## Build guide

1. **The checker first.** A model for `Put`, `Get` and `CompareAndSet`, and a recorder with one clock. Test it with a map and a mutex (must pass) and with a map that sometimes returns old values (must fail). `linlab` shows the treatment of unknown outcomes.
2. **One node**, with the network interface, on `minikv`. The checker runs with it.
3. **Replication with `LeaderOnly`.** The follower with its three rules. `TestConverges` with loss, repetition and changed order.
4. **Write modes.** Measure the latency of all three.
5. **The controller and the failover**, first wrong: "take the first one that answers". Let the test find the loss. Then correctly.
6. **Read modes.** `AnyNode` and `Leader`, both with a test that finds their weakness. For `Leader`: cut the old leader off from the controller and the followers, but not from one client.
7. **Positions and `LeaderChecked`.**
8. **All faults together**, 1,000 seeds, for several hours.

## Testing

- **Few keys, many clients.** Five clients on two keys. Change the keys after 200 operations.
- **Faults with a seed:** loss, delay, repetition, one direction, isolated node, a node that stands still, a crash with a restart from the disk. Print the seed for each failure.
- **At the end of each run:** remove all faults, wait, read each key with `LeaderChecked`, and append these reads to the history. Otherwise you don't notice lost writes that nobody read again.
- **Make the smallest example.** When the checker complains, remove operations as long as it still does. `jepsenlab` contains a simple function for this. `porcupine.Visualize` draws the result.
- **A mutation for each rule.** Remove the check of the previous entry, the storing of the term, the comparison by term. At least one test must fail each time.

## Measurement

1. **Latency and throughput** of the three write modes with 1, 16 and 128 clients, once with a follower that pauses for 500 ms every 10 seconds. Compare the *shape* with `failoverlab`.
2. **Lost writes** after 200 failovers with `LeaderOnly`, under full load. Predict the number from the lag.
3. **The duration of an outage** during a failover: from the last answer of the old leader to the first one of the new. Which part is the detection (P2.6)?
4. **Reads per second** for the four modes, and the share of old answers with `AnyNode`.

## Definition of done

- [ ] All nine tests exist and pass, including the four that have to find an error
- [ ] 1,000 seeds without an objection for `OneFollower` + `LeaderChecked`, with all faults
- [ ] Every mutation from the list is found
- [ ] `go test -race ./...` passes
- [ ] The README has the table of guarantees, and a user can choose a mode with it
- [ ] `DESIGN.md` answers: why does the new leader begin with an empty entry? What happens if the controller stands still for a minute? Which assumption about the disk is necessary?
- [ ] `REPORT.md` contains the smallest history found for each wrong combination, with an explanation in two sentences

## Extensions

- **Leases for reads.** The leader may answer for 2 seconds without asking. Which assumption about clocks do you need? Write a test that violates it.
- **A register without a leader**, with W and R as in [Chapter 7](./07-quorums.md): with and without writing back. Use the same checker.
- **Snapshots** for followers that were away for too long.
- **Checking transactions.** [Elle](https://github.com/jepsen-io/elle) finds isolation errors in histories. How would a history for `minikv` batches have to look?

## Interview perspective

"Tell me about a system whose correctness you had to prove." With this project, you can say: I built a store, I claimed nine things about it, and for four of them my test had to find the counterexample. Then show the smallest history of the old leader that still answers. You will be asked why you didn't simply use etcd. In production, you would. You built this to know which question to ask etcd.

## Further reading

- [Porcupine](https://github.com/anishathalye/porcupine) — Anish Athalye (type: code). The tests contain models for registers, key-value stores and etcd.
- [Jepsen analyses](https://jepsen.io/analyses) — Kyle Kingsbury (type: reports). Read one about a system that you know, and copy the structure for your report.
- [Raft](https://raft.github.io/raft.pdf) — Ongaro, Ousterhout, 2014 (type: paper). Section 5.3 contains the rules for the log that you use here.
