---
title: "Pipelines: stages, errors, order"
description: What each pipeline stage costs per item and why batching beats buffering, the stage template that makes errors and cancellation propagate, where backpressure goes, and the order–memory–throughput trade-off under fan-out, all measured.
---

# Pipelines: stages, errors, order

An ingestion service reads records, parses them, enriches each from a cache, validates, and writes to a store — five stages, five goroutines, four channels. It handles 180,000 records per second. Someone profiles it and finds that the parse, enrich, validate, and write work add up to 1.2 µs per record, which should allow 800,000 per second. The other three quarters of the time is spent in `runtime.gopark` and `runtime.goready` — the stages taking turns waking each other.

Then a validation bug makes stage four return an error on a malformed record. The service does not crash and does not log anything further. It stops. Stage one is blocked forever, sending into a channel nobody reads.

Pipelines are the most natural concurrent structure in Go and the easiest to get subtly wrong. This chapter measures what a stage costs, gives a stage template that gets errors and cancellation right by construction, follows backpressure through a pipeline, and puts numbers on the three-way trade-off you face as soon as you fan out and want the results back in order.

Module 04's Chapter 6 covered the channel itself: a lock plus a queue, ~350 ns for a hand-off between goroutines, and the rule that a buffer absorbs jitter rather than adding capacity. Chapter 3 of this module covered bounding a single stage. This chapter composes them.

:::tip[Predict first]
Two million items pass through a pipeline of *k* stages, each doing a trivial computation. Predict the cost per item, end to end, for *k* = 1, 2, 4, 8 with (a) unbuffered channels, (b) channels buffered to 64, and (c) unbuffered-ish channels carrying batches of 128 items.

Then: you fan out 20,000 items to 8 workers; each takes 50 µs, except every thousandth, which takes 20 ms. You need the results in input order. What does ordering cost you — in time, in memory, or both?
:::

## What a stage costs

`projects/labs/05-go-concurrency/pipelab -case stages`, lab container, nanoseconds per item end to end:

```
 stages     unbuffered      buffer 64      batch 128
      1          837ns          233ns         13.2ns
      2         1619ns          298ns         16.7ns
      4         2618ns          409ns         19.0ns
      8         4858ns          367ns         31.5ns
```

Three regimes, and the difference between them is the most useful number in this chapter.

**Unbuffered: ~600 ns per stage per item, linear in stages.** Every send is a rendezvous. The receiver must be parked and woken, or the sender parked until the receiver arrives — Module 04's ~350 ns hand-off, plus the scheduling around it, per stage, per item. Eight stages cost ~4.9 µs per item, which caps the pipeline at ~200,000 items per second *before it does any work*. That is the opening story.

**Buffered to 64: 233–409 ns, roughly flat in stages.** A buffer lets a stage drain many items per wake-up and lets adjacent stages run concurrently on different Ps without rendezvousing on every item. This deserves a careful sentence, because it looks like it contradicts Module 04: *a buffer cannot raise a pipeline's throughput above its slowest stage* — that is still true, and it is what Module 04 meant. What a buffer can do is remove the synchronization overhead that makes every stage slower than its work requires. Here the "work" is almost nothing, so the overhead *was* the slowest stage.

**Batched by 128: 13–32 ns per item — 60 to 150 times cheaper than unbuffered.** One channel operation now moves 128 items, so the hand-off cost is divided by 128. At eight stages the per-item cost is 31.5 ns: the channel is no longer the bottleneck, and the pipeline would be limited by real work if it had any.

The design rule: **if per-item work is under ~10 µs, move batches, not items.** **[Approximation]** — the threshold comes from this machine's hand-off cost; derive yours from Module 04's measurement. A 600 ns hand-off is 6% of a 10 µs item and 300% of a 200 ns one. Batching costs latency (an item waits for its batch to fill — bound that with a flush timer, Chapter 9) and a little memory, and buys an order of magnitude of throughput. Most high-throughput Go pipelines that look like "a channel of records" in design documents are "a channel of slices of records" in code.

And the corollary: **fewer, fatter stages beat many thin ones.** A stage boundary is worth adding when the stages have genuinely different resource profiles (CPU vs I/O), different parallelism (one parser, eight enrichers), or different failure domains. "Each step of the algorithm is a stage" is how the opening story got to five hand-offs per record.

## A stage that propagates errors and cancellation

