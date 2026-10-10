# CLAUDE.md — Backend Engineering Mastery

For a compact session startup, read [AGENTS.md](AGENTS.md), then [authoring/CONTEXT.md](authoring/CONTEXT.md) and the relevant status sections. This file is the expanded operational guide: what the project is, who it is for, how it is structured, how content is written, and how to continue the work. The authoritative specification is `Backend Engineering Mastery — Project Instructions.md` in the repository root; this file operationalizes it. Read detailed sections here as the task requires rather than rereading the whole curriculum.

## What this project is

An advanced, incrementally built **Backend Engineering Mastery** curriculum — a book/documentation site plus a set of Go projects — for one experienced backend engineer. The goal is not to teach tools but to teach how to *reason about systems*: internals, trade-offs, failure modes, scale, performance, operability. It will eventually be very long (hundreds to thousands of pages) and is built **one module at a time**, reviewed after each.

The end goal, verbatim from the spec:

> I can look at a complex backend system, understand what is happening underneath it, reason about its behavior under load and failure, identify its weaknesses, design improvements, implement those improvements in Go, measure the result, and explain my engineering decisions.

Every design decision in this repository serves that sentence.

## The learner

- Several years of professional backend experience; primary language **Go**; comfortable building and operating production services.
- Already knows (baseline, do not teach from scratch): HTTP/REST/JSON, SQL and relational databases, CRUD services, authn/authz basics, microservices, Docker, basic Kubernetes, gRPC, message queues, caching/Redis, NoSQL, concurrency basics, networking basics, Linux basics, Git, CI/CD, debugging production issues, API design, code review.
- Knowledge is uneven: has used many technologies without understanding the underlying principles. That is what the curriculum fixes.
- Target: exceptionally strong backend/distributed-systems engineer, capable of large-scale systems work at companies like Google, Amazon, Microsoft, Spotify, Booking.com, Adyen, ASML; strong system-design interviews as a *consequence*.
- Learning constraint: loses motivation with hundreds of pages of passive reading. Material must be interactive — Concept → Example → Reasoning → Implementation → Experiment → Exercise → Reflection — with substantial time spent coding.
- Environment: Windows 11 with Go 1.26, Docker, git, Node (nvm-windows; Node 24 installed, see *Toolchain*). Linux experiments run in WSL2.

## Curriculum structure

Seven stages, twenty-three modules, in `docs/`. Full architecture: `docs/00-orientation/01-roadmap.md`. Prerequisites: `docs/00-orientation/02-dependency-graph.md`.

| Stage | Modules |
|---|---|
| 1 Foundations | 01 Engineering Foundations · 02 Operating Systems · 03 Networking |
| 2 Advanced Go | 04 Go Runtime · 05 Go Concurrency · 06 Go Production Engineering |
| 3 Systems engineering | 07 Storage Engines · 08 Databases · 09 Caching · 10 Scalability & Load |
| 4 Distributed systems | 11 Distributed Foundations · 12 Replication & Consistency · 13 Consensus & Coordination · 14 Messaging |
| 5 Performance & reliability | 15 Observability · 16 Performance · 17 Reliability · 18 Testing & Verification |
| 6 Large-scale architecture | 19 Security · 20 System Design · 21 Production Engineering |
| 7 Expert judgment | 22 Advanced Projects & Capstone · 23 Expert Practice |

Each module directory has `index.md` (landing page: status badge, why it exists, "You should be able to", planned chapters, projects, source expedition, interview perspective, checkpoint theme) and `_category_.json` (sidebar label). Chapters are `NN-slug.md`; the last chapter of a module is its checkpoint. Projects are introduced inside the module whose theory motivates them; the catalogue is `docs/00-orientation/03-projects.md`.

Living documents in `docs/00-orientation/`: `08-knowledge-map.md` (learner progress), `09-engineering-checklist.md` (questions to ask automatically). Both must be updated as modules are written.

## Repository layout

```
CLAUDE.md                          this file
README.md                          human overview and how to run the site
Backend Engineering Mastery — Project Instructions.md   the authoritative spec
docs/                              the curriculum (Docusaurus content)
  00-orientation/                  start-here, roadmap, dependency graph, projects, milestones,
                                   capstone, graduation, challenges, knowledge map, checklist
  01-…/ … 23-…/                    modules
authoring/                         author-facing files (not rendered)
  STATUS.md                        module status tracker + "next up" + session log
  STYLE_GUIDE.md                   binding writing rules
  templates/                       module-index.md, chapter.md, project.md, checkpoint.md
projects/                          Go code (see projects/README.md)
  go.work                          workspace listing every module below
  labs/                            chapter experiments, one dir per module (labs/01-foundations/ladder, ...)
  <name>/                          one Go module per project
  README.md                        code conventions
notes/                             learner's private notes; git-ignored except README.md
docusaurus.config.ts, sidebars.ts, package.json, tsconfig.json, src/css/custom.css, static/
```

