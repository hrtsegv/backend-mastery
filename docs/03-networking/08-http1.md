---
title: "HTTP/1.1 in depth"
description: How a request and response are framed on the wire, keep-alive and why pipelining failed, chunked encoding, the header-size limit, and every net/http Server and Transport timeout — with the defaults that are missing and the ones that will hurt you.
---

# HTTP/1.1 in depth

A production `http.Server` with no timeouts set runs fine for a year and then one slow client — a phone on a train, or a deliberate attacker — opens a connection, sends one header byte per second, and never finishes; the connection is held open forever, and a few thousand such connections exhaust the server. A client with the default `http.Transport` calls one busy upstream and, under load, opens hundreds of fresh connections a second while a pool that should hold them sits nearly empty. A response is truncated and the client cannot tell whether it got everything, because the framing that would have told it was configured away.

HTTP/1.1 is the protocol most backend traffic still speaks, and `net/http` is how Go speaks it. This chapter is the wire format — how bytes become a request and a response, and how the receiver knows where each ends — and then the two `net/http` types that embody it, `Server` and `Transport`, with the timeouts and pool settings that are the difference between a service that degrades gracefully and one that falls over. It is the chapter the P1.2 project (Chapter 16) implements.

:::tip[Predict first]
An `http.Server{}` created with no fields set — just `&http.Server{Handler: h}` — has which of these timeouts active by default: `ReadTimeout`, `ReadHeaderTimeout`, `WriteTimeout`, `IdleTimeout`? And a response with neither a `Content-Length` header nor chunked encoding: how does the client know the body has ended?
:::

## The wire format

HTTP/1.1 is text (until HTTP/2 made it binary — Chapter 9). A request is a request line, headers, a blank line, and an optional body:

```
POST /v1/orders HTTP/1.1\r\n
Host: api.internal\r\n
Content-Type: application/json\r\n
Content-Length: 16\r\n
\r\n
{"amount": 1000}
```

A response is a status line, headers, a blank line, and an optional body:

```
HTTP/1.1 201 Created\r\n
Content-Type: application/json\r\n
Content-Length: 27\r\n
\r\n
{"id": "ord_1", "ok": true}
```

Everything is CRLF-delimited; headers are `Name: value`; the blank line separates headers from body. This is simple enough to parse by hand (P1.2 does), and its simplicity is also its attack surface: the *framing* — how the receiver decides where the body ends — is where the subtle failures live.

## Framing: how the body ends

The receiver must know where a body ends, because the connection is reused for the next request (keep-alive, below), so it cannot just read until the connection closes. HTTP/1.1 has three framing mechanisms:

1. **`Content-Length: N`** — the body is exactly N bytes. Simple, requires knowing the length up front. If the sender writes fewer than N bytes, the receiver waits for the rest, and gets an error (`unexpected EOF` in Go) if the connection closes; if more, the extra is misread as the next request. A wrong `Content-Length` is a framing bug that corrupts the *stream*, not just the message.
2. **`Transfer-Encoding: chunked`** — the body is a series of chunks, each prefixed with its size in hex and a CRLF, terminated by a zero-size chunk. This is how you stream a response whose length you do not know in advance (a large generated document, a proxied stream): write chunks as you produce them, end with `0\r\n\r\n`. If a message has both headers, this one counts (RFC 9112). Go's `net/http` uses chunked automatically when a handler flushes or writes more than 2 KB without setting `Content-Length`. A shorter response fits into its buffer, so it knows the length and sets the header itself (**[Implementation detail]**, Go 1.26).
3. **Close-delimited** — HTTP/1.0 style: the body ends when the connection closes. This *works* but defeats keep-alive (the connection cannot be reused) and — the answer to the prediction's second half — leaves the client unable to distinguish a complete body from a truncated one, because "connection closed" is both the success signal and the failure signal. A response with neither `Content-Length` nor chunked encoding falls back to this, and a truncated download looks identical to a complete one. This is why well-behaved servers always frame explicitly.

The two explicit framings are also where **request smuggling** lives ([Module 19](../19-security/10-two-parsers.md)): if a proxy and a backend disagree about which header wins when *both* `Content-Length` and `Transfer-Encoding` are present, or parse chunk sizes differently, an attacker can smuggle a second request past the proxy inside the first request's body. Go's parser is strict about part of this: it refuses two different `Content-Length` values, a sign in the number, and any `Transfer-Encoding` other than `chunked`. If both headers are present, it doesn't refuse the message, but uses the chunks and ignores the length, so a front end that counts by length still disagrees with it **[Implementation detail: Go 1.26.6]**. Strictness here is a security property, not just pedantry.

