# Repository context map

Last checked on **2026-12-30**. This is a navigation aid for future sessions, not a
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
| Lab commands and required kernel/container flags | The specific chapter and lab source comments; [labs/README.md](../projects/labs/README.md) covers Modules 01–02 and the two grand checkpoint labs; Modules 07 to 23 each have a lab guide `projects/labs/<NN-module>/README.md` |
| Learner progress or weak areas | [Knowledge map](../docs/00-orientation/08-knowledge-map.md); authoring completion does not mean learner mastery |
| Design questions to carry forward | [Engineering checklist](../docs/00-orientation/09-engineering-checklist.md) |
| Capstone direction and phases | [Capstone proposal](../docs/00-orientation/05-capstone.md) |
| Routing, sidebar, Markdown validation, styling | [docusaurus.config.ts](../docusaurus.config.ts), [sidebars.ts](../sidebars.ts), [custom.css](../src/css/custom.css) |

## State at exploration

Orientation is reviewed. Modules 01–23 are fully drafted with checkpoints and
self-review notes, awaiting learner review. The grand checkpoints of [Stage 1](../docs/03-networking/19-grand-checkpoint-stage-1.md)
and [Stage 2](../docs/06-go-production/17-grand-checkpoint-stage-2.md) are drafted. The learner
wants those of Stages 3 to 6 after Module 23, so they are what is left. The graduation assessments are defined.
Use STATUS for subsequent changes.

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
| [09 Caching](../docs/09-caching/index.md) | Hit-ratio arithmetic, placement and HTTP, strategies, invalidation races, eviction, stampedes and hot keys, load-bearing caches, Redis/Memcached, when not to cache. Labs, partly Docker-based: `projects/labs/09-caching/`; P1.6 and P2.5 specified. |
| [10 Scalability & Load](../docs/10-scalability/index.md) | Queueing, capacity plans, bottlenecks, scaling out, partition keys, hashing and membership changes, load balancing, backpressure, distributed limits, admission control, metastable failures. Mostly simulations in virtual time on a shared simulator: `projects/labs/10-scalability/`. |
| [11 Distributed Foundations](../docs/11-distributed-foundations/index.md) | The unknown outcome, failure models, clocks, logical time, delivery and idempotency keys, retries along a chain, SWIM and phi, split brain and fencing, CAP/PACELC, the end-to-end argument. `projects/labs/11-distributed-foundations/` (only `keylab` needs a server); P2.6 specified. |
| [12 Replication & Consistency](../docs/12-replication-and-consistency/index.md) | Failover losses and W + F > N, session guarantees, models as sets of histories, Porcupine, isolation vs. consistency, quorums and ABD, CRDTs, repeated fencing tokens, newest term vs. longest log, regions, escrow. `projects/labs/12-replication-and-consistency/` (`jepsenlab` and `forklab` need PostgreSQL with its replica); P3.1 specified. |
| [13 Consensus & Coordination](../docs/13-consensus-and-coordination/index.md) | The consensus problem, Paxos, Raft (elections, safety, snapshots, members, reads), etcd in production, 2PC and Percolator, sagas, locks with fencing on writes and reads, single writers, exactly-once effects. `projects/labs/13-consensus-and-coordination/` (`etcdlab`, `locklab` and `preparelab` need its own `compose.yaml`); P3.2–P3.4 specified. |
| [14 Messaging & Event-Driven Systems](../docs/14-messaging/index.md) | Kafka 4.4 in depth (files, ISR, idempotence and transactions, groups, rebalancing), compared with RabbitMQ, NATS and SQS; retries versus order, lag, outbox and CDC, event sourcing, schemas, event time. `projects/labs/14-messaging/` (nine of 13 labs need its own `compose.yaml`); P2.7 and P3.5 specified. |
| [15 Observability](../docs/15-observability/index.md) | Wide events, logging that blocks, Prometheus counters and cardinality, classic and native histograms, traces and links, head and tail sampling, the OpenTelemetry SDK's silent losses, burn-rate alerts with tests, a debugging method with four incidents, flight recorder, cost. `projects/labs/15-observability/` (`countlab`, `cardlab` and `shoplab` need its own `compose.yaml`); the instrumentation pass is specified. |
| [16 Performance Engineering](../docs/16-performance/index.md) | Shares and budgets, open and closed load tests with four tools, tail latency and hedging under load, what CPU profiles hide, garbage and `GOGC`/`GOMEMLIMIT`, the queue in front of the processor, hardware counters and memory layout, `sendfile` and compression as a calculation, round trips and row locks, false alarms of regression checks, a measured catalog of 20 optimizations. `projects/labs/16-performance/` (`rttlab` needs the database of `08-databases`; `rulelab` is the spoiler for the checkpoint); the performance pass is specified. |
| [17 Reliability Engineering](../docs/17-reliability/index.md) | What eight definitions of "available" see, error budgets as a decision, shared fate and startup circles, timeouts and retries over a call graph, bulkheads and the traps of a real breaker, health checks, cascades and starting from zero, backups that were restored, losing a region, chaos experiments, incidents and reports, operability review. `projects/labs/17-reliability/` (`restorelab` needs Docker; `blackoutlab` is the spoiler for the checkpoint); `internal/fault` is a TCP proxy for learners' own experiments, `internal/fleet` simulates a service behind a balancer; the reliability pass is specified. |
| [18 Testing & Verification](../docs/18-testing/index.md) | Which suite finds which of 24 errors, hidden inputs and `synctest`, template databases and what a rollback hides, one suite for fake and original, contracts, model tests with shortening, fuzz targets behind a checksum, a scheduler for races, power failure at every write, simulation from one seed, faults and load for history checks, leaks, flaky tests and the price of repeating. `projects/labs/18-testing/` (`suitelab` and `dblab` need Docker; `mysterylab` is the spoiler for the checkpoint); P3.6 specified. |
| [19 Security](../docs/19-security/index.md) | Threat models as an attack graph, sessions against tokens, OAuth with each defense alone and missing, mTLS and platform identity, forgotten permission checks and row-level security, order of a key change and envelopes, promises of cryptographic tools, ten kinds of injection, SSRF at the moment of connecting, differences between parsers, replay and expensive requests, whose code runs when, audit logs and base rates. `projects/labs/19-security/` (`rlslab` and `injectlab` need Docker; `reviewlab` is the spoiler for the checkpoint); the hardening pass over P2.1, P1.2 and P2.7 is specified. |
| [20 System Design](../docs/20-system-design/index.md) | A method in twelve steps with a one-page design sheet, which questions are worth asking, building blocks with CPU time per operation, limits by contract, the bill at three sizes; case studies URL shortener, unique IDs, rate limiter, feature flags, service discovery, lock service (part 1), distributed cache, message log, metrics, logs, event processing, object storage, search (part 2), notifications, job scheduler, chat, booking, payments, API gateway (part 3); ten decisions with the number that flips each, the design interview. `projects/labs/20-system-design/` (`blocklab` needs Docker and Linux, `serieslab` Linux and 1 GB of disk, `gatelab` and `eightlab` Linux; `ranklab` searches the chapters of Modules 01 to 19; `roomlab` contains real data under CC BY 4.0; `eightlab` is the spoiler for the checkpoint, and the twelve problems of `drill` must stay unsolved). Chapters 11 and 21 are the designs of P4.1 and P4.2. |
| [21 Production Engineering](../docs/21-production-engineering/index.md) | A readiness review that a program carries out, eight ways to bring out a version against six kinds of faults, canaries as arithmetic, eight changes with old and new versions at the same time, seven ways to move a column under load, configuration and flags as releases, stopping in a real Kubernetes, every way back at every moment, a new password and certificates, what an autoscaler's signal can't see and the bill at ten times the load, where data and backups really are, runbooks that can be started twice, repeated work and on-call turns. `projects/labs/21-production-engineering/` (`miglab`, `undolab`, `rotatelab` and `wronglab plan` need PostgreSQL in Docker; `k3slab` starts a privileged container with k3s, see below; `wronglab` is the spoiler for the checkpoint); the deployment pass over P2.1 and P3.1 is specified. |
| [22 Advanced Projects](../docs/22-advanced-projects/index.md), part 1 | Templates for design, decisions, reports, runbooks and looking back; P4.1 metrics database: specification, taking in, blocks, questions, operation. Test bench: `projects/metricsdb/dbtest` (finished; `store_test.go` in it is a spoiler). Labs: `projects/labs/22-advanced-projects/`, no server needed. |
| [22 Advanced Projects](../docs/22-advanced-projects/07-project-api-gateway.md), part 2 | P4.2 API gateway: specification, forwarding, identity and limits, new tables, operation. Test bench: `projects/gateway/gatetest` (finished; `gateway_test.go` in it is a spoiler, `simple_test.go` isn't). Labs `oncelab`, `doorlab`, `shapelab`, `crowdlab`. |
| [22 Advanced Projects](../docs/22-advanced-projects/12-project-sluice.md), part 3 | P4.3 capstone `sluice`, phases 0 to 5: specification with six numbers, decisions, log, consumers, controllers, replication, delivery. Test bench: `projects/sluice/sluicesim` (finished; `log_test.go`, `cluster_test.go` and `broker_test.go` in it are spoilers, `simple_test.go` isn't). It doesn't find two planted errors on purpose (`TestRareErrors`); `epochlab` does. Labs `listlab`, `filelab`, `polllab`, `takeoverlab`, `epochlab`, `rememberlab`. |
| [22 Advanced Projects](../docs/22-advanced-projects/19-sluice-performance.md), part 4 | `sluice`, phases 6 to 10: performance, chaos, security and operation, upgrades, the application, looking back and the defense (the module's checkpoint). Second test bench: `projects/sluice/sluicereal` starts brokers as real processes (Linux; load, history, accidents, power failure by cutting files back). The reference broker runs in it (`server_test.go`, `journal_test.go` and `identity_test.go` are spoilers, too), started with `go test ./sluicesim -run TestReal… -real`. Labs `cachelab`, `versionlab`, `relaylab` (`-pg` needs Docker). |
| [23 Expert Practice](../docs/23-expert-practice/index.md) | Judgment, code review, design review, source expeditions, cold read, incidents, interviews, graduation review, beyond. Labs: `projects/labs/23-expert-practice`; `reviewlab` is flawed on purpose, and its `TestProof…` tests pass because of that; `rescuelab` needs PostgreSQL; `gradlab` is the flawed pull request of the graduation, with its proofs behind the build tag `solution` |

Standalone modules currently contain just `README.md` and `go.mod`, except `projects/raft`, which
also has the finished test bench `raftsim` (no Raft in it):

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
| `projects/memcache/` · P1.6 | [In-memory cache](../docs/09-caching/10-project-in-memory-cache.md) |
| `projects/distcache/` · P2.5 | [Distributed cache](../docs/09-caching/11-project-distributed-cache.md), milestones 8–10 with Module 10 |
| `projects/discovery/` · P2.6 | [Service discovery](../docs/11-distributed-foundations/11-project-service-discovery.md) |
| `projects/replkv/` · P3.1 | [Replicated KV store](../docs/12-replication-and-consistency/12-project-replicated-kv.md) |
| `projects/raft/` · P3.2 | [Raft](../docs/13-consensus-and-coordination/13-project-raft.md), with the simulator `raftsim` |
| `projects/lockd/` · P3.3 | [Lock and lease service](../docs/13-consensus-and-coordination/14-project-lock-service.md) |
| `projects/scheduler/` · P3.4 | [Scheduler](../docs/13-consensus-and-coordination/15-project-scheduler.md) |
| `projects/jobqueue/` · P2.7 | [Durable job queue](../docs/14-messaging/14-project-job-queue.md), on P2.2 and on PostgreSQL |
| `projects/streamproc/` · P3.5 | [Event processing](../docs/14-messaging/15-project-event-processing.md) |
| `projects/sim/` · P3.6 | [Simulation harness](../docs/18-testing/13-project-simulation-harness.md), runs P3.2, P2.2 and P2.3 |

The remaining project names in `projects/README.md` describe future work, not
existing code. Project implementations eventually need `DESIGN.md`, `REPORT.md`,
race-clean tests, and failure injection; small chapter labs have a different bar.

## Next curriculum entry point

When asked to continue authoring, STATUS points to the grand
checkpoints of Stages 3 to 6. All modules are written. Module 22's [last page](../docs/22-advanced-projects/24-sluice-defense.md) is the checkpoint and prepares
the sixth assessment in [Graduation](../docs/00-orientation/06-graduation.md).

The grand checkpoints of Stages 3 to 6 come after Module 23, by the learner's decision. Until then,
[Milestones](../docs/00-orientation/04-milestones.md#grand-checkpoints) tells readers to repeat the
checkpoints of the stage's modules. Change that page, the root `README.md`, 23/index, 23/06 and 23/08
when they're written.

Read targeted prerequisites rather than all previous modules:

- For Module 22: the designs of P4.1 and P4.2 exist, and both are specified
  ([20/11](../docs/20-system-design/11-metrics-ingestion.md),
  [20/21](../docs/20-system-design/21-api-gateway.md)), the gateway's security requirements come
  from the page that the [hardening pass](../docs/19-security/14-project-hardening-pass.md) asks
  the learner to write, and its releases use the canary of the
  [deployment pass](../docs/21-production-engineering/12-project-deployment-pass.md). The capstone
  is proposed in [Capstone](../docs/00-orientation/05-capstone.md); it reuses P2.2, P3.2 with its
  test bench `raftsim`, P3.5 and P3.6. Project pages follow the template with the six questions.
- For a deliberately small Kubernetes in a lab: `21-production-engineering/internal/cluster`.
- For more case studies in the style of Module 20: all have the same sections in the same order
  (story, "Attempt first" with predictions, the hard part in one italic sentence, a lab, design
  with rejected alternatives, promises, five failures, attackers, 10× and 100×), and each has a
  hard part of its own that no other has.
- For the grand checkpoints, later: their themes in
  [Milestones](../docs/00-orientation/04-milestones.md), the form of the
  [Stage 2 checkpoint](../docs/06-go-production/17-grand-checkpoint-stage-2.md), and the
  module checkpoints of the stage, whose incidents they must not repeat. Stage 4's theme
  includes duplicate charges and a rebalance, which the
  [Module 14 checkpoint](../docs/14-messaging/16-checkpoint.md) treats too: choose other causes.
  Stage 6's ledger is left out of the [payments chapter](../docs/20-system-design/20-payments.md)
  on purpose, and that chapter says so.
- Used up as incidents: a slow database whose recovery is prevented by retries, checks, restarts
  and the autoscaler, and an announced release with an empty budget (17); a batcher whose old
  timer fires during `Close`, a payment provider that forgets its keys, a ticket shop, and a
  pipeline of 40 minutes (18); a bank with ten ways in, a document service with an import by URL,
  and a leaked deployment key with a second way in (19); parcels in a national network, an API that
  checks addresses, Knight Capital, the serial numbers of tanks, short links that were guessed,
  Kubernetes' lists of 5,000 addresses and Chubby's planned outages, a shared cache with a new
  feature of another team, a dead machine on a Friday, the busiest shopping day, payments with an
  expired certificate, Facebook's video metric, S3 in February 2017, a search that nobody
  complained about, Hawaii's false alarm, the lost job list of RBS in 2012, two chat answers in the
  wrong order, a hotel that's full although a room is free every night, Santander's Christmas
  payments, charging electric cars, Fastly's outage in June 2021, two teams with different search
  systems, a passport office, exam results at 8:00, door codes of holiday flats, and price labels
  in supermarkets (20); HealthCare.gov, CrowdStrike in July 2024, GoCardless' foreign keys,
  Cloudflare in November and December 2025, Atlassian's deleted sites, O2 and Ericsson in 2018,
  Slack on January 4, 2021, the fires in Strasbourg and Paris, a payment that's charged twice
  during a rollout, a renamed column with three wrong orders, a team that can no longer automate,
  shopping carts with a new form of discount, and one phone number that becomes several (21);
  Datadog in March 2023, a queue for a day behind a store that accepts ten minutes, a third of a
  payment, a cable in the sixth week, Google Cloud in June 2025, an office behind one address during
  an attack, a gateway whose quiet customers all come back, the word "all" with three meanings in
  one program, a broker with a thousand files, a bookmark that moves back, 10,000 partitions that
  are repaired one after the other, Jepsen's test of Kafka in 2013, PagerDuty in August 2025,
  an empty CPU profile, a fuse and disks that lie about `Sync`, two test clusters that shared a port, a
  rollback that deletes records, a view that sends old mails, LinkedIn's successor to Kafka, and
  Reddit's 314 minutes in March 2023 (22); Segment's 140 services, Debian's OpenSSL in 2006, TSB's
  migration in 2018, prices without waiting, refunds after a 503, pages for an order list, and gift
  cards behind a cache, HTTP/2 rapid reset in Go, and an invoice job discarded by River, Slack on February 22, 2022, webhooks, a leaderboard, closing
  an account, and a ticket sale with a slow payment provider (23); and those of Modules 15 and 16.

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
diagrams do not select that layout. The search box comes from
`@easyops-cn/docusaurus-search-local`: its index is made by `npm run build`, so it doesn't work in
`npm start` (use `npm run serve`), and code blocks are left out of it. A diagram with a syntax error doesn't fail the
build: the reader sees an error box. A `;` inside the text of a note or message ends
the statement and causes exactly that. Look at new diagrams in a browser.

Broken Markdown links and site links fail `npm run build`; broken anchors warn
and should be fixed. A previous build failed because YAML descriptions contained
an unquoted `: `, and an earlier wrapper hid the real nonzero exit code. See the
iteration 6 log before trusting historical validation claims.

The learner has chosen to stay on Go 1.26.6. If a newer Go is installed, prefix
checks with `GOTOOLCHAIN=go1.26.6`: Go 1.27 turns `jsonv2` on by default, which
breaks `06-go-production/serlab` for reasons unrelated to the change under test.

Three measurement mistakes have reached published chapters or drafts. A tail percentile needs
many samples beyond it (450 requests cannot support a p99.9). And with the
`powersave` governor, whichever benchmark runs first looks slow; warm the CPU and
interleave the candidates before claiming that one is faster (it happened again in Module 22:
`cutlab` without a warm-up showed a trend that was only the clock). And a ratio measured on
battery can be wrong on mains power (PostgreSQL to Redis: 3× against 1.35×), so check
`/sys/class/power_supply/*/online` first and name the power state.

Servers in tests must not take a free port with `Listen(":0")`, close it and hand its number on: two
clusters got the same one, and became one cluster without an error message. `sluicereal` gives each
cluster its own address in `127.0.0.0/8` instead. And a load generator needs a test of its own: the
first one sent the batches of a producer in the wrong order, and measured its own repetitions.
Reconnecting without a pause filled the kernel's `nf_conntrack` table (262,144 entries, because Docker
is installed), and then *all* programs on the computer lose packets. If unrelated tests get stuck at
the same moment, look at `journalctl -k` and `/proc/sys/net/netfilter/nf_conntrack_count` first.

A bench with random crashes doesn't reach every error in a protocol. `sluicesim` misses two planted
ones in 4,000 runs, and `epochlab` finds both by trying all orders of a world with three brokers and
two records. For new protocols, write the rules down in such a small world first. State machines
that write to a disk need one rule from the beginning: the first error ends everything, because the
next `Sync` says that all is well.

Test benches in `testing/synctest` bubbles have two traps. Virtual time stands still while a
goroutine waits for a mutex, so a lock that's never released hangs the test for ever; and a
goroutine that waits without a time limit ends the bubble with an unreadable "deadlock" panic.
`gatetest` has a watchdog in real time and turns the panic into a sentence. Let a naive program
run through a bench, too, not only a correct one and planted errors: that's how the second one
was found.

On battery, the Ryzen laptop runs at half its clock for the first 7 to 8 seconds of load on
several cores, and then doubles it. Whatever is measured second looks almost twice as fast. On
mains power the clock is steady. Before measuring anything, run
`go run ./16-performance/gatelab -clock` in `projects/labs` (16 s), and never run two measuring
labs, or a lab and a site build, at the same time. The labs of Module 20 that measure warm up by
themselves or take the best of several attempts. Hardware counters work without changing
system settings in a container with `--cap-add PERFMON` (the lab image contains `perf`).

The Ryzen laptop also pauses *all* programs for about 23 ms every 7 to 8 seconds (seen
on mains power while charging; cause unknown). It ruins the maximum of a run, and the
p99 of a run of a few seconds. Add a control that does not touch the server under test,
as `09-caching/redislab` does, before explaining an outlier.

`20-system-design/ranklab` searches the chapters of Modules 01 to 19, and
[20/15](../docs/20-system-design/15-search.md) quotes its results. After editing many of those
chapters, run it again: single numbers can move by one.

A Kubernetes node in a **privileged container** changes kernel settings of the *host*
(`vm.overcommit_memory`, `kernel.panic`, `kernel.panic_on_oops`). `internal/cluster` of Module 21
puts files over them and compares them at the end. Keep that if you change the helper, and check
`sysctl` before and after any other experiment with `--privileged`. Labs that start containers
must remove them on SIGINT, SIGTERM **and SIGPIPE** (`… | head`), and before every `os.Exit`.

The labs' OpenTelemetry libraries stay at 1.47 and gRPC at 1.84, because chapters of Modules 06
and 15 quote measurements and defaults of these versions. `go get ...@latest` for one of them
raises all: choose the matching release instead. Grafana 13.4's data source for Jaeger asks for
`/api/services`, which Jaeger 2.23 answers with 404; the dashboard links to Jaeger directly.

`time.Sleep` with less than a millisecond sleeps for about a millisecond on this machine. A loop
that "sends every 50 µs" sends 1,000 per second and not 20,000. Sleep until an absolute time
(`start + n × interval`) instead, as `17-reliability/breakerlab` does.

Code blocks on a page hold about 77 characters (tabs count as 8), and tables about 8 narrow
columns. Longer ones are cut off, and the build doesn't report it. Measure `scrollWidth` against
`clientWidth` for `article pre, article table` in a browser, with all `details` opened.

Labs that listen on a port need one below 32768. With a port from the ephemeral range,
a client that keeps dialing while the server is down can be connected to itself over
loopback and then occupies the port (`10-scalability/fanlab` hung like this).

In simulations, keys and ring points must not go through the same hash function with
overlapping inputs. It gave one of 1,000 nodes twice its share in `hashlab`.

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
- `03-networking/grandlab/quote` and `06-go-production/grandlab/flight` keep flawed
  versions next to the fixed one. Their tests pass by default and fail on purpose with
  `-impl flawed` (or `-impl pr`). Their numbers are quoted in the grand checkpoints. The
  Stage 2 program needs about 4 GiB of memory.
- `05-go-concurrency/racelab/testdata/` includes nested modules for old loop-variable
  semantics and vet demonstrations; preserve their separate language versions.
- `05-go-concurrency/timelab` and `02-operating-systems/heapvsrss` are clean since the
  review of 2026-12-29 (`go test -race`, `go vet`). Older logs still name them.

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

Module 18's code is wrong on purpose in many places; the errors are switched on one at a time,
and `go test ./18-testing/...` passes as it is. Four traps found there. In a `synctest` bubble, a
goroutine that waits for a `sync.Mutex` isn't durably blocked: if the holder sleeps, the test hangs.
A bubble isn't deterministic when two timers fire at the same moment. `go test -fuzz` with
`-fuzztime` can end with `FAIL` and "context deadline exceeded" although it found nothing. And
`pg_stat_activity` doesn't change within a transaction, so poll it from outside. A lab that's
killed by `timeout` must remove its container itself (`labs/internal/pg` handles the signals).

Module 11's `keylab` uses Module 08's `primary` container and only touches its own schema.
Module 12's `jepsenlab` and `forklab` use `primary` and `replica`, and change
`synchronous_standby_names` while they run. `internal/pgpair` there resets it at the end, after an
error and on Ctrl-C. After a `kill -9`, reset it by hand (command in the lab guide), or commits hang.
`statement_timeout` does not end such a wait. In a lab with such a setting, never call `log.Fatal`
directly: it skips `defer`. If the replica was off while other labs wrote, both labs first wait for it.
Module 13's compose project is `bem-consensus` (etcd on 52379 to 52381, PostgreSQL on 55434).
`etcdlab` kills and starts its containers. `raftlab` and `readlab` replace `crypto/rand.Reader`,
because etcd's Raft library takes its timeouts from there: only one cluster simulation at a time
per process. `raftmodel` with five servers needs several GB of memory after a few million states.
After a change in `projects/raft/raftsim`, etcd's library must still pass all levels
(`go test ./raftsim`), but that isn't enough: check that broken versions are still *found*.
The labs of Modules 10 to 14 share `projects/labs/internal/sim`; after a change there, compare
the output of the labs of these modules with their chapters. In a model of a process that
stands still, run its timers before its waiting messages, or no healthy server is ever accused.

Module 14's compose project is `bem-messaging`: three Kafka brokers (59092 to 59094), NATS
(54222), RabbitMQ (55672) and PostgreSQL (55435), about 1.5 GB together. Run one Kafka lab at
a time; `ackslab` stops and kills brokers. Each broker is also a controller, so stopping two
removes the majority. Three traps when measuring Kafka there: a client that is closed says
goodbye, so a "crash" needs `MortalClient` in `internal/lab`; members that join during a run
cause rebalances that look like disorder, so fill the topic after they have joined; and a new
topic isn't known to all brokers at once (`lab.Topic` waits). Brokers use shortened timeouts,
which the chapters must mention where a duration depends on them. Numbers of lost or repeated
records differ from run to run, so quote them only together with the recording they come from.

Module 09's server labs need Docker as well, on ports 56379, 51211 and 55439. They
call `FLUSHALL`: point them only at the lab's containers, and run one at a time. Use
`eval "$(./addr.sh)"` to bypass Docker's proxy, which otherwise adds more latency than
the effects under test. `coldlab`, `hotkeylab`, `mrclab` and `worthlab` calculate with
fixed seeds. `cluster.sh` disables the protection of the cluster bus port, which is
only acceptable because its container has no network. Two rules for measuring there:
alternate between candidates, because the clock speed on battery varies by a factor of
two, and count latency from the intended send time, or a blocked server looks fast.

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

Run `isolab` and the other measuring labs of Module 08 alone. A transaction with an ID that
is open in another session, for example a bulk insert from a second script, raises the
serializable retries from about 4 to thousands per second.

[The Linux lab image](../projects/labs/linux/Dockerfile) supplies Go and tracing /
network inspection tools. Module 02 uses Linux build tags, `/proc` and cgroups;
Module 03's `tc netem` experiments require `NET_ADMIN`. Follow each experiment's
CPU, memory, PID and filesystem instructions. Windows-mounted directories can
distort Linux filesystem semantics; use the prescribed container filesystem for
I/O experiments.

In a benchmark with `b.RunParallel`, sum into a local variable and publish it once. A shared
package variable as the sink makes all goroutines write to one cache line, and Module 04 once
published the cost of that write as the cost of an atomic load (`memlab`, `ConfigSharedSink`).

Historical measurements use different machines: Modules 01–05 were authored on
Windows 11 / i7-11850H with Linux-container runs (a goroutine's stack starts at 8 KiB on Windows
and at 2 KiB on Linux, and Windows' `time.Now()` moves in steps of 0.5 ms); the final review added
Linux rows, which are labelled; Module 06 on Ubuntu 24.04 /
Ryzen 7 5800U. Timing resolution, CPU clock regimes and race-detector availability
differ. Module 08 was measured mostly on battery (its landing page compares the main
results with mains power), Module 09 on mains power. For Modules 06 and 07 the power
state was not recorded. Module 07 runs use the same Linux machine family as Module 06: Go 1.26.6,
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

Labs that start other programs: `go` in a child process is the one from `PATH`, not the toolchain
that runs the lab, and with a local `GOPROXY` it can't fetch another one. `chainlab` therefore
calls `go` by its path in `GOROOT` with `GOTOOLCHAIN=local`. A `//go:debug` line must stand before
`package`, separated from the doc comment. Go names its heap mappings in `/proc/<pid>/maps`.
Go 1.26.6 accepts a request with both `Content-Length` and `Transfer-Encoding`, uses the chunks,
and keeps the connection open; Module 03 said otherwise until iteration 19.

Labs that use Docker for speed measurements talk to the containers' own addresses (Linux only),
because `docker-proxy` costs more CPU than Redis itself (`blocklab`). A result from few processor
cores must name the clients that share them. List prices change: `billlab` keeps them in one place
with their date, and the chapters name the month. A simulation of clients that distrust a list
must compare it with the longest list of the last minutes; compared only with the previous second,
a list that shrinks slowly never looks suspicious (`disclab`).
