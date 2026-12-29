---
title: "Diagnosing network problems"
description: The refused / reset / timed-out taxonomy and what each one rules out, the tools in the order you reach for them, reading a packet capture, and the handful of metrics that make every failure in this module visible before a human looks.
---

# Diagnosing network problems

Three alerts fire in one morning. The first says a dependency is returning `connection refused`; the second, `connection reset by peer`; the third, `context deadline exceeded`. They are three different failures with three different causes and three different first moves, and an engineer who treats them as "the network is flaky" will investigate all three the same way and solve none of them quickly.

This chapter gathers the module. Every previous chapter produced a failure signature; this one organizes them into a diagnostic method — what each error *rules out*, which tool answers which question, and what to export so that the next incident is a dashboard reading rather than a packet capture. It is the networking counterpart to Module 02's "Observing the OS", and it is what the checkpoint exercises.

:::tip[Predict first]
For each of `connection refused`, `connection reset by peer`, and `i/o timeout`: what does it tell you about (a) whether the host is reachable, (b) whether a process was listening, and (c) whether your request was ever *processed*? One of the three is ambiguous about (c) in a way that matters enormously for retries — which one, and why?
:::

## The taxonomy: what each error rules out

The most valuable thing about a connection error is what it *eliminates*. From Chapters 2, 3, and 12, and measured in `projects/labs/03-networking/failures`:

```
1) refused: connect to a port nobody listens on
   after 1ms      err=dial tcp 127.0.0.1:9: connect: connection refused
   errno=111 (connection refused)  timeout=false

2) reset: the peer closes with unread data in its receive buffer
   after 0s       err=write tcp ...: write: connection reset by peer
   errno=104 (connection reset by peer)  timeout=false

3) timeout: SYN to an address that never answers (a blackhole)
   after 6.007s   err=dial tcp 10.255.255.1:80: i/o timeout
   net.Error  timeout=true

4) timeout after connecting: the peer accepts and never responds
   after 2.001s   err=read tcp ...: i/o timeout
   os.ErrDeadlineExceeded  timeout=true
```

| Error | Mechanism | Host reachable? | Process listening? | Request processed? | Retry safe? |
|---|---|---|---|---|---|
| **`connection refused`** (ECONNREFUSED) | RST in response to SYN | **Yes** — something answered | **No** | **No** — never delivered | Yes (nothing happened) |
| **`connection reset by peer`** (ECONNRESET) | RST on an established connection | Yes | Was, then died / aborted / middlebox dropped state | **Maybe** | Only if idempotent |
| **`i/o timeout` on dial** | no response to SYN at all | **Unknown** — blackhole, firewall, or down | Unknown | **No** (connection never established) | Yes |
| **`i/o timeout` after connect** | connected, no response in time | Yes | Yes | **Unknown** — this is the dangerous one | Only if idempotent |

Three things to read off this table, and they are the chapter's core.

