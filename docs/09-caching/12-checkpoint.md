---
title: "Checkpoint: the deployment and the banner"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 09: a release that empties the cache and takes down the database, a hot key that overloads one shard, and shorter problems on invalidation, sizing, HTTP caching and sessions."
---

# Checkpoint: the deployment and the banner

Set aside 120 minutes. Parts A and B are incidents, and Parts C to F are shorter. Work in writing. For each part, commit to an answer before you open the solution.

:::warning[Attempt first]
Both incidents look obvious once you know the cause. During the incident, the team believed the opposite for half an hour. Write down what *you* believe before you read on, including the numbers.
:::

The incidents are constructed. Their mechanisms are the ones that you have measured in this module's lab.

## Part A: the deployment (40 minutes)

A catalog service answers 8,000 product requests per second with 40 instances. It uses cache-aside with Redis. The TTL is 15 minutes. The product query takes 25 ms, and the database can complete about 1,200 of them per second. 60,000 products make up 90% of the requests.

**Timeline**

| Time | Event |
|---|---|
| 10:00 | Release 412 starts, 10 instances per minute. The changelog says: "Products now have an energy label. Changed the key prefix from `v7:` to `v8:`, so that old entries are not decoded" |
| 10:03 | Alert: database CPU 100% |
| 10:05 | The database team finds no slow query and no lock. "It is simply too much traffic" |
| 10:11 | The timeout of the service is raised from 800 ms to 900 ms, "to give the queries more time". No effect |
| 10:20 | Rollback to release 411 is complete. **The service does not recover** |
| 10:31 | The load balancer lets only 10% of the traffic through |
| 10:44 | The traffic is back at 100%. Everything is normal |

**Evidence 1.** Per minute:

```text
time    hit ratio   misses/s   queries completed/s   queries running   errors
09:59      98.5%        120                   120                 3     0.0%
10:01      84.0%      1,280                 1,130               410     1.9%
10:02      55.0%      3,600                   240             1,200      42%
10:03      28.0%      5,760                    15             1,200      72%
10:04       6.0%      7,520                     2             1,200      94%
10:15       5.0%      7,600                     1             1,200      95%
10:21       4.0%      7,680                     1             1,200      96%
```

**Evidence 2.** From the service. Each instance has a connection pool with 30 connections:

```go
func (s *Service) Product(ctx context.Context, id int64) (Product, error) {
    if p, ok := s.cache.Get(ctx, "v8:product:"+strconv.FormatInt(id, 10)); ok {
        return p, nil
    }
    ctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
    defer cancel()
    p, err := s.db.Product(ctx, id) // the query is cancelled when ctx ends
    if err != nil {
        return Product{}, err
    }
    s.cache.Set(ctx, "v8:product:"+strconv.FormatInt(id, 10), p, 15*time.Minute)
    return p, nil
}
```

**Questions**

1. At 10:04, the CPU of the database is at 100%, and it completes 2 queries per second instead of 1,200. Where does the work go? Show it with a calculation.
2. Why did the rollback at 10:20 not help? Before the release, version 411 had run for weeks with a hit ratio of 98.5%.
3. Explain why limiting the traffic helped, and estimate how long the recovery takes at least.
4. You are on call at 10:03 with this knowledge. What are your first three actions, and what do you *not* do?
5. Which single number would have shown the danger months before? Calculate it.
6. Change the design. Name at least four measures, ordered by effect for the effort.

<details>
<summary>Solution to Part A</summary>

**1. Where the work goes.** 40 instances with 30 connections each run 1,200 queries at the same time. The database completes 1,200 queries per second if it is left to work, so with 1,200 at once, each needs about 1 second. The time limit is 0.8 seconds. So nearly *every* query is cancelled shortly before it is done. The database works at full speed on queries whose results are thrown away. Since nothing is completed, nothing is stored, and the next request misses again. This is a [metastable failure](./07-load-bearing-caches.md).

