---
title: "03 · Networking"
description: The complete path of a request between two Go services — DNS, TCP, TLS, HTTP/1.1, HTTP/2, HTTP/3, connection management, proxies, load balancers, service discovery.
---

# 03 · Networking

<span class="status status--planned">planned</span> · Stage 1 · Size L · Prerequisites: [01](../01-engineering-foundations/index.md), [02](../02-operating-systems/index.md)

## Why this module exists

A Go service calls another with `http.Client{Timeout: 5 * time.Second}`. Under load, p99 climbs to exactly five seconds and errors say `context deadline exceeded`. Nobody can say whether the time went to DNS, to the TCP handshake, to a TLS handshake, to waiting for an idle connection in the pool, to the server's accept queue, to the server's handler, or to the response body. `ss` shows 30,000 sockets in `TIME_WAIT`. The load balancer's idle timeout is 60 seconds; the client's is 90.

The anchor question of this module is: **what actually happens when a Go service makes an HTTP request to another service?** By the end, you will be able to trace the whole path, name every timeout on it, and diagnose each of the ways it fails.

## You should be able to

- Trace, hop by hop, a request from `client.Do` to the server's handler and back: DNS resolution, connection reuse or dial, TCP handshake, TLS handshake, request framing, kernel buffers, accept queue, response, connection return to pool.
- Explain the TCP state machine, the three-way handshake, four-way teardown, `TIME_WAIT` and why it exists, RST vs. FIN, and half-open connections.
- Explain flow control (receive window) vs. congestion control (cwnd; slow start, CUBIC, BBR), retransmission and RTO, bandwidth-delay product, Nagle and delayed ACK, and head-of-line blocking.
- Explain why UDP exists, what QUIC adds on top of it, and when HTTP/3 matters.
- Explain DNS resolution (recursive, caching, TTLs, negative caching) and its failure modes; explain how Go resolves names and how DNS is used for service discovery.
- Explain the TLS 1.3 handshake, session resumption, what certificates prove, and the cost of TLS in latency and CPU; explain mTLS.
- Explain HTTP/1.1 framing (content-length, chunked), keep-alive, pipelining and why it failed; explain HTTP/2 streams, multiplexing, HPACK, flow control, and the TCP-level HOL problem it does not solve.
- Configure every `net/http` `Server` and `Transport` timeout and pool setting deliberately, and explain what each protects against.
- Explain what L4 and L7 load balancers and reverse proxies do to your connections, timeouts, and retries; explain connection draining and health checking.
- Compare DNS-based, registry-based, and sidecar service discovery, and client-side vs. server-side load balancing.
- Diagnose connection refused, connection reset, timeouts, ephemeral-port exhaustion, and connection storms with `ss`, `tcpdump`/Wireshark, and metrics.

## Planned chapters

1. **The path of a request** — the anchor trace, end to end, as a diagram and as a timeline with every timeout labeled. Revisited at the end of the module.
2. **IP, routing, MTU, NAT** — what the network layer promises (little) and what it does not; fragmentation and path MTU; NAT and its consequences for long-lived connections.
3. **TCP I: connections** — handshake, sequence numbers, state machine, teardown, `TIME_WAIT`, RST vs. FIN, half-open detection, keep-alive probes; observed with `ss` and `tcpdump`.
4. **TCP II: data flow** — receive window and flow control, congestion control (slow start, CUBIC, BBR), retransmission, loss, RTO, BDP, Nagle/delayed ACK interaction, HOL blocking.
5. **UDP and QUIC** — when to use UDP; what QUIC re-implements in user space and why; 0-RTT and its risks.
6. **DNS** — resolution path, caching and TTLs, negative caching, resolver behavior in Go (cgo vs. pure), DNS as service discovery, DNS failure modes in Kubernetes.
7. **TLS** — 1.2 vs. 1.3 handshakes, certificates and chains, resumption, ALPN, cost; TLS in Go; mTLS and certificate rotation basics (deepened in Module 19).
8. **HTTP/1.1 in depth** — framing, keep-alive, pipelining, chunked, header limits; `net/http` `Server` internals and every timeout; `Transport` internals: pooling, `MaxIdleConnsPerHost`, `IdleConnTimeout`, and the classic mistakes.
9. **HTTP/2** — streams, multiplexing, flow control, HPACK, priorities, server push (why it died), gRPC's mapping; the TCP HOL problem.
10. **HTTP/3** — what changes, what stays, when it matters for backend services.
11. **Connection management** — pools, keep-alive, idle timeouts on both sides, connection churn cost, ephemeral-port exhaustion, connection storms after restart, the load-balancer idle-timeout trap.
12. **Proxies and load balancers** — L4 vs. L7, what a proxy does to timeouts and retries, health checks, draining, sticky sessions, `PROXY` protocol, TLS termination.
13. **Service discovery** — DNS-based, registry-based, sidecar; client-side vs. server-side balancing; the consistency problem of discovery (bridge to Module 11).
14. **Diagnosing network problems** — the taxonomy of refused/reset/timeout, `ss`, `tcpdump`, Wireshark, and what metrics to emit.
15. **Checkpoint.**

## Projects

- **P1.1 — TCP server from `net.Conn`.** Accept loop, length-prefixed framing, read/write deadlines, connection limits, half-close handling, graceful shutdown; observed with `ss` and `tcpdump`. Tests inject slow clients, half-open connections, and RSTs.
- **P1.2 — HTTP/1.1 server on top of P1.1.** Request parsing, keep-alive, chunked encoding, header limits; compared against `net/http` on the same load; a write-up of what `net/http` does that yours does not, and why.
- **P1.3 — Connection pool.** Bounded, with a wait queue, idle reaping, health checks, and leak detection; sized from Little's Law and verified under load.

## Source expedition

`net/http` `Transport`: `getConn`, `dialConnFor`, the idle-connection pool, and how a request is written and a response read. Question to answer: "where exactly does a request wait when the pool is exhausted, and what timeout covers that wait?"

## Interview perspective

"Walk me through what happens when you make an HTTP request" is a standard probe at strong companies; the difference between a mid-level and a senior answer is whether the candidate names the connection pool, the timeouts, and the failure modes without prompting. Also common: "why do you see `TIME_WAIT`?", "how would you find a connection leak?", "what does HTTP/2 give you and what does it not?".

## Checkpoint

Theme: a client whose p99 sits exactly at its timeout under load, with `ss` output, transport settings, and load-balancer configuration provided. Find where the time goes, explain the mechanism, fix the configuration, and state which metric would have revealed it.
