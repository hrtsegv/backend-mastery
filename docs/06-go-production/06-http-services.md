---
title: "Every server timeout covers exactly one failure, and the default covers none"
sidebar_label: HTTP services
description: "The four net/http server timeouts measured against four misbehaving clients, why a server timeout never stops the handler — the handler ran to completion and its Write returned nil — plus body limits, the Go 1.22+ router's precedence, middleware that composes, and httptest."
---

# Every server timeout covers exactly one failure, and the default covers none

A service is reported as "hanging". It is not: it is serving everything normally, with 14,000 goroutines and as many open connections, climbing slowly, and it will die at the descriptor limit in about three hours. The cause is a mobile client on a bad network that opens connections, sends most of a request header, and vanishes. No timeout is set on the server, because `http.ListenAndServe(addr, mux)` does not set any and nothing complained.

Chapter 1 measured what happens when a service has no deadline of its own. This chapter is the server side of that: the four timeouts `net/http` offers, exactly what each one covers, what none of them cover, and the rest of the surface a production HTTP server needs — body limits, routing precedence, middleware that composes, and tests that exercise all of it.

:::tip[Predict first]
A `net/http` server faces four clients: one that never finishes its request header; one that sends headers then dribbles a 100-byte body; one that requests a 32 MB response and then stops reading for two seconds; and one that completes a request then holds the keep-alive connection open, idle.

For each of `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout` and `IdleTimeout` set to 500 ms, predict which of the four clients it stops. Then the one that matters most: with `WriteTimeout` at 300 ms and a handler that needs 1 s of real work, predict (a) what the client sees, (b) whether the handler finishes, (c) whether `r.Context()` is cancelled, and (d) what the handler's final `w.Write` returns.
:::

## What stalled connections actually cost a Go server

First, correcting the folklore. The classic slowloris attack starves thread- or process-per-connection servers of workers. Go does not work that way, and the measurement shows what happens instead — 200 clients that send a partial header and stop (`projects/labs/06-go-production/httplab`):

```
  ReadHeaderTimeout unset  goroutines 2 -> 202 (held) -> 205 (after 1s); fds 7 -> 407 -> 409
                           of the 400 new descriptors, 200 are the clients' own ends
                           a normal request meanwhile: 200 in 1ms
  ReadHeaderTimeout 500ms  goroutines 2 -> 202 (held) -> 5 (after 1s); fds 7 -> 407 -> 209
                           a normal request meanwhile: 200 in 1ms
```

**The server stays perfectly responsive** — a normal request returns in 1 ms either way — and instead accumulates one goroutine and one descriptor per stalled connection, indefinitely. (The lab counts 400 because its clients live in the same process. After the timeout, 200 descriptors are left: the clients' ends.) So the threat model for a Go server is not request starvation but **resource exhaustion**: `RLIMIT_NOFILE` is the wall ([Module 02, file descriptors](../02-operating-systems/03-file-descriptors.md)), and the symptom when you hit it is `accept: too many open files` on *every* connection at once, including health checks. That is a cliff, not a slope, which is why the slow accumulation is dangerous: nothing degrades until everything does.

`ReadHeaderTimeout` returns the goroutines in 500 ms. It is the single most important field on `http.Server` and the one most often left zero.

## The matrix

Four timeouts, four misbehaving clients, 500 ms each:

| client behaviour | no timeouts | `ReadHeaderTimeout` | `ReadTimeout` | `WriteTimeout` | `IdleTimeout` |
|---|---|---|---|---|---|
| never finishes the header | held | **EOF at 500 ms** | **EOF at 500 ms** | held | held |
| dribbles the body | held | held | **cut at 500 ms** | held | held |
| stops reading a 32 MB response | received all 32 MB | all 32 MB | all 32 MB | **EOF at 4 MB** | all 32 MB |
| idle keep-alive connection | held | held | **EOF at 500 ms** | held | **EOF at 500 ms** |

Reading it:

- **Each timeout covers one failure, and the default (`0`, meaning no limit) covers none.** There is no single field that bounds a connection's whole life — **[Guaranteed]** by the documented semantics of each field, and it is why "I set a timeout" is not an answer to "is the server bounded".
- **`ReadTimeout` is a superset of `ReadHeaderTimeout`** and also closes idle connections, because it bounds the whole read side including the wait for the next request. Setting `ReadTimeout` alone is the cheapest big improvement; setting `ReadHeaderTimeout` *as well* lets you be strict about headers and lenient about bodies, which is what you want for uploads.
- **`WriteTimeout` only bites when the server's writes actually block**, which took two corrections in the lab to observe at all. A 1 MB response never blocked, because loopback socket buffers autotune to **4 MB** here (`tcp_wmem` max 4 MiB), so the handler wrote the whole response into buffers and returned — and the `EOF after 4.0 MB of 32 MB` row is the buffer size made visible. This is [Module 03's](../03-networking/04-tcp-data-flow.md) rule restated: a successful `Write` means "the kernel took it", never "the client got it".
- **`IdleTimeout` is about connection inventory**, not about any single request: it decides how long an idle keep-alive connection occupies a descriptor. **[Guaranteed]** by the field's documentation: if `IdleTimeout` is zero, `ReadTimeout` is used — which is why the `ReadTimeout` column closes idle connections too.

