---
title: "Project P1.6 · In-memory cache"
sidebar_label: "Project: In-memory cache"
description: "Build a sharded in-process cache with a limit in bytes, two eviction policies, TTLs with jitter, single-flight loading and stale values, and prove that a deletion cannot be undone by a slow load."
---

# Project P1.6 · In-memory cache

**Module:** 09 · Caching · **Level:** 1 · **Builds on:** none · **Code:** `projects/memcache/`

## Why are we building this?

An LRU cache is a common interview question: a map, a list, thirty lines. A cache that you can put into a service is something else. It has a limit in *bytes*, it works with 16 goroutines at once, it loads each missing key only once, and it does not bring back a value that was just deleted.

Good libraries exist, and in production you should use one. You build your own in order to know what they decide for you, and to be able to judge their numbers.

## What concepts does it teach?

- **Eviction and admission** ([Chapter 5](./05-eviction-and-admission.md)): the same interface with two policies, compared on real traces.
- **Memory accounting:** what an entry costs in total, and why "one million entries" is not a limit.
- **Sharded locks** ([Module 05](../05-go-concurrency/06-lock-scope-and-contention.md)), when every *read* changes the order of the list.
- **Single-flight, early refresh and old values** ([Chapter 6](./06-stampedes-and-hot-keys.md)), including errors and cancellation.
- **The race between loading and deleting** ([Chapter 4](./04-invalidation.md)), in a form in which you can solve it completely.
- **The garbage collector** as a cost of large caches.

## What are we deliberately NOT implementing?

- **Distribution.** One process. P2.5 connects several.
- **Persistence.** After a restart, the cache is empty. That is part of its definition.
- **Storage outside the Go heap.** You measure what the collector costs, but you do not avoid it. This is an extension.
- **A complete W-TinyLFU** with an adaptive window. A fixed window is enough to see the effect.

## What assumptions are we making?

- **Values are immutable after `Set`.** The cache returns what you stored and does not copy it. Someone who changes a cached map changes it for everyone, and causes a data race.
- **The weight function is honest and cheap.** The cache cannot check how many bytes a value occupies.
- **Load functions respect their context.** One that does not return blocks its key.

## What would break at larger scale?

- **The collector.** Ten million entries with pointers mean hundreds of milliseconds of work per cycle. Then you need storage without pointers.
- **A single very hot key.** All requests for it go to the same shard and the same lock. Measure from which rate on this matters.
- **Many instances.** Each has its own copy, and [they disagree](./02-cache-placement.md).

## How could we evolve it?

- As the local tier in front of the distributed cache (**P2.5**).
- With metrics for a dashboard ([Module 15](../15-observability/03-metrics-and-cardinality.md)), and as an object of study in the [performance pass](../16-performance/12-project-performance-pass.md) of Module 16.

---

## Specification

### Interface

```go
// Package memcache is a bounded in-process cache.
package memcache

type Config[K comparable, V any] struct {
    MaxBytes int64                 // required: limit for the sum of all weights
    Weigh    func(k K, v V) int64  // required: bytes of an entry, including your estimate of the overhead
    Policy   Policy                // LRU or TinyLFU
    Shards   int                   // a power of two; 0 chooses from GOMAXPROCS

    TTL      time.Duration         // an entry is fresh for this long; 0 means forever
    Jitter   float64               // shortens each TTL by a random share of up to this value, 0 to 1
    StaleFor time.Duration         // how long an expired entry may still be served by Load
    NegativeTTL time.Duration      // how long ErrNotFound is remembered; 0 means not at all
    LoadTimeout time.Duration      // limit for one call of a load function, independent of the callers
}

var ErrNotFound = errors.New("memcache: not found")

func New[K comparable, V any](cfg Config[K, V]) (*Cache[K, V], error)

// Get returns a fresh value. It never loads and never returns an expired one.
func (c *Cache[K, V]) Get(k K) (V, bool)

// Set reports whether the entry was accepted. The policy may refuse it, and an
// entry that is larger than a shard's limit is always refused. Accepted or not,
// an older value and the result of a load that is still running are discarded.
func (c *Cache[K, V]) Set(k K, v V) bool

func (c *Cache[K, V]) Delete(k K)

// Load returns the value for k and calls load if there is none. Concurrent calls
// for the same key share one call of load.
func (c *Cache[K, V]) Load(ctx context.Context, k K, load func(context.Context) (V, error)) (V, error)

func (c *Cache[K, V]) Stats() Stats

// Close waits for background refreshes and ends them.
func (c *Cache[K, V]) Close()
```

