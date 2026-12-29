---
title: "HTTP/3"
description: What HTTP/3 changes (the transport, not the semantics), what it keeps, why it removes the TCP head-of-line blocking HTTP/2 could not, and when it actually matters for a backend service versus when it is an edge concern.
---

# HTTP/3

A frontend team migrates their edge to HTTP/3 and sees real p99 improvements for mobile users on flaky networks. The backend team, seeing the win, proposes moving all internal service-to-service traffic to HTTP/3 too — and a skeptical engineer asks the question this chapter answers: *does HTTP/3 help on a clean, low-latency link between two datacenters you control, or is it solving a problem your internal network does not have?*

HTTP/3 is short to explain because it is HTTP/2's semantics and multiplexing model over a different transport (QUIC, Chapter 5) instead of TCP. Chapters 5 and 9 already did the hard work: Chapter 5 built QUIC, Chapter 9 built HTTP/2's streams and named the TCP head-of-line blocking they could not escape. This chapter connects them and, more usefully for a backend engineer, draws the line between where HTTP/3 is a genuine win (the edge, mobile, lossy paths) and where it is a CPU cost for a problem you do not have (clean internal links).

:::tip[Predict first]
HTTP/3 keeps HTTP's semantics and HTTP/2's multiplexing but replaces the transport. Name the one problem from Chapter 9 that this replacement fixes, and the mechanism (from Chapter 5) that fixes it. Then decide: for two services on a clean 1 ms-RTT link inside one datacenter with near-zero packet loss, does HTTP/3 help — and if not, why did anyone build it?
:::

## What changes, what stays

HTTP/3 = **HTTP semantics** (unchanged: methods, status codes, headers) + **HTTP/2's multiplexing model** (many concurrent streams, one connection, header compression) + **QUIC** as the transport instead of TCP+TLS. The layering:

| Layer | HTTP/2 | HTTP/3 |
|---|---|---|
| Semantics | HTTP (methods, headers, status) | HTTP (same) |
| Multiplexing | HTTP/2 streams over one TCP connection | QUIC streams |
| Header compression | HPACK | QPACK (HPACK adapted for out-of-order streams) |
| Reliability, ordering, congestion control | TCP | QUIC (in user space, Chapter 5) |
| Encryption | TLS 1.3 over TCP (separate handshake) | TLS 1.3 integrated into QUIC (one handshake) |
| Transport packets | TCP segments | QUIC over UDP |

