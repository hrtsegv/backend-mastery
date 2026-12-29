---
title: "The fastest server may be the one that returns only errors"
sidebar_label: Load balancing
description: "Five balancing algorithms in a simulation: equal servers, a slow one, one that fails fast, many balancers, and outdated information; why the better of two random choices works so well, and what subsetting solves."
---

# The fastest server may be the one that returns only errors

One of 20 servers has lost its connection to the database. It is running, its health check is green, and it answers every request with an error after half a millisecond. The load balancer uses "least connections". It sees a server that never has any work, and concludes that this one must have the most free capacity. A minute later, this one server receives **42%** of all requests.

The algorithm did exactly what it was built for. It just doesn't know what "good" means.

:::tip[Predict first]
20 servers with 8 workers are 70% busy. One of them becomes four times slower. What is the p99 of all requests with round robin, and what is it with "least requests in progress": about 50 ms, 500 ms, or 20 s? Then: all balancers see the exact load of all servers, but only as of one second ago, and choose the least loaded one. Is that better or worse than choosing at random?
:::

## What the balancer is trying to do

[Module 03](../03-networking/12-proxies-and-load-balancers.md) covered where load balancers are and what L4 and L7 mean. Here the question is: how do they decide?

[Chapter 1](./01-queueing-for-engineers.md) named the goal. One queue for all workers is the best possible arrangement, and with 20 servers you have 20 queues. A good balancer makes them behave like *one*. In other words, no request waits on one server while another has a free worker.

Five algorithms:

- **Random**, and **round robin** (in turns). They need no information.
- **Least requests in progress**, usually called "least connections". It chooses the server with the fewest open requests.
- **Better of two** (*power of two choices*, P2C). It picks two servers at random and takes the one with fewer open requests.
- **By latency.** The better of two, according to latency × (requests in progress + 1). The latency is a moving average that rises immediately and falls slowly.

If all servers are equal, with 10 balancers and 70% load, the p99 is between 46 and 48 ms for *all five*. In this case the choice doesn't matter. The differences appear when something is wrong.

## One slow server

Server 1 needs four times as long, because of a bad disk or a noisy neighbour:

| Algorithm | p50 | p99 | Share of server 1 |
|---|---:|---:|---:|
| Random | 8 ms | **19,600 ms** | 5.0% |
| Round robin | 8 ms | **19,758 ms** | 5.0% |
| Least requests in progress | 7 ms | 53 ms | 1.7% |
| Better of two, by requests | 8 ms | 69 ms | 1.8% |
| Better of two, by latency | 8 ms | 47 ms | 0.1% |

Round robin is *fair*: each server gets 5%. Server 1 can only do a quarter of the work, so its queue grows for as long as the test runs. The median doesn't notice. But 5% of the users wait for 20 seconds, and one request in 20 is enough to ruin every page with several calls.

The other three have **feedback**. The slow server has more open requests, so it gets fewer new ones. Nobody had to measure or configure anything. **[Common practice]** For this reason, an algorithm that counts open requests is a better default than round robin for nearly every service.

## One server that fails fast

Now server 1 answers each request with an error after 0.5 ms. The table shows the share of *all* requests that fail:

| Algorithm | 1 balancer | 10 balancers | 100 balancers |
|---|---:|---:|---:|
| Random, round robin | 5% | 5% | 5% |
| Least requests in progress | **42%** | 11% | 5% |
| Better of two, by requests | 10% | 7% | 5% |
| Better of two, by latency | 10% | 10% | **10%** |
| The same, but an error counts as one second | **0%** | **0%** | **0%** |

The same feedback now works against you. Errors are fast, fast means few open requests, and few open requests attract more. Google's SRE book calls this *sinkholing*. "Better of two" limits the damage by its construction: with 20 servers, any server is among the two candidates in only 10% of the cases, so it can't get more than that.

The last line costs one line of code: an error counts as very slow. Apart from this, you need something that takes a server out of the group:

