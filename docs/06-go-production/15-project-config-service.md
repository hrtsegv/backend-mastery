---
title: "Project P2.1 · Config & feature-flag service"
sidebar_label: "Project: Config & flags"
description: Build the first service held to this module's production bar — versioned config and flags over HTTP and gRPC, a watch API with a reasoned choice between long-poll and streaming, and an SDK whose job is to keep working when the service is down.
---

# Project P2.1 · Config & feature-flag service

**Module:** 06 · Go Production Engineering · **Level:** 2 · **Builds on:** P1.4 (worker pool), P1.5 (rate limiter) · **Code:** `projects/flagsvc/`

## Why are we building this?

A feature-flag service is the most dangerous kind of dependency: **every request in every service consults it, and it is on the critical path of code paths nobody tested without it.** When it fails, the interesting question is not whether it is down — it is what the 40 services that depend on it do about it.

That makes it the right first project for this module, because the hard parts are all the ones the module is about, and none of them are the data structure. A flag store is a map. What takes judgment is: what does a caller see when the service is unreachable; how does a flag change reach 200 instances in a bounded time without a thundering herd; what happens when a config file is syntactically valid and semantically wrong; and how do you roll a change to 5% of traffic and know which 5% got it.

Reading about this is not enough for one specific reason: **the correctness condition lives in the SDK, not the server**, and it only shows up under failure injection. Every team that has built one has shipped a server that works and an SDK that takes the whole fleet down the first time the service restarts.

## What concepts does it teach?

- **Chapter 1's twelve requirements, as a checklist you have to satisfy** — this is the project the module's bar was written for, and the definition of done cites it row by row.
- **Package design under real pressure** (Chapter 2): a domain of flags and evaluation rules that must be testable without a store, a server, or a clock.
- **API design as a compatibility promise** (Chapter 3): the flag evaluation API is called by every service, so adding a field must not break anyone — and the wire format is where Chapter 3's same-typed-field hazard becomes a production incident.
- **Error design across a trust boundary** (Chapter 4): an SDK must distinguish "this flag does not exist" from "I could not reach the service", because the correct behaviour differs completely.
- **Configuration validated before it is published** (Chapter 5): a flag rule set is user-supplied input that will be wrong, and rejecting it must not take the service down.
- **Both transports, deliberately** (Chapters 6 and 7): HTTP with long-poll and gRPC with a server stream, with a *measured* reason for which you recommend.
- **Pool sizing and leak discipline** (Chapter 9) in the store, and the watch API's fan-out as a bounded-concurrency problem (Module 05, Chapter 3).
- **Client-side resilience where it actually matters** (Chapter 10): the SDK's cache, its refresh policy, its jitter, and its behaviour on a cold start with the service down.
- **The observability baseline** (Chapter 11), including the metric that matters most here: the age of the configuration each instance is serving.

## What are we deliberately NOT implementing?

- **Distributed consensus for the store.** One writer, one database. Replication, leader election and consistency during partition are Modules 12 and 13, and P3.1 revisits this service's store properly.
- **A UI.** A small CLI (`cmd/flagctl`) is enough to exercise the API, and a web UI teaches nothing this module is about.
- **Authentication and authorization beyond a shared token.** Who may change a flag is a real question with a real answer in [Module 19](../19-security/14-project-hardening-pass.md); a token stub marks the seam.
- **Percentage rollouts with sticky assignment across *services*.** Consistent bucketing within one service is in scope (it is a hash); coordinating the same user into the same bucket across independently deployed services is a distributed-systems problem.
- **An audit log as a durable, queryable history.** Version numbers and a last-changed-by field are in scope; an append-only audit store is Module 07's material.
- **Flag dependencies** (flag A only applies when flag B is on). It turns evaluation into a graph with cycles to detect, and the lesson is not in this module.

## What assumptions are we making?

