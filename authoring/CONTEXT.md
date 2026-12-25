# Repository context map

Last checked on **2026-12-25**. This is a navigation aid for future sessions, not a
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
| Authoring procedure and module review | [AGENTS.md](../AGENTS.md): Working rules / Module review checklist / Leaving useful context |
| Curriculum intent or scope decisions | [AGENTS.md](../AGENTS.md) and the [roadmap](../docs/00-orientation/01-roadmap.md) |
| Stage/module outcomes and ordering | [Roadmap](../docs/00-orientation/01-roadmap.md) and the target module's `index.md` |
| Prerequisites or reuse between projects | [Dependency graph](../docs/00-orientation/02-dependency-graph.md), including concept threads |
| New chapter, project page, or checkpoint | [Style guide](STYLE_GUIDE.md) and the matching file in [templates/](templates/) |
| Project IDs, purpose, dependencies, definition of done | [Project catalogue](../docs/00-orientation/03-projects.md), then the project's linked module chapter |
| Go workspace and implementation conventions | [projects/README.md](../projects/README.md), [go.work](../projects/go.work), the affected `go.mod` and project README |
| Lab commands and required kernel/container flags | The specific chapter and lab source comments; [labs/README.md](../projects/labs/README.md) covers Modules 01–02; [Module 07](../projects/labs/07-storage-engines/README.md) and [Module 08](../projects/labs/08-databases/README.md) have their own lab guides |
| Learner progress or weak areas | [Knowledge map](../docs/00-orientation/08-knowledge-map.md); authoring completion does not mean learner mastery |
| Design questions to carry forward | [Engineering checklist](../docs/00-orientation/09-engineering-checklist.md) |
| Capstone direction and phases | [Capstone proposal](../docs/00-orientation/05-capstone.md) |
| Routing, sidebar, Markdown validation, styling | [docusaurus.config.ts](../docusaurus.config.ts), [sidebars.ts](../sidebars.ts), [custom.css](../src/css/custom.css) |

## State at exploration

Orientation is reviewed. Modules 01–08 are fully drafted with checkpoints and
self-review notes, awaiting learner review; Modules 09–23 have landing pages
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
| [07 Storage Engines](../docs/07-storage-engines/index.md) | Storage budgets, durability protocols, WAL, indexes, B-trees/LSMs, amplification, recovery/backups, reader lifetime and encoding. Ten labs: `projects/labs/07-storage-engines/`; P2.2–P2.4 specified. |
| [08 Databases](../docs/08-databases/index.md) | PostgreSQL 18 from query path to operations (layout, indexes, planner, MVCC, isolation, locks, WAL, replication, pooling, schema, partitioning), then NoSQL access patterns. Docker-based labs: `projects/labs/08-databases/`. |

Standalone modules currently contain just `README.md` and `go.mod`:

| Module | Curriculum specification |
|---|---|
| `projects/tcpserver/` · P1.1 | [TCP server](../docs/03-networking/15-project-tcp-server.md) |
| `projects/httpserver/` · P1.2 | [HTTP/1.1 server](../docs/03-networking/16-project-http-server.md) |
| `projects/connpool/` · P1.3 | [Connection pool](../docs/03-networking/17-project-connection-pool.md) |
| `projects/workerpool/` · P1.4 | [Worker pool and pipeline](../docs/05-go-concurrency/13-project-worker-pool.md) |
| `projects/ratelimit/` · P1.5 | [Rate limiter](../docs/05-go-concurrency/14-project-rate-limiter.md) |
| `projects/flagsvc/` · P2.1 | [Config and feature-flag service](../docs/06-go-production/15-project-config-service.md) |
| `projects/wal/` · P2.2 | [Recoverable WAL](../docs/07-storage-engines/11-project-wal.md) |
| `projects/minikv/` · P2.3 | [LSM KV engine](../docs/07-storage-engines/12-project-minikv.md) |
| `projects/btree/` · P2.4 | [COW B+ tree](../docs/07-storage-engines/13-project-btree.md), recommended/optional |

The remaining project names in `projects/README.md` describe future work, not
existing code. Project implementations eventually need `DESIGN.md`, `REPORT.md`,
race-clean tests, and failure injection; small chapter labs have a different bar.

## Next curriculum entry point

When asked to continue authoring, STATUS currently points to
[09 Caching](../docs/09-caching/index.md). Its 9-entry chapter plan is tentative
and comes with two project pages, P1.6 and P2.5.

Read targeted prerequisites rather than all previous modules:

- [08/01 Query path](../docs/08-databases/01-executing-a-query.md) for what a cache
  saves, and [08/10 Pooling](../docs/08-databases/10-connection-pooling.md) for what
  a database does when a cache disappears.
- [08/09 Replication](../docs/08-databases/09-replication-and-failover.md) and
  [08/11 Schema design](../docs/08-databases/11-schema-design.md) for stale reads and
  copies as caches.
