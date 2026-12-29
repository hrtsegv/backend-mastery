---
title: "Connection management"
description: The pool that decides most of your latency — how it works, how to size it, the idle-timeout mismatch that silently defeats it, connection storms after a restart, and the load-balancer trap that turns reuse into errors.
---

# Connection management

A service's p99 doubles and nobody can find the slow code, because there is none: the pool's `MaxIdleConnsPerHost` is at its default of 2, and most requests are paying a TCP and TLS handshake that a reused connection would have skipped. A different service reuses connections perfectly for 59 seconds and then, on a request 61 seconds later, gets `EOF` on a POST that was never retried — because a load balancer closes idle connections at 60 seconds and the client keeps them for 90. A third service restarts and takes its upstream down with it: 200 instances all reconnect at the same instant.

Chapter 1 measured the stake: reuse removed ~4 ms of an 8.8 ms loopback request, and across a region it removes the *round trips* of a TCP and TLS handshake — 160 ms at 80 ms RTT. The connection pool is therefore the single highest-leverage component on the request path, and it is also the one with the most silent failure modes, because a pool that is not working still returns correct responses — just slowly, or with occasional errors that look like the network's fault. This chapter is how pooling works, how to size it, and each of the three incidents above.

:::tip[Predict first]
A Go service calls one upstream with 50 concurrent goroutines using `http.DefaultClient`, 2,000 requests total. How many TCP connections does it open? Then: the upstream's load balancer closes idle connections after 60 s and the client's `IdleConnTimeout` is the default 90 s. When a request arrives 70 s after the last one, what does the client do — reuse the dead connection and fail, or something else? Does the answer change for a POST?
:::

## What a pool is for

A connection is expensive to create (a TCP handshake, a TLS handshake — Chapters 3 and 7) and cheap to keep (a socket, some kernel buffers, a goroutine parked in the netpoller — Module 02). A pool exploits that asymmetry: after a request completes, the connection is kept **idle** rather than closed, and the next request to the same host reuses it. The stages a pool manages:

```mermaid
stateDiagram-v2
    [*] --> Dialing: no idle conn available
    Dialing --> InUse: handshakes complete
    Idle --> InUse: reuse (fast path)
    InUse --> Idle: request done, body closed
    Idle --> Closed: IdleConnTimeout, or pool full (MaxIdleConnsPerHost), or peer closed
    InUse --> Closed: error, or older than the pool allows
    Closed --> [*]
```

The pool's job is to keep enough idle connections that requests find one, without keeping so many that they waste sockets on both ends. Every setting in `http.Transport` is a knob on that trade-off, and the defaults (Chapter 8) are tuned for a client making occasional requests to many hosts — precisely the *opposite* of a backend service hammering one upstream.

## The `MaxIdleConnsPerHost` trap

The first incident, and the answer to the prediction's first half. `http.Transport`'s `MaxIdleConnsPerHost` defaults to **2** (`DefaultMaxIdleConnsPerHost`, verified in the source). With 50 concurrent requests in flight, 50 connections exist; when they finish, only **2** are kept idle and the other 48 are **closed**. The next burst of 50 finds 2 idle connections and dials 48 fresh ones. Measured, `projects/labs/03-networking/pooltrap` — 50 workers × 40 requests = 2,000 requests to one host:

```
MaxIdleConnsPerHost=default (2) 2000 requests in 219ms: 630 dials, +630 TIME_WAIT sockets from this phase
MaxIdleConnsPerHost=50          2000 requests in 156ms: 50 dials, +50 TIME_WAIT sockets from this phase
```

**630 dials versus 50** — a 12× difference in connection churn, for identical work. On loopback with no TLS the latency difference is modest (219 ms vs. 156 ms, ~30%); against a real upstream at 5 ms RTT with TLS, each of those 580 extra dials costs a TCP round trip plus a TLS handshake (~15 ms), and the p99 doubles exactly as in the opening incident. The 630 `TIME_WAIT` sockets are the second cost (Module 02's arithmetic: a client closing its own connections is limited to ~470/s per destination before ephemeral ports run out).

The rule follows directly: **a service that calls one upstream concurrently must set `MaxIdleConnsPerHost` to at least its expected concurrency to that host.** This is the single most common Go networking misconfiguration, it is invisible in code review, and `http.DefaultClient` has it by default.

## Sizing the pool

How many connections should the pool hold? Little's Law (Module 01) answers it: **concurrency = throughput × latency**. A service making 500 requests/s to an upstream with 20 ms latency has, on average, 500 × 0.02 = **10 requests in flight**, so it needs ~10 connections to never wait — plus headroom for variance, because the *peak* concurrency is higher than the mean (Module 01's queueing curve).

A practical sizing:

