---
title: "TCP I: connections"
description: The handshake, sequence numbers, the state machine, the four ways a connection ends, RST vs. FIN, half-open detection, and keep-alive — read off a real packet capture of a Go client and server.
---

# TCP I: connections

A connection pool hands out a connection that the peer closed ten seconds ago; the next write succeeds anyway, and the *read* is what fails. A load balancer is restarted and thousands of clients hold connections that are now dead but look alive, sending into the void until a timeout fires minutes later. A monitoring script reports a service "down" because a health check got `connection refused`, while a second script two seconds later reports it "timing out" — same service, two different failures, two different meanings.

TCP turns IP's best-effort packets (Chapter 2) into a reliable, ordered byte stream, and it does so with a small state machine that every one of the incidents above is an operation of. This chapter is that machine — how a connection opens, how it closes the several ways it can, and how to tell from a packet capture or an `ss` line which one happened. Module 02 gave you the kernel's queues and `TIME_WAIT`; this is what flows through them.

:::tip[Predict first]
A Go client opens a TCP connection, sends one byte, the server echoes it, and the client calls `Close()`. How many packets cross the wire for the open, the data, and the close — and which side sends the last one? Then: the same, but the client calls `Close()` with `SetLinger(0)` set. What changes, and what does the client's kernel *not* have to do afterwards?
:::

## The handshake

TCP is connection-oriented: before any data, the two ends agree they are talking and synchronize sequence numbers. The **three-way handshake**:

```mermaid
sequenceDiagram
    participant C as client
    participant S as server
    C->>S: SYN (seq=x)
    S->>C: SYN-ACK (seq=y, ack=x+1)
    C->>S: ACK (ack=y+1)
    Note over C,S: established, data may flow (client can send with the ACK)
```

The client picks a random initial **sequence number** x and sends a SYN; the server picks its own y, acknowledges x, and sends SYN-ACK; the client acknowledges y. One round trip, and the connection is established — this is the "1 RTT" for TCP setup in Module 01's ladder and Chapter 1's trace. Sequence numbers count *bytes*, not packets, start random (to prevent an old connection's packets being mistaken for a new one's, and to make blind injection harder), and are how TCP orders and de-duplicates the stream that IP delivers unordered.

Here is the handshake from a real capture — `projects/labs/03-networking/handshake` under `tcpdump -i lo -nn -ttt`, a Go client and Go server on loopback:

```
IP 127.0.0.1.44374 > 127.0.0.1.9000: Flags [S],  seq 717404517, win 65495, options [mss 65495,sackOK,TS ...,wscale 10]
IP 127.0.0.1.9000  > 127.0.0.1.44374: Flags [S.], seq 3591302818, ack 717404518, win 65483, options [mss 65495,sackOK,TS ...,wscale 10]
IP 127.0.0.1.44374 > 127.0.0.1.9000: Flags [.],  ack 1, win 64, options [...]
```

