---
title: "Project P1.5 · Rate limiter"
sidebar_label: "Project: Rate limiter"
description: Build four rate-limiting algorithms behind one interface with an injected clock, prove their burst and accuracy properties with synctest, measure mutex against lock-free implementations under contention, and produce the algorithm comparison table yourself.
---

# Project P1.5 · Rate limiter

**Module:** 05 · Go Concurrency · **Level:** 1 · **Builds on:** — · **Code:** `projects/ratelimit/`

## Why are we building this?

Rate limiters are everywhere in a backend — protecting a service from its clients, protecting a downstream from the service, enforcing an API quota — and almost every team uses one without being able to say what it guarantees. "100 requests per second" can mean at most 100 in any one-second window, at most 100 in each calendar second (so up to 200 across a boundary), or an average of 100 with bursts of 1,000. Those are different products with different failure modes, and the difference is decided by the algorithm.

This project also packs three of this module's hardest lessons into small code: **time** (Chapter 9: every algorithm is a function of the clock, and a test that sleeps is a flaky test), **contention** (Chapters 5 and 6: a limiter sits on the hot path of every request, and a mutex around it is a global serialization point), and **check-then-act** (Chapter 8: "are there tokens? then take one" is exactly the race that loses updates).

## What concepts does it teach?

- **Burst semantics** — what a token bucket's capacity means, measured, and why it is the parameter people get wrong.
- **Accuracy versus memory** — an exact sliding log costs memory proportional to the limit; the approximate algorithms are constant-size, and you will measure how approximate.
- **Lazy computation instead of timers** — a limiter should compute state from elapsed time on each call, not keep a goroutine and a ticker refilling tokens (Chapter 9: tickers drop ticks, and a goroutine per key is a leak waiting to happen).
- **Clock injection and `synctest`** — every guarantee is a statement about time, and every test runs simulated time exactly.
- **Atomics versus mutex under contention** — a lock-free token bucket with a compare-and-swap loop against a mutex version, measured at 1, 4, and 16 goroutines (Module 04, Chapters 7–8).
- **Check-then-act** — the difference between "check, then take" and a single atomic "take if available".
- **Bounding per-key state** — a limiter per client is a map that grows with the number of clients; bounding it is a memory decision with a correctness consequence.

## What are we deliberately NOT implementing?

- **Distributed limiting.** One process. A limit shared across 20 instances needs a shared store (Redis, Module 09) or per-instance budgets, and brings consistency trade-offs (Modules 11–12).
- **Adaptive limits.** Fixed rates. Limits that follow a downstream's health are [Module 10](../10-scalability/10-admission-control.md).
- **HTTP middleware beyond a thin example.** The algorithms are the project; `429` responses and `Retry-After` headers are a few lines on top.
- **Weighted or cost-based requests** beyond `AllowN`. Pricing requests by cost is an extension.

## What assumptions are we making?

- **A monotonic clock within the process.** Durations are computed from `time.Now()` readings in the same process (Chapter 9), so wall-clock jumps do not refill or drain buckets.
- **Callers tolerate rejection.** `Allow` returns false and the caller sheds or queues; `Wait` blocks and must be bounded by a context.
- **Keys are bounded or evictable.** Per-client limiting assumes you can bound the number of tracked keys; an attacker who controls the key (a spoofed header) can otherwise exhaust memory.

## What would break at larger scale?

- **A single mutex on the hot path.** At hundreds of thousands of checks per second on many cores, one lock around a global limiter serializes the service (Chapter 6, Module 04's 188 ns contended mutex). Sharding the limit across *N* sub-limiters of rate/*N* is the standard fix, at the cost of some accuracy.
- **Per-key maps.** Millions of keys × a sliding log's per-request timestamps is gigabytes. The algorithm choice is a memory decision at scale.
- **Many instances.** Each instance enforcing the full limit multiplies the effective limit by the instance count; each enforcing limit/*N* breaks when traffic is uneven across instances.

## How could we evolve it?

- A distributed token bucket in Redis with a Lua script (Module 09), and a measurement of the round-trip cost it adds to every request.
- Adaptive limits driven by downstream latency (Module 10).
- Hierarchical limits (per key, per tenant, global) with one call.
- Instrumentation — allowed and rejected rates per key class, wait-time distribution — once [Module 15](../15-observability/11-project-instrumentation-pass.md) is reached.

---

## Specification

### Interface

```go
// Package ratelimit implements rate-limiting algorithms behind one interface.
package ratelimit

// Clock is the only way this package reads time. Production passes Real;
// tests use synctest (or a fake) to control it.
type Clock interface {
    Now() time.Time
    NewTimer(d time.Duration) Timer
}

type Timer interface {
    C() <-chan time.Time
    Stop() bool
}

var Real Clock // backed by the time package

type Limiter interface {
    Allow() bool                              // take one permit now, or report false
    AllowN(n int) bool                        // take n permits now, or none
    Wait(ctx context.Context) error           // block until a permit is available or ctx ends
}

// Token bucket: capacity burst, refilled at rate permits per second, starting full.
func NewTokenBucket(rate float64, burst int, c Clock) *TokenBucket

// Leaky bucket as a queue: admits requests at a steady rate, holding up to
// capacity waiting requests; Wait paces callers, Allow rejects when the queue is full.
func NewLeakyBucket(rate float64, capacity int, c Clock) *LeakyBucket

// Fixed window: at most limit per aligned window.
func NewFixedWindow(limit int, window time.Duration, c Clock) *FixedWindow

// Sliding window log: exactly at most limit in any window of the given length.
func NewSlidingLog(limit int, window time.Duration, c Clock) *SlidingLog

// Sliding window counter: fixed-window counts, weighted by the overlap with
// the previous window. Constant memory; approximate.
func NewSlidingCounter(limit int, window time.Duration, c Clock) *SlidingCounter

// Keyed maintains one limiter per key, evicting keys idle longer than idle,
// and never tracking more than maxKeys.
type Keyed[K comparable] struct { /* ... */ }

