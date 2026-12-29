---
title: "Project P1.2 · HTTP/1.1 server"
sidebar_label: "Project: HTTP/1.1 server"
description: Build an HTTP/1.1 server on top of P1.1 — request parsing, keep-alive, chunked encoding, header limits — then compare it against net/http and write down what the standard library does that yours does not, and why.
---

# Project P1.2 · HTTP/1.1 server

**Module:** 03 · Networking · **Level:** 1 · **Builds on:** [P1.1](./15-project-tcp-server.md) · **Code:** `projects/httpserver/`

## Why are we building this?

Chapter 8 listed HTTP/1.1's framing rules and `net/http`'s timeouts, and you can recite them. Implementing them is different: you discover that the spec's ambiguities are real (what if both `Content-Length` and `Transfer-Encoding` are present?), that the "simple" text protocol has a dozen ways to be malformed, and that every timeout in Chapter 8's table exists because some client does the thing it prevents.

The deeper purpose is the comparison at the end. After you have a working server, you run it against `net/http` on the same load and then read `net/http`'s source to find what it does that you did not. That list — and the *reason* for each item — is the real deliverable, and it is the best possible preparation for reading any production server's source afterwards.

## What concepts does it teach?

- **HTTP/1.1 framing** (Chapter 8): the request line, headers, and the three ways a body can end — and why getting framing wrong corrupts the *stream*, not just one message.
- **Keep-alive** (Chapters 8, 11): connection reuse from the *server's* side, including when the server must close (HTTP/1.0 client, `Connection: close`, a framing error, idle timeout).
- **Chunked encoding**: producing a body whose length you do not know in advance, which is what streaming requires.
- **Limits as defense** (Chapter 8): maximum header size, maximum header count, maximum body size, and why each exists.
- **The timeout set** (Chapter 8) now implemented rather than configured: `ReadHeaderTimeout`, read, write, idle.
- **Request smuggling** (Chapter 8, [Module 19](../19-security/10-two-parsers.md)) from the implementer's side: why strictness about conflicting framing is a security property.
- **Reading a production codebase** (Module 01's method) with a specific question: what does `net/http` handle that I do not?

## What are we deliberately NOT implementing?

- **HTTP/2 and HTTP/3.** Chapters 9 and 10 explain them; implementing HPACK and stream state machines is a different project (and the capstone's protocol work covers the framing muscle).
- **TLS.** A `tls.Listener` wrap; the mechanics are Chapter 7's.
- **A router, middleware, or handler ecosystem.** One handler function. Routing is Module 06's API-design material.
- **Content negotiation, compression, caching headers, cookies, ranges.** Real HTTP has a large surface; we implement the *framing and connection* layer, which is what this module is about.
- **Trailers, `100-continue`, upgrades/WebSocket.** Named in the comparison, not implemented.

## What assumptions are we making?

- **Clients are HTTP/1.1** (we handle 1.0 by closing after the response, but do not implement 1.0's quirks).
- **Bodies fit in memory** up to our configured limit; we do not stream request bodies to disk.
- **One request at a time per connection** (no pipelining support beyond "read the next request after fully writing the previous response" — which is, per Chapter 8, what everyone does).
- **The handler is trusted** and does not write invalid headers; a production server must also protect against its own handlers (header injection via unvalidated values — [Module 19](../19-security/08-data-that-becomes-code.md)).

## What would break at larger scale?

- **Per-connection goroutine with per-request allocations** — header maps allocate; at high request rates the allocation rate dominates (Module 04's GC material). `net/http` works hard to avoid this; your first version will not.
- **No buffered reader reuse** — Module 02's Chapter 4 measured the syscall cost of unbuffered reads; a `bufio.Reader` per connection, pooled with `sync.Pool`, is what production servers do.
- **Header parsing cost** — naive `strings.Split` per header line allocates; canonicalization (`Content-Type` vs `content-type`) done wrong is both a bug and a cost.
- **No limit on concurrent requests** beyond P1.1's connection cap — admission control is [Module 10](../10-scalability/10-admission-control.md).

## How could we evolve it?

- Add TLS and ALPN (Chapter 7) — and discover that advertising `h2` commits you to implementing it.
- Add `Expect: 100-continue` handling and observe how it changes the request flow.
- Add a `Server.Shutdown` that matches `net/http`'s semantics, including what to do with idle keep-alive connections versus in-flight requests.
- Use it as the base for Module 22's [P4.2 API gateway](../22-advanced-projects/07-project-api-gateway.md), where the connection and framing layer is the part that must be fast and correct.

---

## Specification

### Interface

```go
// Package httpserver implements a minimal HTTP/1.1 server on a raw listener.
package httpserver

type Config struct {
    Addr              string
    MaxHeaderBytes    int           // total header block size (net/http default: 1 MB)
    MaxHeaderCount    int           // number of header lines
    MaxBodyBytes      int64         // request body limit
    ReadHeaderTimeout time.Duration // Chapter 8's slowloris defense
    ReadTimeout       time.Duration // whole request, headers + body
    WriteTimeout      time.Duration
    IdleTimeout       time.Duration // between keep-alive requests
}

type Request struct {
    Method, Path, Proto string
    Headers             map[string][]string  // canonicalized keys
    Body                io.Reader            // limited; chunked-decoded if applicable
}

type ResponseWriter interface {
    Header() map[string][]string
    WriteHeader(status int)
    Write([]byte) (int, error)   // chunked if no Content-Length was set
}

type Handler func(w ResponseWriter, r *Request)

func New(cfg Config, h Handler) *Server
func (s *Server) ListenAndServe() error
func (s *Server) Shutdown(ctx context.Context) error
```

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| A request with `Content-Length` is read exactly, and the connection stays usable | any body size ≤ limit | `TestContentLengthKeepAlive` |
| A chunked request body is decoded correctly | multiple chunks, including a 0-length final chunk | `TestChunkedRequest` |
| A response with no `Content-Length` set by the handler is chunked | handler writes without setting length | `TestChunkedResponse` |
| Headers exceeding `MaxHeaderBytes` or `MaxHeaderCount` are rejected with 431 and the connection closed | adversarial client | `TestHeaderLimits` |
| A request with both `Content-Length` and `Transfer-Encoding` is rejected | smuggling attempt | `TestConflictingFraming` |
| A slowloris client is disconnected at `ReadHeaderTimeout` | headers sent one byte at a time | `TestSlowloris` |
| Keep-alive reuses the connection; `Connection: close` and HTTP/1.0 close it | mixed clients | `TestKeepAliveAndClose` |
| An idle keep-alive connection is closed at `IdleTimeout` | no request sent | `TestIdleTimeout` |
| `Shutdown` completes in-flight requests and closes idle connections | requests in flight | `TestGracefulShutdown` |

### Non-goals

HTTP/2, TLS, routing, compression, caching, cookies, ranges, trailers, upgrades.

## Design

**Layering on P1.1.** The accept loop, connection limit, deadline discipline, and shutdown come from P1.1 unchanged — this project replaces the *framing and handler* layer. If P1.1's connection handling was written with a `Handler func(conn net.Conn)` seam, this is a drop-in; if not, refactoring it to have one is the first task and is itself the lesson about boundaries (Module 06's package-design material in miniature).

**Parsing.** Read the request line and headers with a `bufio.Reader` (`ReadString('\n')`), enforcing the byte and count limits *as you go* — not after, because "read everything then check the size" is the vulnerability the limit exists to prevent. Canonicalize header names (`content-type` → `Content-Type`) so lookups are predictable. Reject anything malformed with 400 and close the connection: with HTTP/1.1 there is no way to resynchronize a stream whose framing you no longer trust.

**Body framing**, the decision table from Chapter 8:

```go
switch {
case hasTransferEncodingChunked && hasContentLength:
    // Conflicting framing → 400 and close. This is the smuggling defense.
case hasTransferEncodingChunked:
    body = newChunkedReader(br)
case hasContentLength:
    body = io.LimitReader(br, contentLength)
default:
    body = http.NoBody   // no body for requests without either
}
```

Note the last case: for *requests*, no framing headers means no body (a GET). For *responses*, no framing means close-delimited, which is why your response writer must always frame explicitly.

**Response writing.** If the handler sets `Content-Length`, write it and the body. If it does not and writes anything, use chunked encoding. Track whether the handler wrote a status (default 200 on first `Write`). After the response, decide whether to keep the connection: keep it if the request was HTTP/1.1 without `Connection: close`, the response was framed explicitly, and the request body was fully consumed — that last condition is the one people miss, and it is exactly the rule Chapter 11's client-side story depends on (an unread body means the connection cannot be reused).

**Timeouts**, mapping Chapter 8's table onto P1.1's deadline discipline: `IdleTimeout` on the read that waits for the next request line; `ReadHeaderTimeout` from the first byte of the request line until the blank line; `ReadTimeout` for the whole request; `WriteTimeout` for the response.

## Build guide

**Milestone 1 — parse and respond.** Request line + headers + `Content-Length` body; fixed-length response. One request per connection (close after). *Test:* `curl` against it; a Go client; a hand-written raw request over `nc`.

**Milestone 2 — keep-alive.** Loop on the connection; decide keep vs. close per the rules above. *Test:* two requests on one connection with `curl -v` (look for connection reuse); a `Connection: close` request; an HTTP/1.0 request.

**Milestone 3 — chunked, both directions.** Decode chunked request bodies; encode responses with no `Content-Length`. *Test:* `curl -H 'Transfer-Encoding: chunked' --data-binary @file`; a handler that streams and flushes, verified with `curl -N`.

**Milestone 4 — limits and strictness.** Header byte and count limits, body limit, conflicting-framing rejection, malformed-request handling. *Test:* the adversarial cases in the guarantees table.

**Milestone 5 — timeouts and shutdown.** All four timeouts; graceful shutdown that distinguishes idle from in-flight connections. *Test:* the slowloris test (reuse Module 03's `timeouts` experiment as the client), idle timeout, shutdown with work in flight.

**Milestone 6 — the comparison.** Below. This is the deliverable.

## The comparison: what `net/http` does that you do not

Run both servers under the same load (a simple `vegeta` run at a fixed rate — Module 01's lab chapter has the open-loop tooling, and [Module 16](../16-performance/02-load-testing.md) explains why open-loop matters), record throughput, p50/p99, allocations per request, and syscalls per request. Then read `net/http`'s `server.go` with the Module 01 method and a specific question: *what does it handle that I do not?*

You will find, among others (each worth a line in your write-up explaining **why** it exists):

- `sync.Pool` for buffers and `bufio.Reader`/`Writer` reuse (allocation pressure, Module 04)
- The `tempDelay` accept backoff (Module 02: descriptor exhaustion)
- `CloseNotify`/context cancellation when the client disconnects (Chapter 12: orphaned work)
- `Expect: 100-continue` handling
- Connection hijacking (for WebSocket upgrades) and why that breaks `Shutdown`'s accounting
- HTTP/2 negotiation via ALPN (Chapter 7)
- Strict validation of header names and values (header injection, [Module 19](../19-security/08-data-that-becomes-code.md))
- Handling of the request body the handler did not read (it must drain or close — Chapter 11's reuse rule from the server side)
- `MaxBytesReader`, `TimeoutHandler`, and the `Server.ConnState` hook

The write-up — one paragraph per item, with the failure each prevents — goes in `DESIGN.md` and is the most valuable artifact of this project.

## Testing

- Every row of the guarantees table.
- **Conformance sanity**: `curl`, a Go `http.Client`, and a raw `nc` session against your server; all three should work, and the raw session is where you will find your parser's assumptions.
- **Fuzzing** the request parser (`go test -fuzz`): feed random bytes to the parser and assert it never panics and never hangs. This is where malformed-input bugs actually get found, and it is [Module 18's technique](../18-testing/06-fuzzing.md) introduced early.
- **Race and leak**: `-race` (WSL2/lab container) and `goleak`.

## Measurement

In `projects/httpserver/REPORT.md`:

1. **Throughput and latency** versus `net/http` at a fixed open-loop rate, same handler, same machine: requests/s, p50, p99.
2. **Allocations per request** (`-benchmem` on a benchmark that drives the parser, or `pprof` alloc profile under load).
3. **Syscalls per request** (`strace -c -f`), compared with Module 02 Chapter 4's measured ~18 for `net/http` over keep-alive.

Expect `net/http` to win, and explain *where* — that explanation is the point.

## Definition of done

- [ ] Interface implemented; every guarantees-table row verified by its named test
- [ ] Fuzz target for the parser; runs clean for a few minutes
- [ ] `go test -race ./...`, `go vet`, `goleak` clean
- [ ] `REPORT.md` with the three measurements and the comparison against `net/http`
- [ ] `DESIGN.md` including **the comparison write-up**: what `net/http` does that you do not, and why each exists
- [ ] A raw `nc` transcript of a keep-alive session against your server, annotated with the framing

## Extensions

- Add TLS with ALPN advertising only `http/1.1`; then try advertising `h2` and see what a Go client does (it will speak HTTP/2 to a server that cannot).
- Implement `Expect: 100-continue`.
- Implement pipelining properly (read-ahead with ordered responses) and then write down why nobody uses it (Chapter 8).
- Add the `ConnState` hook and export the connection-state metrics Chapter 14 recommends.

## Interview perspective

"How does an HTTP server know where the request body ends?" and "what happens if a client sends headers very slowly?" become answers with implementations behind them. The comparison write-up prepares you for the most common senior-level question about any library: "what does it do that a naive implementation would not?" — and for Module 23's code-reading expeditions, where this method is applied to much larger systems.