The row that is a bug rather than a timeout:

```
ReadTimeout 500ms, dribbling body:
  "HTTP/1.1 200 OK | ok body=10 err=read tcp ...: i/o timeout"
```

The read deadline cut the body at 10 of 100 bytes, `io.Copy` returned an error, and **the handler ignored it and answered `200`.** The server's timeout behaved correctly; the handler turned a truncated request into a success. Any handler that reads a body must treat a read error as a failed request — the most common form of this is `json.NewDecoder(r.Body).Decode(&v)` whose error is checked (fine) versus `io.Copy`/`io.ReadAll` whose error is dropped (not fine).

So the baseline worth copying:

```go
srv := &http.Server{
    Addr:              cfg.Addr,
    Handler:           mux,
    ReadHeaderTimeout: 5 * time.Second,   // the anti-stall timeout; always set it
    ReadTimeout:       30 * time.Second,  // generous: uploads live here
    WriteTimeout:      30 * time.Second,  // must exceed your slowest legitimate response
    IdleTimeout:       90 * time.Second,  // match or exceed the client's; Module 03's churn
    MaxHeaderBytes:    1 << 20,
    BaseContext:       func(net.Listener) context.Context { return rootCtx },
    ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
}
```

Two traps in that block. **`WriteTimeout` and streaming are incompatible**: an SSE or long-poll endpoint writing for ten minutes is killed by a 30-second `WriteTimeout`, so streaming endpoints need their own server on a different port, or `ResponseController.SetWriteDeadline` to extend it per response ([Module 05, chapter 10](../05-go-concurrency/10-graceful-shutdown.md) handled the shutdown half of the same endpoints). And **`ErrorLog` defaults to the standard logger**, so your structured logs lose every connection-level error unless you route it, or call `slog.SetDefault`, which redirects the standard logger too, at level `Info`.

## A server timeout does not stop the handler

The most consequential measurement in the chapter. `WriteTimeout` 300 ms, handler needs 1 s:

```
  WriteTimeout 300ms, handler needs 1s
    client after 1.01s: error: Get "http://127.0.0.1:41375/": EOF
    handler: ran all 20 steps to completion; r.Context() cancelled: false; its Write returned: nil
```

Four facts, each worth stating separately:

1. **The handler ran to completion.** All 20 steps. The server timeout bounded the connection, not the work.
2. **`r.Context()` was not cancelled.** A handler watching its context for shutdown-the-work purposes would have seen nothing.
3. **The final `w.Write` returned `nil`** — into `bufio`, on a connection that was already finished. A handler cannot detect this failure by checking `Write`'s error.
4. **The client waited the full 1.01 s**, not 300 ms, and then got `EOF` with no status code at all. `WriteTimeout` did not produce an early, clean error; it produced a dead connection at the moment the response was flushed.

The rule this forces:

> **Server timeouts protect the server's resources. They do not bound the work a handler does, and they do not tell the handler anything. A handler that must be bounded bounds itself.**

Which is Chapter 1's hardened variant, in its proper place:

```go
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    ctx, cancel := context.WithTimeout(r.Context(), 400*time.Millisecond)
    defer cancel()

    body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
    if err != nil {                      // the truncation bug above, handled
        http.Error(w, "bad request", http.StatusBadRequest)
        return
    }
    // Every downstream call takes ctx, so the deadline is the handler's, not
    // the connection's, and cancellation reaches the work (Module 05, ch. 2).
    ...
}
```

