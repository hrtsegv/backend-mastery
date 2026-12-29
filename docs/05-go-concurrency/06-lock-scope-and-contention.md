---
title: "Never hold a lock across a wait"
description: Why lock scope, not lock choice, causes most contention in real services; what a lock held across I/O costs (15× throughput, measured); the thundering herd the obvious fix creates and how singleflight removes it; sharding a lock; and how each problem looks in the mutex and block profiles.
---

# Never hold a lock across a wait

A read-through cache in front of a user service. Hits are served from a map; on a miss the cache calls the user service, stores the result, and returns it. The map is guarded by a `sync.Mutex`, and `Get` holds it for the whole method, which is the simplest correct thing to write. It works well for a year. Then the user service has a bad afternoon — p50 goes from 3 ms to 300 ms — and the cache's hit latency, which should not depend on the user service at all, goes from microseconds to hundreds of milliseconds. Every page that reads a cached user is now slow. The mutex profile shows one line.

The fix everyone reaches for first — release the lock during the fetch — makes the next incident worse: when a popular key expires, a thousand concurrent requests all miss, all fetch, and the user service, already struggling, receives a thousand identical requests.

Module 04, Chapter 7 measured contention between goroutines that all *wanted* the lock for nanoseconds. This chapter is about the more common problem in services: a lock held for **milliseconds**, because something slow happens inside it. It measures what that costs, fixes it, measures the stampede the fix creates, fixes that, and shows how each problem looks in the profiles.

:::tip[Predict first]
A cache of 10,000 warm keys, 16 goroutines reading for one second, 1% of reads for keys never seen before; a miss costs a 5 ms backend fetch. Three designs: (A) the mutex is held across the fetch; (B) the mutex is released during the fetch and retaken to store the result; (C) as B, plus `singleflight` to deduplicate concurrent fetches of the same key.

(1) Throughput of A versus B? (2) p99 latency of *hits* — requests that never needed the backend — in A versus B? (3) Now 1,000 goroutines request the same missing hot key at once: how many backend fetches does each design make?
:::

## What holding a lock across a fetch costs

`projects/labs/05-go-concurrency/scopelab`, lab container:

```
== steady: 16 goroutines, 1 s, 1% misses, fetch 5ms ==

design                             gets/s      hit p50      hit p99    fetches
A: lock held across fetch           16908        800ns      11.98ms        170
B: lock released for fetch         264420        600ns         93µs       2652
C: released + singleflight         264820        600ns         88µs       2656
```

**Design A serves 15.6× fewer requests**, and its *hits* have a p99 of **12 ms** — for data already in memory. Nothing about the map or the mutex is slow; the mutex is held for 5 ms at a time, and every goroutine that wants it, hit or miss, queues behind the fetch. Throughput collapses to roughly the rate at which misses can be served one at a time: 170 fetches × 5 ms ≈ 0.85 s of the one second was spent with the lock held for I/O.

The shape generalizes into one rule, the most valuable in this chapter: **the cost of a critical section is the longest thing that can happen inside it, multiplied by everyone who wants the lock.** A map operation is 20 ns. A map operation plus a network call is the network call's p99, and on the day the network is slow, it is the network's worst case — imposed on every caller of every method that takes the lock. That is how a slow dependency becomes a slow *everything*: the opening story's hit latency followed the user service's latency exactly, because the lock coupled them.

What counts as "a wait" for this rule:

- **Network and disk I/O**, including logging to a synchronous sink.
- **Channel operations** that can block — a send to a full channel while holding a lock is also Chapter 7's classic deadlock shape.
- **Callbacks and interface methods** you do not control. You cannot know what a caller-supplied function does, so it cannot be called under your lock.
- **Acquiring another lock.** Sometimes necessary; always a lock-ordering obligation (Chapter 7).
- **Anything that allocates heavily** under contention, since allocation can trigger GC assist (Module 04, Chapter 4). Minor, but real in hot paths.

## Shrinking the critical section

Design B is the standard shape: take the lock only for the map operations, never for the fetch.

```go
func (c *Cache) Get(k string) string {
    c.mu.Lock()
    v, ok := c.m[k]
    c.mu.Unlock()
    if ok {
        return v
    }
    v = c.backend.Fetch(k)     // no lock held: hits proceed concurrently
    c.mu.Lock()
    c.m[k] = v
    c.mu.Unlock()
    return v
}
```