```
MaxIdleConnsPerHost ≈ peak concurrent requests to that host  (Little's Law at peak, plus 25–50% headroom)
MaxIdleConns        ≈ sum over hosts
MaxConnsPerHost      = a deliberate ceiling, or 0 for unlimited
```

`MaxConnsPerHost` deserves its own note: it bounds *total* connections (active plus idle) to a host, and when the limit is reached, requests **wait** for a connection rather than dialing a new one. That makes it a **backpressure** knob ([Module 10](../10-scalability/08-backpressure-and-flow-control.md)): instead of an unbounded fan-out that overwhelms an upstream, the caller queues. It is the right tool when you must not exceed an upstream's capacity — and a latent deadlock risk if the wait is unbounded, which is why it must be paired with a request context deadline so a waiting request eventually gives up rather than queueing forever. Chapter 17's P1.3 project builds exactly this: a bounded pool with a wait queue and a deadline.

The other end of the sizing question is the *upstream's* view: every connection your pool holds is a socket, a buffer, and a goroutine on the server (Module 02: ~2 KB in the Go process per connection end, plus kernel memory). A fleet of 200 instances each holding 100 idle connections is 20,000 connections the upstream must hold — which may be more than it can. Pool sizing is a two-sided decision, and "set it very large" is not free.

## The idle-timeout mismatch

