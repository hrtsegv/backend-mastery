---
title: "Nobody asked for anything, and the gateway was at its limit"
sidebar_label: "P4.2: In operation"
description: "Milestones 5, 7 and 8 of the API gateway. How to stop without losing a request, what 100,000 quiet customers cost, what happens when all of them come back at the same time, a dashboard that says whether it's you, and an exam with seven accidents."
---

# Nobody asked for anything, and the gateway was at its limit

*This story is constructed. The costs are measured below.*

It's Monday, 11:30, a quiet morning. A gateway gets a new version. The old process stops cleanly: it finishes all open requests, and not one of them fails. The team is proud of that.

Then the graphs of the *other* gateways turn red. All processors are at 100%, for minutes. The number of requests is completely normal.

The old process had held the connections of 100,000 apps. They were quiet, and had been open for hours. When it stopped, all of them noticed it in the same second. And all of them did what a good app does: connect again at once.

Stopping had been tested for requests. Nobody had thought of the people who weren't asking for anything.

:::tip[Predict first]
A gateway in Go holds 10,000 connections with TLS on which nothing happens. (a) How much memory does one of them need: 3, 30 or 300 KB? (b) How much CPU time does it take to greet a customer, with the TLS handshake and one small request: 0.1, 1 or 10 ms? (c) Most of them have been here before, and TLS can continue an old session. How much of (b) does that save?
:::

## What a quiet customer costs

`crowdlab` starts a gateway as a process of its own. 10,000 customers come, ask for one small thing, and stay:

| | Memory of the process | Memory of the kernel | CPU time to greet |
|---|---:|---:|---:|
| HTTP | 19 KB | about 3.5 KB | 0.11 ms |
| HTTPS, for the first time | **28 KB** | about 3.5 KB | **1.2 ms** |
| HTTPS, been here before | 29 KB | about 3.5 KB | 1.1 ms |

