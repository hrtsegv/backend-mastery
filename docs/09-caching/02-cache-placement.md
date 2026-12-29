---
title: "Every cache tier is one more place where the old value lives"
sidebar_label: Cache placement
description: "Browser, CDN, process, Redis and the database's own memory: measured latency, what decoding and batching cost, private data in shared caches, copies that disagree between instances, and invalidation messages."
---

# Every cache tier is one more place where the old value lives

To take load off the origin, a team lets the CDN cache everything under `/api/`. The next morning, a customer opens the account page and sees somebody else's name and address. The CDN did what it was told. The first user to request `/api/account` after the change filled the cache, and everybody else got that copy.

A cache is not only "faster" or "slower". Its place decides **who shares it**, **what it saves**, and **who can still correct it**.

:::tip[Predict first]
Order these by time, and guess the factor between neighbours: reading a value from a Go map, decoding 2 kB of JSON, a `GET` from Redis, a lookup by primary key in PostgreSQL. Then: 50 instances each keep a value in their own memory for 60 seconds. A user changes the value and reloads the page five times. What does the user see?
:::

## The tiers

```mermaid
flowchart LR
    B[Browser] --> C[CDN] --> P["Service instance<br/>(in-process cache)"] --> R["Redis or<br/>Memcached"] --> D["Database<br/>(own memory)"]
```

| Tier | Shared by | A hit saves | Who can delete it |
|---|---|---|---|
| Browser | one user | everything, even the network | nobody, until it expires |
| CDN | all users of a region | the way to your data centre, and your servers | you, through an API, with a delay |
| In the process | one instance | all calls over the network | only this process |
| Redis, Memcached | all instances | the database | everyone, at once |
| Memory of the database | all clients | a disk access | the database itself, and it is **always correct** |

The last line is easily forgotten. PostgreSQL already keeps hot pages in memory. A "slow database" with a hit ratio of 99.9% in its own buffers is not slow because of the disk, and a cache for rows in front of it saves little ([Chapter 9](./09-when-not-to-cache.md)).

## What each tier costs, measured

The same product, 1.9 kB of JSON, one request at a time:

| | Median |
|---|---:|
| In the process, as a Go value | **3 ns** |
| In the process, as JSON that is decoded each time | 13 µs |
| Memcached, `get` | 25 µs |
| Redis, `PING`: only the round trip | 29 µs |
| Redis, `GET` | 32 µs |
| PostgreSQL, lookup by primary key | 44 µs |
| PostgreSQL, sum over 1,000 rows | 440 µs |

**The round trip is nearly everything.** Of the 32 µs for a `GET`, 29 are also needed for a `PING`. So it hardly matters how fast the cache server is internally. All servers were on the same machine here. Add your network: about 0.5 ms between availability zones changes the first two lines not at all, and makes the next four nearly equal.

**In the process is a different league, if you keep a finished value.** A pointer to a Go struct costs 3 ns. The same data as JSON costs 13 µs, about 4,000 times more. This has a price: all goroutines share the struct, so nobody may change it. Return a copy, or make it impossible to modify.

**PostgreSQL is only a third slower than Redis** for a simple lookup. Redis wins clearly where the database has to *calculate*, as in the last line.

### Ask for many values at once

| 100 small values from Redis | Median |
|---|---:|
| 100 × `GET`, one after another | 3.0 ms |
| 1 × `MGET` | **0.06 ms** |

This is the [N+1 problem](../08-databases/01-executing-a-query.md) again, with a different server. A page that asks the cache 100 times has a slow cache, at any hit ratio.

### Large values are slow

A value of 1 MB takes 0.3 to 0.6 ms, ten to twenty times as long as one of 100 bytes, and that is without a real network. With 1 Gbit/s, the transfer alone takes 8 ms. Redis is also [busy for everyone](./08-redis-and-memcached.md) while it sends. Do not store the list of all products under one key if each page needs ten of them.

### A warning about such measurements

The same program on the same laptop, with and without the power cable:

| | On mains power | On battery |
|---|---:|---:|
| Redis `GET`, in a tight loop | 32 µs | 72 µs |
| Redis `GET`, after a pause of 0.1 ms | 76 µs | 228 µs |
| Redis `GET`, after a pause of 5 ms | 130 to 210 µs | about 430 µs |
| PostgreSQL, lookup by primary key | 44 µs | about 200 µs |

