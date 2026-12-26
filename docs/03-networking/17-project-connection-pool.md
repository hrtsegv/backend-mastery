---
title: "Project P1.3 · Connection pool"
sidebar_label: "Project: Connection pool"
description: Build a bounded connection pool with a fair wait queue, idle reaping, health checking, and leak detection — size it with Little's Law, and prove under load that it does what Chapter 11 says a pool must.
---

# Project P1.3 · Connection pool

**Module:** 03 · Networking · **Level:** 1 · **Builds on:** [P1.1](./15-project-tcp-server.md) · **Code:** `projects/connpool/`

## Why are we building this?

Chapter 11 argued that the pool is the highest-leverage component on the request path and measured what a misconfigured one costs: 630 dials instead of 50, a handshake on every request, silent churn when timeouts mismatch. But `http.Transport` hides the mechanism — you tune numbers and observe outcomes without ever handling the wait queue, the reaper, or the moment a pooled connection turns out to be dead.

Pools are also everywhere below HTTP: `database/sql` has one (Module 06 reads its source), every database driver has one, gRPC has one, and every service you write that talks to something stateful will either use one or need one. The invariants are the same each time, and they are subtle enough that production pools get them wrong: fairness under contention, not leaking on every error path, distinguishing "idle and healthy" from "idle and dead", and bounding the wait so a saturated pool fails fast instead of hanging forever.

This is also the first project where **correctness under concurrency** is the whole difficulty. The API is six methods; making it correct with 200 goroutines, cancellations, and failures interleaving is the work — and it is the bridge into Module 05.

## What concepts does it teach?

- **Bounded resources and backpressure** (Module 01's queueing, Chapter 11's `MaxConnsPerHost`): what happens when demand exceeds the limit, and why "wait" needs a deadline.
- **Little's Law sizing** (Module 01) applied to connections, and verified against measurement rather than assumed.
- **Fairness**: a wait queue that does not starve — the difference between a channel-based semaphore (FIFO-ish) and a mutex-plus-condition (potentially unfair), and why starvation is invisible in averages but obvious in p99.
- **Liveness of idle resources** (Chapter 3, Chapter 11): a pooled connection can be dead without anyone knowing; health checks, max lifetime, and detecting the peer's FIN.
- **Cancellation** (`context`): a caller that gives up must not leak its slot, and must not take a connection it will never use.
- **Leak detection**: the accounting that proves every acquired connection was returned — the invariant that, violated, produces Module 02's descriptor exhaustion.
- **Testing concurrent code** (a preview of [Module 18](../18-testing/07-every-interleaving.md)): deterministic tests for a thing whose bugs are timing-dependent.

## What are we deliberately NOT implementing?

