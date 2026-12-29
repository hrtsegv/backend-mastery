---
title: "Graceful shutdown is an ordering problem"
description: What http.Server.Shutdown does and does not do (from its source), the dependency order for stopping components, how to end long-lived connections without killing in-flight requests, and how to bound the whole thing — four shutdown sequences measured under load.
---

# Graceful shutdown is an ordering problem

A team did everything Module 02 asked. The binary runs as PID 1 in exec form, it catches `SIGTERM` with `signal.NotifyContext`, it calls `http.Server.Shutdown` with a 25-second deadline, and the pod's grace period is 30 seconds. Every deploy still produces a burst of `500`s, and every pod takes exactly 25 seconds to stop. The 500s come from the shutdown code closing the database pool on its first line. The 25 seconds come from a single `/events` endpoint that streams server-sent events — `Shutdown` waits for it, and it never ends on its own.

Module 02, Chapter 9 got the signal to your process and explained the grace period. Module 03 covered draining a pod out of the load balancer before it stops. This chapter is what happens *inside* the process between the signal and `exit(0)`: what `Shutdown` actually does, the order in which to stop everything else, and how to keep the whole sequence inside its budget. It measures four sequences against the same service under load.

:::tip[Predict first]
A service has an HTTP server with a 200 ms `/work` handler (writes to a store, then enqueues a follow-up job), a long-lived `/stream` handler, a background worker that persists queued jobs to the store and is falling behind, and the store. The signal arrives while 16 `/work` requests are in flight and two streams are open. The shutdown budget is 3 s. For each sequence, predict the time taken, how many in-flight requests fail, and how many queued jobs are lost:

**A** close the store, then `Shutdown` the server, then stop the worker. **B** `Shutdown`, then the worker, then the store. **C** as B, but cancel every request's context when shutdown begins. **D** as B, but tell only the long-lived handlers to finish.
:::

## What `Shutdown` does, from its source

`net/http`'s `Server.Shutdown` in Go 1.26 is about thirty lines, and every one matters:

1. **Mark the server as shutting down**, which turns keep-alive off (`doKeepAlives` returns false while `shuttingDown()`), so each existing connection is closed after its current response instead of waiting for another request.
2. **Close every listener.** From here on, new connections are refused by the kernel — which is why the load balancer must have stopped sending traffic *first* (Module 03).
3. **Start every function registered with `RegisterOnShutdown`**, each in its own goroutine.
4. **Poll until every connection is idle**, closing idle ones as it goes: the first check at once, the next after about 1 ms, then the interval doubles (with 10% jitter) up to a maximum of **500 ms** (`shutdownPollIntervalMax`). **[Implementation detail]**.
5. **Return `nil` when no connections remain, or the context's error when it expires.**

And, just as important, what it does *not* do — the documentation says the first explicitly, the source shows the rest:

- It does **not close or wait for hijacked connections** (WebSockets, anything that called `Hijack`) — "The caller of Shutdown should separately notify such long-lived connections of shutdown and wait for them to close."
- It does **not cancel the contexts of in-flight requests.** A handler blocked on `r.Context().Done()` keeps waiting. A long-lived response — server-sent events, a long poll, a gRPC-over-HTTP stream — keeps its connection active, so `Shutdown` waits for it until its own deadline.
- It does **not wait for goroutines that handlers started.** Anything a handler handed off to a background goroutine is invisible to it.
- It does **not force anything when its context expires.** It returns the error and leaves the active connections open; you must call `Close` to drop them.

Two consequences follow immediately. Because of the polling, `Shutdown` can return up to ~500 ms *after* the last request actually finished — budget for it. And because it waits for active connections without cancelling them, **a server with any long-lived endpoint will always take its full shutdown deadline** unless you end those endpoints yourself. That is the opening story's 25 seconds.

## Four sequences, measured

`projects/labs/05-go-concurrency/shutdownlab`: the service from the prediction, 16 clients looping on `/work`, two clients holding `/stream` open, the signal at t = 1 s, a 3 s budget. The worker persists 40 jobs a second against ~80 arriving, so a backlog exists when the signal arrives. Lab container:

```
A: store first, then server, then worker
  shutdown took 3.002s (store 0s, server 3.001s, worker 0s)
  Shutdown returned context deadline exceeded
  in flight at signal: 16, completed OK: 0
  follow-up jobs: 64 enqueued, 30 saved, 34 lost

B: server, worker, store (Shutdown only)
  shutdown took 3.001s (server 3.001s, worker 0s, store 0s)
  Shutdown returned context deadline exceeded
  in flight at signal: 16, completed OK: 16
  follow-up jobs: 80 enqueued, 80 saved, 0 lost

C: as B, cancelling every request context
  shutdown took 843ms (server 1ms, worker 842ms, store 0s)
  Shutdown returned nil
  in flight at signal: 16, completed OK: 0
  follow-up jobs: 64 enqueued, 64 saved, 0 lost

D: as B, notifying only long-lived handlers
  shutdown took 1.266s (server 19ms, worker 1.247s, store 0s)
  Shutdown returned nil
  in flight at signal: 16, completed OK: 16
  follow-up jobs: 80 enqueued, 80 saved, 0 lost
```

