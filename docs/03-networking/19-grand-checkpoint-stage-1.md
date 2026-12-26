---
title: "Grand checkpoint · Stage 1: the hour after the deploy"
sidebar_label: "Grand checkpoint: Stage 1"
description: "One incident across Modules 01 to 03, attempted cold: a service that fails an hour after every start, thousands of CLOSE_WAIT sockets, and a rollback that seemed to help. Diagnose it from OS and network evidence, do the arithmetic, read the capture, fix the code, and write the test that was missing."
---

# Grand checkpoint · Stage 1: the hour after the deploy

This checkpoint closes Stage 1. It is a single incident in five parts, and it needs all three modules at once: Little's Law and the utilization curve (Module 01), descriptors and sockets as the kernel sees them (Module 02), and the life of a TCP connection inside an HTTP pool (Module 03). Passing it is part of the evidence for [milestone M1](../00-orientation/04-milestones.md).

**Rules.** Attempt it cold: no chapters, no search. Write your answers in `notes/03-networking/grand-checkpoint.md`, with numbers, before you open a solution. Work through the parts in order, because each solution gives away part of the next one.

| Part | Subject | Time |
|---|---|---|
| 1 | Diagnosis from the evidence | 50 min |
| 2 | The arithmetic of the hour | 30 min |
| 3 | The life of one lost connection | 40 min |
| 4 | The code, the fix, and the missing test | 40 min |
| 5 | The next twenty minutes, and the next twenty weeks | 20 min |

**Where the evidence comes from.** The company is invented, and so are its host names and the shell output in Part 1. The timeline is calculated by a small simulation, and the shell output agrees with it. The packet capture, the syscall trace, the test output and all lab numbers are recorded: Go 1.26.6 on Linux 6.8, Ryzen 7 5800U, on mains power. The lab is `projects/labs/03-networking/grandlab`. **Its source and its output give the answer away, so leave it closed until Part 2.**

## Part 1 · Diagnosis

:::warning[Attempt first]
`quoted` answers currency quotes for a checkout page: `GET /quote?cur=EUR`. It runs as 12 instances behind a load balancer. Each instance receives 400 requests per second, and for each request it makes one HTTP call to an internal service, `rates`. The balancer gives up on a request after 10 s and answers 504.

**How the day went**

| Time | Event |
|---|---|
| 14:00 | Release 88 goes to all 12 instances |
| 15:01 | Alert on all instances: p99 above 500 ms |
| 15:04 | Every request ends in a 504 |
| 15:05 | Rollback to release 87. Within a minute, p99 is back at 59 ms. Release 88 is declared bad |
| 16:06 | The same alert, on release 87 |
| 16:08 | Somebody restarts all instances. p99 recovers at once |
| 16:10 | You are called |

**One instance after the 14:00 deploy** (the other eleven look the same)

| Minutes since start | p50 | p99 | 504s per second | Calls per second that `rates` receives from it |
|---|---|---|---|---|
| 10 | 43 ms | 59 ms | 0 | 397 |
| 30 | 43 ms | 59 ms | 0 | 399 |
| 50 | 43 ms | 59 ms | 0 | 402 |
| 56 | 45 ms | 69 ms | 0 | 399 |
| 58 | 46 ms | 76 ms | 0 | 400 |
| 60 | 56 ms | 135 ms | 0 | 402 |
| 61 | 334 ms | 802 ms | 0 | 399 |
| 62 | 2.0 s | 4.1 s | 0 | 382 |
| 63 | 6.3 s | 10 s | 31 | 362 |
| 64 | 10 s | 10 s | 400 | 343 |

CPU stays below 25% the whole time and is never throttled. The dashboards of `rates` show a mean of 40 ms, a p99 of 56 ms and no errors, before, during and after the incident.

**From a shell on that instance, at minute 64**

```
$ ss -tan | awk 'NR>1 {print $1}' | sort | uniq -c
   3089 CLOSE-WAIT
   4028 ESTAB
      1 LISTEN

$ ss -tan state close-wait | head -5
Recv-Q Send-Q   Local Address:Port    Peer Address:Port
0      0            10.4.2.31:8080       10.4.0.11:41564
0      0            10.4.2.31:8080       10.4.0.12:51218
1      0            10.4.2.31:56678      10.9.1.20:9000
0      0            10.4.2.31:8080       10.4.0.11:44586

$ ss -tan dst 10.9.1.20 | awk 'NR>1 {print $1}' | sort | uniq -c        # rates
     14 ESTAB
      1 CLOSE-WAIT

$ ls -l /proc/$(pidof quoted)/fd | grep -c socket:
7167

$ grep 'open files' /proc/$(pidof quoted)/limits
Max open files            1048576              1048576              files

$ nstat -az | grep -E 'ListenOverflows|ListenDrops|RetransSegs'
TcpRetransSegs                  12                 0.0
TcpExtListenOverflows           0                  0.0
TcpExtListenDrops               0                  0.0
```

**What the team tells you.** `rates` closes idle connections after 60 s. Last month `quoted` overloaded `rates` during a sale, and since then its HTTP client has `MaxConnsPerHost: 64`. The binary has no profiler endpoint.

