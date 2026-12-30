---
title: "Three small servers that nobody may overload"
sidebar_label: Consensus in production
description: "etcd, ZooKeeper and Consul: what they promise and what they are for. Costs, limits and failures measured on a real etcd, what belongs in it and what doesn't, a 73-hour outage, and how databases use thousands of small groups instead of one."
---

# Three small servers that nobody may overload

It begins with the leader election of one service. etcd is there anyway. Then somebody stores the configuration in it, which is practical, because every service sees changes immediately. Then feature flags. Then the sessions of the users, "only 2 KB each".

One Tuesday, a deployment restarts 4,000 clients. All of them read everything and set up their watches. The three servers have so much to do that heartbeats are late. A new leader is elected, all clients connect again, and read everything. Now nobody has a leader, a configuration or a lock, in *any* service.

:::tip[Predict first]
A real etcd, three servers on one laptop, values of 256 bytes. Which is faster: writing with 100 clients or reading with one? How long can nobody write after the leader was killed? And with two of three servers gone, does a *read* still work?
:::

## What they have in common

etcd, ZooKeeper and Consul are the same idea in three versions: a small, replicated store that is always consistent, with exactly the building blocks that you need for coordination.

| | etcd 3.7 | ZooKeeper 3.9 | Consul |
|---|---|---|---|
| Protocol | Raft | Zab | Raft |
| Data | flat keys, sorted, with versions | a tree of small nodes | keys, plus services with health checks |
| "This belongs to a living client" | lease, attached to keys | ephemeral node, belongs to a session | session, attached to locks |
| "Tell me when it changes" | watch from any revision on | watch, also permanent | blocking query |
| "Only if nothing has changed" | transaction with conditions | version check, `multi` | check-and-set |
| A number that only grows | **revision** of the whole store | `zxid`, or a sequential node | `ModifyIndex`, `LockIndex` |
| Default for reads | linearizable | from the connected server, possibly old | leader without asking, with a small window |

The second to last line is what makes them useful for locks: it is a [fencing token](./10-locks-and-leases.md).

The last line is what surprises people. ZooKeeper guarantees that a client never goes *back* in time, and that its own writes are visible in order. It doesn't guarantee that the client sees the newest value from others. For this, call `sync` before the read. Consul's default is right "in almost all cases", as its documentation says, and `consistent` closes the gap for one round trip.

### The three building blocks

**A lease** is a promise with an expiry time: "I'm alive". The client renews it. If it doesn't, *all* keys attached to it disappear. This gives you membership lists, service discovery and locks.

**A watch** delivers all changes to a range of keys, in order, without gaps. "Without gaps" is the valuable part. The recipe: read everything and remember the revision, then watch from the *next* revision on. If the connection breaks, continue from the last one that you have seen.

**A transaction** checks conditions and then writes, as one step: "If `leader` doesn't exist, write my name." That is compare-and-set, and Chapter 1 has said that it's equivalent to consensus.

## What it costs

`etcdlab` measures etcd 3.7.5: three servers in containers on **one** laptop, on battery, with one shared disk. Take the ratios, not the numbers.

| | Clients | Per second | p50 | p99 |
|---|---:|---:|---:|---:|
| write | 1 | 625 | 1.56 ms | 2.62 ms |
| write | 100 | **14,122** | 7.22 ms | 13.51 ms |
| read, linearizable (default) | 1 | 853 | 1.10 ms | 1.85 ms |
| read, linearizable (default) | 100 | 31,818 | 2.90 ms | 8.02 ms |
| read, serializable (one server, maybe old) | 1 | 2,412 | 0.40 ms | 0.68 ms |
| read, serializable (one server, maybe old) | 100 | 45,815 | 1.87 ms | 5.63 ms |

- 100 clients write 23 times as much as one, because they share the `fsync`.
- With one client, a linearizable read takes clearly longer than one from memory: almost three times as long here, 1.6 times in a later run. That is ReadIndex, a round trip that you now see on real servers.
- Everything is limited to one leader. A fourth and fifth server don't increase the first line.

In etcd's own documentation, there are 44,341 writes per second with 1,000 clients on three virtual machines. The order of magnitude for planning is: **thousands to tens of thousands per second, for the whole cluster, for all users together.**

## What it refuses

```text
a value of 2 MB: etcdserver: request is too large
a watch from a revision that has been compacted:
  mvcc: required revision has been compacted
```

| Limit in etcd 3.7 | Default |
|---|---|
| one request | 1.5 MiB |
| the whole database | 2 GiB, more than 8 GiB isn't recommended |
| operations in one transaction | 128 |
| history | until it is compacted |

If the database reaches its quota, etcd raises an alarm and accepts **only reads and deletes** until somebody has cleaned up and removed the alarm. For a cluster that holds the state of Kubernetes, this means that nothing can be started or changed.