(Each run also counted the requests that arrived after the listener closed and were refused — thousands in A and B, fewer in C and D — which mostly measures how long the listener was closed while clients kept trying. Stopping that traffic is the load balancer's job, and Module 03's drain sequence exists for it.)

Each sequence fails differently, and each failure is a principle:

**A loses work, because it stops a dependency before its dependents.** The store closed while 16 requests were mid-flight (all 16 got `500`) and while the worker still had a backlog to persist (**34 of 64 jobs lost**, silently — the worker kept consuming and failing). It also took the full 3 s, for the reason B shows.

**B is correct and always slow.** Nothing lost — every in-flight request completed, every job was saved — but `Shutdown` waited the full budget for two streams that were never going to end, then `Close` dropped them. The worker phase took 0 s only because its backlog drained *during* those three wasted seconds. On a real service with a 25 s deadline, B takes 25 s on every deploy.

**C is fast and destroys in-flight work.** Cancelling the base context (every request's context derives from `Server.BaseContext`) ended the streams in 1 ms — and also cancelled the 16 in-flight `/work` requests, which, correctly honouring their context (Chapter 2), aborted with `503`. Cancellation is the right signal for *abandon*; shutdown wants *finish*.

**D is right.** The server phase took 19 ms: in-flight requests finished normally, and the streams ended within a millisecond because they, and only they, were told to. The worker then drained its backlog (1.25 s — the real remaining work, now visible as its own phase) before the store closed. Nothing lost, and the time spent is time doing work rather than waiting on a deadline.

## The order: reverse dependency order

The rule A violates generalizes to every component:

> **Stop each component only after everything that uses it has stopped.**

Components are started in dependency order (store, then the clients that use it, then the workers, then the server that feeds them). They must be stopped in the **reverse** of that order, with each step *waiting* for its component to finish:

```mermaid
flowchart LR
  A[1. Fail readiness<br/>LB drains<br/>Module 03] --> B[2. Stop accepting<br/>Shutdown closes listeners]
  B --> C[3. Finish in-flight<br/>requests]
  C --> D[4. Stop producers of<br/>background work]
  D --> E[5. Drain workers<br/>and queues]
  E --> F[6. Close outbound clients<br/>and flush buffers]
  F --> G[7. Close storage]
```

Two details that bite:

- **Closing a channel that producers still send on panics.** The worker's job channel is closed in step 5, and that is only safe because step 3 guaranteed no handler is still running. Close the worker first and a handler's `jobs <- job` panics — which `net/http` recovers per request (its documentation says it "recovers the panic, logs a stack trace … and either closes the network connection or sends an HTTP/2 RST_STREAM"), so what you would see is not a crash but a scattering of dropped connections and stack traces in the log.
- **"Finished" must mean the goroutines have exited, not that `Close` was called.** Every component's `Close` must wait for its goroutines (Chapter 1's `Close` shape), or step N+1 runs while step N's goroutines are still using what step N+1 closes.

## Ending long-lived connections without killing requests

D's mechanism is two lines. `RegisterOnShutdown` runs a function when `Shutdown` begins; use it to close a channel that **only** long-lived handlers watch:

```go
shuttingDown := make(chan struct{})
srv.RegisterOnShutdown(func() { close(shuttingDown) })

func (h *Events) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    for {
        select {
        case ev := <-h.feed:
            writeEvent(w, ev)
        case <-shuttingDown:
            writeEvent(w, "retry: 1000")   // tell the client to reconnect -- elsewhere
            return
        case <-r.Context().Done():
            return
        }
    }
}
```