`Stats` contains at least: hits, misses, stale hits, loads, failed loads, evictions, refusals, entries and bytes.

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| The sum of all weights never exceeds `MaxBytes` | any sequence of calls, also concurrently | `TestNeverExceedsMaxBytes` (random operations, checked after each) |
| With one shard, LRU evicts exactly like a simple model | random operations | `TestLRUMatchesModel` |
| `Get` never returns an expired value | simulated time (`synctest`) | `TestGetNeverReturnsExpired` |
| Concurrent `Load`s for one key call `load` once | 1,000 goroutines | `TestLoadIsSingleFlight` |
| A caller whose context ends returns at once. The load continues for the others and fills the cache | the *first* caller gives up | `TestCancelledCallerDoesNotCancelLoad` |
| **A `load` that began before a `Delete` does not store its result** | `Delete` during a slow `Load` | `TestDeleteDuringLoadIsFinal` |
| **A `load` that began before a `Set` does not overwrite the newer value**, even if the policy refused it | `Set` during a slow `Load` | `TestSetDuringLoadWins` |
| A `Load` that begins after a `Delete` does not get the result of an older one | same as for `Delete` | `TestLoadAfterDeleteSeesNewValue` |
| Within `StaleFor`, `Load` returns the old value at once and refreshes at most once at a time | expired entry | `TestStaleWhileRevalidate` |
| Errors are not stored, except `ErrNotFound` for `NegativeTTL` | failing load function | `TestErrorsAreNotCached`, `TestNegativeCaching` |
| A panic in `load` reaches the callers and does not block the key | panicking load function | `TestPanicInLoad` |
| No goroutines after `Close` | every test | leak check in `TestMain` |

### Non-goals

Iteration over all entries, transactions over several keys, exact LRU over all shards, and callbacks on eviction.

## Design

**Weights.** `Weigh` returns the bytes of the key, the value and the overhead. [`memlab`](./05-eviction-and-admission.md) shows how to determine it: an LRU with 113 bytes of data needed 295. If you ignore the overhead, a cache with a limit of 1 GB takes 2.6 GB and the kernel ends your process. Your test compares the sum of the weights with the actual growth of the heap.

**Shards.** Each has its own map, list, lock and *share of the limit*. The total can then never be exceeded, without a common counter. In return, a shard can be full while others have space, and a single entry cannot be larger than the limit of one shard. Decide how many shards you want, and say in `DESIGN.md` what you measured.

**What a hit does.** With LRU, `Get` moves an element in the list, so it needs the write lock. Begin with exactly that and measure it. Then try one alternative, for example: move the element only if it has not been moved for a second. How much hit ratio does that cost?

**Deletion during a load.** This is the heart of the project. The naive version is wrong:

```go
// FLAWED: do not copy
v, err, _ := c.flight.Do(k, func() (V, error) { return load(ctx) })
if err == nil {
    c.Set(k, v) // Delete(k) may have happened while load was running
}
```

It is the race from [Chapter 4](./04-invalidation.md): the old value arrives after the deletion. Across two systems, that needed leases. Here you have one process and one lock, so you can solve it properly. Give each running load an entry in the shard. `Delete` marks it as outdated, under the same lock. `Set` must do the same, because its value is newer than anything that the load has read. When the load is finished, it checks the mark, again under the lock, and stores nothing if it is set. And a new `Load` must not join a load that is marked as outdated.

Then there is one more question to decide and document: what do the callers get who were already waiting for the outdated load? They asked before the deletion, so the old value is a correct answer for them.

**Loading without the caller's context.** The load runs with `context.WithoutCancel` and `LoadTimeout`, in its own goroutine. Each caller waits for the result *or* for its own context.

**TinyLFU.** A count-min sketch with 4-bit counters, four hash functions, and halving after a number of additions that is ten times the number of entries. A new key is admitted only if its count is higher than that of the LRU victim. Add a window of 1% for new keys. Since the limit is in bytes, one new entry may displace several old ones. Decide how you compare one count with several.

