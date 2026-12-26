---
title: "03 · Networking"
description: The complete path of a request from a Go service to another and back — DNS, TCP, TLS, HTTP/1.1, HTTP/2, HTTP/3, connection pooling, proxies, service discovery — every claim measured, and three projects built from net.Conn upward.
---

# 03 · Networking

<span class="status status--draft">draft</span> · Stage 1 · Size L · Prerequisites: [01](../01-engineering-foundations/index.md), [02](../02-operating-systems/index.md)

## Why this module exists

A Go service calls another with `http.Client{Timeout: 5 * time.Second}`. Under load, p99 climbs to exactly five seconds and the errors say `context deadline exceeded`. Nobody can say whether the time went to DNS, to the TCP handshake, to a TLS handshake, to waiting for an idle connection in the pool, to the server's accept queue, to the handler, or to reading the response body. `ss` shows 24,000 sockets in `TIME_WAIT`. The load balancer's idle timeout is 60 seconds; the client's is 90.

The anchor question of this module is: **what actually happens when a Go service makes an HTTP request to another service?** By the end you can trace the whole path, name every timeout on it, compute what the transport can carry, and diagnose each of the ways it fails. Module 02 gave you the kernel side of a socket — the accept queue, `TIME_WAIT`, `epoll`, the options Go sets; this module is what travels over it and how Go drives it. Every number in the chapters was measured in the Linux lab container (Docker Desktop's WSL2 VM, kernel 6.18, 16 vCPUs, Go 1.26), most of them with `tc netem` shaping loopback to produce realistic latency and loss.

## You should be able to

- Trace, hop by hop, a request from `client.Do` to the handler and back — pool lookup, DNS, TCP handshake, TLS handshake, write, first byte, body, return to pool — and name every timeout that bounds each stage, including which ones are aggregates and which attribute time to a stage.
- Explain what IP promises (best-effort, unordered, unchecked) and what follows: why a PMTUD black hole hangs large transfers while small ones work, and why NAT silently kills idle connections.
- Explain the TCP handshake, the state machine, and the four ways a connection ends; read a capture and distinguish FIN from RST; explain why `CLOSE_WAIT` is always your own bug and `TIME_WAIT` is the closer's cost; explain why a successful `Write` proves nothing about the peer.
- Compute throughput as `min(rwnd, cwnd)/RTT`, apply the bandwidth-delay product, read `ss -ti`'s `cwnd`/`rwnd_limited`/`retrans`, explain why 1% loss at 50 ms RTT collapses throughput ~100×, and recognize Nagle + delayed ACK costing ~40 ms per write-write-read round.
- Explain what UDP omits and therefore what you must build; explain how QUIC rebuilds TCP's machinery in user space to remove transport head-of-line blocking and collapse the handshake, and when that is worth its CPU.
- Explain DNS resolution and TTLs, why Go's `net` package does not cache (every lookup is a round trip), how the resolver is chosen, and why `ndots:5` turns one Kubernetes name into up to eight queries.
- Explain TLS's cost in round trips and CPU, why TLS 1.3 resumption saves CPU but *not* a round trip, what a certificate proves and how verification fails (chain, expiry, hostname, `InsecureSkipVerify`), and what mTLS requires operationally.
- Explain HTTP/1.1 framing (`Content-Length`, chunked, close-delimited) and why close-delimited cannot distinguish truncation from success; know `net/http`'s dangerous defaults (no server timeouts; `MaxIdleConnsPerHost = 2`).
- Explain HTTP/2 multiplexing, HPACK, and flow control; explain that it *moves* head-of-line blocking from HTTP to TCP rather than solving it; explain gRPC as HTTP/2 with a convention and why that makes L4 load balancing fail.
- Size a connection pool from Little's Law; diagnose the `MaxIdleConnsPerHost` trap and the idle-timeout mismatch (silent churn, and the race that fails non-retryable POSTs); prevent connection storms.
- Explain what a proxy does to your timeouts, retries, client IP, TLS, and streaming; order timeouts so they decrease inward; explain why draining must begin before the process stops accepting.
- Explain discovery as an eventually-consistent cached view and a failure detector, and why connection lifetime — not TTL — usually dominates the propagation window.
- Classify any connection failure (refused / reset / dial timeout / post-connect timeout) by what it rules out and whether a retry is safe, and reach for `ss`, `nstat`, `httptrace`, and `tcpdump` in the order that narrows fastest.

## Chapters

1. [The path of a request](./01-path-of-a-request.md) — the anchor trace with `httptrace`, fresh vs. reused, and the complete timeout table the module fills in.
2. [IP, routing, MTU, and NAT](./02-ip-routing-mtu-nat.md) — what the network layer promises; the PMTUD black hole; NAT's idle-timeout death and connection limits.
3. [TCP I: connections](./03-tcp-connections.md) — handshake and SYN options, the state machine, the four endings, `CLOSE_WAIT`/`TIME_WAIT`, half-open, keep-alive — read off a real capture.
4. [TCP II: data flow](./04-tcp-data-flow.md) — windows and BDP, slow start, CUBIC vs. BBR, loss collapse at high RTT, retransmission and RTO, Nagle's 40 ms trap, head-of-line blocking.
5. [UDP and QUIC](./05-udp-and-quic.md) — what UDP omits and makes you build; how QUIC rebuilds it in user space, and why that is where it lives.
6. [DNS](./06-dns.md) — the resolution path, Go's non-caching resolver, resolver selection, DNS as service discovery, the `ndots` storm.
7. [TLS](./07-tls.md) — handshake round trips and CPU, resumption's real benefit, certificates and verification failures, ALPN, mTLS and rotation.
8. [HTTP/1.1 in depth](./08-http1.md) — framing, keep-alive and dead pipelining, `net/http`'s `Server` timeouts and `Transport` pool defaults.
9. [HTTP/2](./09-http2.md) — streams and multiplexing, HPACK, flow control, dead server push, gRPC as HTTP/2, and the TCP HOL blocking it moves.
10. [HTTP/3](./10-http3.md) — what changes and what stays; removing transport HOL blocking; the edge-versus-internal decision.
11. [Connection management](./11-connection-management.md) — the pool that decides most of your latency: the default trap, Little's Law sizing, the idle-timeout mismatch, connection storms, the reuse-rate metric.
12. [Proxies and load balancers](./12-proxies-and-load-balancers.md) — L4 vs. L7, the gRPC balancing problem, the timeout stack and orphaned work, health checks and draining.
13. [Service discovery](./13-service-discovery.md) — DNS, registries, sidecars; client- vs. server-side balancing; the propagation window and discovery as a failure detector.
14. [Diagnosing network problems](./14-diagnosing.md) — the refused/reset/timeout taxonomy, the tool order, reading a capture, what to export, and the signature table.
15. [Project P1.1 · TCP server](./15-project-tcp-server.md)
16. [Project P1.2 · HTTP/1.1 server](./16-project-http-server.md)
17. [Project P1.3 · Connection pool](./17-project-connection-pool.md)
18. [Checkpoint](./18-checkpoint.md) — six incidents: p99 at the timeout, 40 Mbps on a 10 Gbps link, POSTs failing after idle, 504s the backend never logged, replicas that get no traffic, and reading a capture.
19. [Grand checkpoint · Stage 1](./19-grand-checkpoint-stage-1.md) — one incident across Modules 01 to 03: a service that fails an hour after every start. For the end of the stage, after the projects.

## Projects

Three projects, built in order, each specified in full on its own page (the six questions, a guarantees table verified by named tests, milestones, and required measurements):

- **[P1.1 · TCP server](./15-project-tcp-server.md)** (`projects/tcpserver`) — an accept loop with backoff, length-prefixed framing with `io.ReadFull`, three deadlines, a connection cap, and graceful shutdown; broken on purpose with partial reads, half-close, RST, slow readers, and saturation.
- **[P1.2 · HTTP/1.1 server](./16-project-http-server.md)** (`projects/httpserver`) — framing, keep-alive, chunked encoding, header limits, and the four timeouts on top of P1.1 — then compared against `net/http`, with "what the standard library does that mine does not, and why" as the deliverable.
- **[P1.3 · Connection pool](./17-project-connection-pool.md)** (`projects/connpool`) — bounded, with a fair wait queue, idle reaping, max lifetime, health checks, cancellation, and leak detection; sized with Little's Law and proven under a chaos test.

## Experiments

Under `projects/labs/03-networking/`, run in WSL2 or the lab container (`projects/labs/linux`, which carries `tcpdump`, `dig`, `openssl`, and `iptables`). Several need `--cap-add NET_ADMIN` for `tc netem`:

| Experiment | Chapter | Shows |
|---|---|---|
| `httptrace` | 1 | fresh request 8.8 ms (TLS ~3.8 ms of it) vs. reused 4.2 ms — reuse deletes the handshake |
| `handshake` | 3 | SYN/SYN-ACK/ACK, graceful FIN exchange both ways, and an abortive RST, under `tcpdump` |
| `xfer` | 4 | window/RTT: 64 KiB → 1.3 MB/s, 128 KiB → 2.6 MB/s, autotuned 3.1 MB → 61 MB/s at 50 ms RTT; 1% loss → ~100× collapse |
| `nagle` | 4 | 11 ms/round with `TCP_NODELAY`, 61.9 ms without — the delayed-ACK penalty |
| `failures` | 3, 14 | refused (1 ms, errno 111), reset (errno 104), dial timeout (6 s, 5 SYN retries), post-connect timeout |
| `dnslookup` | 6 | 104 ms cold, 3–6 ms warm, never 0 — Go does not cache; resolver decision via `GODEBUG` |
| `tlsbench` | 7 | full 3.07 ms vs. resumed 2.68 ms on loopback; both ~104 ms at 50 ms RTT (resumption saves CPU, not an RTT) |
| `timeouts` | 8 | every `Server` and `Transport` timeout fired on purpose, with the error each produces |
| `pooltrap` | 8, 11 | `MaxIdleConnsPerHost` 2 → 630 dials for 2,000 requests; 50 → 50 dials |
| `idletrap` | 11 | mismatched idle timeouts: 4 requests, 4 dials, **no errors** — silent churn, and why POSTs are the exception |
| `grandlab` | 19 | the Stage 1 incident, 75 times faster than in the story. **Spoiler:** open it only when the grand checkpoint says so |
| `h2` | 9 | HTTP/1.1 199 connections / 249 ms vs. HTTP/2 0 new connections / 96 ms for 600 requests |

## Source expedition

`net/http`'s `Transport` and `Server`: the pool's `getConn`/`queueForIdleConn` path and the `Server`'s timeout fields and `tempDelay` accept backoff. The question to answer: *where exactly does a request wait when the pool is exhausted, and which timeout covers that wait?* P1.2's deliverable is a second, deeper pass over `Server`.

## Interview perspective

"Walk me through what happens when you make an HTTP request" is a standard probe, and the difference between a mid-level and a senior answer is whether the pool, the timeouts, and the failure modes appear without prompting. The module's other staples: why `TIME_WAIT`/`CLOSE_WAIT` accumulate, why throughput is `window/RTT`, what TLS actually costs, whether HTTP/2 eliminates head-of-line blocking (it does not), why one gRPC replica gets all the traffic, and which connection errors are safe to retry.

## Checkpoint

[Six incidents, about three hours](./18-checkpoint.md): attempt first, then compare. Strong on four or more: proceed to [Module 04](../04-go-runtime/index.md).

This module also ends Stage 1. When P1.1 to P1.3 are done, attempt the [Stage 1 grand checkpoint](./19-grand-checkpoint-stage-1.md), about three hours, cold. It is part of the evidence for [milestone M1](../00-orientation/04-milestones.md), and Module 04 does not have to wait for it.
