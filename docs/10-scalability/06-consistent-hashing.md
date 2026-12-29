---
title: "Which node has this key, and what happens when the answer changes?"
sidebar_label: Consistent hashing
description: "Seven ways to assign keys to nodes, measured: modulo, ring, rendezvous, jump, Maglev and slots; bounded loads; adding a node under load; and why versions of the member list and forgetting old keys matter more than the hash."
---

# Which node has this key, and what happens when the answer changes?

The cache has five nodes, and the sixth has just been installed. The clients calculate `hash(key) % n`. At 11:00, the configuration changes from `n = 5` to `n = 6`. The hit ratio falls from 95% to 43% within a second, and the database gets ten times its usual load.

The next team does better. It uses consistent hashing, and only a sixth of the keys move. Three weeks later, users see prices that were changed days ago. Node 6 had been removed for maintenance, and then it came back.

The first problem is about hash functions, and it is solved. The second is about *knowledge*: who knows which nodes exist, and since when. That one is harder.

:::tip[Predict first]
A sixth node is added to a cache of five. How many keys have to move at least? Then: you give the new node a tenth of its share first, then a quarter, half and everything, with a minute in between. How much lower is the total number of additional database queries, compared with doing it at once?
:::

## Seven ways to find a node

The task: every client should calculate, without asking anybody, which node is responsible for a key. The load should be even. If the group changes, as few keys as possible should move. If a node is added to *n*, at least 1/(n+1) of the keys must move, because it should get its share.

- **Modulo.** `hash % n`. Even and fast. Almost all keys move.
- **Ring.** Each node has many points on a ring, and a key belongs to the next point ([Module 08](../08-databases/12-partitioning-and-sharding.md)).
- **Rendezvous** (highest random weight). For every node, calculate `hash(key, node)`, and take the node with the highest value.
- **Jump.** Five lines of arithmetic, no memory. The nodes are numbered from 0 to n − 1.
- **Maglev.** Each node chooses its places in a table in turn, until the table is full. A lookup is one memory access.
- **Slots.** A fixed number, such as 16,384 in Redis Cluster, and a table that says which node has which slot. Somebody maintains it.

Rendezvous is the simplest one that is good at everything except speed:

```go
func pick(key uint64, nodes []uint64) uint64 {
    best, node := uint64(0), nodes[0]
    for _, n := range nodes {
        if s := mix(key ^ n); s > best { // mix: a good, defined hash function
            best, node = s, n
        }
    }
    return node
}
```

Why do so few keys move? If a node is removed, the scores of the others don't change. Only the keys for which it had the highest score need a new winner. And they go to *different* nodes, depending on who was second. The first *k* places are also a natural choice for *k* copies.

One million keys on 100 nodes:

| Method | Fullest / average | Moved when one is added | ... when one in the middle is removed | Lookup | Memory |
|---|---:|---:|---:|---:|---:|
| Modulo | 1.02 | **99%** | **99%** | 3 ns | 1 KiB |
| Ring, 100 points per node | **1.25** | 1.0% | 0.9% | 54 ns | 156 KiB |
| Ring, 1,000 points per node | 1.12 | 1.0% | 1.0% | 84 ns | 1,562 KiB |
| Rendezvous | 1.03 | 1.0% | 1.0% | 166 ns | 1 KiB |
| Jump | 1.03 | 1.0% | **50%** | 31 ns | 1 KiB |
| Maglev, 65,537 entries | 1.03 | 1.6% | 1.5% | 4 ns | 256 KiB |
| Slots, 16,384 | 1.03 | 1.0% | 1.0% | 3 ns | 64 KiB |

(Ryzen 7 5800U on battery, Go 1.26.6. The times are for comparison only. The rest is calculated.)

With 10 nodes, rendezvous needs 16 ns and is faster than the ring. With 1,000, it needs 1.6 µs.

**[Common practice]** How to choose:

| Situation | Method | Reason |
|---|---|---|
| Up to about 100 nodes, clients calculate | **Rendezvous** | even, no table, easy to get right |
| Hundreds of nodes, or several copies with rules about zones | Ring with many points | a lookup grows only with log n |
| Shards that are numbered and never disappear | Jump | no memory. Nothing in the middle can be removed |
| A load balancer that decides per packet | Maglev | one memory access. A few additional keys move |
| Data that has to be *copied* when it moves | **Slots with a directory** | you decide what moves, when, and how fast |

The last line is the important one for databases. With hashing, the *formula* decides what moves. When you move terabytes, you want to decide that yourself. The authors of Dynamo came to the same result: in their paper, fixed partitions replaced random points on the ring.