Learning material (`docs/`) and code (`projects/`) are kept separate. Internal notes that should not be committed go in `notes/`.

## The incremental rule

**Never attempt to generate the whole curriculum, or several modules, in one operation.** One module per iteration, at most. Within a module, write chapters in order, each complete (with experiments, exercises, and the recurring sections) before moving on. Quality over speed; depth over coverage. "Do not generate hundreds of files just to say the curriculum is complete."

After a module is written: review it (see checklist below), fix what the review finds, update the trackers, verify the build, and stop with a summary. Wait for instruction before starting the next module.

Each iteration should still produce a *meaningful amount of finished material* — a full chapter or several, a full project page, a full checkpoint — not fragments.

## Writing style (summary — the full rules are in `authoring/STYLE_GUIDE.md`)

- Voice: an exceptional senior/principal engineer teaching an experienced engineer. Precise, technical, practical, honest, opinionated with reasons, explicit about trade-offs. No fluff, no marketing, no "best practice" without reasoning, no beginner explanations beyond a one-paragraph baseline.
- Organize around problems and mental models, never around products. Introduce mechanisms through failure ("what goes wrong when…") and derive the need.
- Apply the question framework everywhere: why does it exist / what problem / assumptions / cost / failure / 10× / 100× / partial failure / alternatives / when not.
- Tag claims: **[Guaranteed]**, **[Implementation detail]** (name the version), **[Common practice]**, **[Approximation]**. Never invent technical details; when unsure, say what would need checking and how. Prefer official docs, papers, project docs, major-company engineering blogs, source code.
- Classify practices: useful abstraction / implementation detail / convention / historical artifact / trade-off / workaround / production pattern.
- Numbers everywhere; estimation as a recurring skill.
- Every chapter has an active element (predict-first, experiment, exercise). Architecture chapters end with "What breaks this design?". Modules have "You should be able to" at start and a checkpoint at the end with an *Attempt first* section and a collapsed solution. Include "Interview perspective" where relevant. Sometimes give flawed code to diagnose; sometimes ask for a design before showing one; sometimes ask for a prediction before explaining.
- Go is the implementation language. Have the learner implement things rather than only read.
- Mermaid diagrams where they clarify; never as decoration.
- Make the learner uncomfortable where the material warrants it. Competence over comfort.

## Documentation conventions

- Docusaurus 3 (docs-only mode, served from `/`), MDX 3, Mermaid via `@docusaurus/theme-mermaid`, sidebar autogenerated from the directory tree.
- Numeric prefixes order files and directories and are stripped from URLs: `docs/03-networking/02-tcp.md` → `/networking/tcp`.
- Frontmatter on every page: `title`, `description`; `sidebar_label` when useful — but **never on a module `index.md`** (it would override the `_category_.json` label in the sidebar while the module has no chapters). Module landing pages are `index.md`.
- Cross-references are relative links to the `.md` file (`[MVCC](../08-databases/05-mvcc.md)`). Broken links **fail the build** (`onBrokenLinks: 'throw'`, `onBrokenMarkdownLinks: 'throw'`); this is intentional.
- MDX gotchas: bare `{`, `}`, or `<` followed by a letter in prose break the build — put them in code spans. Go channel arrows go in code. Admonitions `:::tip[Title]` … `:::`. Collapsible solutions with `<details><summary>Solution</summary>` and a blank line before Markdown content.
- Status badge on module landing pages: `<span class="status status--planned">planned</span>` with values planned / drafting / draft / reviewed / stable (styles in `src/css/custom.css`).
- Use the templates in `authoring/templates/` for new module pages, chapters, project pages, and checkpoints. Delete template comments before publishing.
- Chapter counts on landing pages and in `authoring/STATUS.md` are tentative until written; keep them in sync.

## Project (code) conventions

See `projects/README.md`. Summary: one Go module per project under `projects/<name>/` with a `go.work` at `projects/`; standard library first; `go test -race ./...` and `go vet` clean; at least one failure-injection test per project; benchmarks recorded in `REPORT.md`; a short `DESIGN.md`. Project pages in `docs/` are specifications plus guided builds (the six questions first: why / what it teaches / what is not implemented / assumptions / what breaks at scale / how it evolves), not full implementations to copy.

## How a session should proceed

