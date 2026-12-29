---
title: "Project P2.5 · Distributed cache"
sidebar_label: "Project: Distributed cache"
description: "Connect several cache nodes with a client that divides the keys: a ring with virtual nodes, two copies per key, leases, a local tier for hot keys, versioned membership, and a chaos test that kills a node under load."
---

# Project P2.5 · Distributed cache

**Module:** 09 · Caching, completed with 10 · Scalability · **Level:** 2 · **Builds on:** P1.6, P1.3 · **Code:** `projects/distcache/`

## Why are we building this?

One cache server is a map with a network connection. With several, new questions arise: who has which key? What happens to it when a server is added? What if two clients disagree about the list of servers? And what if one server is gone and its keys all go to the database at the same moment?

Memcached leaves these questions to the client. Redis Cluster answers them in the server. You will build a small version of the first with some ideas from the second, and you will learn that the difficult part is not the network. It is the moment in which the group changes.

## What concepts does it teach?

- **Consistent hashing** with virtual nodes, and its deviation in numbers ([Module 08](../08-databases/12-partitioning-and-sharding.md)).
- **Two copies of each key** without any guarantee of consistency, and what "good enough for a cache" means exactly.
- **Leases in the server** ([Chapter 4](./04-invalidation.md)), against old values and stampedes.
- **Hot keys** and a local tier ([Chapter 6](./06-stampedes-and-hot-keys.md)).
- **Membership with versions:** old clients must notice that they are old.
- **Failure as the normal case:** short time limits, a break after errors, and protection for the database ([Chapter 7](./07-load-bearing-caches.md)).

## What are we deliberately NOT implementing?

- **Automatic agreement about the members.** An operator publishes the list. Detecting failures (P2.6) and agreeing on them (Modules 11 to 13) come later.
- **Strong consistency between copies.** It is a cache.
- **Persistence, transactions, data structures, authentication.** Bytes under a key. Nodes listen on localhost.
- **Moving data between servers in the background**, before the milestones for Module 10.

## What assumptions are we making?

- **The database is the truth.** Every entry may disappear at any time, without a wrong result.
- **Every entry has a TTL**, and the server refuses entries without one. It limits all errors that remain.
- **Nodes fail by stopping or by being slow.** They do not send wrong data.
- **Fewer than 100 nodes**, so each client can know all of them.

## What would break at larger scale?

- **Connections.** 1,000 clients with a pool for each of 100 nodes have hundreds of thousands. Facebook used proxies for that.
- **A page with 100 keys** asks nearly every node, and [the slowest one determines the time](../08-databases/12-partitioning-and-sharding.md).
- **Publishing the list by hand.** With many nodes, one is always broken.

## How could we evolve it?

- Failure detection from **P2.6** replaces the list that is maintained by hand.
- Consensus ([Module 13](../13-consensus-and-coordination/01-the-consensus-problem.md)) gives the list one order that all accept.
- Metrics and traces across client and server ([Module 15](../15-observability/11-project-instrumentation-pass.md)).

---

## Specification

### Interface

```go
// Package distcache is a client for a group of cache nodes.
package distcache

// Members is a version of the group. Two lists with the same version are identical.
type Members struct {
    Version uint64
    Nodes   []Node // name and address; the position on the ring comes from the name
}

type Config struct {
    Members     Members
    Copies      int           // nodes per key, for example 2
    Points      int           // virtual nodes per node, for example 200
    Timeout     time.Duration // for one call to one node, for example 20 ms
    LocalBytes  int64         // size of the local tier; 0 switches it off
    LocalTTL    time.Duration // at most 1 s
    MaxLoads    int           // simultaneous load functions in this process
}

func New(cfg Config) (*Client, error)

func (c *Client) Get(ctx context.Context, key string) (value []byte, found bool)
func (c *Client) GetMany(ctx context.Context, keys []string) map[string][]byte

// Load gets the value, or loads it under a lease and stores it. If the group cannot
// be reached, it still calls load, within MaxLoads. Beyond that it returns ErrOverloaded.
func (c *Client) Load(ctx context.Context, key string, ttl time.Duration,
    load func(context.Context) ([]byte, error)) ([]byte, error)

// Delete removes the key from all its nodes and from the local tier. The error names
// every node that did not confirm. The caller decides whether to repeat.
func (c *Client) Delete(ctx context.Context, key string) error

func (c *Client) SetMembers(m Members) error // refuses older versions
```

The server is a separate program, `cmd/distcached`. It uses your P1.6 as storage. The connections in the client come from your P1.3.

### Protocol

Binary frames over TCP: length (4 bytes), version of the group (8 bytes), request number (4 bytes), operation (1 byte), then the fields. Limit the length *before* you allocate memory. Several requests may be under way on one connection, and the request number assigns the answers.

