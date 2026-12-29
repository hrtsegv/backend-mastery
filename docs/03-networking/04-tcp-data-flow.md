---
title: "TCP II: data flow"
description: How fast bytes actually move — the receive window and flow control, the congestion window and its control loops, the bandwidth-delay product, why a small window caps a fast link, what loss does, and Nagle's 40 ms trap.
---

# TCP II: data flow

A backup job copies data between two datacenters over a 10 Gbps link and achieves 40 Mbps — less than half a percent of the link. Nobody touched the network. A request-response RPC to a service 5 ms away takes 50 ms per call, in bursts, and only for one code path — the one that writes its request in two pieces. A file transfer that ran at 100 MB/s yesterday runs at 2 MB/s today, and the only change is that 1% of packets are now being dropped somewhere.

Chapter 3 opened and closed connections; this chapter is what happens *in between* — how TCP decides how many bytes to put on the wire before waiting for an acknowledgement, and why that decision, not the link's advertised speed, usually governs throughput. Every incident above is one of TCP's two control loops — flow control and congestion control — doing its job with a parameter set wrong for the conditions. These are the mechanisms behind Module 01's "round trips dominate" and the numbers you will use to reason about any bulk transfer or chatty RPC.

:::tip[Predict first]
A link has 50 ms round-trip time and effectively unlimited bandwidth. The receiver advertises a 64 KiB receive window and never changes it. What is the maximum throughput, in MB/s? Write the formula. Then: the same link, but you make the receive window 1 MiB — now what? And: why does 1% packet loss hurt a 50 ms-RTT transfer far more than a 1 ms-RTT one?
:::

## The window: send-ahead, not send-and-wait

If TCP sent one segment and waited for its acknowledgement before sending the next, throughput would be one segment per round trip — catastrophic on any link with latency. Instead TCP keeps multiple segments **in flight**: it sends up to a *window* of unacknowledged bytes, and as ACKs come back the window slides forward and more can be sent. The amount in flight is bounded by the **minimum of two windows**:

- The **receive window (rwnd)** — how many bytes the *receiver* is willing to buffer, advertised in every ACK. This is **flow control**: it stops a fast sender from overrunning a slow receiver's buffer.
- The **congestion window (cwnd)** — how many bytes the *sender* believes the *network* can carry without dropping. This is **congestion control**: it stops senders from overrunning the routers between them. cwnd is not on the wire; it is the sender's private estimate, adjusted continuously.

Throughput is therefore `min(rwnd, cwnd) / RTT` — bytes in flight, divided by how long it takes to get an acknowledgement back. This one formula is the whole chapter.

## The bandwidth-delay product

The window you *need* to fill a link is its **bandwidth-delay product** (BDP): the bandwidth times the round-trip time — how many bytes are "in the pipe" at once. A 10 Gbps link with 50 ms RTT has a BDP of 10e9/8 × 0.05 ≈ **62 MB**. If your window is smaller than that, you cannot keep the pipe full: you send a window's worth, then wait idle for an ACK to come back before sending more, and your throughput is `window / RTT`, far below the link.

Measured, from `projects/labs/03-networking/xfer` with `tc netem` adding 25 ms each way (50 ms RTT) to loopback, a realistic 1500-byte MTU, and the receive buffer *fixed* (autotuning off) to show the effect cleanly (Linux 6.8, CUBIC):

```
50 ms RTT, receive buffer fixed at  64 KiB:   16 MiB in 13.3s →  1.3 MB/s
50 ms RTT, receive buffer fixed at 128 KiB:   32 MiB in 13.0s →  2.6 MB/s
```

Run the formula. 64 KiB / 50 ms = 65536 / 0.05 = 1.31 MB/s, and the measurement is 1.3. 128 KiB / 50 ms = 2.62 MB/s, and the measurement is 2.6. Doubling the window doubled the throughput, and the link's actual capacity (loopback, effectively infinite) never entered into it.

**This is the backup-job incident.** The backup tool sets its socket buffers to 256 KiB, which also switches autotuning off. 256 KiB / 50 ms = 5.2 MB/s ≈ 42 Mbps, on a 10 Gbps link. The fix is not a faster link, it is a bigger window.

