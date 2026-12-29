---
title: "A caching strategy is a promise about writes"
sidebar_label: Caching strategies
description: "Cache-aside, read-through, write-through, write-around and write-back compared with a real Redis and PostgreSQL: database load, latency, outdated answers, and what is lost when the cache dies."
---

# A caching strategy is a promise about writes

A game stores player scores in Redis and copies them to the database every few seconds. This makes writes very fast, and the database hardly notices the load. One evening, the Redis server runs out of memory and is restarted. Every score from the last few seconds is gone. The players had seen "saved" on the screen.

The team says that Redis lost the data. That is true, but the decision was made earlier, when they chose *where a write is considered finished*. Reads are similar in all strategies. The write path is where they differ.

:::tip[Predict first]
16 clients work on 2,000 rows. 90% of the operations are reads. A lookup in this PostgreSQL takes 0.09 ms. Which strategy sends the fewest statements to the database: deleting the key after a write, or writing the new value to the cache? By which factor does write-back reduce the number of write statements? And will reads through Redis be faster than without a cache?
:::

## The read path: cache-aside

The application asks the cache first. After a miss, it asks the database and stores the answer.

```go
func (s *Store) Product(ctx context.Context, id int64) (Product, error) {
    if p, ok := s.cache.Get(ctx, key(id)); ok {
        return p, nil
    }
    p, err := s.db.Product(ctx, id)
    if err != nil {
        return Product{}, err
    }
    s.cache.Set(ctx, key(id), p, 10*time.Minute)
    return p, nil
}
```

This is called **cache-aside** or *look-aside*, because the cache stands beside the database and does not know it. Two details in this code matter:

- **An error of the cache is treated as a miss.** The service keeps working if Redis is down, *if* the database can carry the load ([Chapter 7](./07-load-bearing-caches.md)).
- **There is always a TTL** (time to live). It limits how long a mistake can last.