The second incident, and the more interesting half of the prediction. The client keeps idle connections for `IdleConnTimeout` (default **90 s**); the server or load balancer closes them after *its* idle timeout (often 60 s, sometimes much less — Chapter 2's NAT can be minutes). When the server's timeout is shorter, the client's pool holds entries that are already dead.

What happens next is not what most people expect. Measured, `projects/labs/03-networking/idletrap` — server `IdleTimeout` 1 s, client `IdleConnTimeout` 90 s, requests 1.5 s apart:

```
server IdleTimeout=1s; client IdleConnTimeout=90s; requests 1.5 s apart.
GET  #1: err=<nil>                    RE-DIALED (pool entry was dead)
GET  #2: err=<nil>                    RE-DIALED (pool entry was dead)
POST #3: err=<nil>                    RE-DIALED (pool entry was dead)
POST #4: err=<nil>                    RE-DIALED (pool entry was dead)
total: 4 requests, 4 dials — the keep-alive pool bought nothing; every request paid a handshake.
```

**No errors — and no reuse either.** Go's transport runs a background read on each idle pooled connection; when the server's FIN arrives, the transport notices the connection is dead, removes it from the pool, and dials a fresh one *before* the request is written. So the common symptom of an idle-timeout mismatch is not failures; it is **silent connection churn**: the pool exists, is configured, and buys nothing, because every entry is dead by the time it is reused. The service pays a handshake on every request while its dashboards show a healthy pool.

The failure case is the **race**, and it is why the prediction asks about POST. If the server's FIN has *not yet arrived* when the client takes the connection from the pool and writes the request, the write succeeds (Chapter 3: a write to a closed peer succeeds), the server's RST comes back, and the read fails with `EOF` or `connection reset`. Go's transport **retries** such a failure automatically — but only if the connection had been used before, and only for requests that it considers safe: GET, HEAD, OPTIONS and TRACE, or any request that carries an `Idempotency-Key` header (**[Implementation detail]**, `shouldRetryRequest` and `isReplayable` in `net/http`, Go 1.26). PUT and DELETE are *not* on this list, although HTTP calls them idempotent. **A POST is not retried**, so it surfaces as an error to the caller — the opening incident exactly: 59 seconds fine, 61 seconds a failed POST.

The fix is a rule worth memorizing: **set the client's `IdleConnTimeout` shorter than the shortest idle timeout anywhere in the path** (server, load balancer, NAT — Chapter 2). If the LB closes at 60 s, set `IdleConnTimeout` to 30–50 s and the client closes first, so it never holds a dead entry and never races. `http.Transport` has no maximum age for connections. If the path has other reasons to rotate them, close the idle ones yourself from time to time (`CloseIdleConnections`), or let the server do it. And make POSTs idempotent (Module 01's failure-first chapter, [Module 11's idempotency keys](../11-distributed-foundations/05-delivery-semantics.md)) so that a retry — whether the transport's or yours — is safe, because the race can never be fully eliminated.

## Connection storms

The third incident. When a service restarts, its pool starts empty, and every in-flight request dials. With 200 instances restarting together (a rolling deploy that is not rolling enough, or a cluster-wide event), the upstream sees a *synchronized burst* of thousands of connection attempts — filling its accept queue (Module 02: SYNs dropped, clients retrying after whole seconds), consuming its handshake CPU (Chapter 7: 1 to 3 ms of CPU per TLS handshake, so 3,000 simultaneous handshakes are 3 to 9 CPU-seconds), and in the worst case pushing it into the metastable state of Module 01 where retries keep the storm alive.

The same effect appears without a restart: Chapter 9's `h2` experiment showed that a *cold* burst to an HTTP/2 host opens many connections before ALPN consolidates them — a storm in miniature, inside one process. And the "thundering herd" of many clients reconnecting after an upstream restart is the mirror image.

The mitigations are all about desynchronizing and bounding:

- **Bound the burst**: `MaxConnsPerHost` makes excess requests wait rather than dial, converting a connection storm into a queue (with a deadline).
- **Warm the pool** at startup, *slowly* — a few connections, ramped, not all at once.
- **Jitter** everything that reconnects on a timer (Module 01's backoff-with-jitter: without jitter, clients that failed together retry together, forever).
- **Rolling restarts** with enough spacing that the fleet never reconnects simultaneously.

## Reading the pool's health

The pool is observable, and a service calling upstreams should watch:

| Signal | Where | What it means |
|---|---|---|
| Dials per request | `httptrace.GotConn{Reused}`, or a counting `DialContext` | ≫ 0 means the pool is not working (the churn above) |
| `ss -tan state time-wait \| wc -l` | the client host | high = client is closing connections (churn, or client closes first) |
| `ss -tan state established \| wc -l` per destination | the client host | the pool's actual size vs. your setting |
| `ss -tan state close-wait` | either side | connections the peer closed that we have not (Module 02: a leak) |
| Connection age distribution | application metric | a pool churning every request has an age distribution near zero |

The single most useful of these is **"what fraction of requests reused a connection"** — a one-line `httptrace` hook (Chapter 1) that turns every pool misconfiguration in this chapter into a number on a dashboard. A service that exports it finds the `MaxIdleConnsPerHost` trap and the idle-timeout mismatch in minutes instead of never.

## What breaks this design

- **`MaxIdleConnsPerHost = 2`** — 12× connection churn under concurrency (measured), a handshake per request, `TIME_WAIT` accumulation; set it to peak concurrency.
- **Idle-timeout mismatch** — silent churn (measured: 4 requests, 4 dials, zero reuse), plus a race that fails non-retryable POSTs; set the client's timeout below the path's shortest.
- **A client or transport per request** — no pool at all (Chapter 8); create once, share.
- **Unbounded pools to a shared upstream** — your 200 instances × 100 connections is 20,000 sockets on the upstream; size both sides.
- **Connection storms** — synchronized dialing after restarts fills accept queues and burns handshake CPU; bound, warm, jitter, stagger.
- **`MaxConnsPerHost` without a deadline** — requests queue forever instead of failing; always pair with a context deadline.

At 10× scale the pool settings that were merely wasteful become the bottleneck: the handshake CPU on the upstream, the ephemeral-port limit on the client (~470 connections/s per destination), and the upstream's socket memory all bind. At 100×, connection management stops being a client-side setting and becomes an architectural question — which is where Chapter 12's proxies and Chapter 13's discovery come in.

## Experiment

The claim under test: *the default pool churns connections 12×; an idle-timeout mismatch defeats the pool silently.*

```bash
# lab container
go run ./03-networking/pooltrap    # default (2) vs 50: dials and TIME_WAIT
go run ./03-networking/idletrap    # server closes at 1 s, client holds 90 s: 4 requests, 4 dials, no errors
go run ./03-networking/httptrace   # GotConn shows reused=true/false per request
```

Predict, then look:

1. In `pooltrap`, compute the handshake cost the default configuration would pay against a real upstream: 580 extra dials × (1 RTT + TLS handshake) at 5 ms RTT. How does that compare to the 63 ms difference measured on loopback, and what does that say about testing pool settings locally?
2. In `idletrap`, change the client's `IdleConnTimeout` to 500 ms (below the server's 1 s). Predict the dial count before running. Does the churn stop, or just move?
3. Modify `idletrap` so the requests are 0.5 s apart (inside the server's 1 s idle timeout). Now is the connection reused? This is the correctly-configured case — confirm it before trusting any pool.
4. Add a counting `DialContext` and an `httptrace.GotConn` hook to a service you operate and export "fraction of requests that reused a connection". What is it?

## Exercises

1. **Estimation.** A service makes 800 requests/s to an upstream with p50 15 ms and p99 120 ms latency. Size `MaxIdleConnsPerHost` using Little's Law at the mean and at the tail. Which number do you pick, and why is the tail number the one that matters for avoiding dials?
2. **Debugging.** A service's POSTs to an upstream fail with `EOF` roughly once every few hundred requests, always after a quiet period, and retrying always works. GETs never fail. Name the mechanism precisely (including why GETs are unaffected), give the configuration fix, and give the application-level fix that makes the residual race harmless.
3. **Design.** Your service calls an upstream that can handle 5,000 concurrent connections total, and you will run 100 instances. Choose `MaxIdleConnsPerHost`, `MaxConnsPerHost`, and `IdleConnTimeout`, stating the constraint each one respects and what happens at peak when your chosen limit binds.
4. **Reasoning.** A rolling deploy restarts 200 instances over 10 minutes; each opens 50 connections to a shared upstream on startup. Compare the upstream's handshake load to a simultaneous restart of all 200. Using 3 ms of CPU per TLS handshake (Chapter 7's upper limit), estimate the CPU-seconds, and the CPU *cores* that are busy, in each case.

## Common misconceptions

- **"The pool is working because I configured one."** A pool whose entries are dead on arrival (idle-timeout mismatch) or whose idle limit is 2 dials on most requests. Measure reuse, do not assume it.
- **"An idle-timeout mismatch causes errors."** Usually it causes *silent churn* — Go detects the dead connection and re-dials. Errors appear only in the race, and only for non-retryable requests like POST.
- **"Go retries failed requests, so the race is harmless."** Go repeats GET, HEAD, OPTIONS, TRACE, and requests with an `Idempotency-Key` header. A plain POST, PUT or DELETE surfaces the error.
- **"Bigger pools are always better."** Every connection costs the upstream a socket and memory; your pool size multiplied by your instance count is the upstream's problem.
- **"Connection setup is a one-time cost."** Only if connections are reused. With churn it is a per-request cost, and it is the largest single item on a fresh request (Chapter 1).

## Interview perspective

Pool questions are where Go networking knowledge shows: "your service is slow calling an upstream, and there's no slow code — what do you check?" (reuse rate, `MaxIdleConnsPerHost`, dials per request), "why do POSTs intermittently fail after idle periods?" (idle-timeout mismatch race, non-retryable methods), "how do you size a pool?" (Little's Law, both sides). Strong answers cite the default of 2, know the failure is usually churn rather than errors, and mention that the client's idle timeout must be shorter than the path's shortest.

## Solution to the prediction

With `http.DefaultClient` (`MaxIdleConnsPerHost = 2`) and 50 concurrent goroutines, 2,000 requests open **hundreds of connections** — measured at **630** — because only 2 are kept idle between bursts. With the server closing at 60 s and the client holding 90 s, the client does **not** reuse the dead connection and fail: Go's transport detects the peer's FIN on the idle connection, discards the entry, and **dials a fresh connection** — so the request succeeds but the pool bought nothing (measured: 4 requests, 4 dials, no errors). The answer *does* change for a POST in the **race** case — if the FIN has not yet been processed when the connection is taken, the write succeeds, the read fails, and Go repeats only GET-like requests and those with an `Idempotency-Key` header, so a plain POST surfaces the error to the caller.

## Summary

- Reuse removes the TCP and TLS handshakes from a request (Chapter 1: ~half of a loopback request; 2 RTT across a region); the pool is the highest-leverage component on the path.
- `MaxIdleConnsPerHost` defaults to 2 — measured 630 dials for 2,000 concurrent requests versus 50 when sized correctly; set it to peak concurrency (Little's Law plus headroom).
- `MaxConnsPerHost` bounds total connections and turns excess into a wait — a backpressure knob that needs a deadline to avoid queueing forever.
- An idle-timeout mismatch causes **silent churn**, not errors (Go discards dead entries and re-dials); errors appear only in the race, and only for non-retryable requests like POST. Set the client's `IdleConnTimeout` below the path's shortest idle timeout.
- Connection storms after restarts fill accept queues and burn handshake CPU; bound, warm slowly, jitter, and stagger. Export the reuse rate — it makes every failure in this chapter visible.

## Further reading

- [`net/http.Transport`](https://pkg.go.dev/net/http#Transport) — Go documentation (docs). Every field in this chapter, including the retry rules for failed reused connections; read `MaxIdleConnsPerHost`, `MaxConnsPerHost`, and `IdleConnTimeout` carefully before configuring a service.
- [The complete guide to Go net/http timeouts](https://blog.cloudflare.com/the-complete-guide-to-golang-net-http-timeouts/) — Filippo Valsorda, Cloudflare (blog). Pairs with Chapter 8; the timeout and pool settings are one subject in practice.
- [Little's Law as Viewed on Its 50th Anniversary](https://doi.org/10.1287/opre.1110.0940) — John D. C. Little (paper, 2011), revisited from Module 01. Pool sizing is Little's Law applied to connections; the paper's generality is why the same equation sizes threads, connections, and queues alike.