- **The flag set is small** — hundreds of flags, not millions — so an instance can hold the whole set in memory and evaluate locally. If it does not fit, the SDK becomes a cache with eviction and the failure modes change completely.
- **Reads vastly outnumber writes.** Flags change a few times a day; they are read thousands of times a second. This justifies full replication to every client and makes write latency uninteresting.
- **Eventual consistency is acceptable, with a bound.** A flag change may take up to N seconds to reach every instance, and N is a number you choose, measure and document. If some flag needs to be strictly consistent across the fleet, it is not a flag — it is a distributed lock ([Module 13](../13-consensus-and-coordination/10-locks-and-leases.md)).
- **Clients are trusted services, not browsers.** No per-user secrets in the flag payload, no public exposure; if that stops holding, the evaluation has to move server-side and the whole design changes.
- **A stale flag is better than no flag.** This is the assumption the entire SDK design rests on, and it is worth writing down explicitly because the alternative — fail closed — is correct for some flags (a kill switch for a feature that corrupts data) and catastrophic for most.

## What would break at larger scale?

- **Watch fan-out at ~10,000 clients.** Each streaming watcher is a goroutine and a connection; at 10,000 the service holds 10,000 of each, and a restart means 10,000 simultaneous reconnections (Module 03's connection storm). The fix is a tiered design — a few aggregator instances fanning out — and that is [Module 10](../10-scalability/04-horizontal-vs-vertical.md).
- **A flag change at 200 instances arrives as a thundering herd.** Every watcher wakes and fetches at once. The bound is jitter plus a bounded fetch concurrency; measure it rather than assume it (Module 05, Chapter 6 measured the same herd in a cache).
- **The store becomes the bottleneck at write-heavy usage** — which should not happen for flags, and does the moment someone uses the service as a key-value store for application data. The design answer is a documented size and rate limit, enforced.
- **SDK cold start during an outage.** 200 instances deploying while the service is down have no cached config. Everything after this depends on whether the SDK can read a last-known-good file from disk, which is a design decision you must make explicitly.
- **Payload growth.** The whole flag set goes to every client on every change; at 50,000 flags that is a large message multiplied by the fleet (Chapter 8's measurements apply directly). Deltas and per-service subsets are the evolution.

The [case study in Module 20](../20-system-design/06-feature-flags.md) designs this service for 60,000 servers. Try it yourself first.

## How could we evolve it?

- **Deltas instead of full snapshots** on the watch API — version-based diffs, which needs the version history to be a real data structure (Module 07).
- **A tiered fan-out** for 10,000+ clients ([Module 10](../10-scalability/04-horizontal-vs-vertical.md)), with the service becoming a publisher rather than a server.
- **Replication and failover** for the store (Module 12), and this service's read path is a good candidate for P3.1's replicated KV.
- **Push via a message broker** instead of watches ([Module 14](../14-messaging/02-queues-streams-pubsub.md)), which trades the connection inventory for a broker dependency.
- **Server-side evaluation** for untrusted clients ([Module 19](../19-security/01-threat-models.md)), which moves the targeting rules behind the trust boundary.

---

## Specification

### Interface

The server's API, and the SDK's — the second is the one that must be hardest to misuse.

```go
// --- domain (internal/flag): no store, no transport, no clock.

type Variant struct {
    Key   string          // "on", "off", "treatment_a"
    Value json.RawMessage // chapter 8: the SDK may not need to parse it
}

type Rule struct {
    // Attribute match, evaluated in order; first match wins.
    Attribute string   // "service", "region", "user_id"
    In        []string // membership test
    // Percentage rollout, consistently bucketed by Bucket.
    Percent   int    // 0-100
    Bucket    string // which attribute to hash; "" means the whole-fleet roll
    Variant   string // which Variant this rule selects
}

type Flag struct {
    Key      string
    Variants []Variant
    Rules    []Rule
    Default  string // variant key when no rule matches
    Version  int64  // monotonic, per flag set
}

// Evaluate is the whole domain, and it is a pure function. Everything else in
// the project exists to get a Snapshot to it.
func (s *Snapshot) Evaluate(key string, attrs Attributes) (Variant, bool)

// --- SDK (sdk): what every other service depends on.

type Client interface {
    // BoolValue never fails and never blocks: it answers from the local
    // snapshot, and returns def when the flag is unknown or nothing is cached.
    BoolValue(key string, def bool, attrs Attributes) bool
    StringValue(key, def string, attrs Attributes) string
    JSONValue(key string, out any, attrs Attributes) error

    // Health is how a service reports what it is serving (chapter 11).
    Health() SDKHealth
    Close() error
}

type SDKHealth struct {
    Version      int64         // the flag-set version in use
    Age          time.Duration // how long since the last successful refresh
    Connected    bool
    LastError    error
    UsingDefault bool // nothing was ever loaded: every call returns its default
}
```

Three deliberate shapes to notice. **`BoolValue` returns no error**, because a caller who must handle an error on every flag check will not check flags; the error channel is `Health`, consumed once by the service's own telemetry. `JSONValue` is the exception: it returns an error if the value does not fit into `out`, which is a bug in the caller's type and not a state of the service, and it leaves `out` unchanged then. **`Attributes` is passed per call** rather than configured once, because the same process evaluates flags for different users. And **`Snapshot` is immutable and swapped with an `atomic.Pointer`** — Chapter 5 measured the alternative at up to 66% torn reads.

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| Evaluation is deterministic for the same snapshot and attributes | always | `TestEvaluate_Deterministic` (table) |
| Percentage rollout is consistent: the same bucket key always gets the same variant | for a fixed percentage and flag | `TestRollout_StableBucketing` |
| Percentage rollout is within ±1% of the target over 100k keys | uniform bucket keys | `TestRollout_Distribution` |
| A caller never blocks, and never sees an error that comes from the service's state | always, including with the service down | `TestSDK_NeverBlocks` (with a failing transport) |
| A cold-start SDK with the service down returns caller-supplied defaults and reports `UsingDefault` | no cached file available | `TestSDK_ColdStartServiceDown` |
| A cold-start SDK with a cached file serves the cached snapshot | file present and valid | `TestSDK_ColdStartFromDisk` |
| An invalid rule set is rejected without affecting the snapshot in use | any validation failure | `TestStore_RejectInvalidKeepsCurrent` |
| A flag change reaches every watcher within the documented bound | N watchers, service healthy | `TestWatch_PropagationBound` |
| The server never holds more than `MaxWatchers` watch connections | more clients than the limit | `TestWatch_RejectsBeyondLimit` |
| Shutdown loses no acknowledged write and ends watches cleanly | SIGTERM under load | `TestShutdown_UnderLoad` |
| A snapshot swap is never observed partially | concurrent readers during reload | `TestSnapshot_NoTornReads` (with `-race`) |

### Non-goals

Restating, so the definition of done is unambiguous: no consensus, no UI, no real authz, no cross-service sticky bucketing, no durable audit log, no flag dependencies, no delta protocol.

## Design

### Components and dependency direction

Chapter 2's rule, applied: the domain is the centre and imports nothing of the infrastructure.

```mermaid
flowchart TD
  CLI[cmd/flagctl] --> HTTP
  SDKC[sdk.Client] --> HTTP[internal/httpapi]
  SDKC --> GRPC[internal/grpcapi]
  HTTP --> FLAG[internal/flag<br/>domain: Flag, Rule, Snapshot, Evaluate]
  GRPC --> FLAG
  HTTP --> STORE[internal/store]
  GRPC --> STORE
  STORE --> FLAG
  APP[cmd/flagsvc] --> HTTP
  APP --> GRPC
  APP --> STORE
```

`internal/flag` must have no import of `net/http`, `database/sql`, or anything else infrastructural — check it the way Chapter 2's exercise does, with `go list -deps` in CI. It is the package whose tests you will run thousands of times.

### The snapshot and the swap

One immutable `Snapshot` holds the entire evaluated flag set at a version. Readers load it once per request; the writer builds a new one and stores it.

```go
type Store struct {
    cur atomic.Pointer[Snapshot]
}

func (s *Store) Current() *Snapshot { return s.cur.Load() }

// Publish validates before swapping, so a bad rule set leaves readers on the
// last good snapshot (chapter 5).
func (s *Store) Publish(next *Snapshot) error {
    if err := next.Validate(); err != nil {
        return fmt.Errorf("rejected version %d, keeping %d: %w",
            next.Version, s.Current().Version, err)
    }
    s.cur.Store(next)
    return nil
}
```

### The watch decision — make it, and measure it

The project's one genuine architecture choice. Specify both, then recommend one with numbers:

| | long-poll (HTTP) | server stream (gRPC) |
|---|---|---|
| propagation latency | one RTT after the change, plus reconnect | one RTT |
| connections held | one per client, recycled every poll timeout | one per client, held |
| behaviour through a proxy | works everywhere | needs HTTP/2 and trailers end to end (Chapter 7) |
| load balancing | per-poll, so new instances get traffic | pins clients (Chapter 7's L4 problem) |
| failure detection | the poll timeout | keepalive, which both ends must agree on |
| cost of 10,000 clients | 10,000 goroutines, churning | 10,000 goroutines and connections, static |

The measurement that decides it, which belongs in `REPORT.md`: propagation p50/p99 and server goroutine/connection count for both, at 100 and 1,000 watchers.

### The SDK's refresh and failure model

This is the part to design before writing, because it is where the fleet-wide incidents come from:

- **Snapshot on disk** at a configured path after every successful refresh, so a cold start during an outage serves the last known good set. Write via a temporary file and `rename` — Module 02 established that `rename` is the atomic one.
- **Watch, with a polling fallback** — if the watch fails, fall back to periodic refresh with jittered backoff (Chapter 10), and never stop trying.
- **A refresh budget**: the SDK must not hammer the service during an outage. 200 instances retrying every second is 200 rps of pure load on a service that is already failing; the budget and the jitter are the fix, and the measurement is the dependency's received rate during an injected outage.
- **Fail-static, not fail-closed**: on any failure, keep serving the last snapshot indefinitely, and surface the age. Age is the metric an operator alerts on; `Age > 10m` across the fleet is an incident even though every service is still serving.

### Failure model

| failure | server behaviour | SDK behaviour | caller sees |
|---|---|---|---|
| store unreachable | serve the current snapshot; reject writes with `503` | unaffected | nothing |
| invalid rule set published | reject with `422`, keep the current version | unaffected | nothing |
| service down, SDK warm | — | serve cache, `Age` grows, retry with jitter | last known flag values |
| service down, SDK cold, file present | — | load file, `Connected: false` | file's flag values |
| service down, SDK cold, no file | — | `UsingDefault: true` | caller's defaults |
| watch drops | close cleanly | reconnect with jittered backoff | nothing |
| SDK cannot parse a flag's value | — | return the caller's default; count it | caller's default |

## Build guide

### Milestone 1 — the domain, with no infrastructure

`internal/flag`: `Flag`, `Rule`, `Variant`, `Snapshot`, `Validate`, `Evaluate`. Table tests for evaluation; a boundary sweep for the percentage rollout (Chapter 12 — 0%, 1%, 50%, 99%, 100%, and an empty bucket key). Confirm with `go list -deps` that the package imports nothing infrastructural. **Measure:** distribution of 100,000 bucket keys at 5% to confirm ±1%, and the evaluation cost per call (it is on every request in every service, so it must be nanoseconds).

The trap: hashing the bucket key with something unstable across processes or versions. Use a fixed, documented hash (FNV or xxhash over `flagKey + ":" + bucketValue`) — not `maphash`, whose seed differs per process, which would reassign every user on every restart.

### Milestone 2 — store, validation, and the swap

In-memory store with `atomic.Pointer`, a version counter, and `Publish` that validates first. Then persistence (SQLite or PostgreSQL via `database/sql`, with Chapter 9's pool settings). **Test:** `TestSnapshot_NoTornReads` under `-race` with concurrent readers and publishers; `TestStore_RejectInvalidKeepsCurrent`.

### Milestone 3 — the read API, both transports

`GET /v1/flags` returning the snapshot with its version and an `ETag`; the gRPC equivalent. Chapter 6's full server configuration, Chapter 4's error taxonomy mapped to status codes, Chapter 11's RED metrics per outcome from the start. **Measure:** snapshot response size as the flag count grows (Chapter 8), and whether `ETag`/`If-None-Match` is worth it.

### Milestone 4 — the watch API, both ways

Long-poll with a timeout and a version parameter (`?since=N`, return immediately if the current version is newer), and a gRPC server stream. Bound the watcher count and reject beyond it. **Measure:** the comparison table above, and the herd — publish one change with 1,000 watchers and record the resulting request rate at the store.

### Milestone 5 — the SDK

The `Client` interface, the disk cache with atomic rename, watch with polling fallback, jittered backoff and a refresh budget, and `Health`. **Test:** every SDK guarantee above, each with an injected failure — these are the tests that matter most in the whole project.

### Milestone 6 — production bar and the chaos test

Walk Chapter 1's twelve rows and satisfy each. Then the chaos test: with 50 simulated SDK instances running, kill the service, hold it down for 60 seconds, bring it back, and assert that no caller ever saw an error, that the service was not overwhelmed on recovery, and that every instance converged to the new version within the documented bound.

## Testing

Required, beyond the guarantees table:

- **`go test -race ./...` clean**, including the snapshot-swap test.
- **Failure injection**: a transport that fails on command, used for every SDK guarantee.
- **The chaos test** from milestone 6, as a real test rather than a manual exercise.
- **A property test for the rollout**: for any percentage and any key set, the proportion is within tolerance and assignment is stable across snapshot versions that do not change the rule.
- **A golden file for the API response** (Chapter 12), so a wire-format change is visible in review.
- **An integration test against the real store**, guarded by `testing.Short()`.
- **A test that the domain package's dependency set stays clean** — the CI check from Chapter 2's exercises.

## Measurement

Record in `projects/flagsvc/REPORT.md`, with the machine and Go version named:

1. Evaluation cost per call, and allocations, at 10 / 100 / 1,000 flags.
2. Rollout distribution at 5% over 100,000 keys, and assignment stability across versions.
3. Snapshot size and encode/decode cost at 100 / 1,000 / 10,000 flags, JSON and protobuf (Chapter 8).
4. Propagation p50/p99 for long-poll and streaming, at 100 and 1,000 watchers, with goroutine and connection counts.
5. Herd behaviour: request rate at the store after one publish with 1,000 watchers, with and without jitter.
6. SDK behaviour during a 60-second outage: caller-visible errors (target: zero), request rate against the dead service, and convergence time after recovery.
7. The instrumentation overhead of the baseline, so you can compare with Chapter 11's 1.88 µs.

## Definition of done

- [ ] Interface satisfied; every row of the guarantees table verified by the named test
- [ ] Failure-injection tests for every SDK guarantee, plus the chaos test
- [ ] `go test -race ./...` clean; `go vet ./...` clean
- [ ] Chapter 1's twelve requirements each satisfied, with the mechanism named in `DESIGN.md`
- [ ] Measurements 1–7 recorded in `REPORT.md`
- [ ] The watch decision made in `DESIGN.md`, with the numbers that decided it
- [ ] Observability baseline: RED per outcome, in-flight and pool gauges, config-age metric, one log line per request with a trace id
- [ ] Reproducible build with `-trimpath`, VCS-stamped, in a distroless image, non-root (Chapter 14)
- [ ] `govulncheck` clean for reachable findings (Chapter 13)
- [ ] Short design note in `projects/flagsvc/DESIGN.md`, including the failure-model table filled in from measurement

## Extensions

- **Delta protocol** on the watch API, versioned — then re-measure payload cost at 10,000 flags.
- **A second SDK in another language** against the same gRPC API, which is the test of whether the API is actually language-neutral (Chapter 7).
- **Scheduled flag changes** (turn on at a time), which introduces the clock as a dependency the tests must inject (Module 05, Chapter 9).
- **An admin audit trail** as a prelude to Module 07's append-only log.
- **Adaptive refresh**: lengthen the SDK's poll interval when nothing changes, shorten it after a change. Measure whether it helps or just adds a failure mode.

## Interview perspective

This project earns a good answer to "tell me about a service you built and how it handled failure", because the failure story is the design: *a stale flag is better than no flag, so the SDK serves its last snapshot indefinitely, reports its age, and an operator alerts on age rather than on errors.* It invites exactly the questions senior interviews ask — how a change reaches 200 instances without a herd, what a cold start during an outage does, why the SDK's value API returns no error, why the snapshot is swapped rather than mutated, and how you chose between long-poll and streaming. Having a number for each is the difference between describing a design and having built one. The trap to be ready for: "what if a flag must be consistent across the fleet" — the answer is that it must not be a flag, and saying so is better than inventing consensus for it.
