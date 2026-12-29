---
title: "Checkpoint · Networking"
sidebar_label: Checkpoint
description: Six incidents that test the request path and its timeouts, TCP throughput, connection pooling, the proxy timeout stack, gRPC balancing and discovery, and reading a capture — attempt each before opening its solution.
---

# Checkpoint · Networking

This checkpoint tests the module's capabilities: tracing a request through every stage and timeout, reasoning quantitatively about TCP throughput, diagnosing connection-pool and discovery failures, and reading the evidence — `ss`, `nstat`, captures, and error classes — the way Chapter 14 organizes it.

Attempt every part in `notes/03-networking/checkpoint.md` before opening a solution. Budget about three hours. Where evidence is ambiguous, say what you would collect next and what each outcome would rule out.

## Part 1 — p99 pinned at the timeout

:::warning[Attempt first]
A Go service calls one internal HTTPS upstream, which speaks only HTTP/1.1. Most of the day the calls take 12 ms. In every traffic peak, their p99 sits at **exactly 5.00 s** — the value of `Client.Timeout` — and the errors say `context deadline exceeded (Client.Timeout exceeded while awaiting headers)`. The upstream's own dashboard shows no errors and the same latency as always. The client code:

```go
var client = &http.Client{Timeout: 5 * time.Second}   // FLAWED: do not copy

func fetch(ctx context.Context, id string) (*Item, error) {
    resp, err := client.Get("https://items.internal/v1/" + id)
    if err != nil {
        return nil, err
    }
    defer resp.Body.Close()
    return decode(resp.Body)
}
```

Evidence from one instance, which has a CPU limit of 0.5:

| | Quiet | Peak |
|---|---|---|
| Calls per second | 250 | 600 |
| p50 / p99 of a call | 12 / 24 ms | 4.5 / 5.00 s |
| CPU used | 0.34 | 0.50 |
| Periods with throttling | 2% | 100% |
| p99 that the upstream measures | 22 ms | 22 ms |

```
# during the peak
ss -tan state time-wait | wc -l      →  24118
ss -tan state established | wc -l    →   1985
nstat -az TcpExtListenOverflows      →      0   (on the upstream)
```

(1) Explain the p99: which resource runs out, what uses it up, and why does the value end at exactly 5.00 s? (2) Explain the 24,118 `TIME_WAIT` sockets, turn them into a rate, and say what else will break if traffic grows. (3) Rewrite the client, with values and reasons. (4) A colleague wants to raise the CPU limit to 1. Name the single metric that would have made the cause obvious on a dashboard, and where it comes from.
:::

<details>
<summary>Solution</summary>

