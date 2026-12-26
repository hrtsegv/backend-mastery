---
title: "13 · Consensus & Coordination"
description: Agreement under failure — the consensus problem, Paxos, Raft in depth, consensus in production, distributed transactions, sagas, distributed locks and leases, coordinators, and exactly-once effects.
---

# 13 · Consensus & Coordination

<span class="status status--draft">draft</span> · Stage 4 · Size XL · Prerequisites: [07](../07-storage-engines/index.md), [11](../11-distributed-foundations/index.md), [12](../12-replication-and-consistency/index.md)

## Why this module exists

Module 12 ended with a problem it could not solve: choosing a single leader, safely, with unreliable clocks and a network that partitions. Every attempt without consensus produced two leaders or none. A distributed lock built on Redis with a TTL lets two clients hold it. A two-phase commit coordinator crashes and every participant is stuck holding locks. A team implements Raft from the paper, and it loses committed entries under a specific sequence of leader changes that nobody tested.

Consensus is the mechanism that makes coordination *safe*: one leader, one order of operations, one decision — despite crashes and partitions. This module teaches it deeply enough to implement it correctly, to know its costs, and to know when a cheaper mechanism (a lease with fencing, a saga, an idempotent retry) is the right choice instead.

## You should be able to

- State the consensus problem, safety vs. liveness, what FLP rules out and how timeouts and randomization get around it in practice; explain why 2PC is atomic commit, not consensus.
- Explain Paxos at the level of single-decree roles and the intuition for why it works; explain Multi-Paxos and why Raft was designed.
- Explain Raft completely: terms, elections, log replication, commit index, the safety argument (leader completeness, log matching), persistence requirements, snapshots and log compaction, membership changes, pre-vote, client sessions and idempotent commands.
- Explain linearizable reads under Raft (ReadIndex vs. lease-based reads) and the clock assumption lease reads make.
- Identify which of several proposed "optimizations" to a consensus implementation break safety, and construct the counterexample.
- Explain what coordination services (etcd, ZooKeeper, Consul) provide, what to store in them (and not), their performance envelope, and how multi-Raft systems (CockroachDB, TiKV) scale consensus.
- Compare distributed transaction approaches — 2PC and its blocking, 3PC, Percolator, Spanner with TrueTime, Calvin — on failure behavior and latency.
- Design sagas with compensations; explain orchestration vs. choreography and which invariants sagas cannot keep.
- Explain why distributed locks need fencing tokens, design a lease-based lock service that provides them, and critique Redlock precisely.
- Design coordinator and single-writer patterns (lease-bounded work assignment) and explain their failure modes.
- Explain exactly-once *effects* with consensus available, and the transactional outbox as the bridge to messaging.

## Chapters

