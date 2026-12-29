---
title: "Redis runs one command at a time, and everybody waits for it"
sidebar_label: Redis and Memcached
description: "How Redis and Memcached work inside: the single command thread and what blocks it, throughput with pipelining and I/O threads, what survives a crash, hash slots and a measured failover, slabs, and which one to choose."
---

# Redis runs one command at a time, and everybody waits for it

A developer wants to know how many sessions exist and types `KEYS session:*` into the production Redis. It takes 89 ms. During this time, *no other command is executed*. For 89 ms, every request of every service that uses this Redis stands still. The dashboard of a team that has never heard of sessions turns red.

This is not a bug. It follows from the decision that makes Redis simple and fast.

:::tip[Predict first]
Eight clients each send a small `GET` every millisecond. Another client runs `KEYS` over a million keys (89 ms) again and again, with a pause of 250 ms in between. What are the median and the p99 of the small `GET`s? Then: Redis writes its log with `appendfsync everysec`, and you kill the process with `SIGKILL`. How many seconds of confirmed writes are lost?
:::

## One thread for all commands

Redis waits for all connections at the same time with [`epoll`](../02-operating-systems/06-io-multiplexing.md), and executes the commands one after another in a single thread. This has great advantages: no locks, no races, and every command is atomic. `INCR` cannot lose an update, and a Lua script runs without interruption.

The disadvantage is the same sentence read the other way: **the slowest command sets the pace for everyone.** The lab measures the small `GET`s of eight clients, from the moment at which each *should* have been sent:

| At the same time, again and again, 250 ms apart | It takes | `GET` p50 | `GET` p99 | Slowest | Control |
|---|---:|---:|---:|---:|---:|
| Nothing | | 0.6 ms | 1.2 ms | 5 ms | 5 ms |
| `KEYS` over 1 million keys | 89 ms | 0.8 ms | **87 ms** | 93 ms | 5 ms |
| The same search with `SCAN` | 305 ms | 0.5 ms | 1.2 ms | 6 ms | 6 ms |
| `SMEMBERS`, 300,000 members | 41 ms | 0.7 ms | **22 ms** | 34 ms | 1 ms |
| A Lua script that counts to 5 million | 30 ms | 0.7 ms | **27 ms** | 32 ms | 6 ms |

The median hides the problem and the p99 shows it. `SCAN` takes more than three times as long in total, but it does the work in small steps, and others get their turn in between.

The *control* is a goroutine that wakes up every millisecond and never talks to Redis. Its longest delay is in the last column. When nothing else runs, the slowest `GET` is no slower than the control, so those 5 ms belong to the machine and not to Redis. An earlier version of the lab had no control. It showed a "slowest" of 24 ms for an idle Redis, and the cause was a laptop that paused *all* programs for 23 ms every few seconds. **Before you blame a server for its slowest request, check what the same machine does without it.**

What to avoid, and what to use instead:

| Blocks | Better |
|---|---|
| `KEYS` | `SCAN`, or a set that lists the keys |
| `DEL` of a large object (200,000 fields: about 10 ms) | `UNLINK`, which frees the memory in another thread (0.1 ms) |
| `HGETALL`, `SMEMBERS`, `LRANGE 0 -1` on large objects | `HSCAN`, `SSCAN`, or smaller objects |
| Long Lua scripts | Short ones. The limit is your latency goal |
| Values of several MB | Smaller values |

`SLOWLOG GET` shows the evidence afterwards, with the command and its duration. You can also forbid dangerous commands for a user with an ACL.

### "Single-threaded" is not the full story

**[Implementation detail, Redis 8.12]** The commands run in one thread. But other threads free memory, write the log to disk, and, if you set `io-threads`, read requests from the network and write the answers. That helps, because for small commands, the network is most of the work:

| `GET` per second | 16 clients | 64 clients |
|---|---:|---:|
| Redis, default | 111,000 | 118,000 |
| Redis with `io-threads 4` | 211,000 | **250,000** |
| Redis, 16 commands per request (*pipelining*) | **1,231,000** | |
| PostgreSQL, primary key lookup | 168,000 | 203,000 |

