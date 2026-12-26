---
title: Where you will struggle
description: The areas where this curriculum is expected to challenge an experienced backend engineer the most, and why.
---

# Where you will struggle

An honest forecast of the hardest parts of this curriculum for someone with several years of production Go experience. These are the places where "I have used it" and "I understand it" diverge most sharply. They are listed so effort can be budgeted rather than to discourage; each links to where it is taught.

The forecast will be revised as the [Knowledge Map](./08-knowledge-map.md) reveals what is actually hard for *you*.

## 1. Memory ordering and the Go memory model

*Modules 04, 05.* Most engineers who write correct concurrent Go do so by following patterns, not by reasoning from the memory model. The model is small but subtle: what "happens before" means, what atomics do and do not synchronize, why a data race is not "just a wrong value", and why code that passes the race detector can still be wrong. Expect to be confidently mistaken several times. The fix is writing programs whose behavior you must *predict* before running them.

## 2. The consistency vocabulary swamp

*Modules 08, 12.* Serializable, snapshot isolation, repeatable read, linearizable, sequential, causal, eventual, strict serializable, read-your-writes — these words are used loosely in industry and precisely in papers, and the precise meanings matter for correctness. The single most common gap in strong engineers is believing that "serializable" implies "linearizable" or that quorum reads give linearizability. This will be drilled with histories you must classify by hand.

## 3. Durability is not what you think

*Modules 02, 07, 08.* `fsync` semantics, the page cache, torn writes, `O_DIRECT`, what a database's `synchronous_commit` actually promises, what a "durable" write means on a cloud disk, and the fsyncgate class of bugs. Building the WAL and crashing it — with a simulated disk that reorders and drops writes — will be the first time many of these become concrete.

## 4. Consensus edge cases

*Module 13.* Raft is easy to understand at the level of the paper's figure 2 and hard to get right at the level of: what must be persisted before responding, log truncation on leader change, snapshot installation racing with appends, membership changes, linearizable reads and their clock assumptions, and the difference between "committed" and "applied". The simulation harness will find bugs you would never find in manual testing. Budget two to three times the time you expect.

## 5. Queueing intuition and tail latency

*Modules 01, 10, 16.* Latency is nonlinear in utilization; variance matters as much as mean; fan-out multiplies tail probability; retries under load are positive feedback; and most load tests measure the wrong thing (coordinated omission). Engineers who have not internalized this build systems that fall over at 70% utilization and cannot explain why. This is a *quantitative* skill and the exercises will require arithmetic, not vibes.

## 6. Exactly-once, idempotency, and dual writes

*Modules 11, 13, 14.* "Exactly-once" is impossible at the transport level and achievable — with conditions — at the effect level. Designing idempotency keys, dedup windows, outbox relays, and consumer sinks so the whole chain is correct under retries, crashes, and rebalances is the discipline most application-level bugs come from. You will be given a system that "works" and asked to find the path by which it double-charges a customer.

## 7. Metastable failures and cascading collapse

*Modules 10, 17.* Systems that run fine at steady state and cannot recover after a brief outage, because retries, cache misses, and connection re-establishment push them into a stable overloaded state. Recognizing the feedback loop in a system before it happens is a senior-level skill; designing admission control and load shedding so the system sheds instead of collapsing is harder than it looks.

## 8. Reading the Go runtime and PostgreSQL source

*Modules 04, 08, 23.* Source expeditions are deliberately uncomfortable: the Go scheduler's `findRunnable`, the GC pacer, PostgreSQL's visibility rules and lock manager. The skill is not reading every line; it is finding the invariant, the data structure, and the transition that matter — in code written by people with very different conventions from yours.

## 9. Testing distributed systems for real

*Module 18.* Deterministic simulation testing (simulated network, disk, and clock; seed-reproducible schedules) and linearizability checking are how serious systems are verified, and almost nobody has built the harness. It is a step change in what you can claim about your code, and it is a significant engineering effort in its own right.

## 10. Security as reasoning rather than checklist

*[Module 19](../19-security/01-threat-models.md).* Threat modeling — deciding what an attacker can do from *where*, and which controls actually change that — is different from knowing the OWASP list. SSRF through a metadata endpoint, request smuggling through a proxy chain, JWT algorithm confusion, and replay of idempotency keys are all *design* flaws. Expect to find the vulnerability in a design you thought was fine.

## 11. Estimation under uncertainty, honestly

*Modules 01, 10, 20.* Producing a number, stating its error bars, and standing behind it in front of a skeptic is a skill separate from knowing the numbers. The failure mode is precision without accuracy: three significant figures on an assumption that is wrong by 10×.

## 12. Judgment: when *not* to

*Modules 06, 23.* Not introducing the abstraction, the queue, the cache, the microservice, or the consensus system. The strongest engineers are distinguished as much by what they decline to build as by what they build, and the curriculum will regularly present a problem where the correct answer is "PostgreSQL and a cron job". Recognizing those, and defending that answer against a reviewer who wants Kafka, is part of graduation.

---

Two general patterns to expect:

- **Predict-first prompts will expose gaps you did not know you had.** That is their purpose. Keep the wrong predictions in `notes/`; they are the most useful record of progress there is.
- **Projects are hardest at the boundaries** — shutdown, crash, partition, overload. The core logic of each project is usually the easy part. Do not stop when the happy path works.
