---
title: "06 · Go Production Engineering"
description: What separates code that works from software that can safely run in production, in Go — design, errors, configuration, HTTP and gRPC internals, resource management, client resilience, observability baseline, testing, supply chain, builds.
---

# 06 · Go Production Engineering

<span class="status status--draft">draft</span> · Stage 2 · Size L · Prerequisites: [03](../03-networking/index.md), [05](../05-go-concurrency/index.md)

## Why this module exists

The service works. Then: a dependency starts returning errors and the service retries them into a full outage; a config change is deployed and the service starts with a zero value nobody noticed; an error is logged at three layers and handled at none; the database pool is exhausted because `rows.Close()` is missing on one error path; a gRPC client hangs forever because no deadline was set; a JSON hot path allocates 40 objects per request; the vulnerable transitive dependency has been there for a year.

This module is about the difference between a Go program and a Go *service*: the design decisions, defaults, and disciplines that make it safe to run, change, and operate. It ends with building a complete service that meets that bar, which every later project will be held to.

## You should be able to

- Structure a Go codebase so package boundaries, dependency direction, and error boundaries are deliberate and testable; explain the standard library's package design as a model.
- Design APIs in Go: small consumer-defined interfaces, constructors and functional options, useful zero values, versioning and compatibility of modules.
- Design errors: wrapping, sentinel vs. typed, `errors.Is`/`As`, error boundaries, what to log vs. return vs. convert; an error taxonomy for services (retryable, client, dependency, internal).
- Manage configuration and secrets safely: sources, validation, fail-fast, reloading, and the 12-factor conventions and where they are wrong.
- Build HTTP services on `net/http` with correct lifecycle, timeouts, middleware, and routing (including the 1.22+ pattern router) and explain what each timeout protects against.
- Explain gRPC internals: protobuf encoding, the HTTP/2 mapping, streaming, deadlines, interceptors, keepalive, client-side load balancing; choose REST vs. gRPC from constraints.
- Quantify serialization cost (JSON, protobuf, msgpack) and know when it is the bottleneck.
- Explain `database/sql`'s pool, size it from measured numbers, avoid its leak patterns; do the same for HTTP transports and gRPC connections.
- Implement client-side resilience: timeouts, retries with backoff and jitter, retry budgets, circuit breakers, hedging; explain when each makes things worse.
- Instrument a service with `slog`, RED metrics, and OpenTelemetry traces as a baseline.
- Design a test suite: table tests, fakes over mocks, integration tests with real dependencies, fuzzing, benchmarks as tests, golden files.
- Manage dependencies and supply chain: modules, MVS, `go.sum`, vendoring decisions, `govulncheck`; produce reproducible, minimal container images.

## Chapters

1. [Production quality is a set of defaults, not a degree of care](./01-production-quality.md) — the same service with and without eight defaults, under one injected fault; the module's twelve requirements derived from what collapsed.
2. [A package is a dependency boundary, not a folder](./02-package-design.md) — dependency direction measured in test link sets and cold build time, the three fixes for an import cycle, `internal/` as the only import rule that the toolchain enforces.
3. [An API is a promise about what you will not change](./03-api-design.md) — construction shapes (all one allocation), usable zero values, and nine API changes tried on a real caller.
4. [An error is a value someone has to make a decision with](./04-error-design.md) — what wrapping costs, `%w` versus `%v`, one boundary that handles, and a service error taxonomy mapped to HTTP and gRPC.
5. [Configuration is input, and unvalidated input is a vulnerability](./05-configuration-and-secrets.md) — fail-fast validation, which output paths leak a secret through which redaction method, and reload by pointer swap.
6. [Every server timeout covers exactly one failure, and the default covers none](./06-http-services.md) — the four `net/http` timeouts against four misbehaving clients, body limits, routing precedence, middleware, `httptest`.
7. [gRPC is HTTP/2 with a calling convention](./07-grpc.md) — protobuf on the wire, the HTTP/2 mapping, deadline propagation, streams, and the REST-or-gRPC decision.
8. [Serialization is rarely your bottleneck, and when it is, it is decoding](./08-serialization.md) — JSON, protobuf and a hand-written encoder on identical data, streaming as a memory decision, and the `json/v2` engine.
9. [A pool is a concurrency limit wearing a different name](./09-connections-and-resources.md) — `database/sql`'s pool measured against a driver with no database, the leak whose fuse is the context, and `db.Stats()` as the diagnostic.
10. [Judge a retry policy on four numbers, not one](./10-client-resilience.md) — eight strategies against one fault: retries, backoff, jitter, budgets, breakers, hedging, and idempotency keys.
11. [Instrumentation is cheap; the wrong instrumentation is expensive](./11-observability-baseline.md) — the baseline at 1.88 µs per request, cardinality as memory, and RED split by outcome.
12. [Coverage measures execution; only an assertion measures behaviour](./12-testing-in-go.md) — what each technique can structurally find, fakes over mocks, golden files, and fast integration tests.
13. [Your dependency list is not what you run](./13-dependencies-and-supply-chain.md) — MVS, `go.sum` as verification rather than a lock file, and `govulncheck`'s call-graph analysis.
14. [The artifact should be able to tell you what it is](./14-build-and-release.md) — reproducibility, static linking, cross-compilation, embedded build info, and base images.

