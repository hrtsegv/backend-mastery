---
title: "Replacing 5,000 copies of a program moved 22 terabytes"
sidebar_label: "Case study: service discovery"
description: "The list of who's running is always a little wrong, and sometimes very wrong. What a deployment costs in bytes, five ways to send a list, and nine accidents against four kinds of clients: the one that believes everything loses 45% of its requests when the registry is away for five minutes."
---

# Replacing 5,000 copies of a program moved 22 terabytes

In Kubernetes, there was one object per service with the addresses of all its instances. Whenever one of them changed, every machine in the cluster got the new list. For most people, that worked for years.

Then somebody [calculated it](https://kubernetes.io/blog/2020/09/02/scaling-kubernetes-networking-with-endpointslices/) for a large service. 5,000 instances make a list of about 1.5 MB. In a cluster of 3,000 machines, *one* changed address means 4.5 GB of traffic. And a normal deployment replaces all 5,000, one after the other. That's more than 22 TB, only to tell everybody who's there.

Nothing was broken. The list grows with the service, and the number of changes grows with the service as well. So if a service becomes twice as large, telling everybody costs *four times* as much.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). [P2.6](../11-distributed-foundations/11-project-service-discovery.md) is a registry with heartbeats for one team. Now it's 2,000 services with 100,000 instances on 3,000 machines in three zones, and 300 deployments a day.

Predict as well: (a) The registry is away for five minutes. All the instances run normally. Clients treat a list as invalid after 30 seconds. How many percent of all requests fail within ten minutes? (b) For five minutes, two thirds of the heartbeats get lost on the way to the registry. The clients could reach every instance. What happens? (c) To protect itself, a client refuses every list that's suddenly much shorter. When does that make things worse?
:::

## The hard part

*The list is always a little wrong. And everybody has to go on working even when it's very wrong.*

There's a good reason for that. The registry hears from an instance every few seconds, and a client uses the list a moment later. In between, anything can happen. So "how do we get a correct list?" is the wrong question, because there isn't one. The right question is: **what does somebody do with a list that they can't trust?**

## What do you send?

First the 22 terabytes. `disclab` calculates the same deployment, 5,000 instances within 30 minutes, with 300 bytes for each instance:

| What each of the 3,000 machines gets | Per change | Together | On average |
|---|---:|---:|---:|
| The whole list, for every change | 4.5 GB | 22.5 TB | **100 Gbit/s** |
| The whole list, at most once a second | 4.5 GB | 8.1 TB | 36 Gbit/s |
| Its slice of 100 instances | 90 MB | 450 GB | 2 Gbit/s |
| Only the difference | 900 KB | 4.5 GB | 20 Mbit/s |
| Only the 50 that this machine needs | – | 45 MB | 0.2 Mbit/s |

100 Gbit/s for half an hour, from a component that normally does nothing. In reality it simply takes longer, and in the meantime all the lists are old. That's how it becomes visible: not as traffic, but as requests to addresses that are gone.

Kubernetes chose the third line. Since then, a service is divided into slices of up to 100 addresses, and only the slice that has changed is sent. The fourth line is what you'd build yourself: a full list at the start, then differences with version numbers, and a full list again if a number is missing. (Those are the [watches from Module 13](../13-consensus-and-coordination/07-consensus-in-production.md).)