The second message is important for everybody who writes a watch. If a client was away for longer than the history goes back, there *is* no gapless continuation. It must read everything again. Code that doesn't handle this error stops silently, with old data.

## What happens when something fails

The longest gap between two confirmed writes, five attempts each. The client tries again after 200 ms:

| | |
|---|---|
| the leader is killed | 1,207 · 1,208 · 1,217 · 1,218 · 1,420 ms |
| the leader hands over first (`MoveLeader`) | 8 · 202 · 203 · 204 · 205 ms |

The first line is the election timeout of [Chapter 3](./03-raft-elections-and-replication.md#how-long-is-nobody-there), where the simulation said 1,213 ms at the median. The second line is the 200 ms pause of the client. So **maintenance needs no outage if you hand over the leadership first**, and if the client doesn't wait longer than necessary.

And without a majority:

```text
put stock=16              after 3001 ms: failed: context deadline exceeded
get stock (linearizable)  after 3001 ms: failed: context deadline exceeded
get stock (serializable)  after    1 ms: ok, stock=17
```

The last server still has the data. It only doesn't know any more whether it's current, and it says so by not answering. If you ask it explicitly for possibly old data, it answers in one millisecond. For a service that only needs its configuration, this is a legitimate way to survive the outage.

:::note[What do the clients do in the meantime?]
This is the real question for the design. If etcd is gone for five minutes, should the services stop? Almost never. They should continue with the last known configuration, the last known list of servers, and no *new* locks. A coordination service is allowed to fail if its users have a plan for it.
:::

## What belongs in it

| Yes | No |
|---|---|
| who leads | user sessions |
| which worker has which shard | the work itself: queues, jobs, events |
| which servers are alive (hundreds, thousands) | metrics, heartbeats of 100,000 devices |
| configuration that all must see in the same order | files, images, large JSON documents |
| small locks, versions, schema numbers | counters that change with each request |

A rule of thumb with three questions. Is it **small** (kilobytes)? Does it change **rarely** (per second for the whole company, not per user)? Does it do **damage** if two see it differently? Only with three times yes does it belong here. For the second column, there are databases, queues and object stores.

## 73 hours

In October 2021, Roblox was down for 73 hours. The trigger was Consul, in the version with a new streaming feature that was meant to *reduce* the load. Under very high read and write load, it led to contention. A second problem in BoltDB, the store for the Raft log, made it worse. What made it last so long, according to their own report:

- **One** Consul cluster served several purposes: finding services, health checks, locks, and a key-value store.
- The monitoring depended on the systems that had failed.
- Two unrelated causes looked like one.
- New, faster hardware for the servers made the contention worse, not better.

None of these is about Raft. The protocol did what it should. The lesson is about the **blast radius**: what everybody depends on must be small and boring. Separate clusters for separate purposes, limits per client, and monitoring that works without it.

## Many small groups

One Raft group has one leader, one log, and one limit. How do CockroachDB, TiKV or Spanner store terabytes? They divide the data into **ranges**, and each range is its own small group.

```mermaid
flowchart TB
    subgraph N1 [Node 1]
      A1["range A: leader"]
      B1["range B"]
      C1["range C"]
    end
    subgraph N2 [Node 2]
      A2["range A"]
      B2["range B: leader"]
      D2["range D"]
    end
    subgraph N3 [Node 3]
      A3["range A"]
      C3["range C: leader"]
      D3["range D"]
    end
    subgraph N4 [Node 4]
      B4["range B"]
      C4["range C"]
      D4["range D: leader"]
    end
```

| | One group | 10,000 groups on 30 nodes |
|---|---|---|
| Leaders | one node does everything | about 333 per node |
| Throughput | of one node | grows with the nodes |
| A node fails | an election | about 333 elections, distributed over the others |
| A new node | copies *everything* | takes over ranges, one after the other, from many sources |
| A write to two ranges | an ordinary entry | a [distributed transaction](./08-distributed-transactions.md) |

New problems come with it:

- **Heartbeats.** 10,000 groups × 2 followers × 10 per second would be 200,000 messages per second, for doing nothing. CockroachDB combines them: each pair of nodes exchanges *one* heartbeat per tick, no matter how many ranges they share.
- **`fsync`.** Hundreds of logs on one disk must share one `fsync`, or the disk only does this.
- **Hot ranges.** They are divided, and their leaders are moved. For this, somebody must observe the load.
- **Who knows where a range is?** Again a table, which is a range itself, and clients cache it.
- **Failures aren't independent.** With 10,000 randomly chosen groups of three, almost *any* two nodes share some range. If both fail at once, some range has no majority. [Module 12](../12-replication-and-consistency/01-why-replicate.md) has calculated this.

The step from one group to many is the step from a coordination service to a database.

## Operating one

- **Three or five servers, on different machines, in different zones.** Seven are the upper limit that etcd's documentation names.
- **A disk of its own.** `fsync` decides about everything. Monitor its p99: in etcd, `etcd_disk_wal_fsync_duration_seconds`.
- **Four numbers**: leader changes, `fsync` p99, size of the database compared to the quota, and proposals that are waiting.
- **Backups**, although there are three copies. A `delete --prefix ""` is replicated to all of them, perfectly.
- **Limits per client**, and random pauses when they reconnect.
- **Practice**: kill the leader, lose the majority, restore a backup.

## What breaks this design?

- **"It's there anyway."** The most common cause of all. See the beginning.
- **All services need it for every request.** Then its availability is an upper limit for all. Cache the result, and go on with it if etcd is gone.
- **Circular dependency.** etcd runs on Kubernetes, which needs etcd. DNS needs Consul, and Consul finds its members with DNS.
- **A watch on everything.** 4,000 clients × every change = 4,000 messages per change. Watch only what you need, or put a distributor in between.
- **A short lease with many clients.** 10,000 leases of 5 seconds are thousands of renewals per second.
- **No compaction.** The history grows until the quota is reached.

## Experiment

```bash
cd projects/labs
(cd 13-consensus-and-coordination && docker compose up -d --wait e1 e2 e3)
# 90 seconds, kills and starts its own containers
go run ./13-consensus-and-coordination/etcdlab
(cd 13-consensus-and-coordination && docker compose down -v)
```

While it runs, look at a second terminal: `docker exec bem-consensus-e1-1 etcdctl endpoint status --cluster -w table`. Who leads, and in which term? Write a watch that survives a compaction: read everything, watch from there, and begin again after the error.

## Exercises

1. **Calculation.** 2,000 services with one lease each, TTL 10 s, renewed every 3 seconds, and each has a watch on a list of all services. How many writes and messages per second in quiet times? What happens when 200 of them are restarted?
2. **Design.** A team wants to store the shopping carts in etcd, "because it's so reliable". 50,000 active users, 4 KB each, a change every 20 seconds. Calculate it, and answer kindly.
3. **Design.** Your services get their configuration from etcd. It is gone for an hour. Write down for each use what should happen: start of a new instance, a running instance, a lock that is held, a leader election.
4. **Production.** Which of your systems use a coordination service, directly or through something else? Draw the arrows. Are there circles?

## Common misconceptions

- **"etcd is a small, fast database."** It is a slow one that never lies.
- **"With five servers it does more."** It *survives* more, and does a bit less.
- **"ZooKeeper reads are always current."** They are in order. Current only after `sync`.
- **"Without etcd, everything stops."** Only if you have built it that way.

## Interview perspective

When you put etcd or ZooKeeper into a design, expect "why?" and "what does it store?". Say: only who leads, who owns what, and small configuration. The data itself goes elsewhere. Name an order of magnitude (some ten thousand operations per second for everything), the gap after a failure (a bit more than a second), and what your services do if it's gone. When asked how a database scales with Raft, say: one group per range, combined heartbeats, a shared `fsync`, and that transactions over two ranges now need something more.

## Solution to the prediction

Writing with 100 clients: 14,122 per second against 853 for one reading client. One client can't do more than one round trip after the other.

After the leader was killed, nobody could write for **1.2 to 1.4 seconds** (up to 1.6 in a later run). With two of three servers gone, a normal read fails, because the last server can't know whether its data is current. A serializable read works, in 1 ms, and may be old.

## Summary

etcd, ZooKeeper and Consul offer leases, watches, conditional writes, and a number that only grows, in small, consistent form. They manage thousands to tens of thousands of operations per second in total, and are made for small data that changes rarely and does damage if two see it differently. After the loss of a leader, writes stop for a bit more than a second, and hardly at all if it hands over. Without a majority, they refuse, and their users need a plan for that. Because everybody depends on them, they must stay small. Databases use the same protocol with thousands of small groups, and get throughput in exchange for distributed transactions.

## Further reading

- [etcd versus other key-value stores](https://etcd.io/docs/v3.7/learning/why/) — etcd documentation (type: documentation). Also contains the clearest warning about locks.
- [ZooKeeper Programmer's Guide](https://zookeeper.apache.org/doc/r3.9.4/zookeeperProgrammers.html) — Apache (type: documentation). The section on consistency guarantees, with the example of two clients.
- [Roblox Return to Service](https://about.roblox.com/newsroom/2022/01/roblox-return-to-service-10-28-10-31-2021) — Roblox, 2022 (type: postmortem). 73 hours, described with great honesty.
- [Scaling Raft](https://www.cockroachlabs.com/blog/scaling-raft/) — Cockroach Labs (type: article). From one group to hundreds of thousands.
- [The Chubby lock service](https://research.google.com/archive/chubby-osdi06.pdf) — Mike Burrows, 2006 (type: paper). Why a lock service is easier to sell to developers than a library for consensus.
