---
title: "22 · Advanced Projects & Capstone"
description: "The large projects: a metrics database with agents, two stores and a language of its own, an API gateway, and the capstone, a distributed event streaming platform. The parts are familiar. What's new is that they have to fit together."
---

# 22 · Advanced Projects & Capstone

<span class="status status--draft">draft</span> · Stage 7 · Size: capstone · Prerequisites: everything through [21](../21-production-engineering/index.md)

## Why this module exists

Every project so far taught one or two mechanisms in isolation. Production systems are the *composition* of mechanisms, and the difficulty is in the seams: the storage engine's fsync policy interacting with replication acks; the failure detector's timeout interacting with the lease; the consumer's rebalance interacting with the outbox relay; the load balancer's draining interacting with graceful shutdown. This module is where those seams are engineered — in two substantial systems and then the capstone.

The capstone is the artifact you will be able to discuss for an hour with a skeptical staff engineer, backed by code, tests, measurements, and design documents.

## You should be able to

- Build a multi-service system with persistent storage, replication, messaging, observability, failure recovery, load testing, deployment, and documentation — and operate it.
- Write a design document and an ADR series that a reviewer can follow from requirements to decisions to measured results.
- Run load and chaos experiments on your own system, find the weaknesses, and fix or explicitly accept them.
- Present the system's guarantees precisely and defend every one of them with a test or a measurement.

## Part 1: a metrics database (P4.1)

1. [Seven weeks of good work, and nothing fitted together](./01-documents-that-help.md) — large projects: the order of the work, the page with the shared numbers, five short documents with templates, and a design with seven faults to review.
2. [Project P4.1 · Metrics database](./02-project-metrics-database.md) — the specification: a million series, the interface, the guarantees, the language, the targets, and a finished test bench.
3. [Fast enough every day, and gone for five minutes after a crash](./03-metrics-taking-in.md) — taking in: what one sample costs, the log, one sync for many, a limit that hits the right one.
4. [Of 1,260 orders, 15 are right](./04-metrics-on-disk.md) — on the disk: from the memory to a block, the size of a piece, merging and deleting.
5. [One error happened, and the database says 1.33](./05-metrics-questions.md) — questions: what "in the last minute" means, and which sums can be calculated in parts.
6. [The numbers were missing on the day they were needed](./06-metrics-in-operation.md) — in operation: two stores without a vote, what to send first after an outage, the load test, and an exam with six accidents.

The first chapter belongs to all three systems. The others are the project: read Chapter 2 completely, and each of the following ones when you reach its milestone.

One number runs through all of them: **how late a sample may be**. It decides how long agents keep things, when a block can be written, how much memory a store needs, and how long it's away after a crash. Look for it.

## Part 2: an API gateway (P4.2)

7. [Project P4.2 · API gateway](./07-project-api-gateway.md) — the specification: one table, six decisions in a fixed order, what may be repeated, what the customer hears, and a finished test bench with services that die in the middle of an answer.
8. [The gateway from the article fails at all eight levels](./08-gateway-forwarding.md) — forwarding: what Go's proxy does without telling you, the last moment of a connection, and an honest "maybe".
9. [The rule was for the attacker, and it hit 600 employees](./09-gateway-limits.md) — identity and limits: the order of the checks under attack, and four limits that see the same request.
10. [The new code was everywhere for two weeks, and it had never run](./10-gateway-changes.md) — new tables: once per request, shapes instead of a sample, and a table that kills.
11. [Nobody asked for anything, and the gateway was at its limit](./11-gateway-in-operation.md) — in operation: quiet customers, stopping gently, the load test, "is it us?", and an exam with seven accidents.

Here, too, one question runs through everything: **has a service seen this request?** You need the answer to repeat, to refuse, to stop, and to tell the customer the truth.

The two projects don't need each other. If you'd like to have a program that runs in front of your other projects soon, begin with this one.

## Part 3: the capstone `sluice`, first half (P4.3)

12. [Project P4.3 · Capstone: sluice](./12-project-sluice.md) — the specification: a distributed log, six numbers and the rules by which they move, the guarantees, and a finished test bench in which machines burn.
13. ["Confirmed means that all of them have it." All of whom?](./13-sluice-decisions.md) — phase 0, paper: a majority or a list, who asks whom, the bytes of a batch, and which time has to be longer than which.
14. [The same broker, with a thousand partitions, was sixty times slower](./14-sluice-log.md) — phase 1, the log on one machine: one journal for all, the start after a crash, deleting, a protocol.
15. [The bookmark went backwards 481 times, and everybody had followed the rules](./15-sluice-consumers.md) — phase 2, consumers: waiting at the broker, generations, and what a client has to forget.
16. [The last partition got its new leader 18 seconds after the first](./16-sluice-controllers.md) — phase 3, controllers: facts instead of consequences, who's dead, and an epoch that needs no clock.
17. [987 confirmed, 468 still there](./17-sluice-replication.md) — phase 4, replication: who might lead next, and does it have the record? With two errors that 4,000 green runs didn't find.
18. [4.2 million producers per hour, and the brokers remembered every one of them](./18-sluice-delivery.md) — phase 5, delivery: recognizing repetitions, forgetting them again, and the consumer's half.

