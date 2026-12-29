---
title: "A second machine is cheap, agreeing with it is not"
sidebar_label: Horizontal vs. vertical
description: "What really blocks horizontal scaling: state, coordination and shared resources; what large machines cost today; and a measured fan-out to 10,000 clients, directly and through relays."
---

# A second machine is cheap, agreeing with it is not

A small team has one PostgreSQL server with 16 cores, and it is 60% busy. "That won't scale," says the new architect, and the team spends nine months on dividing the data among eight shards. Reports now need a second system, moving a customer takes a script, and two features have been cancelled because they need a transaction across shards. The traffic has grown by 40% in the meantime. A machine twelve times as large would have been one command and a failover of 30 seconds.

In the building next door, another team has a service that runs on one machine. It is the largest one available. The only way to install a new version is an announced downtime on Sunday night.

:::tip[Predict first]
A machine with 192 virtual CPUs costs how many times as much as one with 2, in the same family: 50, 96 or 200 times? Then: a service sends every change to 10,000 connected clients, 2 KB each. How much does the origin send per change, and how much if ten relays stand between it and the clients? What happens when the origin restarts?
:::

## The price is not the argument

"Large machines are disproportionately expensive" was true for a long time. Look at the current price list (AWS, us-east-1, Linux, on demand, published on 2026-12-24):

| Instance | vCPU | Memory | $ per hour | $ per vCPU-hour | $ per GiB-hour |
|---|---:|---:|---:|---:|---:|
| m7i.large | 2 | 8 GiB | 0.1008 | 0.050 | 0.0126 |
| m7i.8xlarge | 32 | 128 GiB | 1.6128 | 0.050 | 0.0126 |
| m7i.48xlarge | 192 | 768 GiB | 9.6768 | 0.050 | 0.0126 |
| r7i.48xlarge | 192 | 1,536 GiB | 12.70 | 0.066 | 0.0083 |
| x2iedn.32xlarge | 128 | 4 TiB | 26.68 | 0.208 | 0.0065 |
| u7in-32tb.224xlarge | 896 | 32 TiB | 360.99 | 0.403 | 0.0110 |

Within one family, the price is exactly **linear**: 96 times the machine costs 96 times as much. Even the largest one on the list costs less per GiB of memory than the smallest. Prices change, so check your own provider. But as a general argument against large machines, the price has gone.

These are the real arguments:

| | One large machine | Many small ones |
|---|---|---|
| Transactions, joins, constraints | just work | only within one part |
| Latency between parts of the work | nanoseconds | [a hundred microseconds and more](../01-engineering-foundations/02-numbers-you-should-know.md) |
| Queues | one common pool ([Chapter 1](./01-queueing-for-engineers.md)) | many small ones |
| Failure | everything at once | a small part |
| The reserve for a failure | 100%, a second machine | 50% with three zones |
| Deployment | failover for each one | one after the other |
| The ceiling | 896 vCPU and 32 TiB in this list | none that you will reach |
| Growth | in large steps, each with a restart | in small steps, at any time |

The line about the reserve deserves a calculation. You need 96 vCPUs and want to survive the loss of a zone. With large machines, these are two with 96 vCPUs each, for $9.68 per hour. With small ones in three zones, 144 vCPUs are enough, for $7.26. **Failure, not price, is the first good reason for more than one machine.** The second is deployment. And both already apply to *two* machines, long before the load requires it.

**[Common practice]** For services without state, run several small instances from the beginning. For a database, use one large primary with replicas as long as that is possible. How long is that? In [Module 08](../08-databases/10-connection-pooling.md), PostgreSQL answered over 200,000 simple reads per second on a laptop.

## What blocks horizontal scaling

"Stateless services scale horizontally." That is true, but it is almost a definition. The question is where the state went. Three things block scaling:

**1. State in the process.** Then it is not irrelevant which instance answers.

