---
title: "Unbounded is a capacity plan of infinity"
description: Why spawning a goroutine per item never makes the bottleneck faster, what it costs instead (measured), how to size a bound with Little's Law, and how to choose between worker pools, semaphores, weighted semaphores, and errgroup.SetLimit.
---

# Unbounded is a capacity plan of infinity

A batch endpoint accepts a list of IDs and fetches each one from the database, one goroutine per ID "for speed". It is fast in testing with 20 IDs. In production a partner sends 200,000. The service spawns 200,000 goroutines in about a second, each decoding its part of the request and holding a buffer; memory climbs past 8 GB; the OOM killer ends the incident. The database pool had 50 connections the whole time. At most 50 of those goroutines were ever doing anything.

The author's mental model was "more goroutines, more parallelism". The correct model is Module 01's: **throughput is set by the bottleneck, and everything in front of the bottleneck is a queue**. A goroutine per item doesn't remove the queue; it moves it into your heap, where it has no size limit and no one decides what to do when it gets too long. This chapter measures that, derives the right bound from Little's Law, and goes through the four mechanisms for enforcing one.

:::tip[Predict first]
A burst of 50,000 items arrives at once. Each item holds a 16 KiB payload while it waits, then makes one call to a downstream that admits 50 callers at a time and takes 2 ms per call. Strategy A spawns a goroutine per item. Strategy B uses a pool of 50 workers.

(1) Which finishes the burst first, and by how much? (2) What are the p50 and p99 latencies (from the burst arriving to each item finishing) for each? (3) What is the peak heap of each? (4) If you vary the pool size from 5 to 5,000, where does throughput stop improving?
:::

## The measurement

`projects/labs/05-go-concurrency/boundlab`, run in the Linux container (Windows `time.Sleep` is too coarse for a 2 ms service time). Latency is measured **from the moment the burst arrives** for every strategy — so an item waiting in a channel, in a producer loop, or as a parked goroutine all count equally; only the location of the queue differs.

```
50000 items, downstream capacity 50, service 2ms, payload 16 KiB/item
Little's Law floor: 50000 / (50 / 2ms) = 2s

strategy                        wall   peak gor.   peak heap        p50        p99
unbounded: go per item        2.757s       45569       763 MiB     1.421s     2.728s
worker pool (W=capacity)      2.913s          73        49 MiB     1.456s     2.888s
semaphore, go per item        2.972s         111        46 MiB     1.501s     2.946s
errgroup.SetLimit             2.972s         173        47 MiB     1.502s     2.945s
```

Read it in this order:

1. **Every strategy takes about the same time**, and all are near the 2 s floor. The downstream is the bottleneck, it serves 50 items per 2 ms whatever you do, so 50,000 items take ~2 s plus scheduling overhead. The 45,569 goroutines of strategy A did not make the downstream one item faster.
2. **Every strategy has the same latency distribution.** p50 is ~1.4–1.5 s and p99 is ~2.7–2.9 s for all four. That is what a FIFO queue of 50,000 in front of a 25,000-per-second server looks like; the only question is where the queue is.
3. **Memory differs by 15×.** 763 MiB against ~47 MiB. The unbounded version holds nearly every item's payload live at once, because every item has a goroutine and every goroutine allocated its payload the moment it started (Chapter 1: a parked goroutine's stack is a GC root). The bounded versions hold at most ~50 payloads live; most of their 47 MiB is garbage that the GC has not yet swept — the churn from 50,000 short-lived 16 KiB buffers (Module 04, Chapter 4: allocation *rate*).

Scale the burst to 200,000 and the unbounded version needs ~3 GB; to the opening story's payload sizes, more. The bounded versions do not change at all. **That is the entire argument for bounding: it makes memory independent of load.**

One honest detail in the other direction. The unbounded version was about 5% *faster*. With 45,000 goroutines already queued on the downstream's slot channel, a freed slot is handed directly to a waiter (Module 04, Chapter 6's direct hand-off). A pool of exactly 50 workers adds a step: a worker finishes, goes back for its next job, *then* queues on the downstream. That gap is real and small. Setting the bound a little above the downstream's capacity closes it, as the sweep shows.