1. In which direction were the 3,089 `CLOSE-WAIT` connections opened? Whose close is missing, and what is holding them? Are they the cause of the incident or a consequence?
2. Which resource runs out? Prove it with numbers from the evidence. Your proof has to explain why the process holds 7,167 sockets when `ss` lists 7,118.
3. At minute 64, `rates` answers 343 calls per second for this instance, quickly and without errors. No client receives any of these answers. Where do they go?
4. p99 does not move for 50 minutes and then goes from 76 ms to 10 s in five. What kind of problem has this shape, and what kinds don't?
5. What did the rollback prove? Which change made this incident possible, and why may the bug itself be much older?
6. Rule out each of these with one piece of evidence: a slow `rates`, packet loss, exhausted ports or descriptors, a full accept queue, a CPU limit.
7. You have not seen the code yet. What do you expect to find in it?
:::

<details>
<summary>Solution</summary>

**Investigation order.** Split the sockets before you explain them. "Thousands of `CLOSE_WAIT`" is one number for two very different groups, and the local port separates them. Then look for a limit that something could be waiting for, because CPU is idle, the dependency is healthy, and requests still take 10 s: they are waiting for something. Only one limit is mentioned anywhere, the 64 connections.

**(1) The 3,089 sockets are the consequence.** All but one have the local port 8080, so the balancer opened them. The balancer gave up after 10 s and closed. Our kernel acknowledged the FIN, and the socket stays in `CLOSE-WAIT` until our process closes it. `net/http` closes a connection when its handler has returned, and these handlers have not returned: they are still waiting for `rates`. The count follows directly: 7,102 requests are inside the instance, and the youngest 10 s × 400/s ≈ 4,000 of them still have a client.

`Recv-Q` confirms it. It is 0 on the inbound sockets, because the server reads in the background while a handler runs and has already seen the end of the connection (**[Implementation detail]**, `net/http`). The one *outbound* socket shows 1: the peer's FIN has arrived, and nobody has read it. No code is reading that connection any more. This single line is the only direct trace that the cause leaves in the list.

**(2) The pool of 64 connections runs out, because connections are lost.** The transport counts 64 connections and refuses to open a 65th, so every other handler waits. But `ss` lists only 15 connections to `rates`. Compare the two views of the same process:

| | Sockets |
|---|---|
| Inbound: 4,014 `ESTAB` + 3,088 `CLOSE-WAIT` | 7,102 |
| Listening | 1 |
| To `rates`: 14 `ESTAB` + 1 `CLOSE-WAIT` | 15 |
| **Listed by `ss`** | **7,118** |
| Held by the process | 7,167 |
| **Held, but unknown to TCP** | **49** |

15 + 49 = 64, exactly the limit. 49 descriptors belong to connections to `rates` that no longer exist for the kernel, although our process never closed them. Of the 14 established ones, about 13 are working: 13 / 0.040 s = 325 calls per second, which is close to the 343 that `rates` saw on average during that minute. The other two of the 15 are lost already and have not reached the end of their life yet (Part 3 follows one).

**(3) The answers go to handlers whose client has left.** The waiting handlers form a queue, and the transport serves it in order. At minute 64 about 7,090 requests are waiting, and they leave at about 325 per second, so a request waits 7,090 / 325 ≈ 22 s. Its client left after 10. Every connection that becomes free serves the oldest request, and its client is always gone. The service is working at full capacity and producing nothing.