`[S]` is SYN, `[S.]` is SYN-ACK (the `.` is the ACK flag), `[.]` is a bare ACK. `tcpdump` helpfully renumbers sequence numbers to be relative after the first packet (the client's ack becomes `1`). The **options** on the SYN are the connection's negotiated parameters, set once and worth knowing: `mss` (maximum segment size — the largest chunk of data per packet, derived from the MTU of Chapter 2; 65495 on loopback, ~1460 on Ethernet), `sackOK` (selective acknowledgement, so a single lost packet in a window does not force retransmitting everything after it — Chapter 4), `wscale 10` (window scaling: multiply the advertised window by 2¹⁰, because the 16-bit window field maxes at 64 KiB and modern links need far more — Chapter 4's throughput story depends on this), and `TS` (timestamps, for round-trip measurement and `tcp_tw_reuse`). These are the SYN's `setsockopt`-negotiated handshake, the wire-level counterpart to the socket options Go sets in Module 02.

## The state machine

A TCP connection is a state machine on each end. The states you will actually see in `ss` and reason about:

```mermaid
stateDiagram-v2
    [*] --> LISTEN: server listen()
    LISTEN --> SYN_RECEIVED: recv SYN, send SYN-ACK
    [*] --> SYN_SENT: client connect()
    SYN_SENT --> ESTABLISHED: recv SYN-ACK, send ACK
    SYN_RECEIVED --> ESTABLISHED: recv ACK
    ESTABLISHED --> FIN_WAIT_1: close() → send FIN
    ESTABLISHED --> CLOSE_WAIT: recv FIN
    FIN_WAIT_1 --> FIN_WAIT_2: recv ACK
    FIN_WAIT_2 --> TIME_WAIT: recv FIN, send ACK
    CLOSE_WAIT --> LAST_ACK: close() → send FIN
    LAST_ACK --> [*]: recv ACK
    TIME_WAIT --> [*]: 2·MSL timeout
```

Two facts about this diagram are the source of most TCP confusion, and both were previewed in Module 02:

**`CLOSE_WAIT` means *we* have not closed.** When the peer closes, we receive its FIN and move to `CLOSE_WAIT` — and we stay there until *our* application calls `Close()`. A pile of `CLOSE_WAIT` sockets is therefore never the peer's fault; it is our code holding connections whose peer has gone. On connections we opened, that is a missing close (the `resp.Body.Close()` of Module 02's `fdleak`). On connections we accepted, it is usually a handler that is still running after its client has left. It is a bug on the side that shows the `CLOSE_WAIT`. The state can also end without us: once the peer has forgotten the connection, the next keep-alive probe is answered with a reset, and the kernel drops the socket from `ss` while our descriptor stays open.

**`TIME_WAIT` is on the side that closes first**, and it lasts 2·MSL (60 s on Linux, a fixed constant — Module 02). It exists so that a delayed duplicate from the old connection cannot be mistaken for data on a new connection with the same four-tuple, and so the final ACK can be retransmitted if lost. It is the closer's cost, and Module 02's arithmetic (28,000 ephemeral ports ÷ 60 s ≈ 470 new connections/s to one destination) is its consequence for a client that closes its own connections.

## The four ways a connection ends

The capture shows three of them (the fourth is a variant). This is the part to internalize, because "how did this connection end" is the question behind most connection-lifecycle incidents.

**1. Graceful close, client first (FIN).** The normal case. Each side sends a FIN and acknowledges the other's; four packets (often three, because the ACK and FIN can be combined). From the capture:

```
IP 127.0.0.1.44374 > 127.0.0.1.9000: Flags [F.], seq 2, ack 2        # client FIN
IP 127.0.0.1.9000  > 127.0.0.1.44374: Flags [F.], seq 2, ack 3        # server FIN (+ ACK of client's)
IP 127.0.0.1.44374 > 127.0.0.1.9000: Flags [.],  ack 3               # client ACK; client now in TIME_WAIT
```

The client sent the last packet and holds `TIME_WAIT`. This is a "half-close"-capable, orderly shutdown: FIN means "I will send no more data", but the sender can still *receive* until the peer also FINs — which is what lets a client finish sending a request, half-close, and still read the response.

**2. Graceful close, server first.** Identical shape, roles reversed — the server FINs first and holds `TIME_WAIT`. This is why servers that close idle keep-alive connections (Chapter 11) accumulate `TIME_WAIT` on *their* side rather than the clients': the closer pays. From the capture (phase 2), the server sends the first FIN and the client responds. Moving the `TIME_WAIT` burden to the server (which has one stable port, not a limited ephemeral range) is a real reason HTTP servers, not clients, are usually the ones to close idle connections.

**3. Abortive close (RST).** `Close()` with `SetLinger(0)` — or the kernel, when a process dies with unread data, or a firewall that has lost the connection — sends a **RST** instead of a FIN:

```
IP 127.0.0.1.44392 > 127.0.0.1.9000: Flags [R.], seq 2, ack 2        # client RST
```

One packet, no acknowledgement expected, connection gone immediately on both ends. The client that sent it does **not** enter `TIME_WAIT` — which is exactly why `SetLinger(0)` is sometimes (dangerously) used to avoid `TIME_WAIT` accumulation. The danger: a RST abandons any data still in flight or in the send buffer, so the peer may get a truncated response and a `connection reset by peer` error instead of a clean EOF. This module's `failures` experiment produces this on purpose — a peer closing with unread data in its buffer sent a RST, and the other side's next write got `errno 104, connection reset by peer`. **A RST is "this connection is dead, now"; a FIN is "I am done sending, cleanly".** Telling them apart in a capture (`R` vs `F`) tells you whether a peer crashed/aborted or shut down politely.

**4. The connection that half-dies silently.** Neither FIN nor RST — the peer simply vanishes (its host powered off, a NAT dropped the mapping per Chapter 2, a cable pulled). TCP has *no* built-in liveness signal for an idle connection: if neither side sends data, neither notices the other is gone. The connection sits in `ESTABLISHED` on both ends (or on the surviving end) forever. This is the "connections that look alive but are dead" from the opening, and the mechanism behind the load-balancer-restart incident.

## Detecting the dead: keep-alive, and the write that lies

Two mechanisms detect a peer that has gone away, and knowing which is doing the work matters.

**TCP keep-alive** is the kernel sending a tiny probe on an *idle* connection after a configured idle period; if several probes go unanswered, the kernel marks the connection dead and the next syscall returns an error. It also, as Chapter 2 noted, keeps NAT mappings fresh. The kernel defaults are useless for services — **two hours** idle before the first probe — so Go's dialer sets its own: keep-alive on with a 15-second idle time by default (`http.DefaultTransport` uses 30), which is why a Go client detects a vanished peer in minutes rather than never. It is a per-connection setting (`net.Dialer.KeepAlive`, or the finer `KeepAliveConfig` since Go 1.23), and turning it off — or not setting the interval below the NAT/LB idle timeout — is how the opening load-balancer incident happens.

**The application discovers death on use**, and here is the subtlety that trips everyone, straight from the capture's logic and Module 02's `sigpipe`: **a write to a connection the peer has closed can succeed.** The peer's FIN means "I will send no more"; it does not forbid us sending. The bytes go into our send buffer and out; only when the peer's kernel answers with a RST (it has no socket for them) does our *next* operation fail. So on a pooled connection the server closed, the client's write often returns `nil` and the *read* returns EOF or `connection reset` — which is why Go's transport keeps a read pending on every idle connection, to notice the close early (Chapter 11's `idletrap` shows the effect), and why a naive "write, assume it worked" over a reused connection double-sends or silently loses the first request after an idle gap. Delivery is acknowledged by the *application protocol*, never by a successful `Write` (Module 11 makes this a law).

## Half-open connections

A **half-open** connection is one where the two ends disagree about whether it exists — typically one end rebooted, losing all its connection state, while the other still believes the connection is `ESTABLISHED`. When the surviving end sends data, the rebooted end (which has no socket for it) replies with a RST, and the connection collapses. This is benign *if* the surviving end sends soon; if it is idle, it sits half-open until keep-alive or an application timeout notices. `ss` shows the connection as `ESTAB` on the surviving side with a growing send-queue if it is trying to send; the rebooted side shows nothing. The load-balancer-restart incident is a fleet of half-open connections: the LB lost its state, the clients did not, and every client's next request either gets a RST (if the LB sends one) or hangs until a timeout (if the packets are blackholed).

## Reading it with `ss`

The tool for connection state, from Module 02 and used throughout this module:

```bash
ss -tan                          # all TCP sockets with state and addresses
ss -tan state established        # only ESTABLISHED
ss -tan state close-wait         # a pile here = we are leaking closes (our bug)
ss -tan state time-wait | wc -l  # the closer's cost
ss -tanp                         # add the owning process
ss -tio                          # timers: keep-alive/retransmit countdowns per socket
ss -ti                           # per-socket TCP info: rtt, cwnd, retrans (Chapter 4)
```

`Recv-Q`/`Send-Q` mean different things by state: on a `LISTEN` socket they are the accept-queue depth and limit (Module 02's backlog); on an `ESTABLISHED` socket they are unread received bytes and unacknowledged sent bytes — a growing `Send-Q` on an established socket means the peer is not acknowledging, which is a half-open connection or a stalled peer.

## Experiment

The claim under test: *open is three packets, graceful close is FIN/FIN/ACK with TIME_WAIT on the closer, abortive close is one RST with no TIME_WAIT.*

```bash
# lab container, needs to see loopback packets
tcpdump -i lo -nn -ttt 'tcp port 9000' &
go run ./03-networking/handshake
ss -tan state time-wait          # after: the graceful closes left TIME_WAIT; the RST did not
```

Predict, then look:

1. Count the packets for each of the three phases in the capture. Which phase produced a `TIME_WAIT` socket and which did not? Confirm with `ss`.
2. Add a fourth phase to `handshake`: open a connection, exchange a byte, and let it sit idle without closing while you run `ss -tio`. What does the keep-alive timer show? (Go's dialer set it; the countdown is visible.)
3. Kill the server process (`kill -9`) while a client connection is `ESTABLISHED` and idle, then have the client write. What error, and after how long? What does `ss` on the client show in between?

## Exercises

1. **Debugging.** `ss -tan state close-wait | wc -l` on a service returns 4,000, all to one upstream, and the number only grows. Is this the upstream's problem or the service's? Name the code-level cause and the fix, and explain why `TIME_WAIT` would be the *opposite* diagnosis.
2. **Reasoning.** A service closes its own outbound connections after each use and opens ~600/s to one destination. Walk through why it fails after a while, name the state that accumulates, and give two fixes (one that reuses connections, one that moves the burden).
3. **Debugging.** After a load balancer is restarted, clients report requests hanging for exactly the client timeout, then succeeding on retry. Explain the connection state, why the first request hangs and the retry works, and what client setting shortens the hang.
4. **Reasoning.** Why does a successful `Write` on a pooled connection tell you nothing about whether the peer is alive? Construct the packet sequence (peer's FIN, our write, peer's RST, our read) that ends in the read failing while the write succeeded.

## Common misconceptions

- **"`CLOSE_WAIT` means the peer is misbehaving."** It means *we* received the peer's FIN and have not closed our side. It is our leak.
- **"A RST and a FIN are both just 'close'."** FIN is an orderly "done sending"; RST is "this connection is dead now", abandons in-flight data, and skips `TIME_WAIT`. They mean different things and imply different causes.
- **"If `Write` succeeds, the peer got it."** The peer may have closed; the write succeeds into the send buffer, and the *read* is where the death surfaces. Only the application protocol acknowledges delivery.
- **"Keep-alive keeps the connection fast."** It keeps the connection (and its NAT mapping) *alive* and detects a dead peer; it does nothing for speed. The kernel default (2 hours) is too slow to be useful; Go sets 15 s.
- **"An idle connection stays healthy until used."** A NAT can drop it, a peer can reboot, and TCP will not notice without keep-alive. It may be dead and look `ESTABLISHED`.

## Interview perspective

"Walk me through a TCP handshake" is a warm-up; the real questions are diagnostic — "you see thousands of `CLOSE_WAIT`, what does it mean?" (our leak), "`TIME_WAIT`?" (we closed first; the ephemeral-port arithmetic), "how do you detect a dead connection?" (keep-alive, and that a write may lie). Strong answers distinguish RST from FIN and know that liveness is not free. The `CLOSE_WAIT`-is-our-bug point is one of the most reliable separators of engineers who have debugged production TCP from those who have not.

## Solution to the prediction

Open: **three packets** (SYN, SYN-ACK, ACK). Data: two (the byte, and the echo — each with an ACK that is usually piggybacked). Graceful close: **three or four** (FIN, FIN+ACK, ACK), and the **client sends the last one** and enters `TIME_WAIT`. With `SetLinger(0)`, `Close()` sends **one RST** instead of the FIN exchange, the connection is gone immediately, and the client's kernel does **not** hold the socket in `TIME_WAIT` for 60 s — at the cost of possibly truncating unsent data and giving the peer a `connection reset` instead of a clean EOF.

## Summary

- The three-way handshake (SYN / SYN-ACK / ACK) is one round trip and negotiates MSS, SACK, window scaling, and timestamps in the SYN options; sequence numbers count bytes and start random.
- A connection ends four ways: graceful client-first (FIN, client holds `TIME_WAIT`), graceful server-first (server holds it), abortive (RST — immediate, no `TIME_WAIT`, may truncate data), and silent death (no packet — the peer vanished).
- `CLOSE_WAIT` is our unclosed side (a leak); `TIME_WAIT` is on whoever closed first (a cost); RST ≠ FIN and the distinction names the cause.
- TCP has no idle liveness signal; keep-alive (Go sets 15 s; the kernel default is 2 hours) detects a dead peer and holds NAT mappings; a successful `Write` never proves the peer is alive.
- `ss` reads all of it: state, per-socket timers, `Recv-Q`/`Send-Q` (accept queue on LISTEN, unread/unacked on ESTABLISHED).

## Further reading

- *TCP/IP Illustrated, Volume 1*, 2nd ed. — Fall & Stevens (book). Chapters 13 (connection establishment/termination) and 17 (keep-alive) are the definitive treatment, with the complete state diagram.
- [`tcp(7)`](https://man7.org/linux/man-pages/man7/tcp.7.html) — Linux manual page (docs). Every keep-alive and timeout sysctl, and the socket options Go sets on your behalf.
- [The `ss` manual and Julia Evans's TCP zine/blog posts](https://man7.org/linux/man-pages/man8/ss.8.html) (docs/blog). `ss` is the tool you will reach for constantly; a couple of hours learning its state and timer filters pays back immediately.