## Little's Law sets the bound

Module 01, Chapter 4: `L = λW` — items in the system equal arrival rate times time in the system. Applied to a bounded stage, it tells you exactly how big the bound needs to be.

To keep a downstream with capacity *C* and service time *S* fully busy, you need *C* calls in flight at all times. Throughput is then *X* = *C* / *S* — **[Approximation]**: it assumes a steady service time and no hand-off overhead, which is why the measured plateau below sits under it. A bound *W* below *C* leaves capacity idle: *X* = *W* / *S*. A bound above *C* adds nothing — the extra goroutines just wait in the downstream's queue instead of yours. So **throughput is `min(W, C) / S`**, and the right bound is *C*, plus a little slack for the hand-off gap.

`boundlab -sweep` checks it — 10,000 items, downstream capacity 50, varying only *W*:

```
       W       wall        items/s
       5     5.332s           1876
      10     2.736s           3654
      25     1.133s           8824
      50      567ms          17634
     100      565ms          17698
     500      575ms          17405
    5000      573ms          17455
```

Linear up to *W* = 50, then flat. Doubling *W* from 5 to 10 doubles throughput; going from 50 to 5,000 changes nothing but memory. (The plateau is ~17,500/s rather than the theoretical 25,000/s because a 2 ms `time.Sleep` plus scheduling in the container is really ~2.8 ms per call; 50 / 2.8 ms ≈ 17,800. The *shape* is the claim.)

The rule this produces, by bottleneck type (**[Common practice]**, derived from the law above):