| Operation | Answer |
|---|---|
| `GET key` | value, or "not found" |
| `LEASE key` | value, or a **token**, or "somebody is loading, come back in *n* ms" |
| `PUT key token ttl value` | stored, or refused because the token is no longer valid |
| `DELETE key` | confirmed. Makes a token for this key invalid |
| `MEMBERS` | the current list |
| `STATS` | hits, misses, evictions, bytes, most popular keys |

Every request carries the version of the client's list. If the node has a newer one, it answers `NEWER` with this list and does **not** execute the request. That corresponds to `MOVED` in Redis Cluster. If the node has an older one, the client sends it the new list first.

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| All clients with the same list choose the same nodes, on every platform | any order of the nodes in the list | `TestRingIsDeterministic` (fixed expected values in the test) |
| The fullest node has less than 1.25 times the average number of keys | 10 nodes with 200 points, 100,000 keys | `TestRingBalance` |
| If a node is added to *n* nodes, only keys that go to the new node change their first node | 1 to 20 nodes | `TestRingMovesOnlyToNewNode` |
| The copies of a key are on different nodes | at least `Copies` nodes | `TestCopiesAreDistinct` |
| A value that was loaded before a confirmed `Delete` is not stored afterwards **on a node that confirmed** | slow load function | `TestLeaseRefusesOldValue` |
| For one key, a node gives out at most one valid token at a time | 100 clients at once | `TestOneLeasePerKey` |
| No call takes longer than `Timeout` for each node it asks | a node that accepts connections and never answers | `TestStuckNode` |
| The client never runs more than `MaxLoads` load functions | all nodes are gone | `TestLoadsAreLimited` |
| A client with an old list learns the new one with its next request to a node that has it | list changed during traffic | `TestOldClientIsCorrected` |
| A node never answers with a value from an earlier time in which it owned the key | a node joins, keys are deleted, the node leaves again | `TestForgetsLostKeys` (Module 10) |

**No guarantee:** that both copies are equal. That a deletion reaches a node which cannot be reached at the time. That a value which you have stored can be found. Put these three sentences into the documentation of the package.

## Design

**The ring.** For each node, hash `name#0` to `name#199` and sort the points. A key belongs to the next points clockwise, until `Copies` *different* nodes are found. Choose a hash function whose result is defined and does not change with the process (not `maphash`), or two processes will disagree about every key.

**Two copies.** `PUT` and `DELETE` go to all nodes of the key at the same time. `GET` asks the first and, if this one does not answer, the second.

**A lease from each copy.** A token is only known to the node that issued it, so one token cannot protect two nodes. `LEASE` therefore goes to all nodes of the key, *before* the database is read, and each `PUT` carries the token of the node that it goes to. The first node that can be reached decides who loads. If another one gives no token, because someone else is loading, this client does not write to it.

**A deletion that arrives only once.** Consider: a `DELETE` reaches node A but not node B. For how long can someone read the old value from B, and under which conditions? Write the answer into `DESIGN.md`. The TTL is part of it.

**A node fails.** After a few timeouts in a row, the client leaves this node out for some seconds, then lets one single request through as a test ([circuit breaker](../06-go-production/10-client-resilience.md)). In the meantime, the second node answers. Do *not* remove the node from the ring: that would move its keys, and when it comes back, it would have old values. A node that was away for longer than a moment must come back **empty**.

**Protection of the database.** If the group cannot be reached, everything becomes a load. `MaxLoads` is the limit from [Chapter 7](./07-load-bearing-caches.md). Without it, your cache client is a machine for overloading databases.

**The local tier.** It uses P1.6 with a TTL of at most one second, and only takes keys that this client asks for often. For example, count in a small sketch. `Delete` clears the local tier of *this* process only. The others may show the old value for up to a second, and that belongs in the documentation.

### After Module 10: changing the group