Client and server shared the machine, so these are orders of magnitude. Two of them are instructive:

- **Pipelining brings a factor of 11.** The commands themselves are cheap: more than a million per second in one thread. What costs is a system call for each of them. Send several commands at once whenever you can.
- **PostgreSQL is not slower here.** It uses all cores for this and Redis only one. "Redis, because it can do more reads per second" is not an argument for simple lookups. The argument is that those cores are then free for something else.

## What survives a crash?

Redis keeps its data in memory. Persistence is optional:

| Setting | What it does | Confirmed before `SIGKILL` | After the restart |
|---|---|---:|---:|
| No persistence | Nothing | 109,039 | **nothing** |
| `appendonly yes`, `appendfsync everysec` | Writes each change to a log, `fsync` once per second | 94,478 | 94,478 |
| `appendonly yes`, `appendfsync always` | `fsync` before each answer | 4,670 | 4,671 |

In the second line, **nothing was lost**, although the documentation speaks of about one second. Both are right. Redis had handed the data to the operating system before it answered, and that survives the death of the *process*. The second is lost if the *machine* fails, by a power cut or a kernel crash. It is the same difference as in [Module 07](../07-storage-engines/02-durability-protocols.md). A test with `kill -9` does not show it.

`always` is honest and costs a factor of 20 with a single client, as `fsync` always does. The last line contains one write more than was confirmed. It was executed, and the client never got the answer. After every crash there are such writes with an unknown result.

The other form of persistence is the **snapshot** (RDB). Redis creates a child process with `fork`, and the child writes the memory to a file. Both share the memory pages until one is changed, and then the page is copied. So with many writes, a snapshot can need [up to twice the memory](../02-operating-systems/02-virtual-memory.md) in the worst case. The `fork` itself stops Redis for a moment, which can be noticeable with many gigabytes.

**[Common practice]** For a pure cache, switch both off, or accept a snapshot from time to time so that a restart is not completely cold. If you store something that exists nowhere else, use `everysec` *and* a replica, and write down how much may be lost.

## Replicas: fast, and not a guarantee