- **Per-host pooling / multi-host routing.** One pool, one destination. Multiplexing across hosts is Chapter 13's discovery plus a map of pools; the mechanics per pool are identical.
- **HTTP semantics.** This pools `net.Conn`s (to P1.1's server); it does not know about requests. That separation is the point.
- **Automatic retry on a dead connection.** The pool reports the connection is bad; the *caller* decides (Chapter 11: retry safety depends on idempotency, which the pool cannot know).
- **Adaptive sizing.** Fixed limits; adaptive concurrency limits are [Module 10](../10-scalability/10-admission-control.md).
- **Multiplexed connections.** One user at a time per connection. HTTP/2-style multiplexing (Chapter 9) changes the model completely — connections are shared, not exclusive — and is worth noting as an extension.

## What assumptions are we making?

- **Connections are interchangeable** — any pooled connection can serve any caller (true for a stateless protocol, false for one with per-connection session state, which is why `database/sql` has `Conn` for session affinity).
- **A connection is exclusive to its holder** until returned (no multiplexing).
- **The destination is a single address.** Discovery changes (Chapter 13) are out of scope.
- **Health can be approximated** by "the peer has not closed it and it is not too old" — a cheap check, not a guarantee, since Chapter 3 established that only *using* a connection proves it works.

## What would break at larger scale?

- **One mutex over the whole pool** becomes contended at high acquire rates (Module 04's contention profiling will show it); sharding or a lock-free free-list is the next step.
- **A global wait queue** with many waiters is a thundering-herd risk on release; the channel-based design avoids the worst of it.
- **Reaping with one timer goroutine** scanning all idle connections is O(n) per tick; at tens of thousands of connections, a heap ordered by deadline is the structure.
- **No per-destination isolation** means one slow destination can consume the whole pool — the bulkhead problem ([Module 17](../17-reliability/05-breakers-and-bulkheads.md)).

## How could we evolve it?

- Per-host pools behind a map, with discovery-driven add/remove (Chapter 13).
- Multiplexed connections (N callers per connection) — which turns "acquire a connection" into "acquire a stream" and changes the fairness problem entirely (Chapter 9).
- Adaptive limits driven by observed latency (Module 10's admission control).
- This pool, or its lessons, appear again in `database/sql`'s pool (Module 06's source expedition) and in the capstone's client.

---

## Specification

### Interface

```go
// Package connpool provides a bounded pool of reusable connections.
package connpool

type Config struct {
    MaxOpen         int           // total connections (in use + idle); 0 = unlimited
    MaxIdle         int           // idle connections retained
    IdleTimeout     time.Duration // close an idle connection after this long unused
    MaxLifetime     time.Duration // close any connection older than this, idle or not
    HealthCheck     func(net.Conn) error  // optional, called before handing out an idle conn
    Dial            func(ctx context.Context) (net.Conn, error)
}

type Pool struct { /* ... */ }

type Conn struct { /* wraps net.Conn */ }

func New(cfg Config) *Pool

// Acquire returns a connection, waiting if the pool is at MaxOpen.
// It respects ctx cancellation and deadline.
func (p *Pool) Acquire(ctx context.Context) (*Conn, error)

// Release returns the connection to the pool. If bad is true (the caller saw a
// protocol or I/O error on it), the connection is closed instead of pooled.
func (c *Conn) Release(bad bool)

func (p *Pool) Close() error   // close all connections; Acquire returns ErrPoolClosed
func (p *Pool) Stats() Stats   // Open, InUse, Idle, WaitCount, WaitDuration, Dials, Closes...
```

The `Release(bad bool)` signature is a deliberate design decision worth noticing: the pool cannot tell whether a connection is still usable after the caller used it (Chapter 3: a successful write proves nothing), so the caller — who saw the error — must say. `database/sql` makes the same choice.

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| Open connections never exceed `MaxOpen` | any concurrency, including cancellations mid-wait | `TestMaxOpenNeverExceeded` |
| Idle connections never exceed `MaxIdle` | bursty release | `TestMaxIdle` |
| `Acquire` returns `ctx.Err()` promptly when the context is cancelled or expires while waiting | pool saturated | `TestAcquireRespectsContext` |
| A cancelled waiter does not consume or leak a connection | cancel during wait, then others acquire | `TestCancelledWaiterDoesNotLeak` |
| Every acquired connection is accounted for; after all releases, `InUse == 0` | random acquire/release/error mix | `TestNoLeakUnderChaos` |
| Connections idle longer than `IdleTimeout` are closed | quiet period | `TestIdleReaping` |
| Connections older than `MaxLifetime` are not reused | long-running pool | `TestMaxLifetime` |
| A connection the peer closed is not handed to a caller (health check / detection) | server closes idle conns | `TestDeadConnectionNotReused` |
| Waiters are served without starvation | sustained saturation | `TestFairness` (p99 wait bounded) |
| After `Close`, all connections are closed and `Acquire` fails | — | `TestClose` |

### Non-goals

Per-host routing, HTTP semantics, automatic retry, adaptive sizing, multiplexing.

## Design

**The core structure.** A mutex-protected struct holding: a slice/list of idle connections (with their last-used and creation times), a count of open connections, and a queue of waiters. The subtlety is the waiter queue — two designs, and the trade-off is worth understanding because you will meet both:

- **Channel-of-connections** (`chan *Conn` sized `MaxOpen`, pre-filled with tokens): `Acquire` is a `select` on the channel and `ctx.Done()`, which gives cancellation and rough FIFO fairness almost for free. Simple and hard to get wrong; less flexible for policies like "prefer the youngest idle connection".
- **Mutex + explicit waiter list** (each waiter a channel it blocks on; `Release` hands the connection directly to the head waiter): more code, more ways to leak, but full control — and it is what `database/sql` does (`connRequests`), which is why Module 06's source expedition will look familiar.

Build the channel version first (it will pass most tests), then, if you want the deeper lesson, the explicit version — and discover that the hard part is the *hand-off*: when `Release` gives a connection directly to a waiter, and that waiter has already been cancelled, the connection must not be dropped on the floor. That single race is the most common bug in hand-written pools, and `TestCancelledWaiterDoesNotLeak` exists to catch it.

**Acquire, in outline:**

```go
func (p *Pool) Acquire(ctx context.Context) (*Conn, error) {
    // 1. fast path: an idle connection is available
    //    - check MaxLifetime and IdleTimeout; close and continue if stale
    //    - run HealthCheck if configured; close and continue if it fails
    // 2. under MaxOpen: dial a new one (outside the lock — dialing is slow
    //    and holding the lock across it serializes the whole pool)
    // 3. at MaxOpen: enqueue as a waiter and select on {handoff, ctx.Done()}
}
```

Step 2's parenthetical is the performance bug every first implementation has: dialing while holding the pool's lock turns a 1 ms handshake into 1 ms of blocked pool. Reserve the slot under the lock, release the lock, dial, and on failure give the slot back (and wake a waiter) — that error path is where the leak usually is.

**Detecting dead idle connections** (Chapter 11's idletrap, from the pool's side). Three mechanisms, increasing in cost and reliability:

1. **`MaxLifetime`** — cheap, no I/O, bounds the staleness window; the single most effective setting for the idle-timeout mismatch, because it guarantees connections are recycled before the peer's timeout if you set it below.
2. **A non-blocking read probe** before hand-out — set a zero read deadline and attempt a 1-byte read: `io.EOF` means the peer closed, `os.ErrDeadlineExceeded` means it is still open with no data pending (which is what a healthy idle connection looks like). Cheap, catches the common case, and is roughly what Go's transport does in the background.
3. **A protocol-level ping** via `HealthCheck` — a real round trip, definitive, and too expensive to do on every acquire.

Implement (1) and (2); expose (3) as the hook.

**Stats.** `WaitCount` and `WaitDuration` are the pool's most important outputs: a pool whose callers are waiting is a pool that is too small (or a downstream that is too slow), and these two numbers say so. Export them — Chapter 14's list includes them for a reason.

## Build guide

**Milestone 1 — the simple pool.** Channel-based, `MaxOpen` only, no idle management. Dial on miss; return to channel on release. *Test:* concurrency never exceeds `MaxOpen`; all connections returned.

**Milestone 2 — idle management.** `MaxIdle`, `IdleTimeout`, a reaper goroutine (with its own shutdown — "who stops it" per Module 01). *Test:* idle reaping closes connections; `MaxIdle` respected under bursty release.

**Milestone 3 — context and cancellation.** `Acquire` respects deadline and cancellation; a cancelled waiter leaks nothing. *Test:* the two context tests; run them under `-race` and with many iterations.

**Milestone 4 — liveness.** `MaxLifetime`, the read-probe, the `HealthCheck` hook. *Test:* point the pool at P1.1's server configured with a short `IdleTimeout`, and assert a dead connection is never handed out (this is Chapter 11's `idletrap` as a unit test — the most satisfying test in the project).

**Milestone 5 — instrumentation.** `Stats()`, including wait count and duration. *Test:* under saturation, `WaitCount` rises and `WaitDuration` is non-zero; under a well-sized pool, both stay near zero.

**Milestone 6 — measurement.** Below.

## Testing

- Every guarantees-table row.
- **Chaos test**: N goroutines for T seconds, each acquiring with a random timeout, doing a random-length operation, and releasing with `bad` set randomly ~5% of the time; plus the pool being `Close`d partway in one variant. Assert: `MaxOpen` never exceeded, no goroutine leaks, `InUse == 0` at the end, no panics. Run with `-race` and with `-count=50` — timing bugs appear at iteration 37, not iteration 1.
- **Fairness**: saturate the pool with more waiters than slots for 10 seconds and record each waiter's wait time; assert the p99 is within a small multiple of the mean (a starving pool shows an unbounded tail while the mean looks fine — Module 01's distributions lesson, applied to your own code).
- **Leak detection**: `goleak` for goroutines; an explicit connection-accounting assertion (dials − closes == open) after every test.