| State | What goes wrong with ten instances | Where it belongs |
|---|---|---|
| Sessions in memory | logged out at the next request | a common store, or a signed cookie |
| Uploaded files on the local disk | found in one of ten cases | object storage |
| A timer: "every night at two" | runs ten times | a job queue, or one lease |
| Counters and limits | ten times the limit | [Chapter 9](./09-rate-limiting-at-scale.md) |
| A cache in the process | ten ages of the same value | [acceptable if limited](../09-caching/02-cache-placement.md) |
| Open connections (WebSocket, streams) | the message arrives at an instance the user isn't connected to | a distribution layer, see below. In a [chat](../20-system-design/18-chat.md), a hint is enough |

**2. A shared resource.** The instances are independent, but all of them use the same database. You add instances until this one is full, and then you are back in [Chapter 3](./03-bottleneck-analysis.md). *Stateless* services have usually only moved the problem to their database.

**3. Coordination.** The instances have to agree about something: a lock, a common counter, the order of events. This is κ in the Universal Scalability Law, and it depends on the number of pairs:

| Nodes | Pairs that may have to talk to each other |
|---:|---:|
| 3 | 3 |
| 10 | 45 |
| 100 | 4,950 |
| 1,000 | 499,500 |

So the art of scaling out is **avoiding coordination**. There are only a few methods, and you will meet them throughout the book:

- **Divide**, so that each key belongs to one node, and nobody else has to be asked ([Chapter 5](./05-partitioning-and-sharding.md)).
- **Be less exact.** A limit that is right to within 10% needs far fewer messages than an exact one.
- **Decide later.** Add up locally, and exchange totals once per second.
- **Make the order irrelevant.** Operations that can be repeated and swapped need no agreement about "first" (Module 12).
- **Build a tree**, so that no node talks to all others.

## A tree instead of a star

The last one can be measured. The configuration service of [P2.1](../06-go-production/15-project-config-service.md) sends every change to all connected clients. It names 10,000 clients as a limit and points here for the next step. In the lab, an origin sends 50 changes of 2 KB each. First it is connected to 10,000 watchers directly, and then to ten relays with 1,000 watchers each:

```mermaid
flowchart TD
    subgraph star["Direct"]
      O1[origin] --> C1[10,000 watchers]
    end
    subgraph tree["With relays"]
      O2[origin] --> R1[relay 1] & R2[relay 2] & R3[... relay 10]
      R1 --> D1[1,000 watchers]
      R2 --> D2[1,000 watchers]
      R3 --> D3[1,000 watchers]
    end
```

| | Direct | 10 relays |
|---|---:|---:|
| Connections at the origin | 10,000 | **10** |
| Memory of the origin | 45 MiB | 5 MiB |
| Sent by the origin per change | 20,480 KB | **20 KB** |
| CPU of the origin per change | 304 ms | **1.4 ms** |
| Median delay | 20 ms | 29 ms |
| The last watcher has it after (median) | 36 ms | 39 ms |
| Watchers that must reconnect when the origin restarts | all | **none** |
| Until all are back | **2 to 15 s** | 0.02 s |

(One laptop with a Ryzen 7 5800U on battery, everything over loopback, Go 1.26.6. All processes share the CPU, so the delays are only good for comparison.)

The total work hasn't become less. It has moved to machines that you can add. The origin now has a cost that depends on the number of *relays*. With 100 relays of 10,000 watchers each, a million clients would cost it 200 KB per change. If that is still too much, add one more level.

There is a price: one more hop, one more kind of process, and a relay that is cut off keeps giving out old values, confidently. It should tell its clients how old its data is.

### The 15 seconds

The last line of the table was a surprise. The origin is back in milliseconds, and all 10,000 clients try to connect at once. In most of our runs, all were back after two to three seconds. In a third of them, it took **15**.

The trap is the *old* process. While it dies, its listener stays open for a moment, and the first clients that notice the restart reconnect to exactly this one. Nobody accepts them any more, so they fill the queue for connections that are established but not yet accepted, 4,096 places here (`net.core.somaxconn`). Then it overflows, several hundred times. Linux drops new requests, and the clients repeat them after a second. That explains the two to three seconds. If a handshake is already halfway through, Linux drops its *last* message. The client doesn't know that, so for it the connection exists.

As long as the listener lives, this is harmless: after a second, its kernel repeats its own part of the handshake, and the connection is completed. But this listener disappears a few milliseconds later, together with all handshakes that weren't finished. The new process has never heard of them. The client waits for data that will never come.

