---
title: "Project P3.2 · Raft"
sidebar_label: "Project: Raft"
description: "Your own Raft with pre-vote, persistence, snapshots and ReadIndex, as a state machine without clocks and sockets. A simulator with six levels loses messages, crashes servers in the middle of a write, and names the seed of each error."
---

# Project P3.2 · Raft

**Module:** 13 · Consensus & Coordination · **Level:** 3 · **Builds on:** P3.1, P2.2, P2.3 · **Code:** `projects/raft/`

## Why are we building this?

A first Raft is a few hundred lines of Go. It elects a leader, copies a log, and passes every test that you think of. Then it will lose data in a sequence of eight events that you haven't thought of.

This project is about the way from the first version to one that you trust. For this, there is a simulator that thinks of the sequences for you. It is already there. The Raft isn't.

After this project, you'll read the source code of etcd as if a colleague had written it.

## What concepts does it teach?

- **The protocol**, completely: [elections and replication](./03-raft-elections-and-replication.md), [safety](./04-raft-safety.md), [snapshots](./05-raft-snapshots-and-membership.md), [reads](./06-raft-clients-and-reads.md).
- **A state machine without a world**: no goroutines, no clock, no files. Input goes in, instructions come out.
- **The order of disk, network and application**, as part of an interface.
- **Checks for rules instead of checks for damage.** A broken rule is visible long before something gets lost.
- **Reproducing an error that occurs once in 500 runs**, and finding it.

## What are we deliberately NOT implementing?

- **Changing the members.** The servers are fixed. Chapter 5 shows how much of a subject of its own this is. It is the first extension.
- **Several groups** in one process.
- **Lease reads.** ReadIndex is enough.
- **Performance** beyond batches. First correct.
- **Protection against servers that lie.**

## What assumptions are we making?

- A server that comes back has its disk. What `fsync` has confirmed is there.
- Records that weren't confirmed may be missing, always from the end. (P2.2 takes care that this is true.)
- Messages can get lost, be repeated, overtake each other, and arrive in a later life of the server.
- No assumption about time is needed for safety. If the simulator finds an error, no timeout is the remedy.

## What would break at larger scale?

- **One log, one leader**: the limit is what one server can write and send.
- **Snapshots as one piece of memory** end at some hundred megabytes. After that, they have to be sent in parts.
- **A tick per group**: with 10,000 groups, most of the CPU time goes into silence.

## How could we evolve it?

- **P3.3** puts a lock service on top, **P3.4** a scheduler.
- [**P3.6**](../18-testing/13-project-simulation-harness.md) in Module 18 extends the simulator: damaged records, disks that stand still, histories checked with Porcupine.
- The [capstone](../00-orientation/05-capstone.md) uses it for its metadata, or for each partition.

---

## Specification

### The interface

It is in `projects/raft/raftsim/raftsim.go`, and that file is part of the specification. The core:

```go
type Node interface {
    Tick()                                  // one unit of time has passed
    Step(from int, message []byte)          // from another server
    Propose(command []byte) bool            // false: I'm not the leader
    Read(id uint64) bool                    // for a linearizable read
    Compact(index uint64, state []byte)     // the log may be cut off here

    Output() Output                         // what should happen now
    Status() Status                         // for the checks
    Term(index uint64) uint64
}

type Output struct {
    Checkpoint []byte      // 1. disk: replaces everything
    Records    [][]byte    //    disk: is appended
    Messages   []Message   // 2. network, only after the disk
    Restore    *Snapshot   // 3. state machine
    Committed  []Entry
    Reads      []ReadIndex // 4. answers
}
```

You write `func New(cfg raftsim.Config) raftsim.Node`. After a restart, `cfg.Disk` contains the records that have survived.

Three things are decided by this interface:

- **You can't send before the disk has finished.** The order is in the structure. What you *can* do wrong is to forget a record.
- **You have no clock.** Time is `Tick`. A test runs 20 seconds in a few milliseconds.
- **You have no random numbers of your own.** Use `cfg.Rand`, or no error can be repeated.

### Guarantees

