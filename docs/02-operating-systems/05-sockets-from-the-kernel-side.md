---
title: "Sockets from the kernel side"
description: What a socket costs the kernel, how the listen backlog accepts connections your program never sees, why a client can run out of ports at a few hundred connections per second, and which options Go sets on every socket.
---

# Sockets from the kernel side

Clients report connection timeouts to a service whose CPU is at 30%, whose handlers are fast, and whose logs show nothing. `ss -tln` on the host shows the listening socket's queue full: the kernel has completed a few thousand TCP handshakes that the application has not yet called `accept` on, because its accept loop is stuck behind a lock. The clients' connections are "established" as far as TCP is concerned and will never be served. Elsewhere, a client service that opens a fresh connection for every request starts failing with `cannot assign requested address` at 470 requests per second, on a machine that is otherwise idle.

Module 03 covers TCP as a protocol — handshakes, windows, congestion, retransmission. This chapter is the kernel's side of a socket: the object it creates, the queues it maintains on your behalf, the memory it charges, the states it holds after you are done, and the options Go sets without asking. These are the mechanisms behind the two incidents above, and they are visible with one tool.

:::tip[Predict first]
A Go program calls `net.Listen("tcp", ":8080")` and then never calls `Accept`. Twenty clients try to connect. How many succeed, and what happens to the rest — an error, a hang, or something else? Separately: a client opens and closes 3,000 connections to a local server in under a second. How many sockets does the kernel hold afterwards, and for how long? What is the maximum sustained rate of such connections to one destination from one source address?
:::

## What `socket()` creates

`socket(2)` returns a descriptor (Chapter 3) pointing at a kernel object — for TCP, a `struct sock` with its protocol state, two buffers (receive and send), a pointer to the network stack's routing decisions, timers, and a place in one or more hash tables so that arriving packets can find it. Idle, it costs a few kilobytes of kernel memory. Under load it costs whatever is sitting in its buffers, which can be megabytes per connection for a bulk transfer.

A **listening** socket is different: it does not carry data. `listen(2)` turns it into an acceptor with two queues, and it is those queues that the opening story is about.

## The two queues behind `listen`

When a client's SYN arrives at a listening socket, the kernel — not your program — runs the handshake. It keeps the half-open connection in the **SYN queue** (bounded by `net.ipv4.tcp_max_syn_backlog`), replies SYN-ACK, and when the client's ACK arrives, moves the now-established connection to the **accept queue**. `accept(2)` merely dequeues from the accept queue and returns a descriptor. The client's `connect` returns success when *its* side of the handshake completes — which happens whether or not your program ever accepts. **[Guaranteed]** by TCP's design; the application is not in the handshake at all.

The accept queue's length is the `backlog` argument to `listen`, capped by `net.core.somaxconn` (default 4,096 since kernel 5.4, previously 128 — **[Implementation detail]**). Go's `net.Listen` reads `/proc/sys/net/core/somaxconn` and passes that as the backlog (**[Implementation detail]**, `net/sock_linux.go`, `maxListenerBacklog`), so a Go listener's queue is as deep as the system allows.

When the accept queue is full, the kernel's default behavior (`net.ipv4.tcp_abort_on_overflow=0`) is to **drop** the client's final ACK — or the SYN itself — and say nothing. The client, having heard nothing, retransmits its SYN. Up to Linux 6.4 this happens 1, 3, 7, 15 … seconds after the start, with doubling intervals. Since 6.5, the first retries come one second apart (`tcp_syn_linear_timeouts`, default 4): measured on 6.8, at 1, 2, 3, 4, 5, 7, 11 and 19 seconds (**[Implementation detail]**). From the client's point of view: a connect that takes a whole number of seconds, or times out. If only the final ACK was dropped, it is worse: `connect` has already succeeded, and the client waits on a connection that the server does not know ([Module 10](../10-scalability/04-horizontal-vs-vertical.md) measures this). From the server's point of view: nothing in the logs, because nothing reached the application. Measured, with the system limit lowered to 8 so the effect is immediate (`docker run --sysctl net.core.somaxconn=8`) and a listener that never accepts:

```
listening on 127.0.0.1:33011 and never accepting
client  1: connected in 0s
...
client  8: connected in 0s
client  9: connected in 1ms
client 10: FAILED after 4.004s: dial tcp 127.0.0.1:33011: i/o timeout
client 11: FAILED after 4.004s: dial tcp 127.0.0.1:33011: i/o timeout
--- ss -tln while clients are queued ---
LISTEN 9      8          127.0.0.1:33011      0.0.0.0:*
```

Nine connections succeeded against a backlog of eight (the kernel allows backlog + 1, **[Implementation detail]**), and every subsequent client waited its full 4-second dial timeout. `ss -tln` shows it directly: for a listening socket, **`Recv-Q` is the current accept-queue depth and `Send-Q` is its limit**. `9 / 8` is a full queue. In production, `ss -tln` showing `Recv-Q` at or near `Send-Q` on your listener means your application is not accepting fast enough — and clients are timing out while your metrics look fine. The kernel also counts these events: `nstat -az TcpExtListenOverflows TcpExtListenDrops`.

What makes an accept loop fall behind? The loop itself is fast; what stalls it is the process — a stop-the-world GC pause (Module 04), a thread starved by a CPU quota (Chapter 10), descriptor exhaustion making `accept` fail and back off (Chapter 3), or, in a server that does work inline before returning to `Accept`, that work. Go's `net/http` accepts in a tight loop and hands each connection to a goroutine, which is the right shape; the stalls come from the runtime and the host.

With a default backlog of 4,096, a burst of connections ten times that size — a thundering herd of clients reconnecting after a restart — overflows the queue no matter how fast the loop is. The queue absorbs bursts; it does not absorb sustained excess. [Module 10](../10-scalability/08-backpressure-and-flow-control.md) makes that argument for every queue.

## What a connection costs

A connection is a `struct sock` plus its buffers plus its place in the hash tables — roughly 2–4 KiB idle. The buffers grow with traffic: Linux **autotunes** each TCP socket's receive and send buffers between the bounds in `net.ipv4.tcp_rmem` and `tcp_wmem` (typically `4096 131072 6291456`: minimum, initial, maximum), so a connection moving bulk data can hold several megabytes in each direction. `ss -tmi` shows a socket's memory (`skmem:(r…,rb…,t…,tb…)` — receive queue bytes and buffer size, transmit queue bytes and buffer size); `/proc/net/sockstat` shows the total (`TCP: inuse … mem …`, the latter in pages); `net.ipv4.tcp_mem` sets the system-wide pressure thresholds beyond which the kernel starts shrinking buffers.

The application side adds its own per-connection cost. Measured with 5,000 idle connections held by one Go process (both ends, so 10,000 sockets):

```
start                        threads=6     VmRSS=4380 kB      VmSize=1598792 kB
5000 connections established in 1.757s (mode=goroutine)
idle connections held        threads=11    VmRSS=27800 kB     VmSize=1974852 kB
```

About 23 MB of RSS for 10,000 socket ends — **roughly 2.3 KiB per end in the Go process** (a goroutine stack, a `net.Conn`, a poll descriptor), plus the kernel's few KiB per socket that RSS does not show. Estimation: 100,000 idle connections cost a Go service on the order of 250 MB of RSS and the kernel a few hundred MB more; the buffers under load are extra. Chapter 6 shows why threads stayed at 11.

## `TIME_WAIT` and running out of ports