The failing pipeline, reproduced — three stages, the middle one returns on its first bad record:

```
naive pipeline:    got "bad record", then 1 goroutine(s) still blocked 200 ms later
errgroup pipeline: got "bad record" after 3.622ms, 0 goroutine(s) left
```

The naive version reports the error correctly and leaks the producer: stage two stopped reading, so stage one's next send blocks forever (Chapter 1, shape 1, in pipeline form). Downstream was fine — stage two's `defer close(mid)` ended stage three's `range`. **Errors flow downstream naturally; stopping has to flow upstream deliberately**, and nothing in a channel does it for you.

The fix is a stage template in which every send is cancellable, run under an `errgroup` whose context is cancelled by the first error:

```go
g, ctx := errgroup.WithContext(ctx)

g.Go(func() error {                        // a stage: in -> out
    defer close(out)                       // 1. the sender closes, on every path
    for x := range in {                    // 2. ends when upstream closes
        y, err := transform(x)
        if err != nil {
            return fmt.Errorf("transform %v: %w", x, err)  // 3. cancels ctx for everyone
        }
        select {
        case out <- y:                     // 4. every send is cancellable
        case <-ctx.Done():
            return ctx.Err()
        }
    }
    return nil
})

// ... more stages ...

return g.Wait()                            // 5. first error, after every stage has stopped
```

Each numbered line answers one of Chapter 1's questions for the stage. With this template, when any stage fails: its `return` cancels the group's context; every stage blocked on a send sees `ctx.Done()` and returns; every stage blocked on a receive sees its input closed by the stage above as that one exits; `Wait` returns the *first* error once everything has stopped. The measured version returned in 3.6 ms with nothing left running.

Two details that the template encodes and people get wrong:

- **The receive side needs no `select` if upstream always closes.** `for x := range in` ends when `in` is closed, and every stage closes its output with `defer`. Adding a `select` on the receive too is harmless and makes the stage robust to an upstream that forgets.
- **Return the error; do not send it on a side channel.** A separate `errc` channel (the naive version's shape) needs its own buffer sizing and its own reader, and it is where "the error was sent but nobody was listening" bugs live. `errgroup` already solves first-error capture.

## Backpressure through a pipeline

A pipeline's throughput is its slowest stage's, and when a stage is slow, the pressure travels **upstream** through the channels: its input fills, the stage above blocks on send, *its* input fills, and so on back to the source. With unbuffered or small buffers this happens within a few items. That is correct behaviour — it is Chapter 3's backpressure, chained — and it is what makes a pipeline safe to feed from an unbounded source like a message broker or a file: the source is read no faster than the slowest stage can process.

Two consequences:

- **Large buffers delay the signal.** A 10,000-slot buffer before a slow stage absorbs 10,000 items before anything upstream notices. That is 10,000 items of memory and 10,000 items of latency for everything behind them, and it hides the slow stage from monitoring. Size buffers for jitter (Module 04, Chapter 6) — a few batches — not for "just in case".
- **The place to measure is the channel.** `len(ch)` against `cap(ch)` at each boundary tells you where the pipeline is saturated: full buffers are upstream of the bottleneck, empty ones are downstream of it. Export them as gauges; the bottleneck is where the pattern flips.

To speed up a slow stage, **fan it out**: run *N* copies reading from the same input channel (Go's channels are safe for any number of concurrent senders and receivers — **[Guaranteed]** by the specification), writing to the same output. That multiplies its throughput by up to *N*, bounded by Chapter 3's rules — and it destroys ordering.

## Fan-out, fan-in, and the price of order

When *N* workers read from one channel, items finish in whatever order the workers finish them. Most of the time that is fine. When it isn't — log processing that must preserve per-key order, a response that must list results in request order — you need a **reorder buffer**: collect results by sequence number, emit item *i* only when every item before it has been emitted.

`pipelab -case order`: 20,000 items over 8 workers; 50 µs each, except every thousandth takes 20 ms (a straggler: a cache miss, a GC assist, a retry).

```
                      time   reorder buffer peak   longest wait of a finished result
unordered            310ms                     -                      -
ordered              311ms          1359 results                   20ms
ordered, window 64   628ms            63 results                   20ms
```

This is a genuine trade-off between three things, and you get to pick two:

- **Unordered** gives full throughput and no buffer. Results come out as they finish.
- **Ordered with an unbounded reorder buffer** keeps full throughput (311 ms) — the workers never wait — but holds **1,359 finished results** behind a single straggler, each delayed up to the straggler's 20 ms. The buffer's size is roughly *throughput × straggler duration*, and nothing bounds it: a straggler that takes 10 seconds holds 10 seconds' worth of output in memory.
- **Ordered with a bounded window** (the dispatcher may not run more than 64 items ahead of the oldest unemitted one) caps the buffer at 63 — and **halves throughput**, to 628 ms. Every straggler now stalls *all eight workers* until it finishes, because the window fills behind it. Twenty stragglers × ~16 ms of stall each is the extra 318 ms.

The rule: **ordering costs either unbounded memory or throughput, in proportion to your tail latency.** If your per-item latency has a long tail — and anything that touches a network does — ordered fan-out will expose it. The ways out, in order of preference:

1. **Do you need global order?** Usually the requirement is per-key order (all events for one user, in order). Partition by key to *N* workers, so each key always goes to the same worker: order within a key is preserved for free, with no reorder buffer at all. This is how Kafka consumers and most stream processors do it (Module 14).
2. **Bound the window and accept the throughput hit** when the tail is short and memory matters more.
3. **Cut the tail** — hedged requests, timeouts on stragglers ([Module 16](../16-performance/03-tail-latency.md)) — so the reorder buffer stays small.

## What breaks this design

- **Per-item channel hand-offs** cap throughput at a few hundred thousand items per second regardless of hardware. Batch.
- **Errors that flow only downstream** strand producers. Every send must be cancellable, and the group must cancel on first error.
- **Deep buffers** turn backpressure into latency and hide the bottleneck; they also make shutdown slow (Chapter 10), because every buffered item must be drained or deliberately dropped.
- **Ordered fan-out** pays for tail latency in memory or throughput. Partitioning by key is usually the correct escape.
- **A pipeline has no natural place for retries.** A stage that retries a failed item blocks its whole lane; a stage that re-enqueues upstream can deadlock with backpressure. Retries belong inside a stage, bounded, or in a separate dead-letter path ([Module 14](../14-messaging/08-retries-and-dead-letters.md)).
- **Panics.** A panic in any stage crashes the process; `errgroup` does not recover it (Chapter 11).

## Experiment

The claims under test: *a per-item hand-off costs hundreds of nanoseconds per stage and batching removes it; errors must be propagated upstream deliberately; ordered fan-out trades memory or throughput for order.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go run ./05-go-concurrency/pipelab
```

Predict, then measure:

1. Change the batch size from 128 to 8 and to 1,024. Predict the per-item cost at 8 stages for each. Where are diminishing returns, and what sets them?
2. Add real work to each stage — 2 µs of `spin` per item. Recompute the unbuffered, buffered, and batched costs. By how much does batching still help, and why less?
3. In the error experiment, remove the `select` from stage 1's send in the `errgroup` version. Predict whether it still returns, and whether anything leaks.
4. In the order experiment, change the straggler from 20 ms to 200 ms. Predict both the unbounded buffer's peak and the windowed version's total time before running.
5. Implement per-key ordering: give each item a key `i % 64`, route by key to 8 workers, and verify output is ordered per key. What is the throughput, and why is there no reorder buffer at all?

## Exercises

1. **Diagnose.** The opening story's profile: 75% of CPU in `gopark`/`goready`, 1.2 µs of real work per record, 180,000 records per second through five stages. Using this chapter's numbers, estimate the throughput after (a) merging the five stages into two, and (b) batching by 256. Which change would you make first, and why?
2. **Review.** What happens when `enrich` returns an error? Fix it.

   ```go
   func run(src <-chan Rec) error {
       parsed := make(chan Rec)
       errc := make(chan error)
       go func() {
           for r := range src {
               parsed <- parse(r)
           }
           close(parsed)
       }()
       go func() {
           for r := range parsed {
               if err := enrich(r); err != nil {
                   errc <- err
                   return
               }
           }
           close(errc)
       }()
       return <-errc
   }
   ```

3. **Design.** A service must process a stream of 50,000 events per second, preserve order per `account_id`, and enrich each event with a call that has a p50 of 2 ms and a p99 of 80 ms. Design the fan-out. Say how many workers, how events are routed, and what the worst-case added latency is for an event whose predecessor on the same account hit the p99.
4. **Estimation.** An ordered fan-out handles 40,000 items per second with per-item output of 2 KiB and occasional stragglers of 5 seconds (a downstream timeout). What does the unbounded reorder buffer peak at in memory? What does a 1,000-item window do to throughput during a straggler?
5. **Reasoning.** Explain why `len(ch)` near `cap(ch)` means "the bottleneck is downstream of here", and why sampling it is safe even though `len` on a channel is not synchronized with concurrent sends.

## Common misconceptions

- **"Channels are free, so stages are free."** ~600 ns per stage per item unbuffered, measured. Eight stages cap you near 200,000 items/s with no work done.
- **"Buffering adds throughput."** It cannot exceed the slowest stage. It *can* remove rendezvous overhead when that overhead is the slowest thing — measured: 837 ns → 233 ns at one stage. Batching removes it far more effectively: 13 ns.
- **"Closing the output channel propagates errors."** It propagates *completion* downstream. Nothing propagates *stopping* upstream except a cancelled context that every send selects on.
- **"An error channel is the idiomatic way to report stage errors."** It is the historical way. `errgroup` captures the first error and cancels the rest, with no extra channel to size or drain.
- **"Ordering is a sorting problem."** It is a buffering problem, and its size is throughput × tail latency. Bound it and you lose throughput instead.
- **"Global order is required."** Usually per-key order is, and partitioning by key gives it without any reorder buffer.

## Interview perspective

"Design a log-processing pipeline" or "process a stream of events in order" are pipeline questions in disguise. Strong answers put numbers on stage overhead and batch accordingly; say how an error in one stage stops the others (and that `errgroup` does it); follow backpressure back to the source and say what the source is (a broker, so pressure is safe); and, when ordering comes up, immediately ask whether it is global or per key — and choose partitioning if it is per key. The trade-off between reorder memory and throughput under stragglers is a senior-level observation that few candidates make unprompted.

## Solution to the prediction

Per item, end to end: **unbuffered** costs **837 ns at 1 stage rising to 4,858 ns at 8** — ~600 ns per stage, because every send is a rendezvous with a park and a wake. **Buffered to 64** costs **233–409 ns, nearly flat** in stages: fewer wake-ups and stages running concurrently. **Batched by 128** costs **13–32 ns** — 60–150× cheaper than unbuffered, because one hand-off moves 128 items. For the ordered fan-out: with an **unbounded reorder buffer**, ordering costs **no throughput** (311 ms against 310 ms unordered) but **1,359 results of memory**, each delayed up to the 20 ms straggler; with a **64-item window**, it costs **half the throughput** (628 ms) because every straggler stalls all eight workers. Order costs memory or throughput, in proportion to your tail.

## Summary

- A per-item channel hand-off costs ~600 ns per stage (measured), capping thin pipelines at a few hundred thousand items per second. Batching by 128 cut it to 13–32 ns per item. Prefer fewer, fatter stages that move batches.
- A buffer cannot raise throughput above the slowest stage, but it can remove rendezvous overhead when that overhead *is* the slowest stage.
- Errors flow downstream naturally; stopping must flow upstream deliberately. The stage template: `defer close(out)`, `range` the input, every send in a `select` with `ctx.Done()`, return errors, run under `errgroup.WithContext`. Measured: the naive version strands its producer forever; the template leaves nothing running.
- Backpressure travels upstream through the channels; deep buffers delay it and hide the bottleneck. `len(ch)`/`cap(ch)` per boundary locates the bottleneck.
- Ordered fan-out costs unbounded memory (1,359 buffered results) or throughput (2× slower with a 64-item window) in proportion to tail latency. Partition by key when per-key order is enough.

## Further reading

- [Go Concurrency Patterns: Pipelines and cancellation](https://go.dev/blog/pipelines) — The Go Blog (article). The original stage patterns; read it now to see how much of it `errgroup` and `context` have since absorbed.
- [`golang.org/x/sync/errgroup`](https://pkg.go.dev/golang.org/x/sync/errgroup) — source (source). The first-error-cancels-the-rest logic is about 30 lines.
- [The LMAX Disruptor](https://lmax-exchange.github.io/disruptor/disruptor.html) — Martin Thompson et al. (paper, 2011). The extreme end of "the hand-off is the bottleneck": a ring buffer designed so that stages never block each other, and a useful contrast to channel-based pipelines.