The thread here: **a promise is an order between two numbers.** "Confirmed is final" means that an answer never leaves before the high watermark has passed the record. Each phase adds a number and a rule. When something is lost, ask which number moved too early.

The six phases end with a system that's complete and that you can use.

## Part 4: the capstone `sluice`, second half

19. [The profile was empty, and the broker was at its limit](./19-sluice-performance.md) — phase 6, observability and performance: ten metrics, the timetable of a batch, eight measured steps, and a reader from last week.
20. [We pulled the plug a hundred times, and it wasn't the plug](./20-sluice-chaos.md) — phase 7, chaos and verification: real processes, nine kinds of accidents, and which of them finds which error.
21. [Two clusters became one, and neither of them noticed](./21-sluice-operation.md) — phase 8, security and operation: who's speaking, what they may do, and a restart that nobody notices.
22. [We went back to the old version, and 4,668 confirmed records were gone](./22-sluice-upgrades.md) — phase 8, upgrades: a new format, and five rules for the moment when it may be used.
23. [We repaired the view, and 41,000 customers got a mail about an old order](./23-sluice-application.md) — phase 9, the application: a relay that may run twice, a view, and what may be repeated.
24. [Checkpoint: "And how do you know that?"](./24-sluice-defense.md) — phase 10, looking back and the defense.

Up to Part 3, a test bench told you whether you were right. Here, you decide yourself what "good" means, and prove it. The question of the last page is the thread through all of them: **how do you know that?**

## Experiments

The labs are in `projects/labs/22-advanced-projects`. Only the second part of `relaylab` needs a server, PostgreSQL in Docker:

| Lab | Chapter | Answers |
|---|---|---|
| `headlab` | 3 | what does each step on the way in cost? |
| `cutlab` | 4 | which orders of the seven steps are safe, and how large is a piece? |
| `windowlab` | 5 | what does a question say, and what really happened? |
| `gaplab` | 6 | how long is nobody able to see the present? |
| `oncelab` | 8 | when does a healthy connection fail, and which rule repeats what? |
| `doorlab` | 9 | which order of the checks survives an attack? |
| `shapelab` | 10 | what does a sample of a million requests miss? |
| `crowdlab` | 11 | what does a customer cost who does nothing, and one who comes back? |
| `listlab` | 13 | how long does a producer wait with a majority, and with a list? |
| `filelab` | 14 | what does a confirmation cost with 1, 10, 100 and 1,000 files? |
| `polllab` | 15 | how do readers wait, and when does a bookmark move back? |
| `takeoverlab` | 16 | how long until every partition has a new leader? |
| `epochlab` | 17 | which orders of all possible ones lose a confirmed record? |
| `rememberlab` | 18 | which memory recognizes a repetition, and what does it weigh? |
| `cachelab` | 19 | what does a reader of old data do to all the others? |
| `versionlab` | 22 | which rule for a new format survives every order of upgrades and accidents? |
| `relaylab` | 23 | which relay sends an event never, once, or twice? |

**How it was measured:** Ryzen 7 5800U with 16 threads, 14 GB of memory, NVMe SSD, Ubuntu 24.04 with Linux 6.8, Go 1.26.6, on battery with a warm processor. `windowlab`, `gaplab` and the first part of `cutlab` simulate or count with fixed seeds, so you'll get the same numbers. The same is true for `shapelab` and the second part of `oncelab`. `listlab`, `polllab`, `epochlab`, `versionlab`, the first part of `rememberlab` and that of `relaylab` always print the same, too. For `headlab`, `doorlab`, `crowdlab`, `filelab` and `takeoverlab`, only the ratios carry over; the last two were measured on mains power. Chapters 19 to 22 measure real processes: three brokers, their clients and one SSD on the same computer. Their tables compare versions with each other. They don't say what three machines would do.

## Definition of done

For each system: the six project questions answered; tests including failure injection; measured performance against a stated target with an honest load model; instrumentation and one dashboard; chaos results; runbooks; deployment; a design doc and ADRs; a written retrospective. The capstone additionally requires the guarantees table from the proposal, each row backed by a named test.

## Interview perspective

These systems are built to be *talked about*: every phase page ends with the questions a strong interviewer would ask about that phase and the evidence that answers them.

## Checkpoint

["And how do you know that?"](./24-sluice-defense.md): the defense of the capstone, 180 minutes, attempts first. It prepares the one in [Graduation](../00-orientation/06-graduation.md#6-capstone-defense).
