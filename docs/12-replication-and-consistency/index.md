---
title: "12 · Replication & Consistency"
description: Why replicate and what it costs, replication topologies, the consistency-model taxonomy, linearizability in depth, isolation vs. consistency, quorums, conflict resolution, leases and fencing, geo-replication, choosing strong vs. eventual.
---

# 12 · Replication & Consistency

<span class="status status--draft">draft</span> · Stage 4 · Size L · Prerequisites: [08](../08-databases/index.md), [11](../11-distributed-foundations/index.md)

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

## Chapters

1. [Three copies, and the data is gone](./01-why-replicate.md) — four reasons to copy, what each one buys, and why a replica isn't a backup.
2. [Two thousand confirmed orders, and the new primary knows none of them](./02-topologies-and-failover.md) — who accepts writes, when they are confirmed, W + F > N, and the old primary's branch.
3. [The answer is there, the question isn't](./03-lag-and-session-guarantees.md) — four promises to a user, and a position that travels.
4. [What exactly may a reader see?](./04-consistency-models.md) — six histories, four models, and the results that each one permits.
5. [One copy, or at least nobody can tell](./05-linearizability.md) — checking by hand and with Porcupine, a small Jepsen test, and unknown outcomes.
6. [Serializable, and still yesterday's data](./06-isolation-vs-consistency.md) — two scales, five histories, and a commit that can't be canceled.
7. [Two of three is not enough](./07-quorums.md) — three ways to go back in time, two repairs, sloppy quorums, hash trees.
8. [Both carts are right](./08-conflict-resolution.md) — the last one wins, unions, CRDTs, and what no merge can do.
9. [Two locks with the same number](./09-leader-election-without-consensus.md) — a lock service that fails over, and why the longest log loses data.
10. [94 milliseconds, every time](./10-geo-replication.md) — seven designs with published round trips, homes, and the failure of a region.
11. [How strong does it have to be?](./11-choosing.md) — four questions, four examples, and quotas that can be lent.
12. [Project P3.1: Replicated KV store](./12-project-replicated-kv.md)
13. [Checkpoint](./13-checkpoint.md) — six histories, a failover incident, four complaints, a review, five decisions, and a rubric.

## Experiments

Most labs are simulations, calculations or complete searches. Commands and running times are in `projects/labs/12-replication-and-consistency/README.md`.

| Experiment | What it shows |
|---|---|
| `copieslab` | 30% writes limit ten copies to a factor of 2.7; a power failure and copies in random places |
| `failoverlab` | Semi-synchronous replication loses 2,000 writes when the network fails first |
| `sessionlab` | A fixed replica solves one of three problems, a position all of them |
| `modellab` | The strongest model for each history, and which results each model permits |
| `linlab` | How to record an operation without an answer, and what makes the check slow |
| `jepsenlab` | Real PostgreSQL: "on disk at the replica" isn't "visible" in 167 of 250 rows |
| `txnlab` | Serializable and linearizable: neither implies the other |
| `forklab` | Real PostgreSQL: the primary shows only T2, the replica only T1 |
| `quorumlab` | W + R > N, and three histories that one copy can't produce |
| `merklelab` | Ten differences among a million records, found with 329 hashes |
| `crdtlab` | The last one wins, with perfect clocks: half of the carts lose something |
| `electlab` | The same fencing token twice; the longest log loses confirmed writes |
| `geolab` | 99 or 181 ms for a write, depending on which regions vote |
| `stocklab` | Selling locally: 3 tickets too many on a good day, 100 on a bad one |

A model shows a mechanism. It doesn't predict your system. `jepsenlab`, `forklab` and the times in `linlab` are measured, with Go 1.26.6 and PostgreSQL 18.7 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U **on battery**.

## Projects

- [**P3.1 — Replicated KV store with a linearizability checker**](./12-project-replicated-kv.md): one leader, three ways to confirm, four ways to read, a failover, and a test bench that breaks the network. Four of its nine tests have to *find* an error. Code: `projects/replkv/`.

## Source expedition

Two short ones.

**etcd's linearizable reads.** In [etcd-io/raft](https://github.com/etcd-io/raft), read [`read_only.go`](https://github.com/etcd-io/raft/blob/main/read_only.go) and in `raft.go` the handling of `MsgReadIndex`. One question: **what does a leader have to know before it may answer a read, although it already has the data?**

1. Which position does it remember when the request arrives, and why this one?
2. What does it wait for? How many reads can one round of heartbeats confirm?
3. Why does it postpone reads until it has committed an entry *of its own term*? (`committedEntryInCurrentTerm`)
4. `ReadOnlyLeaseBased` saves the round. Which assumption does the comment name?

**A Jepsen analysis.** Read the one on [Amazon RDS for PostgreSQL](https://jepsen.io/analyses/amazon-rds-for-postgresql-17.4). Note how the report separates claim, test and anomaly, and find the paragraph that corresponds to `forklab`.

Write half a page on both together. You will need the first for `LeaderChecked` in P3.1.

## Interview perspective

"What consistency does your system provide?" is the question that exposes vague understanding. Strong candidates say what a client can observe, describe what a failover may lose, and choose per operation. Weak candidates say "eventually consistent" or "strongly consistent" without being able to define either. Three drawings carry most conversations: the history that separates linearizable from sequential, the failed write that flickers in a quorum, and the longest log that loses data.

## Checkpoint

[The failover that kept its promise](./13-checkpoint.md): six histories to classify, a failover that lost 678 confirmed orders although the replication was synchronous, four complaints about a store without a leader, the review of a router for replicas, and five decisions for a streaming service.
