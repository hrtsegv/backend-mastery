---
title: "The path of a request"
description: Every step and every timeout between a Go client's client.Do and the server's handler and back — DNS, dial, TCP, TLS, the pool, the accept queue, the handler, the response — traced on a real request, and the anchor the module returns to.
---

# The path of a request

A Go service calls another with `http.Client{Timeout: 5 * time.Second}`. Under load its p99 climbs to *exactly* five seconds and the errors read `context deadline exceeded`. Nobody can say whether the time went to DNS, to opening a TCP connection, to a TLS handshake, to waiting for a free connection in the pool, to the server's accept queue, to the handler, or to reading the response body — because the one timeout that was set covers all of them at once, and it fired.

This module answers one question in fourteen chapters: **what actually happens when a Go service makes an HTTP request to another service?** This first chapter lays out the whole path — every hop and every timeout — as the map the rest of the module fills in. Module 02 already gave you the kernel side of a socket (the accept queue, `TIME_WAIT`, the options Go sets); this module is what travels over it and how Go drives it.

:::tip[Predict first]
List, in order, everything that has to happen between `resp, err := client.Get("https://api.internal/v1/x")` and the first byte of the response arriving, for a *fresh* connection. Then mark which steps a plain `http.Client{Timeout: 5*time.Second}` bounds individually, and which it bounds only in aggregate. Aim for at least eight steps.
:::

## The path, once

Here is the whole path for `client.Do(req)` over HTTPS on a connection that does not yet exist, then the same on a connection the pool already holds. The stages:

```mermaid
sequenceDiagram
    participant App as your code
    participant T as http.Transport (pool)
    participant R as resolver
    participant K as kernel (TCP)
    participant Srv as server
    App->>T: client.Do(req)
    T->>T: find an idle conn for this host:port? (pool)
    Note over T: miss → dial a new one
    T->>R: resolve host → IPs (DNS)
    R-->>T: A/AAAA records
    T->>K: connect() → SYN / SYN-ACK / ACK
    K-->>T: TCP established (1 RTT)
    T->>Srv: TLS ClientHello …
    Srv-->>T: … TLS handshake (1 RTT in TLS 1.3)
    T->>Srv: write request (headers, body)
    Note over Srv: SYN completed by kernel into accept queue.<br/>Accept() returns, the handler runs
    Srv-->>T: response headers (first byte)
    Srv-->>T: response body
    T->>T: body closed → conn returned to pool
    T-->>App: resp
```

Now the same path *measured*, from `projects/labs/03-networking/httptrace`, which hooks every stage with `net/http/httptrace` against an in-process TLS server (so every number is local machinery — DNS is skipped because the address is already an IP, and the "internet" is a loopback hop):

```
=== request 1: fresh connection ===
   0.18 ms  connect start    tcp 127.0.0.1:34153
   0.37 ms  connect done     err=<nil>
   0.46 ms  TLS start
   4.28 ms  TLS done         version=304 resumed=false err=<nil>
   4.32 ms  got conn         reused=false wasIdle=false idleFor=0s
   4.43 ms  wrote request
   8.60 ms  first byte
   8.77 ms  body read, conn returned to pool (status 200)

=== request 2: reused connection ===
   0.02 ms  got conn         reused=true wasIdle=true idleFor=0s
   0.04 ms  wrote request
   4.15 ms  first byte
   4.24 ms  body read, conn returned to pool (status 200)
```