- **Active health checks.** They find dead servers, but not this one, because it says that it is healthy. A check should use the same path as a request, without failing whenever a shared dependency is down ([Module 06](../06-go-production/06-http-services.md)).
- **Passive checks (outlier detection).** The balancer counts errors in the real traffic, and removes a server that is much worse than the others for some time.
- **An upper limit for removals.** If the database is down, *all* servers return errors. A balancer that then removes all of them turns an error into an outage. Envoy ejects at most 10% by default, and if fewer than 50% of the servers are healthy, it ignores the health information and uses all of them ("panic mode"). **[Implementation detail]**

## Balancing is a distributed problem

"Least requests" sounds as if someone knew the number. But a balancer knows only about its *own* requests. With one balancer that is everything. With 100, each one sees 1%.

p99 of the *waiting time*, with equal servers at 85% load:

| Balancers | 1 | 10 | 100 | 1,000 |
|---|---:|---:|---:|---:|
| Random | 33 ms | 36 ms | 33 ms | 34 ms |
| Round robin | 17 ms | 18 ms | 21 ms | 33 ms |
| Least requests in progress | **0 ms** | 5 ms | 21 ms | 29 ms |
| Better of two, by requests | 4 ms | 11 ms | 22 ms | 31 ms |

One balancer that sees everything makes 20 servers behave like one pool. With a thousand that know nothing about each other, every algorithm turns into "random". This happens sooner than you might think: with **client-side balancing**, each instance of the calling service is a balancer. 200 pods that call 20 pods, with a few requests each, see hardly anything.

### Shared information makes it worse

The obvious solution is that the servers report their load, and everyone sees the truth. But the report is always a little old:

| Reports are refreshed every | 0.1 ms | 10 ms | 100 ms | 1 s |
|---|---:|---:|---:|---:|
| Choose the least loaded server, p99 | 46 ms | 139 ms | 1,273 ms | **12,706 ms** |
| Better of two random ones, p99 | 46 ms | 47 ms | 66 ms | 371 ms |
| Random, no information, p99 | 48 ms | | | |

With information that is one second old, the "best" choice is 260 times worse than rolling dice. For a whole second, all balancers send everything to the same server, the one that *was* the emptiest. Then they all find the next victim. This is called **herding**.

"Better of two" is much more robust, because chance separates the balancers. The best server is only considered if it happens to be one of the two. This is the real reason why P2C is so popular: it isn't better than perfect information. It is nearly as good, costs two reads instead of a search, and **degrades gracefully when the information is bad**.

**[Guaranteed]** (Mitzenmacher, in the model of balls and bins) If you throw *n* balls into *n* bins at random, the fullest one holds about ln n / ln ln n. With the better of two bins, it is only about ln ln n / ln 2. A third choice brings very little more.

### What to do with a thousand clients

| Approach | What it solves | Price |
|---|---|---|
| A proxy layer (few balancers with a good view) | they see more | one more hop, one more thing to operate |
| Servers report their load **with each answer** | information as old as the last answer | needs support on both sides |
| Ask a few servers just before sending (*probing*) | information that is some milliseconds old | additional calls. Google's Prequal does this for YouTube |
| The server refuses when it is full, the client tries **one** other | corrects a bad choice | needs a [retry budget](../06-go-production/10-client-resilience.md) |

The last one is the cheapest, and it works with everything. A server knows its own load exactly.

## Not everybody has to know everybody

1,000 clients and 500 servers, each with a connection to each: **500,000 connections**. Every server maintains 1,000 of them, with health checks, for a few requests per second each.

With **subsetting**, each client uses only 20 servers. That makes 20,000 connections, 40 per server. Two mistakes are common:

- **Subsets that are too small.** If all 20 servers of a client are in the zone that fails, this client is down.
- **Subsets chosen at random.** With 40 clients per server on average, the emptiest server has about 22 and the fullest about 60 (calculated with random subsets). The load is just as uneven. The SRE book describes a deterministic method in which each server gets the same number of clients.

