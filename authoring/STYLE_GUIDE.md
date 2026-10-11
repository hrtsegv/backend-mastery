# Style Guide

How curriculum content is written. This is binding for every chapter, project page, and checkpoint. `AGENTS.md` summarizes it; this file is the full version.

## Voice

Write as an exceptional senior/principal engineer teaching an experienced engineer. Precise, technical, practical, honest about complexity, opinionated when justified, explicit about trade-offs.

**Do not:** use motivational fluff, generic career advice, beginner explanations (unless a baseline must be established — then one paragraph), excessive repetition, "best practice" claims without reasoning, marketing language, or hedging that avoids taking a position.

**Do:** state the mechanism, state the cost, state the failure mode, state when not to use it. When something is complicated, explain it carefully. When something is simple, say it once.

The reader is a professional with several years of production Go experience. Establish familiar baselines in a sentence or a short paragraph and move immediately to why/how/trade-offs/failure/scale/internals.

## The problem-first structure

Organize around engineering problems and mental models, never around a product. Products (Redis, Kafka, PostgreSQL, Kubernetes) appear as *concrete implementations* of an idea, introduced after the idea.

Wherever possible, introduce a mechanism through a failure ("twenty instances all believe they own the job — what goes wrong?") and derive the mechanism from the failure.

## The chapter loop

Chapters follow, as far as practical:

**Concept → Example → Reasoning → Implementation → Experiment → Exercise → Reflection**

Not every chapter has every step; every chapter has at least one active step (an experiment, an exercise, or a predict-first prompt). Pure reading chapters are a last resort and must be short.

## Recurring sections

Use these headings where they apply, in this form, so readers learn to expect them:

- `## Predict first` — a short prompt to answer before reading on. Placed before an explanation whose answer is surprising.
- `## The question framework` (or woven into the text) — why does this exist / what problem / what assumptions / what cost / what happens when it fails / at 10× / at 100× / under partial failure / alternatives / when not.
- `## What breaks this design?` — mandatory in architecture and design chapters: bottlenecks, failure modes, scaling limits, consistency problems, operational complexity, security, cost; then how the design evolves.
- `## Experiment` — runnable; states the claim, the command or program, what to observe, what to change.
- `## Exercises` — typed: *design*, *debugging*, *estimation*, *implementation*, *performance*, *failure injection*, *code review*.
- `## Common misconceptions` — where they exist.
- `## Interview perspective` — what strong interviewers ask, what weak answers look like, what a strong answer demonstrates, common traps, follow-ups. Only where relevant; do not force it.
- `## Summary` — a few sentences or bullets; no new information.
- `## Further reading` — see sourcing.

Module landing pages have `## You should be able to` at the top (capabilities, measurable), and the module's final chapter is a checkpoint (see templates).

## Claim tags

Every non-obvious claim about system behavior carries a tag, inline, in bold:

- **[Guaranteed]** — specified behavior (spec, documented contract, memory model, RFC).
- **[Implementation detail]** — true of a named version/implementation; say which; may change.
- **[Common practice]** — convention, not guarantee.
- **[Approximation]** — a simplified model; say where it breaks.

Never present an implementation detail as a guarantee. Never invent a technical detail; if unsure, say what is known and what would have to be checked, and how.

## Cargo-cult labels

When discussing an industry practice, classify it explicitly: *useful abstraction*, *implementation detail*, *convention*, *historical artifact*, *trade-off*, *workaround*, or *production pattern* — and say why.

## Numbers

Use real numbers: request rates, latencies, core counts, bandwidths, sizes. Estimation exercises appear throughout, not only in Module 01. Show the arithmetic. State error bars or the assumptions that dominate.

## Sourcing

Prefer, in order: official documentation, academic papers, original project documentation, engineering blogs from major companies, source code, respected books. For foundational concepts favor timeless explanations. For version-dependent details, name the version.

`## Further reading` entries have the form: *Title — Author/Org (type: paper / docs / blog / source / book), one line on why it is worth reading.* Link when a stable URL exists. Do not pad; three excellent references beat ten adequate ones.

## Code

- Go is the implementation language. Code samples are complete enough to run or are clearly marked as fragments.
- Follow standard Go style. Match the conventions of the `projects/` codebase.
- Deliberately flawed code for exercises is labeled `// FLAWED: do not copy` at the top.
- Shell sessions show the command and the relevant output, trimmed.
- Prefer showing a measurement over asserting a performance claim.

## Diagrams

Mermaid, in fenced blocks. Use diagrams for architecture, network flows, replication, consensus, database internals, queues, request lifecycles, concurrency, and failure scenarios — when they clarify. Do not decorate. Sequence diagrams for protocols and timelines; flowcharts for architecture and data flow; state diagrams for state machines.

## Markdown / MDX conventions

The site is Docusaurus 3 with MDX 3. Consequences:

- Bare `{`, `}`, and `<` followed by a letter are interpreted as JSX/expressions. Put them in code spans or code blocks. `<-` and `->` are safe in code spans; write Go channel operations in code.
- Admonitions: `:::note`, `:::tip`, `:::info`, `:::warning`, `:::danger`, with an optional title: `:::tip[Predict first]`.
- Collapsible solutions: HTML `<details><summary>Solution</summary>` … `</details>` with a blank line after `<summary>` before Markdown content.
- Cross-references are relative file links to the `.md` file: `[MVCC](../08-databases/05-mvcc.md)`. The build fails on broken links — that is intentional.
- Headings: one `#` (the title, usually from frontmatter), then `##`/`###`. Do not skip levels.
- Frontmatter on every page: `title`, `description` (one sentence); `sidebar_label` when the title is long — **except on module `index.md` pages**: the sidebar shows the `_category_.json` label for the module, and a `sidebar_label` on the index doc overrides it while the module has no other chapters (Docusaurus collapses a one-doc category into a doc link and prefers the doc's own label).
- File names: `NN-kebab-case.md`, numbered by position within the module; `index.md` for the module landing page. Docusaurus strips the number from the URL.
- Tables scroll horizontally on narrow screens; wide comparison tables are fine.

## Length

As long as the material needs and no longer. Thirty pages of deep material beat a hundred of superficial ones. Do not pad with repetition. Do not truncate an important explanation because the curriculum is large.

## Difficulty

The curriculum is meant to be uncomfortable in places. When a topic is genuinely advanced, say so. Challenge assumptions; point out misconceptions; give exercises that expose gaps. Competence over comfort.