When a connection closes, the side that closes first enters **`TIME_WAIT`** and holds the connection's 4-tuple (source address and port, destination address and port) for 60 seconds — `TCP_TIMEWAIT_LEN`, a compile-time constant in Linux, not tunable (**[Implementation detail]**; `net.ipv4.tcp_fin_timeout`, which people change believing it controls this, is the timer for `FIN_WAIT_2`). The wait exists so that delayed packets from the old connection cannot be mistaken for a new connection on the same tuple, and so that the final ACK can be retransmitted if lost. Measured — a client opens and closes 3,000 connections to a local server:

```
opened and closed 3000 connections in 380ms; now run: ss -tan state time-wait | wc -l
TIME_WAIT sockets: 3000
ephemeral port range: 32768	60999
```

Three thousand sockets in `TIME_WAIT`, each holding an ephemeral port for a minute. The **ephemeral port range** is 32,768–60,999 by default: **28,232 ports**. A client that opens connections to one destination address and port, closing each itself, can therefore sustain at most **28,232 / 60 s ≈ 470 new connections per second** before every port is in `TIME_WAIT` and `connect` fails with `EADDRNOTAVAIL` — `cannot assign requested address`. That is the second opening story, and it strikes at a load that looks trivially small.

The fixes, in order of correctness:

1. **Reuse connections.** Keep-alive pools (`http.Transport`, database pools, gRPC channels) make the problem disappear by not creating connections. This is the real fix; the rest are mitigations.
2. **Let the server close first.** `TIME_WAIT` belongs to the closer. A server closing first holds the tuples on *its* side, where the local port is always the same one and the limit is memory (`net.ipv4.tcp_max_tw_buckets`) rather than ports. HTTP servers that close idle connections are doing this deliberately.
3. **`net.ipv4.tcp_tw_reuse`** lets the kernel reuse a `TIME_WAIT` socket for a new *outgoing* connection when TCP timestamps make it safe. Its default became `2` (loopback only) in recent kernels; `1` enables it for all destinations (**[Implementation detail]**). Safe with timestamps, and widely used on proxies.
4. **Widen `ip_local_port_range`** to `1024 65535`: 64,000 ports instead of 28,000 — a 2× reprieve, not a solution.
5. **More source addresses**, for proxies that must open many connections: the tuple includes the source address, so each address is another 28,000 ports.

What not to do: set `SO_LINGER` with a zero timeout to make close send `RST` instead of `FIN`, avoiding `TIME_WAIT` by abandoning TCP's guarantees about the last data. It works until the day a truncated response matters.

## The options Go sets

Every socket Go creates gets configured with a burst of `setsockopt` calls — ten per connection in Chapter 4's trace. The ones that matter operationally (**[Implementation detail]** throughout; the source is `net/sockopt_linux.go`, `net/tcpsockopt_*.go`):