`r.Context()` *is* cancelled when the **client** disconnects — that part works, and it is what makes abandoning work possible. With HTTP/1.1 there is a condition: the server notices the disconnect by reading from the connection, and it can only do that after the handler has read the request body to its end (**[Implementation detail]**, Go 1.26). A handler that ignores the body of a `POST` is not told that its client has left. What the cancellation never is, is a response to the server's own timeouts.

## Bodies: limit, and limit before you read

`MaxHeaderBytes` bounds headers (1 MB default). Nothing bounds the body by default, so `io.ReadAll(r.Body)` is an unbounded allocation controlled by the client — the simplest memory-exhaustion vector a Go service offers.

```go
r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
```

`MaxBytesReader` is the right tool rather than `io.LimitReader`, for a specific reason: it returns a `*http.MaxBytesError` that lets you answer `413`, and it tells the server to close the connection rather than leaving an unread body in the pipe. Two further points:

- **Limit per route, not globally**, and set the limit from what the route legitimately accepts — an upload endpoint and a JSON `PATCH` have no business sharing a bound.
- **A `Content-Length` header is a claim, not a limit.** Checking it is a cheap fast path; it does not remove the need for the reader, because a chunked request has none.
- **Decoding is the other half.** `json.Decoder` with a 1 MB bound can still produce millions of allocations from deeply nested input; `DisallowUnknownFields` and an explicit `Decode`-then-`Decode`-EOF check (to reject trailing garbage) belong on any public endpoint. Chapter 8 measures decoding costs properly.

## Routing: precedence is specificity, and ambiguity is a panic

Go 1.22's `ServeMux` added method matching and wildcards, which removed most reasons to reach for a third-party router. Its precedence rule is worth knowing exactly, so `httplab` asks the router instead of paraphrasing the docs. Registered: `/items/{id}`, `/items/special`, `/items/{id}/detail`, `POST /items/{id}/pay`, `/items/{path...}`:

```
    GET    /items/42          -> /items/{id}
    DELETE /items/42          -> /items/{id}
    GET    /items/special     -> /items/special
    GET    /items/42/detail   -> /items/{id}/detail
    POST   /items/42/pay      -> POST /items/{id}/pay
    GET    /items/42/pay      -> /items/{path...}
    GET    /items/a/b/c       -> /items/{path...}
```

**[Guaranteed]** The most specific pattern wins, independent of registration order — a literal segment beats a wildcard, a longer pattern beats a shorter one, and `{path...}` is the least specific. Registration order not mattering is the important part: it removes the class of bug where moving a route declaration changes behaviour.

And ambiguity is rejected at registration, not resolved arbitrarily:

```
      patter...:
      GET /items/{id} matches fewer methods than /items/special, but has a more general path pattern
```

A panic at startup, naming both patterns and the reason. That is a *production pattern* worth recognizing: the router refuses to be ambiguous rather than picking one, so an ambiguous route set fails the deploy instead of behaving differently under load. The trap is that `GET /items/{id}` plus `/items/special` is a very natural pair to write — the fix is to make both method-specific or both method-less.

A path that exists only under another method gets a proper answer as well:

```
    only GET /orders/{id} registered, DELETE /orders/7 -> 405, Allow: GET, HEAD
```

What `ServeMux` still does not give you: route groups, middleware attached to a group, or typed parameter extraction (`r.PathValue("id")` returns a string). Those are the real reasons to choose a third-party router, and they are *conveniences* rather than capabilities — classify accordingly.

## Middleware: one shape, composed once

Middleware is `func(http.Handler) http.Handler`, and keeping to exactly that shape is what lets any middleware compose with any other, including third-party ones.

```go
type Middleware func(http.Handler) http.Handler

// Chain applies middleware so that the first listed is the outermost, which is
// the order people assume when reading the list.
func Chain(h http.Handler, ms ...Middleware) http.Handler {
    for i := len(ms) - 1; i >= 0; i-- {
        h = ms[i](h)
    }
    return h
}

mux.Handle("/orders/{id}", Chain(ordersHandler,
    RequestID,     // outermost: everything below can log the id
    Logging,
    Recover,       // inside Logging, or a panic skips the log line
    Timeout(400*time.Millisecond),
    MaxBody(1<<20),
))
```

