---
title: "An unbounded queue is a promise that nobody can keep"
sidebar_label: Backpressure
description: "How long a queue may be, where the work waits when a dependency becomes slow, why a limit in the right place saves the other half of the traffic, credits and pull, and how many bytes hide in TCP, HTTP and gRPC."
---

# An unbounded queue is a promise that nobody can keep

A payment provider becomes ten times slower. The service that calls it needs the provider for half of its requests. The other half only reads from its own database. A few seconds later, *both* halves are down. There is no error anywhere, only requests that take longer and longer. After 30 seconds, there are 19,835 requests inside the service. It accepted each of them, politely, and promised an answer.

:::tip[Predict first]
A service can do 1,000 requests per second, and callers give up after one second. For one minute, 1,300 requests per second arrive. Compare three queues: at most 100 waiting, at most 1,000, and no limit. How many requests per second are answered in time with each? And how long does the third one need to be normal again?
:::

## What a queue is good for

A queue helps against *variation*. It can't help against a lack of capacity. The lab shows both cases for the same service, which can do 1,000 per second. In the first, 500 requests arrive within a tenth of a second, and there is little load otherwise. In the second, 1,300 per second arrive for a minute, and 700 per second afterwards.

| Longest queue | Burst: refused | Burst: p99 | Overload: in time | refused | answered too late | normal again after |
|---:|---:|---:|---:|---:|---:|---:|
| 0 | 405 of 510 | 32 ms | 834/s | 469/s | 0 | at once |
| 10 | 394 of 511 | 44 ms | 992/s | 315/s | 0 | at once |
| 100 | 281 of 505 | 140 ms | **1,000/s** | 301/s | 0 | at once |
| 500 | **0** | 439 ms | **1,003/s** | 296/s | 0 | 1 s |
| 1,000 | 0 | 386 ms | 532/s | 286/s | 486/s | 3 s |
| 5,000 | 0 | 415 ms | **75/s** | 220/s | 1,005/s | 16 s |
| No limit | 0 | 381 ms | **72/s** | 0 | **1,226/s** | **57 s** |

In the burst, a longer queue is better. With 500 places nothing is refused, and all are served within half a second. That is what a queue is *for*.

During the overload, the picture is reversed. All variants complete about 1,000 requests per second. But with a long queue, each of them has already waited longer than its caller. The service is 100% busy with **work that nobody wants any more**. The queue without a limit never refuses anything, and it is the worst of all: 72 useful answers per second, and it remains bad for another 57 seconds after the overload has ended.

The length follows from one line of arithmetic:

> longest queue = throughput × the time that a request may wait

1,000 per second × 0.5 s = **500**. More places can't help, because those who wait at the end have no chance. If the throughput isn't known or changes, don't limit the number. Limit the *waiting time*: when a worker takes a request from the queue, it looks at how old it is ([Chapter 10](./10-admission-control.md)).

And look at the line with 0. Without any queue, the service loses 17% of its throughput, because a worker sometimes finds no work for a short time. A small queue is always right.

## Where the work waits

In a chain of services, the slowest part determines the throughput. The question is *where* the excess waits. Without limits, it is always the worst place: in front of the slow part, in the memory of a service that is innocent.

Service B can work on 100 requests at a time. Half of them need C. For 30 seconds, C is ten times slower:

| Calls from B to C | Requests that need C, answered in time | Requests that don't | Most requests inside B |
|---|---:|---:|---:|
| No limit of their own | 100% → **1%** → 99% | 100% → **2%** → 99% | 19,835 |
| At most 40 at a time, then an error | 100% → 19% → 100% | 100% → **100%** → 100% | 56 |

(Before → during → after.)

In the first line, the requests for C fill the 100 places. All of them wait for C, and nobody works. The other half would need 10 ms and doesn't get a place. **A slow dependency turns into a complete outage, because both share a limited resource.** This is the mechanism behind most incidents in which "one small service" took down a website.

In the second line, B says: at most 40 calls to C at a time, and an immediate error for the rest. C still gets as much as it can do, so 19% of these requests succeed. Everybody else has never noticed anything. This is called a **bulkhead**, like the walls that divide the hull of a ship. In Go it is a [semaphore](../05-go-concurrency/03-bounded-concurrency.md) per dependency, or a connection pool with a limit *and* a short waiting time.

## Pressure has to arrive somewhere

**Backpressure** means that a part that is too slow makes the parts before it slower, instead of collecting their work. It is only complete if it reaches somebody who can really produce less:

```mermaid
flowchart LR
    U[Users] -->|"429 / 503"| E[Edge]
    E -->|refused| A[Service A]
    A -->|refused at once| B[Service B]
    B -->|"limit of 40"| C[Slow service C]
    C -.->|"full"| B
    B -.->|"full"| A
    A -.->|"full"| E
    E -.->|"come back later"| U
```

If one link in the chain just accepts everything, the pressure ends there, and so does the memory. At each point where a queue is full, there are only these possibilities:

| Reaction | Right for | Danger |
|---|---|---|
| **Block** the producer | pipelines inside a process, batch jobs, reading a file | if the producer is a user, blocking is only a hidden queue |
| **Refuse** at once | requests with somebody waiting | the caller must not immediately try again |
| **Drop the oldest** | positions, measurements, "latest state" | gaps, so count them |
| **Drop a part** | logs, traces | the interesting ones may be missing |
| **Write to disk** (a queue such as Kafka) | work that must be done, but not now | this *is* a queue. Who watches its length? |
| **Do less** | search without suggestions, pages without recommendations | needs to be built and tested beforehand |

Which one is right depends on whether the source can wait. A file can. A person can't, and neither can a sensor.

The fifth deserves a warning. A durable queue between two services is often sold as the solution for overload. It is a solution for *variation*, up to days. If the consumer is too slow on average, the queue grows every day. A consumer that misses only 2 messages per second has 1.2 million waiting after a week. Decide in advance what the oldest entry may be, alert on this **age**, and write down what happens then: more consumers, dropping, or a separate queue for new entries.

## Pull and credits

How does a receiver tell a sender how much it can take? The simplest way is not to be sent anything: the consumer **pulls** when it is ready. Kafka works like this. If you want to push, use **credits**: the consumer says "I have room for 20", each message uses up one, and when one has been processed, a new credit goes back.

10,000 jobs of 10 ms, four consumers, one of them ten times slower than the others. A message takes 5 ms in each direction:

| Credits per consumer | All done after | Longest wait inside a consumer | Consumers idle |
|---:|---:|---:|---:|
| 1 | 62.9 s | 0 s | **40%** |
| **2** | **32.4 s** | 0.1 s | 0% |
| 4 | 32.6 s | 0.3 s | 1% |
| 20 | 34.0 s | 1.9 s | 4% |
| 200 | 49.6 s | 19.9 s | 27% |
| 2,500 (all at once) | **250.0 s** | 249.9 s | 68% |

With one credit, consumers wait for the next message. With too many, the slow consumer hoards work that the others could have done. The best number is small, and you can calculate it:

> credits ≥ 1 + round trip / time per job

Here, that is 1 + 10 / 10 = **2**. In practice, take a little more, because the times vary. In RabbitMQ this setting is called *prefetch*, and a number that is too high is the usual reason for "one consumer has all the messages, and the others are idle".

TCP does the same with bytes instead of messages. Its receive window is a credit, and the bandwidth-delay product of [Module 03](../03-networking/04-tcp-data-flow.md) is this formula.

## The queues that you didn't create

You have limited all channels in your code. How much can a sender hand over anyway, before it notices that the receiver isn't reading? Messages of 1 KiB, measured over loopback:

| Way | Accepted before the sender blocks |
|---|---:|
| Go channel with 16 places | 16 KiB |
| gRPC stream | **191 KiB** |
| TCP connection | **4,064 KiB** |
| HTTP/1.1 response | 4,098 KiB |

**A successful `Write` means that a buffer took the data, and nothing else.** With TCP these are the send buffer of one kernel and the receive buffer of the other, which grow automatically, here to 4 MB in total. With 10,000 slow clients, the kernel of the server can hold gigabytes for them, up to its limit for all connections together (`tcp_mem`). And the last four megabytes of a "live" stream can be minutes old, if the client is slow.

gRPC stops much earlier, because HTTP/2 has a window for each stream. **[Implementation detail]** (grpc-go 1.84) The sender may have 64 KiB waiting per stream. The receive window begins at 64 KiB and grows if the connection is fast. Here it had doubled once, and 128 + 64 is what we see.

In the same test, a second stream runs over the *same* connection, and its messages are read. It gets 365,145 messages in one second. The blocked stream doesn't disturb it, because grpc-go returns the credits of the *connection* as soon as the bytes arrive, and only those of the stream when the application reads them. Not every HTTP/2 implementation does this. If one doesn't, a single lazy reader blocks all streams of a connection.