A primary sends its changes to replicas **asynchronously**. It confirms a write before a replica has it. If the primary fails at this moment, the write is gone. `WAIT 1 100` waits up to 100 ms until a replica has received the data, and makes a loss less likely. The documentation promises no more than that: `WAIT` [does not make Redis a strongly consistent store](https://redis.io/docs/latest/commands/wait/). In the failover below, no confirmed write was lost, because the replica was on the same machine and only microseconds behind. That is luck and not a guarantee.

For a cache, this is fine. For locks, sequence numbers or money it is not. See [Module 08 on replicas](../08-databases/09-replication-and-failover.md), where the same trade-off is a setting.

## Redis Cluster

A cluster divides all keys into 16,384 **hash slots**, `CRC16(key) mod 16384`. Each primary owns some of them. This is the [fixed number of slots](../08-databases/12-partitioning-and-sharding.md) from Module 08. There is no proxy: the *client* knows the map of the slots and goes to the right node. If it is wrong, the node corrects it:

```text
SET user:1 Ada, sent to port 7001:     MOVED 10778 127.0.0.1:7002
MGET user:1 user:2:
                    CROSSSLOT Keys in request don't hash to the same slot
MGET user:{42}:name user:{42}:cart:    Ada 3
```

The second line surprises many people. Both keys are on the *same node*, and the command is still refused, because their slots differ and could be separated at any time. Commands with several keys, transactions and scripts work only within one slot. If a key contains `{...}`, only this part is hashed, so you can keep keys together on purpose. Do not overdo it: `{tenant-1}` puts everything of the largest customer into one slot, which cannot be divided any more.

### A failover, measured

The lab kills one of three primaries. Each has one replica, and the node timeout is 2 seconds:

```text
after   72 ms: Connection refused
after 3124 ms: CLUSTERDOWN The cluster is down
after 3968 ms: the replica has taken over
```

In six successful runs, it took between 3.8 and 4.6 seconds. With the default timeout of 15 seconds, it takes correspondingly longer. During this time, a third of the keys is unavailable, so the application needs [an answer for that](./07-load-bearing-caches.md).

Three details from this drill:

- **`CLUSTERDOWN` applies to the entire cluster**, including the slots of healthy nodes. By default (`cluster-require-full-coverage yes`), a cluster stops completely if a single slot has no owner. For a cache, you usually want `no`.
- **A replica that has never been synchronized does not count.** The first version of the lab killed the primary three seconds after the cluster was created. In four of five attempts there was no failover at all, and the cluster stayed down. By default, a primary waits 5 seconds before it sends its data to a new replica, and a replica without data does not take over. `cluster info` had long said `ok`. So check `master_link_status:up` on every replica, above all after maintenance, before you restart the next node.
- **[Implementation detail, Redis 8.12]** A node now refuses to start if its cluster port is open without authentication. You must use TLS for it, or confirm with `cluster-bus-port-protected-mode no` that only trusted machines can reach it. Older guides do not mention that. Do not simply copy the second option. First make sure it is true.

If a cluster is more than you need, *Redis Sentinel* watches a single primary and its replicas, and does the failover. For many services, that is enough.

## Memcached: less, on purpose

Memcached stores bytes under a key, with a TTL. It has no lists, no scripts, no persistence and no replication. What it does have:

- **Many threads.** All cores execute commands, with small locks. A large value for one client does not stop the others.
- **Slabs.** The memory is divided into pages of 1 MB, and each page into chunks of one size. **[Implementation detail, 1.6]** The sizes grow by a factor of 1.25. An entry goes into the smallest chunk that fits. So the memory never fragments, and in return each entry wastes a little: the 113 bytes in the lab take a chunk of 192.
- **An LRU in segments.** New entries start in `HOT`. Only those that are used again reach `WARM`, and the others are evicted from `COLD`. This [protects against scans](https://github.com/memcached/memcached/blob/1.6.47/doc/new_lru.txt), similar to the policies in [Chapter 5](./05-eviction-and-admission.md).
- **Clients that divide the keys.** The servers do not know each other. Each client calculates with [consistent hashing](../08-databases/12-partitioning-and-sharding.md) which server has a key. All clients must use the same list and the same method. Otherwise, two of them look for the same key in different places, and a deletion misses one copy.

If a server fails, its keys are gone, and nothing takes over. For a cache, that is an acceptable answer.

## Which one?

| You need | Choose |
|---|---|
| Lists, sorted sets, counters, scripts, streams | Redis |
| Rate limits, leases, conditional writes | Redis |
| Persistence or a replica | Redis |
| Only small values and very high throughput on one machine | Memcached |
| As little operation as possible | What your cloud provider runs for you |

**Redis or Valkey?** In 2024, Redis changed its license, and [Valkey](https://valkey.io/) continued from the last free version, 7.2. Since version 8, Redis is available under three licenses, one of them the AGPL. Valkey uses the BSD license, and the large cloud providers offer it. The basics in this chapter are the same in both. But newer commands differ. `SET ... IFEQ`, for example, exists in both, with details that you must check for your version.

## Is it acceptable to lose sessions?

Many teams store login sessions in Redis and call it a cache. Test the word: **a cache is a copy of something that exists elsewhere.** A session exists only here. If it is lost, all users are logged out. That may be acceptable. But then somebody has to decide it, and everyone's new login at the same moment is [a load of its own](./07-load-bearing-caches.md), with password hashes that are slow on purpose.

If it is not acceptable, there are three options: sessions in PostgreSQL with Redis in front of them, a Redis of their own with `noeviction`, persistence and a replica, or signed tokens that need no storage and [cannot easily be revoked](../19-security/02-sessions-and-tokens.md#what-does-it-cost-to-take-a-token-back).

## What breaks this design?

- **One Redis for everything.** The cache needs eviction, the job queue forbids it, and a report with `SMEMBERS` stops both. Separate them. Small instances are cheap.
- **`maxmemory` is not set.** Redis grows until the kernel ends it. **[Common practice]** Set it to 60 to 75% of the memory if you use snapshots.
- **No timeout in the client.** The default of many libraries is several seconds. A cache that answers after 3 seconds is worse than none.
- **Pipelines and `MULTI` are confused.** A pipeline saves round trips and is not atomic. `MULTI` is atomic, but it does not roll back when a command fails.

## Experiment

```bash
cd projects/labs/09-caching && docker compose up -d --wait && eval "$(./addr.sh)"
(cd .. && go run ./09-caching/redislab)   # who waits for whom, 20 seconds
./throughput.sh                           # 45 seconds
./redis.sh                      # crash, eviction, client tracking, 30 seconds
./cluster.sh                              # slots and a failover, 15 seconds
```

Redis 8.12.2 and PostgreSQL 18.7 in Docker, go-redis 9.24.1, Ryzen 7 5800U on mains power, Ubuntu 24.04. The cluster runs in a single container without a network, so its port cannot be reached from outside.

## Exercises

1. **Prediction.** You replace `KEYS` by a Lua script that uses `SCAN` in a loop until it is finished. What does this do to the other clients?
2. **Implementation.** Write a function that deletes all keys with a given prefix without raising the p99 of others above 2 ms. Measure it with `redislab`.
3. **Debugging.** Every five minutes, the latency of Redis rises for 300 ms. `SLOWLOG` is empty. Name two causes that never appear in the slow log, and how to prove each.
4. **Design.** A shop stores baskets in Redis. Decide on persistence, replica, eviction and TTL, and say in one sentence what a customer sees after the worst single failure.

## Common misconceptions

- **"Redis is single-threaded, so it is slow."** One thread executes more than a million simple commands per second. The network is the limit.
- **"`everysec` loses one second when Redis crashes."** Only when the machine crashes.
- **"A cluster makes Redis highly available."** Only with replicas that are synchronized, and after a break of several seconds.
- **"The replica has everything."** It has everything up to a moment ago.

## Interview perspective

"Why is Redis fast?" The answer "because it is in memory" is weak, since the database is in memory too. Better: small commands, no locks, one thread that never waits, and simple data structures. Then name the price without being asked: one slow command blocks all. If you use Redis for more than a cache, say what is lost in a failover.

## Solution to the prediction

The median stays almost the same, **0.8 ms** instead of 0.6. The p99 is **87 ms**, as long as the `KEYS` command. For about a quarter of the time (89 of every 339 ms), nobody is served.

With `everysec`, `SIGKILL` loses **nothing**. The operating system already has the data. Only a failure of the machine costs up to about a second.

## Summary

Redis executes commands in one thread. That makes each of them atomic, and each slow one a problem for all. Pipelining and I/O threads raise the throughput, because the network is the bottleneck. Persistence, replicas and clusters each have a gap that you should be able to name: the last second, the last writes, and the seconds until the failover. Memcached does less, uses all cores, and forgets everything when it stops. And before you call something a cache, check whether another copy exists.

## Further reading

- [Redis persistence](https://redis.io/docs/latest/operate/oss_and_stack/management/persistence/) — Redis (type: documentation). Precise about what is lost and when.
- [Redis cluster specification](https://redis.io/docs/latest/operate/oss_and_stack/reference/cluster-spec/) — Redis (type: specification). Read the section on write safety before you store anything important.
- [Diagnosing latency issues](https://redis.io/docs/latest/operate/oss_and_stack/management/optimization/latency/) — Redis (type: documentation). The best checklist for an incident.
- [Memcached: threads](https://github.com/memcached/memcached/blob/1.6.47/doc/threads.txt) and [the new LRU](https://github.com/memcached/memcached/blob/1.6.47/doc/new_lru.txt) (type: documentation). Two short texts by the developers.