So almost everything a developer touches is the same; the change is entirely below the HTTP layer, in the transport. The one adaptation at the HTTP layer is **QPACK** (HPACK could not work unchanged because QUIC delivers streams out of order, and HPACK's dynamic table assumed ordered delivery — QPACK reworks the table synchronization to tolerate reordering).

## The one problem it fixes: transport HOL blocking

Chapter 9 ended on the trap: HTTP/2 multiplexes independent streams, but they all ride one TCP connection, which is one ordered byte stream, so a single lost packet holds back *every* stream's bytes at once — HTTP/2 moved head-of-line blocking from the HTTP layer to the TCP layer. QUIC's streams are independent *at the transport layer* (Chapter 5): a lost packet blocks only the stream whose bytes it carried; the other streams deliver unimpeded. HTTP/3 inherits this directly — **it removes the TCP-layer head-of-line blocking that HTTP/2 could not**, because there is no single TCP ordered stream underneath, just QUIC's independent streams over UDP datagrams.

That is the whole technical payoff, and it is real but *conditional*: HOL blocking only hurts when there is loss. On a link with near-zero loss, TCP never holds anything back, so HTTP/2 and HTTP/3 behave identically for the multiplexing case — and HTTP/3 costs more CPU (Chapter 5: user-space QUIC processes and encrypts every packet in application code). HTTP/3's win scales with the loss and latency of the path: negligible on a clean 1 ms link, large on a lossy 100 ms mobile path.

HTTP/3 also inherits QUIC's other properties from Chapter 5: the **integrated 1-RTT handshake** (TCP+TLS's 2-RTT collapses to QUIC's 1-RTT, with 0-RTT on resumption), which matters most on high-RTT paths where round trips dominate; and **connection migration** (a connection identified by connection ID survives an IP change), which matters for mobile clients moving between networks and not at all for a fixed server-to-server link.

## When HTTP/3 matters — and when it does not

This is the part a backend engineer needs, and the answer to the prediction's second half. HTTP/3's benefits are exactly matched to the *edge* — the path between a server and a diverse population of clients on networks you do not control:

- **Lossy paths** (mobile, Wi-Fi, congested last-mile): transport HOL blocking is removed, and QUIC's congestion control copes better with random loss — the frontend team's mobile p99 win.
- **High-RTT paths**: the 1-RTT (or 0-RTT) handshake saves round trips that dominate on distant or mobile clients.
- **Clients that change networks**: connection migration keeps the connection alive across a Wi-Fi-to-cellular switch.

And its costs are exactly the ones that dominate on an *internal* link:

- **CPU**: user-space QUIC costs more CPU than kernel TCP for the same throughput (Chapter 5); on a clean internal link where you are moving a lot of bytes between machines you control, that CPU is a real cost for a HOL-blocking benefit you do not need (because there is no loss to block on).
- **Maturity and operability**: TCP tooling (`tcpdump` readable, `ss` state, decades of kernel tuning) is mature; QUIC's encrypted headers make it harder to inspect (Chapter 5), the Go standard library does not implement it (you need a library), and the operational experience is thinner.

So the honest guidance, which is a genuine Module 20-style decision rather than an upgrade: **HTTP/3 at the edge, TCP/HTTP2 (or HTTP/1.1) internally**, is the common and defensible posture, and it is what most large deployments do. HTTP/3 is not a strictly-better HTTP/2; it is a transport optimized for adverse, uncontrolled paths, and a clean internal datacenter link is the opposite of that. The skeptical engineer in the opening is right: on a 1 ms-RTT, near-zero-loss internal link, HTTP/3 offers close to nothing and costs CPU — and the reason anyone built it is the *edge*, where the loss, latency, and mobility it targets are the norm.

## HTTP/3 in Go

As noted in Chapter 5, Go's standard `net/http` speaks HTTP/1.1 and HTTP/2 built in; **HTTP/3 requires a library** (`golang.org/x/net/http3`, or the third-party `quic-go`) as of Go 1.26 (**[Implementation detail]**; standard-library QUIC is in progress). So HTTP/3 is not the free default that HTTP/2 is — adopting it is an explicit dependency and operational choice, which reinforces that it is a deliberate decision for specific paths, not a default to reach for.

## What breaks this design

- **Adopting HTTP/3 internally for its own sake** — CPU cost with no HOL-blocking benefit on a clean link; measure the path's loss and RTT before deciding.
- **UDP blocked or throttled** — some networks block or rate-limit UDP (and thus QUIC); HTTP/3 needs a working HTTP/2-over-TCP fallback, so you cannot drop TCP support.
- **Thinner tooling** — encrypted headers and no built-in Go support make debugging harder than TCP; factor the operability cost in.
- **QPACK stalls** — QPACK's table synchronization can itself introduce head-of-line-like stalls if misconfigured; the fix is well-understood but it is not literally free of ordering concerns.

## Experiment

HTTP/3 needs a QUIC library and a server that speaks it, so this chapter's experiment is observational and comparative rather than a Go program (the QUIC mechanics were measured indirectly via UDP in Chapter 5, and the multiplexing via HTTP/2 in Chapter 9):

```bash
# if you have curl built with HTTP/3 (curl --version shows HTTP3):
curl --http3 -w 'connect=%{time_connect} appconnect=%{time_appconnect} ttfb=%{time_starttransfer}\n' -o /dev/null -s https://cloudflare.com/
curl --http2 -w 'connect=%{time_connect} appconnect=%{time_appconnect} ttfb=%{time_starttransfer}\n' -o /dev/null -s https://cloudflare.com/
```

Predict, then look:

1. Compare the `appconnect` (TLS/QUIC handshake complete) times for `--http3` and `--http2` to the same host. HTTP/3's should be lower by roughly one RTT (integrated handshake). Is it? On a low-RTT path to a nearby host, is the difference visible?
2. Re-run both from a network with loss (a mobile hotspot, or `tc netem loss` on a Linux router you control). Does HTTP/3's advantage grow? This is the transport-HOL-blocking benefit appearing exactly where the path is adverse.
3. Reason (no experiment): for your own internal service-to-service calls, estimate the path's RTT and loss. Given those numbers and Chapter 5's CPU cost, would HTTP/3 help? Write the one-paragraph decision.

## Exercises

1. **Reasoning.** Explain precisely why HTTP/3 beats HTTP/2 on a lossy link but not on a clean one, using the transport-HOL-blocking mechanism. What single measurable property of the path determines the size of the benefit?
2. **Design.** You run a public API with a global mobile client base and an internal microservice mesh. Recommend a transport for each (edge and internal), justify each with the path characteristics, and state what fallback the edge needs. This is a Module 20 decision-catalog entry in miniature.
3. **Reasoning.** HTTP/3 is in user space and not in Go's standard library. Connect this to Chapter 5's ossification and deployability argument: why is a user-space, library-provided transport both the reason HTTP/3 could ship quickly and a reason it is a deliberate adoption choice rather than a default?
4. **Estimation.** A mobile client on a 150 ms-RTT, 3%-loss path makes a page load of 30 small resources. Estimate the head-of-line-blocking cost over HTTP/2 (one lost packet stalls all streams; ~3% of packets lost) versus HTTP/3 (per-stream). You do not need precision — show why the effect is large.

## Common misconceptions

- **"HTTP/3 is the next version, so it's better everywhere."** It is a transport optimized for adverse paths; on a clean internal link it costs CPU for a benefit (HOL-blocking removal) that only manifests under loss.
- **"HTTP/3 changes how I write handlers."** It changes the transport, not the semantics; handlers and headers are the same. The change is entirely below the HTTP layer, plus QPACK.
- **"HTTP/3 eliminates head-of-line blocking that HTTP/2 has."** Yes — the *transport-layer* (TCP) one, via QUIC's independent streams. That is its central technical benefit.
- **"We should move all traffic to HTTP/3."** Common and defensible posture is HTTP/3 at the edge, TCP/HTTP2 internally; the internal link lacks the loss/latency/mobility HTTP/3 targets.
- **"Go supports HTTP/3 out of the box."** Not in the standard library as of 1.26; it needs a library, making adoption an explicit choice.

## Interview perspective

HTTP/3 questions test whether you understand it as a transport change with conditional benefits, not a free upgrade: "what does HTTP/3 change and why?" (transport, HOL blocking, handshake — all from Chapters 5 and 9), and the discriminating follow-up "would you use it between two internal services?" (usually no — no loss to block on, CPU cost; edge yes, internal no). Strong answers tie the benefit to path loss and RTT and treat it as a decision, matching the Module 20 posture.

## Solution to the prediction

HTTP/3 fixes **transport-layer (TCP) head-of-line blocking** — the problem HTTP/2 moved from the HTTP layer to the TCP layer (Chapter 9) — using **QUIC's independent streams** (Chapter 5), where a lost packet blocks only its own stream rather than all of them. For two services on a clean 1 ms-RTT, near-zero-loss internal link, HTTP/3 helps essentially **not at all**: with no loss there is no HOL blocking to remove, and with 1 ms RTT the handshake saving is negligible, while QUIC's user-space CPU cost is real. It was built for the **edge** — lossy, high-latency, mobile paths between servers and uncontrolled clients — where exactly those problems are the norm.

## Summary

- HTTP/3 = HTTP semantics + HTTP/2's multiplexing model + QUIC transport (Chapter 5) instead of TCP+TLS; the only HTTP-layer change is QPACK (HPACK adapted for out-of-order delivery).
- Its central benefit is removing the transport-layer (TCP) head-of-line blocking HTTP/2 could not escape, via QUIC's independent streams — a benefit that scales with the path's loss and latency and is near-zero on clean links.
- It also inherits QUIC's integrated 1-RTT (0-RTT resumed) handshake and connection migration — both edge/mobile benefits, irrelevant on fixed internal links.
- The cost is CPU (user-space QUIC), thinner tooling, encrypted headers, no Go standard-library support, and a required TCP fallback where UDP is blocked.
- The defensible posture is HTTP/3 at the edge, TCP/HTTP2 internally; it is a deliberate decision matched to adverse paths, not a strict upgrade.

## Further reading

- [RFC 9114 (HTTP/3)](https://www.rfc-editor.org/rfc/rfc9114) and [RFC 9204 (QPACK)](https://www.rfc-editor.org/rfc/rfc9204) (specs). The mapping of HTTP onto QUIC and the header-compression adaptation for out-of-order streams.
- [HTTP/3 explained](https://http3-explained.haxx.se/) — Daniel Stenberg (book, free online). The practitioner narrative including the fallback, tooling, and CPU realities, and honest guidance on where HTTP/3 helps.
- [Comparing HTTP/3 vs. HTTP/2 performance](https://blog.cloudflare.com/http-3-vs-http-2/) and similar measurement studies from Cloudflare/Fastly engineering blogs (blogs). Real measurements of where HTTP/3 wins (lossy, mobile) and where it does not — the evidence behind this chapter's edge-vs-internal guidance.