**A benchmark in a tight loop shows a system that is always awake.** During a pause, the processor cores of the client and of the server go to sleep, and they need time to wake up. Linux reports 350 µs for the deepest sleep state of this processor. So a quiet production service can have a *higher* latency than a busy one. That is a property of the machine, not of Redis.

**Even a ratio belongs to a machine.** On battery, PostgreSQL seemed to be three times slower than Redis. With the cable, it is a third. The first draft of this chapter drew its conclusion from the battery. What stayed the same is the order of the lines and their magnitude. Before you use a factor from a benchmark, including this one, measure it where your service runs.

## Shared caches and private data

HTTP has rules for who may store an answer. The server sets them with `Cache-Control`:

| Directive | Meaning |
|---|---|
| `private` | Only the browser of this user may store it |
| `public, max-age=60` | Anyone may store it for 60 seconds |
| `s-maxage=300` | A different time for shared caches such as a CDN |
| `no-cache` | May be stored, but must be checked with the server before each use |
| `no-store` | Must not be stored at all |

**[Guaranteed]** By [RFC 9111](https://www.rfc-editor.org/rfc/rfc9111#section-3.5), a shared cache must not reuse an answer to a request with an `Authorization` header, unless the response explicitly allows it. That protects APIs with tokens. **It does not protect sessions in cookies.** The same document states that a `Set-Cookie` header [does not prevent caching](https://www.rfc-editor.org/rfc/rfc9111#section-7.3). And a CDN rule that says "cache everything" can override the headers in any case.

Two habits prevent the opening story:

- **Mark every personal response as `private` or `no-store`**, by default, in one central place. Then allow caching for individual routes, not the other way round.
- **Everything that changes the answer belongs in the key.** User, tenant, language, permission. In HTTP, `Vary` names the headers that matter. In Redis, *you* write the key. If the tenant is missing in it, the result is the same leak without any CDN.

## Ages add up

A price is cached in four places. How old can it be when the user sees it?

| Place | TTL |
|---|---:|
| Browser | 60 s |
| CDN | 300 s |
| Instance | 10 s |
| Redis | 600 s |

Redis can hand out a value that is 600 seconds old. The instance keeps it for another 10, so the server may send a 610-second-old value as a *fresh* answer. The CDN keeps that for up to 300 seconds. Worst case: **910 seconds**. The browser adds nothing if the CDN sends the `Age` header correctly, because its 60 seconds count from the origin. If the CDN removes it, it is 970.

Nobody chose fifteen minutes. Write the *total* age down, and check whether the business accepts it.

## Fifty copies that disagree

An in-process cache exists once per instance. After a change, each instance keeps its old copy until its own TTL ends. The load balancer sends each request to a different one, so a user who reloads sees **new, old, old, new, old**. This is worse than a value that is simply old, because time seems to run backwards.

There is a second effect. Each instance has to load each key by itself. With 100,000 keys, 1,000 requests per second and a TTL of 60 seconds:

| Instances | Hit ratio | Queries to the next tier |
|---:|---:|---:|
| 1 | 66.7% | 333/s |
| 10 | 43.0% | 570/s |
| 50 | 29.2% | 708/s |
| 200 | 19.1% | 809/s |

Every instance that you add for scaling makes the local caches worse. They are good for a *small* number of *very* popular keys, and there they are excellent ([Chapter 6](./06-stampedes-and-hot-keys.md)).

### Telling the copies

If a TTL is too slow, the instances need a message when a key changes. You can publish it yourself with Redis Pub/Sub, or let Redis do it. With **client-side caching**, Redis remembers which connection has read which key:

```text
CLIENT TRACKING ON
GET price          -> 10
                       ... another client executes SET price 12
                   -> invalidate: price
```

It is a good mechanism, and it has gaps that the [documentation](https://redis.io/docs/latest/develop/reference/client-side-caching/) names:

- **If the connection breaks, messages are lost.** The client must then empty its local cache.
- **A message can overtake a value.** If invalidations arrive on a second connection, the message may come before the answer to `GET`. That is the [race of Chapter 4](./04-invalidation.md) again.
- **[Implementation detail, Redis 8.12]** The server remembers at most a million keys by default, and after that sends invalidations for keys that have not changed.

So even with messages, local copies keep a short TTL.

## Choosing

- **Static files with a version in the name:** browser and CDN, for a year.
- **Pages that are the same for everyone:** CDN, even with a very short time. With `s-maxage=1`, a page with 5,000 requests per second produces about one request per second and CDN location, if the CDN combines simultaneous misses.
- **A few hundred keys that every request needs** (feature flags, exchange rates, tenants): in the process, with a TTL of seconds.
- **Many keys, many instances, expensive to compute:** Redis or Memcached.
- **Two tiers, in the process and Redis:** only if you have measured that one is not enough. You will then debug two caches.

## What breaks this design?

- **A deployment empties all in-process caches at once.** Redis survives it. Roll out slowly, or fill the cache before the instance takes traffic.
- **The in-process cache and the garbage collector.** A million entries cost [24 ms of work per collection](./05-eviction-and-admission.md).
- **Unknown caches.** An ORM, an HTTP client, a DNS resolver and a proxy may each have one. When a value is wrong, ask each tier in turn, from the inside out. That is only possible if you can bypass each one and if responses say where they come from.

## Experiment

```bash
cd projects/labs/09-caching && docker compose up -d --wait && eval "$(./addr.sh)"
cd .. && go run ./09-caching/tierlab       # 25 seconds
go run ./09-caching/worthlab               # the table with 1 to 200 instances, no server needed
./09-caching/redis.sh                      # part 3: Redis announces a changed key
```

Go 1.26.6, Redis 8.12.2, Memcached 1.6.47, PostgreSQL 18.7, Ryzen 7 5800U, Ubuntu 24.04. The first tables show the median of three runs on mains power. `tierlab` measures all rows in turns, so that a change of the clock speed affects all of them. Compare rows of one run only.

## Exercises

1. **Prediction.** Move Redis to another machine with a round trip of 0.5 ms. Which rows of the first table change, and by which factor? Does `MGET` become more or less important?
2. **Implementation.** Write a handler wrapper that sets `Cache-Control: private, no-store` on every response unless the route has explicitly chosen something else. Add a test that fails when a new route forgets it.
3. **Debugging.** A user reports an old profile name. You have a browser, a CDN, a local cache, Redis and a replica. Write the sequence of requests that finds the tier with the old value.
4. **Design.** A news page gets 40,000 requests per second. It contains the user's name at the top. How do you still serve nearly everything from the CDN?

## Common misconceptions

- **"Redis is fast because it is in memory."** What you wait for is the network. A value in your own process is about 10,000 times closer.
- **"More tiers, more speed."** The second tier only sees the misses of the first, which are the unpopular keys. Its hit ratio is lower than you expect.
- **"`no-cache` means do not cache."** It means "ask before use". `no-store` forbids storing.
- **"Cookies make a response private."** They do not. Only `Cache-Control` does.

## Interview perspective

When you draw a cache in a system design, say which tier and *who shares it*. Then give the maximum age, including all tiers above. If you propose a cache in the process, mention that instances disagree and how long. And if the data belongs to a user, say what is in the key.

## Solution to the prediction

Go map: **3 ns**. Decoding JSON: **13 µs**, about 4,000 times more. Redis `GET`: **32 µs**, two and a half times more. PostgreSQL: **44 µs**, only a third more.

The user sees **the new and the old value in a random order**, for up to 60 seconds, depending on which instance answers.

## Summary

The place of a cache decides who shares it, what a hit saves and who can correct it. Keeping finished values in the process is thousands of times faster than any network call, but each instance has its own copy, and they disagree. Redis and the database are both mostly a round trip, so fetch many values at once. Shared caches must never store personal answers, and cookies alone do not prevent that. The ages of all tiers add up. Write down the total.

## Further reading

- [RFC 9111, HTTP Caching](https://www.rfc-editor.org/rfc/rfc9111) (type: specification). Sections 3 and 4.2: what may be stored, and how age is calculated.
- [Client-side caching](https://redis.io/docs/latest/develop/reference/client-side-caching/) — Redis (type: documentation). The section on race conditions is worth reading even if you use something else.
- [HTTP caching](https://developer.mozilla.org/en-US/docs/Web/HTTP/Guides/Caching) — MDN (type: documentation). The best overview of the directives, with recommended patterns.