Read the fresh request top to bottom. The TCP `connect` took 0.2 ms (a loopback SYN/SYN-ACK/ACK). The **TLS handshake took ~3.8 ms** — the single most expensive step, and it is CPU (key exchange, certificate verification), not network, on loopback. Only *after* TLS does `got conn` fire: the transport now has a usable connection. The request is written, and 4.2 ms later the first response byte arrives (the server's 3 ms of pretend work plus a round trip). Total: 8.8 ms.

The reused request is the same path with the first four stages deleted. `got conn` fires at 0.02 ms with `reused=true`; there is no dial, no handshake; first byte at 4.15 ms; total 4.24 ms. **Connection reuse removed ~4 ms — half the request — and all of it was the handshake.** On a real cross-region call where the handshake is round trips rather than loopback CPU, reuse removes far more; the ladder in Module 01 said a TLS setup across a region is ~200 ms, and reuse deletes exactly that. This is why the connection pool (Chapter 11) is the highest-leverage thing in the whole path, and why every later chapter keeps coming back to "was the connection reused?".

## Every timeout on the path

The opening incident is a timeout question, so here is the full set, mapped to the stages above. This is the reference table for the whole module; each timeout gets its own treatment in Chapters 3, 7, 8, and 11, and all of them are fired on purpose in `projects/labs/03-networking/timeouts`.

| Stage | Timeout | Side | Default | What it bounds |
|---|---|---|---|---|
| DNS | `Resolver` / context deadline | client | none | name resolution (Chapter 6) |
| Dial | `net.Dialer.Timeout` (or `DialContext` deadline) | client | 30 s¹ | TCP connect + (if the dialer does it) DNS |
| TLS | `Transport.TLSHandshakeTimeout` | client | 10 s¹ | the TLS handshake |
| Pool wait | (covered by the request context/`Client.Timeout`) | client | — | waiting for a free connection when the pool is at its limit |
| Request write | (part of `Client.Timeout`) | client | — | writing headers and body |
| Response headers | `Transport.ResponseHeaderTimeout` | client | none | from request written to first response byte |
| Whole exchange | `Client.Timeout` / request context | client | none | **everything above, added together** |
| — | — | — | — | — |
| Read headers | `Server.ReadHeaderTimeout` | server | falls back to `ReadTimeout` | slow client sending headers a byte at a time (slowloris) |
| Read whole request | `Server.ReadTimeout` | server | none | reading the request including body |
| Write response | `Server.WriteTimeout` | server | none | writing the response |
| Idle keep-alive | `Server.IdleTimeout` | server | falls back to `ReadTimeout` | how long a kept-alive connection may sit idle |
| Idle pool entry | `Transport.IdleConnTimeout` | client | 90 s¹ | how long the client keeps an idle pooled connection |

¹ These are the values of `http.DefaultTransport` (**[Implementation detail]**, Go 1.26). In a `Transport{}` that you build yourself, each of them is zero, which means no limit. On the server side nothing is set for you: an `http.Server` without timeouts is one slow client away from tying up a connection forever.

Two things this table makes visible, both central to the module.

**`Client.Timeout` is an aggregate, not a per-stage bound.** It covers DNS + dial + TLS + pool wait + write + response headers + *body read*. When it fires you know only that the whole thing took too long, not which stage was slow — which is the opening incident exactly. The finer timeouts (`Dialer.Timeout`, `TLSHandshakeTimeout`, `ResponseHeaderTimeout`) exist to attribute the time, and a service that sets only `Client.Timeout` has chosen not to know. Chapter 8 and Chapter 14 show how to set them so a slow stage is named, not just detected.

**The client's idle timeout and the server's idle timeout are two different numbers on two different machines, and if they disagree you get connection churn or errors** (Chapter 11 measures both). The default `IdleConnTimeout` is 90 s on the client; a server or load balancer that closes idle connections after 60 s is a mismatch waiting to happen.

## The stages, and where the module treats each

The rest of the module walks down and back up this path:

- **DNS** (Chapter 6): the resolver, why every lookup is a round trip (the net package does not cache — measured), and how Go decides between its own resolver and the C library's.
- **Dial + TCP** (Chapters 2–4): what the network layer promises (little), the handshake and teardown and the three ways they fail, and the flow- and congestion-control that decide how fast bytes actually move — including a measurement where a 64 KiB receive window caps a 50 ms-RTT link at 1.3 MB/s no matter how fast the link is.
- **TLS** (Chapter 7): the handshake's cost in CPU and round trips, resumption (and the honest fact that it saves no round trip over a TLS 1.3 full handshake — measured), and what a certificate proves.
- **HTTP framing** (Chapters 8–10): how the request and response are put on the wire in HTTP/1.1, and what changes with HTTP/2's multiplexing (200 parallel requests over *one* connection — measured) and HTTP/3.
- **The pool** (Chapter 11): the single most consequential component, its settings, and the classic mistakes — `MaxIdleConnsPerHost` defaulting to 2 turning 2,000 requests into 630 fresh connections (measured).
- **The accept queue** you already have from Module 02 (Chapter 5). What proxies and load balancers do to the whole path is in Chapter 12, and how services find each other in Chapter 13.
- **Diagnosis** (Chapter 14): the refused/reset/timed-out taxonomy and the tools — `ss`, `tcpdump`, and the metrics to emit — pulled together.

## The three projects

This module is where you build, not just trace. Three projects, introduced in the chapters whose theory they need and specified in full on their own pages:

- **[P1.1 TCP server](./15-project-tcp-server.md)** — an accept loop, length-prefixed framing, deadlines, connection limits, and graceful shutdown, built directly on `net.Conn`, so that Chapters 3–5 are things you have handled rather than read about.
- **[P1.2 HTTP/1.1 server](./16-project-http-server.md)** — request framing, keep-alive, and chunked encoding on top of P1.1, then compared against `net/http` to see what the standard library does that yours does not.
- **[P1.3 connection pool](./17-project-connection-pool.md)** — bounded, with a wait queue, idle reaping, and health checks, sized from Little's Law and verified under load — the component Chapter 11 argues is the most important on the path.

## Experiment

The claim under test: *a fresh HTTPS request is dominated by the handshake, and reuse deletes it.*

```bash
cd projects/labs
go run ./03-networking/httptrace                       # in-process TLS server
go run ./03-networking/httptrace -url https://example.com/   # a real host
```

Predict, then look:

1. Against `example.com`, which stage is largest now, and by how much? (DNS appears; the TLS handshake becomes round trips, not CPU.) Run it twice in the same process — does the second request reuse the connection?
2. Add `-url` pointing at an HTTP (not HTTPS) URL. The TLS stage vanishes; what is the fresh-connection cost now, and how much of the 8.8 ms above was TLS?
3. The reused request still took 4.15 ms to first byte. What is that time, given there was no dial and no handshake? (The handler's work plus one round trip — the irreducible part.)

## Exercises

1. **Design.** Take the opening incident — p99 pinned at exactly 5 s, only `Client.Timeout` set. List the finer timeouts you would add, the value for each, and what each one would let you conclude that `Client.Timeout` alone cannot.
2. **Reasoning.** A request to a cross-region service (80 ms RTT) on a fresh connection uses TLS 1.3. Estimate the time to first byte, stage by stage (TCP handshake, TLS handshake, request write, server work + return). Then estimate it for a reused connection. What does the difference say about pool sizing for a cross-region caller?
3. **Reflection.** For a service you operate, find out which of the timeouts in the table above are actually set, on both the client and the server side. Any that are unset are a slow-client or slow-dependency incident that has not happened yet.

## Summary

- A fresh HTTPS request is: pool miss → DNS → TCP handshake → TLS handshake → write → response headers → body → return to pool; a reused request deletes the first four stages.
- Measured on loopback, the TLS handshake is ~3.8 ms of the 8.8 ms fresh request, and reuse removes ~4 ms; across a region the saving is the round trips, far larger.
- `Client.Timeout` bounds the whole path in aggregate; the finer timeouts (`Dialer.Timeout`, `TLSHandshakeTimeout`, `ResponseHeaderTimeout`, and the server-side `Read*`/`Write`/`Idle` timeouts) attribute the time to a stage.
- The client's `IdleConnTimeout` and the server's `IdleTimeout` are independent numbers on two machines; a mismatch causes churn or errors.
- The module walks this path down and back up, and builds a TCP server, an HTTP/1.1 server, and a connection pool along the way.

## Further reading

- [Package `net/http/httptrace`](https://pkg.go.dev/net/http/httptrace) — Go documentation (docs). The hooks used above; the fastest way to attribute latency in any Go client.
- [High Performance Browser Networking](https://hpbn.co/) — Ilya Grigorik (book, free online). Chapters 1–4 on latency, TCP, TLS, and HTTP are the best single narrative of this path; written for browsers but the mechanisms are identical.
- [The `net/http` package](https://pkg.go.dev/net/http) — Go documentation (docs). Skim the `Server`, `Transport`, and `Client` types now; every field in the timeout table is documented there, and Chapters 8 and 11 read the source.