The order matters in ways that are not obvious, so it is worth stating the invariants rather than the list: **recovery goes inside logging and metrics**, **request-ID generation goes outside everything that logs**, **metrics go outside the timeout** (so timed-out requests are counted), and **the timeout goes outside the handler's own work** but inside anything that must still run afterwards.

The first one is often written the other way round, "recovery outermost, to catch everything". The lab shows what that does to the access log:

```
    recover(log(handler))                    client gets 500, access log: (no line)
    recover(log(handler)), log in a defer    client gets 500, access log: status=200
    log(recover(handler))                    client gets 500, access log: status=500
```

A panic unwinds straight through the logging middleware to whoever recovers. The code after `next.ServeHTTP` is skipped, and a `defer` runs too early to see the `500`. If the logging code itself could panic, `net/http`'s own recovery is still behind it.

Two details that bite in practice. A middleware that wraps `http.ResponseWriter` to capture the status code **must forward the optional interfaces** — `http.Flusher`, `http.Hijacker`, `io.ReaderFrom` — or it silently breaks streaming and WebSocket upgrade; since Go 1.20 the supported way to reach them through a wrapper is `http.ResponseController`, which finds the original through a method `Unwrap() http.ResponseWriter` that your wrapper has to have. And a middleware must not write a response *after* the handler may have written one: track whether `WriteHeader` was called, because the second call logs `superfluous response.WriteHeader call` and is ignored.

## Testing: `httptest` exercises the real server

`httptest` is good enough that there is no excuse for untested handlers, and the distinction between its two tools is worth keeping straight:

- **`httptest.NewRecorder`** calls your handler directly. Fast, and the right default for handler logic. What it does *not* exercise: the server's timeouts, HTTP parsing, keep-alive, `Flusher` behaviour, or anything about the connection — the recorder is not a real connection, so a test using it cannot catch the truncated-body or `Write`-returns-nil behaviour above.
- **`httptest.NewServer`** runs a real `net/http` server on a real port. Use it for anything involving timeouts, streaming, redirects, cookies, or a client you also want to test. It is the only way to test the matrix in this chapter.

```go
func TestHandler_RejectsOversizedBody(t *testing.T) {
    srv := httptest.NewServer(newHandler(testDeps(t)))
    defer srv.Close()

    resp, err := srv.Client().Post(srv.URL+"/orders", "application/json",
        bytes.NewReader(make([]byte, 2<<20)))
    if err != nil {
        t.Fatal(err)
    }
    defer resp.Body.Close()
    if resp.StatusCode != http.StatusRequestEntityTooLarge {
        t.Fatalf("status = %d, want 413", resp.StatusCode)
    }
}
```

`srv.Client()` rather than `http.DefaultClient`: it is configured for that server (including TLS for `NewTLSServer`) and keeps tests from sharing a global transport's connection pool. Chapter 12 builds the rest of the suite.

## What breaks this design?

- **Fixed timeouts cannot serve mixed workloads.** One `WriteTimeout` must exceed the slowest legitimate response, so a single slow report endpoint raises the bound for everything, including the endpoints you wanted strict. The resolutions are per-route deadlines inside handlers, `ResponseController` per response, or separate servers — all three are real complexity.
- **Streaming endpoints break every rule in this chapter.** No `WriteTimeout`, no response buffering, different shutdown handling, and no middleware that buffers. Keeping them on a separate server with its own settings is usually cheaper than making one server satisfy both.
- **Descriptor exhaustion is a cliff.** Timeouts reduce accumulation; they do not bound concurrent connections. Nothing in `net/http` limits them — you need a `netutil.LimitListener`, a listen backlog you have reasoned about (Module 02), or an upstream proxy. Without one, a connection flood is still a cliff, just a later one.
- **`r.Context()` cancellation is unreliable as a liveness signal.** It fires on client disconnect, which includes clients that disconnected because *we* were slow — so cancellation cannot distinguish "caller left" from "caller gave up on us", and counting cancellations as client errors hides your own latency problem (Chapter 11).
- **Middleware order is a global invariant with no enforcement.** Nothing stops a new route from composing recovery outside logging. The only durable defence is one `Chain` used everywhere and a test that asserts a panicking handler still produces a log line and a `500`.
- **HTTP/2 changes several of these answers.** `WriteTimeout` and `IdleTimeout` apply differently to multiplexed streams, and `MaxConcurrentStreams` becomes the concurrency bound ([Module 03, HTTP/2](../03-networking/09-http2.md)). A server that is correct under HTTP/1.1 is not automatically correct under h2.