The same shape covers hijacked WebSockets (send a close frame, then wait for the peer's), long polls (return an empty response now), and gRPC servers (`GracefulStop`, which does the equivalent for streams). The one thing not to do is C: **do not cancel `BaseContext` to trigger shutdown.** Keep request cancellation meaning "the client went away", and give shutdown its own signal.

## Bounding it

Everything above has to fit in the orchestrator's grace period — Kubernetes' `terminationGracePeriodSeconds` (30 s by default), Docker's `stop -t` (10 s) — after which the process is `SIGKILL`ed with no further warning (Module 02, Chapter 9). So the budget is a design input, and it has to be split:

- **Subtract the load balancer drain delay first** (the pre-stop wait from Module 03; [Module 21](../21-production-engineering/06-graceful-shutdown.md) measures how long it has to be on a real Kubernetes), then a margin — a second or two — for the process to actually exit.
- **Give each phase its own deadline** derived from what remains, not one big context for everything. The lab shows why: the worker drain was the longest phase in D, and an undivided budget spent entirely in `Shutdown` (as in B) leaves nothing for the drain.
- **When a phase exceeds its deadline, degrade deliberately**: call `srv.Close()` to drop remaining connections; stop draining and *record* what was abandoned (a count, the IDs if they are recoverable) rather than losing it silently; dump goroutines to the log so the next person can see what was stuck; exit **non-zero**, so the orchestrator and your dashboards record an unclean shutdown.
- **A second signal means stop now.** `signal.NotifyContext` claims the signal until you call its `stop` function; the documentation notes that `stop` "may restore the default behavior for a given signal". Call `stop()` as soon as shutdown begins, and an impatient operator's second Ctrl-C (or the orchestrator's next signal) exits immediately. (On Go 1.26, `context.Cause` on the returned context reports which signal arrived.)

Put together, a `main` that follows this chapter looks like:

```go
func main() {
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
    defer stop()

    st := openStore()
    w := newWorker(st)
    srv := newServer(w)     // calls RegisterOnShutdown for long-lived handlers
    go func() {
        if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
            log.Printf("serve: %v", err)
            stop()                            // a server failure also starts shutdown
        }
    }()

    <-ctx.Done()
    stop()                                    // a second signal now kills the process
    log.Printf("shutting down: %v", context.Cause(ctx))

    clean := true
    phase := func(name string, d time.Duration, f func(context.Context) error) {
        pctx, cancel := context.WithTimeout(context.Background(), d)
        defer cancel()
        if err := f(pctx); err != nil {
            log.Printf("shutdown %s: %v", name, err)
            clean = false
        }
    }
    phase("http", 15*time.Second, func(c context.Context) error {
        err := srv.Shutdown(c)
        if err != nil {
            srv.Close()                        // drop what did not finish
        }
        return err
    })
    phase("worker", 8*time.Second, w.Shutdown) // drains; reports abandoned jobs
    phase("store", 2*time.Second, st.Close)

    if !clean {
        os.Exit(1)
    }
}
```

Chapter 11 tightens the component-lifecycle part of this with `errgroup`; the ordering and the budgets stay the same.

## What breaks this design