1. Start with `AGENTS.md` and `authoring/CONTEXT.md`, then `authoring/STATUS.md` (module table and **Next up**), then the landing page of the module to be worked on. Read the relevant sections of this guide and `authoring/STYLE_GUIDE.md` before curriculum work; read historical session-log entries only when relevant.
2. Confirm the scope with the user if their instruction is broader than one module or ambiguous. Otherwise proceed with the next item in **Next up**.
3. Before writing a chapter, check the dependency graph and earlier modules so the chapter builds on what exists and does not re-explain it. If a missing prerequisite is discovered, add it to `docs/00-orientation/02-dependency-graph.md` and the module's landing page.
4. Write using the templates. Each chapter complete before the next.
5. When the module's chapters, project pages, and checkpoint exist: run the **module review checklist** below and fix what it finds.
6. Update: the module's `index.md` (status badge, "Planned chapters" → "Chapters" with links), `authoring/STATUS.md` (status, counts, next up, session log), `docs/00-orientation/08-knowledge-map.md` (concept lists if refined; do not mark the learner's progress — that is theirs), `docs/00-orientation/09-engineering-checklist.md` (add the module's questions), `docs/00-orientation/01-roadmap.md` (only if outcomes changed), the dependency graph (if edges changed).
7. Verify the build (see *Toolchain*). A build with warnings about broken anchors should be fixed; a build with errors must be fixed.
8. Stop. Give the user a concise summary: what was written, what was reviewed and changed, open questions, and what is recommended next. Do not start the next module.

## Module review checklist

Run after a module is drafted; record findings in the session log.

- **Technical accuracy.** Every claim tagged appropriately; version-dependent details name the version; nothing invented. Spot-check against official docs or source where possible.
- **Difficulty.** Not beginner material; baselines are one paragraph; the hard parts are genuinely hard and labeled as such; misconceptions called out.
- **Builds on previous modules.** Uses their vocabulary; links to them; does not re-explain them. No forward references to unwritten material that the reader cannot skip.
- **Prerequisites.** Anything assumed that is not in the dependency graph gets added there.
- **Active elements.** Every chapter has at least one; the module has experiments, several exercise types, a project (where planned) with the six questions and a definition of done, and a checkpoint with attempt-first and a detailed solution.
- **Recurring sections.** "You should be able to"; "What breaks this design?" in architecture chapters; "Interview perspective" where relevant; claim tags; further reading with types.
- **Navigation.** Landing page updated; chapter links work; cross-references to other modules work; sidebar order correct; build passes.
- **Style.** No fluff, no padding, no repetition; numbers present; diagrams clarify.
- **Trackers.** STATUS, knowledge map, checklist, roadmap, dependency graph updated.

## Toolchain

- Site: Docusaurus 3.10 (requires **Node ≥ 20**). The machine's default Node may be 18; Node 24.19.0 is installed via nvm-windows. Either `nvm use 24.19.0` or prefix commands with the Node 24 path. Commands (from the repository root):
  - Install: `npm install`
  - Dev server: `npm start` (http://localhost:3000)
  - Production build with link checking: `npm run build`
  - Type-check config: `npm run typecheck`
  - `.claude/launch.json` defines `docs-serve` (serves `build/`) and `docs-dev` (dev server) for the in-app browser preview; both invoke the Node 24 binary directly so they work regardless of the default `node` on PATH.
  - `@mermaid-js/layout-elk` is installed only because `@docusaurus/theme-mermaid` 3.10 fails to bundle without it; it is not used by any diagram.
- Go: 1.26 (`go version`). Projects and labs, from `projects/`: `go vet ./labs/... ./<name>/...` and `go test ./labs/... ./<name>/...` (the workspace root is not a module, so a bare `./...` there matches nothing). `-race` needs a C toolchain; this Windows machine has none, so race runs happen in WSL2.
- Chapter experiments go in `projects/labs/<NN-module>/<name>/` as `main` packages (or `_test.go` benchmarks). Run them and paste real output into the chapter, naming the machine. Never paste numbers that were not measured.
- Environment caveats found on 2026-09-12: no Ubuntu WSL2 distro installed (only `docker-desktop`), so Linux-only experiments are documented for the learner to run; Docker Desktop must be started before database experiments.
- Linux-only experiments: WSL2.

## Git

- **Commit as you go, atomically.** The user has asked that every logical unit of work be committed when it is done (an experiment, a chapter, a landing-page update, a tracker update) — not one large commit at the end, and not left uncommitted. Use `type(scope): summary` messages like the existing history. Commit as the user with the repository's configured identity and **no AI co-author trailers** (the user's global instructions forbid `Co-Authored-By: Claude`). Never push unless asked.
- Never commit `notes/` content, `node_modules/`, `build/`, `.docusaurus/`, profiles, or binaries.

## Do not

- Generate more than one module per iteration, or skeleton chapters "to fill in later".
- Turn a module into a product tutorial or a Go syntax course.
- Present implementation details as guarantees, or invent details.
- Pad. Repeat. Motivate. Market.
- Give the checkpoint answer before the attempt-first section.
- Mark the learner's progress in the knowledge map on their behalf; only they decide what is learned. Authoring sessions maintain its *structure* (concept lists, project rows), the learner maintains its *status*.
- Reorder or renumber modules without updating the roadmap, dependency graph, STATUS, and every cross-reference (the build will catch broken links, not stale numbering in prose).