The last line is a different idea. Why should every client know all 5,000? With 50 it can balance its load just as well, if the 50 are [chosen properly](../10-scalability/07-load-balancing.md#not-everybody-has-to-know-everybody). It isn't an optimization of the message. It's a smaller question. With slices and differences, the square is gone, and twice the service costs twice as much. With this one, the size of the service doesn't matter at all.

## What do you believe?

Now the more important half. `disclab` simulates 100 instances and 200 clients for ten minutes, 600,000 requests. Each instance can answer twice its normal load. There are four kinds of clients, each one more careful than the one before:

| The client … | |
|---|---|
| **believes** | takes every list as it is. Without the registry, a list is worth nothing after 30 s |
| **keeps** | keeps its last list if there's no answer, or an empty one |
| **doubts** | also: it never goes below 70% of what was there in the last 5 minutes |
| **looks** | also: what has failed twice is left out for 30 s, and a failed request is tried once more elsewhere. If more than half would be left out, it uses all |

How many of the 600,000 requests fail?

| What happens | believes | keeps | doubts | looks |
|---|---:|---:|---:|---:|
| Nothing | 163 | 163 | 163 | 0 |
| One instance dies | 421 | 421 | 421 | 1 |
| One hangs, its heartbeat goes on | 5,555 | 5,555 | 5,555 | **2** |
| Registry away for 5 min | **272,260** | 2,287 | 178 | 0 |
| … and 30 instances are replaced | 272,260 | 61,617 | 61,136 | 5,902 |
| Registry comes back empty | 2,307 | 2,307 | 171 | 1 |
| 2/3 of the heartbeats lost, 5 min | 87,910 | 87,910 | **1,739** | 63 |
| A third of the instances really dies | 16,542 | 16,542 | **38,353** | 3,333 |
| All replaced within 200 s | 163 | 163 | 163 | 0 |

Read it from the left to the right. Each column repairs something, and one of them breaks something else.

**Believing** turns an outage of the phone book into an outage of all the phones. Every instance was healthy, and 45% of the requests failed. Clients like this exist, and nobody has built them on purpose. It's what you get from a cache with an expiry and an error if the refresh fails.

**Keeping** solves that. AWS calls this property [static stability](https://aws.amazon.com/builders-library/static-stability-using-availability-zones/): everything goes on as it was, only the news is missing. But look at the 2,287. They didn't fail *during* the outage. They failed right after it. The registry was back, and in the first seconds, only a few instances had reported. The clients took this short list, and these few got the load of a hundred.

**Doubting** repairs the seventh line. The heartbeats got lost, so the registry removed 67 healthy instances, and the other 33 collapsed under the load of all. A client that says "two thirds gone within a minute? I don't believe it" is right here. But one line below, it's wrong. A third has really died, and now the doubting client keeps sending requests to the dead. 38,353 instead of 16,542.

From inside the list, the two cases look *the same*. No threshold can tell them apart.

**Looking** can. The client has a second source, and it's the better one: its own requests. If an instance doesn't answer, leave it out, whatever the list says. If it answers, use it, even if the list has lost it. The two need each other. The doubt keeps the addresses, and the look sorts out the dead ones among them.

> The registry knows who **exists**. Only the client knows who **answers**.

### Others do the same

The idea isn't new, and it's in many systems, always with a number that you should know:

| | If too many seem to be gone |
|---|---|
| Netflix Eureka | [stops removing instances](https://github.com/Netflix/eureka/wiki/Server-Self-Preservation-Mode) if more than 15% have gone silent |
| Envoy | keeps using an instance that's [gone from the list but answers](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/service_discovery); with fewer than [50% healthy](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/load_balancing/panic_threshold), it uses all |
| Kubernetes | from [55% unhealthy machines in a zone](https://kubernetes.io/docs/concepts/architecture/nodes/#rate-limits-on-eviction), it moves their work ten times as slowly, or not at all |

Eureka makes one more distinction, and it's worth copying. An instance can say **goodbye**, or it can go **silent**. A goodbye is always believed. Only silence is doubted. That's how it's possible to replace everything within 200 seconds without anybody becoming suspicious.

### The address belongs to somebody else now

The lab counts something that doesn't appear in most discussions. During the outage with 30 replaced instances, between 6,287 and 9,290 requests reached a machine of *another service*. Addresses are used again, in container platforms within minutes. The client has an old list, and at that address somebody answers.

If you're lucky, that's a `404`. If both services have a path `/v1/items`, it's an answer, and it's wrong. So whoever believes old lists has to check who's answering. With mutual TLS, the name of the service is in the [certificate](../19-security/04-service-identity.md), and the wrong one is noticed before the first byte. Without it, send the name of the service that you mean in a header, and let the others refuse.

## The architecture

```mermaid
flowchart LR
  P[Platform] -->|"exists,<br/>goodbye"| R["Registry<br/>3 machines"]
  R --> Z["Relays<br/>per zone"]
  Z -->|differences| M["Each machine:<br/>agent with the list,<br/>clients with experience"]
  M -->|requests| I[Instances]
  I -.->|heartbeat| R
```

- **The platform reports what exists, not the instance itself.** Nobody knows better than the one who started it. The heartbeats only add who has gone silent.
- **Writes go through the registry's majority. Reads don't.** If the majority is lost, nothing new can be registered, and everybody keeps reading from the relays. For this data, an old answer is far better than none. That's a [decision for availability](../11-distributed-foundations/09-cap-and-pacelc.md), and only for reading.
- **One agent per machine**, not one connection per process. 3,000 connections instead of 100,000.
- **The client decides** with the list and its own experience, and starts at a random place in the list. Otherwise all 200 clients begin with the same instance.

| Rejected | Because | What would change our mind |
|---|---|---|
| DNS with a short lifetime | lists are cut, libraries keep addresses for longer than they should, and there's no goodbye | under a hundred instances, many languages. DNS works everywhere |
| A load balancer between all services | one more hop and [traffic that costs money](./02-building-blocks.md#the-bill-at-three-sizes) for each call | ten services. It's the simplest thing that works |
| Everybody talks to everybody (gossip) | 100,000 members, and nobody can say what's true right now | no central place is possible |
| Writing the registry ourselves | **Kubernetes and Consul already have one.** What's usually missing is the client's half | several platforms have to share one list |

**Promises.** There's always a list, and it says how old it is. A new instance gets requests after 5 seconds. After a goodbye, there are no new requests after 2 seconds, and so the instance [waits that long](../03-networking/12-proxies-and-load-balancers.md#health-checks-and-draining) before it stops. If it dies without a goodbye, each client leaves it out after two failed attempts, and sends both of them somewhere else.

**Five failures** are in the table above. A sixth isn't: *somebody deletes the entries of a healthy service by mistake.* In October 2025, an automatic system at AWS left an [empty DNS entry](https://aws.amazon.com/message/101925/) for the address of DynamoDB in one region, and couldn't repair it by itself. Everything behind this address was running. "Empty" is a value that your clients will get one day. Decide now what they do with it.

**Attackers.** Whoever can write into the registry can redirect all requests of a company. So an instance may only register under the name in its certificate, and only the platform may remove others.

**What we watch.** The age of the oldest list, the number of clients that doubt at the moment, and how often a client leaves something out that the registry thinks is healthy. This last one is the best alert for the instance that hangs.

## Ten times, a hundred times

**At ten times**, a million instances, nobody needs to know the whole. Each machine subscribes to the 20 services that it calls, and gets a part of each. Then the cost depends on the number of clients, and no longer on how large the services are.

**At a hundred times**, there are several regions, and one registry for all of them would be one failure for all of them. Each region has its own. Between the regions, only a summary travels: "in region B, this service is healthy and has room". A client that needs another region doesn't want 5,000 addresses there. It wants one entrance.

## What breaks this design?

- **Few requests, little experience.** A client that calls once per minute learns nothing from two failures. Let the agent on the machine collect the experience of all processes.
- **The rule for more than half.** If half of the instances have a bad release, "then it's probably me" is wrong, and requests go to the broken ones again. No rule is right in all cases. So its state has to be visible.
- **A data center is switched off for good.** Everybody doubts, and for five minutes, requests go into the void. That's why the goodbye must exist for whole groups, too.
- **The old list on disk.** A machine comes back after three weeks and believes its file. An address from three weeks ago belongs to somebody else. Old lists are for minutes and hours, not for weeks.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/disclab     # 2 s
```

1. Leave out the doubt but keep the look (`keep: true, look: true`). Which lines get worse than in the last column? So what is the doubt still good for?
2. Give the instances less reserve: `capacity = 13` instead of 20. Which line changes most for the client that looks?
3. Every address is used again after a minute, not only each fifth one (`a%5 == 0`). How many requests reach a stranger?

## Exercises

1. **Calculation.** A service has 800 instances, 250 bytes each, and 1,500 machines have the list. A deployment takes ten minutes. How much is sent with whole lists, how much with differences? What about both if the service grows to 1,600?
2. **Debugging.** After each deployment, 0.5% of the requests fail for about 15 seconds with `connection refused`. The registry shows correct lists at every moment. Where do you look? Name the two places at which 15 seconds could come from.
3. **Design.** A batch job calls a service once every ten minutes. What does "own experience" mean for it? Which of the four policies would you take, and what else does it need?
4. **Reasoning.** Somebody suggests: "Let the registry check the health of all instances itself, then the clients needn't do it." Which lines of the table would it repair, which not, and what new line would you add?

## Common misconceptions

- **"The registry has to be consistent, because it's the truth."** It's a note about the recent past. Being there matters more than being exact.
- **"Shorter heartbeats make the list better."** They make it more nervous. The instance that hangs still sends its heartbeat.
- **"If an instance isn't in the list, it's dead."** Maybe only its way to the registry is.
- **"Kubernetes does that for us."** It does the registry's half. Whether your client keeps, doubts or looks is up to your client.

## Interview perspective

If you're asked about discovery, most of the conversation will be about ZooKeeper against etcd. Lead it to the client: "What does a client do if the registry is gone, if it's back but empty, and if it's wrong?" With these three questions, you've covered most real outages. Know the example with the two thirds, and why no threshold can tell a network problem from a real loss. If somebody asks "CP or AP?", answer with two sentences: registering may wait for a majority, reading may not.

## Solution to the prediction

(a) **45%.** The lists are invalid after 30 seconds, and for the remaining four and a half minutes, nobody can call anybody. All instances were healthy. (b) The registry removes the healthy instances, and the third that's left breaks down: **87,910 failed requests**, nearly 30% of the five minutes. (c) When it's **true**. If a third has really died, the doubting client goes on sending requests to them: 38,353 failures instead of 16,542. Only its own experience tells the two apart.

## Summary

- Lists and their changes both grow with the service, so whole lists cost the square. Send differences, and only what a client needs.
- An outage of the registry must not stop anything. Clients keep the last list, for hours if necessary.
- The moment when the registry comes back is more dangerous than its absence.
- The registry knows who exists. The client's own requests show who answers. Use both.
- Whoever uses old lists must check who is answering.

## Further reading

- Rob Scott, [*Scaling Kubernetes Networking With EndpointSlices*](https://kubernetes.io/blog/2020/09/02/scaling-kubernetes-networking-with-endpointslices/) (type: article). The calculation from the beginning, and what slices changed.
- Envoy, [*Service discovery*](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/service_discovery), the part about eventual consistency (type: documentation). A table with four fields that contains the main idea of this chapter.
- AWS, [*Static stability using Availability Zones*](https://aws.amazon.com/builders-library/static-stability-using-availability-zones/) (type: article). Why the part that changes things may fail, and the part that works mustn't notice.