## Experiment

The claims under test: *stalled connections cost goroutines and descriptors, not availability; each timeout covers exactly one failure; the default covers none; a server timeout does not stop the handler, cancel its context, or make its `Write` fail; and router precedence is specificity with ambiguity rejected at registration.*

```bash
cd projects
go run ./labs/06-go-production/httplab
```

Predict, then measure:

1. Set both `ReadHeaderTimeout` and `ReadTimeout`, with `ReadHeaderTimeout` the larger. Predict which wins for the slow-header client, then explain the result from the documented semantics.
2. Shrink the `/big` response to 1 MB and re-run the `WriteTimeout` row. Predict the outcome before you do — this is the measurement that was wrong in the first version of this lab, and the reason is in `/proc/sys/net/ipv4/tcp_wmem`.
3. In section 3, add `context.WithTimeout(r.Context(), 200*time.Millisecond)` inside the handler and have it return early. Predict what the client sees now, and how many of the 20 steps run.
4. Add a `/stream` endpoint that writes one line a second for ten seconds, with `WriteTimeout` at 2 s. Confirm it is killed, then fix it with `http.NewResponseController(w).SetWriteDeadline(time.Time{})` and confirm it survives.
5. Register `GET /items/{id}` and `GET /items/special` (both method-specific). Predict whether that panics, then check — and state the rule you just derived about mixing method-specific and method-less patterns.
6. Raise the stalled-connection count until you hit `RLIMIT_NOFILE` (`ulimit -n` first, and lower it deliberately). Observe what the *health check* does at that moment; that is the cliff.

## Exercises

1. **Code review.** Name every production defect: `http.ListenAndServe(":8080", mux)`; a handler doing `b, _ := io.ReadAll(r.Body)`; middleware that wraps `ResponseWriter` to record the status and forwards nothing else; a `/export` endpoint streaming 500 MB on the same server as the API; `log.Fatal` inside a handler.
2. **Design.** Specify the server settings for a service with three endpoint classes: JSON API (p99 80 ms), file upload (up to 200 MB), and SSE event stream (hours). Give the number of `http.Server` instances, every timeout on each, and the reasoning for each number.
3. **Debugging.** A service's descriptor count climbs 400/hour and never falls. Requests are normal. Give the three measurements that identify the cause and the one server field that fixes it. Then: why did the latency dashboard show nothing?
4. **Estimation.** A client on a flaky mobile network opens 3 connections/s that stall. Each costs one goroutine (≈8 KB of stack and buffers) and one descriptor. With `RLIMIT_NOFILE` at 65,536, how long until the service dies, and how much memory is in stalled connections at that point? Then recompute with `ReadHeaderTimeout` at 5 s.
5. **Implementation.** Write the middleware chain from this chapter — `RequestID`, `Recover`, `Logging`, `Timeout`, `MaxBody` — with a test that asserts a panicking handler yields `500` *and* a log line containing the request ID, and that the wrapped `ResponseWriter` still satisfies `http.Flusher`.
6. **Failure injection.** Point the dribbling-body client at an endpoint of your own that uses `io.ReadAll` without checking the error. Record the status code it returns. That status code is the exercise.

## Common misconceptions

- **"`http.ListenAndServe` is fine for production."** It sets no timeouts at all, so a stalled client holds a goroutine and a descriptor forever — measured, 200 of them, with the server reporting itself healthy.
- **"Go is immune to slowloris."** It is immune to *worker starvation* — normal requests were served in 1 ms throughout — and vulnerable to descriptor exhaustion, which fails as a cliff rather than a slope.
- **"One timeout bounds the connection."** Each of the four covers exactly one failure; the matrix has no column that stops all four clients.
- **"`WriteTimeout` bounds how long a handler may take."** Measured: the handler ran all 20 steps, `r.Context()` was never cancelled, and its `Write` returned `nil`. The client got `EOF` after the *handler's* 1 s, not after the 300 ms timeout.
- **"If `Write` returns nil, the client got the response."** It means `bufio` accepted the bytes. Even a successful socket write only means the kernel took them (Module 03).
- **"A read timeout protects against a malicious body."** It cuts the read; whether that becomes a `400` or a cheerful `200` with 10 of 100 bytes is the handler's decision, and the measured default was `200`.
- **"Route order determines matching, so put specific routes first."** Specificity determines matching, independent of order — and an ambiguous pair panics at registration rather than resolving by order.