**`connection refused` is good news.** It is fast (1 ms, measured), unambiguous, and it means the host is up and the network path works — a process is simply not listening on that port. Wrong port, service not started, or crashed. It is never a network problem, and it is safe to retry. (One trap: an HTTP client that repeats requests by itself may show you the refusal of the *second* attempt, after the first one was processed. [Module 11](../11-distributed-foundations/01-partial-failure.md#your-library-repeats-too) measures it.)

**Dial timeouts are slow and blind.** The blackhole case took 6 s and produced five SYN retransmissions ~1 s apart (measured in the same run; Module 02, Chapter 5 has the schedule). You learn nothing except "no answer" — the host may be down, a firewall may be dropping, or a route may be missing. The *duration* is the tell: a refused comes back in milliseconds; a timeout takes seconds because it is waiting out retransmissions.

**"Timed out after connecting" is the ambiguous one** — the answer to the prediction. The connection was established, the request was written, and then nothing came back in time. **You cannot know whether the server processed it.** It may have completed the work and the response was lost; it may have been slow; it may have died mid-handler. This is the timeout ambiguity from Module 01's failure-first chapter, appearing here as a concrete error class, and it is why retry safety depends on idempotency (Module 01, Module 11) rather than on the error text. `connection reset` shares the ambiguity for the same reason.

## The tools, in order

A method, not a list — each tool answers a specific question, and the order narrows fastest:

**1. Is it DNS?** (Chapter 6) — `dig <name>`, and the error itself: `no such host` is resolution, not connection. Check the TTL and whether the answer changed.

**2. Is the path there?** (Chapter 2) — `ping` (if ICMP is allowed), `traceroute`/`tracepath`. `tracepath` also reports the path MTU, which catches the large-transfers-hang signature.

**3. Is anything listening, and is it accepting?** (Module 02, Chapter 3) — `ss -tlnp` on the server. `Recv-Q` at or near `Send-Q` on a LISTEN socket is a full accept queue: the application is not accepting fast enough, and clients are timing out while the service looks healthy. `nstat -az TcpExtListenOverflows TcpExtListenDrops` counts it.

**4. What is the connection state distribution?** (Chapter 3) — `ss -tan state <state> | wc -l`:
- many `CLOSE_WAIT` → **our** code is not closing. Split them by port first: on connections we opened it is a leak (Module 02's `fdleak`), on connections we accepted it is handlers that outlive their clients
- many `TIME_WAIT` → we are closing first, at volume (Chapter 3's ephemeral-port arithmetic)
- many `SYN_SENT` → we are dialing and not completing (blackhole, full accept queue, firewall)
- `ESTABLISHED` with growing `Send-Q` → the peer is not acknowledging (half-open, stalled peer)

**5. Is the transport healthy?** (Chapter 4) — `ss -ti` for per-socket `rtt`, `cwnd`, `retrans`, and the `rwnd_limited`/`sndbuf_limited` flags that say whether throughput is window-bound or network-bound. `nstat -az | grep -i retrans` for fleet-level retransmission rates.

**6. What is actually on the wire?** — `tcpdump`, when the above has not answered it. Below.

**7. Where did the time go in *my* request?** (Chapter 1) — `httptrace`. For a Go service this is often step 2, not step 7, because it attributes latency to DNS/dial/TLS/pool-wait/first-byte without touching the network at all.

## Reading a capture

`tcpdump` is the tool of last resort and first truth. The invocation that answers most questions:

```bash
# -nn: no name resolution; -ttt: delta between packets
tcpdump -i any -nn -ttt 'tcp port 8080'
# capture to a file for Wireshark
tcpdump -i any -nn -s0 -w /tmp/cap.pcap 'host 10.0.4.17'
```

What to look for, mapping back to the module:

| In the capture | Means | Chapter |
|---|---|---|
| `[S]` with no `[S.]` reply, repeating with gaps of 1, 2, 4 s… (from Linux 6.5: 1, 1, 1, 1, 1, 2, 4…) | blackhole / dropped SYN / full accept queue | 3, 5 |
| `[R]` or `[R.]` | abortive close — peer died, aborted, or a middlebox reset it | 3 |
| `[F.]` then `[F.]` then `[.]` | normal graceful close | 3 |
| Repeated identical `seq` | retransmission — loss on the path | 4 |
| `[.]` ACKs with a small `win` | receiver window limiting throughput | 4 |
| ~40 ms gaps in a write-write-read pattern | Nagle + delayed ACK | 4 |
| Large transfers stop after ~1 packet | PMTUD black hole | 2 |

Chapter 3's `handshake` capture is the reference for the normal case; anything that deviates from that shape is the finding. Remember (Module 02, Chapter 4) that `tcpdump` on a busy host is not free and that `strace` is far more expensive — prefer `ss`/`nstat` counters first.

## What to export

The goal is that the next incident is read off a dashboard. From every service in this module's terms:

**Client-side (per upstream):**
- **Connection reuse rate** — the single highest-value metric in the module (Chapter 11). `httptrace.GotConn{Reused}`; a drop reveals the `MaxIdleConnsPerHost` trap, the idle-timeout mismatch, and connection storms at once.
- **Dials per second** and **dial duration** (Chapter 1's stages, split: DNS, TCP, TLS). Attribution, not just a total.
- **Errors by class** — refused / reset / timeout-on-dial / timeout-after-connect, *kept distinct*, because the table above says they have different causes and different retry safety. Collapsing them into "errors" destroys the diagnosis.
- **Request latency split by stage** (`httptrace`) for at least a sampled fraction.

**Server-side:**
- **Accept queue depth and overflows** (`ListenOverflows` — Module 02, Chapter 5).
- **Connection count, and connection age distribution** (churn shows as an age distribution near zero).
- **`CLOSE_WAIT` count** — a leak detector that fires long before descriptor exhaustion.

**Both:**
- **TCP retransmission rate** (`nstat`) — the path's health, and the leading indicator for Chapter 4's throughput collapse.

[Module 15](../15-observability/index.md) builds the observability discipline properly; these are the networking-specific signals it should carry, and every one of them corresponds to a failure this module measured.

## Diagnostic scenarios, compressed

The signatures worth recognizing on sight, each from its chapter:

| Symptom | Likely cause | First check |
|---|---|---|
| Fast `connection refused` | nothing listening (wrong port, crashed) | `ss -tlnp` on the server |
| Connects, then hangs to exactly the client timeout | full accept queue, or slow handler | `ss -tln` `Recv-Q`; server handler latency |
| Connect delays of exactly 1 s / 3 s / 7 s (from Linux 6.5: any whole number up to 5) | SYN retransmission — accept queue full or packet loss | `nstat` ListenOverflows; capture |
| Large responses hang, small ones fine | PMTUD black hole (MTU + blocked ICMP) | `tracepath`; `ping -M do -s` sweep |
| Idle connections die after N minutes | NAT/LB idle timeout | keep-alive setting; path's idle timeouts |
| POSTs fail intermittently after quiet periods | idle-timeout mismatch race | `IdleConnTimeout` vs. LB idle timeout |
| Thousands of `CLOSE_WAIT` | the peer closed, and our side never did | `ss -tan` by local port: our listening port means that handlers outlive their clients, any other port means a missing `Close()` on a call we make |
| Thousands of `TIME_WAIT` on the client | client closes its own connections at volume | reuse connections; let server close |
| p99 doubled, no slow code | pool not reusing (handshake per request) | reuse rate; `MaxIdleConnsPerHost` |
| Throughput far below the link | window-limited (BDP) | `ss -ti` `rwnd_limited`, `cwnd` |
| Throughput collapses with mild loss | loss-based congestion control at high RTT | `ss -ti` retrans; consider BBR |
| One gRPC replica gets all traffic | L4 balancing of one long-lived h2 connection | balancing mode; client-side LB |
| 504 with no backend log | timeout inversion at a proxy | compare LB and handler timeouts |
| New replicas get no traffic | connection pinning / stale discovery | connection lifetime; re-resolution |

## Experiment

The claim under test: *each error class is distinguishable, fast or slow in a characteristic way, and says something specific about what happened.*

```bash
# lab container
go run ./03-networking/failures      # all four classes, with errno and timing
tcpdump -i any -nn -ttt 'host 10.255.255.1' &   # while it runs: the SYN retry schedule
ss -tan | awk '{print $1}' | sort | uniq -c     # the state distribution on this host
nstat -az | grep -Ei 'listen|retrans|reset'     # the counters, as deltas
```

Predict, then look:

1. `failures` case 1 returned in 1 ms and case 3 took 6 s. Explain both durations mechanically (RST versus SYN retransmission). Which duration would you alert on, and why is the *fast* failure the easier incident?
2. Cases 3 and 4 both report `timeout=true` via `net.Error`, but only one means "the server may have done the work". Write the code that distinguishes them in a client (hint: it is *where* the error occurred — dial versus read — not the error's text), and explain why that distinction determines retry safety.
3. Run `failures` with `tcpdump` capturing, and confirm the RST in case 2 and the absence of any reply in case 3. This is the taxonomy on the wire.

## Exercises

1. **Debugging.** An alert fires: 3% of requests to one upstream fail with `connection reset by peer`, always on POSTs, always after quiet periods, and always succeed on manual retry. Give the mechanism, the two configuration values to compare, and the application-level change that makes the residual failures harmless.
2. **Debugging.** A service's dependency calls show a bimodal latency: most 8 ms, a cluster at exactly 1,008 ms and 3,008 ms (the clients run Linux 5.15). Name the mechanism, what it implies about the upstream, and the `ss`/`nstat` evidence you would collect to confirm.
3. **Design.** Specify the networking metrics and alerts for a Go service that calls three upstreams. For each metric, state the failure from this module it detects and the threshold you would alert at. Keep it under eight metrics.
4. **Code review.** A client wraps every network error as `fmt.Errorf("upstream call failed: %w", err)` and logs `err.Error()`. List what diagnostic information is lost, and rewrite the error handling so the taxonomy above survives to the dashboard.

## Common misconceptions

- **"A network error means the network is broken."** `connection refused` means the network *worked* and nothing was listening. Most "network errors" are application or configuration states.
- **"A timeout means the request didn't happen."** A dial timeout means it did not; a timeout *after* connecting means you do not know — and that ambiguity is what idempotency exists for.
- **"Errors are errors; count them together."** Refused, reset, and the two timeouts have different causes and different retry safety. Collapsing them destroys the diagnosis.
- **"Start with tcpdump."** Start with the error class, then `ss` and counters. Capture when the cheap tools have not answered it.
- **"Retrying is safe because the error says it failed."** Only `connection refused` and dial timeouts are unambiguously safe, if nothing was sent before them. The rest need idempotency.

## Interview perspective

This chapter *is* the interview: "walk me through debugging a service that intermittently can't reach its dependency" wants the taxonomy first (what does the error rule out?), the tool order second (`ss` and counters before captures), and the retry-safety implication third. Strong candidates distinguish the two timeout classes unprompted and name the signature-to-cause mappings above on sight. Weak answers begin with `tcpdump` or with "the network is flaky".

## Solution to the prediction

`connection refused`: host **reachable** (it answered with a RST), process **not listening**, request **never processed** — safe to retry. `connection reset by peer`: host reachable, a process *was* there, request **may or may not** have been processed — retry only if idempotent. `i/o timeout`: if it occurred on **dial**, the connection never established, so the request was **not** processed (safe to retry) and you cannot tell whether the host is up; if it occurred **after connecting**, the request was written and you **cannot know** whether it was processed. That post-connect timeout is the ambiguous one, and the ambiguity is precisely why retry safety must come from idempotency rather than from reading the error.

## Summary

- The error class is the first diagnostic: refused (fast, host up, nothing listening, safe to retry), reset (was there, ambiguous), dial timeout (blind, nothing processed), post-connect timeout (ambiguous — the dangerous one).
- Tool order narrows fastest: DNS → path/MTU → `ss -tlnp` accept queue → connection-state distribution → `ss -ti` transport health → capture → `httptrace` for in-request attribution.
- A capture's shapes map directly to this module: repeated SYNs, RSTs, retransmissions, small windows, 40 ms Nagle gaps, and the large-transfer stall of a PMTUD black hole.
- Export: connection reuse rate (the highest-value single metric), dial rate and stage-split latency, errors kept distinct by class, accept-queue overflows, `CLOSE_WAIT` count, retransmission rate.
- Most "network errors" are configuration or application states; the taxonomy tells you which, and only two of the four classes are unambiguously safe to retry.

## Further reading

- [`ss(8)`](https://man7.org/linux/man-pages/man8/ss.8.html), [`nstat(8)`](https://man7.org/linux/man-pages/man8/nstat.8.html), [`tcpdump(1)`](https://man7.org/linux/man-pages/man1/tcpdump.1.html) — manual pages (docs). The filter and state-selector syntax; an hour here pays for itself in every incident.
- [Systems Performance](https://www.brendangregg.com/systems-performance-2nd-edition-book.html), 2nd ed. — Brendan Gregg (book), chapter 10 (Network). The USE method applied to the network, with the counters and their interpretations.
- [Wireshark's TCP Analysis flags](https://www.wireshark.org/docs/wsug_html_chunked/ChAdvTCPAnalysis.html) — Wireshark documentation (docs). What Wireshark labels as retransmission, dup-ACK, zero-window, and out-of-order — the automated version of reading the capture shapes in this chapter.