## Keep-alive, and why pipelining failed

Establishing a connection is expensive (Chapters 1, 3, 7). **Keep-alive** — the default in HTTP/1.1 — reuses one TCP connection for many request-response pairs: after the response, the connection stays open (`Connection: keep-alive`, implicit in 1.1) and the next request goes over the same connection, skipping the handshake. This is the single biggest performance property of HTTP/1.1 and the thing the connection pool (Chapter 11) exists to exploit.

But keep-alive is **serial**: one request, its complete response, then the next request. You cannot send request 2 until response 1 has fully arrived, because the responses are not labeled and the client matches them to requests by order. **Pipelining** tried to fix this — send several requests without waiting, get the responses back in order — but it failed in practice: a slow response 1 blocks responses 2, 3, 4 behind it (head-of-line blocking, at the HTTP layer this time), buggy proxies mishandled it, and there was no way to tell which response was which except by order. Browsers disabled it; it is effectively dead. **[Historical artifact]** — pipelining is in the spec and unused. The consequence: HTTP/1.1's concurrency comes from *opening multiple connections* (a browser opens ~6 per host; a Go client opens as many as the pool allows), which is expensive and is exactly the problem HTTP/2 multiplexing solves (Chapter 9). The `h2` experiment's HTTP/1.1 result — 199 connections for 200 parallel requests — is this: one connection per concurrent request, because keep-alive is serial.

## `net/http` Server: the timeouts that are missing

`net/http`'s `Server` is a good server with dangerous defaults: **out of the box, no timeouts are set** — the answer to the prediction's first half. From the source, `ReadHeaderTimeout` falls back to `ReadTimeout`, which is itself zero (unlimited) unless you set it; `WriteTimeout` and `IdleTimeout` likewise default to zero (unlimited, with `IdleTimeout` falling back to `ReadTimeout`). A `&http.Server{Handler: h}` will hold a slow-client connection open forever. The timeouts, and what each protects against (fired in `projects/labs/03-networking/timeouts`):

| Field | Default | Protects against | Measured |
|---|---|---|---|
| `ReadHeaderTimeout` | none (→`ReadTimeout`) | slowloris: a client dribbling headers | fired at 1.21 s vs. a client sending 5 header-bytes/s |
| `ReadTimeout` | none | a slow or stalled request body | — |
| `WriteTimeout` | none | a slow client that will not read the response, holding the write | — |
| `IdleTimeout` | none (→`ReadTimeout`) | idle keep-alive connections held forever | fired at 1.5 s (EOF) on a connection idle past 1 s |
| `MaxHeaderBytes` | 1 MB | a client sending gigabytes of headers | — |

`ReadHeaderTimeout` is the one every server should set even if it sets nothing else, because it is the cheap defense against the opening slowloris incident: the measured run showed the server closing the connection at 1.21 s when the client sent headers a byte at a time. `ReadTimeout` and `WriteTimeout` are blunter (they bound the whole request read and whole response write, which breaks streaming handlers), so the modern pattern is `ReadHeaderTimeout` plus per-handler deadlines via `http.TimeoutHandler` or the request context. The point is that **a production HTTP server with default timeouts is one slow client away from an incident**, and the defaults will not save you.

`net/http`'s server also does the things P1.2 will have to: it parses the framing above, manages keep-alive, and — from Module 02, Chapter 3 — retries `Accept` with exponential backoff on temporary errors rather than dying, so a descriptor exhaustion (Module 02's `fdleak`) leaves the server logging and backing off rather than crashing.

## `net/http` Transport: the pool and its defaults

The client side is `http.Transport`, which is a connection pool (Chapter 11 is entirely about pools; here is what the transport specifically does). The defaults of `http.DefaultTransport`, from the source (in a `Transport{}` of your own, all of these are zero, and only the first one still means 2):