**Expiry.** Check it on access. In addition, remove a few expired entries at every `Set`, for example by sampling as Redis does. You do not need a goroutine for that.

## Build guide

1. **One shard, LRU, limit in bytes.** `Get`, `Set`, `Delete`. Write the model test first: a slow, obviously correct implementation with a slice, compared after each random operation.
2. **TTL and jitter.** With `synctest`. No test may sleep in real time.
3. **`Load` with single-flight.** Write your own version and do not use `x/sync`, since you need the mark for outdated loads. First the tests for cancellation, panic, `Delete` and `Set`, then the code.
4. **Old values and negative caching.** Background refreshes belong to the cache, so `Close` waits for them.
5. **Shards.** All earlier tests must pass with 1 and with 16 shards, except the comparison with the model.
6. **TinyLFU.** Compare your hit ratios with `evictlab`, on the same traces.
7. **Measurement and report.**

After each step: `go test -race -count=20 -cpu=1,4,16 ./...`

## Testing

- **Model test** with random operations. It prints the seed when it fails.
- **Concurrency:** 16 goroutines call everything at random. Afterwards, the sum of the weights in the map, in the list and in the counter must be equal.
- **Force the order.** For the race between `Delete` and `Load`, a load function that waits for a channel gives you control over the order. Do not rely on luck and repetition.
- **Failure injection:** a load function that returns errors, panics, or never returns until `LoadTimeout` ends.
- **Fuzzing** of the sketch: a count is never smaller than the true number of additions since the last halving, up to its maximum of 15.

## Measurement

Write `REPORT.md` with machine, Go version and power settings. State your prediction next to every result.

1. **Hit ratio** of both policies on the traces from `traces.sh` with 1% and 10% of the keys, next to the results of `evictlab` for LRU and W-TinyLFU. Explain every difference of more than two points.
2. **Time per operation** for 100% `Get`, and for 90% `Get` with 10% `Set`, with 1, 4 and 16 goroutines and with 1, 16 and 64 shards. Use Zipf keys, not equal ones. Why does that matter for shards?
3. **Bytes per entry** and **time per GC cycle** with one million entries, against the table in [Chapter 5](./05-eviction-and-admission.md).
4. **Stampede:** the setting of `stampedelab`, with `Load` in each of the ten instances. How many queries remain, and what is the p99 with and without `StaleFor`?
5. **Comparison with otter** for 1 and 2. Where is it better, and which design decision explains it?

## Definition of done

- [ ] All guarantees are verified by the named tests
- [ ] `go test -race -count=20 -cpu=1,4,16 ./...` and `go vet ./...` pass
- [ ] The flawed version of `Load` is kept in a test that shows that `TestDeleteDuringLoadIsFinal` catches it
- [ ] The weights differ from the actual heap growth by less than 15%
- [ ] `REPORT.md` contains all five measurements with predictions
- [ ] `DESIGN.md` explains: the number of shards, the overhead in `Weigh`, what waiting callers get after a `Delete`, and when you would use otter instead
- [ ] A sentence in the package documentation says what the cache does *not* promise

## Extensions

- **SIEVE** as a third policy. A hit then only sets a bit. How much faster is `Get` with 16 goroutines?
- **XFetch** as an alternative to `StaleFor`.
- **Storage without pointers** in a large `[]byte`, for values of type `[]byte`. Compare the GC time and the cost of copying.
- **Hot keys:** find the ten most popular keys with a small sketch and publish them in `Stats`.

## Interview perspective

With this project, you can answer the follow-up questions of the LRU task: why every read needs a write lock, why the limit must be in bytes, and what happens when `Delete` meets a running load. The last one is rarely known. If you draw it on the board with its solution, the conversation moves to a different level.

## Further reading

- [otter](https://github.com/maypok86/otter) and its [`README`](https://github.com/maypok86/otter/blob/main/README.md) (type: source code). Read it after your own version, not before.
- [`singleflight`](https://pkg.go.dev/golang.org/x/sync/singleflight) — Go (type: source code). Pay attention to `Forget`, and think about why it is not enough for `Delete`.
- [TinyLFU: A Highly Efficient Cache Admission Policy](https://arxiv.org/abs/1512.00727) — Einziger, Friedman and Manes, 2015 (type: paper). Section 3 describes the sketch and the halving.