With **read-through**, the cache itself loads missing values, through a function that you give it. The steps are the same, but they are in one place. That place can also make sure that a missing key is loaded only once ([Chapter 6](./06-stampedes-and-hot-keys.md)). Libraries like [otter](https://github.com/maypok86/otter) work like this. In a larger code base, prefer it to cache-aside code that is repeated in forty functions with small differences.

## The write path: four choices

```mermaid
flowchart LR
    subgraph around["write-around"]
        A1[write] --> D1[(database)]
    end
    subgraph aside["cache-aside: invalidate"]
        A2[write] --> D2[(database)] --> C2[delete key]
    end
    subgraph through["write-through"]
        A3[write] --> D3[(database)] --> C3[set new value]
    end
    subgraph back["write-back"]
        A4[write] --> C4[set in cache] -. later .-> D4[(database)]
    end
```

| Strategy | A write is finished when | The next read |
|---|---|---|
| **Write-around** | the database has it | may get the old value until the TTL ends |
| **Invalidate** | the database has it and the key is deleted | misses, and loads the new value |
| **Write-through** | the database and the cache have it | is a hit with the new value |
| **Write-back** (write-behind) | the **cache** has it | is a hit with the new value |

## Measured

The lab runs 48,000 operations by 16 clients on 2,000 rows, 10% of them writes, against a real Redis 8.12.2 and PostgreSQL 18.7. An answer counts as *outdated* if a newer value had been confirmed before the read began. At the end, 500 more writes are confirmed, and then Redis loses all its data. The table shows the average of three rounds.

| | DB reads | DB write statements | Read p50 | Write p50 | Outdated answers | Rows with lost writes |
|---|---:|---:|---:|---:|---:|---:|
| No cache | 43,138 | 4,862 | **0.09 ms** | 0.62 ms | 0% | 0 |
| Cache-aside, delete the key | 6,803 | 4,862 | 0.14 ms | 0.69 ms | 0.26% | 0 |
| Write-through | **1,817** | 4,862 | 0.13 ms | 0.68 ms | 0.01% | 0 |
| Write-around, TTL 1 s | 2,008 | 4,862 | 0.13 ms | 0.57 ms | **72.6%** | 0 |
| Write-back, every 200 ms | 1,809 | **2** | 0.18 ms | **0.15 ms** | 0% | **810** |

### The cache made reads slower

This is the most useful line of the experiment. A read took 0.09 ms without a cache and 0.13 to 0.18 ms with one. The row is found by its primary key, it is in the memory of PostgreSQL, and both servers are equally far away. Redis has nothing to offer here: its single thread serves 16 clients in turn, while PostgreSQL uses all cores.

What the cache did reduce is the **number** of queries, by a factor of 6 to 24. That is worth a lot if the database is at its limit, and nothing if it is idle. If you want lower latency, cache something that is *expensive to compute* ([Chapter 9](./09-when-not-to-cache.md)).

### Deleting costs an extra read, updating costs an extra write

After a deletion, the next read is a miss. So cache-aside had 6,803 database reads, and write-through only 1,817, which is about one for each row that was ever read. In return, write-through puts values into the cache that perhaps nobody will read. If most of what you write is rarely read, that fills the memory with useless entries.

**[Common practice]** Delete by default. Deleting twice does no harm, and the order of two deletions does not matter. Two updates can arrive in the wrong order and leave the older value in the cache ([Chapter 4](./04-invalidation.md)). The cached value is also often not the row that you wrote, but something built from several rows, and then the writer does not have the new value at all.

Write-through also has a few outdated answers: about ten in 130,000 reads. The lab lets only one writer at a time change a row, so the cause is a slow *reader*. It missed, loaded the old row, and stored it over the new value. With several writers for the same row, a second race is added. [Chapter 4](./04-invalidation.md) measures both.

### Write-around is a decision about age

Nearly three quarters of the answers were outdated, because popular rows here are written all the time and a cached copy lives for one second. That sounds terrible. For a view counter, it is perfectly fine: nobody notices that the number is one second old. It is also by far the simplest strategy, since the write path does not know about the cache. **If the business accepts a maximum age, use only a TTL, and write the accepted age next to it.**

### Write-back turns 4,862 writes into 2

Write-back collects changes. If a row is changed 50 times in 200 ms, the database sees one change, and all the changed rows travel in one statement with one commit. The number of statements no longer depends on the number of writes, but only on the time: one every 200 ms, and a round took about half a second. For counters, positions and "last seen" times, this can save a database.

The price is in the last column. 810 rows lost a write that had been confirmed: the last 500, and about 300 from the final moments of the run. On battery, at about half the speed, there were 609. The faster the writes come in, the more of them are waiting when the cache dies. More precisely, the promise of the write changed from "is on the disk of the database" to "is in the memory of the cache". Everything that you know about [durability](../08-databases/08-wal-and-recovery.md) now has to be asked of Redis: is persistence on, how much does it lose, what happens in a failover ([Chapter 8](./08-redis-and-memcached.md))?

And there are more consequences:

- **Readers can destroy a write.** After a miss, a slow reader has an old value from the database. Meanwhile, a writer puts a newer one into the cache. If the reader then uses a plain `SET`, it replaces *the only copy* of the new value. The first version of this lab had that mistake, and it showed up as 0.1% outdated answers. A reader must use `SET ... NX`, which stores only if there is nothing.
- The changed keys must not be evicted before they are written. So they cannot live in a cache with an ordinary eviction policy.
- Other programs that read the database see old data.
- Constraints of the database are checked too late. What do you do with a value that was confirmed to the user, and is now rejected?

Use write-back only for data that you can afford to lose or can compute again.

## Which one?

| Situation | Strategy |
|---|---|
| Read often, written rarely, must be fresh soon after a write | Cache-aside with deletion, plus a TTL |
| Known maximum age is acceptable | Only a TTL |
| Each value is read right after it is written | Write-through, with [versions](./04-invalidation.md) |
| Many writes to few keys, and a small loss is acceptable | Write-back |
| Many writes, few reads | No cache |

The last row is not rare. At Twitter, [more than 35% of 153 cache clusters](https://www.usenix.org/conference/osdi20/presentation/yang) had over 30% writes. But they were often used for other purposes, for example for rate limiters or as storage for temporary results.

## What breaks this design?

- **The process dies between the two writes.** The database has the new value, and the key was never deleted. No strategy here can prevent that, because two systems do not share a transaction. The TTL repairs it, later.
- **The cache is slow, not down.** Every request waits for the timeout and then asks the database. Set a short timeout for cache calls, a few times the normal p99, and stop asking for a while after repeated failures.
- **The invalidation runs inside the transaction.** The key is deleted before the commit, a reader loads the *old* row again, and then the commit happens. Delete after the commit.
- **Someone changes the database directly.** A migration, an administrator, another service. The cache does not notice.

## Experiment

```bash
cd projects/labs/09-caching && docker compose up -d --wait && eval "$(./addr.sh)"
cd .. && go run ./09-caching/strategylab      # 15 to 30 seconds
```

Go 1.26.6, Ryzen 7 5800U, Ubuntu 24.04. Redis, PostgreSQL and the clients shared one machine, which hides most of the network. `addr.sh` lets the program connect to the containers directly, without Docker's proxy. The laptop ran on mains power. On battery, the times were about twice as long, and all conclusions were the same. The strategies take turns, so that a change of the clock speed affects all of them. Compare the lines of one run, not the absolute times.

## Exercises

1. **Prediction.** Raise the share of writes from 10% to 50%. Which column changes the most for cache-aside, and which for write-through? Run it.
2. **Implementation.** Change `readAside` so that it treats an error of Redis as a miss, with a timeout of 5 ms. Pause the container (`docker compose pause redis`) during a run. What happens to the p99, and how would a circuit breaker change it?
3. **Design.** A page shows "1,204 people viewed this". There are 8,000 views per second. Design the write path, say how much can be lost in a crash, and how you would explain that to the product manager.
4. **Production.** After a crash of Redis, a write-back system comes back. Which questions do you have to answer before you let traffic in?

## Common misconceptions

- **"Write-through means that cache and database are always equal."** The two writes happen one after the other, and either can fail. It only makes the difference shorter.
- **"Redis is in memory, so it is faster than the database."** The database also has the row in memory. For a simple lookup, both are mostly a round trip.
- **"The strategy is a detail of the implementation."** It decides which writes can be lost and how old an answer may be. The product owner has to know both.

## Interview perspective

When asked for caching strategies, do not list four names. Say for each one *when a write is finished* and *what the next reader sees*. Then name what is lost in a crash between the two steps. If you recommend write-back, say aloud that you accept losing confirmed writes, and give the amount.

## Solution to the prediction

**Writing the new value** sends the fewest reads: 1,817, compared with 6,803 for deleting. **Write-back** reduces 4,862 write statements to 2, by a factor of more than 2,000. With more writes in the same time, the factor would be even larger. And **no**: a read through Redis took 0.13 to 0.18 ms, one and a half to two times as long as the 0.09 ms without a cache.

## Summary

Read paths look alike. The strategies differ in the moment at which a write counts as finished, and that decides what can be lost and how old an answer can be. Cache-aside with deletion and a TTL is a good default. Write-around with a TTL is the simplest one, if a certain age is acceptable. Write-back saves the most work and can lose confirmed writes. And a cache in front of a cheap lookup reduces load, not latency.

## Further reading

- [Scaling Memcache at Facebook](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala) — Nishtala et al., NSDI 2013 (type: paper). Section 2 explains why they chose to delete and not to update.
- [Caching Best Practices](https://aws.amazon.com/caching/best-practices/) — AWS (type: article). A short comparison of lazy caching and write-through from the view of an operator.
- [Client-side caching reference](https://redis.io/docs/latest/develop/reference/client-side-caching/) — Redis (type: documentation). What the server can do to help with invalidation.
