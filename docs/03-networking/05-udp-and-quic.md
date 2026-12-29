---
title: "UDP and QUIC"
description: What UDP gives you (a thin wrapper over IP) and what it makes you build yourself; and how QUIC rebuilds TCP's reliability, congestion control, and TLS in user space over UDP to solve head-of-line blocking and handshake latency.
---

# UDP and QUIC

A team builds a metrics pipeline on UDP because "it's faster than TCP" and loses 3% of metrics under load with no idea which 3% or why. A different team can't understand why HTTP/3 — which runs over UDP — is *not* slower than HTTP/2, given that "UDP is unreliable". A third wonders why QUIC, a transport protocol, ships inside every major browser rather than in the kernel.

Chapter 4 was TCP's reliability machinery. This chapter is the two protocols that do *not* use it: UDP, which hands you IP's raw unreliability with almost nothing added, and QUIC, which rebuilds all of TCP's machinery — plus TLS — in user space over UDP, to fix two things TCP cannot. The point is not to make you a QUIC implementer; it is to know what UDP actually costs you, why QUIC exists, and when either is the right choice for a backend service.

:::tip[Predict first]
UDP is described as "unreliable and unordered". List everything TCP gives you (Chapters 3–4) that UDP does *not* — aim for six things. Then: QUIC runs over UDP, which has none of those. So how does HTTP/3 over QUIC end up as reliable and ordered as HTTP/2 over TCP — where does the machinery live? And why is that machinery in user space rather than the kernel?
:::

## UDP: IP with ports

The User Datagram Protocol adds almost nothing to IP (Chapter 2): a source port, a destination port, a length, and a checksum. That is the entire header — 8 bytes. A `sendto` becomes one IP packet; a `recvfrom` returns one packet or blocks. What UDP gives you over raw IP is *ports* (so many services can share a host) and an *optional payload checksum*. What it does **not** give you is everything from Chapters 3 and 4:

- **No reliability** — a dropped datagram is gone, and you are not told.
- **No ordering** — datagrams arrive in whatever order IP delivers them.
- **No de-duplication** — a datagram may arrive twice.
- **No connection** — no handshake, no state; `sendto` any address any time.
- **No flow control** — a fast sender overruns a slow receiver's buffer and the kernel drops the overflow, silently.
- **No congestion control** — UDP does not back off when the network is congested; it will happily push a link into collapse, which is why unmanaged UDP is a bad citizen and why routers sometimes rate-limit or drop it preferentially.
- **A size limit** — a UDP payload larger than the path MTU (Chapter 2) is fragmented or dropped; practical UDP messages stay under ~1400 bytes to avoid fragmentation, and larger "messages" must be chunked by the application.

So "UDP is faster than TCP" is true only in the sense that it does less — and everything it does not do, *you* must do, or do without. The metrics-pipeline incident is exactly this: under load the receiver's socket buffer fills, the kernel drops the overflow, and 3% of metrics vanish with no error and no record of which — because the team took UDP's speed and did not build the reliability they also needed. `ss -uanp` shows UDP sockets and their receive-queue backlog; a growing UDP `Recv-Q` is packets about to be dropped, and the drop counter is in `/proc/net/udp` (the `drops` column) and `netstat -su`.

## When UDP is the right choice

UDP is right when the application's needs match what UDP does and does not provide, and building TCP's guarantees on top would be waste or worse:

- **Loss is acceptable or better than delay.** Real-time media (voice, video, games): a late packet is useless, so retransmitting it (TCP's reflex) makes things *worse* — better to drop it and move on. Metrics and logs where sampling loss is tolerable and volume is huge (statsd's fire-and-forget UDP is a deliberate choice — but with an explicit acceptance that some samples are lost).
- **Request-response that fits in one packet, with the application handling retries.** DNS (Chapter 6) is the canonical case: a query and a reply, each one small packet, over UDP, and the resolver retries on timeout. The handshake TCP would add is pure overhead for a single exchange.
- **You are building your own transport.** QUIC (below), custom protocols, multicast, NAT-traversal for peer-to-peer — all need the raw datagram UDP provides and build their own reliability.

