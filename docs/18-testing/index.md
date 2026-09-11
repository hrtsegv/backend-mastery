---
title: "18 · Testing & Verification"
description: Testing for confidence — strategy, testability, integration and contract tests, property-based and model-based testing, fuzzing, concurrency testing, deterministic simulation, fault injection and linearizability checking, load and soak tests, flakiness.
---

# 18 · Testing & Verification

<span class="status status--planned">planned</span> · Stage 5 · Size L · Prerequisites: [13](../13-consensus-and-coordination/index.md), [17](../17-reliability/index.md)

## Why this module exists

The Raft implementation passes every unit test and loses committed entries in production under a leader change nobody wrote a test for. The storage engine's test suite is green and it corrupts data when a write is torn at a specific offset. A concurrency test passes a thousand times and fails in CI on Tuesdays. Two teams' services pass their own tests and fail together because one changed a field's meaning. The integration suite takes forty minutes and everyone skips it.

Testing distributed and concurrent systems by example — write a scenario, run it, check the output — cannot reach the interleavings and failure sequences where the bugs live. This module teaches testing as an engineering discipline of *confidence per unit cost*, and its most powerful tools: property-based and model-based testing, fuzzing, deterministic simulation, and history checking. You will build the simulation harness and run your own Raft and storage engine under it.

## You should be able to

- Choose the test level (unit, integration, end-to-end, contract, property, fuzz, load, chaos) that gives the most confidence per unit of cost for a given risk; critique the test pyramid.
- Design for testability: dependency boundaries, fakes over mocks, injected clocks and randomness, deterministic execution.
- Write integration tests against real dependencies (`testcontainers`), manage test data and speed, and decide what not to integration-test.
- Write contract tests and compatibility checks for APIs and protobuf schemas.
- Write property-based tests with generators and shrinking; write model-based tests of stateful components (storage engine vs. an in-memory model) that find real bugs.
- Fuzz parsers, protocols, and storage formats with Go's native fuzzing, and maintain a corpus.
- Test concurrent code deterministically: `testing/synctest`, controlled schedulers, stress with the race detector, and know the race detector's blind spots.
- Build a deterministic simulation harness (simulated network with delay/loss/partition, simulated disk with torn writes and stalls, simulated clock) with seed-reproducible schedules, and run a distributed protocol under it.
- Inject faults and check histories for linearizability with Porcupine; interpret and minimize counterexamples.
- Write load and soak tests that run as tests and catch regressions and leaks.
- Diagnose flakiness from first principles (timing, shared state, order dependence, resource leaks) and fix the cause; quarantine responsibly.

## Planned chapters

1. **Testing strategy** — confidence per cost, the pyramid and its critique, what each level catches, risk-driven test design.
2. **Design for testability** — boundaries, fakes vs. mocks, clock and randomness injection, determinism.
3. **Integration tests** — real dependencies, containers, data management, speed, scope.
4. **Contract tests and compatibility** — consumer-driven contracts, protobuf/JSON compatibility checks, schema tests.
5. **Property-based and model-based testing** — generators, shrinking, invariants; stateful model-based testing of `minikv` against a map model (it will find a bug).
6. **Fuzzing** — targets, corpus, coverage-guided fuzzing of the WAL format and the wire protocol.
7. **Concurrency testing** — `synctest`, controlled interleavings, stress, race detector limits.
8. **Deterministic simulation testing** — the FoundationDB approach; simulated network, disk, clock; seed reproducibility; building the harness; running Raft and `minikv` under it.
9. **Fault injection and history checking** — Jepsen-style nemeses, Porcupine, anomaly detection, minimizing counterexamples.
10. **Load and soak tests as tests** — regression gates, leak detection, CI integration.
11. **Testing distributed systems end to end** — environments, flakiness, quarantine, test observability.
12. **Checkpoint.**

## Projects

- **P3.6 — Deterministic simulation harness.** Simulated network (delay, loss, reordering, partitions), simulated disk (torn writes, stalls, fsync failures), simulated clock; seed-reproducible schedules; run P3.2 (Raft) and P2.3 (`minikv`) under it with invariant checks. Expect to find bugs in both; fixing them is part of the deliverable.
- Porcupine-based linearizability tests for P3.1, integrated into the harness.

## Source expedition

Porcupine's checker; `testing/synctest`'s implementation notes; a FoundationDB simulation talk or paper as a case study. Question: "what does the simulator control, and what real-world behavior therefore cannot be tested by it?"

## Interview perspective

"How would you test this?" for a distributed component is a senior-level question. Strong answers describe invariants, injected faults, and deterministic reproduction; weak answers describe unit tests and "a staging environment".

## Checkpoint

Theme: "this test is flaky — why?" with the test and its history provided; then "design the test strategy for this system" for a described distributed component, judged on what risks each test addresses.
