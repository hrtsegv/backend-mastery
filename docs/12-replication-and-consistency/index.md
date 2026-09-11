---
title: "12 · Replication & Consistency"
description: Why replicate and what it costs, replication topologies, the consistency-model taxonomy, linearizability in depth, isolation vs. consistency, quorums, conflict resolution, leases and fencing, geo-replication, choosing strong vs. eventual.
---

# 12 · Replication & Consistency

<span class="status status--planned">planned</span> · Stage 4 · Size L · Prerequisites: [08](../08-databases/index.md), [11](../11-distributed-foundations/index.md)

## Why this module exists

The primary fails over and the last two seconds of acknowledged writes are gone. A "quorum" system with R + W > N returns a stale value. A team believes "serializable" means clients see the latest write. A lease-holding leader keeps writing for 800 ms after its lease expired, because its clock was slow, and the new leader's writes are overwritten. Two datacenters accept conflicting updates and "last write wins" silently drops one.

Replication is how systems survive failure and scale reads; consistency models are the precise statement of what replicated data promises a reader. Both are constantly discussed and rarely understood precisely. This module builds the taxonomy carefully, tests it against real histories, and has you build a replicated store and *prove* what each of its modes guarantees.

## You should be able to

- Explain why systems replicate (availability, durability, latency, read scaling) and what each goal costs.
- Compare single-leader, multi-leader, and leaderless replication; synchronous, asynchronous, and semi-synchronous; and name the anomalies of replication lag (stale reads, non-monotonic reads, causal violations) and the session guarantees that address them.
- Place a system precisely on the consistency-model map (linearizable, sequential, causal, PRAM, eventual, and the session guarantees) and state what a client can observe under each.
- Define linearizability formally enough to check a history by hand; explain its cost and where it is required (locks, uniqueness, leader election, compare-and-set).
- Distinguish serializability, linearizability, and strict serializability, and map database isolation levels onto distributed consistency.
- Explain quorums (N/R/W), sloppy quorums, hinted handoff, read repair, and anti-entropy; explain why R + W > N alone does not give linearizability.
- Explain conflict resolution: last-write-wins and its data loss, version vectors, CRDTs (counters, sets, registers) and their limits, application-level merges.
- Explain leases, why a leader elected by lease needs fencing tokens, and construct the timeline of the data loss without them.
- Reason about geo-replication: latency physics, active-active vs. active-passive, conflict domains, PACELC in practice.
- Choose strong vs. eventual consistency from requirements with worked examples (inventory, counters, feeds, payments).

## Planned chapters

1. **Why replicate** — goals and costs; replication as the source of both availability and inconsistency.
2. **Replication topologies** — single-leader log shipping, multi-leader, leaderless; sync/async/semi-sync; failover mechanics and lost writes; lag anomalies and session guarantees.
3. **Consistency models** — the taxonomy (with the Jepsen map), what each promises, examples of each in real systems.
4. **Linearizability in depth** — definition, checking histories by hand and with a checker (Porcupine), cost, where it is required.
5. **Isolation vs. consistency** — serializability vs. linearizability vs. strict serializability; snapshot isolation in a replicated world; what "strongly consistent" means on a spec sheet.
6. **Quorums** — N/R/W, sloppy quorums, hinted handoff, read repair, Merkle-tree anti-entropy; Dynamo-style systems; the quorum-is-not-linearizable demonstration.
7. **Conflict resolution** — LWW, version vectors, CRDTs, application merges; when conflicts are acceptable.
8. **Leader election without consensus** — leases, fencing tokens, the split-brain timeline, why this is not enough (bridge to Module 13).
9. **Geo-replication** — latency physics, topologies, conflict domains, PACELC decisions, real-world designs.
10. **Choosing** — a decision framework from requirements, with worked examples.
11. **Checkpoint.**

## Projects

- **P3.1 — Replicated KV store with a linearizability checker.** On top of `minikv` and the service-discovery registry: leader/follower log shipping, asynchronous → synchronous → quorum modes; failover; a Porcupine-based checker and a fault-injecting test harness that demonstrates lost writes in async mode, stale reads in quorum mode without read repair, and the fencing problem with lease-based leaders. Each mode's guarantee is proven or disproven by a test.

## Source expedition

etcd's linearizable read path (`ReadIndex`) as a preview; and a full Jepsen analysis (for example of a well-known database) read as a case study in how anomalies are found and described.

## Interview perspective

"What consistency does your system provide?" is the question that exposes vague understanding. Strong candidates name a model, say what a client can observe, and describe the failover behavior; weak candidates say "eventually consistent" or "strongly consistent" without being able to define either.

## Checkpoint

Theme: classify several short histories by the strongest consistency model they satisfy; then an incident where a failover loses acknowledged writes (with replication settings and timelines) — explain the mechanism and redesign with explicit guarantees.