UDP is the *wrong* choice when you find yourself adding acknowledgements, sequence numbers, retransmission, and congestion control on top of it — at which point you have reimplemented TCP, badly, and should have used TCP (or QUIC). The honest test: if your protocol needs ordered, reliable delivery, UDP is a foundation to build a transport on, not a shortcut to skip one.

## QUIC: TCP's machinery, in user space, over UDP

QUIC is a full transport protocol — reliable, ordered, congestion-controlled, encrypted — built *on top of UDP*, standardized as RFC 9000 in 2021, and the transport under HTTP/3 (Chapter 10). It looks paradoxical (reliability over unreliable UDP) until you see that QUIC simply *reimplements* Chapters 3–4's machinery — acknowledgements, sequence numbers, retransmission, flow control, congestion control (CUBIC, BBR, the same algorithms) — in user-space code, using UDP only as a way to get datagrams to and from a port. Everything TCP does, QUIC does; it just does it somewhere else and fixes two things it could not fix inside TCP.

**Fix 1: head-of-line blocking across streams.** TCP is one ordered byte stream, so a single lost packet HOL-blocks everything behind it, including logically independent data multiplexed over the connection (Chapter 4). HTTP/2 multiplexes many requests over one TCP connection and inherits this: one lost packet stalls *all* the requests. QUIC has **independent streams** as a first-class concept — a lost packet blocks only the stream whose bytes it carried; the others deliver unimpeded. This is the central reason HTTP/3 exists, and it matters most exactly where TCP hurts most: high-loss, high-latency paths (Chapter 4's `1/√loss` collapse), where TCP's HOL blocking multiplies one stream's loss across all of them.

**Fix 2: handshake latency.** TCP and TLS are separate handshakes stacked — TCP's 1 RTT, then TLS 1.3's 1 RTT, so 2 RTT before the first request byte (Chapter 1's trace, and the tlsbench measurement in Chapter 7). QUIC **integrates the transport and cryptographic handshakes into one**: a new QUIC connection is **1 RTT** to first data, and a *resumed* one is **0 RTT** — the client sends application data in its very first packet, using keys cached from the previous connection. On a cross-region path (80 ms RTT) that is the difference between 160 ms and 0 ms of setup before the request even goes out. TLS is not optional in QUIC — it is built in, always on, which also means QUIC connections are always encrypted.

**Connection migration.** Because a QUIC connection is identified by a **connection ID** in the packets rather than by the four-tuple (source IP, source port, dest IP, dest port) that identifies a TCP connection, a QUIC connection can *survive a change of IP address* — a phone moving from Wi-Fi to cellular keeps its connection instead of tearing down and re-handshaking. Less relevant for server-to-server backends; very relevant for mobile clients, and part of why QUIC came from a company that serves a lot of phones.

## Why QUIC is in user space

The question in the prediction, and a genuinely instructive one. QUIC lives in user-space libraries (in the browser, in Go's `golang.org/x/net/quic` and the `quic-go` library, in `ngtcp2`) rather than in the kernel, and this is a deliberate design choice with real trade-offs:

- **Deployability.** TCP changes must ship in the kernel, which means waiting years for every OS on every client to update — TCP Fast Open and even basic congestion-control improvements took a decade to become usable because of this. A user-space protocol ships with the application; QUIC could iterate rapidly precisely because a browser update, not a kernel update, deploys a new version. This "ossification" of TCP — middleboxes and kernels frozen around its exact wire format — is the deeper reason QUIC also *encrypts almost its entire packet*, including most of the header: so that middleboxes cannot inspect it, cannot come to depend on its format, and cannot ossify it the way they ossified TCP.
- **The cost: CPU.** A kernel-space, hardware-offloaded TCP stack is highly optimized; QUIC in user space processes every packet in application code, with a syscall (`recvmsg`/`sendmsg`) per packet or batch and encryption on every packet. Early QUIC implementations used 2–3× the CPU of TCP for the same throughput; `sendmmsg`/`recvmmsg` batching, UDP segmentation offload (GSO/GRO), and kernel support have narrowed but not closed the gap. For a backend service moving bulk data between two datacenters you control, QUIC's fixes (client mobility, cross-stream HOL) may buy nothing while the CPU cost is real — which is why **backend-to-backend traffic is often still TCP/HTTP2 while edge-to-client traffic moves to QUIC/HTTP3**.

## QUIC and HTTP/3 in Go

Go's standard `net/http` does not implement HTTP/3 or QUIC in the standard library as of Go 1.26 (**[Implementation detail]** — HTTP/1.1 and HTTP/2 are built in; HTTP/3 support lives in the third-party `quic-go` and in `golang.org/x/net/http3` with `golang.org/x/net/quic`, whose documentation still said "not ready for production usage" in December 2026). So a Go backend that wants to *serve* or *call* HTTP/3 today reaches for a library, and a Go backend that does nothing special speaks HTTP/1.1 and HTTP/2 (Chapters 8–9). This is worth knowing before designing around HTTP/3: it is not the free default in Go that HTTP/2 is.

## What breaks this design

- **Unmanaged UDP under load** — no flow or congestion control means silent drops at the receiver's buffer and bad network citizenship; the metrics-pipeline incident. Bound send rate, size the receive buffer, and accept (and measure) the loss.
- **UDP messages over the MTU** — fragmentation or silent drops; keep datagrams under ~1400 bytes or chunk in the application.
- **QUIC's CPU cost** — for backend-to-backend bulk transfer QUIC can cost more CPU than TCP for no benefit; measure before adopting.
- **UDP blocked or throttled** — some networks and firewalls block or rate-limit UDP (and thus QUIC); HTTP/3 clients fall back to HTTP/2 over TCP, so a QUIC deployment needs a working TCP fallback and is not a place to drop TCP support.
- **QUIC ossification, eventually** — the thing QUIC did to escape TCP's ossification (encrypt the header) could itself ossify as middleboxes learn its patterns; the design bet is that encryption prevents it.

## Experiment

QUIC needs a library and HTTP/3 needs a server that speaks it, so this chapter's experiment is UDP loss under load, using the tools directly (a full Go QUIC experiment is left for the interested reader with `quic-go`):

```bash
# lab container (apt-get update && apt-get install -y pv)
# a UDP sink that reads slowly, and a fast sender, to force buffer-drop:
# terminal 1: nc -u -l 9100 | pv -L 10k > /dev/null      # slow reader (10 KB/s)
# terminal 2: yes | head -c 10000000 | nc -u 127.0.0.1 9100   # fast sender
ss -uanp                          # UDP sockets and their Recv-Q backlog
cat /proc/net/udp                 # the drops column (last field) climbing
netstat -su | grep -i 'packet receive errors\|receive buffer errors'
```

Predict, then look:

1. While the fast sender runs into the slow reader, watch the UDP `Recv-Q` in `ss -uanp` and the drops in `/proc/net/udp`. There is no flow control — where do the bytes go when the buffer is full, and is either side told?
2. Send a single UDP datagram larger than the interface MTU (a 2000-byte payload on a 1500 MTU link). Does it arrive? What does `tcpdump` show (fragments), and what happens if one fragment is lost?
3. If you have `curl` built with HTTP/3 (`curl --http3`), fetch an HTTP/3 site and compare the connection setup (`curl -w` timing) with `--http2` to the same site. Where did the round trip go?

## Exercises

1. **Design.** You are designing a metrics ingestion path (Module 22's project) that must handle 1M samples/s and can tolerate ~0.1% sample loss. Argue for UDP or TCP, and if UDP, list exactly what you must build or configure (receive-buffer sizing, send-rate limiting, loss measurement) so the loss stays at 0.1% and is *known*, not silent.
2. **Reasoning.** Explain, using HOL blocking and the handshake integration, the two situations where HTTP/3 measurably beats HTTP/2 and the one situation (backend-to-backend on a clean low-latency link) where it does not. What would you measure to decide?
3. **Reasoning.** QUIC encrypts its packet headers. Give the design reason (ossification) and one operational consequence for a backend team (what network-level debugging and middlebox behavior it changes).
4. **Estimation.** A voice application sends a 20 ms audio frame every 20 ms as one UDP datagram (~160 bytes) over a 120 ms-RTT path with 2% loss. Why is UDP correct here rather than TCP, and what does the application do about the 2% (hint: not retransmit)?

## Common misconceptions

- **"UDP is faster than TCP."** UDP does less; anything it omits and you need, you build. For bulk reliable transfer UDP is not faster, it is unfinished.
- **"QUIC is unreliable because UDP is."** QUIC reimplements TCP's reliability, ordering, and congestion control in user space; it is as reliable as TCP, plus per-stream independence.
- **"HTTP/3 is always faster."** It removes cross-stream HOL blocking and cuts handshake round trips — a big win on lossy/high-latency/mobile paths, often a wash or a CPU loss on clean backend links.
- **"QUIC belongs in the kernel."** It is in user space on purpose, to escape TCP's decade-long deployment cycle and middlebox ossification; the cost is CPU.
- **"UDP has no size limit."** A UDP datagram over the path MTU is fragmented (fragile) or dropped; keep messages small or chunk them.

## Interview perspective

"When would you use UDP over TCP?" wants the match between the application's tolerance for loss/delay and what each protocol provides — and the trap answer ("UDP is faster") corrected with "faster because it does less; here's what you'd have to build". "Why does HTTP/3 exist / why over UDP?" wants HOL blocking, handshake integration, and the user-space-deployability argument. Strong candidates know QUIC *is* TCP's machinery relocated, and that backend-to-backend traffic often stays on TCP for good reasons.

## Solution to the prediction

UDP lacks, versus TCP: reliability (retransmission), ordering, de-duplication, connection state/handshake, flow control, congestion control, and it has a practical size limit at the MTU. QUIC provides all of those by **reimplementing them in user-space code over UDP** — the machinery lives in the application (the browser, `quic-go`), using UDP only to move datagrams. It is in user space rather than the kernel so it can be deployed and iterated with application updates instead of waiting years for kernel and middlebox changes — the same ossification problem that also led QUIC to encrypt its headers.

## Summary

- UDP is IP plus ports and an optional checksum: no reliability, ordering, de-duplication, connection, flow control, or congestion control, and a practical MTU-sized message limit — everything TCP does, you must build or forgo.
- UDP is right when loss beats delay (real-time media), for single-packet request-response with application retries (DNS), or as the base for a custom transport; it is wrong the moment you start reimplementing TCP on it.
- QUIC reimplements TCP's full machinery plus TLS in user space over UDP, fixing cross-stream HOL blocking (independent streams) and handshake latency (1-RTT new, 0-RTT resumed), and adds connection migration via connection IDs.
- QUIC is in user space to escape TCP's kernel/middlebox ossification and slow deployment, at a CPU cost that makes backend-to-backend traffic often stay on TCP/HTTP2 while edge/mobile traffic moves to QUIC/HTTP3.
- Go's standard library speaks HTTP/1.1 and HTTP/2 built in; HTTP/3/QUIC is a library (`x/net/http3`, `quic-go`) as of Go 1.26.

## Further reading

- [QUIC: A UDP-Based Multiplexed and Secure Transport](https://www.rfc-editor.org/rfc/rfc9000) — [RFC 9000](https://www.rfc-editor.org/rfc/rfc9000), and the HTTP/3 [RFC 9114](https://www.rfc-editor.org/rfc/rfc9114) (specs). The authoritative definition; read the introduction and the streams section for the HOL-blocking argument.
- [The QUIC Transport Protocol: Design and Internet-Scale Deployment](https://research.google/pubs/the-quic-transport-protocol-design-and-internet-scale-deployment/) — Langley et al., SIGCOMM (paper, 2017). Google's account of why they built it, the ossification problem, and the measured deployment results.
- [HTTP/3 explained](https://http3-explained.haxx.se/) — Daniel Stenberg (book, free online). The clearest practitioner narrative of QUIC and HTTP/3, by curl's author, including the fallback and CPU realities.