(The old process leaves a trace in the output of the lab: 14,097 reconnects for 10,000 watchers. 4,097 of them were in its queue when it disappeared, one more than the limit, and had to try again.)

What saves these clients is the TCP keep-alive, which Go sends after 15 seconds of silence. As a test, we switched it off: two of three runs had not finished after more than a minute.

So this is what a restart with many clients needs: a **random delay before reconnecting**, a limit on simultaneous attempts, and a timeout for the *first message*, not only for `Dial`. And relays, because then it is not 10,000 clients who notice.

## What breaks this design?

- **The large machine fails.** Its replica needs the same size, and must have warm caches. After a restart, 1 TB of memory is empty, and reading it from disk takes minutes to hours.
- **"Stateless" instances with 200 connections each.** They scale until the database refuses connections.
- **Sticky sessions as a solution.** The load balancer sends each user to "their" instance. It works, until the instance is replaced. Then this is a loss of data, though a small one, at every deployment.
- **The tree has a root.** If the origin fails, all relays keep the old state. For a configuration this is desirable. For prices or permissions it may not be.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/fanlab       # about 25 seconds, Linux, opens 10,000 connections
```

The limit for open files must be above 20,000 (`ulimit -n`). Try `-relays 2` and `-relays 50`, and predict the CPU of the origin first. The comment in the source explains why the ports are below 32768: with a port from the range for outgoing connections, a client that keeps dialing an address without a server can be connected to *itself*.

## Exercises

1. **Estimation.** One million clients, 4 KB per change, one change per second. A relay can send 5 Gbit/s and hold 20,000 connections. How many relays and levels do you need, and which of the two limits decides?
2. **Architecture.** The opening's first team comes to you before the nine months. The database is 60% busy, and the traffic grows by 40% per year. Write one page: what do you recommend for the next three years, and which *number* should trigger sharding?
3. **Code.** Look for state in the process in a service of yours: maps, `sync.Once`, tickers, local files. Which of it would be wrong with ten instances?
4. **Failure.** The origin restarts, and one of the ten relays crashes at the same time. What do its 1,000 watchers experience? Design the client so that nobody notices.

## Common misconceptions

- **"Vertical scaling is expensive."** Within a family the price is linear. What is expensive is the second machine for failures.
- **"Horizontal scaling has no limit."** It ends at the first thing that all share.
- **"Microservices scale better."** Dividing by function doesn't divide the load of the largest function.
- **"We will need shards sooner or later, so let's start with them."** Later is cheaper: you will know your keys by then.

## Interview perspective

If you hear "how would you scale this?", don't begin with "horizontally". Ask what limits the system, and whether a larger machine would solve it for two years. Say that you want at least two machines anyway, for failures and deployments. Then name the state and the coordination that stand in the way of a tenth one. Interviewers remember candidates who say: "I would *not* shard this yet, and here is the number at which I would."

## Solution to the prediction

**96 times**, exactly as much as it is larger. The origin sends **20 MB per change** directly and **20 KB** with relays. After a restart, all 10,000 clients reconnect at the same time, and that took between 2 and 15 seconds here. With relays, no client notices.

## Summary

Large machines are no longer disproportionately expensive, and they save you coordination. More than one machine is necessary for failures and deployments, later for growth. Adding machines is blocked by state in the process, by resources that all share, and by the need to agree. Avoid agreement by dividing, by being less exact, by exchanging totals later, or by building a tree. And whatever has 10,000 clients must be able to survive all of them coming back at once.

## Further reading

- [Scalability! But at what COST?](https://www.usenix.org/conference/hotos15/workshop-program/presentation/mcsherry) — McSherry, Isard, Murray, HotOS 2015 (type: paper). How many machines various cluster systems need to beat a single thread.
- [Amazon EC2 On-Demand Pricing](https://aws.amazon.com/ec2/pricing/on-demand/) — AWS (type: price list). Repeat the table for your region and your year.
- [Stage 1's chapter on sockets](../02-operating-systems/05-sockets-from-the-kernel-side.md) — this book. The two queues of a listener.