- **Background goroutines started by handlers** are invisible to `Shutdown`. Either they are owned by a component that is stopped in order (the worker here), or they are lost at exit.
- **Work that is in memory is lost when the budget runs out, whatever you do.** A graceful shutdown bounds loss; only durability (a queue that survives the process, [Module 14](../14-messaging/14-project-job-queue.md)) removes it. An in-memory job queue with a backlog is a data-loss risk on every deploy.
- **Clients must retry.** Requests refused after the listener closes, and connections closed mid-keep-alive (Module 03's POST race), are normal during shutdown. Idempotent requests retry safely; non-idempotent ones need idempotency keys ([Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md)).
- **The orchestrator's clock and yours are not the same clock.** The grace period starts when the orchestrator sends the signal, which may be after the pod stopped receiving traffic and before your process noticed. Leave margin.
- **Shutdown code runs once per deploy and is rarely tested.** It is the most under-tested code in most services. Test it: send the signal under load in an integration test and assert on lost requests and jobs, as this lab does.

## Experiment

The claims under test: *order determines what is lost; `Shutdown` alone waits for long-lived connections until its deadline; cancelling every request context ends them by destroying in-flight work; notifying only long-lived handlers does neither.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go run ./05-go-concurrency/shutdownlab
```

Predict, then measure:

1. Make the worker faster than the arrival rate (2 ms per job instead of 25). Predict which sequences now lose jobs. What does this tell you about testing shutdown only at low load?
2. Add sequence E: B's order, but the worker is stopped *before* the server. Predict what happens to in-flight `/work` requests, then run it and find the evidence in the server's error log.
3. Remove the streams (no `/stream` clients). Predict B's duration, then explain the difference from D's server phase using the polling interval in `Shutdown`'s source.
4. In D, reduce the budget to 500 ms and add the deliberate degradation from this chapter: count and report abandoned jobs, exit non-zero. How many jobs are abandoned, and is that number visible anywhere in B's original version?
5. Replace `/stream` with a WebSocket-style hijacked connection. Confirm `Shutdown` no longer waits for it at all, and write the `RegisterOnShutdown` function that closes it properly.

## Exercises

1. **Diagnose.** The opening story: 500s on every deploy and exactly 25 s per pod. Give both mechanisms, the two-line fix for each, and the pod's new expected termination time given a 5 s load-balancer drain and a worker that holds at most 2 s of backlog.
2. **Design.** A service has an HTTP API, a Kafka consumer, an outbound HTTP client, a Redis client, and a PostgreSQL pool. The consumer's messages each trigger an API call and a database write. Write the shutdown order, justify every position, and split a 30 s grace period into phase budgets.
3. **Review.** What is wrong with this shutdown, and what is the observable symptom?

   ```go
   <-ctx.Done()
   ctx2, cancel := context.WithTimeout(ctx, 20*time.Second)
   defer cancel()
   srv.Shutdown(ctx2)
   db.Close()
   ```

   (Hint: which context does `WithTimeout` derive from, and what state is it in?)
4. **Reasoning.** Explain why cancelling `BaseContext` on shutdown makes shutdown fast and why it is still wrong, using Chapter 2's distinction between stopping waiting and stopping work.
5. **Estimation.** A consumer holds an in-memory buffer of up to 5,000 events and persists 800 per second. The grace period is 30 s, the load-balancer drain takes 10 s, and HTTP draining takes up to 3 s. Is the buffer guaranteed to be persisted? What is the worst case, and what architectural change removes the risk?

## Common misconceptions

- **"`Shutdown` stops the server gracefully."** It stops *accepting* and waits for connections to go idle. It does not cancel in-flight requests, end long-lived responses, close hijacked connections, or wait for goroutines handlers started — measured: two open streams held it to its full 3 s deadline.
- **"Close everything on the signal."** Order matters: closing the store first failed 16 in-flight requests and lost 34 of 64 queued jobs, measured.
- **"Cancel the base context to speed up shutdown."** It ends long-lived connections and aborts every in-flight request with them — 16 of 16, measured.
- **"`Shutdown` returns as soon as the last request finishes."** Up to ~500 ms later, because of its polling interval.
- **"When `Shutdown` times out, the connections are closed."** They stay open until you call `Close`.
- **"Graceful shutdown prevents data loss."** It bounds loss within the budget. In-memory work beyond the budget is lost; only durability prevents that.

## Interview perspective

"How do you deploy without dropping requests?" has three layers, and strong answers cover all of them in order: the load balancer drains first (Module 03), the signal reaches the process (Module 02), and then in-process shutdown stops components in reverse dependency order within a split budget (this chapter). Knowing that `Shutdown` does not cancel request contexts or wait for hijacked connections — and what to do about long-lived streams — is a very specific, very checkable signal of real operational experience. "What happens to your in-memory queue when the budget runs out?" is the follow-up that separates people who have thought about durability.

## Solution to the prediction

**A** takes the full **3 s**, fails **all 16** in-flight requests with `500` (the store is gone), and loses **34 of 64** queued jobs (the worker persists into a closed store). **B** loses **nothing** — 16 of 16 in-flight requests complete, 80 of 80 jobs saved — but takes the full **3 s**, because `Shutdown` waits for the two streams, which never end on their own, until its deadline. **C** takes **843 ms** and loses no jobs, but **aborts all 16** in-flight requests: cancelling every request context ends the streams and the work alike. **D** takes **1.27 s** — 19 ms for the server, 1.25 s draining the worker's real backlog — and loses **nothing**, because only the long-lived handlers were told to finish.

## Summary

- `Shutdown` closes listeners, starts `RegisterOnShutdown` hooks, and polls (at once, then after 1 ms doubling to 500 ms) until connections are idle. It does not cancel request contexts, end long-lived responses, close hijacked connections, wait for handler-started goroutines, or force anything at its deadline — call `Close` for that.
- Stop components in reverse dependency order, each waiting for its goroutines: drain the load balancer, stop accepting, finish in-flight requests, stop producers, drain workers, close outbound clients, close storage. Measured: stopping the store first failed 16 requests and lost 34 jobs.
- End long-lived connections with a signal only they watch (`RegisterOnShutdown` closing a channel); never cancel `BaseContext` for shutdown — measured, it aborted every in-flight request.
- Fit everything inside the grace period with per-phase budgets; when one is exceeded, `Close`, record what was abandoned, dump goroutines, and exit non-zero. Call `signal.NotifyContext`'s `stop` early so a second signal exits immediately.
- Graceful shutdown bounds loss; durable queues remove it. Test shutdown under load — it is the least-tested code in most services.

## Further reading

- [`net/http/server.go`: `Shutdown`, `RegisterOnShutdown`, `closeIdleConns`](https://github.com/golang/go/blob/go1.26.6/src/net/http/server.go) — the Go source (source). Thirty lines; the polling and everything it omits are visible directly.
- [Kubernetes: Pod Lifecycle — Termination of Pods](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#pod-termination) (documentation). The exact sequence of preStop hook, `SIGTERM`, grace period, and `SIGKILL` that your budget must fit.
- [gRPC Go: `Server.GracefulStop`](https://pkg.go.dev/google.golang.org/grpc#Server.GracefulStop) (docs). The equivalent for a protocol built on long-lived streams, and why it needs its own mechanism.