**(1) The p99.** `http.Client` with only `Timeout` set uses `http.DefaultTransport`, whose `MaxIdleConnsPerHost` is **2** (Chapters 8 and 11). In the quiet hours about three calls are in flight (250 × 0.012, Little's Law), and two idle connections are almost enough. In the peak they aren't: many calls find no idle connection and dial, with a **TLS handshake** that costs 1 to 2 ms of CPU on the client alone (Chapter 7). At 400 handshakes per second that is the whole limit of 0.5 CPU. From then on, everything in this process waits for CPU, and it gets worse by itself: the slower the calls are, the more of them are in flight, the fewer find an idle connection, and the more handshakes there are.

The value is exactly 5.00 s because nothing else ends the wait. `Client.Timeout` is an **aggregate** over DNS, dial, TLS, waiting, write, response and body (Chapter 1's table), so it cuts off the call and doesn't say where the time went. The upstream sees 22 ms because its clock starts when it has received the request. Both dashboards are right.

This is not a thought experiment. A test program with this client, a limit of 0.5 CPU and an upstream that needs 10 ms shows it (Go 1.26.6, Linux 6.8, Ryzen 7 5800U on battery power):

| 600 calls per second | CPU | Dials per second | p50 / p99 |
|---|---|---|---|
| `MaxIdleConnsPerHost` 2 (default) | 0.50, the limit | 365–536 | collapses within seconds: more than 5 s |
| `MaxIdleConnsPerHost` 100 | 0.32 | 0–1 | 11 / 23 ms |

**(2) `TIME_WAIT`.** The client closes first, and each closed connection stays in `TIME_WAIT` for 60 s (Chapter 3). So 24,118 / 60 ≈ **400 connections per second** are opened and thrown away. The 1,985 established ones fit as well: 400 per second × 5 s ≈ 2,000 connections whose handshake waits for CPU. What breaks next is the port range: ~28,000 ephemeral ports / 60 s gives a ceiling of **~470 new connections/s to one destination** (Module 02). Past it, `connect` fails with `EADDRNOTAVAIL` ("cannot assign requested address"), an outage with a confusing error.

**(3) The fix.**

```go
var client = &http.Client{Transport: &http.Transport{
    MaxIdleConnsPerHost:   50,               // ≥ peak concurrency to this host (see below)
    MaxIdleConns:          100,
    IdleConnTimeout:       30 * time.Second, // below the upstream/LB idle timeout (Chapter 11)
    TLSHandshakeTimeout:   2 * time.Second,  // names the TLS stage
    ResponseHeaderTimeout: 2 * time.Second,  // names the server stage
    DialContext: (&net.Dialer{Timeout: time.Second}).DialContext,
    // ForceAttemptHTTP2: true, as soon as the upstream speaks HTTP/2
}}

func fetch(ctx context.Context, id string) (*Item, error) {
    ctx, cancel := context.WithTimeout(ctx, 2*time.Second)  // the caller's deadline still counts
    defer cancel()
    req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+id, nil)
    // ... client.Do(req), check the status, decode, and read the body to its end
}
```

Little's Law at the peak: 600/s × 0.012 s ≈ 7 calls in flight. 50 is a large reserve for bursts, and an idle connection costs almost nothing. The old `fetch` also ignored its `ctx`, so a caller that had given up still paid for the call, and it never looked at the status code. And a body that isn't read to the end takes its connection with it (Chapter 11).

**(4) The metric: connection reuse rate** — `httptrace.GotConn{Reused}` (Chapters 1, 11, 14). It falls in every peak, long before the CPU is full, and it also catches the idle-timeout mismatch and connection storms. A CPU limit of 1 moves the collapse to a higher peak and pays twice the CPU for handshakes that nobody needs.

**What a weak answer misses.** Blaming the upstream (its dashboard is honest — it never saw the time). Adding retries (which multiply the dials). Raising `Client.Timeout` (which moves the p99 to the new value). "The pool is too small" without the step from handshakes to CPU: a handshake inside a datacenter takes milliseconds, and milliseconds don't explain five seconds. Only a queue does.

</details>

## Part 2 — 40 Mbps on a 10 Gbps link

:::warning[Attempt first]
A nightly job copies 800 GB between two datacenters, 60 ms RTT apart, over a link benchmarked at 10 Gbps. It achieves **~40 Mbps** and takes 44 hours. The network team insists the link is fine and shows an `iperf3` test reaching 5 Gbps between the same hosts — with `iperf3 -P 128` (128 parallel streams).

From the transfer host while the job runs:

```
ss -ti '( dport = :9000 )'
  cubic rtt:60.2/0.4 mss:1448 cwnd:198 ssthresh:161 bytes_acked:... retrans:0/1843
  rwnd_limited:0ms(0.0%) sndbuf_limited:0ms(0.0%)
```

(1) Compute the throughput this connection can achieve and show it matches 40 Mbps. (2) Explain why `iperf3 -P 128` reached 5 Gbps and why that does not contradict the observation. (3) Identify the mechanism that holds `cwnd` near 200. What packet loss rate is enough for it? (4) Give three fixes on different layers, with the expected effect of each.
:::

<details>
<summary>Solution</summary>

**(1) The arithmetic.** Throughput = window / RTT (Chapter 4). `cwnd` counts segments: 198 × 1,448 bytes = 287 KB per round trip of 60.2 ms, so 4.8 MB/s = **38 Mbps**. (And 800 GB at 5 MB/s are 160,000 s, the 44 hours.) The connection is **window-limited at about 300 KB**, nowhere near the bandwidth-delay product a 10 Gbps × 60 ms link requires (10e9/8 × 0.06 = **75 MB**). And `rwnd_limited:0%` with `sndbuf_limited:0%` says it is **not** the receive window or the send buffer — the limit is **cwnd**, i.e. congestion control.

**(2) Why `-P 128` reached 5 Gbps.** Each of the parallel TCP streams gets its own cwnd, so the aggregate window is 128× a single stream's: 128 × 38 Mbps = 4.9 Gbps. Per stream, the network team measured the same 40 Mbps as the job. Parallelism multiplies throughput on a high-BDP lossy path without fixing any single stream — which is exactly why a parallel `iperf3` proves the *link* is fine and says nothing about whether *one* connection can use it. The network team's test and the job's experience are both correct; they measure different things. (This is a genuinely common argument, and knowing why both sides are right is the useful skill.)

**(3) The mechanism.** `retrans:0/1843` — 1,843 retransmissions — with CUBIC (loss-based, Chapter 4). Each loss cuts cwnd by 30% (from about 230 to `ssthresh:161`), and then it climbs again slowly, at 60 ms per step. So cwnd saws up and down around 200: throughput ≈ `MSS/(RTT·√loss)` (the Mathis relationship). Solve it for the loss: √loss = 1,448 / (0.0602 × 4.8 MB) = 0.005, so loss ≈ 0.0025%, **one packet in 40,000**. Nobody would call this link lossy, and it still costs 99.6% of the bandwidth. Chapter 4 measured a **collapse of about 100×** at 1% loss and 50 ms RTT. The path has a tiny random loss, and the algorithm treats all of it as congestion.

**(4) Three fixes.**
- **Transport/algorithm**: switch to **BBR** (`net.ipv4.tcp_congestion_control=bbr`). BBR models bandwidth and RTT rather than treating loss as congestion, so random loss does not collapse the window. On exactly this profile it commonly recovers multiples of throughput — the highest-leverage single change.
- **Application**: use **parallel streams** (what `iperf3 -P 128` demonstrated) — chunk the transfer across N connections. Multiplies the aggregate window; also the standard trick in bulk-transfer tools. Simple, no kernel changes, but N connections of state.
- **Path/config**: **find and fix the loss** (the real cure — check for a congested hop, a bad optic or cable, or a shaper), and ensure window scaling is on with large `tcp_rmem`/`tcp_wmem` maxima so the window *can* reach the 75 MB BDP once loss is addressed.

**What a weak answer misses.** Concluding "the link is slow" (it is not). Raising socket buffers alone (the socket is cwnd-limited, not rwnd-limited — `ss` says so explicitly). Missing why parallel streams changed the result. Not naming loss-based congestion control as the mechanism.

</details>

## Part 3 — POSTs fail after quiet periods

:::warning[Attempt first]
A payments service calls a partner API through a cloud load balancer. About 0.4% of POSTs fail with `EOF` or `connection reset by peer`; GETs to the same API never fail. Failures cluster after periods of low traffic. A manual retry always succeeds. The client uses a shared, tuned `http.Transport` with `MaxIdleConnsPerHost: 100`, `IdleConnTimeout: 90 * time.Second` (the default). The LB's documented idle timeout is 60 s.

(1) Explain the mechanism precisely, including why GETs are unaffected. (2) Explain why the failure rate is *low* rather than affecting every post-idle request. (3) Give the configuration fix and the application-level fix, and say why both are needed. (4) This service processes payments — what property must the POST have before *any* retry (yours or the transport's) is acceptable?
:::

<details>
<summary>Solution</summary>

**(1) The mechanism.** The LB closes idle connections at 60 s; the client keeps them for 90 s (Chapter 11). So the pool holds entries the LB has already closed. Normally Go's transport notices the peer's FIN on an idle pooled connection, discards the entry, and dials — silently, with no error (Chapter 11 measured exactly this: 4 requests, 4 dials, zero errors). The failures come from the **race**: if the request is taken from the pool and written *before* the FIN has been processed, the write succeeds (Chapter 3: a write to a closed peer succeeds), the LB's RST comes back, and the read fails with `EOF`/`connection reset`. Go's transport then **retries automatically — but only requests it deems safe**: GET, HEAD, OPTIONS, TRACE, or any request with an `Idempotency-Key` header (**[Implementation detail]**, `isReplayable` in `net/http`, Go 1.26). **A plain POST is not retried**, so it surfaces to the caller. GETs hit the same race and are transparently retried, which is why they "never fail".

**(2) Why only 0.4%.** The race window is small — it requires the request to arrive in the interval between the LB sending its FIN and the client's transport processing it. Most post-idle requests find the entry already reaped (the silent-churn path) and simply re-dial. The failures are the narrow timing overlap, which is why the symptom is a low, maddening, load- and timing-dependent rate rather than a clean failure after every idle period.

**(3) Both fixes.**
- **Configuration**: set `IdleConnTimeout` **below the shortest idle timeout on the path** — here 30–45 s against the LB's 60 s. Then the *client* always closes first and never holds an entry the LB has killed, which eliminates both the churn and the race. (Also audit for other idle timeouts on the path: the backend's `IdleTimeout`, a NAT (Chapter 2), a sidecar.)
- **Application**: make the POST **idempotent** — an idempotency key the partner honours (or your own dedupe on their response), so a retry is safe. Then you can retry it yourself with a budget ([Module 6](../06-go-production/10-client-resilience.md)) instead of failing the payment.

Both are needed because configuration shrinks the window but cannot close it: connections can die at any moment for other reasons (LB restart, network event, Chapter 3's half-open), and a payment POST that cannot be retried safely is one packet loss away from a failed payment regardless of timeouts.

**(4) The property: idempotency.** A retried POST must not double-charge — which requires an idempotency key or an equivalent dedupe (Module 01's failure-first chapter, formalized in [Module 11](../11-distributed-foundations/05-delivery-semantics.md)). Note that this is forced by the *ambiguity* of the failure (Chapter 14): `connection reset` after the request was written means you **cannot know** whether the partner processed it. Without idempotency, neither retrying nor not-retrying is safe — you are choosing between a double charge and a lost payment. Go takes the header at its word: set `Idempotency-Key`, and the transport repeats the POST by itself. So send it only if the partner really honours it.

**What a weak answer misses.** Assuming the error means the request was not processed. "Just retry" without idempotency. Raising `IdleConnTimeout` (backwards). Missing that GETs are retried by the transport, which is the whole reason the symptom is POST-only and the best clue in the report.

</details>

## Part 4 — 504s the backend never logged

:::warning[Attempt first]
Clients report 504s on one endpoint at ~2% of requests. The backend's access log shows those requests completing with **200** in 11–14 s. The path is: client (30 s timeout) → L7 load balancer (backend timeout 10 s) → service (no handler deadline; `ReadTimeout`/`WriteTimeout` unset; a DB query that can take 15 s).

During the incident the service's DB connection pool is saturated and its goroutine count is elevated.

(1) Explain the 504s and the 200s in the backend log. (2) Explain the saturated DB pool and elevated goroutines — what is the backend doing at t = 12 s? (3) Give the ordering rule this violates and the code change that fixes the waste. (4) Why might this incident *spread* to other endpoints, and what does that make it an instance of?
:::

<details>
<summary>Solution</summary>

**(1) 504 and 200.** The LB's backend timeout is 10 s; the handler takes 11–14 s. At 10 s the LB gives up and returns **504** to the client, closing its connection to the backend (Chapter 12). The backend, which does not check for client disconnection, **keeps working** and finishes at 11–14 s, logging **200** for a response nobody received. The two logs are both truthful and describe different events — the classic timeout-inversion signature.

**(2) At t = 12 s.** The handler is still executing: still holding a **DB connection** from the pool, still holding a goroutine, still consuming CPU — doing *orphaned work* for a client that left two seconds ago. Under 2% of requests at load, these orphans accumulate: each one occupies a pool slot for an extra 1–4 s beyond when it mattered, which saturates the pool, which makes *other* requests wait for a connection, which makes them slower, which makes more of them exceed 10 s.

**(3) The rule and the fix.** **Timeouts must decrease inward**: client (30 s) > LB (10 s) > handler deadline (should be < 10 s, e.g. 8 s). Here the innermost stage is effectively unbounded, which is the inversion. The code change is to **honour cancellation and propagate the deadline**:

```go
func handler(w http.ResponseWriter, r *http.Request) {
    ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)  // inside the LB's 10 s
    defer cancel()
    row := db.QueryRowContext(ctx, q, id)   // cancelled when the client disconnects OR at 8 s
    ...
}
```

`r.Context()` is cancelled by `net/http` when the client connection closes, so the DB query is cancelled at ~10 s (when the LB gives up) instead of running to 14 s — returning the pool slot immediately. The explicit 8 s bound makes the service fail *before* the LB does, so the client gets a meaningful 503/504 from the service with a trace, rather than an opaque LB 504.

**(4) Why it spreads.** Orphaned work consumes a *shared* resource — the DB pool — so requests to **other** endpoints that need the same pool now wait, slow down, and start exceeding their own timeouts, generating more orphans. That is a positive feedback loop: it is a **cascading / metastable failure** (Module 01, [Module 10](../10-scalability/11-metastable-failures.md), [Module 17](../17-reliability/07-cascades.md)). It is also why the fix must remove the *waste* (cancellation) and not merely raise the LB timeout, which would enlarge the orphan window.

**What a weak answer misses.** Raising the LB timeout to 20 s (more orphaned work, later failure). Blaming the DB. Not noticing that `r.Context()` already carries the disconnect signal. Missing the shared-resource contagion.

</details>

## Part 5 — the replicas that got no traffic

:::warning[Attempt first]
A gRPC service is scaled from 3 to 12 replicas during a traffic surge. Over the next 40 minutes: the 3 original pods stay at ~95% CPU, the 9 new pods sit near idle, and overall latency does not improve. The service is behind a Kubernetes `Service` (cluster IP, L4) and clients are Go gRPC clients using the default configuration with long-lived connections.

(1) Explain, with the two mechanisms involved, why the new replicas get no traffic. (2) Why would this *not* have happened with plain HTTP/1.1 clients? (3) Give three fixes at different layers and the trade-off of each. (4) A colleague proposes "restart all the clients" — why does that work, and why is it not a fix?
:::

<details>
<summary>Solution</summary>

**(1) Two mechanisms.** First, **gRPC runs over HTTP/2** and multiplexes *all* of a client's calls over **one long-lived TCP connection** (Chapter 9). Second, the Kubernetes cluster-IP Service is **L4** — it balances *connections*, choosing a backend at connection-establishment time and then relaying that connection's bytes forever (Chapter 12). So each client picked a backend once, when it connected, and every call since has gone there. Adding replicas changes the Endpoints list, but **nothing causes an existing connection to move** — and Chapter 13's point applies: the propagation window is dominated by **connection lifetime**, not by discovery freshness. With long-lived gRPC connections and no re-resolution, the new pods can stay idle **indefinitely**, which is what 40 minutes of idle demonstrates.

**(2) Why HTTP/1.1 differs.** HTTP/1.1 cannot multiplex (Chapter 8), so a client under concurrency holds a *pool of many connections* and opens new ones as load rises; each new connection is independently balanced by the L4 Service, and connections churn (idle timeouts, pool limits), so the backend distribution re-randomizes continuously. It balances acceptably **by accident** — a side effect of having many short-ish connections rather than one long one.

**(3) Three fixes.**
- **Client-side balancing** (gRPC layer): use a resolver that returns all endpoints and `round_robin` — e.g. a **headless Service** (DNS returns pod IPs, Chapter 6) with `grpc.WithDefaultServiceConfig` selecting `round_robin`, so the client connects to *all* backends and distributes calls. Trade-off: the client must handle discovery and rebalancing. And it notices new pods only when it asks DNS again, which grpc-go does after a broken connection and not on a timer, so this fix needs the third one as well.
- **L7 / gRPC-aware proxy** (infrastructure layer): a mesh sidecar or gRPC-capable ingress balances *streams*, not connections (Chapter 12). Trade-off: a proxy per pod or a shared L7 hop — operational weight, an extra hop, but language-agnostic and centrally controlled.
- **Bounded connection lifetime** (blunt but effective): set `MaxConnectionAge` in the gRPC server's keepalive parameters, forcing periodic reconnection so rebalancing happens within the age bound. Trade-off: reconnection churn and a handshake cost on a schedule; it bounds the imbalance window rather than eliminating it — but it is the one fix that needs neither a new client nor a new component.

**(4) Restarting clients.** It works because it forces every client to re-dial, and the L4 Service balances the new connections across all 12 endpoints — the imbalance is a property of *existing* connections, and destroying them destroys it. It is not a fix because it is manual, it must be repeated after *every* scale-out (and after every deploy of the backend), it causes a connection storm (Chapter 11), and it leaves the system in the same state the next time capacity is added — precisely when you are least able to afford a manual intervention.

**What a weak answer misses.** Blaming Kubernetes' Service as "broken" (it balances connections, as documented). Proposing more replicas. Not distinguishing connection-level from stream-level balancing. Missing that connection lifetime, not DNS TTL, is the dominant term.

</details>

## Part 6 — read the capture

:::warning[Attempt first]
A service's calls to an internal API intermittently take exactly ~1.0 s or ~3.0 s longer than normal; the rest are fast. (Both hosts run Linux 5.15.) A capture on the client, filtered to one slow call (`tcpdump -i any -nn -ttt`), shows:

```
 00:00:00.000000 IP 10.0.1.5.51234 > 10.0.4.17.8443: Flags [S], seq 1043, win 64240, options [mss 1460,sackOK,TS val ... ,nop,wscale 7]
 00:00:01.024113 IP 10.0.1.5.51234 > 10.0.4.17.8443: Flags [S], seq 1043, win 64240, options [mss 1460,sackOK,TS val ... ,nop,wscale 7]
 00:00:00.003217 IP 10.0.4.17.8443 > 10.0.1.5.51234: Flags [S.], seq 88021, ack 1044, win 65160, options [mss 1460,sackOK,TS val ... ,nop,wscale 7]
 00:00:00.000041 IP 10.0.1.5.51234 > 10.0.4.17.8443: Flags [.], ack 1
 ...
```

On the server host:

```
nstat -az | grep -i listen
TcpExtListenOverflows           2841    0.0
TcpExtListenDrops               2841    0.0
ss -tln
State   Recv-Q  Send-Q   Local Address:Port
LISTEN  4097    4096         0.0.0.0:8443
```

(1) Read the capture: what happened, and why exactly 1.0 s (and sometimes 3.0 s)? (2) What do the server's two pieces of evidence say? (3) What is the server actually doing wrong — and is it the *network*? (4) Give the immediate mitigation and the real fix, and name one metric that would have alerted before users noticed.
:::

<details>
<summary>Solution</summary>

**(1) The capture.** The client sent a SYN at t=0 and got **no reply**. It retransmitted the SYN **1.024 s later** (the SYN retransmission schedule up to Linux 6.4, Module 02, Chapter 5: ~1 s, then ~2 s more, then ~4 s — so the observed extra latencies of ~1 s and ~3 s are the first and second retransmissions). The *second* SYN was answered in 3 ms, and the handshake completed normally. So the connection eventually succeeded; the latency is entirely the retransmission wait. Note what is **absent**: no RST (which would be `connection refused`, Chapter 14) — the first SYN was **silently dropped**.

**(2) The server's evidence.** `ss -tln` shows `Recv-Q 4097 / Send-Q 4096` on the listening socket: for a LISTEN socket these are the **accept queue depth and its limit** (Module 02, Chapter 5) — the queue is **full**. `TcpExtListenOverflows 2841` counts SYNs dropped because of exactly that. The kernel completed handshakes into the accept queue faster than the application called `Accept`, the queue filled, and further SYNs were dropped silently — which is precisely what the client's capture shows from the other side.

**(3) What is wrong.** **Not the network.** The application is not accepting fast enough: its accept loop is starved or blocked. Candidates, in order: the process is CPU-throttled (Module 02's cgroup quota — the 87 ms-per-period stall would do it), a long GC pause (Module 04), descriptor exhaustion making `accept` fail and back off (Module 02's `fdleak`), or an accept loop doing work inline instead of handing off to a goroutine. The queue being *exactly* at its limit with a steadily climbing overflow counter says the application is persistently behind, not momentarily bursty.

**(4) Mitigation and fix.** *Immediate:* raise the backlog (`net.core.somaxconn`, which Go's listener reads — Module 02, Chapter 5) to absorb bursts, and add capacity/replicas to reduce arrival rate per instance. This buys time; it does **not** fix a persistently-slow accept loop — a bigger queue just means clients wait longer before being dropped ([Module 10](../10-scalability/08-backpressure-and-flow-control.md): a queue absorbs bursts, not sustained excess). *Real fix:* find why accepts are starved — check `cpu.stat` throttling, GC pause times, open descriptors against the limit, and whether the accept loop hands connections to goroutines immediately. *Metric:* **accept-queue overflows** (`TcpExtListenOverflows`, Chapter 14's list) — a counter that should be zero and whose first nonzero reading is this incident, well before the latency became visible to users. Accept-queue *depth* as a gauge is the leading indicator.

**What a weak answer misses.** Reading "no reply then retry" as packet loss in the network rather than a deliberate kernel drop. Missing that `Recv-Q` means something different on a LISTEN socket. Recommending a client-side timeout increase. Treating a bigger backlog as the fix rather than the mitigation.

</details>

## Rubric

| Capability | Weak | Adequate | Strong |
|---|---|---|---|
| The request path and timeouts | "Add a timeout" or "add CPU" | Finds the pool default | Gets from the pool to handshakes to CPU to a queue, explains the exact 5.00 s, reconfigures with values, names the reuse metric |
| TCP throughput | "The link is slow" | Mentions window/BDP | Computes window/RTT, reads `ss -ti` flags, identifies loss-based control, three layered fixes |
| Connection pooling | Raises a timeout | Finds the mismatch | Explains churn-vs-race, why only POSTs fail, and requires idempotency for the residual |
| Proxy timeout stack | Raises the LB timeout | Finds the inversion | Orders timeouts, uses `r.Context()` to kill orphaned work, explains the shared-resource cascade |
| Balancing and discovery | "Add replicas" | Knows L4 balances connections | Names both mechanisms (h2 multiplexing + connection pinning), three layered fixes, why restart is not a fix |
| Reading evidence | Guesses from the symptom | Reads the capture | Maps capture + `nstat` + `ss` to one mechanism, distinguishes drop from refusal, mitigation vs. fix |

Strong on four or more: proceed to Module 04. Adequate on most: reread the chapters behind the weak parts, note them in the knowledge map, and proceed. Weak on two or more: redo those parts after running the module's experiments again with the chapter beside you.

## After the checkpoint

Update the [Knowledge Map](../00-orientation/08-knowledge-map.md) with Module 03's concepts and any weak areas. Add to the [Engineering Checklist](../00-orientation/09-engineering-checklist.md) the questions this module taught you to ask — what the reuse rate is, what every idle timeout on the path is, which errors are safe to retry. Then start [Module 04 · Go Runtime](../04-go-runtime/index.md), which goes underneath the `net/http` and goroutine machinery this module has been using.

The [Stage 1 grand checkpoint](./19-grand-checkpoint-stage-1.md) combines this module with the two before it. Leave a few days between the two, and build P1.1 to P1.3 first.