Then [Project P2.1](./15-project-config-service.md) and the [Checkpoint](./16-checkpoint.md). The [Stage 2 grand checkpoint](./17-grand-checkpoint-stage-2.md) closes the stage: one incident and one code review across Modules 04 to 06.

## Labs

Fifteen runnable experiments under `projects/labs/06-go-production/` (plus two sub-programs); each chapter's `## Experiment` section names the ones it uses. A sixteenth program, `grandlab`, belongs to the Stage 2 grand checkpoint and gives its answer away: open it only when the checkpoint says so.

| lab | measures |
|---|---|
| `prodlab`, `reuseprobe` | the same service with and without eight production defaults; what a cancelled request costs the connection pool |
| `pkglab` | test link sets, cold build time, and three toolchain errors including the fake that cannot be injected |
| `apilab`, `apilab/compat` | seven construction shapes; nine API changes against a real consumer |
| `errlab`, `errlab/boundary` | error creation, wrapping and inspection costs; `%w` vs `%v`, `errors.As` targets, log amplification |
| `conflab` | zero-valued config, seven secret types against ten output paths, torn reads on reload |
| `httplab` | four server timeouts against four misbehaving clients; whether a timeout stops the handler; router precedence; middleware order |
| `grpclab` | protobuf decoded by hand, the HTTP/2 request a call becomes, deadline propagation, streams vs unary |
| `serlab` | JSON, protobuf and hand-written encoders on identical data, plus `encoding/json/v2` |
| `poollab` | `database/sql`'s pool, via a driver with no database behind it |
| `reslab` | retries, backoff, jitter, budgets, breakers and hedging on four metrics each |
| `obslab` | `slog` and OpenTelemetry span costs; metric cardinality as memory; RED by outcome |
| `testlab` | the bug 35 million fuzz executions missed and 24 cases found; what coverage does not tell you |
| `deplab` | MVS, `go.sum` tampering, and `govulncheck` on identical vulnerable versions |
| `buildlab` | binary size, reproducibility by hash, static vs dynamic, cross-compilation, build info, image sizes |

## Projects

- **P2.1 — Config & feature-flag service.** A complete service: versioned configuration and flags, gRPC and HTTP APIs, watch semantics (long-poll vs. streaming, with a reasoned choice), a client SDK with local caching and safe fallback when the service is down, staged rollout (percentage, targeting), full instrumentation baseline, integration tests against a real store, a load test, and a design note. This is the first project held to the production bar; later services are compared against it.

## Source expedition

As actually done: `net/http/server.go` — `(*conn).readRequest`, where the deferred `SetWriteDeadline` explains why `WriteTimeout` is measured from the moment the header was read; `net/http/transport.go` — why a cancelled request's connection cannot return to the idle pool; `database/sql/sql.go` — the pool as a mutex, a free list and a set of waiters, and the absence of any finalizer on `Rows`; `encoding/json` — two complete implementations selected by build tag (`decode.go` under `!goexperiment.jsonv2`, `v2_decode.go` under it); `grpc-go` — the deadline becoming a `grpc-timeout` header and cancellation becoming `RST_STREAM`, which is why a server sees `Canceled` even past its own deadline.

## Interview perspective

"Tell me about a service you built and how it handled failure" and "review this code" are where production-engineering skill shows. Strong candidates talk about timeouts, budgets, and error boundaries unprompted and can explain a pool's sizing; weak ones talk about frameworks.

## Checkpoint

[Six parts.](./16-checkpoint.md) Part 1 is a code review of a complete, working, vet-clean service with **fifteen** production defects — the task is to find them, rank them by whether they can harm anything *outside* the service, and fix the top three. The other five are drawn from the module's own measurements: the dashboard whose p50 improved during an outage, pool sizing against a shared database's connection limit, three dependencies needing three different retry policies, four API changes of which one silently swaps values, and identifying a deployed artifact from the binary alone.

This module also ends Stage 2. When P1.4, P1.5 and P2.1 are done, attempt the [Stage 2 grand checkpoint](./17-grand-checkpoint-stage-2.md), about three hours, cold. It is part of the evidence for [milestone M2](../00-orientation/04-milestones.md), and Module 07 does not have to wait for it.