## What breaks this design?

- **Long-lived connections.** If balancing happens per *connection*, an HTTP/2 connection carries all requests of a client to one server. After a deployment, the server that was replaced last has none. Balance per request, or limit the age of connections ([Module 03](../03-networking/12-proxies-and-load-balancers.md)).
- **The new server.** It has zero open requests and a cold cache, and "least requests" sends it everything. Raise its weight slowly (*slow start*).
- **Requests with very different costs.** Ten open requests can be 20 ms of work, or 20 s. Separate by cost first ([Chapter 1](./01-queueing-for-engineers.md)).
- **Zones.** Staying in the same zone saves money and a millisecond. If one zone has half of the clients but a third of the servers, these servers are overloaded while others idle. Stay local only as long as the local servers have capacity.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/balancelab   # about 7 seconds, no server needed
```

Two changes are worth trying. Make server 1 only 1.3 times slower instead of 4 times, and predict which algorithm still has a problem. Then raise the number of servers from 20 to 200 in the case of the failing server, and predict the share for "better of two" before you start it.

## Exercises

1. **Implementation.** Write a `balancer.Picker` for gRPC that uses the better of two, by open requests, and counts an error as slow. Test it with a server that fails immediately. Compare it with [`leastrequest.go`](https://github.com/grpc/grpc-go/blob/v1.84.0/balancer/leastrequest/leastrequest.go).
2. **Diagnosis.** After every deployment, one of eight instances has three times the CPU of the others for 20 minutes. Name three possible causes, and a measurement for each.
3. **Architecture.** 300 instances of a service call 60 instances of another one, 4,000 requests per second in total. How many open requests does one client see, if a request takes 30 ms? Which algorithm do you choose, and does it matter?
4. **Failure.** The database that all 20 servers use is slow for ten seconds. What do the health checks, the outlier detection and the latency-based algorithm do? Describe the state after 60 seconds.

## Common misconceptions

- **"Round robin is fair, and so it is good."** It is fair to the *servers*. The users of the slow one pay for it.
- **"Least connections finds the best server."** It finds the one with the fewest open requests. A server that fails quickly always wins.
- **"More information is better."** Only if it is fresh. Old information that all share is worse than none.
- **"Our load balancer takes care of that."** It works for the balancer's own requests. How many balancers do you have?

## Interview perspective

"Which load-balancing algorithm would you use?" Name P2C with open requests as your default, and give the reason: feedback without herding. Then add what others leave out: errors must count as slow, removals need an upper limit, and each client is a balancer of its own. If the interviewer asks "why not just the least loaded one?", you have the best table of this chapter in your head: 46 ms with fresh information, 12.7 seconds with information from one second ago.

## Solution to the prediction

With round robin, the p99 is about **20 s**. With least requests, it is **53 ms**.

Choosing the least loaded server with information that is one second old is far **worse than random**: 12,706 ms instead of 48 ms.

## Summary

With equal servers, any algorithm is good enough. The difference appears with a slow one: algorithms without feedback keep sending it its fair share, and those with feedback avoid it. The same feedback attracts traffic to a server that fails quickly, unless errors count as slow. Every balancer sees only its own requests, and shared information is old. The better of two random choices handles both. The server itself knows best, so let it refuse when it is full.

## Further reading

- [The Power of Two Choices in Randomized Load Balancing](https://www.eecs.harvard.edu/~michaelm/postscripts/tpds2001.pdf) — Michael Mitzenmacher, IEEE TPDS 2001 (type: paper). The theory, and a readable introduction.
- [Load is not what you should balance: Introducing Prequal](https://arxiv.org/abs/2312.10172) — Wydrowski et al., NSDI 2024 (type: paper). Why equal CPU load is the wrong goal, and how probing works.
- [Load Balancing in the Datacenter](https://sre.google/sre-book/load-balancing-datacenter/) — Site Reliability Engineering, Google (type: book chapter). Subsetting and sinkholing.
