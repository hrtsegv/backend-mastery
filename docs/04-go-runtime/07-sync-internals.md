---
title: "sync internals"
description: What a Mutex actually is, barging and the 1 ms starvation threshold, when RWMutex helps and when it does not, sync.Pool's per-P caches and its two-GC lifetime, and why sharding beats every primitive.
---

# `sync` internals

Three stories from real services. A handler swaps a `sync.Mutex` for a `sync.RWMutex` because "most requests only read", and gets no improvement — or gets slower. A cache guarded by a mutex is fine at 4 cores and falls over at 32, with CPU time going to `runtime.lock2` rather than to the cache. A `sync.Pool` is added to reduce allocations and the allocation count barely moves, because the pooled objects are being dropped every GC cycle.

Each of these is a mechanism question. This chapter answers all three by reading what the primitives actually are, then measuring them.

Chapter 6 covered channels, which are the *communication* primitive. This chapter covers the *mutual exclusion* primitives, which are cheaper and much more common inside real Go code — including inside the standard library, which uses mutexes far more than it uses channels.

:::tip[Predict first]
On a 16-core machine, rank these by cost per operation: an uncontended atomic increment, an uncontended `Mutex` increment, the same increment with all 16 cores contending, a contended `RWMutex` read, and a *sharded* counter (one padded cell per goroutine) under the same 16-way load. Which one is fastest, and by how much? Then: if a goroutine has been waiting on a `Mutex` for more than a millisecond, what does the runtime change?
:::

## `Mutex` is two words

In Go 1.26, `sync.Mutex` is a thin wrapper over `internal/sync.Mutex`, which is **[Implementation detail]**:

```go
type Mutex struct {
    state int32
    sema  uint32
}
```

Eight bytes. `state` packs three flag bits — `mutexLocked`, `mutexWoken`, `mutexStarving` — and uses the remaining 29 bits as a *waiter count*. `sema` is a runtime semaphore: a handle to a wait queue managed by the scheduler.

The fast path is one atomic compare-and-swap of `state` from 0 to `mutexLocked`. **That is the whole cost of an uncontended lock**, which is why it measures at 19.89 ns below — about two atomics, not a syscall. Nothing enters the kernel; nothing touches the scheduler. The comparison with a pthread mutex is the same story: uncontended locking is cheap everywhere, and it is contention that costs.

When the CAS fails, `Lock` does three things in order, and each is worth understanding:

1. **Spin**, briefly. `runtime_canSpin` allows at most `active_spin = 4` spin rounds, each executing `active_spin_cnt = 30` PAUSE instructions. It refuses to spin at all when `GOMAXPROCS <= 1`, when there is no other P that could be holding the lock, or when the local run queue is non-empty — spinning is only rational when another core might release the lock momentarily *and* there is no useful work to do instead. This is the same reasoning as the scheduler's spinning threads (Chapter 5).
2. **Queue and park.** The goroutine increments the waiter count and blocks on `sema`, which parks it — no thread is consumed (Chapter 5).
3. **Possibly switch modes**, which is the interesting part.

## Barging, and the 1 ms starvation threshold

`Mutex` has two modes, documented in the source and worth reading in full because the trade-off is unusually explicit.

**Normal mode.** Waiters are queued FIFO, but a woken waiter *does not own* the lock — it competes with goroutines arriving right now. The source is blunt about why the newcomers usually win:

> New arriving goroutines have an advantage — they are already running on CPU and there can be lots of them, so a woken up waiter has good chances of losing.

This is **barging**, and it is a deliberate throughput optimization. A goroutine already running on a CPU can take the lock in nanoseconds; waking the queued waiter costs a scheduler hand-off (~350 ns, Chapter 6). Letting the newcomer barge means the lock does more work per second. The cost is unfairness.

