---
title: "Choose the strategy before the primitive"
description: Confinement, immutability, ownership transfer, a monitor, an owner goroutine, copy-on-write — the order to consider them in, what each costs under read-heavy and write-heavy load (measured), and the decision procedure that picks one.
---

# Choose the strategy before the primitive

Two code reviews on the same team in the same week. In the first, a reviewer rejects a `sync.Mutex` around a map: "Don't communicate by sharing memory; share memory by communicating." The author rewrites it as a goroutine that owns the map and serves requests over a channel. The p99 of the endpoint that reads the map goes up by 500 ns per call, and there are forty calls per request. In the second review, someone replaces an `RWMutex`-guarded config with an `atomic.Pointer` snapshot, as Module 04 recommended — for a map that is written on every request. Throughput drops by 8×.

Both changes applied a correct idea in the wrong place. Module 04 gave you the costs of the primitives: a mutex, an atomic, a channel hand-off, an `atomic.Pointer` swap. This chapter is the step before that — **choosing a strategy for the shared state**, of which the primitive is only the implementation. It gives an order in which to consider the strategies, measures the four that matter under two workloads, and ends with a decision procedure you can apply in a review.

:::tip[Predict first]
The same small registry of 64 counters, with `Get` and `Add`, implemented four ways and hammered by 16 goroutines: (1) a **monitor** — a struct with a `sync.Mutex` taken by each method; (2) an **owner goroutine** that holds the map and serves `Get`/`Add` requests over a channel; (3) **copy-on-write** — readers load an `atomic.Pointer` to an immutable map, writers copy it, modify the copy, and swap; (4) **confinement** — each goroutine has its own map, merged at the end.

Rank them by cost per operation at 99% reads, and again at 50% reads. Which one changes rank?
:::

## The order to consider them in

There are more ways to make shared state safe than "lock or channel", and they are not equally good. Consider them in this order and stop at the first that fits — each step down costs more and constrains less:

1. **Confinement: do not share it.** State that only one goroutine touches needs no synchronization at all. Per-goroutine buffers, per-worker counters merged at the end, a request's own data passed down its call chain. This is the default for everything that is not *inherently* shared, and it is chosen far less often than it could be.
2. **Immutability: share it, but never change it.** A value that is fully built before it is published and never mutated afterwards can be read by any number of goroutines with no synchronization beyond the publication itself (Module 04, Chapter 8's happens-before: publish through a channel, a `sync.Once`, or an atomic). Parsed configuration, compiled templates, lookup tables built at startup.
3. **Ownership transfer: share it by handing it over.** A value sent on a channel belongs to the receiver; the sender must not touch it again. This is what "share memory by communicating" actually means — *transfer*, not *serve*. A pipeline stage (Chapter 4) receiving a batch owns that batch, mutates it freely, and passes it on.
4. **Synchronize access: share it and protect it.** Only now are you choosing between a monitor, an owner goroutine, copy-on-write, and atomics — the four measured below.

Most shared-state bugs, and most shared-state *performance* problems, come from starting at step 4 when step 1, 2, or 3 was available.

## The four ways to synchronize, measured

`projects/labs/05-go-concurrency/stratlab`: the registry from the prediction, `RunParallel` on 16 vCPUs in the lab container, `benchstat` over six runs. Aggregate time per operation (Module 04, Chapter 11: under `RunParallel`, perfect scaling shows as ~1/16 of single-core cost):

```
                   99% reads     50% reads
Monitor            88.44n        104.7n
Actor (owner)      626.0n        604.9n
Copy-on-write      30.61n        857.8n
Confined           1.606n        1.789n
```

**Copy-on-write changes rank** — from best shared option (2.9× better than the monitor) at 99% reads to worst (8.2× *worse* than the monitor) at 50%. Everything else keeps its place. Take the four in turn.

### The monitor: the default

A type that owns its state and its mutex together, with every method taking the lock:

```go
type Registry struct {
    mu sync.Mutex
    m  map[int]int64      // guarded by mu
}

func (r *Registry) Add(k int, d int64) {
    r.mu.Lock()
    defer r.mu.Unlock()
    r.m[k] += d
}
```

88–105 ns under 16-way contention, nearly insensitive to the read/write mix. The name comes from Hoare's monitors, and the value is structural: **the lock and the data it guards are in the same type, unexported, and the only way to reach the data is through a method that takes the lock.** A reviewer can verify it by reading one file. Put the `// guarded by mu` comment on every guarded field; it is the most useful comment in concurrent Go code.

This is the right default for mutable shared state **[Common practice]**. It is not the fastest option under every workload, but it is never badly wrong, and it is the easiest to reason about.

### The owner goroutine ("actor"): pay two hand-offs per call

One goroutine owns the map outright — it needs no lock, because nothing else touches it — and serves requests arriving on a channel, replying on a per-caller channel:

```go
for r := range reqs {        // the owner goroutine; m is confined to it
    if r.get {
        r.reply <- m[r.k]
    } else {
        m[r.k] += r.d
        r.reply <- 0
    }
}
```

~600–630 ns per operation, regardless of mix: **6–7× the monitor.** The cause is exactly Module 04's number — each call is two goroutine hand-offs (request in, reply out) at ~300 ns each, and the owner goroutine serializes everything through one P. That is also why the read/write mix doesn't matter: the owner does trivial work either way; the cost is all in the messaging.

So when is it right? When the owner's **work per request is large** compared to 600 ns, or when the ownership itself buys something a lock cannot:

- **The owner does I/O or blocking work** as part of the state transition — a connection manager, a writer that owns a file. A mutex held across I/O is Chapter 6's main problem; an owner goroutine that does the I/O while others merely enqueue is its solution.
- **The state machine is complex and its transitions must be serialized with timers and external events** — a Raft node ([Module 13](../13-consensus-and-coordination/13-project-raft.md)), a session manager with timeouts. A `select` loop over requests, timers, and shutdown is far clearer than the same logic spread across locked methods.
- **Callers should not wait**: fire-and-forget updates (no reply channel) turn the actor into a queue with a single consumer, which is Chapter 4's pipeline with one stage.

The opening story's first review got this backwards: it chose the actor for a map lookup, the one case where it is guaranteed to lose. "Share memory by communicating" is a Go proverb about *design* — it recommends ownership transfer (step 3) over locking. It does not say that serving shared state through a goroutine is faster than a mutex. It is not.

### Copy-on-write: reads are free, writes are not

Readers load a pointer to an immutable snapshot; a writer takes a writer-only mutex, copies the current snapshot, applies its change to the copy, and publishes it with `Store`:

```go
func (c *cow) Get(k int) int64 { return (*c.snap.Load())[k] }

func (c *cow) Add(k int, d int64) {
    c.wmu.Lock()
    defer c.wmu.Unlock()
    next := maps.Clone(*c.snap.Load())
    next[k] += d
    c.snap.Store(&next)
}
```

Module 04, Chapter 8 measured the read side: an `atomic.Pointer` load is indistinguishable from unshared data (2.29 ns). This chapter measures the write side, and it is the whole story. At 99% reads the registry costs **30.6 ns** per operation — not 2 ns, because 1% of operations clone a 64-entry map and publish it, invalidating the pointer's cache line on every core. At 50% reads it costs **857.8 ns**: half the operations now copy the whole map. Copy-on-write converts write cost from *O*(1) into *O*(size of the state).

So the break-even depends on the ratio *and* the size: **copy-on-write wins when writes are rare and the state is small enough to copy.** Configuration, routing tables, feature flags, a set of backends refreshed every few seconds — ideal. A counter map updated per request — the worst option available. The second review in the opening story picked the right pattern for the wrong workload.

### Confinement: two orders of magnitude

1.6–1.8 ns, with no sharing at all: each goroutine counts into its own map, and the maps are merged once at the end. At 99% reads that is **55× better than the monitor** and **390× better than the actor**, and it is the Chapter 7 lesson of Module 04 ("sharding beat a contended mutex by 175×") taken to its limit.

The catch is semantic, not technical: confinement only works when readers do not need other goroutines' writes until a merge point. Statistics, metrics, per-request accumulation, a map-reduce shape — yes. A cache whose readers must see each other's inserts — no; that is where sharding (splitting the state into *N* monitors) is the compromise, and Chapter 6 builds one.

## Atomics: for a single word, not for a design

The fifth option is lock-free code over `sync/atomic`: a counter as `atomic.Int64`, a flag as `atomic.Bool`, a CAS loop to update a small value. For **one independent word** this is right and Module 04 measured why. For anything that involves two related values, it is almost always wrong: two atomics are two independent observations (Module 04, Chapter 8), so an invariant spanning both — "`count` equals the number of items in `list`", "`min` ≤ `max`" — can be seen broken by a reader between the two updates. The moment an invariant spans more than one word, use a monitor or a copy-on-write snapshot of a struct that contains both.

## The decision procedure

```mermaid
flowchart TD
  A[Shared state] --> B{Does more than one<br/>goroutine need it<br/>at the same time?}
  B -- no --> C[Confine it.<br/>Merge at the end if needed.]
  B -- yes --> D{Can it be built once<br/>and never mutated?}
  D -- yes --> E[Immutable value,<br/>published once.]
  D -- no --> F{Is it handed from one<br/>goroutine to the next?}
  F -- yes --> G[Transfer ownership<br/>over a channel.]
  F -- no --> H{Is it one independent word?}
  H -- yes --> I[sync/atomic]
  H -- no --> J{Writes rare AND<br/>state small to copy?}
  J -- yes --> K[Copy-on-write snapshot<br/>behind atomic.Pointer]
  J -- no --> L{State transitions do I/O,<br/>or are driven by timers<br/>and external events?}
  L -- yes --> M[Owner goroutine]
  L -- no --> N[Monitor: mutex inside the type.<br/>Shard it if contention shows<br/>in the mutex profile.]
```

In a review, walk the question list top to bottom out loud. Most of the time you stop at the first or last box, and the discussion is over in a minute.

## What breaks each choice

- **Confinement** breaks when a requirement changes and readers suddenly need live cross-goroutine visibility — the merge point disappears and the design must change, not just the code.
- **Immutability** breaks the first time someone mutates a "read-only" value in place — a sorted copy that sorts the original, an `append` into a slice that has spare capacity and aliases the shared array (Module 04, Chapter 2). Go cannot enforce immutability; only conventions and review can. The race detector will catch it only if a test exercises it concurrently.
- **Ownership transfer** breaks when the sender keeps a reference and uses it after sending. That is a data race the detector finds, but only when both sides run concurrently in a test.
- **The monitor** breaks when a method calls out while holding the lock — to I/O, to a callback, to another monitor (Chapter 7's deadlocks). Keep critical sections free of calls you do not control.
- **The owner goroutine** breaks under request rates where two hand-offs per call dominate, and it is a single point of serialization: one slow request blocks every caller behind it. It also needs Chapter 1's lifecycle (`Close`, and what happens to requests in the channel at shutdown).
- **Copy-on-write** breaks as the write rate or the state size grows — measured: 28× worse at 50% writes than at 1%. It also keeps old snapshots alive for as long as any reader holds one, which for large states is real memory.

## Experiment

The claim under test: *the strategy's cost depends on the workload; copy-on-write is the only one whose rank flips with the read/write mix.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab \
  go test ./05-go-concurrency/stratlab -run '^$' -bench . -count 6
```

Predict, then measure:

1. Add a `Read999` variant (0.1% writes). Predict the copy-on-write cost before running — you now have enough numbers to estimate the clone cost from the two existing rows.
2. Increase `keys` from 64 to 4,096. Predict which strategies change and by how much. Explain the copy-on-write result in terms of *O*(size).
3. Make the actor's `Add` fire-and-forget (no reply). Predict the new cost at 50% reads. What property did you give up, and does any caller notice?
4. Replace the monitor's `sync.Mutex` with a `sync.RWMutex`, taking `RLock` in `Get`. Predict the effect at 99% reads, using Module 04, Chapter 7's explanation of what `RLock` writes to memory.
5. Build a sharded monitor — 16 independent monitors, key `k` in shard `k % 16` — and add it to both workloads. Where does it land between the monitor and confinement?

## Exercises

1. **Apply the procedure** to each of these and name the strategy: a request-scoped trace-span list; the set of healthy backend addresses, refreshed every 5 s; a per-process rate-limit counter incremented on every request; a WebSocket connection's outbound message queue; a compiled regex used by every handler.
2. **Review.** The first opening story: a map lookup served by an owner goroutine, 40 lookups per request. Using this chapter's numbers, estimate the added latency per request and the CPU cost at 5,000 requests per second. Then write the review comment that recommends the change back, citing the actual meaning of the proverb.
3. **Design.** A feature-flag store has 20,000 flags (about 2 MiB), is read on every request at 50,000 requests per second, and is updated by an admin at most once a minute. Choose a strategy and estimate the cost of one update and of reads. What changes if updates become once per second? Once per millisecond?
4. **Reasoning.** Explain why two `atomic.Int64` fields `count` and `sum` can produce an average that is impossible for any real set of items, and give two correct designs.
5. **Find the bug.**

   ```go
   type Snapshot struct{ Backends []string }

   var current atomic.Pointer[Snapshot]

   func AddBackend(b string) {
       s := current.Load()
       next := &Snapshot{Backends: append(s.Backends, b)}
       current.Store(next)
   }
   ```

   There are two separate problems. One is a lost update; the other is a data race that has nothing to do with the atomic.

## Common misconceptions

- **"Share memory by communicating means use channels instead of mutexes."** It means prefer *transferring ownership* to *sharing with locks*. Serving shared state through a goroutine is still sharing — and measured at 6–7× the cost of a mutex.
- **"Lock-free is faster."** Copy-on-write's reads are lock-free, and at 50% writes it was the slowest option measured (858 ns vs 105 ns for the monitor). What you do on the write path matters as much as what you avoid on the read path.
- **"`atomic.Pointer` snapshots are the best way to share state."** For small, rarely written state. For per-request writes they are the worst.
- **"Atomics make a struct thread-safe."** Each atomic is independently safe; an invariant spanning two of them is not.
- **"The fastest option is the right one."** Confinement is 55× faster than a monitor and useless when readers need each other's writes. Correctness of the semantics comes first.
- **"A mutex is a code smell in Go."** The standard library is full of monitors. It is the right default for mutable shared state.

## Interview perspective

"Mutex or channel?" is a classic Go question, and the strong answer refuses the binary: first ask whether the state needs to be shared at all, then whether it can be immutable, then whether it is transferred or accessed; only then choose between a monitor, an owner goroutine, and copy-on-write, with the read/write ratio and the cost of copying as the deciding factors. Quoting "share memory by communicating" *correctly* — as a statement about ownership transfer — and knowing that an owner goroutine costs two hand-offs per call are both strong signals. For design questions, naming the strategy for each piece of shared state explicitly is what distinguishes a senior answer from one that sprinkles mutexes.

## Solution to the prediction

At **99% reads**: confinement **1.6 ns**, copy-on-write **30.6 ns**, monitor **88.4 ns**, owner goroutine **626 ns**. At **50% reads**: confinement **1.8 ns**, monitor **104.7 ns**, owner goroutine **604.9 ns**, copy-on-write **857.8 ns**. **Copy-on-write changes rank** — from best shared option to worst — because every write clones the whole map, so its cost scales with the write rate times the state size. The owner goroutine is 6–7× the monitor under both mixes, because each call is two goroutine hand-offs whatever the operation does. Confinement is two orders of magnitude ahead of everything and usable only when readers do not need each other's writes.

## Summary

- Choose a strategy before a primitive, in this order: confine it, make it immutable, transfer ownership, and only then synchronize access. Most problems come from starting at the last step.
- Measured under 16-way contention: monitor ~88–105 ns (insensitive to mix), owner goroutine ~600–630 ns (two hand-offs per call), copy-on-write 31 ns at 99% reads but 858 ns at 50%, confinement ~1.7 ns.
- The monitor — mutex and data unexported in one type, `// guarded by` comments — is the default for mutable shared state.
- The owner goroutine pays off when the work per request is large, involves I/O, or is a state machine driven by timers and events; for a map lookup it is the worst choice.
- Copy-on-write is for small, rarely written state; its write cost is *O*(size) and its rank flips with the write rate.
- Atomics are for single independent words; invariants across two words need a monitor or a snapshot of a struct.

## Further reading

- [Share Memory By Communicating](https://go.dev/blog/codelab-share) — The Go Blog (article, 2010). Short; read it for what it actually recommends, which is ownership transfer.
- [Monitors: An Operating System Structuring Concept](https://doi.org/10.1145/355620.361161) — C. A. R. Hoare (paper, 1974). The origin of the monitor pattern; the idea of binding the lock to the data it guards is the part that survived.
- [Java Concurrency in Practice](https://jcip.net/), chapters 2–4 — Goetz et al. (book, 2006). The clearest treatment of confinement, immutability, and "guarded by" as design disciplines; the language is Java, the reasoning is universal.
