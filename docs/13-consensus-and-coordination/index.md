---
title: "13 · Consensus & Coordination"
description: Agreement under failure — the consensus problem, Paxos, Raft in depth, consensus in production, distributed transactions, sagas, distributed locks and leases, coordinators, and exactly-once effects.
---

# 13 · Consensus & Coordination

<span class="status status--planned">planned</span> · Stage 4 · Size XL · Prerequisites: [07](../07-storage-engines/index.md), [12](../12-replication-and-consistency/index.md)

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

## Planned chapters

1. **The consensus problem** — agreement, validity, termination; safety vs. liveness; FLP in practice; why 2PC is not consensus; the split-brain timeline from Module 12 resolved.
2. **Paxos, conceptually** — single-decree roles, the two phases, why it is safe, Multi-Paxos, why it is hard to implement from the paper.
3. **Raft I: elections and replication** — terms, election, heartbeats, log replication, commit index, the interactions on the paper's figure 2 line by line.
4. **Raft II: safety** — leader completeness, log matching, the "commit only current-term entries" rule and its counterexample, persistence rules (what must be on disk before a reply).
5. **Raft III: the rest of the owl** — snapshots and compaction, membership changes (joint consensus vs. single-server), pre-vote and check-quorum, client sessions and idempotent commands, linearizable reads (ReadIndex, lease reads and the clock assumption).
6. **Consensus in production** — etcd, ZooKeeper, Consul: APIs, guarantees, what to store, performance and its limits; multi-Raft and range-based systems.
7. **Distributed transactions** — 2PC and coordinator failure, 3PC, Percolator, Spanner and TrueTime, Calvin/deterministic; atomic commit vs. consensus; latency arithmetic.
8. **Sagas** — long-running transactions, compensations, orchestration vs. choreography, isolation loss and the invariants sagas cannot keep.
9. **Distributed locks and leases** — fencing tokens, lease semantics and clock assumptions, Redlock critique, lock-service design, the data-loss demonstration without fencing.
10. **Coordinators and single writers** — lease-bounded assignment, schedulers, partition ownership; failure and handover.
11. **Exactly-once effects** — with consensus available: idempotent commands, sessions, and the transactional outbox (bridge to Module 14).
12. **Checkpoint.**

## Projects

- **P3.2 — Raft.** Elections, log replication, persistence with the WAL from P2.2, snapshots, ReadIndex reads, pre-vote; `minikv` as the state machine; passes a deterministic simulation suite (built fully in Module 18; an initial harness is provided here) including the classic safety counterexamples.
- **P3.3 — Distributed lock & lease service** on Raft: sessions, leases, fencing tokens; a demonstration with a fake storage service that shows the lost update without fencing and its prevention with it.
- **P3.4 — Distributed scheduler**: leader-elected single writer, lease-bounded execution, at-least-once with idempotent jobs, partitioned assignment across workers, cron semantics under failover; chaos-tested.

## Source expedition

`etcd/raft` — `raft.go`'s step functions (`stepLeader`, `stepFollower`, `stepCandidate`) and the persistence contract in its `Ready` API; `hashicorp/raft` for a contrasting design. Question: "where does this implementation enforce that a commit is only advanced for current-term entries?"

## Interview perspective

At strong systems companies, consensus questions are "why do you need it", "what does Raft guarantee and under what failure model", "how do you read linearizably", "why is a Redis lock unsafe". Strong answers construct the counterexample; weak answers say "Raft handles that".

## Checkpoint

Theme: analyze Raft traces from several nodes and determine which of the shown states are safe and which indicate a bug in the implementation; then a lock-service incident where two clients both held "the" lock — reconstruct the timeline and fix the design.