## Measurement

In `projects/connpool/REPORT.md`:

1. **Sizing versus Little's Law.** Drive P1.1's server through the pool at a fixed rate with a known per-request latency. Predict the required pool size (`concurrency = rate × latency`), then measure `WaitCount` at pool sizes below, at, and above the prediction. The point at which waiting starts should match the prediction — and if it does not, explain why (variance: Module 01's queueing curve says the *peak* concurrency exceeds the mean).
2. **Reuse versus churn.** Compare p50/p99 request latency with the pool enabled versus dialing per request (against P1.1's server, and again with TLS if you added it). This reproduces Chapter 1's measurement in your own code.
3. **Contention.** At high acquire rates, profile (`pprof` mutex/block profiles — Module 04 covers them) and report where the time goes. If you built both waiter designs, compare them.

## Definition of done

- [ ] Interface implemented; every guarantees-table row verified by its named test
- [ ] Chaos test passing under `-race` with `-count=50`
- [ ] `goleak` clean; connection accounting asserted in every test
- [ ] `REPORT.md` with the three measurements, including the Little's Law comparison
- [ ] `DESIGN.md`: the waiter design chosen and why, the hand-off race and how it is prevented, the liveness strategy, and what the pool deliberately does not decide (retry safety)
- [ ] A short note comparing your design to `http.Transport`'s settings (Chapter 11): which of your fields corresponds to `MaxIdleConnsPerHost`, `MaxConnsPerHost`, `IdleConnTimeout`

## Extensions

- Implement the mutex + explicit waiter-list design and compare fairness and contention against the channel version.
- Add per-destination pools behind a map, with add/remove driven by a discovery interface (Chapter 13).
- Add multiplexing (N users per connection) and observe how the fairness problem changes.
- Read `database/sql`'s pool (`sql.DB`'s `conn`, `putConn`, `connRequests`) — Module 06 does this as a formal expedition, but doing it now, with your own implementation fresh, is the best moment.

## Interview perspective

Connection pools are one of the most common "explain this system" topics for backend roles, because everyone uses one and few have built one. The questions: "how do you size a pool?" (Little's Law, with the tail), "what happens when the pool is exhausted?" (wait with a deadline — and what happens without one), "how do you know a pooled connection is still alive?" (you do not; lifetime bounds, probes, and the caller reporting failure), "what's the hardest bug?" (the hand-off race with a cancelled waiter). Having built it, you answer with the invariant and the test, which is a different class of answer.