So for clients that may be slow:

- **Set a deadline for writing** (`http.ResponseController.SetWriteDeadline`), or a lazy client keeps a goroutine forever.
- **Put a small channel of your own in front of each client**, and decide what happens when it is full: skip old states, or disconnect.
- **Make buffers smaller** where freshness matters more than throughput (`SetWriteBuffer`).

## What breaks this design?

- **Circles.** A sends to B through a bounded channel, and B sends results to A through another one. Both are full, both block, and nothing ever moves again. Blocking backpressure is only safe without cycles. At one point of each cycle, somebody must refuse or drop.
- **The refusal costs as much as the work.** If a request is refused only after authentication, parsing and three queries, the service can be overloaded with refusals. Refuse first ([Chapter 10](./10-admission-control.md)).
- **Everybody tries again.** A quick error invites a quick retry. Without a budget, the refused requests come back three times ([Chapter 11](./11-metastable-failures.md)).
- **The limits don't fit together.** 40 calls to C in each of 50 instances are 2,000 at C. If C can do 100 at a time, your bulkhead protects B, but not C.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/pressurelab  # less than 1 second, no server needed
go run ./10-scalability/creditlab    # about 3 seconds, a real measurement
```

`creditlab` ran with Go 1.26.6 on Linux 6.8. The sizes for TCP depend on the settings of your kernel (`net.ipv4.tcp_wmem` and `tcp_rmem`). Set `SetReadBuffer(16 << 10)` on the receiving connection, and predict how much the sender can hand over then.

## Exercises

1. **Estimation.** Workers process 240 jobs per second, and a job may be at most 5 s old when it starts. How long may the queue be? After a deployment, the throughput falls to 80 per second. What happens to the limit?
2. **Prediction.** In `pressurelab`, raise the limit for C from 40 to 100. What happens to the requests that don't need C? And with 95?
3. **Implementation.** Write a hub that sends states to 1,000 WebSocket clients. A slow client must never delay the others, and must get the *latest* state when it is ready again, not all states in between. How large is the buffer per client?
4. **Production.** List every queue between the user and the disk of one of your services: listen queue, connection pool, channels, broker, driver. For each: the limit, what happens when it is full, and the metric. How many have no limit?

## Common misconceptions

- **"A queue makes the system more robust."** Against bursts, yes. Against overload, it turns refusals into delays.
- **"We never lose a request."** You lose them all, a minute later, together with the memory.
- **"Asynchronous means that we don't need backpressure."** It means that you don't *notice* its absence at first.
- **"`Write` returned without an error, so it has arrived."** Up to 4 MB may not have.

## Interview perspective

If you draw a queue in a design interview, you'll be asked: "And what if it is full?" Have three things ready: the limit with its calculation (throughput × allowed wait), the reaction, and the metric, which is the age of the oldest entry rather than the length. If you draw several services, add a limit per dependency and explain with one sentence why: so that one slow service doesn't take the rest with it. Candidates who say "Kafka handles the overload" get the follow-up question about the consumer that is too slow on average.

## Solution to the prediction

With 100 places, **1,000 per second** are answered in time. With 1,000 places, 532. Without a limit, **72**, and the service needs another **57 seconds** after the overload to be normal again.

## Summary

A queue absorbs variation, never a lack of capacity. Its longest useful length is throughput × allowed waiting time, and beyond that it only produces answers that nobody is waiting for. Give each dependency its own limit, so that a slow one can't occupy everything. Pressure has to travel to someone who can produce less, and each full queue needs a decision: block, refuse, drop, store, or do less. Pull or credits distribute work well if the numbers are small. And remember the buffers that you didn't create.

## Further reading

- [Avoiding insurmountable queue backlogs](https://aws.amazon.com/builders-library/avoiding-insurmountable-queue-backlogs/) — David Yanacek, Amazon Builders' Library (type: article). Durable queues, age as a metric, and separate queues for old work.
- [RFC 9113, Section 5.2](https://www.rfc-editor.org/rfc/rfc9113#section-5.2) — IETF (type: standard). Flow control in HTTP/2: what it guarantees, and what it leaves to the implementation.
- [Bufferbloat: Dark Buffers in the Internet](https://queue.acm.org/detail.cfm?id=2071893) — Gettys, Nichols, ACM Queue 2011 (type: article). The same disease in routers.