- **`MaxIdleConnsPerHost = 2`** — the trap. Only two idle connections are kept *per host*; beyond that, connections are closed after use rather than pooled. Under concurrency this means most requests get a fresh connection and a fresh handshake. Measured in `projects/labs/03-networking/pooltrap`: with the default, 2,000 requests from 50 concurrent workers to one host made **630 dials** and left **630 TIME_WAIT** sockets; raising `MaxIdleConnsPerHost` to 50 made **50 dials** and 50 TIME_WAIT, and ran faster. **Any Go service that calls one upstream concurrently must raise `MaxIdleConnsPerHost`**, and the default catches nearly everyone once.
- **`MaxIdleConns = 100`** — total idle connections across all hosts (0 = unlimited).
- **`MaxConnsPerHost = 0`** — total connections per host, including active (0 = unlimited). Setting this bounds concurrency to an upstream and makes requests wait for a connection rather than opening unboundedly — a backpressure knob ([Module 10](../10-scalability/08-backpressure-and-flow-control.md)).
- **`IdleConnTimeout = 90s`** — how long an idle pooled connection is kept before closing. This is the client-side idle timeout that must be reconciled with the server's `IdleTimeout` (Chapter 11's `idletrap`): if the server closes idle connections sooner than 90 s, the client keeps dead entries and churns.

The critical operational fact, easy to miss: `http.DefaultClient` and `http.DefaultTransport` carry these defaults, so `http.Get(...)` uses `MaxIdleConnsPerHost = 2`. A service that uses the default client to call an upstream under load has the pooltrap by default. And a second, worse mistake: creating a **new `http.Client` (or `Transport`) per request** — each with its own empty pool — so *no* connection is ever reused and every request pays a full handshake, plus the transports leak connections. The transport is designed to be created once and shared; Chapter 11 and the P1.3 project make this concrete.

## What breaks this design

- **No server timeouts** — slowloris and slow-reader clients hold connections forever; set `ReadHeaderTimeout` at minimum, `MaxHeaderBytes`, and per-handler deadlines.
- **Default `MaxIdleConnsPerHost = 2`** — connection churn, handshake per request, TIME_WAIT accumulation under concurrency (measured 630 dials for 2,000 requests); raise it.
- **A client or transport per request** — no reuse, a handshake every time, leaked connections; create once and share.
- **Close-delimited framing** — truncation is indistinguishable from success; always frame with `Content-Length` or chunked.
- **Framing disagreements** — conflicting `Content-Length`/`Transfer-Encoding` between a proxy and a backend is request smuggling ([Module 19](../19-security/10-two-parsers.md)). Go rejects contradictory lengths, but accepts both headers together and uses the chunks.
- **Keep-alive idle-timeout mismatch** — client keeps connections longer than the server, churns; Chapter 11 measures it.

At scale, HTTP/1.1's one-connection-per-concurrent-request model is the pressure: a service calling an upstream at high concurrency needs a large pool of connections, each with its own socket and buffers (Module 02's per-connection cost), and the handshake cost of churn is multiplied across the fleet — the reasons HTTP/2 (Chapter 9), which multiplexes many requests over one connection, is often the better choice for internal service-to-service traffic.

## Experiment

The claim under test: *default server timeouts are absent (a slowloris hangs); the default transport pool is 2 per host (churn under concurrency).*

```bash
# lab container
go run ./03-networking/timeouts    # each Server and Transport timeout fired on purpose
go run ./03-networking/pooltrap    # default (2) vs. 50: dials and TIME_WAIT
```

Predict, then look:

1. In `timeouts`, the `ReadHeaderTimeout` case closes the slowloris at ~1.2 s. Remove that timeout (set the server with no timeouts) and predict what happens to the connection. Why is `ReadHeaderTimeout` the one to set even if you set no other?
2. In `pooltrap`, the default made 630 dials for 2,000 requests; 50 made 50. Compute the handshake cost saved (use Chapter 7's ~3 ms TLS handshake, or a plaintext TCP handshake at your RTT). At 80 ms RTT to a real upstream, what does the default cost per request?
3. Build a tiny server with a handler that writes 100 bytes *without* setting `Content-Length`. Look at the response with `curl -v`: is it chunked? Now write 3,000 bytes, and then 100 bytes followed by a flush. Explain the three answers.

## Exercises

1. **Code review.** A service creates `client := &http.Client{}` inside its request handler and uses it to call an upstream. List every problem (per-request pool, no reuse, default `MaxIdleConnsPerHost`, no timeouts) and rewrite it correctly (shared client, tuned transport, timeouts).
2. **Design.** Specify the timeouts for a public-facing `http.Server` that has both fast JSON endpoints and one long-polling endpoint that holds connections for up to 60 s. Which server-level timeouts can you set, which would break the long-poll, and how do you bound the fast endpoints instead (`http.TimeoutHandler`, context)?
3. **Debugging.** A client calling one upstream shows hundreds of TIME_WAIT sockets and a handshake on most requests, and its p99 is dominated by connection setup. Name the setting, its default, and the fix; then explain why the *server* accumulating TIME_WAIT instead would be a different (and often preferable) situation.
4. **Reasoning.** Explain why HTTP/1.1 pipelining failed and how that failure shapes HTTP/1.1's concurrency model (multiple connections). Connect this to the `h2` experiment's 199-connections result and to why HTTP/2 exists.

## Common misconceptions

- **"`http.Server{}` is safe by default."** It has no timeouts; a slow client holds a connection forever. Set `ReadHeaderTimeout` at least.
- **"`http.Get`/`DefaultClient` is fine for calling upstreams."** It uses `MaxIdleConnsPerHost = 2`; under concurrency it churns connections. Share a tuned transport.
- **"A new client per request is cleaner."** It defeats pooling entirely — a handshake every request and leaked connections. Create once, share.
- **"Pipelining makes HTTP/1.1 concurrent."** Pipelining is dead (head-of-line blocking, broken proxies); HTTP/1.1 concurrency is multiple connections, which is why HTTP/2 multiplexing was needed.
- **"A response without Content-Length still tells the client when it's done."** Only via connection close, which cannot distinguish complete from truncated. Frame explicitly.

## Interview perspective

HTTP/1.1 questions are usually about the framing and the `net/http` defaults, because both are constant sources of production bugs: "how does the client know the body ended?" (Content-Length / chunked / close, and why close is bad), "what timeouts does a Go server need?" (ReadHeaderTimeout and why the defaults are dangerous), "why does my client open so many connections?" (MaxIdleConnsPerHost=2). Strong answers cite the defaults from memory and know pipelining is dead. These are the details P1.2 makes you handle rather than recite.

## Solution to the prediction

An `&http.Server{Handler: h}` with no fields set has **none** of the four timeouts active — `ReadHeaderTimeout` and `IdleTimeout` fall back to `ReadTimeout`, which is itself zero (unlimited), and `WriteTimeout` is zero too. It will hold a slow-client connection open indefinitely. A response with neither `Content-Length` nor `Transfer-Encoding: chunked` is **close-delimited**: the body ends when the connection closes, which means the client cannot tell a complete body from a truncated one and the connection cannot be reused.

## Summary

- HTTP/1.1 is CRLF-delimited text: request line / headers / blank line / body, with framing by `Content-Length`, chunked encoding, or (badly) connection close — and close-delimited framing cannot distinguish truncation from success.
- Keep-alive reuses one connection serially; pipelining (parallel requests on one connection) failed, so HTTP/1.1 concurrency is many connections — the problem HTTP/2 solves.
- `net/http.Server` sets **no timeouts by default**; `ReadHeaderTimeout` is the essential defense against slowloris (measured firing at 1.2 s), with per-handler deadlines for the rest; `MaxHeaderBytes` is 1 MB.
- `net/http.Transport`'s `MaxIdleConnsPerHost` defaults to **2**, causing connection churn under concurrency (measured 630 dials for 2,000 requests); raise it, share one transport, and reconcile `IdleConnTimeout` (90 s) with the server's idle timeout.
- Framing disagreements between proxy and backend are request smuggling ([Module 19](../19-security/10-two-parsers.md)); being strict in one of the two programs isn't enough.

## Further reading

- [RFC 9112 (HTTP/1.1 message syntax)](https://www.rfc-editor.org/rfc/rfc9112) and [RFC 9110 (HTTP semantics)](https://www.rfc-editor.org/rfc/rfc9110) (specs). The framing rules and the `Content-Length`/`Transfer-Encoding` priority; the smuggling attacks live in the gaps between implementations of these.
- [The complete guide to Go net/http timeouts](https://blog.cloudflare.com/the-complete-guide-to-golang-net-http-timeouts/) — Filippo Valsorda, Cloudflare blog (blog, 2016, still accurate). The canonical explanation of every `Server` and `Transport` timeout and the dangerous defaults; read it once and set your timeouts deliberately forever after.
- [`net/http` package documentation](https://pkg.go.dev/net/http) — Go (docs). The `Server`, `Transport`, and `Client` field docs are the source of every default in this chapter; the P1.2 project reads the server source directly.
