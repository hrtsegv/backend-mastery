---
title: "Project P<L.N> · <Name>"
sidebar_label: "Project: <Name>"
description: <One sentence: what is built and what it teaches.>
---

# Project P<L.N> · <Name>

<!--
TEMPLATE — delete comments before publishing.
The six questions come first and are mandatory. Code lives in projects/<name>/.
A project page is a specification plus a guided build, not a finished
implementation to copy. Show design, key data structures, the tricky parts,
and tests; leave the bulk of the implementation to the reader.
-->

**Module:** <NN · Name> · **Level:** <1–4> · **Builds on:** <P?.? or —> · **Code:** `projects/<name>/`

## Why are we building this?

<The failure or problem that motivates it. Why reading about it is not enough.>

## What concepts does it teach?

- <concept — and the specific way this project exposes it>
- <...>

## What are we deliberately NOT implementing?

- <exclusion — and why, and what it would take>
- <...>

## What assumptions are we making?

- <assumption — and what breaks if it does not hold>

## What would break at larger scale?

- <limit — the number at which it breaks and the mechanism>

## How could we evolve it?

- <extension — which module's material it would draw on>

---

## Specification

### Interface

```go
// The public API the project must satisfy. Keep it small.
```

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| <...> | <...> | <test name> |

### Non-goals

<Explicit list.>

## Design

<Key data structures, the concurrency model (who owns which goroutine), the
persistence model if any, and the failure model. Diagrams.>

## Build guide

<Ordered milestones. Each: what to implement, what to test, what to measure.
Point out the tricky parts and the common mistakes. Do not write all the code.>

### Milestone 1 — <name>

### Milestone 2 — <name>

## Testing

<The required tests, including at least one failure-injection test. Property
or model-based tests where they apply. How to run them, including `-race`.>

## Measurement

<The benchmark or load test that supports a stated claim. What to record.>

## Definition of done

- [ ] Interface satisfied; guarantees table verified by named tests
- [ ] Failure-injection test(s)
- [ ] `go test -race ./...` clean; `go vet` clean
- [ ] Measurement recorded in `projects/<name>/REPORT.md`
- [ ] Instrumented (once Module 15 is reached)
- [ ] Short design note in `projects/<name>/DESIGN.md`

## Extensions

<Optional further work, each tied to a concept.>

## Interview perspective

<What this project lets you say in an interview, and the questions it invites.>