| The bottleneck is… | Bound *W* at… | Because |
|---|---|---|
| A downstream with a connection pool or rate limit | its capacity (pool size), slightly above | more waits in its queue instead of yours |
| CPU (pure computation) | `GOMAXPROCS` | more runnable goroutines than Ps is oversubscription (Module 04, Chapter 5) |
| Memory (each item holds a large buffer) | memory budget ÷ per-item footprint | the budget, not throughput, is the constraint — use a *weighted* semaphore |
| An external API with a quota | quota × latency (Little's Law again) | and pair it with a rate limiter (P1.5) |
| Nothing obvious | measure first | a bound you cannot justify is a guess; start at the downstream pool size |

And the corollary that catches people: **bounds multiply across layers.** A service handling 1,000 concurrent requests, each fanning out to 10 goroutines, has 10,000 in flight. Bounding the per-request fan-out to 10 bounds nothing globally. If the fan-out calls a shared downstream, the bound belongs on the *downstream call* (a process-wide semaphore), not on each request's fan-out.

## Where the queue lives

The latency table showed that bounding does not shorten anyone's wait. What it changes is **where the waiting happens**, and that is the design decision:

```mermaid
flowchart LR
  subgraph U[Unbounded]
    direction LR
    P1[producer] -->|spawn, never blocks| G1[45,000 parked goroutines<br/>+ their payloads<br/>in YOUR heap] --> D1[downstream ×50]
  end
  subgraph B[Bounded]
    direction LR
    P2[producer] -->|blocks when full| Q2[W slots] --> D2[downstream ×50]
    X2[upstream: caller, socket backlog,<br/>message broker] -.->|backpressure| P2
  end
```

In the unbounded version the producer never blocks, so nothing upstream ever learns that the system is saturated. The queue is inside the process, unbounded, and made of the most expensive possible element — a goroutine plus whatever it holds.

In a bounded version the producer **blocks** when the bound is reached. That is backpressure: the pressure moves upstream to whoever is producing. In a server that means the handler blocks, then fewer connections are served, then the kernel's accept backlog fills (Module 02, Chapter 5), then clients see latency or connection errors — which is the system correctly telling them it is full. In a consumer it means messages stay in the broker, where they are durable and cheap. In a batch job it means the job runs at the downstream's pace.

And blocking is only one option. Once the bound exists, you get to *decide* what happens at it:

- **Wait** — `errgroup.Go`, a blocking semaphore send. Backpressure.
- **Reject** — `errgroup.TryGo` returns `false`; a semaphore in a `select` with `default`. Return 429 or 503 immediately, which is cheaper for everyone than a timeout ([Module 10](../10-scalability/10-admission-control.md) turns this into load shedding).
- **Wait with a deadline** — `semaphore.Weighted.Acquire(ctx, n)`; give up when the caller's budget runs out (Chapter 2).

The unbounded version has none of these options, because it has no place where "full" is defined.

## The four mechanisms

All four produced the same throughput and memory above. They differ in shape, and each has a detail worth knowing.

**Buffered channel as a semaphore.** Standard library, five lines:

```go
sem := make(chan struct{}, limit)
for _, it := range items {
    sem <- struct{}{}                  // acquire: blocks at the limit
    wg.Go(func() {
        defer func() { <-sem }()       // release
        process(it)
    })
}
wg.Wait()
```

Acquire **in the producer**, before `go`, not inside the goroutine — otherwise you have spawned all 50,000 goroutines and bounded only how many run at once, which is the unbounded version's memory with extra steps. This is the single most common mistake with semaphores, and it is easy to spot in review.

**Worker pool.** A fixed set of long-lived goroutines reading from a job channel:

```go
jobs := make(chan Item)
var wg sync.WaitGroup
for range workers {
    wg.Go(func() {
        for it := range jobs {
            process(it)
        }
    })
}
for _, it := range items {
    jobs <- it                         // blocks when all workers are busy
}
close(jobs)                            // the sender closes (Module 04, Chapter 6)
wg.Wait()
```

Fewer goroutine creations (73 peak goroutines against 111–173 for the others above), which matters only when per-item work is small: creating a goroutine costs ~1 µs (Module 04, Chapter 3), so it is 0.05% of a 2 ms item and 50% of a 2 µs one. The costs are lifecycle — a pool is long-lived, so it needs Chapter 1's `Close` shape — and error handling, which you have to build yourself. P1.4 builds exactly this, properly.

**`errgroup.Group` with `SetLimit`** (`golang.org/x/sync/errgroup`). A semaphore, a `WaitGroup`, and first-error capture in one type:

```go
g, ctx := errgroup.WithContext(ctx)
g.SetLimit(50)
for _, id := range ids {
    g.Go(func() error { return fetch(ctx, id) })   // blocks at the limit
}
return g.Wait()                                    // first error, after everything has stopped
```

Three documented properties (**[Guaranteed]** by the package documentation) decide how you use it: `Go` **blocks** until a slot is free, which is backpressure on the loop; the first non-nil error **cancels the derived context**, so the remaining calls can stop early if they honour it (Chapter 2); and the limit **must not be changed while goroutines are active**. `TryGo` is the rejecting variant. What it does *not* do, in the version in this lab: recover panics — a panic in any goroutine still crashes the process (Chapter 11). This is the default choice for request-scoped fan-out.

**Weighted semaphore** (`golang.org/x/sync/semaphore`). Bounds a *quantity* rather than a count — bytes of memory, units of downstream cost:

```go
mem := semaphore.NewWeighted(512 << 20)          // 512 MiB budget for in-flight payloads
if err := mem.Acquire(ctx, int64(len(payload))); err != nil {
    return err                                   // ctx cancelled while waiting
}
defer mem.Release(int64(len(payload)))
```

Two details from its source matter — **[Implementation detail]** of `golang.org/x/sync` v0.25.0, not promises of its documentation. It is **FIFO with no barging** — a new `Acquire` does not proceed while earlier waiters exist, even if it would fit, so a large request cannot be starved by a stream of small ones (the opposite of `sync.Mutex`'s normal mode, Module 04, Chapter 7). And an `Acquire` **larger than the total size blocks until the context is done** — with `context.Background()`, forever. Validate sizes before acquiring.

Choosing:

| You have | Use |
|---|---|
| Request-scoped fan-out that should stop on the first error | `errgroup.WithContext` + `SetLimit` |
| A long-lived stream of jobs (a consumer, a background processor) | a worker pool with a `Close` method |
| Items of very different sizes and a memory budget | `semaphore.Weighted` |
| A shared downstream called from many places | one process-wide semaphore around the call |
| A need to reject rather than wait | `TryGo`, or a semaphore in a `select` with `default` |

## When unbounded is fine

Not every `go` statement needs a bound. It is fine when the count is **bounded by construction** and small: fetching from three replicas and taking the first; one goroutine per connection behind a listener you have limited; a fixed fan-out of 4 inside a request that is itself bounded. The test is Chapter 1's first question — *who starts it, and how many times?* — answered with a number you can defend. "One per item in the input" is only a number if you control the input's size.

## What breaks this design

- **A bound on the wrong layer.** Per-request limits do not bound the process; bounds multiply across concurrent requests. Put the bound where the scarce resource is.
- **A bound that is too low** leaves capacity idle, linearly (the sweep at *W* = 5 ran at 11% of capacity). A bound that is too high wastes memory without adding throughput. Both are fixable only by knowing the downstream's capacity — which changes when someone resizes the pool, so derive the bound from the same configuration, not from a separate constant.
- **Blocking backpressure into a caller that cannot block.** An HTTP handler that blocks for 30 s on a full semaphore holds a connection and a goroutine the whole time. Beyond a short wait, rejecting is kinder than waiting — which means pairing the bound with a deadline (`Acquire(ctx)`) or `TryGo`.
- **Head-of-line blocking inside the bound.** A FIFO bound with mixed fast and slow items lets slow ones occupy every slot. Separate pools per class of work (bulkheads, [Module 17](../17-reliability/05-breakers-and-bulkheads.md)) is the answer.
- **The downstream's capacity is not a constant.** When it degrades, a fixed bound keeps pushing *W* concurrent calls into a slower service, and latency climbs. Adaptive concurrency limits — which adjust *W* from observed latency, TCP-congestion-control style — are the [Module 10](../10-scalability/10-admission-control.md) answer.

## Experiment

The claim under test: *throughput is `min(W, C) / S`; bounding changes memory and the location of the queue, not throughput or latency.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go run ./05-go-concurrency/boundlab
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go run ./05-go-concurrency/boundlab -sweep
```

Predict, then measure:

1. Run with `-items 200000`. Predict the unbounded peak heap before running, then check it. What happens to the bounded versions?
2. Move the semaphore acquire *inside* the goroutine (the common mistake). Predict the peak goroutines and peak heap. Confirm that it now behaves like the unbounded version for memory.
3. Run `-sweep` with `-capacity 200`. Where does the plateau move to? Now set the pool size in your head to 50 while the downstream is 200: what fraction of capacity are you using?
4. Change the downstream to 50 slots but give each item a *random* service time between 0.1 ms and 20 ms. Does *W* = 50 still saturate it? What does the p99 do, and why? (This is head-of-line blocking.)
5. Replace `errgroup.Go` with `TryGo` and count rejections for a burst of 50,000 at *W* = 50. Now make the producer arrive at 20,000 items per second instead of all at once. How many are rejected, and why far fewer?

## Exercises

1. **Diagnose.** The opening story. Compute the peak memory for 200,000 goroutines each holding a 40 KiB decoded record, and the time the batch actually takes at 50 connections × 5 ms per query. Then write the fix and say what the batch endpoint's latency is afterwards.
2. **Sizing.** A service calls an API with a limit of 100 requests/second and a p50 latency of 300 ms. What concurrency bound keeps it at the quota without exceeding it? Why is a concurrency bound alone insufficient here, and what else do you need?
3. **Review.** What is wrong with this bound?

   ```go
   func (s *Server) Batch(ctx context.Context, ids []string) error {
       g, ctx := errgroup.WithContext(ctx)
       g.SetLimit(20)
       for _, id := range ids {
           g.Go(func() error { return s.fetchAndStore(ctx, id) })
       }
       return g.Wait()
   }
   ```

   (Hint: it is correct for one request. The service handles 300 concurrent `Batch` calls.)
4. **Design.** An image-processing service receives uploads from 1 KiB to 200 MiB and has 4 GiB of memory for in-flight images. Design the admission control. What happens to a 200 MiB upload when 3.9 GiB is in use, and what happens to 1,000 small uploads that arrive behind it?
5. **Reasoning.** Explain, using the direct hand-off from Module 04, why a pool of exactly *C* workers is slightly slower than an unbounded spawn in front of a *C*-slot downstream, and why that is not an argument for unbounded spawning.

## Common misconceptions

- **"More goroutines means more throughput."** Only up to the bottleneck's capacity. Measured: throughput flat from *W* = 50 to *W* = 5,000.
- **"Goroutines are cheap, so the bound can be large."** The goroutine is cheap; what it holds is not. Measured: 763 MiB unbounded against ~47 MiB bounded, identical throughput.
- **"Bounding concurrency makes requests faster."** It does not change throughput or latency in front of a bottleneck. It changes memory, and where the queue is.
- **"A semaphore acquired inside the goroutine bounds concurrency."** It bounds execution, not goroutines or their memory. Acquire before `go`.
- **"Per-request limits protect the service."** They multiply by concurrent requests. Bound the scarce resource, process-wide.
- **"Blocking backpressure is always correct."** For callers that hold resources while they wait, a short deadline or an immediate rejection is better.

## Interview perspective

"Design a system that processes a million items and calls an external API for each" is really a question about this chapter. Strong answers name the bottleneck, derive the concurrency bound from its capacity with Little's Law, say where the backlog lives (a durable queue, not goroutines), and say what happens when it is full (backpressure, rejection, or both). A follow-up about "what if the API gets slower?" should reach adaptive limits or at least a deadline on acquisition. Candidates who say "spin up a goroutine per item, they're cheap" have given the interviewer the opening story.

## Solution to the prediction

(1) **They finish at about the same time** — 2.76 s unbounded, 2.91 s for the pool, both near the 2 s Little's Law floor of 50,000 ÷ (50 / 2 ms). The downstream sets throughput; the unbounded version was ~5% faster only because queued goroutines receive freed downstream slots by direct hand-off. (2) **The latency distributions are the same**: p50 ~1.4–1.5 s and p99 ~2.7–2.9 s for every strategy — a FIFO queue of 50,000 in front of a ~25,000/s server, wherever that queue lives. (3) **Peak heap differs by 15×**: 763 MiB with 45,569 goroutines unbounded, ~47 MiB bounded, because each parked goroutine holds its payload live. (4) Throughput **rises linearly up to *W* = 50 and is flat beyond it** — 1,876/s at *W* = 5, 17,634/s at 50, 17,455/s at 5,000.

## Summary

- The bottleneck sets throughput: `min(W, C) / S`. Measured: flat from *W* = 50 to 5,000 against a 50-slot downstream.
- Unbounded spawning does not remove the queue; it moves it into your heap. Same wall time and same p50/p99 as bounded, 15× the memory (763 MiB vs ~47 MiB for 50,000 items).
- Bounding creates backpressure — the producer blocks and the queue moves upstream, to the caller, the socket backlog, or a broker — and creates the place where you decide to wait, reject, or wait with a deadline.
- Size the bound from the bottleneck: pool size for a downstream, `GOMAXPROCS` for CPU, a byte budget (weighted semaphore) for memory. Bounds multiply across layers, so bound the scarce resource process-wide.
- Mechanisms: a channel semaphore (acquire *before* `go`), a worker pool (for long-lived streams), `errgroup.SetLimit` (request-scoped fan-out with first-error cancellation; `TryGo` to reject), `semaphore.Weighted` (FIFO, no barging; oversized requests block until the context ends).
- Unbounded is fine only when the count is bounded by construction and you can say the number.

## Further reading

- [`golang.org/x/sync/errgroup` and `semaphore`](https://pkg.go.dev/golang.org/x/sync) — source (source). Both are under 200 lines; `errgroup` is Chapter 11's structured-concurrency primitive and worth reading before then.
- *Little's Law* — Module 01, Chapter 4 of this curriculum, and John D. C. Little, [A Proof for the Queuing Formula L = λW](https://doi.org/10.1287/opre.9.3.383) (paper, 1961). The law holds for any stable system regardless of distribution, which is why the sweep's shape is predictable.
- [Performance Under Load](https://netflixtechblog.medium.com/performance-under-load-3e6fa9a60581) — Netflix Technology Blog (article, 2018). Adaptive concurrency limits derived from latency — the answer to "what if the downstream's capacity changes" that Module 10 builds on.
