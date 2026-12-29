---
title: "Production quality is a set of defaults, not a degree of care"
sidebar_label: Production quality
description: Two variants of one service, same code and same work, under one injected dependency fault — what collapses, what the collapse looks like from inside the service, and the twelve requirements that form this module's spine.
---

# Production quality is a set of defaults, not a degree of care

A document store begins an index rebuild at 02:00 and its p99 goes from 25 ms to 2 s. The service in front of it is well-written Go: reviewed, tested, no race warnings, no obvious bug. Its own dashboard looks *better* than it did an hour ago — the p50 has dropped. Meanwhile every caller is timing out, the document store is receiving nearly twice its normal request rate, and the service has a thousand goroutines doing work for callers that left minutes ago. Nobody wrote a bug. The service simply had no opinion about what to do when something it depends on got slow.

This module is about the difference between a Go program and a Go service. This chapter establishes the bar by measuring it: the same handler, doing the same work, with and without eight defaults, under the same injected fault. The measurement produces the module's spine — twelve requirements, each owned by a later chapter — and, more usefully, it shows what each defect looks like *from inside the service*, which is where you will be when it happens.

:::tip[Predict first]
A service has one endpoint. The handler reads a small request body, calls one dependency, and returns its result. The dependency serves 8 requests concurrently with a 1024-deep wait queue and sheds anything beyond that with `503`. Requests arrive at a constant 250 per second (an open-loop test — [Module 01, Little's Law and the shape of queues](../01-engineering-foundations/04-littles-law-and-queues.md)), callers give up after 1 s, and 3 s into a 12 s run the dependency's latency goes from 25 ms to 2 s.

Variant **N** has no request deadline, no client timeout, no bound on in-flight work, and retries three times on error. Variant **H** has a 400 ms request deadline, a 150 ms per-attempt timeout, one jittered retry under a 10% budget, and a 128-request in-flight limit that rejects with `503`.

Write down, for each variant: how many of the ~3,000 callers get an answer at all; the **p50** before and during the fault; peak in-flight requests; how many requests the already-overloaded dependency receives; and how much work is still running when the load stops. Then: which variant opens more connections to the dependency, and why?
:::

## Two variants, one fault

`projects/labs/06-go-production/prodlab` is that setup. Both variants share the dependency, the load generator, the body size, and the work done per request; they differ only in the defaults listed above. Measured on the authoring machine for this module (AMD Ryzen 7 5800U, 16 threads, 14 GiB, Ubuntu 24.04, kernel 6.8, Go 1.26.6 — a different machine from Modules 01–05, so compare ratios across modules, not absolutes):

| | **N** — no defaults | **H** — eight defaults |
|---|---|---|
| Requests sent | 2,999 | 3,000 |
| Answered `200` | **749** | **749** |
| Answered with an error | 1,186 (`502`) | 2,251 (`504`) |
| **Got no answer at all** within the caller's 1 s | **1,064** | **0** |
| Caller p50, whole run | 26 ms | 151 ms |
| Caller p50, before the fault → during it | 26 → **1.8 ms** | 26 → 151 ms |
| Caller p99 / max | 1.001 s / 1.007 s | **320 ms / 323 ms** |
| Peak in-flight requests | **1,034** | **80** |
| Peak goroutines (whole process) | 6,159 | 714 |
| Peak heap | 82 MiB | 46 MiB |
| Requests the dependency received | **5,373 (1.79× arrivals)** | 3,333 (1.11× arrivals) |
| Connections opened to the dependency | 1,036 | **2,584** |
| Handlers still running when the load stopped | **1,032** (1,024 queued at the dependency) | **0** |
| Dependency calls completed for an absent caller | **1,064** | 0 |

The first row to read is the one that is *identical*: both variants answered exactly 749 requests successfully. **Hardening bought no throughput.** It could not: throughput here is set by the dependency's capacity (8 concurrent × 25 ms = 320/s before the fault, 4/s after), and no amount of client-side discipline changes that. What the defaults bought is everything else — and that is the point. Production quality is not about doing more work. It is about what happens to the work you cannot do.

## Reading the collapse

Each number in that table is a mechanism, and each mechanism is a later chapter.

**The p50 improved during the outage: 1.8 ms, down from 26 ms.** This is the single most dangerous number in the table. Variant N's fast path is now the *failure* path: once its queue is full, the dependency sheds instantly with `503`, so N burns three attempts in about two milliseconds and returns `502`. More than half of the requests that arrive during the fault are now faster than any request was when the service worked. The p50 of the whole run hides even that: it stays at 26 ms, because its middle request happens to come from the three healthy seconds. A percentile over a window that mixes two regimes describes neither. A dashboard showing p50 latency and a success-rate panel averaged over five minutes would show *improvement* in latency and a gentle dip in success. **[Approximation]** The general rule: whenever a failure path is cheaper than the success path, latency percentiles move the wrong way under failure, and any alert threshold on latency alone goes quiet exactly when it should fire. Chapter 11 makes the RED metrics (rate, errors, duration) separate per outcome for this reason; averaging a success-path latency with a failure-path latency produces a number that describes neither.

**1,064 callers got no answer at all.** Not an error — nothing, until their own 1 s budget expired. Variant N has no deadline of its own, so its response time is whatever the dependency's queue decides; the caller's timeout became the only timeout in the system. That is the central asymmetry of a service with no deadline: **you have not avoided timing out, you have delegated the decision to your caller, who has less information than you do.** H answered all 3,000 within 323 ms — 2,251 of those answers were `504`, which is a *useful* answer: it is attributable, it is countable, it arrives in time for the caller to do something, and it does not hold a connection open. Chapters 6 and 10 own the deadline; Chapter 4 owns why `504` rather than `502` matters to whoever reads it.

**Peak in-flight work: 1,034 against 80.** Nobody chose 1,034. By [Little's Law](../01-engineering-foundations/04-littles-law-and-queues.md), in-flight = arrival rate × latency, so with 250/s arriving and the dependency's queue setting latency, N's concurrency is a function of the dependency's slowness — unbounded in principle, and bounded in this run only by the dependency's 1024-deep queue. Every one of those in-flight requests holds a goroutine, a request body, a connection, and a file descriptor ([Module 02, file descriptors](../02-operating-systems/03-file-descriptors.md)); 6,159 goroutines and 82 MiB is what that costs here, and `EMFILE` is what it costs at a slightly larger scale. This is [Module 05's bounded concurrency](../05-go-concurrency/03-bounded-concurrency.md) applied at the service's edge rather than inside a worker pool, and Chapter 10 returns to it.

Now the honest part, and the first of two findings that cut against the hardened variant: **H's 128-request in-flight limit never engaged.** It shed nothing. The 400 ms deadline had already bounded concurrency at 250/s × 0.32 s ≈ 80, below the limit. A deadline *is* a concurrency bound — Little's Law again, read in the other direction. The explicit limit is still worth having, because it is the bound that holds when the deadline is wrong, when a handler has an unbounded internal loop, or when arrival rate spikes rather than latency; but a service whose deadlines are tight rarely reaches its concurrency limit, and a service that reaches its concurrency limit constantly usually has a deadline problem rather than a sizing problem. That is a diagnostic worth remembering.

**1,032 handlers were still running after the load stopped, 1,024 of them queued at a dependency for callers who had all left.** And 1,064 dependency calls eventually *completed* for a caller that was already gone. Variant N builds its outbound request with `http.NewRequest`, not `http.NewRequestWithContext`, so the request's cancellation never reaches the dependency call: a client disconnect ends nothing. This is the specific line of code that converts a slow dependency into a self-sustaining load source — the service keeps feeding work into an overloaded dependency on behalf of nobody. It is also why N's run ends with a thousand goroutines that the shutdown sequence from [Module 05, Chapter 10](../05-go-concurrency/10-graceful-shutdown.md) would have to wait for or abandon. Chapter 6 makes context propagation a property of the handler; Chapter 10 makes it a property of every client.

**The dependency received 5,373 requests for 2,999 arrivals — 1.79×.** N retries three times with no backoff, no jitter, and no budget, and it retries the one error the dependency returns while overloaded: `503`. So the dependency's reward for shedding load is more load, delivered immediately, from a client that interprets "I am overloaded" as "try again now." H's budget held amplification to 1.11×. **[Common practice]** Retry budgets are standard in RPC frameworks (gRPC's `retryThrottling`, Envoy's retry budgets) precisely because per-request retry caps do not bound aggregate amplification: three attempts per request is 3× fleet-wide when everything fails, which is exactly when the dependency cannot absorb 3×. Chapter 10 measures this properly, including the case where retries are the thing that prevents recovery.

**And the second finding against H: it opened 2,584 connections where N opened 1,036.** The variant with a sized pool dialled 2.5× more. The cause is not the pool size — it is that H abandoned 2,584 attempts at their 150 ms deadline, and the counts are equal because **a request abandoned mid-flight costs exactly one connection.** `projects/labs/06-go-production/reuseprobe` isolates it: fifty sequential requests to one server, one idle connection permitted, handler 100 ms, and the only variable is the deadline.

```
50 sequential requests, handler takes 100ms, one host, idle connections allowed

deadline outlasts the handler  timeout 500ms  -> 50 succeeded,  1 connections dialled
deadline expires mid-request   timeout 50ms   ->  0 succeeded, 50 connections dialled
```

**[Implementation detail]** In Go 1.26's `net/http`, a connection whose request was cancelled cannot be returned to the idle pool — the server may still be writing a response to it, so its state is unknown and the transport closes it. The consequence is a real trade-off rather than a bug: aggressive per-attempt timeouts and connection reuse are opposed, and a timeout set just below the dependency's normal latency converts a latency problem into a dial storm, with its own TLS handshakes and `TIME_WAIT` cost ([Module 03, connection management](../03-networking/11-connection-management.md)). Chapter 9 sizes this properly. It is also the best available illustration of why this module measures rather than asserts: both of H's surprises — the bound that never engaged and the pool that churned — are invisible to reasoning and obvious to a counter.

## What "production quality" means

The failures above are not an assortment. Every one is a missing bound, a missing attribution, or a missing decision. That gives a definition worth holding to:

> A service is production quality when **every wait and every resource it consumes is bounded by a number someone chose**, **every outcome is attributable to a cause someone named**, and **its behaviour under partial failure is a decision rather than an emergent property of its dependencies**.

Three things follow from the wording. First, "someone chose" — a default you inherited is not a choice; `net/http`'s server has no timeouts at all unless you set them ([Module 03, HTTP/1.1](../03-networking/08-http1.md)), and `http.Client`'s zero value waits forever. Second, "attributable" is about the reader of your telemetry, not about correctness: N's `502` and H's `504` are both failures, but only one of them tells on-call where to look. Third, "under partial failure" — not under load and not under outage. Total failure is easy; the dangerous regime is one dependency getting slow while everything else is fine, which is the regime the lab injects and the regime in which services destroy themselves.

This is the module's spine. Each row is a requirement, the mechanism that meets it, and the chapter that owns it:

| # | Requirement | Mechanism | Chapter |
|---|---|---|---|
| 1 | Every wait is bounded | server timeouts, request deadline, per-attempt timeout, deadline propagation | 6, 7, 10 |
| 2 | Every resource is bounded | in-flight limit, body limit, pool caps, queue caps, metric cardinality caps | 6, 9, 10, 11 |
| 3 | Work stops when its caller is gone | a context on every outbound call, honoured end to end | 6, 10 |
| 4 | Retries cannot multiply load | attempt caps, jittered backoff, budgets, breakers, hedging with care | 10 |
| 5 | Every outcome is attributable | error taxonomy, wrapping, one error boundary per layer, status mapping | 4 |
| 6 | Bad configuration cannot start | validation and fail-fast at startup; no meaningful zero values | 5 |
| 7 | Secrets cannot reach a log | redaction at the type, not at the call site | 5 |
| 8 | Components stop in order, within a budget | reverse-dependency shutdown, per-phase deadlines | 6 (Module 05, ch. 10) |
| 9 | The service reports rate, errors and duration per outcome, with context | `slog` with structure, RED metrics, traces | 11 |
| 10 | The code admits being tested | dependency direction, consumer-defined interfaces, injectable clocks and clients | 2, 3 |
| 11 | Behaviour is verified without the real world | table tests, fakes, integration tests, fuzzing, golden files | 12 |
| 12 | What ships is known and reproducible | MVS, `go.sum`, `govulncheck`, stamped and reproducible builds, minimal images | 13, 14 |

Twelve rows, and the lab's eight defaults cover only the first four. The hardened variant has no error taxonomy, no validated configuration, no shutdown sequence, no instrumentation and no build discipline. It is not production quality either. It is a demonstration that the first four rows alone change the failure mode from "destroys itself and its dependency, silently" to "degrades, visibly, within a bound."

## Cargo-cult classification

"Production-ready checklist" is a genre, and much of it is not load-bearing. Classifying ([Module 01, trade-off reasoning](../01-engineering-foundations/07-trade-off-reasoning.md)):

- **Timeouts on every outbound call** — *production pattern*. It is the only item above with no defensible exception, and the lab shows why.
- **Retry budgets and circuit breakers** — *trade-off*, not an unqualified good. Both shed load that might have succeeded, and a breaker adds a state machine that can be wrong; Chapter 10 measures a case where retries make recovery impossible and one where a breaker extends an outage.
- **Graceful shutdown** — *production pattern* with a *measurable* bound (Module 05, Chapter 10); it reduces loss, it does not prevent it.
- **The 12-factor "config in the environment"** — *historical artifact* generalised into dogma. It was written for Heroku-era PaaS deployments; it is silent about validation, typing, and secret material, which are the parts that break services. Chapter 5 takes it apart.
- **Readiness and liveness probes** — *production pattern* and *common footgun*: a liveness probe that fails under load restarts a service that is merely busy, converting a slowdown into an outage.
- **"No `interface{}`", "90% coverage", "one package per layer"** — *conventions*, sometimes useful, routinely enforced where they cost more than they return. Coverage in particular measures lines executed, not behaviour asserted; Chapter 12 is explicit about what it does and does not tell you.
- **Panic-free code** — *misconception dressed as a standard*. `net/http` recovers a handler panic per request; the decision is what the panic *policy* is at each boundary (Module 05, Chapter 11), not whether `panic` appears in the source.

## What breaks this design?

The hardened variant is the baseline for the rest of the module, so its own limits should be stated now.

- **Shedding moves the problem to the caller.** H returned 2,251 `504`s. If its caller retries all of them without a budget, the amplification reappears one level up, and the aggregate is worse than N's because it is now spread across a fleet. Load shedding only helps a system where the *whole* chain has budgets — a property of the architecture, not of any one service (Modules 10 and 17).
- **A 400 ms deadline is a number from nowhere.** It was not derived from a caller's budget, and nothing propagates it: a dependency receiving H's request has no idea how long it has. Deadline *propagation* is what makes per-service deadlines coherent, and it needs a transport that carries it (Chapter 7's gRPC deadlines; a header convention for HTTP).
- **One in-flight limit for all requests starves the cheap ones.** A single semaphore treats a 2 ms cache hit and a 300 ms report identically; under saturation the expensive requests occupy the bound and the cheap ones are rejected. Per-class limits, priorities, and queue disciplines are [Module 10](../10-scalability/10-admission-control.md).
- **Fixed numbers age.** 128 and 400 ms were right for 250/s against this dependency. Adaptive concurrency (gradient/Vegas-style limits, [Module 10](../10-scalability/10-admission-control.md)) exists because hand-set bounds drift away from the system they were measured against.
- **No bound helps if there is no capacity.** The dependency served 4 requests/s while slow; nothing in this chapter changes that. Client-side discipline converts an unbounded failure into a bounded one — it does not create throughput, and the measurement says so: 749 successes either way.
- **The checklist becomes the cargo cult.** Twelve rows invite being satisfied by annotation rather than by measurement. The defence is that every row above is verifiable: each has a number you can measure or a test you can fail, and the checkpoint for this module is a code review, not a quiz.

## Experiment

The claims under test: *the same code with and without eight defaults has the same throughput and a different failure mode; the failure path can be faster than the success path; in-flight work is set by the slowest dependency unless something bounds it; and an abandoned request costs a connection.*

```bash
cd projects
go run ./labs/06-go-production/prodlab
go run ./labs/06-go-production/reuseprobe
```

Predict, then measure:

1. Raise the arrival rate to 600/s (`-rate 600`). Which of H's numbers change and which do not? Predict whether the 128-request limit engages now, using Little's Law, before you run it.
2. Set `-slowlat 200ms` instead of 2 s. H's per-attempt timeout is 150 ms. Predict H's success count: the dependency is now fast enough to be useful and too slow for H's deadline. This is the most common real misconfiguration in the chapter — a timeout tuned to healthy latency.
3. Give the naive variant one change only: `http.NewRequestWithContext(r.Context(), …)`. Which rows of the table move? Predict before running, then explain why the *dependency's* received count changes.
4. Remove the dependency's queue bound (set `depQueue` to 1 million) so it never sheds. Predict N's p50 now, and whether the 502 count survives.
5. In `reuseprobe`, raise the timeout in 10 ms steps from 50 ms to 150 ms and plot dials against timeout. Where is the knee, and what does its position tell you about choosing a timeout from a latency distribution rather than from a mean ([Module 01](../01-engineering-foundations/05-latency-is-a-distribution.md))?

## Exercises

1. **Code review.** A colleague's handler calls two dependencies and is "ready for production." Name every missing requirement from the twelve-row table, then rank them by blast radius — which one, alone, can take down a dependency shared with other services?

   ```go
   // FLAWED: do not copy
   func (s *Server) Handle(w http.ResponseWriter, r *http.Request) {
       var req Request
       json.NewDecoder(r.Body).Decode(&req)
       user, err := s.users.Get(req.UserID)      // no ctx, no timeout
       if err != nil {
           log.Printf("get user: %v", err)
           w.WriteHeader(500)
           return
       }
       for i := 0; i < 3; i++ {
           if err = s.billing.Charge(user, req.Amount); err == nil {
               break
           }
       }
       json.NewEncoder(w).Encode(Response{OK: err == nil})
   }
   ```
2. **Estimation.** A service receives 2,000 requests/s and calls one dependency whose p99 is 40 ms. The dependency's p99 degrades to 1.5 s. With no deadline and no concurrency limit, how many requests are in flight at steady state, and how much memory do they hold if each carries a 32 KiB buffer? At what in-flight count do you exhaust a 65,536-descriptor limit, assuming one inbound and one outbound connection per request?
3. **Design.** Derive a deadline budget for a three-hop chain (gateway → service → store) where the end user's budget is 2 s. Allocate per-hop deadlines, state what each hop does with the remaining budget, and say what breaks if a middle hop ignores the propagated value.
4. **Debugging.** On-call reports: p50 latency down, error rate up 4%, dependency CPU up 60%, no deploys. Give the three-measurement sequence that distinguishes "retry amplification from our service" from "the dependency got slower on its own," and name the metric that would have made it obvious at a glance.
5. **Implementation.** Add a `-variant` flag to `prodlab` that enables the eight defaults one at a time, and produce the table of which default is worth the most on its own. Predict the ranking first; the result is a good argument to keep for a code review.
6. **Failure injection.** Make the dependency fail *fast* instead of slow — 100% instant `503`. Predict which of the twelve requirements still matter, and which variant looks healthier on a latency dashboard.

## Common misconceptions

- **"It works, it's tested, and it has no races — so it's production ready."** Variant N is all three. Correctness under success says nothing about behaviour under partial failure; the two are separate properties and only the second was measured here.
- **"Hardening costs throughput."** It cost none: 749 successes either way. What it costs is a *visible* error rate, which is often mistaken for a regression when it is in fact the same failure becoming measurable.
- **"A timeout somewhere is enough."** The caller's 1 s timeout existed and did not help: 1,064 callers consumed it in full while the service kept working for them anyway. A timeout bounds *waiting*, not *work* (Module 05, Chapter 2).
- **"Retries make a service more reliable."** They make it more reliable against independent, transient failures and less reliable against correlated ones. Measured: 1.79× load delivered to a dependency that was shedding because it was already overloaded.
- **"Latency percentiles tell you the service is in trouble."** Not when failure is cheap. The p50 fell from 26 to 1.8 ms during the outage.
- **"Set tight timeouts everywhere."** A timeout near healthy latency turns a slowdown into a dial storm: 2,584 connections for 2,584 abandoned requests, each with a handshake.
- **"A production checklist is bureaucracy."** It is a compressed failure history. Every row in the table above corresponds to an outage shape that is well documented and cheap to prevent — and each row is measurable, which is what separates it from a slogan.

## Interview perspective

"Tell me about a service you built and how it handled failure" is the question this module answers, and the answer that lands is specific about numbers and bounds rather than about tools. Strong signals: naming a *deadline* and where it came from; distinguishing per-attempt timeout from overall deadline; mentioning retry budgets rather than just retries; knowing that in-flight work is arrival rate × latency and that this makes a dependency's slowdown your memory problem; and being able to say what the service does when a dependency is slow *but not down*, which is the case most candidates skip. A very strong answer volunteers a trade-off it accepted — "we kept the timeout loose because tight timeouts destroyed connection reuse" — because that demonstrates measurement rather than recitation. Weak answers list technologies (Istio, a service mesh, a breaker library) without a number attached, or claim retries and a circuit breaker as unqualified improvements. The usual follow-up is "what happens when every client retries at once", and the expected vocabulary is amplification, budget, jitter, and shedding.

## Solution to the prediction

**N:** 749 of 2,999 answered `200`, 1,186 answered `502`, and **1,064 received nothing at all** inside their 1 s. **p50 1.8 ms during the fault, against 26 ms before it**, because the failure path is a shed `503` from the dependency, three times in a row, in two milliseconds. Peak in-flight **1,034**, with 6,159 goroutines and 82 MiB. The dependency received **5,373 requests, 1.79× arrivals**. When the load stopped, **1,032 handlers were still running**, 1,024 of them queued at the dependency, and 1,064 dependency calls eventually completed for callers who had left.

**H:** the same **749** successes, 2,251 `504`s, **nothing unanswered**, p50 151 ms, **p99 320 ms**, peak in-flight **80**, 3,333 requests to the dependency (**1.11×**), and **zero** work left running.

**Connections:** **H opened more** — 2,584 against 1,036 — because each of its 2,584 abandoned attempts cost one connection: a cancelled request's connection cannot return to the idle pool. If that was your answer, you were ahead of the lab; if not, it is the chapter's best argument for measuring.

## Summary

- The same handler, with and without eight defaults, had **identical throughput** (749 successes) and completely different failure behaviour. Production quality is about the work you cannot do, not the work you can.
- A service is production quality when every wait and resource is bounded by a chosen number, every outcome is attributable, and behaviour under partial failure is decided rather than inherited. Twelve requirements follow; each is owned by a later chapter and each is measurable.
- Measured failure modes of the undefended variant: 1,064 callers answered by nobody; in-flight work at 1,034 because the dependency's queue chose it; 1,032 handlers still running for absent callers; 1.79× load amplification aimed at an already-shedding dependency; and a **p50 that improved during the outage** (26 → 1.8 ms).
- Two findings that cut the other way: the explicit concurrency limit never engaged because the deadline had already bounded concurrency (Little's Law), and per-attempt timeouts cost one connection per abandoned request (2,584 dials; isolated at 1 vs 50 in `reuseprobe`). Both are invisible to reasoning and obvious to a counter.
- Classify checklist items before adopting them: timeouts on outbound calls are a production pattern; budgets and breakers are trade-offs; 12-factor config is a historical artifact; coverage targets are a convention.

## Further reading

- [Timeouts, retries and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/) — Marc Brooker / Amazon Builders' Library (blog). The clearest short treatment of why jitter and budgets exist; Chapter 10 measures what it describes.
- [Site Reliability Engineering](https://sre.google/sre-book/addressing-cascading-failures/), ch. 21 "Handling Overload" and ch. 22 "Addressing Cascading Failures" — Google (book). The failure shapes in this chapter, at fleet scale, with the vocabulary (shedding, criticality, retry budgets) the industry adopted.
- [`net/http/transport.go`: `shouldRetryRequest`, `tryPutIdleConn`, and the cancellation paths](https://github.com/golang/go/blob/go1.26.6/src/net/http/transport.go) — the Go source (source). Where the one-connection-per-abandoned-request result comes from; read it after `reuseprobe` makes you want an explanation.
- [The Tail at Scale](https://research.google/pubs/the-tail-at-scale/) — Dean & Barroso, CACM 2013 (paper). Why a service's own latency distribution is dominated by its dependencies' tails, which is the premise of the whole module.
