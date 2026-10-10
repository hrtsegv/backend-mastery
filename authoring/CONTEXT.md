# Repository context map

Explored on **2026-10-11**. This is a navigation aid for future sessions, not a
second progress tracker. Start with [AGENTS.md](../AGENTS.md); use
[STATUS.md](STATUS.md) for live authoring status and next work.

## What is being built

An advanced curriculum for an experienced professional Go backend engineer.
The outcome is the ability to understand complex backend systems, reason about
load and failure, implement improvements in Go, measure them, and explain the
decisions. System-design interview skill follows from that competence.

The learning loop is Concept → Example → Reasoning → Implementation → Experiment
→ Exercise → Reflection. Chapters explain mechanisms through concrete failures,
costs, assumptions, and alternatives. Projects give the learner implementation
work; labs provide runnable evidence for the text.

There are seven stages and 23 numbered modules, plus orientation. The proposed
capstone is **Sluice**, a distributed event streaming platform built from earlier
components; it is a proposal, not an existing service.

## Where to look for a task

| Task or question | Read first |
|---|---|
| Current status, next module, previous review findings | [STATUS.md](STATUS.md): Modules / Next up; the relevant session-log entry |
| Full authoring procedure and module review | [CLAUDE.md](../CLAUDE.md): How a session should proceed / Module review checklist |
| Curriculum intent or scope decisions | [Original specification](<../Backend Engineering Mastery — Project Instructions.md>); its numbered headings allow targeted reading |
| Stage/module outcomes and ordering | [Roadmap](../docs/00-orientation/01-roadmap.md) and the target module's `index.md` |
| Prerequisites or reuse between projects | [Dependency graph](../docs/00-orientation/02-dependency-graph.md), including concept threads |
| New chapter, project page, or checkpoint | [Style guide](STYLE_GUIDE.md) and the matching file in [templates/](templates/) |
| Project IDs, purpose, dependencies, definition of done | [Project catalogue](../docs/00-orientation/03-projects.md), then the project's linked module chapter |
| Go workspace and implementation conventions | [projects/README.md](../projects/README.md), [go.work](../projects/go.work), the affected `go.mod` and project README |
| Lab commands and required kernel/container flags | The specific chapter and lab source comments; [labs/README.md](../projects/labs/README.md) only covers Modules 01–02 |
| Learner progress or weak areas | [Knowledge map](../docs/00-orientation/08-knowledge-map.md); authoring completion does not mean learner mastery |
| Design questions to carry forward | [Engineering checklist](../docs/00-orientation/09-engineering-checklist.md) |
| Capstone direction and phases | [Capstone proposal](../docs/00-orientation/05-capstone.md) |
| Routing, sidebar, Markdown validation, styling | [docusaurus.config.ts](../docusaurus.config.ts), [sidebars.ts](../sidebars.ts), [custom.css](../src/css/custom.css) |

## State at exploration

Orientation is reviewed. Modules 01–06 are fully drafted with checkpoints and
self-review notes, awaiting learner review; Modules 07–23 have landing pages
only. Stage-end grand checkpoints are not yet written, apart from the defined
graduation assessments. Use STATUS for subsequent changes.

| Existing module | Main context and runnable code |
|---|---|
| [01 Engineering Foundations](../docs/01-engineering-foundations/index.md) | Estimation, Little's Law, latency distributions, failure and trade-off reasoning, source reading, experiment discipline. Labs: `projects/labs/01-foundations/`. |
| [02 Operating Systems](../docs/02-operating-systems/index.md) | Processes, memory, descriptors, syscalls, sockets/netpolling, page cache/write path, filesystems, signals, cgroups, observation. Linux-only labs: `projects/labs/02-operating-systems/`. |
| [03 Networking](../docs/03-networking/index.md) | Request path through TCP, DNS, TLS, HTTP versions, pooling, proxies, discovery and diagnosis. Labs: `projects/labs/03-networking/`; P1.1–P1.3 specified. |
| [04 Go Runtime](../docs/04-go-runtime/index.md) | Layout, escape, GC, scheduler, channels, synchronization, memory model, dispatch, context, measurement. Labs: `projects/labs/04-go-runtime/`. |
| [05 Go Concurrency](../docs/05-go-concurrency/index.md) | Ownership, cancellation, bounds/backpressure, pipelines, contention, deadlocks, races, time, shutdown, structured concurrency and testing. Labs: `projects/labs/05-go-concurrency/`; P1.4–P1.5 specified. |
| [06 Go Production Engineering](../docs/06-go-production/index.md) | Package/API/error/config design, HTTP/gRPC, serialization, pools, resilience, observability, testing, dependencies and release. Labs: `projects/labs/06-go-production/`; P2.1 specified. |

Standalone modules currently contain just `README.md` and `go.mod`:

| Module | Curriculum specification |
|---|---|
| `projects/tcpserver/` · P1.1 | [TCP server](../docs/03-networking/15-project-tcp-server.md) |
| `projects/httpserver/` · P1.2 | [HTTP/1.1 server](../docs/03-networking/16-project-http-server.md) |
| `projects/connpool/` · P1.3 | [Connection pool](../docs/03-networking/17-project-connection-pool.md) |
| `projects/workerpool/` · P1.4 | [Worker pool and pipeline](../docs/05-go-concurrency/13-project-worker-pool.md) |
| `projects/ratelimit/` · P1.5 | [Rate limiter](../docs/05-go-concurrency/14-project-rate-limiter.md) |
| `projects/flagsvc/` · P2.1 | [Config and feature-flag service](../docs/06-go-production/15-project-config-service.md) |

The remaining project names in `projects/README.md` describe future work, not
existing code. Project implementations eventually need `DESIGN.md`, `REPORT.md`,
race-clean tests, and failure injection; small chapter labs have a different bar.

## Next curriculum entry point

When asked to continue authoring, STATUS currently points to
[07 Storage Engines](../docs/07-storage-engines/index.md). Its 11-entry chapter
plan is tentative; project pages will also be needed for P2.2 WAL and P2.3
`minikv`, with optional P2.4 on-disk B-tree.

Read targeted prerequisites rather than all previous modules:

- [02/07 Page cache and write path](../docs/02-operating-systems/07-page-cache-and-the-write-path.md)
  and [02/08 Filesystems](../docs/02-operating-systems/08-filesystems.md) for write,
  sync, rename and crash semantics.
- Module 05's relevant concurrency chapters for engine ownership and bounds.
- [06/12 Testing](../docs/06-go-production/12-testing-in-go.md) and
  [04/11 Measurement toolkit](../docs/04-go-runtime/11-measurement-toolkit.md) for
  test and measurement discipline; [06/14 Build and release](../docs/06-go-production/14-build-and-release.md)
  when specifying reproducibility.

No Module 07 chapters or project implementations were added during exploration.

## Verification and environment pitfalls

Site scripts are in [package.json](../package.json). The site renders only
`docs/`, served from `/`; there is no blog or custom React page application.
Numeric filename prefixes determine ordering and are stripped from URLs. The
sidebar is autogenerated. `authoring/`, root guides and `projects/` are outside
the rendered curriculum. The hosting URL is still a placeholder; no deployment
workflow is present in the explored tree. `@mermaid-js/layout-elk` is a Mermaid
bundling dependency; keep it even though diagrams do not select that layout.

Broken Markdown links and site links fail `npm run build`; broken anchors warn
and should be fixed. A previous build failed because YAML descriptions contained
an unquoted `: `, and an earlier wrapper hid the real nonzero exit code. See the
iteration 6 log before trusting historical validation claims.

Go checks must name a module or run inside one. A blanket race run over all labs
is expected to report teaching examples:

- `04-go-runtime/memlab` deliberately races; its counter test logs lost updates
  rather than asserting the expected count.
- `05-go-concurrency/racelab` deliberately races; its `sync.Map` check-then-act
  example loses updates while the race detector remains silent.
- `06-go-production/testlab` keeps a boundary bug in `ParseRange` and a corrected
  `ParseRangeFixed`. The `findbug` build tag enables the deliberately failing
  boundary sweep; `weak` enables a coverage demonstration. Do not silently
  replace the teaching implementation with the fixed one.
- `05-go-concurrency/racelab/testdata/` includes nested modules for old loop-variable
  semantics and vet demonstrations; preserve their separate language versions.
- The iteration 6 log records pre-existing unreachable code in
  `02-operating-systems/heapvsrss/main.go` as a vet finding. Recheck it if relevant;
  do not describe all-lab vet as clean without addressing it.

Module 06's labs use gRPC/protobuf, OpenTelemetry and `x/net`, `x/sync`, `x/sys`;
inspect [labs/go.mod](../projects/labs/go.mod) for actual versions. Generated gRPC
files in `06-go-production/grpclab/orderpb/` are committed intentionally. Edit
`order.proto` and follow the generation command in `grpclab/main.go` when the
schema changes, rather than editing generated Go files by hand.

[The Linux lab image](../projects/labs/linux/Dockerfile) supplies Go and tracing /
network inspection tools. Module 02 uses Linux build tags, `/proc` and cgroups;
Module 03's `tc netem` experiments require `NET_ADMIN`. Follow each experiment's
CPU, memory, PID and filesystem instructions. Windows-mounted directories can
distort Linux filesystem semantics; use the prescribed container filesystem for
I/O experiments.

Historical measurements use different machines: Modules 01–05 were authored on
Windows 11 / i7-11850H with Linux-container runs; Module 06 on Ubuntu 24.04 /
Ryzen 7 5800U. Timing resolution, CPU clock regimes and race-detector availability
differ. Preserve those provenance labels and check the current environment.
STATUS leaves rewriting the Windows-oriented learner setup to the learner;
this context guide does not change that decision.

## Keeping this map useful

Update this file when directories, project implementation state, verification
conventions or durable pitfalls change. Keep current progress and the session
history in STATUS. Keep the learner's mastery in the knowledge map. Add concise
entry points instead of accumulating copies of chapters, logs or tool output.