1. [Eight ways to agree, and none of them works](./01-the-consensus-problem.md) — agreement, validity, termination, FLP, and why two-phase commit is another problem.
2. [Paxos: close the past, then ask about it](./02-paxos.md) — two phases, one sentence that everybody gets wrong, and what is missing between the paper and a system.
3. [One leader, one log, 1.2 seconds without either](./03-raft-elections-and-replication.md) — terms, votes and a log, followed message by message.
4. [Three of five servers have it, and it still disappears](./04-raft-safety.md) — nine rules, and the shortest way into trouble without each one.
5. [Replacing one server creates two majorities](./05-raft-snapshots-and-membership.md) — cutting off the log, changing the members, and a lost majority.
6. [The leader answers from memory, and it isn't the leader any more](./06-raft-clients-and-reads.md) — six ways to read, leases, and what a client has to do.
7. [Three small servers that nobody may overload](./07-consensus-in-production.md) — etcd, ZooKeeper, Consul, their limits, and thousands of small groups.
8. [The coordinator is gone, and row 1 stays locked](./08-distributed-transactions.md) — two-phase commit on a real PostgreSQL, Percolator, Spanner, Calvin.
9. [Undo is a new transaction, not a rollback](./09-sagas.md) — six protections, the undo that comes too early, and the order of the steps.
10. [Two clients hold the lock, and both are right](./10-locks-and-leases.md) — fencing on writes *and* reads, Redlock, and building a lock service.
11. [Two owners, or nobody at all](./11-coordinators-and-single-writers.md) — leases, handover, epochs, and a cron job that survives.
12. [Executed once, although it was sent four times](./12-exactly-once-effects.md) — sessions, the outbox, and every moment of a crash.
13. [Project P3.2: Raft](./13-project-raft.md)
14. [Project P3.3: Lock and lease service](./14-project-lock-service.md)
15. [Project P3.4: Scheduler](./15-project-scheduler.md)
16. [Checkpoint](./16-checkpoint.md) — nine states of a cluster, two owners of a lock, a cleanup, a review of Raft code, six decisions, and a rubric.

This is the largest module of the curriculum. A good place for a longer break is after Chapter 7. Chapters 1 to 7 are about agreement itself, and 8 to 12 about what is built on it.

## Experiments

Most labs are simulations, calculations or complete searches. Commands and running times are in `projects/labs/13-consensus-and-coordination/README.md`.

| Experiment | What it shows |
|---|---|
| `decidelab` | Eight protocols in all orders of events: four decide twice, four get stuck |
| `paxoslab` | Paxos without one of its rules, and proposers that block each other |
| `raftlab` | Every message of an election, and the length of an outage |
| `safetylab` | The shortest way into trouble for nine missing rules. Chance never finds one of them |
| `memberlab` | Two majorities without a common server |
| `readlab` | Six ways to read, their costs, and the old values they return |
| `etcdlab` | A real etcd: 1.6 ms for a write, 1.2 to 1.4 s without a leader after a crash |
| `preparelab` | Real PostgreSQL: a prepared transaction holds its locks across a restart |
| `commitlab` | Percolator without one of its rules, and the round trips of five designs |
| `sagalab` | Without one of six protections, 3 to 49 ways to end wrongly |
| `redlocklab` | Tokens on writes only: 369 lost updates. On reads too: none |
| `locklab` | A real etcd: 100 clients that wait for one lock, 4,518 or 498 requests |
| `ownerlab` | Two owners or none: four ways to assign 60 shards |
| `effectlab` | A repeated command in a replicated state machine, and an effect outside of it |

A model shows a mechanism. It doesn't predict your system. `etcdlab`, `preparelab` and `locklab` are measured, with Go 1.26.6, etcd 3.7.5 and PostgreSQL 18.7 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U **on battery**, with all servers on one computer and one disk.

## Projects

- [**P3.2 — Raft**](./13-project-raft.md): elections with pre-vote, replication, persistence with the WAL from P2.2, snapshots, ReadIndex, and `minikv` as the state machine. A finished simulator with six levels tests it. Code: `projects/raft/`.
- [**P3.3 — Lock and lease service**](./14-project-lock-service.md) on that Raft, with a demonstration that loses updates and one that doesn't. Code: `projects/lockd/`.
- [**P3.4 — Distributed scheduler**](./15-project-scheduler.md): one leader, many workers, cron schedules, and a chaos test that counts. Code: `projects/scheduler/`.

## Source expedition

In [etcd-io/raft](https://github.com/etcd-io/raft), version 3.7.0, read `raft.go` from `Step` on, with `stepLeader`, `stepCandidate` and `stepFollower`, and the comment on `Ready` in `node.go`. One question: **where does this implementation enforce that a leader only commits entries of its own term by counting?**

1. Follow `maybeCommit` from the answer of a follower to the place where the term is compared. Which of the two files contains the rule? (`log.go` is the other one.)
2. In which order must the user of the library handle the parts of a `Ready`? What happens if the messages go out first?
3. How does `stepFollower` treat a message from a leader with an old term, and where has this already been decided?
4. What does a new leader append first, and what for?

Then the same question in [hashicorp/raft](https://github.com/hashicorp/raft): in `commitment.go`, find `startIndex`. It enforces the same rule in a completely different way. Which one would you find more easily in a review?

Write half a page. Do this *after* your own version of P3.2 has passed level `replication`, not before.

## Interview perspective

At companies that build systems, the questions are "why do you need consensus", "what does Raft guarantee, and against which failures", "how do you read without getting old values", and "why is a lock in Redis not safe". Strong candidates construct the counterexample. Weak ones say "Raft handles that". Four drawings carry most conversations: the copied entry that still disappears, the leader that has been replaced and still answers, the two clients with one lock, and the undo that arrives before the request.

## Checkpoint

[Two owners and a missing month](./16-checkpoint.md): nine states of a cluster to judge, a lock with two owners and 1,310 missing payouts, five stuck transactions and three broken sagas, the review of 70 lines of Raft, and six decisions for a car-sharing company.