| Guarantee | Condition | Verified by |
|---|---|---|
| At most one leader per term | always | election safety |
| No two servers apply different commands at one index | always | state machine safety |
| Every later leader has all committed entries | always | leader completeness, on every election |
| A leader commits only entries of its own term by counting | always | directly, on every step of the commit index |
| Same index and term, same log up to there | always | log matching, every half second |
| A follower only cuts off what contradicts the leader | always | directly, on every step |
| A server doesn't forget a term, a vote or an entry that others may rely on | always | directly, on every restart |
| A read returns the state of the last confirmed command, or a newer one | always | level `reads` |
| All servers have the same state, and commands get confirmed again | within 20 s after the end of all trouble | at the end of each run |

The fourth line deserves attention. The damage from [Figure 8](./04-raft-safety.md#the-trap-figure-8) needs eight steps in exactly the right order. In 100,000 random runs of the model, it didn't occur once. So the simulator doesn't wait for the damage. It checks the *rule*, each time the commit index moves.

The line about forgetting has the same history. While the simulator was being built, a vote that wasn't stored led to two leaders in only **1 of 1,500** runs. With crashes during elections, on purpose, it was 7 of 1,500. With a comparison directly after the restart, it is found in the **first** run. If you write tests of your own, ask first: which rule can I observe, instead of its consequences?

**No guarantee:** progress without a majority, and a certain duration for anything.

## Design

**One type, one goroutine, no locks.** `Node` is never called twice at the same time. In production, one goroutine reads from a channel for ticks, messages and proposals, calls the node, and carries out the output. The simulator does the same in virtual time. Your code doesn't notice the difference.

**The log has an offset.** After a snapshot, index 5,017 is at position 16. Write a small type `log` with `term(i)`, `slice(from, to)`, `append`, `cut` and `compact`, and test it on its own. Arithmetic with indexes is the most boring source of errors in a Raft, and a rich one.

**What goes to disk?** Term, vote and entries, as separate records. If you write the commit index too (you don't have to), it must not be larger than the log after a crash in the middle of a write. So think about the order of the records.

**When do you send?** Simple and slow: with each heartbeat. Better: immediately after a proposal, one message at a time per follower, with everything that has accumulated. That gives you batches for free. Several messages at once are an extension.

**Messages carry everything.** The answer to an append contains the index up to which the follower agrees. So a repeated or late answer does no harm. `matchIndex = max(matchIndex, reply.index)`, never less.

```mermaid
flowchart LR
    T[Ticks] --> L
    N[Messages] --> L
    C[Proposals, reads] --> L
    L["one goroutine:<br/>calls Node, asks for Output"] --> W["1. WAL (P2.2), fsync"]
    W --> S["2. send messages"]
    S --> A["3. apply to minikv"]
    A --> R["4. answer clients and reads"]
    R --> L
```

## Build guide

Each level is a set of random runs. Don't go on before one passes with 1,000 seeds.

1. **`log`**, with unit tests. No Raft yet.
2. **Level `elections`.** Three roles, terms, votes, random timeouts. Servers stand still, and commands are rare. The empty entry at the beginning of a term belongs here.
3. **Level `replication`.** AppendEntries with the check of the entry before, going back after a refusal, the commit index. Messages get lost, are repeated, overtake each other. Add pre-vote here, and watch how the number of leaders falls.
4. **Level `crashes`.** Records, and reading them at the start. A crash can happen in the middle of a write.
5. **Level `reads`.** ReadIndex: remember the commit index, confirm the leadership *afterwards*, wait until it is applied. No answer before the first entry of the own term is committed.
6. **Level `snapshots`.** `Compact`, sending a snapshot to a follower that is too far behind, and the checkpoint. A snapshot that arrives late must not replace anything newer, neither the state nor the entries after it.
7. **Level `everything`.** Five servers, 10,000 seeds, over lunch.
8. **Out into the world.** The goroutine from the picture, TCP between processes, `wal` and `minikv`. Sessions for clients, so that a repeated command counts once ([Chapter 12](./12-exactly-once-effects.md)).

### When a run fails

The message contains the seed, the time, the violated rule, and the last 40 events. `raftsim.Run` with this seed repeats it exactly. Then:

- Add a log line to your node, only for this seed. You can print everything, because time stands still.
- Go back from the violation: *which server believed something wrong first?*
- Write down the sequence in five lines before you change the code. If you can't do it, you haven't found the reason yet.
- Then ask: which rule in Figure 2 of the paper have I broken? It is almost always one of them.

## Testing

- **The simulator is tested itself.** etcd's library has to pass all six levels. With errors around it, it has to fail: a vote that isn't stored, entries that aren't stored, messages that leave before the disk has finished, a leader that answers reads at once. It also finds the [lease mode of the library](./06-raft-clients-and-reads.md#the-librarys-lease-mode).
- **It has found an error that nobody had planned.** A second, small Raft was written to test it. In 1 of 100 runs of level `snapshots`, one server stayed behind forever. A snapshot had arrived late, and the server had thrown away its whole log for it, including an entry after the snapshot that it had already confirmed. Figure 13 of the paper has a rule for this. It is easy to overlook.
- **It doesn't find everything.** With that second Raft, "commit up to the end of the own log" was never found in 720 runs, and "count answers from an earlier term" once. Whether an error shows depends on how *your* leader sends. That is why there are mutations.
- **Mutations.** Take your finished version and break one rule after the other: the nine from [Chapter 4](./04-raft-safety.md#leave-out-one-rule). Write down how many seeds the simulator needs for each. If it doesn't find one with 10,000 seeds, write a directed test for it.
- **Look at the report.** "200 runs: 210 leaders" for `everything` would mean that almost nothing happened. etcd's library had about 13 leaders and 115 crashes per run there.
- **A real cluster** as a last step: three processes, `kill -9`, and the checker from P3.1.

## Measurement

1. **Time without a leader** after a crash, 500 runs in the simulator. Compare the distribution with [Chapter 3](./03-raft-elections-and-replication.md#how-long-is-nobody-there). Which part is the timeout?
2. **Throughput** of three real processes on one machine, with 1, 10, 100 and 1,000 clients, and the number of commands per `fsync`.
3. **The same with etcd** (`etcdlab`). What factor is between you and etcd, and where does it come from? Use a profile, not a guess.
4. **A new server** with an empty disk and 1 GB of state: time until it has caught up, and what the clients notice of it.

## Definition of done

- [ ] All six levels pass with 1,000 seeds, `everything` with 10,000
- [ ] Every one of the nine mutations is found, by the simulator or by a directed test
- [ ] `go test -race ./...` passes, and the package `raft` contains no `time.Now`, no goroutine and no global random number
- [ ] Three processes with `wal` and `minikv` survive `kill -9` of any one, for an hour under load, and the checker from P3.1 finds nothing
- [ ] `DESIGN.md` explains: what is on disk and why that is enough, how a follower that is behind finds the common point, and why a read waits for an entry of the own term
- [ ] `REPORT.md` contains the four measurements and the three most instructive errors that the simulator has found, each as a sequence of events

## Extensions

- **Changing the members**, one at a time, with learners. First add a check for it to the simulator. Then leave out the rule from [Chapter 5](./05-raft-snapshots-and-membership.md#the-error-in-the-dissertation), and see whether it finds the error.
- **Handing over the leadership**, and using it at shutdown.
- **Several messages on their way** to one follower, and writing to the leader's disk in parallel.
- **Snapshots in parts**, with a limit for the bandwidth.

## Interview perspective

"I've implemented Raft" is a sentence that many people say. What follows makes the difference. Tell one error: what did the simulator show, which sequence was it, which rule was missing? Explain why your node has no clock, and what that has made possible. Name the difference to etcd in throughput, and the reason for it. And say when you would *not* use your own implementation: always in production, as long as etcd's library exists.

## Further reading

- [In Search of an Understandable Consensus Algorithm](https://raft.github.io/raft.pdf) — Ongaro, Ousterhout, 2014 (type: paper). Figure 2 is the specification. Implement it literally before you improve it.
- [Students' Guide to Raft](https://thesquareplanet.com/blog/students-guide-to-raft/) — Jon Gjengset, 2016 (type: article). The errors that almost everybody makes, collected from a course at MIT.
- [etcd-io/raft](https://github.com/etcd-io/raft) — (type: source code). After your own version works. Compare the structure of `Ready` with `Output`.