func NewKeyed[K comparable](
    newLimiter func() Limiter, maxKeys int, idle time.Duration, c Clock,
) *Keyed[K]
func (k *Keyed[K]) Allow(key K) bool
```

The `Clock` interface is the project's central design decision, and it is worth deciding whether you need it at all. With `testing/synctest` (Chapter 9), code that calls the `time` package directly can be tested with a fake clock with no injection. Build it with `Clock` first — it makes the dependency on time explicit and works for tests that also touch the network — then write the same tests with `synctest` and decide in `DESIGN.md` which you would ship.

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| Token bucket: in any interval of length *T*, allowed ≤ `burst + rate × T` | any arrival pattern | `TestTokenBucketBound` (property test, simulated time) |
| Token bucket: after being idle ≥ `burst / rate`, exactly `burst` immediate `Allow`s succeed, then about one per `1/rate` | idle then burst | `TestTokenBucketBurst` |
| `Wait` returns `ctx.Err()` when the context ends first, and consumes no permit | cancel while waiting | `TestWaitCancelledConsumesNothing` |
| `Wait` never holds a lock while blocked | many concurrent waiters | `TestWaitDoesNotBlockAllow` |
| Sliding log: never more than `limit` in any window, exactly | adversarial arrivals at window edges | `TestSlidingLogExact` |
| Fixed window: up to `2 × limit` in a window straddling a boundary — documented, not a bug | burst at the end of one window and the start of the next | `TestFixedWindowBoundaryBurst` |
| Sliding counter: over-admission bounded and measured against the exact log on the same arrivals | uniform, bursty, and adversarial arrivals | `TestSlidingCounterError` |
| `AllowN` is all-or-nothing | concurrent `AllowN` calls | `TestAllowNAtomic` |
| Under 16 concurrent callers, no algorithm admits more than its bound | contention | `TestConcurrentNeverExceeds` (`-race`) |
| `Keyed` tracks at most `maxKeys` keys, and evicts idle ones | many distinct keys | `TestKeyedBounded` |
| No goroutine per limiter or per key | every test | leak check in `TestMain` |

### Non-goals

Distribution, adaptive limits, weighted fairness between keys, persistence across restarts.

## Design

**Compute, don't tick.** Every algorithm keeps a small amount of state and updates it lazily when called. The token bucket stores `tokens float64` and `last time.Time`; on each call it adds `rate × elapsed` tokens (capped at `burst`), then tries to take. No goroutine, no ticker, no drift, no ticks dropped for a slow refiller (Chapter 9), and a limiter that nobody calls costs nothing. `golang.org/x/time/rate`, the standard library-adjacent limiter, is a token bucket built on the same principle; read its source after building yours, and compare its `Reserve` API — which lets a caller learn *when* a permit will be available without blocking — with your `Wait`.

**The check-then-act you must not write.**

```go
if tb.available() >= 1 {   // check
    tb.take(1)             // act -- another goroutine may have taken the last token in between
}
```

This is Chapter 8's lost update in its most natural form, and it over-admits under concurrency. Refill, check, and take must be one atomic step: under the limiter's mutex, or in a compare-and-swap loop.

**Mutex versus lock-free token bucket.** The mutex version is ten lines and correct. The lock-free version packs the state into something a CAS can update atomically: store both "tokens" and "last refill" as one value — for example, the *time at which the bucket will next be empty* (a "theoretical arrival time", as in GCRA, the generic cell rate algorithm) in an `atomic.Int64` of nanoseconds. `Allow` computes the new value from the old and the current time and retries the CAS on conflict. It is a good exercise in reducing two-word state to one word (Module 04, Chapter 8: an invariant across two atomics is not atomic) and a good lesson in when lock-free is worth it — which the measurement answers.

**The algorithms, and what each costs.** The table you will fill in with measurements; the shape is known in advance:

| Algorithm | State per limiter | Accuracy | Bursts |
|---|---|---|---|
| Token bucket | two numbers | exact against its own definition | up to `burst`, by design |
| Leaky bucket (queue) | a queue of up to `capacity` waiters | smooth output rate | absorbed by queueing, not admitted |
| Fixed window | a count and a window start | up to 2× at boundaries | at window edges |
| Sliding log | one timestamp per admitted request in the window | exact | none beyond the limit |
| Sliding counter | two counts and a window start | approximate — assumes the previous window's requests were evenly spread | small, measured |

**`Keyed`.** A map from key to `(limiter, lastUsed)` behind a mutex — or sharded (Chapter 6) if the measurement says the map's lock is the bottleneck. Eviction is lazy: on access, or by an occasional sweep driven by calls rather than a background goroutine. The subtle decision is what to do when `maxKeys` is reached and a new key arrives: evicting an active key resets its limit (a client can escape its limit by forcing evictions); rejecting new keys lets an attacker lock out new clients. Write down which you chose and why.

## Build guide

**Milestone 1 — `Clock` and the token bucket (mutex).** *Test:* burst and bound tests under simulated time; `Wait` with cancellation. Write the bound test as a property: generate random arrival sequences, and for every interval check the bound.

**Milestone 2 — fixed window and sliding log.** *Test:* the boundary-burst test demonstrates the fixed window's 2× admission — assert it happens; the sliding log's exactness under the same adversarial pattern.

**Milestone 3 — sliding counter and leaky bucket.** *Test:* measure the sliding counter's over-admission against the sliding log on identical arrivals, and assert it stays within a bound you derive and justify in `DESIGN.md`.

**Milestone 4 — concurrency.** `TestConcurrentNeverExceeds` for every algorithm, under `-race -count=50 -cpu=1,4,16`. Add a test seam between refill and take in a deliberately broken version to show the test catches the check-then-act race deterministically (Chapter 12).

**Milestone 5 — the lock-free token bucket.** Same tests; then the contention measurement.

**Milestone 6 — `Keyed`.** Bounded, evicting, no background goroutine. *Test:* a million distinct keys stay within `maxKeys`; an idle key is evicted; an active key is not.

**Milestone 7 — measurement.** Below.

## Testing

- Every guarantees-table row, by its named test, with simulated time — no `time.Sleep` anywhere in the test files (Chapter 12 measured why). Grep for it in CI if you want the rule enforced.
- **Property tests.** Random arrival processes (Poisson, bursty on-off, adversarial window-edge bursts) against each algorithm's stated bound; a failure should print the seed and the arrival sequence.
- **A differential test.** Run the sliding counter and the sliding log on identical arrivals and record the difference; this is both a test and the data for the accuracy table.
- **Leak check** in `TestMain`: none of these limiters should ever start a goroutine.

## Measurement

In `projects/ratelimit/REPORT.md`, with the machine and clock regime stated:

1. **The comparison table.** For each algorithm: bytes of state per limiter (and per key in `Keyed`) at limits of 10, 1,000, and 100,000 per window; over-admission against the exact log on uniform, bursty, and adversarial arrivals; worst-case admission in any window.
2. **Contention.** `Allow` ns/op for the mutex and lock-free token buckets at 1, 4, and 16 goroutines (`RunParallel` with `-cpu=1,4,16`), and a sharded variant (*N* sub-buckets of rate/*N*). Predict the ranking from Module 04's numbers first, and report the accuracy the sharded variant gives up.
3. **Burst behaviour.** A client idle for 10 s then sending 1,000 requests at once, against a token bucket with rate 100/s and burst 10, 100, and 1,000: requests admitted in the first second. This is the number that settles "what does our limit actually allow?"
4. **`Keyed` under key churn.** Memory and ns/op for 10⁶ distinct keys arriving over time, with and without eviction.

## Definition of done

- [ ] Interface implemented; every guarantees-table row verified by its named test, in simulated time
- [ ] `-race -count=50 -cpu=1,4,16` clean for every algorithm; no goroutines started by the package
- [ ] `go vet` clean
- [ ] `REPORT.md` with the comparison table filled from measurement, the contention results, and the burst numbers — predictions beside results
- [ ] `DESIGN.md`: the algorithm you would choose for (a) an API quota, (b) protecting a fragile downstream, (c) per-IP abuse limiting, with reasons; `Clock` versus `synctest`; the `Keyed` eviction policy and its security consequence
- [ ] Instrumented (once Module 15 is reached)

## Extensions

- GCRA as its own `Limiter`, and a proof that it is equivalent to a token bucket.
- A Redis-backed distributed token bucket (Module 09) with a measurement of added latency per request, and what happens to the limit when Redis is unreachable (fail open or fail closed — a product decision, not a technical one).
- An HTTP middleware that returns `429` with an accurate `Retry-After` computed from the limiter's state.
- Hierarchical limits: a request must pass its key's, its tenant's, and the global limiter, atomically — and what "atomically" costs.

## Interview perspective

"Design a rate limiter" is one of the most common system-design questions there is, and most answers name "token bucket" and stop. Having built this, you can say what each algorithm guarantees and what it costs in memory, show the fixed window's 2× boundary burst and why it matters, explain why the refill must be lazy rather than on a ticker, write the check-then-act bug and its fix on a whiteboard, and give measured numbers for mutex versus lock-free under contention. The follow-up — "now across twenty instances" — is where Modules 09–12 take over, and you will know exactly which property you are about to lose.