That is also why it does not recover by itself, even if traffic drops for a moment: it would first have to work through the whole backlog of dead requests. This is the metastable state of [Module 01's queueing chapter](../01-engineering-foundations/04-littles-law-and-queues.md).

**(4) The shape is that of a shrinking capacity.** With 16 connections needed and 64 available, losing one changes nothing, and neither does losing thirty. Waiting time depends on utilization, and it only explodes when utilization approaches 100%. The leak is a straight line. The curve that it produces is not. A memory leak that raises GC cost, or a table that grows, usually shows a gradual slope. A slow dependency shows a step, at a moment that has nothing to do with the start of the process.

**(5) The rollback proved nothing, because a rollback is a restart.** Both releases start with an empty pool and have about an hour. The team changed two things at once, the version and the age of the process, and credited the wrong one. The 16:06 alert is the control experiment.

The change that made the incident possible is last month's `MaxConnsPerHost`. Before it, a lost connection cost one descriptor out of 1,048,576, and nobody would ever notice. The limit was a good change. It turned an invisible leak into an outage. "After each deploy" also has a simple reason: a deploy starts all 12 clocks together, so all instances fail within the same few minutes.

**(6) What the evidence excludes.**

| Suspect | Why not |
|---|---|
| Slow `rates` | Its own p99 is 56 ms, and calls per second *fall*. A slow dependency would show rising latency on its side as well |
| Packet loss | 12 retransmitted segments in an hour |
| Ports, descriptors | No `TIME-WAIT` pile, 7,167 of 1,048,576 descriptors |
| Accept queue | No overflows and no drops. The process accepts every connection at once |
| CPU limit | Below 25%, never throttled |

**(7) The code.** Somewhere a response from `rates` is not closed on one path. The path must be rare: one connection in 75 s (Part 2) at 400 requests per second. And the call must have neither a timeout nor the request's context, for two reasons. A handler waits for 22 s and more without giving up. And with either of them, the transport would have closed the lost connections (Module 02 measured this).

**What a weak answer misses.** "`CLOSE_WAIT` means a missing `resp.Body.Close()`, so there are 3,089 leaked responses." It names the right kind of bug from the wrong sockets, and it would predict 3,000 connections to `rates` where the limit allows 64. Other weak answers: "`rates` is slow", because the handlers wait for it. "Release 88 is bad." Raising the balancer's timeout, which only lets the dead requests die later.

**Follow-ups a strong interviewer would ask.** How would you have found the cause at minute 30, when every latency graph is flat? (Compare the sockets in the descriptor table with the list of `ss`: 24 connections are lost by then, and about 22 of them are in no list. Part 5 has a metric for it.) What would you see if `rates` closed idle connections after 10 minutes and not after 60 s? (The lost connections would stay `ESTAB` for 10 minutes. With one lost every 75 s, about 8 of them would be in the list, idle.)

</details>

## Part 2 · The arithmetic of the hour

:::warning[Attempt first]
Use only these figures: 400 requests per second per instance, 40 ms mean latency of `rates`, 64 connections, and a collapse 60 minutes after the start. Assume that connections are lost at a steady rate that is proportional to the traffic.

1. How many connections are busy on average, and what is the utilization of the pool on a fresh instance?
2. How many connections must be lost before the pool cannot keep up? How often is one lost, and what share of requests causes it?
3. Predict the time to collapse after each of these changes: (a) `MaxConnsPerHost: 256`; (b) twice the traffic; (c) 24 instances for the same total traffic; (d) no connection limit, with 1,048,576 descriptors.
4. At minute 64, with 7,102 requests inside and 13 connections still usable: how long will a request that arrives now wait? How many `CLOSE-WAIT` sockets do you expect, without looking at `ss`?

Then check your predictions with the simulation. It has no network in it, only a queue and a pool that shrinks:

```bash
cd projects/labs
go run ./03-networking/grandlab/hour                               # the story
go run ./03-networking/grandlab/hour -pool 256                     # (a)
go run ./03-networking/grandlab/hour -rate 800 -every 37.5s        # (b)
go run ./03-networking/grandlab/hour -rate 200 -every 150s         # (c)
```
:::

<details>
<summary>Solution</summary>

**(1)** Little's Law: 400/s × 0.040 s = **16 connections busy**, so 16 / 64 = 25% utilization.

**(2)** The pool fails when fewer than 16 are usable, so **48** must be lost. 48 in 3,600 s is **one every 75 s**. In 75 s the instance serves 30,000 requests, so one request in 30,000 loses a connection. This number is useful for the search: the guilty path is very rare. An error rate of 0.003% is on nobody's dashboard.

**(3)** The time to collapse is (pool − needed) × time per loss.

| Change | Needed | One lost every | Calculation | Simulation |
|---|---|---|---|---|
| The story | 16 | 75 s | (64 − 16) × 75 s = 60 min | p99 leaves its flat line at minute 54, above 500 ms at minute 61 |
| (a) pool of 256 | 16 | 75 s | (256 − 16) × 75 s = 300 min, **5 h** | above 1 s at minute 302 |
| (b) 800/s | 32 | 37.5 s | (64 − 32) × 37.5 s = **20 min** | about 1 s at minute 21 |
| (c) 24 instances at 200/s | 8 | 150 s | (64 − 8) × 150 s = **140 min** | above 1 s at minute 142 |
| (d) no limit | – | 75 s | 1,048,576 × 75 s ≈ **2.5 years** | not simulated |

(b) is the one that people get wrong. Doubled traffic doesn't halve the time, it divides it by three, because it consumes the reserve from both ends: more connections are needed, and they are lost faster. A successful sale brings the incident forward from "an hour after the deploy" to "during the first coffee".

(d) explains the history. Without a limit, the leak needs years to do any damage, and every deploy resets it. The bug can be as old as the service.

**(4)** 13 connections serve 13 / 0.040 = 325 requests per second. 7,102 − 13 = 7,089 are waiting, so a new request waits about 7,089 / 325 ≈ **22 s**, more than twice the balancer's patience. Everything older than 10 s has lost its client: 7,102 − 400 × 10 ≈ **3,100** `CLOSE-WAIT` sockets. The simulation says 3,088. You can predict the headline number of the incident from three figures, without a shell.

**What a weak answer misses.** Dividing by the pool size, as if the service would fail when all 64 are lost: that gives 80 minutes, and the pool is already beyond saving at 60. Treating the arrival rate as constant in (c): the leak is per request, so half the traffic per instance also halves the leak.

</details>

## Part 3 · The life of one lost connection

:::warning[Attempt first]
In the lab, `rates` closes idle connections after 3 s and not after 60, so that you don't have to wait. The client is `quoted`'s client with its default settings. It sends one request whose response is then lost, in the way that the incident loses them.

**The capture.** Port 47736 is ours, 33293 is `rates`. The first column is the time since the previous line. TCP options are removed.

```
 00:00:00.000000 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [S], seq 101939900, win 65495, length 0
 00:00:00.000017 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [S.], seq 4008912894, ack 101939901, win 65483, length 0
 00:00:00.000015 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 1, win 512, length 0
 00:00:00.000180 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [P.], seq 1:106, ack 1, win 512, length 105
 00:00:00.000010 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [.], ack 106, win 511, length 0
 00:00:00.001306 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [P.], seq 1:153, ack 106, win 512, length 152
 00:00:00.000009 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 153, win 511, length 0
 00:00:03.001837 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [F.], seq 153, ack 106, win 512, length 0
 00:00:00.040941 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 154, win 511, length 0
 00:00:14.973995 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 154, win 511, length 0
 00:00:00.000024 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [.], ack 106, win 512, length 0
 00:00:15.039975 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 154, win 511, length 0
 00:00:00.000021 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [.], ack 106, win 512, length 0
 00:00:15.360004 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 154, win 511, length 0
 00:00:00.000015 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [.], ack 106, win 512, length 0
 00:00:15.360306 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 154, win 511, length 0
 00:00:00.000022 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [.], ack 106, win 512, length 0
 00:00:15.360617 IP 127.0.0.1.47736 > 127.0.0.1.33293: Flags [.], ack 154, win 511, length 0
 00:00:00.000013 IP 127.0.0.1.33293 > 127.0.0.1.47736: Flags [R], seq 4008913048, win 0, length 0
```

**The syscalls of `quoted`** for four requests, one after the other, each from a new `curl`. The outbound calls are shown, together with the read and write of each inbound request on descriptor 5. Thread numbers, `epoll_ctl` and calls that returned `EAGAIN` are removed. After the fourth request, `rates` is stopped.

```
43.316067 read(5, "GET /quote?cur=EUR HTTP/1.1\r\nHost: 127.0.0.1:453"..., 4096) = 92
43.316361 socket(AF_INET, SOCK_STREAM|SOCK_CLOEXEC|SOCK_NONBLOCK, IPPROTO_IP) = 8
43.316399 connect(8, {sa_family=AF_INET, sin_port=htons(41539), ...}, 16) = -1 EINPROGRESS
43.316835 write(8, "GET /rates/EUR HTTP/1.1\r\nHost: 127.0.0.1:41539\r\n"..., 105) = 105
43.323216 read(8, "HTTP/1.1 200 OK\r\nDate: Fri, 25 Dec 2026 11:15:43"..., 4096) = 130
43.323542 write(5, "HTTP/1.1 200 OK\r\nDate: Fri, 25 Dec 2026 11:15:43"..., 131) = 131

43.835224 read(5, "GET /quote?cur=EUR HTTP/1.1\r\nHost: 127.0.0.1:453"..., 4096) = 92
43.835367 write(8, "GET /rates/EUR HTTP/1.1\r\nHost: 127.0.0.1:41539\r\n"..., 105) = 105
43.840703 read(8, "HTTP/1.1 200 OK\r\nDate: Fri, 25 Dec 2026 11:15:43"..., 4096) = 130
43.840883 write(5, "HTTP/1.1 200 OK\r\nDate: Fri, 25 Dec 2026 11:15:43"..., 131) = 131

44.350121 read(5, "GET /quote?cur=XXX HTTP/1.1\r\nHost: 127.0.0.1:453"..., 4096) = 92
44.350283 write(8, "GET /rates/XXX HTTP/1.1\r\nHost: 127.0.0.1:41539\r\n"..., 105) = 105
44.356629 read(8, "HTTP/1.1 404 Not Found\r\nDate: Fri, 25 Dec 2026 1"..., 4096) = 152
44.356774 write(5, "HTTP/1.1 404 Not Found\r\nContent-Type: text/plain"..., 174) = 174

44.869323 read(5, "GET /quote?cur=EUR HTTP/1.1\r\nHost: 127.0.0.1:453"..., 4096) = 92
44.869516 socket(AF_INET, SOCK_STREAM|SOCK_CLOEXEC|SOCK_NONBLOCK, IPPROTO_IP) = 9
44.869588 connect(9, {sa_family=AF_INET, sin_port=htons(41539), ...}, 16) = -1 EINPROGRESS
44.870241 write(9, "GET /rates/EUR HTTP/1.1\r\nHost: 127.0.0.1:41539\r\n"..., 105) = 105
44.875625 read(9, "HTTP/1.1 200 OK\r\nDate: Fri, 25 Dec 2026 11:15:44"..., 4096) = 130
44.875835 write(5, "HTTP/1.1 200 OK\r\nDate: Fri, 25 Dec 2026 11:15:44"..., 131) = 131

45.401564 read(9, "", 4096) = 0
45.401720 close(9) = 0
```

1. Fill in this table for the lost connection in the capture, from the packets alone:

   | Seconds after the request | Our end in `ss` | Their end in `ss` | Our descriptor |
   |---|---|---|---|
   | 1 | | | |
   | 10 | | | |
   | 70 | | | |
   | 100 | | | |

2. Who sends the packets that come every 15 s, and why? Why is the last one answered with `R`, when the four before it were answered normally?
3. In the syscall trace, which connection does each request use? Which line is the *first* evidence that something was lost? Is the missing `close(8)` that evidence?
4. At the end, `rates` stops. Descriptor 9 reads 0 bytes and is closed. Nothing happens on descriptor 8, although its peer has gone too. Why?
5. Back to production, where `rates` waits 60 s before it closes. One connection is lost every 75 s. How many lost connections does `ss` show at any moment, in which states, and where are the rest?

Then watch one connection for 85 s and compare: `go run ./03-networking/grandlab -one`
:::

<details>
<summary>Solution</summary>

**(1) The four moments.** This is the program's output, which prints a line whenever something changes:

```
status 404, body neither read nor closed; server's idle timeout 3 s

         our end      their end    our descriptor
   0.0s  ESTAB        ESTAB        open
   3.1s  CLOSE-WAIT   FIN-WAIT-2   open
  66.9s  CLOSE-WAIT   not listed   open
  79.7s  not listed   not listed   open

the next request, through a pool of 1: Get "http://127.0.0.1:34475/rates/EUR": context deadline exceeded
```

So: `ESTAB`/`ESTAB` at 1 s; `CLOSE-WAIT`/`FIN-WAIT-2` at 10 s; `CLOSE-WAIT` and nothing at 70 s; nothing on either side at 100 s. The descriptor is **open** in all four rows, and the pool of one connection is still full. The last line is the incident in miniature.

**(2) The packets.** After the response, `rates` waits 3 s and sends its FIN (`[F.]`). Our kernel acknowledges it 41 ms later, a delayed ACK. The pairs that follow every 15 s are **TCP keep-alive probes**. Our kernel sends them, because Go's dialer switches them on with an interval of 15 s (**[Implementation detail]**, Go 1.26). Our kernel sends them in `CLOSE-WAIT` as well.

On the other side, `rates` has called `close`, so its socket is an orphan in `FIN-WAIT-2` that waits for our FIN. Linux keeps such an orphan for `tcp_fin_timeout`, 60 s by default, and then forgets the connection. Four probes meet a kernel that still knows it and are acknowledged. The fifth, at about 79 s, meets one that does not, and gets a reset. The reset ends the connection on our side too, and the socket disappears from `ss`.

Nobody tells the program. It would learn about it from its next read or write on this socket, and there will be none.

**(3) The trace.** Requests 1, 2 and 3 use descriptor 8. Request 4 should have reused it as well and does not: `socket(...) = 9` at 44.869516 is the first evidence. The 404 itself looks perfectly healthy, with the same four calls as a 200.

The missing `close(8)` proves nothing at that point. A connection that goes back to the pool isn't closed either, and descriptor 8 was not closed after requests 1 and 2. **At the syscall level, a leak is not an event. It is the absence of a later reuse.** This is why nobody finds it by staring at the guilty request.

**(4) Descriptor 8 is silent** because its goroutine is no longer reading. When a connection is idle in the pool, the transport keeps a read pending on it, so it notices the end of the connection at once: that is descriptor 9. On the leaked connection, the transport's reading goroutine waits for somebody to finish with the response body. Nobody will. The FIN arrives and stays unread, which is the `Recv-Q` of 1 in Part 1.

**(5) In production** a lost connection is `ESTAB` for 60 s, then `CLOSE-WAIT` for 60 to 80 s (their `FIN-WAIT-2`, plus the time to our next probe), and then invisible. With one loss every 75 s, `ss` shows about one of each at any time, whether 5 or 50 are lost. At minute 64, 51 have been lost: one `ESTAB`, one `CLOSE-WAIT`, and **49 that only the descriptor table still knows**. Together with 13 busy connections, that is the 64 of Part 1.

In the lab the leak runs 75 times faster, so most lost connections are still in their `CLOSE-WAIT` phase, and you do see them there:

```
     |     p50     p99  gave up |   from balancer |        to rates |   quoted holds |   rates sees
   s |      ms      ms       /s |   ESTAB CL-WAIT |   ESTAB CL-WAIT |  socks   no ss | req/s p99 ms
  45 |      41      57        0 |      35       0 |      23      41 |    100       0 |   386     56
  50 |      55     145        0 |      59       0 |      18      46 |    124       0 |   395     56
  55 |     509    1267        0 |     547       0 |      13      51 |    612       0 |   307     56
  60 |    2000    2001      253 |     789     574 |      10      54 |   1429       1 |   231     56
  65 |    2001    2001      401 |     829    1724 |       7      57 |   2621       3 |   170     56
  70 |    2001    2001      399 |     807    3118 |       5      58 |   3991       2 |   121     56
```

(`go run ./03-networking/grandlab`, 70 s. The balancer gives up after 2 s here.)

**What a weak answer misses.** "`CLOSE_WAIT` lasts until the application closes." That is the rule for a peer that keeps its side, and it is what you see with keep-alive switched off: in the lab, with `KeepAlive: -1`, the sockets were still there at the end of a 90-second run. With Go's default, the count of `CLOSE_WAIT` sockets *levels off* while the leak continues. An alert on that count can stay green during the whole incident.

**Follow-ups a strong interviewer would ask.** What if a firewall silently dropped the probes? (No reset. The kernel gives up after 9 unanswered probes, about 135 s, and the socket ends with a timeout. The descriptor still stays open.) Who pays on the side of `rates`? (Almost nobody: one orphaned socket for 60 s, no descriptor and no goroutine. That is why its dashboards are clean.)

</details>

## Part 4 · The code, the fix, and the missing test

:::warning[Attempt first]
Here is the code. It is two years old. `c.HTTP` is one shared `http.Client` whose transport sets `MaxConnsPerHost: 64`, `MaxIdleConnsPerHost: 64` and `IdleConnTimeout: 90 * time.Second`.

```go
// FLAWED: do not copy
func (c *Client) Rate(currency string) (float64, error) {
	resp, err := c.HTTP.Get(c.Base + "/rates/" + url.PathEscape(currency))
	if err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return 0, ErrUnknownCurrency
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("rates: status %d", resp.StatusCode)
	}
	var out rateBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	return out.Rate, nil
}

mux.HandleFunc("GET /quote", func(w http.ResponseWriter, r *http.Request) {
	rate, err := rates.Rate(r.URL.Query().Get("cur"))
	// ... 404 for ErrUnknownCurrency, 502 for other errors, else the rate
})
```

It has a test for this path, which has passed for two years:

```go
func TestUnknownCurrency(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, err := newClient(srv.URL).Rate("XXX"); !errors.Is(err, ErrUnknownCurrency) {
		t.Fatalf("err = %v, want ErrUnknownCurrency", err)
	}
}
```

1. There are two separate defects that the incident needed. Name both, and say what each contributed.
2. Suppose that you may only repair *one* of them. For each choice: does the hour-long incident disappear? What is left?
3. Write the corrected `Rate`.
4. Why did the test pass for two years? Write the tests that would have caught (a) the first defect, without a network, and (b) the second one. State what each costs in time when the code is right and when it is wrong.
5. Would `go vet` or `go test -race` have found it?
:::

<details>
<summary>Solution</summary>

**(1) Two defects.** The first is the leak. On a 404, the function returns before `defer resp.Body.Close()` is registered. The documentation of `http.Client.Do` is explicit: when `err` is nil, the caller has to close the body (**[Guaranteed]**), and a 404 is not an error. The body of a 404 looks like nothing worth closing, and that is why it was forgotten.

The second is that the call has **no end**. `http.Client.Get` uses `context.Background()`, and the client has no `Timeout`. So a lost connection is lost forever, because no timeout and no cancelled context ever closes it. And a handler waits for a free connection without limit, long after its own client has gone. The first defect empties the pool. The second turns an empty pool into 22 s of waiting, thousands of open sockets and work for the dead.

**(2) One repair only.**

| Repair | The hour-long incident | What is left |
|---|---|---|
| Close the body, still no deadline | Gone | The next slow hour of `rates`. If its latency goes from 40 to 200 ms, 400 × 0.2 = 80 connections are needed and 64 exist. The queue grows without a leak, and the same collapse follows, dead work included |
| Pass `r.Context()`, still no close | Gone as well. The context ends when the handler returns, and the transport then closes the connection. Module 02 measured 0 descriptors left | The leak is hidden, not repaired. Every 404 now destroys a connection and costs the next request a handshake. The first caller with a long-lived context, for example a background refresh, brings the incident back |

Repair both. They protect against different things.

**(3) The corrected function.**

```go
func (c *Client) Rate(ctx context.Context, currency string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout) // e.g. 1 s: well inside the balancer's 10 s
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/rates/"+url.PathEscape(currency), nil)
	if err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	defer release(resp.Body) // before any return that could skip it

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return 0, ErrUnknownCurrency
	default:
		return 0, fmt.Errorf("rates: status %d", resp.StatusCode)
	}
	var out rateBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, fmt.Errorf("rates: %w", err)
	}
	return out.Rate, nil
}

// release reads what is left of a small body, so that the connection can serve
// the next request, and closes it.
func release(body io.ReadCloser) {
	io.Copy(io.Discard, io.LimitReader(body, 4<<10))
	body.Close()
}
```

The handler passes `r.Context()`. The deadline covers everything: the wait for a connection, the call, and reading the body. When the pool is exhausted for any reason, a request now fails after 1 s with a 502, its client is still there to receive it, and the queue cannot grow beyond 400 × 1 s.

Under the same load and with the same unknown currencies, the lab's fixed client holds 26 to 34 connections to `rates` for the whole 70 s. p99 stays at 56 to 57 ms, and nobody gives up (`go run ./03-networking/grandlab -impl fixed`).

**(4) Why the test passed.** It checks the *result* of one call, and the result is correct. The damage is in what the call leaves behind. One lost connection out of 64 cannot be seen from outside, and the test process ends before anything else can happen. A test for a leak has to look at the resource, or use it up.

(a) Look at the resource. Replace the transport with a function that returns a body which records its `Close`. No network, no time, and one row per path:

```go
for _, tc := range []struct{ name string; status int; body string }{
	{"200", 200, `{"rate":1.08}`},
	{"200 with a truncated body", 200, `{"rate":`},
	{"404 unknown currency", 404, `{"error":"unknown currency"}`},
	{"429", 429, ``},
	{"500", 500, `oops`},
} {
	t.Run(tc.name, func(t *testing.T) {
		body := &trackedBody{Reader: strings.NewReader(tc.body)}
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: body, Header: http.Header{}, Request: r}, nil
		})}
		newRates("http://rates", client).Rate(t.Context(), "EUR")
		if !body.closed.Load() {
			t.Error("response body was never closed")
		}
	})
}
```

Or use it up: a pool of 2, two unknown currencies, then one good request that must succeed. This test needs a server, but it checks the effect that hurt, and it also catches leaks that you did not think of.

(b) A server that blocks, a pool of 1, and two callers. The first one takes the connection. The second one waits for it, and then its context is cancelled. Its call has to return `context.Canceled`.

The lab's file `quote/quote_test.go` has all of these, and runs them against either version. On the old code (`-impl flawed`):

```
--- FAIL: TestBodyClosedOnEveryPath (0.00s)
    --- FAIL: TestBodyClosedOnEveryPath/404_unknown_currency (0.00s)
        quote_test.go:74: response body was never closed
--- FAIL: TestPoolSurvivesUnknownCurrencies (3.00s)
    quote_test.go:108: a good request after 2 unknown currencies got no connection
--- FAIL: TestCallerGoneStopsTheWait (3.00s)
    quote_test.go:139: the call is still waiting for a connection after its caller left
```

`TestUnknownCurrency` passes there too. On the corrected code, the whole suite takes about 5 ms. The 3 s are a deadline that only a defect ever reaches, so a slow CI machine cannot make these tests flaky. Note how precise the first one is: it names the path.

**(5) No.** `go vet` reports nothing here, and `-race` finds data races, of which there are none. A third-party linter, `bodyclose`, looks for exactly this pattern (**[Common practice]**). It is worth having, and it does not replace the test: it cannot see the missing deadline.

**What a weak answer misses.** Moving the `defer` up and stopping there. Adding `Timeout: 10 * time.Second` to the client, which is as long as the balancer's patience, so that the answer still comes too late. Writing a test that calls the 404 path a thousand times and checks nothing but the error.

</details>

## Part 5 · The next twenty minutes, and the next twenty weeks

:::warning[Attempt first]
It is 16:10. All instances were restarted at 16:08. The corrected release needs 90 minutes to get through review and CI. These proposals are on the table:

- **A.** Restart the instances again, whenever necessary.
- **B.** Raise `MaxConnsPerHost` to 256. It is a configuration change, and it restarts the instances.
- **C.** Remove the limit, as it was before last month.
- **D.** Lower the balancer's timeout from 10 s to 2 s.
- **E.** Set `DisableKeepAlives: true` in the client, "so that connections are not kept".
- **F.** Go from 12 to 24 instances.

1. When is the next collapse if nobody does anything? For each proposal: how much time does it buy, and what does it risk? Choose, and give the times at which you act.
2. Name the metric that shows this problem at minute 20, with a threshold that you can justify. Why don't the usual ones?
3. Write the four most useful lines of the postmortem: the cause, why it wasn't noticed for two years, what misled the team, and one action that prevents the whole *class* of problem.
4. What breaks your corrected service next?
:::

<details>
<summary>Solution</summary>

**(1) The next collapse is at about 17:08**, before the release is ready at 17:40.

| | Time bought | Verdict |
|---|---|---|
| A | An hour each time | Works. Restart them **one after the other**, one every 4 minutes. Then the ages are spread over 48 minutes, no instance reaches 60, and there is no moment at which all pools are empty and all instances dial at once ([Chapter 11](./11-connection-management.md)'s connection storm) |
| B | 5 h (Part 2) | The best single step. It covers the 90 minutes with a large margin. The risk is the protection of `rates`: the limit for the fleet rises from 768 to 3,072 connections. While `rates` is healthy, only 16 per instance are busy, so nothing changes for it. If it slows down during these hours, it is much less protected |
| C | Years | Fixes the symptom completely and removes the protection completely. It is what caused last month's incident |
| D | Nothing | The pool shrinks at the same speed. After the collapse, clients fail after 2 s and not after 10, and the queue is as long as before, because the handlers don't notice that their clients left |
| E | Nothing | A leaked response keeps its place in the pool with or without keep-alive. Tested with a pool of 2 and two leaks: the third request gets no connection. In addition, every request now pays for a handshake |
| F | 140 min for all instances started now | Enough, but expensive, and the new instances double the possible load on `rates` as well |

A good plan: B now, one instance after the other, finished by 16:55 at the latest. Then the corrected release, also one at a time, and `MaxConnsPerHost` back to 64 with it. Tell the team in one sentence that **release 88 was never the problem**, so that nobody holds back the next one for the wrong reason.

**(2) Calls to `rates` that have started and whose response body is not closed yet.** Little's Law says what this number should be: 400 × 0.040 = 16. Every lost connection adds one that never goes away, so the gauge shows about 32 after 20 minutes. An alert at "more than twice the expected number for 10 minutes" fires at about minute 30, half an hour before the first slow request. It is easy to build: a `RoundTripper` that adds one when a call starts and subtracts one when the call fails or the body is closed. The tracking body of Part 4 does the same thing in the test.

The plain number of connections to `rates` is less sharp, because a pool also keeps idle ones: the lab's healthy client holds 26 to 34 for the same 16. The time that a request waits for a connection (`httptrace`, from `GetConn` to `GotConn`) is the second metric. It rises late, at about minute 55, but it covers every reason for a full pool.

The usual metrics are late because they measure the *result*: latency and error rate stay flat until the reserve is gone. And one of them misleads: the `CLOSE_WAIT` count of the outbound connections levels off at about one (Part 3).

**(3) The postmortem.** For example:

- *Cause.* A response with status 404 was not closed, which lost one pooled connection per unknown currency, one request in 30,000. Calls to `rates` had no deadline, so requests waited without limit once fewer than 16 of 64 connections were left.
- *Why it was not noticed.* Until last month the pool had no limit, so a lost connection cost nothing that anyone measured. The test for this path checked the returned error and not the connection.
- *What misled us.* A rollback restarts the process. We took "it works after the rollback" as proof against release 88 and lost an hour. In future we ask whether a *restart* of the current version would have helped just as much.
- *Prevention.* Outbound calls go through one shared helper that requires a context, sets a deadline, and always drains and closes the body. A test in that package checks every path. Pools export their size, their limit and the waiting time.

**(4) What breaks next.** The deadline limits the damage, but the pool is still a limit. If `rates` needs 200 ms, 80 connections would be necessary, and 20% of the requests fail after waiting 1 s. That is far better than a collapse. But each of them has occupied the service for a second to learn that it won't be served. Rejecting them at once, before they wait, is load shedding, and it's a subject of [Module 10](../10-scalability/index.md). Rates that change every few minutes could also be cached, which removes most of the calls ([Module 09](../09-caching/index.md)).

**What a weak answer misses.** Choosing the restart and restarting all 12 instances together, which sets twelve clocks to the same time again. Proposing an alert on p99, which fired correctly on the day and was still too late to be of use.

</details>

## Rubric

Compare your *written* answers with this table.

| Capability | Weak | Adequate | Strong |
|---|---|---|---|
| Reading the sockets | One pile of `CLOSE_WAIT`, "a body leak" | Separates inbound from outbound | Predicts both numbers, explains the 49 invisible sockets, uses `Recv-Q` |
| Mechanism | "`rates` is slow" or "release 88" | The pool is exhausted by a leak | Also explains the wasted work and why nothing recovers, and what the rollback really tested |
| Arithmetic | No numbers | 16 of 64, one lost every 75 s | Gets the doubled traffic right (20 min) and derives the 22 s and the 3,100 |
| TCP lifetime | "It stays until we close" | Follows FIN, `CLOSE-WAIT`, `FIN-WAIT-2` | Explains the probes, the reset, and a leak that disappears from `ss` |
| Fix and test | Moves the `defer` | Adds the deadline as well | Knows what each repair alone would leave, and writes a test that looks at the resource |
| Operations | Restarts, alerts on p99 | Buys time knowingly | Schedules the steps against 17:08, and alerts on the reserve and not on the result |

**Passed:** at least adequate everywhere, and strong in *mechanism* and in two others. If you read the 3,089 sockets as 3,089 leaked responses, that is the most common way to miss this incident. Repeat Part 1 in a week with the numbers of a different minute from the simulation.

## After the checkpoint

- Record the result and every weak area in the [knowledge map](../00-orientation/08-knowledge-map.md). This checkpoint is one of three pieces of evidence for M1. The others are projects P1.1 to P1.3 with their failure tests, and your own written trace of a Go→Go request. The syscall trace in Part 3 is a good model for it.
- Add the questions that you had to be told to ask to the [engineering checklist](../00-orientation/09-engineering-checklist.md).
- Search a service that you work on for calls that have no context, and for returns between `Do` and `defer ... Close()`. It takes ten minutes, and it is the most useful exercise on this page.
- [P1.3](./17-project-connection-pool.md) asks you to build a pool with leak detection. You now know what it has to detect.

Stage 2 starts with [Module 04 · Go Runtime](../04-go-runtime/index.md), and ends with [a grand checkpoint of its own](../06-go-production/17-grand-checkpoint-stage-2.md).
