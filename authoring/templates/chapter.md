---
title: "<Chapter title — a claim or a question, not a topic label>"
description: <One sentence: what the reader will be able to do or explain after this chapter.>
---

# <Chapter title>

<!--
TEMPLATE — delete comments before publishing.
Follow authoring/STYLE_GUIDE.md. Not every section is mandatory; every chapter
needs at least one active element (predict-first, experiment, or exercise).
Chapters open with a failure or a concrete problem, not a definition.
-->

<Opening: a concrete failure, incident, or surprising observation that the
chapter explains. Two to four sentences. Then one sentence on what the chapter
will make the reader able to do.>

:::tip[Predict first]
<A question whose answer is surprising. Ask the reader to write a prediction in
`notes/` before continuing.>
:::

## Baseline

<Only if needed. One paragraph establishing what the reader already knows about
the topic, then move on.>

## <Mechanism section 1 — how it actually works>

<Internals. Diagrams where they clarify. Claim tags on non-obvious behavior:
**[Guaranteed]**, **[Implementation detail]** (name the version),
**[Common practice]**, **[Approximation]**.>

```mermaid
sequenceDiagram
  participant A
  participant B
  A->>B: <message>
```

## <Mechanism section 2 — costs, trade-offs, alternatives>

<Why does this exist? What problem does it solve? What does it assume? What
does it cost? What are the alternatives? When should it not be used?>

## <Failure section — what happens when it breaks>

<Failure modes. What happens at 10× and 100×. What happens under partial
failure. Cargo-cult classification of related practices.>

## Experiment

<Claim being tested. Runnable program or shell session. What to observe. One
variable to change and what should happen.>

```go
// experiment: <name>
package main
```

## Exercises

1. **Design.** <...>
2. **Debugging.** <A flawed implementation marked `// FLAWED: do not copy`, and the question.>
3. **Estimation.** <With numbers.>
4. **Implementation.** <...>

## Common misconceptions

- **"<Misconception>"** — <why it is wrong, and what is true.>

## Interview perspective

<Only where relevant. What strong interviewers ask; what a weak answer looks
like; what a strong answer demonstrates; traps; follow-ups.>

## Summary

<A few bullets. No new information.>

## Further reading

- *Title* — Author/Org (type). <Why it is worth reading.>