When a node is added, about 1/*n* of the keys belong to an empty node. That can be too much at once for the database. Build it in this order:

1. **Ask the previous owner.** For a limited time, a miss at the new node leads to a question to the node that owned the key before. If it has the value, store it in the new one, with the *remaining* TTL. A deletion must go to both during this time. Why?
2. **In steps.** Give the new node its 200 points in equal parts, for example 40 at a time. Between the steps, wait until the hit ratio has recovered. (Why not 20, 50, 100, 200? [Chapter 6 of Module 10](../10-scalability/06-consistent-hashing.md) measures it.)
3. **Forget.** When a node accepts a new list, it deletes the keys that it no longer owns, or at the latest when the time for questions to the previous owner is over. Otherwise it still has the old values when a later list makes it responsible again.
4. **Removing a node** is the same in reverse.

## Build guide

**With Module 09:**

1. **The ring** as a pure function, without a network. All ring tests.
2. **Protocol and server** for `GET`, `PUT` and `DELETE`, with one node. Fuzz the parser.
3. **The client with several nodes**, one copy. Then `GetMany`: one request per node, all at the same time.
4. **Leases.** First on the server, with simulated time. Then `Load` in the client.
5. **Two copies, timeouts and the break after errors.** Now `TestStuckNode`.
6. **Local tier** and `MaxLoads`.
7. **The chaos test** and the first part of the report.

**With Module 10** ([Chapter 6](../10-scalability/06-consistent-hashing.md)):

8. **Versions of the list** and `NEWER`.
9. **Adding and removing nodes in steps**, with the question to the previous owner, and forgetting.
10. **The second part of the report.**

## Testing

- **Ring:** property tests with random names and numbers of nodes.
- **Protocol:** fuzzing with broken lengths, unknown operations and half frames. A bad request ends one connection and never the server.
- **A faulty network:** a small proxy between client and node that delays, stops, or cuts the connection in the middle of an answer. Cut it *after* a `DELETE` was executed and before the confirmation arrives.
- **The history test.** Clients write increasing versions to a simulated database, delete the key, and read. Record everything. Afterwards, check that no read returned a version older than one whose deletion was confirmed by **all** nodes more than `LocalTTL` *plus the longest load* earlier. `LocalTTL` alone is not enough: an old value may still be on its way to a client when the deletion is confirmed, and its second in the local tier begins only when it arrives. When you kill nodes, this test will find mistakes that you did not expect.
- **The chaos test:** 5 nodes, 2,000 requests per second with Zipf keys, a database with a limited capacity as in `coldlab`. After 20 seconds, kill one node with `SIGKILL`. After 40 seconds, start it again, empty.

## Measurement

1. **Balance:** the share of the fullest node with 1, 10, 50, 200 and 1,000 points per node. Compare it with `shardlab`.
2. **Latency:** p50 and p99 for `Get`, and for `GetMany` with 100 keys on 1, 3 and 10 nodes. Add a delay of 20 ms for 1% of the answers from one node, and measure again.
3. **Chaos test:** hit ratio, loads per second and p99 for each second. Do it with `Copies` 1 and 2. What does the second copy cost in memory, and what does it save?
4. **Hot key:** a key with 20% of all requests, with and without the local tier. Load on the busiest node.
5. **After Module 10:** add a sixth node to five, all at once, then in steps, then with the question to the previous owner. Loads per second in all cases, compared with the capacity of the database and with `joinlab`.

## Definition of done

- [ ] All guarantees are verified by the named tests, and `go test -race ./...` passes
- [ ] The parser has been fuzzed for ten minutes without a finding
- [ ] In the chaos test with two copies, the loads per second stay below the capacity of the database
- [ ] The history test passes with a killed node and with the faulty network, for at least 50 different seeds
- [ ] `DESIGN.md` answers: what can be read after a deletion that failed at one node, and for how long? Why does a returning node have to be empty? What happens with two different lists of the same version?
- [ ] `REPORT.md` with measurements 1 to 4 and predictions
- [ ] After Module 10: a node is added under load, and the hit ratio never falls by more than ten points
- [ ] After Module 10: a node joins and leaves again under writes, and no read returns a value that is older than the history test allows

## Extensions

- **Fixed slots** instead of a ring, as in Redis Cluster. Compare the code, the balance and the effort for moving data.
- **Bounded loads:** a node that has more than 1.25 times the average load passes requests on to the next.
- **A Gutter pool** as in [Chapter 7](./07-load-bearing-caches.md) instead of the second copy. Which one protects better, for the same memory?

## Interview perspective

"Design a distributed cache" is a classic. Most answers end with consistent hashing. You can continue from there: what the deviation is with 200 points, why a failed node should not leave the ring, how an old client learns about the new list, and how the database survives the change. Say that you do *not* guarantee consistency between the copies, and what the TTL has to do with it. When 200 teams share such a cache, the question becomes *whose memory it is*: [the case study in Module 20](../20-system-design/09-distributed-cache.md) continues there.

## Further reading

- [Scaling Memcache at Facebook](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala) — Nishtala et al., NSDI 2013 (type: paper). With this project in mind, read it again completely.
- [Dynamo: Amazon's Highly Available Key-value Store](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) — DeCandia et al., SOSP 2007 (type: paper). Section 6.2 on dividing the ring, and why fixed partitions won.
- [Redis cluster specification](https://redis.io/docs/latest/operate/oss_and_stack/reference/cluster-spec/) — Redis (type: specification). `MOVED`, `ASK` and configuration epochs, which are versions of the list.