Hit p99 drops from 12 ms to 93 µs; throughput rises 15.6×. The cost is a change in semantics that must be deliberate: between the two critical sections, the world can change. Another goroutine can store `k` first (harmless here — the last writer wins with the same value); the value can be invalidated while the fetch is in flight and then overwritten by a stale fetch (not harmless — a version check or a generation counter in the second critical section is the fix). **Splitting a critical section turns one atomic step into two, and everything that was true between them must be re-checked.**

And the new problem appears in the second workload.

## The thundering herd, and singleflight

```
== herd: 1,000 concurrent Gets for one missing hot key ==

design                            fetches  all served in
A: lock held across fetch               1            6ms
B: lock released for fetch           1000            7ms
C: released + singleflight              1            7ms
```

When a popular key expires, every request for it misses at the same time. Design B lets all of them fetch: **1,000 identical backend calls** in the same few milliseconds — a thundering herd, also called a cache stampede. At the moment a hot key expires the backend receives the full request rate for that key, which is exactly the load the cache exists to prevent. If the backend was slow already, that is how a cache turns a degradation into an outage.

Design A, perversely, has no herd — 1 fetch — because it serializes everything: the first goroutine fetches while holding the lock and the other 999 find the key present when they finally get in. That accidental property is why "hold the lock across the fetch" sometimes survives code review as a deliberate choice. It prevents the stampede by blocking all hits, which is too high a price.

**`singleflight`** (`golang.org/x/sync/singleflight`) gives both properties: at most one fetch in flight per key, and no lock held while it happens. Its documented contract (**[Guaranteed]**): `Do` makes "sure that only one execution is in-flight for a given key at a time. If a duplicate comes in, the duplicate caller waits for the original to complete and receives the same results."

```go
v, err, shared := c.flight.Do(k, func() (any, error) {
    return c.backend.Fetch(k)
})
```

One fetch for 1,000 callers, same 7 ms. And in the steady workload C behaves exactly like B (2,656 fetches against 2,652), because those misses were all for distinct keys — singleflight only deduplicates concurrent requests for the *same* key, and costs nothing otherwise.

Three details about `singleflight` that matter in production:

- **The error is shared too.** If the one fetch fails, all 1,000 callers get the same error. Usually correct; occasionally it means one transient failure becomes 1,000 failed requests, which is an argument for a short retry *inside* the function.
- **Cancellation is shared, which is a trap.** If the function uses the *first caller's* context and that caller gives up, the fetch is cancelled for all 1,000 callers. Run the shared work under a context that no single caller owns — `context.WithoutCancel(ctx)` plus its own timeout (Chapter 2) — and let each caller wait with `DoChan` in a `select` on its *own* context:

  ```go
  ch := c.flight.DoChan(k, func() (any, error) {
      fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
      defer cancel()
      return c.backend.Fetch(fctx, k)
  })
  select {
  case r := <-ch:
      return r.Val.(string), r.Err
  case <-ctx.Done():
      return "", ctx.Err()      // this caller stops waiting; the fetch continues for the others
  }
  ```

  This is Chapter 2's "stop waiting, not the work", used on purpose.
- **Panics are never swallowed, and with `DoChan` they are fatal.** **[Implementation detail]** of v0.25.0: the implementation recovers a panic in the function; with `Do`, it re-panics in every waiting caller. With `DoChan` waiters, which cannot receive a panic through a channel, it re-panics in a *new goroutine* so that it cannot be recovered and crashes the process — deliberately, rather than leaving the channel waiters hanging forever. Keep the shared function panic-free.

Two related techniques complete the picture, and Module 09 develops both: **early refresh** (refresh a hot key shortly *before* it expires, so it never misses) and **stale-while-revalidate** (serve the expired value while one background fetch replaces it). Both remove the herd without anyone waiting at all.

## Sharding the lock

With I/O out of the critical section, what remains is ordinary contention on a lock held for nanoseconds — Module 04, Chapter 7's territory, where the answer was to stop sharing: a sharded counter beat a contended mutex by 175×. For a map, the same idea is *N* independent monitors, each guarding the keys that hash to it:

```go
type Sharded struct {
    shards [64]struct {
        mu sync.Mutex
        m  map[string]string
        _  [48]byte          // 8 + 8 + 48 = 64: one cache line per shard (Module 04, Chapter 2)
    }
}

func (s *Sharded) shard(k string) *struct{ mu sync.Mutex; m map[string]string; _ [48]byte } {
    return &s.shards[maphash.String(seed, k)%uint64(len(s.shards))]
}
```

(In real code, name the shard type.) Contention per lock falls by roughly the shard count, as long as keys spread evenly. Three rules:

- **Shard count ≥ the number of cores that contend**, and a power of two or at least not tiny. 16–64 is typical **[Common practice]**; beyond a few hundred the memory and iteration cost stop being worth it.
- **Hash with `hash/maphash`** and a seed from `maphash.MakeSeed()`, which is random (**[Guaranteed]** by its documentation), rather than with a hash an attacker can predict; a predictable hash lets one client put every key in one shard.
- **Operations across shards lose atomicity.** `Len`, iteration, "move from key A to key B" now take several locks or see an inconsistent view. Take shard locks in index order if you must hold several (Chapter 7), or accept approximate answers for `Len`.

Sharding does not help a **hot key**: if 30% of traffic is for one key, one shard gets 30% of traffic and its lock is as contended as before. The answers there are copy-on-write for that key (Chapter 5), or replicating the hot value per P or per core.

## Reading the profiles

The two problems in this chapter look different in the profiles, and knowing the signatures saves an afternoon. Enable both profiles on an internal port with sampling (Module 04, Chapter 11): `runtime.SetMutexProfileFraction(100)` and `runtime.SetBlockProfileRate(1_000_000)`.

**A lock held across I/O** shows up in the **mutex profile** as contention delay attributed to the `Unlock` at the end of the method doing the I/O — `(*Cache).Get` in this lab, with most of the delay on the deferred `Unlock` that runs after the fetch. Remember from Module 04 that mutex delay is recorded at `Unlock`, and that it is summed across waiters, so it can exceed wall time. The **block profile** shows the other side: many goroutines blocked in `sync.(*Mutex).Lock` called from `Get`. The **CPU profile shows almost nothing** — waiting consumes no CPU — which is why this problem survives in services that only look at CPU profiles.