Two practical rules, whichever you choose. Take a hash function whose result is defined and the same in all versions and languages (Go's `maphash` is different in every process). And hash the *name* of the node, not its position in a list or its IP address, or a restart will move its keys.

### Bounded loads

All of them divide the *keys* evenly, not the *requests*. In the lab, 10,000 requests are in progress on 20 nodes, and 8% are for one key. The busiest node then has 2.59 times the average.

**Consistent hashing with bounded loads** adds a rule: no node may have more than *c* times the average number of requests. If the responsible node is full, the next one on the ring takes the request.

| Limit | Fullest / average | Requests not at their first node | Nodes that have the most popular key |
|---|---:|---:|---:|
| None | 2.59 | 0% | 1 |
| 2.0 × average | 2.00 | 2.9% | 2 |
| 1.5 × average | 1.50 | 6.7% | 3 |
| **1.25 × average** | **1.25** | **10.1%** | 4 |
| 1.1 × average | 1.10 | 15.4% | 5 |

The hot key spreads to four nodes automatically, and 90% of the requests still find their usual node, with its warm cache. For this, someone must know the load of each node. A central load balancer does, and there the method is common (HAProxy, Envoy). A hundred clients that decide independently don't. They need [other means against hot keys](../09-caching/06-stampedes-and-hot-keys.md).

## Adding a node under load

The theoretical part is done: one sixth of the keys move. What does that mean on the day itself? In the simulation, the cache gets 5,000 requests per second for 200,000 keys, and the database has 268 queries per second. At second 0, the sixth node joins, empty:

| Database queries per second | +0 | +5 s | +30 s | +60 s | +120 s | +180 s | Worst second | Additional in total |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Modulo | 2,833 | 1,825 | 1,110 | 696 | 446 | 290 | **2,833** | 74,689 |
| Ring, all at once | 826 | 611 | 431 | 368 | 331 | 263 | 826 | 15,276 |
| Ring, 20 → 50 → 100 → 200 points | 333 | 274 | 276 | 354 | 426 | 540 | 548 | 15,414 |
| Ring, five equal steps | 395 | 324 | 282 | 356 | 293 | 444 | **444** | 15,562 |
| Ring, at once, ask the previous owner | 284 | 261 | 267 | 265 | 269 | 260 | 328 | **0** |

**Modulo** multiplies the load by ten. Whether the database survives that is the subject of [Module 09](../09-caching/07-load-bearing-caches.md).

**Steps make the peak lower, but not the sum.** Every key that moves has to be loaded once, today or in three minutes. So steps are right if the *peak* is dangerous. And make the steps equal. In the third line, the last step from 100 to 200 points moves half of all the keys, and it is as large as all the earlier ones together.

**Asking the previous owner costs the database nothing.** The new node doesn't have the value? Then ask the node that was responsible before, and store the answer here, with the TTL that is *left*. The price is a second call for each miss, for as long as the transition lasts. This needs a client that knows both lists, the old and the new one.

## Two lists at the same time

And here begins the harder problem. The clients don't learn about the new list at the same moment. With a configuration that is distributed within 30 seconds, for half a minute some clients work with five nodes and others with six.

In the simulation, there are 50 clients and 50 changes per second in the database. After every change, the client deletes the key from the node that is right *according to its own list*. The sixth node joins at second 60, is taken out at 200, and comes back at 320. How many answers are outdated?

| Rule | Joins | Leaves | Returns | Oldest value |
|---|---:|---:|---:|---:|
| Everyone uses their own list | 2,528 | 10,755 | 13,401 | 386 s |
| Nodes refuse requests with an older list | **0** | 11,464 | 11,723 | 258 s |
| ... and a node that returns is empty | 0 | 11,464 | **0** | 258 s |
| ... and every node forgets keys that it doesn't own any more | 0 | **0** | 0 | **0 s** |

Each line repairs one error, and you need all of them:

**1. Different lists.** Client A knows six nodes and deletes the key from node 6. Client B knows five, and reads it from node 2. The remedy: the list has a **version**, and each request carries it. A node that knows a newer list refuses the request and sends the new one. That is `MOVED` in Redis Cluster. So a client doesn't have to be informed in time. It is corrected at its first contact.

**2. The returning node.** Node 6 was away for two minutes, and nobody could delete anything there. When it comes back, it has old values with a valid TTL. The remedy: it starts **empty**. This was the incident at the beginning.

**3. The remaining node.** This one is overlooked by nearly everybody, since no node was missing. When node 6 joins, some keys move from node 2 to node 6. Node 2 still *has* them, but nobody asks for them there, and nobody deletes them there. Then node 6 is taken out, and node 2 is responsible again, with values from 140 seconds ago. The remedy: when a node accepts a new list, it **forgets all keys that it no longer owns**. If the previous owner is still being asked during the transition, then each deletion must go to *both*, and the old one forgets its keys at the end.

```mermaid
sequenceDiagram
    participant C as Client
    participant N2 as Node 2
    participant N6 as Node 6
    Note over N2: has price = 10
    Note over N2,N6: list 7: node 6 joins, the key moves
    C->>N6: delete price (now 12)
    Note over N2: still has price = 10, nobody deletes it
    Note over N2,N6: list 8: node 6 leaves
    C->>N2: get price
    N2-->>C: 10
```

These rules apply to everything that has a list of members, not only to caches. A lock service, a queue with assigned partitions, a sharded database: **data that you no longer own must not be able to answer.**

### Who writes the list?

"The newer version wins" works only if two different lists never have the same version. As long as one person or one program writes the list, this holds. As soon as nodes detect failures themselves and change the list, two of them can do it at the same time, and both write version 9. For this, you need consensus ([Module 13](../13-consensus-and-coordination/11-coordinators-and-single-writers.md)). Until then: one place that writes the list, all others read it.

And be careful with automatic removal. A node that doesn't answer for ten seconds may only be busy. If you remove it, its keys go to the others, which are probably busy as well. For caches, it is usually better to go around it for a moment ([P2.5](../09-caching/11-project-distributed-cache.md)) and to change the list only for permanent changes.

## What breaks this design?

- **The nodes are not equal.** A machine with twice the memory needs twice the keys: twice the points on a ring, or weighted rendezvous (score = −weight / ln(h), with h between 0 and 1).
- **Several nodes change at once.** A deployment that replaces all pods changes all names. Give the nodes stable names (a StatefulSet in Kubernetes), or every deployment is a cold start.
- **Two services use the same function with different parameters.** 100 points here, 200 there. They agree on many of the keys, and that is worse than on none, because no one notices.
- **The keys are uneven.** One key with 100 MB is not divided by any of the methods.

## Experiment

```bash
cd projects/labs
go run ./10-scalability/hashlab      # about 10 seconds, no server needed
go run ./10-scalability/joinlab      # about 2 seconds, no server needed
```

In our first version of `hashlab`, the fullest of 1,000 nodes had 2.08 times the average, though the ring had a million points. The cause was a mistake that is easy to make: keys and points were numbers that went through the *same* hash function, and some had the same input. Find the comment in the source, undo the change, and look at the result.

## Exercises

1. **Implementation.** Write weighted rendezvous hashing with a test: a node with weight 2 gets twice as many keys as one with weight 1, and if a weight changes, only keys to or from this node move.
2. **Prediction.** In `joinlab`, reduce the TTL from 600 to 60 seconds. What happens to the additional queries, and to the outdated answers in the second part?
3. **Architecture.** A WebSocket service with 40 instances wants to find the instance of a user by hashing. Which method do you choose? What happens in a deployment? Is hashing the right idea here?
4. **Failure.** During the transition with "ask the previous owner", the previous owner fails. What do the clients do, and what does the database see?

## Common misconceptions

- **"Consistent hashing divides the load evenly."** It divides keys, and with 100 points per node only to within 25%.
- **"Consistent hashing is needed for sharded databases."** Most use fixed slots or ranges with a directory.
- **"Only 1/n of the keys move, so it's harmless."** For this sixth, the cache is cold. Calculate the peak.
- **"The TTL cleans up after changes in the group."** Yes, after the TTL. In the experiment that took over six minutes.

## Interview perspective

Consistent hashing is the answer that everybody has learned. You stand out with what comes after it. Know one alternative (rendezvous) and explain it in two sentences. Say what a table with slots does better when data has to be copied. Then move the conversation to changes: what the clients do while they have different lists, why requests carry a version, and why a node that returns must be empty. That is what running such a system is about.

## Solution to the prediction

At least **one sixth**, 17% of the keys.

In total, the steps save **nothing**: 15,414 additional queries instead of 15,276. They reduce the *peak*, from 826 to 548 per second with these steps, and to 444 with five equal ones.

## Summary

Almost any method except modulo moves only the keys that have to move. For up to about 100 nodes, rendezvous is simple and even. When data has to be copied, use slots and a directory, so that you control the move. A new node brings a cold share of the cache: divide it into equal steps, or ask the previous owner. And give the list of members a version, refuse requests with older ones, start returning nodes empty, and forget what you no longer own.

## Further reading

- [A Fast, Minimal Memory, Consistent Hash Algorithm](https://arxiv.org/abs/1406.2294) — Lamping, Veach, 2014 (type: paper). Jump hash, with an explanation of the five lines.
- [Consistent Hashing with Bounded Loads](https://arxiv.org/abs/1608.01350) — Mirrokni, Thorup, Zadimoghaddam, 2016 (type: paper). The first pages are enough for the idea.
- [Maglev: A Fast and Reliable Software Network Load Balancer](https://www.usenix.org/conference/nsdi16/technical-sessions/presentation/eisenbud) — Eisenbud et al., NSDI 2016 (type: paper). Section 3.4 has the table and its trade-off between evenness and movement.
- [Dynamo: Amazon's Highly Available Key-value Store](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) — DeCandia et al., SOSP 2007 (type: paper). Section 6.2 on three strategies for dividing the ring.