:::warning[The kernel may quietly give you a smaller buffer]
`SO_RCVBUF` is capped by `net.core.rmem_max`, which is 212,992 bytes on this machine. Asking `xfer` for 1 MiB should give 21 MB/s. It gives **4.0 MB/s**, because the kernel granted about 208 KiB and reported no error. Check what a socket really got with `ss -tm` before trusting a buffer setting in a config file.
:::

This is why **window scaling** (Chapter 3's `wscale` SYN option) exists: the 16-bit window field maxes at 64 KiB, which was fine in 1981 and is a throughput disaster on any modern high-BDP link, so window scaling multiplies it by up to 2¹⁴. And it is why Linux **autotunes** the receive buffer between `net.ipv4.tcp_rmem`'s min and max (6 MB max in the lab), growing it to match the BDP it observes. With autotuning on, the same `xfer` transfer ramps up as the window grows:

```
50 ms RTT, autotuned:    256 MiB in 4.4s → 61.1 MB/s
ss -ti, mid-transfer:    snd_wnd:3092608  unacked:2146  cwnd:6186  rwnd_limited:79.4%
```

The formula still holds. The window grew to 3.1 MB, 2,146 segments of 1,448 bytes were in flight (also 3.1 MB), and 3.1 MB / 50 ms = 62 MB/s against a measured 61. That is 47 times the fixed 64 KiB, with no tuning by hand. The last field says what to raise next: for 79% of the time the sender was waiting on the *receiver's* window, which had reached its ceiling: about half of the 6 MB `tcp_rmem` maximum is usable as window, and the rest is reserved for bookkeeping overhead.

**The lesson: on a high-latency link, throughput is a window question, and the window is usually the thing to check first.** `ss -ti` shows `cwnd`, `rtt`, and whether the sender is `rwnd_limited` (blocked on the receiver's window) or `sndbuf_limited` (blocked on its own send buffer) or neither (blocked on cwnd, i.e. the network).

## Congestion control: finding cwnd

The receive window is advertised; the congestion window has to be *discovered*, because no one tells a sender how much the network between it and the receiver can carry, and that changes constantly. TCP discovers it with a control loop that has two phases:

- **Slow start.** A new connection starts with a small cwnd (10 segments, ~14 KB — **[Implementation detail]**, `initcwnd`) and *doubles* it every RTT (each ACK opens the window for the next segments). "Slow" is a misnomer — it is exponential — but it starts small, which is why the first RTT of any connection carries little data, and why short connections never reach full speed. A request-response that fits in the first cwnd never leaves slow start; this is another reason connection reuse matters (Chapter 1), because a reused connection keeps its grown cwnd.
- **Congestion avoidance.** Once cwnd reaches a threshold (`ssthresh`), growth goes linear — cwnd increases by roughly one segment per RTT — probing gently for more capacity.

The loop's *feedback signal* is loss (classically) or delay (in newer algorithms). When a packet is lost, the sender infers congestion and backs off — and how much it backs off is the difference between the algorithms:

- **CUBIC** (Linux default, seen in the lab: `net.ipv4.tcp_congestion_control = cubic`) is **loss-based**: it grows cwnd along a cubic curve and, on loss, cuts it to 70% (older Reno halves it). It fills buffers until they overflow, which is throughput-efficient but adds latency (bufferbloat).
- **BBR** (Google, increasingly deployed) is **model-based**: it estimates the link's bandwidth and RTT directly and paces to fill the pipe *without* filling buffers, which gives better latency and copes far better with random (non-congestion) loss — the kind a wireless link or a lossy long-haul path produces. Switching a high-loss, high-latency path from CUBIC to BBR can multiply throughput several-fold; it is a real, measurable lever (`sysctl net.ipv4.tcp_congestion_control=bbr`), and one of the few network tunings with a large, reliable payoff.

## Why loss is catastrophic at high RTT

Now the third incident. A loss-based algorithm treats every lost packet as "the network is congested, back off" — even when the loss is random (a flaky link, not congestion). And after a loss it has to *re-grow* cwnd, which takes round trips. Measured, `xfer` with `tc netem loss 1%`, autotuned, MTU 1500:

```
50 ms RTT, no loss:   256 MiB → 61.1 MB/s   (cwnd 6186)
50 ms RTT, 1% loss:    16 MiB →  0.6 MB/s   (cwnd mostly 12–34, 73 retransmits)
 1 ms RTT, 1% loss:   256 MiB → 47.7 MB/s
```

**1% loss cut throughput about 100×.** Every lost packet cut cwnd by 30%, and re-growing it took round trips. At 50 ms per round trip the re-growth was slow, so cwnd never climbed back before the next loss knocked it down. (Loss is random, so runs vary: three gave 0.5, 0.6 and 2.3 MB/s, the last one moving much of its data in slow start before its first loss.)

This is the Mathis formula in action. For a loss-based algorithm, throughput under loss is roughly `MSS / (RTT × √loss)`: *inversely proportional to RTT* and to the *square root of the loss rate*. The third line shows the RTT half of it. The same 1% loss at 1 ms RTT still moves 47.7 MB/s, about 80 times more, because cwnd gets fifty times as many chances per second to re-grow.

This is why cross-region bulk transfers are so sensitive to loss, why "the link is only 1% lossy" is not reassuring, and why BBR (which does not treat random loss as congestion), forward error correction or application-level chunking are the tools for lossy long-haul paths. It is also why Module 01 warned that retries and loss interact badly at distance.

`ss -ti` during the lossy transfer showed the story directly: `retrans:0/73`, `ssthresh:16`, a collapsed `cwnd` — the connection spending its life recovering from loss rather than moving data.

## Retransmission, SACK, and the retransmit timeout

When a packet is lost, TCP must resend it, and *how quickly it notices* matters. Two mechanisms:

- **Fast retransmit.** The receiver ACKs the last in-order byte it has; when packets after a gap arrive, it keeps sending *duplicate* ACKs for the byte before the gap. Three duplicate ACKs tell the sender "the packet after this is missing" and it retransmits immediately, without waiting for a timer. **SACK** (selective acknowledgement, the `sackOK` SYN option) refines this: the receiver tells the sender exactly which byte ranges it has, so the sender retransmits only the missing pieces, not everything after the gap.
- **The retransmit timeout (RTO).** If a loss is not caught by duplicate ACKs (for example the tail of a transfer, or a burst where too much is lost), a timer fires and the segment is resent. The RTO is derived from the measured RTT and its variance, with a floor — historically ~200 ms, and the reason a lost tail segment can add a sudden 200 ms to a request's latency. A p99 with a spike at ~200 ms (or multiples) over the baseline is often RTO-driven retransmission, and Chapter 14 and [Module 16](../16-performance/09-round-trips.md#what-breaks-this-design) both return to this signature.

## Nagle and delayed ACK: the 40 ms trap

The last incident — 50 ms per RPC, only on the code path that writes its request in two pieces — is the interaction of two optimizations that were each reasonable alone and are a disaster together.

**Nagle's algorithm** batches small writes: it holds a small segment if there is already unacknowledged data outstanding, coalescing many tiny writes into one packet, to avoid flooding the network with 1-byte "telnet" packets. **Delayed ACK** batches acknowledgements: the receiver waits up to ~40 ms before ACKing, hoping to piggyback the ACK on a response and to ACK two segments at once.

Now a client that does `write(header); write(body); read(response)` with Nagle on: the header goes out; the body is *held* by Nagle because the header is unacknowledged; the server, having only the header, has nothing to respond to yet and *delays* its ACK hoping for more data — so it waits ~40 ms, the delayed-ACK timer fires, the ACK finally goes back, Nagle releases the body, and only now can the server respond. Every round trip eats the delayed-ACK timer. Measured, `projects/labs/03-networking/nagle` with a 5 ms one-way delay:

```
TCP_NODELAY=true   20 write-write-read rounds: 219ms total, 11.0ms per round
TCP_NODELAY=false  20 write-write-read rounds: 1.238s total, 61.9ms per round
```

With Nagle off, 11 ms per round (the 10 ms RTT plus a little). With Nagle on, **61.9 ms**: a 50 ms penalty per round. Forty of that is the delayed-ACK timer. The other ten is one extra round trip, because the ACK has to travel back before the body can leave. That is the incident. This is why **Go sets `TCP_NODELAY` on every connection** (Module 02): the write-write-read pattern is ubiquitous (any RPC that builds a request in pieces), and the penalty is invisible until someone measures a specific slow path. The fix, when you meet it in a non-Go system, is `TCP_NODELAY` — or, better, writing the request in one `write` (Module 02's buffering rule: `bufio` the request, flush once), which sidesteps the interaction entirely.

## Head-of-line blocking

Because TCP delivers a strictly ordered byte stream, a single lost segment blocks delivery of *everything after it* until the retransmission arrives — even bytes that already arrived and are sitting in the receiver's buffer, because TCP cannot hand them to the application out of order. This is **head-of-line (HOL) blocking**, and it is fine for a single stream but a problem when you multiplex many independent logical streams over one TCP connection — which is exactly what HTTP/2 does (Chapter 9): one lost packet stalls *all* the multiplexed requests, not just the one whose data was lost. It is the single most important reason HTTP/3 abandoned TCP for QUIC (Chapters 5 and 10), and it is worth understanding here because it is a property of TCP's ordered-stream guarantee, not of HTTP.

## What breaks this design

- **A too-small window on a high-BDP path** — throughput is `window/RTT`, a fraction of the link; check `ss -ti` for `rwnd_limited`/`sndbuf_limited`, raise buffers or enable/verify autotuning and window scaling.
- **Loss on a high-RTT path with a loss-based algorithm** — throughput falls as `1/(RTT·√loss)`; switch to BBR, reduce loss, or chunk at the application layer.
- **Nagle + delayed ACK on write-write-read** — ~40 ms per round; `TCP_NODELAY` (Go does this) or coalesce writes.
- **RTO-driven tail-loss spikes** — p99 spikes at ~200 ms multiples; SACK and modern loss recovery help, but a lossy path needs fixing.
- **HOL blocking under multiplexing** — one lost packet stalls all logical streams on the connection; the reason for HTTP/3.

At 100× scale these do not change in kind but in consequence: a window misconfiguration that wastes a link is one machine's problem at 1×, and a fleet-wide throughput ceiling at 100×; a lossy inter-region path throttles every replication stream that crosses it.

## Experiment

The claim under test: *throughput is `min(window)/RTT`; 1% loss is ruinous at high RTT; Nagle costs ~40 ms plus a round trip per write-write-read round.*

```bash
# lab container, --cap-add NET_ADMIN
ip link set lo mtu 1500                                   # loopback defaults to 65536
tc qdisc add dev lo root netem delay 25ms limit 100000    # 50 ms RTT, room for a full window
go run ./03-networking/xfer -mb 16 -rcvbuf 65536          # window/RTT: expect ~1.3 MB/s
go run ./03-networking/xfer -mb 32 -rcvbuf 131072         # double the window: ~2.6 MB/s
go run ./03-networking/xfer -mb 64 -rcvbuf 1048576        # what do you get, and what does ss -tm say?
go run ./03-networking/xfer -mb 256                       # autotuned
ss -ti '( dport = :9001 )'                                # while a transfer runs: cwnd, rtt, *_limited
tc qdisc change dev lo root netem delay 25ms limit 100000 loss 1%
go run ./03-networking/xfer -mb 16                        # loss: watch throughput collapse
tc qdisc del dev lo root
tc qdisc add dev lo root netem delay 5ms
go run ./03-networking/nagle                              # ~50 ms penalty with Nagle on
tc qdisc del dev lo root
```

Predict, then look:

1. Compute `window/RTT` for the 64 KiB and 128 KiB fixed-buffer cases and check them against the measured 1.3 and 2.6 MB/s. Why is the link's actual bandwidth irrelevant here? Then explain the 1 MiB result, using `net.core.rmem_max`.
2. Watch `ss -ti` during the lossy transfer. What are `cwnd`, `ssthresh`, and `retrans` doing? Compare to the no-loss run.
3. Set `net.ipv4.tcp_congestion_control=bbr` (if the kernel has it) and rerun the lossy transfer. Does BBR recover the throughput CUBIC lost? By how much?
4. In `nagle`, why does writing the request as a single `c.Write([]byte("HEADBODY"))` eliminate the penalty even with Nagle on? (There is no second small write to hold.)

## Exercises

1. **Estimation.** A replication stream crosses a 100 ms-RTT inter-region link with a 256 KiB socket buffer. What is its maximum throughput? The team needs 100 MB/s; what window do they need, and is that window achievable (check against `tcp_rmem` max and window scaling)?
2. **Debugging.** A bulk export runs at 2 MB/s over a link benchmarked at 1 Gbps with 40 ms RTT and "occasional" loss. `ss -ti` shows `cwnd` oscillating between 8 and 40 with steady `retrans`. Diagnose, and give two fixes on different layers.
3. **Reasoning.** An RPC framework shows a bimodal latency: most calls 6 ms, a cluster around 50 ms, only on calls with request bodies. The connections are not Go (no `TCP_NODELAY` by default). Name the mechanism and the one-line fix, and explain why calls without bodies are unaffected.
4. **Reasoning.** Explain, using HOL blocking, why running 100 independent gRPC calls over one HTTP/2 connection can be *worse* under packet loss than running them over 100 separate HTTP/1.1 connections, and what HTTP/3 changes.

## Common misconceptions

- **"Throughput is a function of bandwidth."** Throughput is `min(window)/RTT`; on a high-BDP path the window, not the bandwidth, is the ceiling. A 10 Gbps link with a 64 KiB window and 50 ms RTT gives 1.3 MB/s.
- **"Slow start is slow."** It is exponential; it starts small. Short connections never leave it, which is a reason to reuse connections.
- **"1% loss costs about 1% of throughput."** For a loss-based algorithm at high RTT it can cost 90%+; throughput falls as `1/√loss` and as `1/RTT`.
- **"Nagle is a legacy problem I will never hit."** Any write-write-read pattern on a non-`NODELAY` socket hits it, for ~40 ms per round. Go disables it; other stacks may not.
- **"TCP delivers each stream independently."** TCP is one ordered stream; a lost packet HOL-blocks everything after it, which is why multiplexing many logical streams over one TCP connection has a shared-fate problem.

## Interview perspective

Throughput questions test whether you reason with `window/RTT` or reach for "bigger pipe": strong answers compute the BDP and check the window. Loss questions test whether you know that throughput falls with RTT and with the square root of the loss rate. The Nagle/delayed-ACK interaction is a classic "why is this one path always 40–50 ms slower" puzzle; naming it cold is a strong signal. And HOL blocking is the pivot for any HTTP/2-vs-HTTP/3 discussion.

## Solution to the prediction

64 KiB window, 50 ms RTT: throughput = window/RTT = 65536/0.05 ≈ **1.3 MB/s**, regardless of link speed. 1 MiB window: 1048576/0.05 ≈ **21 MB/s** (if the kernel really grants it). 1% loss hurts the 50 ms path far more than a 1 ms path because a loss-based algorithm cuts cwnd on each loss and needs round trips to re-grow it — at 50 ms per RTT the re-growth is 50× slower, so cwnd never recovers between losses; throughput falls as `1/(RTT·√loss)`.

## Summary

- Bytes in flight are bounded by `min(rwnd, cwnd)`; throughput is `min(window)/RTT`, so the window (not the bandwidth) is the ceiling on a high-BDP path. Measured: 64 KiB → 1.3 MB/s, 128 KiB → 2.6, an autotuned 3.1 MB → 61.
- The BDP (bandwidth × RTT) is the window you need to fill a link; window scaling and receive-buffer autotuning exist to reach it; `ss -ti` shows whether you are window- or cwnd-limited.
- Congestion control discovers cwnd: slow start (exponential from ~10 segments), congestion avoidance (linear); CUBIC is loss-based (fills buffers), BBR is model-based (better under random loss and at the tail).
- Loss at high RTT is catastrophic for loss-based control — throughput ~`MSS/(RTT·√loss)`, measured as a drop of about 100× at 1% loss and 50 ms RTT; SACK and fast retransmit limit the damage, RTO adds ~200 ms tail spikes.
- Nagle + delayed ACK add ~40 ms plus a round trip to write-write-read exchanges (Go disables Nagle); HOL blocking means one lost packet stalls every logical stream multiplexed on the connection — the reason for HTTP/3.

## Further reading

- *TCP/IP Illustrated, Volume 1*, 2nd ed. — Fall & Stevens (book). Chapters 14 (timeout and retransmission), 15 (data flow and window management) and 16 (congestion control) are the reference.
- [BBR: Congestion-Based Congestion Control](https://queue.acm.org/detail.cfm?id=3022184) — Cardwell et al., ACM Queue (paper, 2016). Why loss-based control mis-handles modern links and what BBR measures instead; the best single argument for a congestion-control change.
- [It's the latency, stupid](https://www.stuartcheshire.org/rants/latency.html) — Stuart Cheshire (essay, 1996, still true). The clearest short statement of why round trips, not bandwidth, dominate — the intuition behind `window/RTT`.