**Plain contention on a short critical section** shows the reverse: significant CPU in `runtime.procyieldAsm` (spinning) and `lockSlow` (Module 04, Chapter 11's annotated profile), with modest mutex delay per operation spread across many call sites.

**A thundering herd** is not visible in your process's profiles at all; it is visible in the *backend's* request rate — a spike of identical requests at the moment a key expires. A per-key fetch counter (or a log line on each miss, sampled) makes it visible from your side.

## What breaks this design

- **Splitting a critical section changes semantics.** Stale writes after invalidation, double inserts, lost updates — each needs an explicit check in the second critical section, usually a version or generation number.
- **`singleflight` couples callers' fates.** One error or one cancellation reaches everyone waiting on that key; the detached-context pattern above is necessary, not optional.
- **`singleflight` holds results only while in flight.** It is deduplication, not caching; the moment the fetch completes, the next caller starts a new one. Pair it with the cache, as here.
- **Sharding loses cross-key atomicity** and does nothing for hot keys.
- **Removing the lock from the fetch path moves the pressure to the backend.** A fetch path with no lock and no bound can now send as many concurrent fetches as there are distinct missing keys — bound it (Chapter 3), because the lock was, accidentally, doing that.

## Experiment

The claims under test: *a lock held across I/O couples every caller to the I/O's latency; releasing it creates a stampede on hot keys; singleflight removes the stampede without reintroducing the coupling.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go run ./05-go-concurrency/scopelab
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go run ./05-go-concurrency/scopelab -fetch 50ms
```

Predict, then measure:

1. Run with `-fetch 50ms` (the opening story's slow afternoon). Predict design A's throughput and hit p99 first. Which design's *hit* latency is unchanged, and why?
2. Add `runtime.SetMutexProfileFraction(1)` and write the mutex profile after the steady run for design A. Find the line that carries the delay, and confirm it is the `Unlock` after the fetch.
3. In the herd test, give design C a fetch that fails the first time. How many callers see the error? Add one retry inside the singleflight function and re-run.
4. Implement the stale-value bug: invalidate `k` while its fetch is in flight in design B, and show that the stale value overwrites the invalidation. Fix it with a generation counter.
5. Build the sharded version of design B with 64 shards and add a 50/50 read/write mix without misses. Compare its throughput with design B's, and explain the result in terms of Module 04's sharding measurement.

## Exercises

1. **Diagnose.** The opening story: hit latency tracks the user service's latency. Name the mechanism, the profile that shows it, and the exact line it points at. Then give the fix and the *new* failure mode the fix introduces.
2. **Review.** What is wrong, and how bad does it get under load?

   ```go
   func (r *Registry) Update(name string, fn func(*Entry)) {
       r.mu.Lock()
       defer r.mu.Unlock()
       fn(r.entries[name])
   }
   ```

3. **Design.** A session store is read on every request (80,000/s), written on login (50/s), and a session's data is fetched from a database (8 ms) on a miss. 2% of traffic goes to a handful of very active accounts. Design the locking, the miss path, and the hot-key handling, and say which profile you would check first after deploying it.
4. **Estimation.** A cache holds its lock across a fetch with p50 5 ms and p99 120 ms; misses are 0.5% of 20,000 requests per second. Estimate the fraction of time the lock is held and the hit latency a typical request sees. At what miss rate does the lock become saturated, and what happens after that?
5. **Reasoning.** Explain why `singleflight` with the first caller's context turns one caller's timeout into an error for every concurrent caller of that key, and why `DoChan` plus a detached context fixes it.

## Common misconceptions

- **"This mutex is slow."** The mutex costs ~20 ns (Module 04). What is slow is what happens while it is held. Measured: 15.6× throughput and 12 ms hit p99 from a 5 ms fetch inside the lock.
- **"The CPU profile will show lock problems."** Waiting uses no CPU. The mutex and block profiles show it; the CPU profile shows nothing.
- **"Releasing the lock during the fetch fixes it."** It fixes the coupling and creates a stampede: 1,000 backend calls for one expired key, measured.
- **"`singleflight` is a cache."** It deduplicates requests while one is in flight, and holds nothing afterwards.
- **"Sharding fixes contention."** Uniform contention, yes. A hot key lands in one shard and is as contended as before.
- **"Shorter critical sections are always safe."** Splitting one critical section into two means the state between them can change; every assumption must be re-checked in the second.

## Interview perspective

"Design a cache" and "this service gets slow when its dependency is slow — why?" both lead here. Strong answers say, unprompted, that the lock must not be held across the backend call; that releasing it creates a thundering herd on hot keys; that `singleflight` (or request coalescing, by any name) removes it; and that the shared work must run on a context no single caller owns. The profile-reading part — "waiting doesn't show in a CPU profile; the mutex profile attributes it to `Unlock`" — is the kind of operational detail that distinguishes someone who has debugged this from someone who has read about it.

## Solution to the prediction

(1) Design A serves **16,908 requests per second against 264,420 for design B — 15.6× fewer** — because the lock is held for the full 5 ms of every fetch and everyone queues behind it. (2) Hit p99 is **12 ms in A** and **93 µs in B**: in A, hits wait behind fetches for data they never needed. p50 is similar (~0.6–0.8 µs) because most hits happen not to collide with a fetch; the tail is where lock scope shows. (3) For 1,000 concurrent requests on one missing hot key: **A makes 1 fetch** (by serializing everything), **B makes 1,000** (a thundering herd), **C makes 1** (singleflight) — and C keeps B's hit latency and throughput in the steady workload.

## Summary

- The cost of a critical section is the longest thing that can happen inside it times everyone waiting. A lock held across a 5 ms fetch cut throughput 15.6× and raised hit p99 from ~90 µs to 12 ms (measured), coupling every caller to the dependency's latency.
- Never hold a lock across I/O, a blocking channel operation, a callback, or another lock you have not ordered. Split the critical section — and re-check in the second half what may have changed.
- Releasing the lock creates a thundering herd on hot keys: 1,000 backend fetches for one expired key, measured. `singleflight` reduces it to one with no lock held; run the shared work on a detached context with its own timeout and let each caller wait with `DoChan`.
- Shard a lock to divide uniform contention; hash with `maphash`; accept the loss of cross-shard atomicity; handle hot keys separately.
- Lock-across-I/O shows in the mutex profile (at `Unlock`) and block profile, not the CPU profile; plain contention shows as spinning CPU; a herd shows only at the backend.

## Further reading

- [`golang.org/x/sync/singleflight`](https://pkg.go.dev/golang.org/x/sync/singleflight) — source (source). Around 200 lines, including the panic and `Goexit` handling this chapter mentions.
- [Optimal Probabilistic Cache Stampede Prevention](https://www.vldb.org/pvldb/vol8/p886-vattani.pdf) — Vattani, Chierichetti, Lowenstein (paper, VLDB 2015). Early probabilistic refresh as a principled alternative to locking or coalescing; Module 09 uses it.
- [Scaling Memcache at Facebook](https://www.usenix.org/conference/nsdi13/technical-sessions/presentation/nishtala) — Nishtala et al. (paper, NSDI 2013). Leases as the production answer to both stale sets and thundering herds, at very large scale.