*(Per customer. Go 1.26.6, Ryzen 7 5800U on battery. The kernel's part is an estimate: half of what its tables grew by, because both ends are on the same machine.)*

**The memory.** A plain connection in Go took [2.3 KB in Module 2](../02-operating-systems/05-sockets-from-the-kernel-side.md). `net/http` adds a stack that has grown, and buffers for reading and writing. TLS adds its own. 100,000 quiet customers are 3 GB. That's the limit you reach first, and no graph with "requests per second" shows it coming.

**The time.** 1.2 ms doesn't sound like much. But the gateway needs 0.13 ms for a *request*. So **greeting a customer costs as much as nine requests**.

**Coming back is hardly cheaper**, and that's the surprise. With TLS 1.3, continuing a session saves the certificate and its signature. It doesn't save the exchange of keys. And that has become the larger part, since browsers and Go protect it against future quantum computers (`X25519MLKEM768`). **[Implementation detail, Go 1.24 and later]** In a profile of the lab, the exchange of keys took 40% of the gateway's time.

### When all of them come back

100,000 customers × 1.2 ms = 118 seconds of computing. The only question is how it's spread:

| Everybody is back within | Processors that do nothing else |
|---|---:|
| 1 s | 118 |
| 10 s | 12 |
| 60 s | 2 |
| 300 s | 0.4 |

Same work, same customers. That's the whole idea of [chance in waiting times](../11-distributed-foundations/06-retries-as-a-protocol.md), and here it's a factor of 300. You can turn three screws:

- **The app waits**, a random time up to 60 s, if *you* have closed the connection. That's the best one, and you can only change it with the next version of the app.
- **You close slowly.** Below.
- **You limit handshakes**, for example to half of the processors. Then some wait longer, but the requests of the others go on.

## Milestone 5: Stopping

`http.Server.Shutdown` closes the listener, closes *all idle connections at once*, and waits for open requests. **[Guaranteed]** by its documentation. For the requests, that's perfect. For the crowd, it's the story at the beginning.

The order for a gateway:

1. **Tell the load balancer** that you don't want new connections (`/ready` says no). Go on working normally.
2. **Wait** until it has noticed. That's a number from [Module 21](../21-production-engineering/06-graceful-shutdown.md#two-clocks-start-at-the-same-moment), usually 5 to 15 seconds.
3. **Send people away gently.** For a minute or more, set `Connection: close` in one of ten answers, then in one of three. These customers come back one after the other, and to somebody else. (`SetKeepAlivesEnabled(false)` isn't gentle: it closes all idle connections right away. **[Implementation detail]** With HTTP/2, the message is called GOAWAY.)
4. **Now `Shutdown`**, with a limit that's longer than the largest `Timeout` of a route.
5. **Close the connections to the services**, write the rest of the log, end.

The levels `stopping` and `everything` test steps 4 and 5. Three things go wrong there again and again: `Serve` doesn't return, connections to services stay open, and a request that came in at the very last moment gets no answer.

**And the quiet ones?** Somebody who doesn't ask for anything for an hour never sees your `Connection: close`. That's an argument for a limit: whoever is quiet for more than some minutes is closed, and that happens one after the other, all day long. Every connection that's only a few minutes old is one less in the crowd.

## Milestone 7: The load test

You need three machines, or at least three groups of processors (`taskset`): the generator, the gateway, the services. The services are a tiny program that answers after 5 ms. Use a generator with a timetable ([Module 16](../16-performance/02-load-testing.md)), and measure *without* the gateway first. Otherwise you don't know what it adds.

Six tests, each with a prediction in `REPORT.md`:

1. **Quiet.** 100 requests per second. What does the gateway add, median and p99?
2. **As much as possible.** Raise the rate until p99 breaks away. Then a profile. In [Module 20](../20-system-design/21-api-gateway.md#what-a-step-costs), three things decided about more than half of the CPU time: connections, signatures, garbage. And with you?
3. **A new table every second, under half load.** p99 has to stay the same. If there's a step, `Load` holds a lock for too long.
4. **One of three services hangs.** Watch the *other two*. Nothing may change there, not even p99.
5. **10,000 quiet customers with TLS**, then all of them disconnect and come back. What do the others notice?
6. **Eight hours over night.** Memory, goroutines, open files. Whatever grows is a leak. The usual suspects: tokens that are never thrown out, buckets of customers who never came back, connections to instances that don't exist any more.

## Is it us?

Everything passes through the gateway, so it's blamed for everything. The most important dashboard answers one question in ten seconds: *is it us, or the service?*

| Number | Because |
|---|---|
| time in total, and time that the service took, per route | the difference is ours |
| answers by status, *and by who gave them* | a 503 from us and a 503 from a service are two different problems |
| `X-Gateway-Sent: maybe` per service | each one is a customer who doesn't know what has happened |
| open requests per service, as a part of `MaxOpen` | the 503s are coming |
| repeats as a part of all requests | above a few percent, a service is sick, and nobody sees it |
| connections, and handshakes per second | the crowd |
| number of the table, per gateway | one has stayed behind |

The second and the third line are why it was worth building the header. A real gateway that can't say "this error is mine" costs you an hour in every outage.

And one line per request in the log, with the ID that the service also has. But the log is a *part of the way* now: if writing it blocks, everything stands still. Write into a buffer, and if it's full, throw lines away and count them. Which is more important, the request or the line about it? Usually the request. For payments, perhaps not. Decide.

## Milestone 8: The exam

Seven accidents, while the load is running. For each one: first the prediction, then the accident, then what really happened ([Module 17](../17-reliability/10-chaos-experiments.md#how-to-ask-a-question)).

| | Accident | The question behind it |
|---|---|---|
| 1 | `kill -9` for one instance of three | how many customers get a `maybe`, how many a `no`, and how long does it go on? |
| 2 | `kill -STOP` for a whole service | whose requests suffer? And after `kill -CONT`, are all places free again? |
| 3 | `Check` takes 5 seconds | who can still work, and for how long? |
| 4 | 5,000 wrong tokens per second from one address, then from many (use `127.0.0.0/8`) | who's refused? |
| 5 | A table that makes the gateway panic. Build one in | does one request fail, or all of them? And after a restart? |
| 6 | The gateway is stopped with 10,000 quiet customers | what do the other gateways look like in the next minute? |
| 7 | The disk for the log is full | do the requests go on? |

Only use your own machines for number 4.

For number 7, take a small file system of its own, never your real one:

```bash
sudo mount -t tmpfs -o size=20m tmpfs /mnt/small
```

**Then the runbooks.** For a gateway, there are usually four: "back to the last table", "block a customer or an address", "a service hangs", and "is it us?".

## Experiment

```bash
cd projects/labs
go run ./22-advanced-projects/crowdlab   # 25 s, Linux
```

1. Let the server use only the old exchange of keys: `CurvePreferences: []tls.CurveID{tls.X25519}` in the `tls.Config` of `serve`. Predict the CPU time for strangers. Would you do that in production?
2. Your own gateway: how much memory does a quiet customer need there? Start it with TLS, open 10,000 connections, and look at `/proc/<pid>/statm`.
3. Calculate the table "Everybody is back within" for your numbers, and for the processors that you'd really have.

## Exercises

1. **Calculation.** 20 gateways with 4 processors each hold 100,000 quiet customers, and are half busy with requests. (a) One gateway stops. The customers come back within one second. How much of the free computing time does that take? (b) All 20 are replaced at the same moment, and everybody comes back at once. How long are the gateways fully busy?
2. **Debugging.** Since the last release, the gateway has 2% more memory every hour. The number of goroutines is constant, and so is the number of connections. A restart helps. Which three tables do you look at, and what's the common mistake?
3. **Design.** The product team wants WebSockets for messages: 100,000 connections that live for hours. What changes for stopping, for new tables, for tokens that are withdrawn, and for `X-Gateway-Sent`? Do you put them into the same gateway?
4. **Decision.** A customer complains about "sporadic 502s", about ten a day. You have your dashboard and the log. What are your first three questions to them, and what do you look for on your side?

<details>
<summary>Solutions</summary>

1. (a) One gateway has 5,000 customers. 5,000 × 1.2 ms = 6 s of
   computing time. The other 19 have 76 processors, half of them
   free: 38 s in one second. So 16% of what's free. Nobody notices.
   (b) 118 s of computing on 40 free processors: **3 seconds** at
   100%, if everything is divided equally. Real life is worse: in
   these 3 seconds, handshakes time out, and the apps try again.
   That's how a short moment becomes minutes. So never all 20.
2. Tokens, buckets of the customers, shapes. All three are maps with a
   key that comes from outside, and the common mistake is that
   nothing ever leaves them. (Or there's a limit in time that's only
   looked at when the *same* key comes again.) Each map needs an
   upper limit and somebody who cleans up.
3. Stopping: there's no "after the request", so everybody has to be
   sent away, slowly. Tables: a connection was decided by an old
   table and stays. You need a longest lifetime. Tokens: check again
   every minute, and close if it's withdrawn. `X-Gateway-Sent` has no
   meaning for messages, so they need their own numbers. A second
   gateway is a good answer: it can be stopped rarely, while the
   first one gets a new version every day
   ([Module 20](../20-system-design/18-chat.md)).
4. "Which `X-Request-Id`?", "What does `X-Gateway-Sent` say?", "Which
   method?" On our side: are they all `POST`, and was the connection
   to the service old? Then it's the
   [last moment of a connection](./08-gateway-forwarding.md#the-last-moment-of-a-connection),
   and somebody has set a shorter idle limit in one service.

</details>

## What breaks this design?

- **The gateway is one machine.** Then stopping gently is useless, because there's nobody else. Two are the minimum, and each one has to be able to do everything alone.
- **HTTP/2 from the customers.** 100 requests share one connection. A cheap reset per request, and one customer keeps you busy for free ([Module 19](../19-security/11-replay-and-abuse.md#when-the-protocol-itself-is-the-lever)). Set `MaxConcurrentStreams`, and keep Go up to date.
- **The dashboard is behind the gateway.** So was Google's page for outages. Yours needs a second way in.
- **It gets a new version too rarely.** Then nobody dares any more. Once a week is a good exercise.

## Common misconceptions

- **"No requests, no load."** Quiet connections need memory, and their return needs processors.
- **"Session resumption makes handshakes cheap."** It saves the certificate and a signature. In our lab, that was 7% of the CPU time.
- **"A graceful shutdown is one that loses no request."** That's the half that you can see on your own machine. The other half is on the machines next to it.

## Interview perspective

"How would you deploy a new version of the gateway?" Everybody says "rolling, with graceful shutdown". Ask back: how many connections does one hold, and where do they go? Then calculate aloud: customers × 1 ms, divided by the free processors. It takes twenty seconds, and it shows that you've operated something. If they ask about monitoring, begin with "is it us or the service?", because that's the question that you'll be asked at 3 a.m.

## Solution to the prediction

(a) About **30 KB**. (b) About **1 ms**: 1.2 in the lab, most of it for the handshake. (c) Hardly anything, **7%**.

## Summary

- A quiet customer costs 30 KB. Greeting one costs as much as nine requests.
- Stop in five steps: say no, wait, send people away one after the other, `Shutdown`, close.
- The same 118 seconds of work are 118 processors or half of one. It only depends on how it's spread.
- Say for each error whose it is. Then the first hour of an outage takes a minute.
- Every map with a key from outside needs a limit.

## Further reading

- [`http.Server.Shutdown`](https://pkg.go.dev/net/http#Server.Shutdown) (type: documentation). A few paragraphs. One of them says which connections it *doesn't* wait for.
- [The Go Cryptography State of the Union](https://words.filippo.io/2025-state/) — Filippo Valsorda (type: article). Why the exchange of keys has changed, and what it costs.
- [Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/) — Marc Brooker (type: article). The last part is about chance, and not only for retries: for everything that many machines do at the same time.
