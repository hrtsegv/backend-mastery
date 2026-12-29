---
title: "Delete the key after the write, and it can still be wrong for an hour"
sidebar_label: Invalidation
description: "The race between a slow reader and a writer, measured for six protocols: set or delete, before or after, delayed double deletes, leases and versions. Also failed deletions, lagging replicas and derived keys."
---

# Delete the key after the write, and it can still be wrong for an hour

A customer changes the delivery address. The code does what every guide recommends: it writes to the database, then deletes the key from the cache. The parcel goes to the old address. In the cache, the old address is still there, with 40 minutes left to live. The logs show that the deletion succeeded.

There was no failure. Every step worked, in an unlucky order.

:::tip[Predict first]
A key has just expired. Within 2 ms, two writers change the row and four readers ask for it. This is repeated 20,000 times. How often does the cache still contain a wrong value when everyone has finished, if writers (a) set the new value after the write, (b) delete the key before the write, (c) delete it after the write?
:::

## The race

```mermaid
sequenceDiagram
    participant R as Reader
    participant C as Cache
    participant D as Database
    participant W as Writer
    R->>C: GET address
    C-->>R: nothing
    R->>D: SELECT
    D-->>R: old address
    Note over R: delayed: scheduler, GC, network
    W->>D: UPDATE to new address, commit
    W->>C: DELETE address (nothing there)
    R->>C: SET address = old, TTL 1 hour
    Note over C: wrong for one hour
```

The reader carries an old value in its hands. While it is on the way, the writer deletes a key that does not exist yet. Then the old value arrives, and nobody will delete it again. The lab shows this order step by step:

```text
reader: cache miss, reads version 100 from the database
writer: changes the row to version 101, deletes the key
reader: stores version 100 in the cache
afterwards: database 101, cache 100, for the next hour
```

It is the same [check-then-act problem](../05-go-concurrency/08-racy-patterns.md) as in a Go program, but across two systems, so no mutex can help.

How likely is it? It needs a miss and a write at the same moment. For most keys this is very rare. But popular keys are read constantly, so *every* deletion of a popular key is followed at once by a miss. The race happens where it hurts the most.

## Six protocols, measured

The lab creates the unlucky situation on purpose. Each step can be delayed: one in 50 takes 5 ms longer.

| Writers | Readers | Wrong afterwards |
|---|---|---:|
| Delete the key, then write to the database | Set after a miss | **74.6%** |
| Write to the database, then delete the key | Set after a miss | 10.6% |
| Write to the database, then set the new value | Set after a miss | 8.5%, or **29%** |
| Write, delete, and delete again 50 ms later | Set after a miss | 0 of 20,000 |
| Write, then delete | Set only with a **lease** | 0 of 20,000 |
| Set only if the **version** is newer | Set only if the version is newer | 0 of 20,000 |

The percentages belong to this artificial situation. In your system they are much smaller, and for popular keys not zero. Remember three groups: deleting first is by far the worst, writing first leaves a gap, and the last three left none here.

Why does the third line have two numbers? It depends on how fast Redis answers. When the writer's `SET` took about 0.4 ms, 8 to 13% were wrong. In phases in which it took 2 ms, it was 28 to 30%. Deleting the key stayed between 7 and 14% in both.

### Deleting first is the worst choice

After the deletion, the next reader misses and loads the *old* row, because the write has not happened yet. Under load, this is not an unlucky case but the normal one.

### Setting the new value has a second race

Besides the slow reader, two writers can overtake each other. The database orders their writes: 101, then 102. The cache may receive them as 102, then 101. And the slower the cache is, the more often something overtakes something else. **[Common practice]** This is why deletion is the default: two deletions have the same result in any order.

### Deleting twice is a guess about time

The second deletion removes what a slow reader stored in between. It works if every reader is done within 50 ms. A process that pauses for 100 ms breaks it. This is an acceptable improvement if you cannot change the read path, but it is not a guarantee. And if the process dies during the 50 ms, the second deletion never happens.

### A lease lets the cache refuse an old value

The idea comes from Facebook's [memcache paper](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala). After a miss, the cache gives the reader a **token**. The reader may store a value only with this token, and a deletion makes the token invalid. A reader that was overtaken by a write comes back with an invalid token, and its value is refused.

Redis has no leases, but since version 8.4 it has a conditional `SET`, which is enough to build them:

```text
after a miss, put a token there, if there is nothing:
    SET address:7 lease:81f3 NX GET EX 2
... read from the database ...
store the value only if the token is still there:
    SET address:7 "<value>" IFEQ lease:81f3 EX 3600
```

The writer deletes the key as before, and with it the token. If the reader dies, the token expires after two seconds. If the token is evicted, the value is not stored. **In every doubtful case nothing is stored**, and that is what makes it safe. A second advantage: other readers see the token and know that somebody is already loading the value ([Chapter 6](./06-stampedes-and-hot-keys.md)).

### Versions let the cache compare

If each row has a version that grows with every write, a small script can refuse older values:

```lua
local old = redis.call('GET', KEYS[1])
if old and tonumber(old) >= tonumber(ARGV[1]) then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'EX', 3600)
return 1
```

(In the lab, the value is its own version. A real entry stores both.) With this, a writer can store new values directly, and their order does not matter. But there is a gap. If the newer entry was *evicted* before the slow reader arrives, there is nothing to compare with, and the old value is stored. So this protocol still needs a TTL.

A version must come from the database, as a column that is increased in the same `UPDATE`. A timestamp from the application server is [not a version](../08-databases/14-nosql-access-patterns.md), because clocks differ.

## The deletion that never arrives

The race is the interesting problem. This one is more common: the write is committed, and then the process crashes, the network fails, or Redis does not answer. The key stays.

