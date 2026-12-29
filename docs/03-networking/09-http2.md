---
title: "HTTP/2"
description: Streams and multiplexing over one connection, HPACK header compression, flow control, why server push died, how gRPC maps onto it, and the TCP head-of-line-blocking problem HTTP/2 cannot escape.
---

# HTTP/2

A service makes 200 concurrent calls to one upstream over HTTP/1.1 and opens ~200 TCP connections — 200 handshakes, 200 sockets, 200 slow-starts. Switched to HTTP/2 it makes the same 200 calls over *one* connection and finishes in less than half the time. But then a lossy network link appears between them, and now the HTTP/2 version is *slower* than HTTP/1.1 was, because one lost packet stalls all 200 calls at once. And gRPC, which everyone runs over HTTP/2, turns out to be HTTP/2 in a specific costume, and knowing the costume explains its behavior.

HTTP/2 is HTTP/1.1's semantics (methods, headers, status codes — unchanged) over a completely different wire format designed to fix HTTP/1.1's concurrency problem (Chapter 8: serial keep-alive, dead pipelining, one connection per concurrent request). This chapter is that wire format — streams, multiplexing, header compression, flow control — what it buys, what it costs, and the one problem (Chapter 4's TCP head-of-line blocking) it moves rather than solves. It is the protocol most internal gRPC and modern service-to-service traffic actually uses.

:::tip[Predict first]
Over HTTP/1.1, 200 parallel requests to one host open how many TCP connections? Over HTTP/2, how many? Then the hard one: HTTP/2 multiplexes independent streams over one TCP connection to *avoid* head-of-line blocking. But a single TCP connection is one ordered byte stream (Chapter 4). So does HTTP/2 actually eliminate head-of-line blocking, or move it — and to where?
:::

## The core idea: streams over one connection

HTTP/1.1's problem is that one connection carries one request-response at a time (Chapter 8). HTTP/2's answer is **multiplexing**: many concurrent, independent **streams** over a single TCP connection. Each request-response is a stream with an ID; the connection carries interleaved **frames** (HEADERS, DATA, and control frames), each tagged with its stream ID, so a receiver can reassemble each stream independently. Requests do not wait for each other; responses come back interleaved and in any order; and it is all one connection, one handshake, one congestion window.

The wire format changed from text to **binary framing** to make this efficient: instead of parsing CRLF-delimited text, HTTP/2 sends length-prefixed binary frames, which are cheap to parse and to interleave. The semantics are identical (a HEADERS frame carries the same method, path, and headers an HTTP/1.1 request line and headers would), but the encoding is binary and multiplexed.

Measured, `projects/labs/03-networking/h2`, 200 parallel requests × 3 rounds to one in-process TLS server, after a warm-up request:

```
HTTP/1.1  600 requests (200 parallel × 3 rounds): 249ms, 199 TCP connections opened
HTTP/2.0  600 requests (200 parallel × 3 rounds):  96ms,   0 TCP connections opened (after warm-up)
```

HTTP/1.1 opened **199 connections** for the 200-way concurrency (Chapter 8's model: one connection per concurrent request); HTTP/2 opened **zero new connections** after the first — all 600 requests multiplexed over the one warmed connection — and finished **2.6× faster**. That is the whole value proposition: the concurrency of many connections without the cost of many connections. For a service calling an upstream at high fan-out (a gateway, an aggregator), this is the difference between a pool of hundreds of sockets and a single connection.

The warm-up in that experiment is itself a lesson (Chapter 11 returns to it): a *cold* burst to an h2 host opens many connections anyway, because the transport does not yet know (via ALPN, Chapter 7) that the host speaks h2 until the first handshake completes, so it dials one per pending request and only then consolidates. HTTP/2's single-connection benefit assumes the connection already exists.

## HPACK: header compression

HTTP requests are header-heavy — the same `Host`, `User-Agent`, `Accept`, cookies, and auth tokens repeat on every request, often more bytes than the body. HTTP/1.1 sends them in full every time. HTTP/2's **HPACK** compresses them with a shared dynamic table: once a header has been sent, subsequent requests reference it by index instead of resending it. On a connection carrying many similar requests (exactly the multiplexing case), this cuts header bytes dramatically — the second and later requests on a connection send a few bytes of indices where HTTP/1.1 would send hundreds of bytes of repeated headers. HPACK has a bounded table (to limit memory), was designed to resist the CRIME attack, which had broken the general-purpose compression that TLS and HTTP/2's predecessor SPDY applied to headers, and is one reason HTTP/2 is efficient for chatty APIs with large, repetitive headers (auth tokens, tracing headers).

## Flow control: per-stream and per-connection

Because many streams share one connection and one TCP receive window (Chapter 4), HTTP/2 adds its *own* flow control on top of TCP's, at two levels: **per-stream** (so one stream's slow consumer does not starve others) and **per-connection** (the aggregate). Each receiver advertises a window per stream and for the connection, and senders respect both. This is necessary — without it, a fast producer on one stream could fill the shared TCP buffer and block every other stream — but it is also a source of subtle stalls: a misconfigured or too-small HTTP/2 window can cap throughput the same way a too-small TCP window does (Chapter 4), one layer up. In Go, `http.HTTP2Config` sets them for both clients and servers: `MaxReceiveBufferPerStream` and `MaxReceiveBufferPerConnection`. (`MaxReadFrameSize`, next to them, limits the size of one frame, not the window.) A bulk transfer over HTTP/2 that underperforms is often an HTTP/2 flow-control window, not a TCP one — check both.

## Server push: designed, deployed, died

HTTP/2 introduced **server push**: a server could send a response the client had not asked for yet (push the CSS and JS a page will need alongside the HTML), to save round trips. It was implemented in servers and browsers and then **removed** — Chrome disabled it in 2022 — because it was hard to use well (the server rarely knew what the client already had cached, so it pushed redundant data and wasted bandwidth more often than it saved round trips), and simpler mechanisms (`103 Early Hints`, preload hints) did the useful part without the complexity. **[Historical artifact]**: server push is in the HTTP/2 spec, was genuinely deployed, and is now deprecated. For a backend engineer the lesson is the cargo-cult one (Module 01): a feature being in the spec and shipped in production does not make it a good idea, and "HTTP/2 has server push" is not a reason to design around it. Go's `http.Pusher` exists and is effectively unused.

## gRPC is HTTP/2 in a costume

gRPC — the RPC framework most internal Go services use — is **HTTP/2 with a specific convention**, and seeing the convention explains gRPC's behavior. A gRPC call is:

- an HTTP/2 request to a path of the form `/package.Service/Method`,
- with a request body that is a length-prefixed sequence of **protobuf** messages,
- and a response that is the same, plus **trailers** (headers sent *after* the body — HTTP/2 supports these where HTTP/1.1 barely does) carrying the gRPC status code.

Streaming RPCs — client-streaming, server-streaming, bidirectional — are just HTTP/2 streams that stay open and carry multiple messages in each direction, which HTTP/2's multiplexing makes natural. This is why gRPC *requires* HTTP/2 (it needs multiplexing, trailers, and binary framing), why gRPC connections are long-lived and multiplexed (one connection carries all the concurrent calls to a service — the h2 benefit above), and why gRPC's load-balancing problem is hard (Chapter 12): because all calls share one connection, a naive L4 load balancer that balances *connections* sends all of a client's calls to one backend, so gRPC needs client-side or L7 balancing that distributes *streams*. Module 06 covers gRPC's internals; the point here is that gRPC's characteristics are HTTP/2's characteristics, and understanding HTTP/2 is understanding gRPC's transport.

## The TCP head-of-line blocking HTTP/2 cannot escape

Now the hard part of the prediction, and the lossy-link incident. HTTP/2 eliminates head-of-line blocking *at the HTTP layer* — streams are independent, and a slow *response* on one stream does not block others (unlike HTTP/1.1 pipelining). But all the streams still ride on **one TCP connection**, which is **one ordered byte stream** (Chapter 4). When a single TCP packet is lost, TCP holds back *every* byte after it — including bytes belonging to other streams that already arrived — because TCP cannot deliver its stream out of order. So one lost packet **HOL-blocks every multiplexed stream at once**. HTTP/2 did not eliminate head-of-line blocking; it **moved it from the HTTP layer to the TCP layer**, and in doing so made it *worse under loss*: HTTP/1.1's 200 connections each had an independent TCP stream, so a lost packet stalled only one request; HTTP/2's one connection means a lost packet stalls all 200.

This is the lossy-link incident exactly: on a clean link HTTP/2's single connection wins (the measured 2.6×); on a lossy link, HTTP/1.1's independent connections isolate loss and HTTP/2's shared connection amplifies it. And it is *the* reason HTTP/3 exists (Chapter 10): QUIC's independent streams (Chapter 5) put the multiplexing below a transport that does not have TCP's single-ordered-stream constraint, so a lost packet blocks only its own stream. HTTP/2 traded HTTP-layer HOL blocking for TCP-layer HOL blocking; HTTP/3 removes the TCP-layer one.

## What breaks this design

- **TCP HOL blocking under loss** — one lost packet stalls all multiplexed streams; worse than HTTP/1.1's independent connections on lossy paths; the reason for HTTP/3.
- **Cold-connection storms** — a burst to an h2 host before ALPN is known opens many connections anyway (measured); warm the connection or accept the storm.
- **The stream limit** — a server says how many streams it accepts at once on one connection. Go's server says 250 (**[Implementation detail]**, Go 1.26). The 251st concurrent request opens a second connection in Go's client, and waits in clients that insist on one. If a burst through HTTP/2 suddenly queues, look at this number.
- **HTTP/2 flow-control windows** — a too-small per-stream or per-connection window caps throughput independently of TCP; check both layers on a slow bulk transfer.
- **One connection = one balancing unit** — L4 load balancers pin all of a client's gRPC/h2 calls to one backend; needs L7 or client-side balancing (Chapter 12).
- **Long-lived connections and rebalancing** — because connections are sticky and long-lived, adding a backend does not rebalance existing gRPC clients until they reconnect (Chapter 13's discovery problem).
- **Server push** — deprecated; do not design around it.

At scale HTTP/2's single-connection efficiency is a large win for internal fan-out (fewer sockets, fewer handshakes, HPACK on repetitive headers), and its TCP-HOL-blocking and load-balancing properties are the costs — which is why the choice between HTTP/1.1, HTTP/2, and HTTP/3 (and gRPC over any of them) is a real trade-off (Module 20's decision catalog), not a strict upgrade.

## Experiment

The claim under test: *HTTP/2 multiplexes 200 requests over one connection (vs. ~200 for HTTP/1.1) and is faster on a clean link — but shares TCP's single stream.*

```bash
# lab container, --cap-add NET_ADMIN
go run ./03-networking/h2                                  # 200 conns (h1) vs 0 new (h2), and the speedup
tc qdisc add dev lo root netem delay 5ms; go run ./03-networking/h2; tc qdisc del dev lo root
```

Predict, then look:

1. The h2 run opened 0 new connections after warm-up for 600 requests; HTTP/1.1 opened 199. Given Module 02's per-connection cost (~2 KB in the Go process, plus kernel socket memory), what does HTTP/2 save in memory for a gateway making 200-way fan-out to many upstreams?
2. Add `tc qdisc ... loss 1%` to the h2 experiment. Does HTTP/2's advantage shrink, vanish, or reverse? Explain with TCP HOL blocking. (You may need to increase the request count and parallelism to make the effect clear.)
3. Remove the warm-up request from `h2` (there is a comment marking it) and rerun. How many connections does the cold HTTP/2 burst open now, and why?

## Exercises

1. **Reasoning.** Explain, step by step, why one lost TCP packet stalls all 200 multiplexed HTTP/2 streams but only 1 of 200 HTTP/1.1 requests, using Chapter 4's ordered-stream property. Then explain what HTTP/3 changes.
2. **Design.** A gRPC service is deployed behind an L4 (connection-level) load balancer, and one backend gets 90% of the traffic while others idle. Explain the mechanism (one long-lived connection per client, all streams on it) and give two fixes (L7/gRPC-aware LB, client-side balancing with re-resolution).
3. **Estimation.** A gateway fans out each incoming request to 6 internal services at 5,000 requests/s. Estimate the connection count and handshake rate over HTTP/1.1 (with a reasonable pool) versus HTTP/2. What does HTTP/2 save, and what new risk (shared-fate loss) does it add?
4. **Reasoning.** gRPC requires HTTP/2. Name the three HTTP/2 features gRPC depends on (multiplexing, trailers, binary framing) and, for each, what would break if gRPC tried to run over HTTP/1.1.

## Common misconceptions

- **"HTTP/2 eliminates head-of-line blocking."** It eliminates it at the HTTP layer and *moves it to the TCP layer* — one lost packet stalls all streams. HTTP/3 eliminates the TCP-layer one.
- **"HTTP/2 is strictly faster than HTTP/1.1."** Faster on clean links (measured 2.6×); can be slower on lossy links because of shared-fate TCP HOL blocking. It is a trade-off.
- **"HTTP/2 opens one connection."** Once warm, yes; a cold concurrent burst opens many before ALPN consolidates them.
- **"gRPC is its own protocol."** gRPC is HTTP/2 with a path convention, length-prefixed protobuf, and status trailers; its behavior (long-lived multiplexed connections, hard load balancing) is HTTP/2's behavior.
- **"Server push saves round trips."** It was deprecated for pushing redundant data; `103 Early Hints` replaced the useful part. Do not design around push.

## Interview perspective

HTTP/2 questions center on the trade-off: "why HTTP/2 over HTTP/1.1?" (multiplexing, one connection, HPACK — with numbers), and the follow-up that separates depth from buzzwords: "does it eliminate head-of-line blocking?" (no — moves it to TCP; explain; HTTP/3 fixes it). "Why does gRPC need HTTP/2?" (multiplexing, trailers, binary framing) and "why is gRPC load balancing hard?" (one connection, stream-level balancing) are common for Go/microservice roles. Strong answers know HTTP/2 is a trade-off with a real downside on lossy links, not a free upgrade.

## Solution to the prediction

HTTP/1.1: ~**200 connections** for 200 parallel requests (one per concurrent request; measured 199). HTTP/2: **1 connection** (measured 0 *new* after warm-up), all 200 multiplexed. HTTP/2 does **not eliminate** head-of-line blocking — it **moves it from the HTTP layer to the TCP layer**: the independent streams solve HTTP-layer HOL blocking, but they all ride one TCP connection, which is one ordered byte stream, so a single lost packet holds back every stream's bytes at once — worse than HTTP/1.1's independent per-connection streams under loss, and the reason HTTP/3 replaces TCP with QUIC.

## Summary

- HTTP/2 keeps HTTP semantics but changes the wire format to binary frames multiplexed as independent streams over one connection, giving the concurrency of many connections at the cost of one (measured: 0 new connections vs. 199, 2.6× faster on a clean link).
- HPACK compresses repetitive headers with a shared dynamic table; per-stream and per-connection flow control prevent one stream starving others (and can cap throughput if mis-sized).
- Server push was deployed and deprecated (redundant pushes); do not design around it.
- gRPC is HTTP/2 with a path convention, length-prefixed protobuf bodies, and status trailers; its long-lived multiplexed connections make L4 load balancing pin traffic to one backend (needs L7/client-side balancing).
- HTTP/2 moves head-of-line blocking from the HTTP layer to the TCP layer: one lost packet stalls all multiplexed streams, worse than HTTP/1.1 on lossy links — the reason HTTP/3/QUIC exists.

## Further reading

- [RFC 9113 (HTTP/2)](https://www.rfc-editor.org/rfc/rfc9113) and the HPACK spec [RFC 7541](https://www.rfc-editor.org/rfc/rfc7541) (specs). Streams, framing, flow control, and the header-compression table; the multiplexing and HOL-blocking behavior is defined here.
- [HTTP/2 in Action](https://www.manning.com/books/http2-in-action) — Barry Pollard (book). The clearest practitioner treatment of streams, HPACK, flow control, and the push deprecation, with the trade-offs spelled out.
- [gRPC over HTTP/2](https://github.com/grpc/grpc/blob/master/doc/PROTOCOL-HTTP2.md) — the gRPC documentation's "gRPC on HTTP/2" page (docs). The exact mapping of a gRPC call onto HTTP/2 frames and trailers; makes the "gRPC is HTTP/2 in a costume" point concrete.