Raising the limit to 900 ms could not help, because the queries need a second or more. Raising it to 5 seconds might have started the recovery, because the pools limit the number of running queries to 1,200 here. But thousands of requests would have waited for a connection, and the callers have limits too. The pool is the real mistake. By [Little's law](../01-engineering-foundations/04-littles-law-and-queues.md), 1,200 queries per second at 25 ms need only 1,200 × 0.025 = **30** connections in total. There were forty times as many.

**2. Why the rollback failed.** Version 411 reads `v7:` keys. The last of them were stored by the last old instances, at about 10:04, with a TTL of 15 minutes. By 10:20, they had all expired. The rollback did not return to the old state. It switched from one cold cache to another, and it threw away the few `v8:` entries that existed. At 10:06, most of them were still there, and it would probably have worked. **A rollback has a time window, and here nobody knew it.**

**3. Why less traffic helped.** 10% of 8,000 is 800 requests per second. Even if every one of them misses, that is below 1,200. So all queries are completed, and each fills an entry. The popular products come first. To load the 60,000 products that make up 90% of the traffic, the database needs at least 60,000 ÷ 1,200 = 50 seconds, and more at a rate of 800. In reality it was 13 minutes, because the traffic was raised carefully by hand. That was the right choice.

**4. The first actions.**

- Compare misses per second with the capacity of the database: 5,760 against 1,200. That shows that it is a cold cache and not a slow query. Look at what changed: a release at 10:00.
- Stop the release. At 10:03, a quarter of the instances still run the old version, and the `v7:` entries are still there. An immediate rollback works *now*.
- If that is no longer possible, reduce the traffic to below 1,200 requests per second, and then raise it step by step while the hit ratio grows.

What not to do: restart instances (this empties local caches and pools), add instances (30 more connections each), raise timeouts, or empty Redis "to be safe".

**5. The number.** Requests per second ÷ capacity of the database without a cache: 8,000 ÷ 1,200 = **6.7**. Everything above 1 means that the cache is load-bearing. The hit ratio of 98.5% looked good on every dashboard and said nothing about it.

**6. The design.**

1. **Limit simultaneous queries**, to about 40 to 80 in total. That is 1 or 2 per instance, and everything beyond that gets an error at once. This is the smallest change with the largest effect.
2. **Let started queries finish** and store their result (`context.WithoutCancel` with a limit of its own), with single-flight per product.
3. **Do not empty the cache with a release.** Read `v8:` first and on a miss `v7:`, and delete both after every write. Or better, make the format tolerant. A new optional field needs no new prefix.
4. **Serve old values** when the database refuses. Keep entries for hours and treat them as fresh for 15 minutes.
5. **A switch for the share of traffic**, prepared and tested.
6. **Test it:** switch off the cache for a few percent of the traffic each month.

**What a weak answer misses.** "The database was overloaded" describes the state and does not explain why it *stayed* that way without a cause. "We need a bigger database" would need more than six times the capacity, for a situation of a few minutes. And many answers praise the rollback without asking whether the old state still existed.

**Follow-ups.** What if the 40 instances were replaced within 5 seconds instead of 4 minutes? (The same collapse, only faster. A rollback within the next minutes would still find most of the `v7:` entries, if someone recognizes the cause in time.) Would single-flight alone have been enough? (No. 60,000 *different* keys are missing.)

</details>

## Part B: the banner (20 minutes)

One week later, a Redis Cluster with 8 primaries. The marketing team starts a campaign.

```text
primary   commands/s   CPU of the main thread   p99
   1         23,000                      24%   0.9 ms
   2         22,000                      23%   0.8 ms
   ...       (3, 4, 6, 7, 8 are similar)
   5        118,000                     100%    94 ms
```

The team doubles the number of primaries to 16. It takes two hours. Afterwards, the busiest one has 106,000 commands per second and a p99 of 71 ms. All others are at about 12,000.

`HOTKEYS` names the key `config:banner`, and the metrics of the cache client show 95,000 `GET`s per second for it. The value has 2 kB. It is read four times per page view, in 40 instances. Marketing changes it twice a day.

**Questions**

1. Why did doubling the cluster hardly help? Check the 106,000 with a calculation.
2. Users complain about slow product pages, although products are not related to the banner. Explain it.
3. Give the best solution, and calculate how many requests per second for this key remain.
4. Marketing asks: "When we change the banner, when does everyone see it?" Answer in one sentence. What could a user notice when reloading?
5. Which metric would have warned you before the campaign?

<details>
<summary>Solution to Part B</summary>

**1.** A key belongs to one slot, and a slot to one primary. Of the 118,000 commands, 95,000 are for one key and 23,000 for all others. Doubling the cluster halves only the others: 95,000 + 11,500 ≈ **106,000**. That matches. Sixteen or a hundred primaries make no difference.

**2.** Redis executes commands [in one thread](./08-redis-and-memcached.md). Primary 5 is at its limit, so all commands wait in a queue, including those for one eighth of all products. A page that needs 30 products from 8 primaries almost certainly needs one from number 5: 1 − (7/8)³⁰ = 98%.

**3.** A local cache in each instance with a TTL of 1 second. Then each instance asks at most once per second, with single-flight: **40 requests per second** instead of 95,000. Reading the banner once per page instead of four times is also right, and only reduces the load to a quarter. Splitting the key into copies works too, but costs a network call each time and makes every change more complicated.

**4.** "Within one second everywhere, and during this second, a reload can show the old banner again, because instances switch at different times." With a TTL in Redis on top, the sum counts, unless the change deletes or replaces the key.

**5.** The *busiest* primary compared with the average, for commands and CPU. Here it was 118,000 to about 34,900, so 3.4 times. The average over the cluster, 34,900, looks harmless. A list of the most popular keys in your own cache client would have named the culprit.

**What a weak answer misses.** Read replicas for primary 5 are often proposed. They help, but copy an entire shard for the sake of 2 kB. And a list of "known hot keys" that is maintained by hand fails with the next campaign: the client should recognize popular keys itself.

</details>

## Part C: the review (15 minutes)

A colleague asks you to review this code. Prices must not be wrong for more than one minute.

```go
// FLAWED: do not copy
func (s *Service) ChangePrice(ctx context.Context, id, price int64) error {
    tx, err := s.primary.Begin(ctx)
    if err != nil {
        return err
    }
    defer tx.Rollback(ctx)
    _, err = tx.Exec(ctx, `UPDATE products SET price = $2 WHERE id = $1`, id, price)
    if err != nil {
        return err
    }
    s.redis.Del(ctx, key(id))
    return tx.Commit(ctx)
}

func (s *Service) Price(ctx context.Context, id int64) (int64, error) {
    if v, err := s.redis.Get(ctx, key(id)).Int64(); err == nil {
        return v, nil
    }
    var price int64
    err := s.replica.QueryRow(ctx,
        `SELECT price FROM products WHERE id = $1`, id).Scan(&price)
    if err != nil {
        price = 0
    }
    s.redis.Set(ctx, key(id), price, 0)
    return price, nil
}
```

Find at least five mistakes. For each, describe the order of events that leads to a wrong price, and how long it stays wrong. Then name the *smallest* change that guarantees the minute.

<details>
<summary>Solution to Part C</summary>

1. **Deletion before the commit.** A reader misses between `Del` and `Commit`, loads the old price and stores it. Then the commit follows. Wrong until the next change of this price.
2. **No TTL** (`0` means forever). This turns every other mistake into a permanent one.
3. **An error becomes a price of 0**, and is stored. If the replica is unavailable for a second, products are free *forever*. This is the worst mistake of all. An error must be returned and never stored.
4. **Reading from a replica.** Even with the right order, a reader can load the old row from a replica that is behind, after the deletion.
5. **The race between a slow reader and a writer** ([Chapter 4](./04-invalidation.md)) remains, even with the primary and the right order.
6. **The error of `Del` is ignored.** If Redis cannot be reached for a moment, the old price stays.

**The smallest change** is a TTL of clearly less than one minute, for example 45 seconds, together with not storing errors. It limits 1, 2, 4, 5 and 6 at once. The replica counts too: its delay is added to the TTL. So load from the primary, or make sure that you stop using a replica that is more than 10 seconds behind.

After that, delete after the commit, so that the usual case is correct within milliseconds. Leases or versions close the race. If the price is used to *calculate an invoice*, read it from the primary in the same transaction, without any cache.

**What a weak answer misses.** Many find 1 and 5, because they are interesting, and overlook 3, which costs the most money.

</details>

## Part D: is it worth it? (15 minutes)

A page with an account overview gets 3,000 requests per second, spread evenly over 500,000 customers. The query takes 8 ms. The product owner accepts data that is one minute old. The proposal: Redis with 64 GB and a TTL of 60 seconds. A lookup takes 0.5 ms. Someone else proposes a cache in each of the 24 instances, "because it is faster".

1. Calculate the expected hit ratio for both proposals.
2. Calculate the mean latency and the queries per second with Redis. Is it above the break-even point?
3. Does it help to order 128 GB?
4. What do you recommend?

<details>
<summary>Solution to Part D</summary>

**1.** Each customer has 3,000 ÷ 500,000 = 0.006 requests per second. With a TTL of 60 seconds, *r* × TTL = 0.36, so the hit ratio is 0.36 ÷ 1.36 = **26%**. In each of 24 instances, a customer appears 24 times less often: 0.015 ÷ 1.015 = **1.5%**. This cache is useless.

**2.** The break-even is 0.5 ÷ 8 = 6%, so Redis is above it. Mean: 0.5 + 0.735 × 8 = **6.4 ms** instead of 8. Queries: 3,000 × 0.735 = **2,200 per second** instead of 3,000. That is positive, and it is little for a new system with invalidation, failures and personal data in it.

**3.** No. There are never more than 180,000 entries alive (3,000 × 60, at most). They fit into a few hundred megabytes. The TTL is the limit and not the memory.

**4.** Look at the query first: 8 ms for data of *one* customer suggests a missing index or an aggregation that could be stored in a summary table. If that brings it to 1 ms, you have reduced the load by a factor of eight, without a cache. If the load remains the problem, talk about the TTL: with ten minutes, the hit ratio is 3.6 ÷ 4.6 = 78%. That needs reliable deletion after changes, so that "ten minutes old" does not happen in practice.

**What a weak answer misses.** Judging the hit ratio by feeling ("a minute is a long time"). The formula takes twenty seconds.

</details>

## Part E: the basket (15 minutes)

A customer reports that the shop showed a stranger's basket. The response of `/api/basket`:

```text
HTTP/1.1 200 OK
Cache-Control: public, max-age=300
Set-Cookie: session=9f3c...; HttpOnly; Secure
Content-Type: application/json
```

1. What happened? Which part of the HTTP standard, if any, was violated by the CDN?
2. The basket is not the worst thing in this response. What is?
3. Give the correct headers, and a measure that protects all future routes as well.
4. A product page has `max-age=60, s-maxage=600`. The service behind it has a local cache with 5 seconds and Redis with 900 seconds. How old can a price on this page be?

<details>
<summary>Solution to Part E</summary>

**1.** The response is marked as `public`, so the CDN may store it and give it to everyone, for five minutes. The standard was **not violated**. The protection for requests with an `Authorization` header does not apply, because the session is in a cookie. `Set-Cookie` does not prevent storing either ([RFC 9111, Section 7.3](https://www.rfc-editor.org/rfc/rfc9111#section-7.3)).

**2.** The CDN also hands out the `Set-Cookie` header. Other customers receive *the session* of the first one, and are then logged in as this person. They can order in that name. So all sessions that were given out in this period must be ended, and it must be reported as a data breach. Emptying the CDN is not enough.

**3.** `Cache-Control: private, no-store`. For all routes: middleware that sets this value by default, and routes that opt in to public caching. A test calls every route with a session and checks that nothing is `public`. At the CDN: do not store responses with `Set-Cookie`.

**4.** Redis 900 + local 5 + CDN 600 = **1,505 seconds**, about 25 minutes. The browser adds nothing if the CDN sends the `Age` header. For a price, that is probably too long, so somebody must have decided it.

**What a weak answer misses.** The session cookie. Most answers stop at the basket.

</details>

## Part F: logged out (15 minutes)

A single Redis has 8 GB and the policy `allkeys-lru`. It contains the cache for products, all login sessions (TTL 30 days) and the queue for e-mails. On the day of a sale, customers are logged out again and again, and some order confirmations are never sent. `evicted_keys` rises by 4,000 per second. Someone changes the policy to `noeviction`. Two minutes later, all logins fail.

1. Explain both effects.
2. For each of the three kinds of data: is it a cache? What may be lost?
3. Design the target state, with policy, persistence and replicas for each.
4. A primary fails, and its replica takes over. Which customers notice it?

<details>
<summary>Solution to Part F</summary>

**1.** The sale brings many new product entries, and Redis evicts what has not been used for the longest time, *of any kind*. These are the sessions of people who are reading a page, and e-mails that are waiting in the queue. With `noeviction`, nothing is evicted any more. The memory is full, so every write fails, and a login writes a session.

**2.** Only the products are a cache, since they exist in the database as well. The sessions exist only here. Losing them is unpleasant and perhaps acceptable, but it needs a decision. The queue exists only here too, and losing it is not acceptable, because an order confirmation was promised.

**3.** Three systems, since they need opposite settings:

| Data | Where | Settings |
|---|---|---|
| Products | Redis as a cache | `allkeys-lru` or `allkeys-lfu`, no persistence, TTL with jitter |
| Sessions | A Redis of its own, or PostgreSQL with a cache in front | `noeviction`, alert at 70% memory, `everysec`, a replica |
| E-mails | A table in PostgreSQL, written in the same transaction as the order | [Job queue with `SKIP LOCKED`](../08-databases/07-locking.md) |

**4.** Those whose session was created or changed in the last moments before the failure, because replication is [asynchronous](./08-redis-and-memcached.md). They have to log in again. During the failover itself, for several seconds, nobody can log in, and requests with sessions fail unless the service has an answer for that.

**What a weak answer misses.** Looking for a better eviction policy. `volatile-lru` would still evict the sessions, because they have a TTL.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | Finds the new key prefix and the empty cache | Calculates why no query is completed, explains the failed rollback with the TTL, limits queries before anything else, and gives the 6.7 |
| B | Names the hot key and the local cache | Confirms the 106,000 and explains why other keys are slow |
| C | Finds the order of deletion and commit, and the missing TTL | Finds the stored error and adds the delay of the replica to the minute |
| D | Calculates 26% | Sees that memory does not matter, and asks about the query |
| E | Recognizes the public response | Recognizes the stolen session, and says that the standard was respected |
| F | Separates the data | Decides for each kind what may be lost, and rejects `volatile-lru` with a reason |

**Ready to go on:** solid in all parts and strong in A plus two others. If Part A was hard, run `coldlab` again with other limits and timeouts, and predict each result first.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then build [P1.6](./10-project-in-memory-cache.md), and [P2.5](./11-project-distributed-cache.md) up to milestone 7. [Module 10](../10-scalability/index.md) takes up the calculations of Part A: queues, capacity, and systems that do not recover by themselves.