- **`TCP_NODELAY` on**, disabling Nagle's algorithm, for every TCP connection. Nagle holds small writes until the previous segment is acknowledged, which interacts with the receiver's delayed ACK to produce 40 ms stalls on write-write-read patterns. Go disables it so each write goes out immediately; the cost is more, smaller packets when you make many small writes — which you should not be doing anyway (Chapter 4's buffering rule).
- **Keep-alive on** with a 15-second idle time by default (30 seconds in `http.DefaultTransport`; `net.Dialer.KeepAlive`, and since Go 1.23 the finer-grained `KeepAliveConfig`: idle, interval, and count), so that a dead peer is detected within a few minutes rather than never. Kernel defaults are two *hours*.
- **`SO_REUSEADDR` on listeners**, so a server can rebind its port while old connections linger in `TIME_WAIT`. Without it, a restart fails with `address already in use` for a minute.
- **`SO_REUSEPORT` available but not default**: multiple processes can bind the same port and the kernel load-balances accepts among them; set it through `net.ListenConfig.Control`. Useful for zero-downtime restarts and multi-process servers.
- **Non-blocking mode** on everything, and registration with the poller (Chapter 6).

## Refused, reset, timed out

Three ways a connection fails, each with a kernel-level cause worth knowing before Module 03's full taxonomy:

- **`connection refused`** — a `RST` came back from the destination because no socket is listening on that port. Fast, unambiguous: the host is up, the service is not.
- **`connection reset by peer`** — a `RST` arrived on an established connection: the peer's process died (the kernel resets its connections), the peer closed with unread data in its receive buffer, or a middlebox (firewall, load balancer) lost track of the connection and reset it.
- **`i/o timeout` / `connection timed out`** — no response at all: the accept queue was full and the SYN was dropped (this chapter), a firewall silently discards packets, or the network lost them. Timeouts are the ambiguous failure, and the only one whose cause the client cannot infer.

## Tools

```bash
ss -tlnp                               # listeners: Recv-Q = accept-queue depth, Send-Q = backlog
ss -tanp state established | wc -l     # established connections (add -p to map to processes)
ss -tan state time-wait | wc -l        # TIME_WAIT count
ss -tan state close-wait               # connections the peer closed and we have not (a leak: Chapter 3)
ss -tmi                                # per-socket memory and TCP info (rtt, cwnd, retrans)
ss -s                                  # summary by state
cat /proc/net/sockstat                 # sockets and kernel memory in use
nstat -az | grep -Ei 'listen|retrans|reset'   # overflow, retransmission, reset counters
sysctl net.core.somaxconn net.ipv4.ip_local_port_range net.ipv4.tcp_tw_reuse
```

`ss` replaced `netstat` and is faster on hosts with many sockets; learn its state filters. `nstat` reads the same counters `netstat -s` did, but as a delta since the last call, which is what you want during an incident.

## Experiment

The claim under test: *the kernel accepts connections without the application; the accept queue's depth and limit are visible in `ss`; the closer pays `TIME_WAIT`; ports run out at a few hundred connections per second.*

```bash
# in a container started with --sysctl net.core.somaxconn=8
go build -o /tmp/backlog ./02-operating-systems/backlog
/tmp/backlog -clients 14 -timeout 4s & sleep 6; ss -tln; wait

go run ./02-operating-systems/timewait -conns 3000 & sleep 3
ss -tan state time-wait | wc -l; cat /proc/sys/net/ipv4/ip_local_port_range; wait

go run ./02-operating-systems/c10k -n 5000 & sleep 3; cat /proc/net/sockstat; ss -tmi | head; wait
```

Predict, then change:

1. Run `backlog` with `-clients 30 -timeout 20s`. When do the queued clients' connects complete, and what pattern do the delays follow? Compare with the SYN retransmission schedule.
2. Modify `timewait` so the *server* closes first (write a byte from the server and have the client wait for it before the server closes). Where is `TIME_WAIT` now, and how many ports does the client hold?
3. Raise `-conns` in `timewait` to 30,000. What error appears, at which connection, and after how long can you run it again?
4. In `c10k`, send 1 MB through each of 100 connections without reading it on the other side, then look at `ss -tmi` and `/proc/net/sockstat`. Where did the data go, and how much kernel memory does it occupy?

## Exercises

1. **Debugging.** A service's clients see connect times of exactly 1 s or 3 s for a minute after each deploy, then normal. The server's CPU is low. Explain the mechanism, name the `ss` and `nstat` evidence, and propose two fixes on different layers.
2. **Estimation.** A proxy opens a new upstream connection per request to one upstream at 2,000 requests per second, closing each after the response. How long until it fails, and with what error? Which of the five fixes would you apply, and what does each buy in connections per second?
3. **Design.** A service must hold 200,000 idle WebSocket connections per instance. Estimate kernel and user-space memory, list the sysctls and limits that must be raised (`somaxconn` is not one of them — say why), and identify the first thing that breaks when the instance restarts and all 200,000 clients reconnect within ten seconds.
4. **Reading.** In `net/tcpsock.go` and `net/tcpsockopt_unix.go`, find where `TCP_NODELAY` and keep-alive are set, and in `net/dial.go` the default keep-alive values. Then find `maxListenerBacklog` in `net/sock_linux.go` and what it does when `/proc` is unreadable.
5. **Reasoning.** Explain why `TIME_WAIT` must be on the side that closes first, using a delayed-packet scenario, and what could go wrong if `SO_LINGER` with a zero timeout were used to skip it.

## Common misconceptions

- **"If my server is slow to accept, clients get an error."** They get a successful connect (the kernel completed the handshake) followed by silence, or a SYN that is dropped and retried after one or more seconds. Silence, not errors.
- **"`tcp_fin_timeout` controls `TIME_WAIT`."** It controls `FIN_WAIT_2`. `TIME_WAIT` is a 60-second constant in Linux.
- **"Ports run out at 65,535 connections."** Ports run out at ~28,000 *per destination per minute* for a client that closes its own connections, which is ~470 per second.
- **"Nagle is on by default."** In C, yes. Go turns it off on every TCP connection.
- **"`ss` and `netstat` are the same."** `ss` reads the kernel's socket tables directly and filters by state; `netstat` is deprecated and slow on busy hosts.

## Interview perspective

"Clients time out but the server is idle" is a classic diagnostic question; the strong answer goes to `ss -tln` and the accept queue before anything else, and knows the SYN retry schedule explains the exact delays. "Why does a client run out of ports?" wants `TIME_WAIT`, the 4-tuple, the 28k/60 s arithmetic, and the ordered list of fixes with connection reuse first. Weak answers raise `somaxconn` for the port problem or lower `tcp_fin_timeout` for `TIME_WAIT`.

## Solution to the prediction

With the default backlog (4,096) all twenty succeed and sit in the accept queue, unserved, indefinitely; with a backlog of 8, **nine succeed** and the rest **hang** through SYN retransmissions until their dial timeout — no error is sent. After 3,000 quick client-side connections: **3,000 sockets in `TIME_WAIT` for 60 seconds**, and the sustained ceiling to one destination is **about 470 connections per second** (28,232 ports ÷ 60 s).

## Summary

- The kernel completes handshakes into the listen socket's accept queue without the application; `accept` only dequeues; the queue is `somaxconn` deep (4,096 default) and Go uses that value.
- A full accept queue drops SYNs silently; clients retry after 1, 3, 7 … seconds (every second at first since Linux 6.5); `ss -tln`'s `Recv-Q`/`Send-Q` and `nstat`'s `ListenOverflows` show it.
- A connection costs a few KiB idle in the kernel and ~2 KiB per end in a Go process; buffers autotune up to megabytes under load; `ss -tmi` and `/proc/net/sockstat` account for them.
- The closer holds `TIME_WAIT` for a fixed 60 s; 28k ephemeral ports ÷ 60 s ≈ 470 connections/s to one destination; reuse connections, or let the server close, before touching sysctls.
- Go sets `TCP_NODELAY`, 15-second keep-alive, `SO_REUSEADDR` on listeners, and non-blocking mode on every socket.

## Further reading

- [`tcp(7)`](https://man7.org/linux/man-pages/man7/tcp.7.html), [`listen(2)`](https://man7.org/linux/man-pages/man2/listen.2.html), [`ss(8)`](https://man7.org/linux/man-pages/man8/ss.8.html) — Linux manual pages (docs). Every sysctl named here, the backlog semantics, and the `ss` filter language.
- [How TCP backlog works in Linux](https://veithen.io/2014/01/01/how-tcp-backlog-works-in-linux.html) — Andreas Veithen (blog, 2014). The SYN queue and accept queue with diagrams and the exact overflow behavior; still accurate.
- [Coping with the TCP TIME-WAIT state on busy Linux servers](https://vincent.bernat.ch/en/blog/2014-tcp-time-wait-state-linux) — Vincent Bernat (blog, 2014, updated). The most careful treatment of `TIME_WAIT`, `tcp_tw_reuse`, and why `tcp_tw_recycle` was removed; read before changing any of these settings.