| Approach | What it does | What remains |
|---|---|---|
| TTL | The error ends by itself | Wrong for up to one TTL |
| Retry in the process | Helps with short failures | Lost if the process dies |
| Outbox: record "delete key X" in the same transaction, and a worker carries it out | A committed write always leads to a deletion | A delay, usually short |
| Read the changes from the database's log ([logical replication](../08-databases/09-replication-and-failover.md)) | Also catches writes that did not go through your code | A delay, and one more system to operate |

**[Common practice]** Use a TTL for everything, always. It is the only mechanism that also repairs the errors that you have not thought of. Then choose its length by asking: "If the invalidation fails, how long may this be wrong?"

## A replica can bring the old value back

Suppose reads go to a [replica](../08-databases/09-replication-and-failover.md) that is 200 ms behind. The writer commits on the primary and deletes the key. The next reader misses, asks the replica, gets the old row and stores it. No protocol above notices, because the lease is valid: it was issued *after* the deletion. Only versions help here, if the writer leaves the new version in the cache.

Other solutions: load values for the cache from the primary, or delay the deletion until the replica has applied the write. If you use logical replication as the source of the deletions, take it from the same replica that the readers use.

## What has to be deleted?

A product changes. Which keys contain it? `product:7`, certainly. Also the category page, the search results, the start page, and the basket of 3,000 customers.

- **Cache the parts, not the page.** Store lists as lists of IDs and the objects separately. A change of a product then touches one key.
- **Version the namespace.** Keep a counter per category, and put it into the key: `category:12:v57:page:3`. To invalidate all pages, increase the counter. The old entries are never read again and disappear by eviction. The price is one more lookup for each read.
- **Never change a value under the same key.** Give each version its own key, such as `logo.3f9a2c.png`. It can be cached forever, everywhere, because it never becomes wrong. Only the reference to it changes. This is the best solution where it is possible.
- **Accept the age.** For search results, a TTL of 60 seconds may be a better answer than any list of dependencies.

## Why it is hard

A cache is a [replica](../08-databases/09-replication-and-failover.md) that nobody told how to follow the original. The database does not know that a copy exists, and the cache does not know when the original changes. To be always correct, a write would have to wait until all copies are gone or updated, and it would have to stop if one of them cannot be reached. Then you would have given up the independence and speed for which you built the cache. Everything in this chapter is a compromise in between: **not "correct", but "wrong rarely, briefly, and for a known maximum time".**

## What breaks this design?

- **A second code path writes without deleting.** Collect all writes to a table in one place, or use the log of the database.
- **The deletion runs before the commit.** Then you have the first line of the table: 75%.
- **A TTL that "cannot be wrong for long" is 24 hours**, because someone raised it to improve the hit ratio.
- **A local cache in each instance.** A deletion in Redis does not reach the copies in 50 processes ([Chapter 2](./02-cache-placement.md)).

## Experiment

```bash
cd projects/labs/09-caching && docker compose up -d --wait && eval "$(./addr.sh)"
cd .. && go run ./09-caching/racelab      # about a minute
```

Go 1.26.6, Redis 8.12.2, PostgreSQL 18.7, Ryzen 7 5800U. The percentages change slightly from run to run, because the order of the steps is random. Only "set the new value" changes a lot, so the lab prints how long the last step took.

## Exercises

1. **Prediction.** What happens to the line "delete again 50 ms later" if one in 50 steps takes 60 ms instead of 5? Change `pause` and check.
2. **Implementation.** Close the gap in the version protocol: after a write, leave a small entry with only the version, which lives longer than the slowest possible reader. What must readers do when they find it?
3. **Debugging.** Users report that a changed profile picture "jumps back" to the old one and stays there for ten minutes. Reads go to a replica. List three possible causes, and for each the log line or metric that would prove it.
4. **Design.** An online shop has prices that change four times a day and must never be shown wrong for more than 30 seconds. There are 200 instances. Which protocol, which TTL, and how do you *measure* that you keep the promise?

## Common misconceptions

- **"Delete after the write is safe."** It is the best of the simple orders, and it has a race.
- **"The race is so rare that we can ignore it."** It is most likely for the keys that are read the most.
- **"A transaction in Redis solves this."** `MULTI` makes several *Redis* commands atomic. The read from PostgreSQL is not part of it.
- **"A short TTL solves it."** It limits the duration. It does not reduce how often it happens, and it costs hit ratio.

## Interview perspective

"How do you keep the cache consistent with the database?" The expected first answer is "delete after the write, plus a TTL". Then draw the race without being asked, and offer leases or versions. Say what remains: failed deletions and lagging replicas. The strongest sentence is a number: "It can be wrong for at most 60 seconds, and we measure how often it is."

## Solution to the prediction

**(a)** 8.5% when Redis is fast and 29% when it's slow, **(b)** 74.6%, **(c)** 10.6% of the 20,000 cases ended with a wrong value in the cache. With leases, versions or a second deletion, none did.

## Summary

A slow reader can store an old value after the writer has deleted the key. Deleting before the write makes this the normal case. Leases and versions prevent it, because the cache itself can then refuse an old value. A second deletion only makes it rarer. Deletions can also fail, so every key needs a TTL, and its length is the answer to the question of how long an error may last. Where you can, use keys whose content never changes.

## Further reading

- [Scaling Memcache at Facebook](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala) — Nishtala et al., NSDI 2013 (type: paper). Section 3.2.1 on leases is one page long. Section 5 shows what changes with several regions and replicas.
- [SET](https://redis.io/docs/latest/commands/set/) — Redis (type: documentation). The options `IFEQ` and `IFNE`, and the version that introduced them.
- [RFC 9111, HTTP Caching](https://www.rfc-editor.org/rfc/rfc9111) (type: specification). Section 4.4 on invalidation shows how little HTTP promises here.