- [08/12 Sharding](../docs/08-databases/12-partitioning-and-sharding.md) for the slot
  and ring arithmetic that P2.5 reuses.
- [06/10 Resilience](../docs/06-go-production/10-client-resilience.md) and
  [05/06 Lock contention](../docs/05-go-concurrency/06-lock-scope-and-contention.md) for
  stampedes and sharded maps.

## Verification and environment pitfalls

Site scripts are in [package.json](../package.json). The site renders only
`docs/`, served from the site root; there is no blog or custom React page application.
Numeric filename prefixes determine ordering and are stripped from URLs. The
sidebar is autogenerated. `authoring/`, root guides and `projects/` are outside
the rendered curriculum. The site is public at
<https://hrtsegv.github.io/backend-mastery/>: pushes to `main` that touch site files
run [deploy-site.yml](../.github/workflows/deploy-site.yml). Local URLs therefore
also start with `/backend-mastery/`. If a build reports only the navbar links as
broken after `baseUrl` changes, the webpack cache is stale: run `npm run clear`.
`@mermaid-js/layout-elk` is a Mermaid bundling dependency; keep it even though
diagrams do not select that layout.

Broken Markdown links and site links fail `npm run build`; broken anchors warn
and should be fixed. A previous build failed because YAML descriptions contained
an unquoted `: `, and an earlier wrapper hid the real nonzero exit code. See the
iteration 6 log before trusting historical validation claims.

The learner has chosen to stay on Go 1.26.6. If a newer Go is installed, prefix
checks with `GOTOOLCHAIN=go1.26.6`: Go 1.27 turns `jsonv2` on by default, which
breaks `06-go-production/serlab` for reasons unrelated to the change under test.

Two measurement mistakes have reached published chapters. A tail percentile needs
many samples beyond it (450 requests cannot support a p99.9). And with the
`powersave` governor, whichever benchmark runs first looks slow; warm the CPU and
interleave the candidates before claiming that one is faster.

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

Module 07's ten labs should pass under `-race`; they are not deliberate race
exercises. `devlab` (direct device reads) and `bboltlab` (pages per bbolt commit)
are real measurements. `wallab` is a bounded codec, and `crashlab`, `amplab`, `indexlab` and
`versionlab` use explicitly limited models. Their results do not validate a real
storage engine or hardware power-loss survival. Tail repair assumes an intact
durable prefix followed by interrupted append; arbitrary loss of acknowledged
tails needs independent committed-end evidence. Tables must filter tombstone
keys too, and view selection must pin resources before reclamation can race it.
P2.4 separates batch sequences from root generations and bounds metadata fallback:
corrupt dependencies of the selected valid root are errors, not implicit rollback.
COW checkpoints need metadata for their pinned view; process-local snapshot
handles do not survive reopen. Creation and checkpoint completion require durable
namespace publication as well as file contents.

Module 08's labs need Docker: `compose.yaml` there starts PostgreSQL 18.7, a
replica and PgBouncer on localhost ports 55432, 55433 and 56432, with Cassandra
behind the `nosql` profile. Run one measurement at a time. Several SQL scripts
print intended errors, and `isolab` contains transactions that are wrong on
purpose. Data-race checks pass for all its Go programs, but `go test` covers only
`shardlab`; the others are measurements that need the database. `failover.sh`
replaces the lab's replica volume. Keep PostgreSQL claims tied to version 18, and
rerun the scripts before changing the version. In SQL labs, a volatile function
such as `random()` in a `WHERE` clause turns a key lookup into a table scan, and
`VACUUM` cannot run in a multi-statement string.

[The Linux lab image](../projects/labs/linux/Dockerfile) supplies Go and tracing /
network inspection tools. Module 02 uses Linux build tags, `/proc` and cgroups;
Module 03's `tc netem` experiments require `NET_ADMIN`. Follow each experiment's
CPU, memory, PID and filesystem instructions. Windows-mounted directories can
distort Linux filesystem semantics; use the prescribed container filesystem for
I/O experiments.

Historical measurements use different machines: Modules 01–05 were authored on
Windows 11 / i7-11850H with Linux-container runs; Module 06 on Ubuntu 24.04 /
Ryzen 7 5800U. Timing resolution, CPU clock regimes and race-detector availability
differ. Module 07 runs use the same Linux machine family as Module 06: Go 1.26.6,
Linux 6.8.0-124, ext4 for `/tmp` file experiments. One-run timings are illustrative;
model counts and actual codec byte counts are labeled separately. Preserve those
provenance labels and check the current environment.
STATUS leaves rewriting the Windows-oriented learner setup to the learner;
this context guide does not change that decision.

## Keeping this map useful

Update this file when directories, project implementation state, verification
conventions or durable pitfalls change. Keep current progress and the session
history in STATUS. Keep the learner's mastery in the knowledge map. Add concise
entry points instead of accumulating copies of chapters, logs or tool output.
