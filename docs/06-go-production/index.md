---
title: "06 · Go Production Engineering"
description: What separates code that works from software that can safely run in production, in Go — design, errors, configuration, HTTP and gRPC internals, resource management, client resilience, observability baseline, testing, supply chain, builds.
---

# 06 · Go Production Engineering

<span class="status status--planned">planned</span> · Stage 2 · Size L · Prerequisites: [03](../03-networking/index.md), [05](../05-go-concurrency/index.md)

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

## Planned chapters

1. **What "production quality" means** — deriving the checklist from failure stories; the bar every project in this curriculum is held to.
2. **Package design** — boundaries, dependency direction, `internal/`, avoiding cycles, by-layer vs. by-feature, what the standard library does; refactoring a tangled service.
3. **API design in Go** — interfaces (small, at the consumer), functional options, zero values, constructors, generics where they pay, module versioning and compatibility promises.
4. **Error design** — wrapping, sentinel vs. typed, `Is`/`As`, boundaries, logging discipline, error taxonomy, mapping to HTTP/gRPC status.
5. **Configuration and secrets** — sources and precedence, validation, fail-fast, reload safety, secrets handling; 12-factor critique.
6. **HTTP services** — server lifecycle, timeouts, middleware, routing, request bodies and limits, `http.Client` practice, `httptest`.
7. **gRPC internals and practice** — protobuf wire format, HTTP/2 mapping, unary vs. streaming, deadlines and cancellation, interceptors, keepalive, load balancing and resolvers, error model; REST vs. gRPC decision.
8. **Serialization** — `encoding/json` internals and costs, protobuf, msgpack, when to care; measured.
9. **Connection and resource management** — `database/sql` internals (pool, `MaxOpenConns`, `MaxIdleConns`, lifetime), `pgx` differences, HTTP transports, gRPC connections, file handles; leak detection in tests and production.
10. **Client-side resilience** — timeouts, retries, backoff, jitter, budgets, circuit breakers, hedging, idempotency keys (introduced here; distributed reasoning in Modules 11 and 17).
11. **Observability baseline** — `slog` with structure and context, RED metrics with Prometheus/OTel, tracing with OpenTelemetry; the minimum any service ships with (the discipline is Module 15).
12. **Testing in Go** — table tests, fakes vs. mocks, `testcontainers`, fuzzing, benchmarks as regression tests, golden files, test organization.
13. **Dependencies and supply chain** — modules, MVS, `go.sum`, vendoring, `govulncheck`, upgrade policy.
14. **Build and release** — reproducible builds, `-ldflags`, static binaries, distroless images, cross-compilation, `go tool` directives.
15. **Checkpoint.**

## Projects

- **P2.1 — Config & feature-flag service.** A complete service: versioned configuration and flags, gRPC and HTTP APIs, watch semantics (long-poll vs. streaming, with a reasoned choice), a client SDK with local caching and safe fallback when the service is down, staged rollout (percentage, targeting), full instrumentation baseline, integration tests against a real store, a load test, and a design note. This is the first project held to the production bar; later services are compared against it.

## Source expedition

`database/sql` — the connection pool (`conn`, `putConn`, `connRequests`); `net/http` `Server` — `ReadHeaderTimeout` and friends; `grpc-go` — the HTTP/2 transport and how deadlines become `RST_STREAM`.

## Interview perspective

"Tell me about a service you built and how it handled failure" and "review this code" are where production-engineering skill shows. Strong candidates talk about timeouts, budgets, and error boundaries unprompted and can explain a pool's sizing; weak ones talk about frameworks.

## Checkpoint

Theme: a code review of a plausible-looking service with a dozen production defects (missing timeouts, unbounded retries, leaked rows, swallowed errors, zero-value config, cardinality bomb in metrics, a shutdown race). Find them, rank them by blast radius, and fix the top three.