## Interview perspective

"How do you configure a production HTTP server in Go?" is a question with a checkable answer, and the number of candidates who can name all four timeouts and what each covers is small. Being able to say that `ReadHeaderTimeout` is the anti-stall one, that `ReadTimeout` subsumes it and also governs idle connections, and that `WriteTimeout` is incompatible with streaming, is a strong, specific signal. The deeper point to volunteer is the separation: server timeouts protect the process's resources, while a request deadline inside the handler bounds the work — and that the handler keeps running when a server timeout fires. Expect "what happens when a client disconnects mid-request" (the request context is cancelled; whether that stops anything depends on whether your calls take the context) and "how would you stop a slowloris attack" (where the strong answer corrects the premise: in Go the symptom is descriptor exhaustion). Mentioning that Go 1.22's `ServeMux` panics on ambiguous patterns, rather than resolving by registration order, shows currency.

## Solution to the prediction

`ReadHeaderTimeout` stops **only** the never-finishes-the-header client. `ReadTimeout` stops that one **and** the dribbling body **and** the idle keep-alive connection. `WriteTimeout` stops **only** the client that stops reading, at `EOF after 4.0 MB of 32 MB` — the socket buffer made visible. `IdleTimeout` stops **only** the idle keep-alive connection. With no timeouts, all four are held indefinitely, and the stalled reader eventually received all 32 MB.

The `WriteTimeout` 300 ms / 1 s handler case: (a) the client got **`EOF` after 1.01 s** with no status code — it waited for the handler, not for the timeout; (b) the handler **ran all 20 steps to completion**; (c) `r.Context()` was **not cancelled**; (d) its final `Write` returned **`nil`**. A server timeout bounds the connection, not the work, and tells the handler nothing.

## Summary

- `net/http`'s defaults set no timeouts. 200 stalled clients cost 200 goroutines and 200 descriptors while the server served normal requests in 1 ms: the failure mode is descriptor exhaustion, which is a cliff.
- Each timeout covers exactly one failure: `ReadHeaderTimeout` the stalled header, `ReadTimeout` that plus a slow body plus idle connections, `WriteTimeout` only a client that stops reading, `IdleTimeout` only connection inventory. Set all four, plus `MaxHeaderBytes`, `BaseContext` and `ErrorLog`.
- A server timeout does not stop the handler, does not cancel `r.Context()`, and does not make `Write` return an error — measured. Handlers that must be bounded take a deadline of their own and pass the context to every call.
- `WriteTimeout` only bites when writes block; a response smaller than the socket buffers (4 MB here) never blocks. A successful `Write` means the kernel took the bytes.
- Bound bodies with `http.MaxBytesReader` per route, and treat a body read error as a failed request — the measured default was `200` with 10 of 100 bytes.
- Go 1.22+ routing resolves by specificity, not registration order, and rejects ambiguous pattern sets with a panic at registration.
- Middleware is `func(http.Handler) http.Handler`; request ID outermost, recovery inside logging, metrics outside the timeout; wrappers must have an `Unwrap` method, so that `ResponseController` reaches `Flusher` and `Hijacker`.
- Test handler logic with `httptest.NewRecorder` and anything connection-related with `httptest.NewServer` — the recorder cannot observe any behaviour in this chapter's matrix.

## Further reading

- [`net/http.Server` field documentation](https://pkg.go.dev/net/http#Server) — Go team (docs). Short, and the precise semantics of each timeout, including that `IdleTimeout` falls back to `ReadTimeout`.
- [`net/http/server.go`: `(*conn).readRequest` and `(*conn).serve`](https://github.com/golang/go/blob/go1.26.6/src/net/http/server.go) — the Go source (source). Where the deferred `SetWriteDeadline` lives, which is why `WriteTimeout` is measured from the moment the header was read rather than from the handler's first write.
- [The complete guide to Go `net/http` timeouts](https://blog.cloudflare.com/the-complete-guide-to-golang-net-http-timeouts/) — Filippo Valsorda, Cloudflare blog (blog). The article that made these fields widely known; still the best diagram of which timeout covers which phase.
- [`http.ResponseController`](https://pkg.go.dev/net/http#ResponseController) — Go team (docs). The supported way to adjust deadlines per response and to reach `Flusher`/`Hijacker` through a middleware wrapper.