**Starvation mode.** If a waiter fails to acquire the lock for more than **1 ms** (`starvationThresholdNs = 1e6`), it flips the mutex into starvation mode. Now ownership is **handed off directly** from the unlocking goroutine to the waiter at the head of the queue; new arrivals do not spin, do not attempt the CAS even if the lock looks free, and queue at the tail. The mutex returns to normal mode when a waiter receives it and is either the last in the queue or waited less than 1 ms.

The design comment states the trade-off exactly:

> Normal mode has considerably better performance… Starvation mode is important to prevent pathological cases of tail latency.

This is a **trade-off** in the taxonomy, not a best practice: Go chose throughput by default with a 1 ms bound on how unfair it is allowed to get. The practical reading for you: a `Mutex` gives no fairness guarantee at all under contention, but it does bound the damage. If you see a p99.9 with a ~1 ms shelf in it and mutex contention in the profile, that shelf is the starvation threshold and you are looking at a lock that is too hot.

## `RWMutex`, and when it does not help

```go
type RWMutex struct {
    w           Mutex        // held by writers, excludes other writers
    writerSem   uint32
    readerSem   uint32
    readerCount atomic.Int32
    readerWait  atomic.Int32
}
```

`RLock` is an atomic increment of `readerCount`; if the result is negative, a writer is pending and the reader parks. A writer takes `w`, then **subtracts `rwmutexMaxReaders` (`1 << 30`)** from `readerCount`, which makes it negative and therefore blocks every subsequent reader, then waits for the readers still in flight (`readerWait`) to leave. **[Implementation detail]**, Go 1.26.

Two consequences decide whether `RWMutex` will help you:

- **Readers still write.** Every `RLock`/`RUnlock` pair is two atomic read-modify-writes on *the same* `readerCount` word. On 16 cores that word ping-pongs between caches on every operation (Chapter 2's false sharing, except here the sharing is real). `RWMutex` removes *logical* exclusion between readers; it does not remove *cache-line* contention.
- **It is bigger and slower uncontended** than a `Mutex` — more state to maintain — and it is only ahead when critical sections are long enough that concurrent readers actually overlap.

The rule this produces: **`RWMutex` pays off for long read critical sections with rare writes; it does nothing for short ones.** If the critical section is "read one field", the atomic on `readerCount` costs as much as the whole `Mutex` would have. The measurement below shows both halves of this.

## `sync.Pool` and its two-GC lifetime

`Pool` is the allocation-avoidance primitive, and the reason it surprises people is entirely in its lifetime rules.

Structure: a **per-P** array of local pools (so `Get`/`Put` are usually P-local and lock-free — Chapter 5's per-P caching again), plus a `victim` cache. At the start of **every GC cycle**, with the world stopped, `poolCleanup` runs:

```
victim = nil            // drop last cycle's victim
victim = local          // this cycle's objects become the victim cache
local  = nil
```

So a pooled object survives **at most two GC cycles**: one as `local`, one as `victim`, then it is garbage. That is the answer to the third opening story — a `Pool` under low allocation pressure with frequent GCs is emptied faster than it is used, and the allocation count does not move.

Two rules follow, and they are not negotiable:

- **`Get` may return a fresh object at any time**, so `New` must be correct, and `Get` must not assume the object's contents. Reset before use — the classic bug is a pooled `bytes.Buffer` returned with a previous request's data still in it, which becomes a cross-request data leak.
- **`Pool` is a free list, not a cache.** Never use it for anything whose presence matters (connections, sessions, anything with an identity). It is for identical, interchangeable, expensive-to-allocate objects — the canonical case is `fmt`'s internal print buffers, which is what it was built for.

## What the primitives actually cost

Windows 11, Go 1.26, i7-11850H, `GOMAXPROCS=16`, `benchstat` over `-count 6` (contended and Pool rows at `-benchtime 2s -count 8`):

```
                          sec/op        B/op
UncontendedAtomic-16       10.67n ±  8%     0
UncontendedMutex-16        19.89n ± 10%     0
UncontendedRWMutexRead-16  20.16n ± 16%     0
UncontendedChannel-16      119.2n ± 40%     0

ContendedAtomic-16         47.27n ±  2%     0
ContendedMutex-16          188.6n ±  2%     0
ContendedRWMutexRead-16    43.80n ±  2%     0
ContendedSharded-16        1.081n ±  7%     0
ContendedChannel-16        341.1n ±  4%     0

AllocBufferStack-16        48.26n ± 13%     0        // 4 KiB that does not escape
AllocBufferHeap-16         1.500µ ±  4%  4096        // the same 4 KiB, escaped
PoolBuffer-16              22.48n ± 15%     0
```

**Read the contended rows carefully**, because `RunParallel` reports wall-clock time divided by *total* operations across all goroutines. A perfectly scalable operation therefore appears ~16× cheaper than its single-core cost. That is exactly what the sharded counter shows: 10.67 ns uncontended on one core, 1.081 ns aggregate across 16 — near-linear scaling. Conversely, a serialized primitive's aggregate number *is* its true serialized cost.

With that in hand, the results say four things:

1. **Uncontended, everything is cheap and roughly equivalent.** Mutex and RWMutex are both ~20 ns, atomic ~11 ns. Choosing between them for an uncontended path is not a performance decision.
2. **Contention, not the primitive, is the problem.** The contended mutex delivers 188.6 ns per operation *in aggregate on 16 cores* — worse than a single core running uncontended (19.89 ns) by a factor of 9.5. Sixteen cores produced less than one core's worth of work. That is what Module 01's Amdahl reasoning predicts for a fully serialized section, plus the cost of the hand-offs.
3. **`RWMutex` earned 4.3× over `Mutex` here** (43.8 ns vs 188.6 ns) *because this read critical section does nothing but read* — the readers genuinely overlap. But note it is still no better than a contended atomic (47.3 ns), and 40× worse than the sharded version. It is a mitigation, not a fix.
4. **Sharding beats every primitive by two orders of magnitude.** 1.081 ns aggregate versus 188.6 ns — **175×**. One padded cell per goroutine (Chapter 2) removes the shared cache line, and the hardware scales. The lesson generalizes far beyond counters and is the single most useful thing in this chapter: **when a lock is hot, the fix is usually to stop sharing the data, not to pick a better lock.**

And the `Pool` rows contain a measurement trap worth keeping: `AllocBufferStack` shows 0 B/op because a 4 KiB buffer that never escapes is stack-allocated (Chapter 3). A `sync.Pool` benchmark written that way compares against no allocation at all and shows a Pool "win" of about 2×. Force the buffer to escape and the real comparison appears: **1.500 µs to allocate versus 22.48 ns to get one from the pool, 67×** — and most of that 1.5 µs is not the allocation itself but the GC work its allocation *rate* provokes (Chapter 4).

## `Once`, `WaitGroup`, and the small ones

**`Once.Do`** is Chapter 1's inlining lesson made concrete:

```go
func (o *Once) Do(f func()) {
    if !o.done.Load() {
        // Outlined slow-path to allow inlining of the fast-path.
        o.doSlow(f)
    }
}
```

The fast path is one atomic load and fits the inlining budget; the mutex-protected slow path lives in a separate function so it does not. The source also documents the *wrong* implementation (a bare CAS) and why it fails: `Do` must guarantee that `f` has **finished** when it returns, not merely that it was started.

**`WaitGroup`** is a single `atomic.Uint64` packing the counter and the waiter count, plus a semaphore. Since Go 1.25 it has a `Go` method:

```go
var wg sync.WaitGroup
wg.Go(func() { work() })   // Add(1), run, Done() — all correct by construction
wg.Wait()
```

Prefer it. It removes the two classic bugs in one step: `Add` called inside the goroutine (a race with `Wait`) and a missing `Done` on an early return.

**`sync.Cond`** is the one to know *about* rather than to use. It is a condition variable over a `Locker` plus a notification list: `Wait` atomically unlocks and parks, `Signal` wakes one waiter, `Broadcast` wakes all. It exists because a channel cannot express "wake every waiter, repeatedly, without closing" — close is one-shot (Chapter 6). In practice almost every use in application code is better served by a channel (one-shot signalling), `WaitGroup` (waiting for completion), or a buffered channel as a semaphore (bounded capacity), and `Cond` brings back the classic condition-variable bugs: a missed wakeup if you signal before the waiter parks, and a spurious-looking wakeup if you write `if` instead of `for` around the `Wait`. It has no `select` integration and no context support, which alone disqualifies it from most server code. Reach for it when you genuinely need repeated broadcast to a varying set of waiters over state guarded by a mutex — the standard library uses it in exactly that situation, in `io.Pipe` and in the HTTP/2 flow-control code.

**`sync.Map`** is specialized, not general. It is worth using in exactly two situations documented by the package: a key written once and read many times, or disjoint key sets per goroutine. For anything else — especially write-heavy workloads — a sharded `map` behind `RWMutex`es is faster and easier to reason about. It is also untyped (`any` keys and values), so you pay Chapter 9's boxing on every operation.

## Experiment

The claim under test: *contention, not the primitive, determines cost; sharding beats better locks.*

```bash
cd projects/labs
go test -run '^$' -bench . -benchmem -count 6 ./04-go-runtime/synclab/ > /tmp/sync.txt
benchstat /tmp/sync.txt

# scaling: the shape matters more than any single number
go test -run '^$' -bench Contended -cpu 1,2,4,8,16 ./04-go-runtime/synclab/
```

Predict, then measure:

1. Plot the `-cpu 1,2,4,8,16` results for `ContendedMutex` and `ContendedSharded`. One should be roughly flat or worsening, the other roughly linear. At what core count does the mutex version stop improving — and does that match where you predicted it?
2. Add 200 ns of work inside the `RWMutex` read critical section (a short loop). Does `RWMutex` now beat `Mutex` by more or less? Explain using "readers overlap only if the critical section is long enough to overlap".
3. Reduce `shards` from 64 to 4 and re-run `ContendedSharded` with 16 goroutines. How much do you lose, and is the loss from logical contention or from false sharing?
4. Run `PoolBuffer` with `GOGC=10` (frequent GCs) and `GOGC=off`. Explain the difference using `poolCleanup`'s two-cycle lifetime.
5. Remove the `_ [56]byte` padding from the sharded cells and re-run. Predict the factor before you look.

## Exercises

1. **Diagnose.** A service's CPU profile shows 40% in `runtime.lock2` and `sync.(*Mutex).lockSlow`. Latency p50 is fine; p99.9 has a distinct shelf just above 1 ms. Name the mechanism producing the shelf, and give three fixes ordered by how much they change the design.
2. **Reasoning.** Explain why `RWMutex` can be *slower* than `Mutex` for short read critical sections, in terms of what `RLock` does to memory.
3. **Design.** You have a 10-million-entry in-memory cache read by 32 goroutines and written rarely. Design the locking. Justify shard count, and say what you would measure to know whether the shard count is wrong in either direction.
4. **Find the bug.** What is wrong with this, and what does the failure look like in production?

   ```go
   var bufPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

   func render(w io.Writer, d Data) error {
       buf := bufPool.Get().(*bytes.Buffer)
       defer bufPool.Put(buf)
       if err := tmpl.Execute(buf, d); err != nil {
           return err
       }
       _, err := w.Write(buf.Bytes())
       return err
   }
   ```

5. **Reading.** In `internal/sync/mutex.go`, follow `lockSlow` and mark the exact lines where a goroutine decides to enter starvation mode and where the mutex leaves it. Then explain what would break if the threshold were 1 µs instead of 1 ms.

## Common misconceptions

- **"A mutex is a syscall."** The uncontended path is a single CAS, ~20 ns, entirely in user space. Only a *contended* lock parks the goroutine, and even then it parks a goroutine, not a thread.
- **"`RWMutex` is strictly better when reads dominate."** It helps only when read critical sections are long enough for readers to overlap. `RLock` is itself two atomic writes to one shared word; for tiny critical sections that is the entire cost.
- **"Go's mutex is FIFO/fair."** Normal mode deliberately lets new arrivals barge past woken waiters because they are already on CPU. Fairness only kicks in after a waiter has been starved for 1 ms.
- **"`sync.Pool` is a cache."** It is a free list emptied at every GC, with a two-cycle lifetime. Nothing may depend on an object still being there.
- **"`sync.Map` is a faster map."** It is faster for two specific access patterns and slower for the general one, and it boxes everything into `any`.
- **"Fixing lock contention means finding a better lock."** Measured here, the best lock lost to *not sharing the data* by 175×.

## Interview perspective

"How does `sync.Mutex` work?" is a filter question, and the answer that distinguishes candidates has three layers: a CAS on a small state word, brief spinning, then parking on a semaphore — plus the mode switch at 1 ms and *why* barging exists. "When would you use `RWMutex`?" should get a conditional answer with the cache-line reason, not "when reads dominate". "How would you fix lock contention?" should reach sharding, per-P/per-goroutine state, or removing the shared state entirely before it reaches "use `RWMutex`". And being able to say what `sync.Pool` does at GC time is a reliable signal that someone has read runtime source rather than blog posts.

## Solution to the prediction

Fastest to slowest, aggregate on 16 cores: **sharded counter 1.08 ns**, uncontended atomic 10.67 ns, uncontended Mutex 19.89 ns, **contended RWMutex read 43.8 ns**, contended atomic 47.3 ns, **contended Mutex 188.6 ns**. The sharded version beats the contended mutex by **175×** and scales nearly linearly (its aggregate number is ~1/16th of the single-core atomic cost, which is what perfect scaling looks like under `RunParallel`). The contended mutex delivers *less aggregate throughput on 16 cores than one core achieves uncontended*. And a goroutine that has waited more than **1 ms** flips the mutex into **starvation mode**: ownership is handed directly to the head of the queue, new arrivals stop spinning and stop barging, and the mutex trades throughput for a bounded tail until the queue drains.

## Summary

- `sync.Mutex` is `state int32` + `sema uint32`; the uncontended path is one CAS (~20 ns) and never enters the kernel.
- Contention triggers ≤4 spin rounds, then parking on a semaphore. Normal mode lets newly arrived goroutines barge past woken waiters for throughput; after a 1 ms wait the mutex switches to starvation mode and hands ownership off directly — an explicit throughput-versus-tail-latency trade with a 1 ms bound.
- `RWMutex` readers share one `readerCount` word, so they contend in cache even when they do not contend logically; it wins only when read critical sections are long. Measured: 4.3× over `Mutex` for a pure-read section, still 40× worse than sharding.
- `sync.Pool` keeps per-P free lists plus a victim cache, and `poolCleanup` rotates them at every GC — objects live at most two cycles. Measured: 22 ns versus 1.5 µs to allocate a 4 KiB buffer that escapes.
- The dominant result: a sharded, cache-line-padded counter is **175×** a contended mutex. Remove the sharing before you optimize the lock.

## Further reading

- [`internal/sync/mutex.go`](https://github.com/golang/go/blob/go1.26.6/src/internal/sync/mutex.go) — the Go source (source). Eighty lines of comment explaining barging and starvation mode; the best short piece of writing on lock fairness trade-offs in the standard library.
- [`sync/pool.go`](https://github.com/golang/go/blob/go1.26.6/src/sync/pool.go) and [`sync/rwmutex.go`](https://github.com/golang/go/blob/go1.26.6/src/sync/rwmutex.go) — the Go source (source). `poolCleanup` and the `rwmutexMaxReaders` trick are each about ten lines and each explain an entire class of production surprise.
- [The Go Memory Model](https://go.dev/ref/mem) — go.dev (specification). What `Lock`/`Unlock` guarantee about visibility, which Chapter 8 takes apart.
