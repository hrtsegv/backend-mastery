---
title: "Channels and select"
description: What hchan actually is, the three paths a send can take, why a buffered channel is not asynchronous, what select costs and how it avoids deadlock, and when a channel is the wrong primitive.
---

# Channels and select

A service replaces a mutex-guarded counter with "a goroutine that owns the state and a channel in front of it", and the counter gets five times slower. A pipeline with a buffered channel of 1,000 is described in a design review as "asynchronous", and then a downstream slowdown turns into an out-of-memory kill. A `select` in a hot loop shows up in a CPU profile and nobody can say why it is expensive.

Channels are the most distinctive thing in Go and the most commonly misused. This chapter is the mechanism: what the data structure is, what each operation actually does, what each costs, and — the part that matters for design — what channels are good at and what they are not.

Chapter 5 established the scheduler. Channels are how goroutines hand work to each other *through* it, so the two chapters explain each other: the channel operation decides which goroutine becomes runnable, and the scheduler decides when it runs.

:::tip[Predict first]
Rank these by cost per operation, and guess the ratios: (a) send + receive on a buffered channel from a single goroutine, (b) an unbuffered ping-pong round trip between two goroutines, (c) `select` with two cases where one is ready, (d) `select` with a `default` on an empty channel, (e) incrementing a counter guarded by a 1-slot channel semaphore versus a `sync.Mutex`. Then: when a sender sends to a goroutine already blocked in a receive, where does the value get copied to?
:::

## What a channel is

`make(chan T, n)` allocates one `hchan` on the heap, with room for a ring buffer of `n` elements when `n > 0` (in the same allocation if `T` has no pointers, in a second one if it has). The structure (from `runtime/chan.go`, Go 1.26) is small and entirely unmagical:

| Field | Meaning |
|---|---|
| `qcount`, `dataqsiz` | elements currently buffered; buffer capacity |
| `buf` | pointer to the ring buffer (`nil` when unbuffered) |
| `sendx`, `recvx` | ring-buffer indices |
| `sendq`, `recvq` | linked lists of goroutines parked on send / on receive |
| `closed` | the closed flag |
| `lock` | a runtime mutex protecting **all** of the above |

Two consequences fall straight out of that table. First, **a channel is a lock plus a queue plus a wait list** — every operation that moves a value takes the lock, which is why the cost comparison at the end of this chapter goes the way it does. Second, a channel value is a *pointer* to this structure (Chapter 2: 8 bytes in a struct), which is why channels are copied cheaply and why a `nil` channel is a distinct, meaningful state.

**[Implementation detail]** `hchan`'s fields and the `mutex` are Go 1.26; the *semantics* below are **[Guaranteed]** by the language specification.

## The three paths of a send

`chansend` does one of three things, and knowing which one your code takes is most of channel performance reasoning.

**1. A receiver is already waiting.** The value is copied *directly from the sender's stack into the receiver's stack*, bypassing the buffer entirely, and the receiver is marked runnable. No buffer write, no second copy. The runtime's own comment on `sendDirect` is worth quoting because it connects three chapters:

> Sends and receives on unbuffered or empty-buffered channels are the only operations where one running goroutine writes to the stack of another running goroutine.

That violates the GC's assumption (Chapter 4) that a stack is written only by its own running goroutine, so the copy is done with an explicit write barrier rather than the usual `typedmemmove` path. The stacks are Chapter 3's; the barrier is Chapter 4's; the hand-off is this chapter's.

The wake-up uses `goready`, which calls `ready(gp, …, next: true)` — the woken goroutine goes into the P's **`runnext`** slot (Chapter 5). This is why a channel hand-off between two goroutines is fast and tends to stay on one P: the receiver is not queued behind everything else, it is the next thing that runs.

**2. There is buffer space.** The value is copied into the ring buffer, `sendx` advances, and the sender continues. One copy, one lock acquisition, no scheduling.

**3. Neither.** The sender is wrapped in a `sudog`, pushed onto `sendq`, and parked (`gopark`). It becomes runnable when a receiver takes its value.

Receives mirror this exactly: a waiting sender hands off directly; otherwise take from the buffer; otherwise park on `recvq`. One subtlety in path 1 for a *buffered* channel with a full buffer: the receiver takes the head of the buffer and the parked sender's value is copied into the tail, so FIFO order is preserved — the queue never reorders.

## A buffered channel is not asynchronous

This is the design error worth spending a paragraph on, because it survives code review by sounding right.

A buffer decouples sender and receiver **only while it has space**. The moment the consumer is slower than the producer for long enough to fill `n` slots, every send blocks — the system reverts to the unbuffered behaviour, at full speed, with no warning. A buffer does not add throughput; it absorbs *variance*. Its correct size is "enough to cover the jitter in consumer service time", which is Module 01's queueing material: if arrivals and service are matched on average, a small buffer smooths bursts; if service is slower on average, no finite buffer helps and the only questions are where the backpressure appears and how fast.

The failure mode when people reach for a large buffer to "fix" slowness is worse than blocking. A `chan T` of 100,000 elements is a 100,000-element live heap object (Chapter 4: it is scanned if `T` contains pointers, and it counts toward the GC goal), holding work the system has accepted but cannot do. Under a downstream slowdown you get memory growth and a queue of stale work instead of backpressure — the OOM kill from the opening paragraph. **Backpressure is a feature; a buffer is a tuning parameter for jitter.** [Module 10](../10-scalability/08-backpressure-and-flow-control.md) returns to this with load shedding.

## What channels cost

Measured on the module's machine (Windows 11, Go 1.26, i7-11850H, `GOMAXPROCS=16`), `benchstat` over `-count 6`:

```
BufferedSameGoroutine-16   50.45n ± 22%   (one send + one receive)
BufferedBatch-16           62.76µ ± 10%   (1024 sends + 1024 receives)
UnbufferedPingPong-16      713.4n ±  4%   (one round trip, two goroutines)
ProducerConsumer-16        81.69n ±  2%   (buffered send, separate consumer)
SelectTwoReady-16          116.5n ± 10%   (one send + a 2-case select receive)
SelectDefault-16           8.654n ± 24%   (non-blocking poll, empty channel)
CounterChannel-16          60.48n ±  5%
CounterMutex-16            18.86n ± 11%
CounterAtomic-16           12.06n ± 18%
```

Reading these, in the order they should change your mind:

- **A channel operation with no hand-off is ~25 ns.** `BufferedSameGoroutine` is two operations at 50 ns; `BufferedBatch` is 2,048 operations at 62.8 µs, i.e. 30.6 ns each. That is the lock plus a copy — comparable to an uncontended mutex, not to an atomic. **[Approximation]**
- **A hand-off is ~350 ns.** The unbuffered round trip is 713 ns for two goroutine switches, matching Module 01's latency ladder (349 ns per switch) almost exactly. This is the number to carry: *the channel is cheap; parking one goroutine and waking another is not.* A pipeline of five unbuffered stages costs microseconds per item in scheduling alone.
- **`select` costs about 65 ns more than a plain receive.** 116 ns for a send plus a two-case select, against 50 ns for a send plus a plain receive. The next section says where that goes.
- **`select` with `default` is ~9 ns** — three times cheaper than a real channel operation, because the compiler rewrites a one-case-plus-default `select` into `selectnbrecv`/`selectnbsend`, which take a lock-free fast path and return immediately when the channel is not ready.
- **A channel as a mutex costs 3.2× a mutex and 5× an atomic.** If the shared state is a counter, use an atomic; if it is a small struct, use a mutex. "Share memory by communicating" is advice about *ownership and design*, not a claim that channels are fast.

## How `select` works

`selectgo` receives the cases and does three things that explain both its cost and its guarantees.

**It shuffles a poll order.** Before examining anything, it builds `pollorder` — a Fisher–Yates shuffle of the case indices using `cheaprandn`. This is why **[Guaranteed]** a `select` with several ready cases chooses *uniformly at random*. That guarantee is deliberate: it prevents a busy channel in an earlier case from starving a later one, the same starvation concern as Chapter 5's 61st-tick rule. It is also why you cannot express priority with `select` directly; the idiom is a nested `select` with a `default`.

**It sorts a lock order.** `lockorder` is built by heap-sorting the cases by channel address (`sortkey()`), and `selectgo` acquires every involved channel's lock in that order. This is textbook lock-ordering deadlock avoidance ([Module 05's Chapter 7](../05-go-concurrency/07-deadlocks-livelocks-starvation.md) applies it to your own locks): two `select` statements over the same two channels in opposite source order would deadlock if each locked in its own order. Sorting by address gives every goroutine the same order.

**It parks on every case at once.** If no case is ready, the goroutine enqueues a `sudog` on *each* channel's wait queue, parks once, and on wake-up dequeues itself from all the others. So a `select` over `k` channels does O(`k`) locking and O(`k`) queue work — the 65 ns above, and the reason a `select` over dozens of channels in a hot loop is a real cost rather than a rounding error.

## Closed and nil channels

The semantics are all **[Guaranteed]**, and the table is worth memorizing because half of Go's concurrency idioms are consequences of it.

| Operation | nil channel | closed channel |
|---|---|---|
| send | blocks forever | **panics** |
| receive | blocks forever | returns zero value immediately, `ok == false` |
| close | panics | **panics** |
| `len` / `cap` | 0 | unchanged |

Three idioms follow directly:

- **Close means "no more values", broadcast to everyone.** A closed channel makes every current and future receive return immediately, which is exactly a one-shot broadcast — the basis of `done` channels and of `context.Done()` (Chapter 10).
- **Only the sender closes, and only when there is one sender.** Because closing twice panics and sending on a closed channel panics, close is a *sender-side* operation. With multiple senders, coordinate with a `sync.WaitGroup` and let the last one close, or use a separate cancellation channel. A "closed channel" panic in production is almost always this rule broken.
- **Setting a channel variable to `nil` disables a `select` case**, since a nil case can never be ready. This is the standard way to drain two channels and stop watching one when it closes — without it you would spin on the closed channel forever.

## When a channel is the wrong primitive

An opinionated list, with the reason rather than the rule:

| Use | Verdict |
|---|---|
| Transferring ownership of work between goroutines | **Right tool.** This is what the direct hand-off is for. |
| Signalling completion or cancellation | **Right tool.** Close-as-broadcast has no cheaper equivalent. |
| Bounding concurrency (buffered channel as a semaphore) | **Reasonable.** Costs ~60 ns per acquire/release; fine unless it is the hot path. |
| Protecting shared state | **Wrong tool.** 3–5× a mutex or atomic, and harder to reason about. |
| A counter or a flag | **Wrong tool.** Use `sync/atomic` (Chapter 8). |
| A fan-out pipeline of many tiny stages | **Suspect.** ~350 ns of scheduling per stage per item dominates small work; batch instead. |
| An unbounded work queue | **Wrong tool, dangerous.** A large buffer replaces backpressure with memory growth. |

The generalization: use a channel where the *semantics* you want are hand-off, ownership transfer, or broadcast. Do not use one where the semantics you want are mutual exclusion — you will pay for a scheduler-aware queue to get something `sync.Mutex` does in 19 ns.

## Experiment

The claim under test: *the channel is cheap; the hand-off is not.*

```bash
cd projects/labs
go test -run '^$' -bench . -benchmem -count 6 ./04-go-runtime/chanlab/ > /tmp/chan.txt
benchstat /tmp/chan.txt
```

Predict, then measure:

1. Change `BenchmarkProducerConsumer`'s buffer from 128 to 1 and then to 4096. Where does the time stop improving, and what does that tell you about what the buffer is actually buying?
2. Add a `select` with 8 ready cases and one with 64. Is the cost linear in the number of cases? Does that match the `selectgo` description above?
3. Run `BenchmarkUnbufferedPingPong` with `GOMAXPROCS=1`. Does the round trip get faster or slower, and why? (Think about `runnext` and about cross-core wake-ups.)
4. Build a version of `CounterChannel` where the state is a 64-byte struct rather than an `int64`, and compare with a mutex-guarded version at the same size. At what point, if ever, does the channel version stop losing?

## Exercises

1. **Diagnose this code.** What is wrong, what is the symptom in production, and what is the fix?

   ```go
   func fanIn(sources []<-chan Item) <-chan Item {
       out := make(chan Item, 100000)
       for _, src := range sources {
           go func(c <-chan Item) {
               for it := range c {
                   out <- it
               }
               close(out)
           }(src)
       }
       return out
   }
   ```

2. **Design.** You need a worker pool of 32 goroutines processing jobs from an HTTP handler, where a job that cannot be accepted within 50 ms should be rejected with 503 rather than queued. Write the channel structure and say precisely where the backpressure appears. Then say what you would measure to size the buffer.
3. **Reasoning.** Explain why a `select` with two ready cases must choose randomly, and construct a concrete starvation scenario that would occur if it chose the first ready case in source order.
4. **Reading.** In `runtime/chan.go`, read `chansend` and find the fast path that runs *before* the lock is acquired. What exactly does it check, why is it safe to check without the lock, and what does it buy?
5. **Estimation.** A pipeline has 6 stages connected by unbuffered channels, processing 50,000 items per second. Estimate the CPU-seconds per second spent purely on goroutine hand-offs, and decide whether batching 100 items per hand-off is worth the added latency.

## Common misconceptions

- **"Channels are lock-free."** `hchan` contains a `mutex` that protects every field. Channel operations are a lock plus a copy plus, sometimes, a scheduler operation. The one exception is the quick look a non-blocking `select` takes first: if the channel isn't ready, it gives up without the lock.
- **"A buffered channel makes the send asynchronous."** It does until the buffer fills, at which point the behaviour changes abruptly to blocking. A buffer absorbs jitter; it does not add throughput.
- **"Share memory by communicating means never use a mutex."** The proverb is about ownership. Measured here: a channel-guarded counter is 3.2× a mutex and 5× an atomic. The standard library uses mutexes extensively.
- **"`select` picks the first ready case."** It shuffles a poll order and picks uniformly at random among ready cases — guaranteed, and load-bearing for starvation avoidance.
- **"Closing a channel frees it."** Close is a state change that wakes receivers. The `hchan` and its buffer are freed by the GC when unreachable, like anything else (Chapter 4).
- **"Receiving from a closed channel blocks."** It returns the zero value immediately with `ok == false` — which is exactly what makes close a broadcast.

## Interview perspective

Common questions and what a strong answer contains: "what happens when you send on a channel?" (the three paths, with the direct stack-to-stack hand-off named); "unbuffered versus buffered?" (synchronization point versus jitter absorption, plus the failure mode of a large buffer); "how does `select` avoid deadlock?" (address-sorted lock order) and "why is it random?" (starvation avoidance, and it is a specification guarantee); "when would you use a mutex instead of a channel?" (protecting state, with the cost ratio). Candidates who can say *why* sending on a closed channel panics but receiving does not — one is undefined, the other has an obvious correct answer — are demonstrating that they think about API design, not just recall.

## Solution to the prediction

Measured order, cheapest first: (d) `select` with `default` **8.7 ns**, because the compiler rewrites it to a non-blocking `selectnbrecv` that returns without locking; (a) buffered send + receive **50 ns**, about 25 ns per operation — a lock and a copy; (e) channel-as-mutex counter **60 ns**, against **19 ns** for `sync.Mutex` and **12 ns** for an atomic, so 3.2× and 5×; (c) send plus a two-case `select` **116 ns**, i.e. ~65 ns for the `select` machinery over a plain receive; (b) unbuffered round trip **713 ns**, two goroutine hand-offs at ~350 ns each. When a sender sends to a goroutine already blocked in a receive, the value is copied **directly from the sender's stack to the receiver's stack**, skipping the buffer — the only case in Go where one running goroutine writes another's stack, which is why it needs an explicit write barrier.

## Summary

- A channel is an `hchan`: a mutex, a ring buffer, two wait queues, and a closed flag. Every operation that moves a value takes the mutex.
- A send takes one of three paths: direct stack-to-stack hand-off to a waiting receiver (then `goready` → `runnext`), a buffer write, or parking on `sendq`.
- Measured: ~25 ns per channel operation without a hand-off, ~350 ns per goroutine hand-off, ~65 ns extra for `select`, ~9 ns for `select` with `default`. A channel-guarded counter is 3.2× a mutex and 5× an atomic.
- A buffer absorbs jitter, it does not make sends asynchronous; sizing it large to hide a slow consumer converts backpressure into memory growth.
- `select` shuffles its poll order (random choice is a guarantee, for starvation avoidance) and sorts its lock order by channel address (deadlock avoidance), at O(k) cost per statement.
- Closed: receive returns zero immediately (broadcast), send panics, close panics — so only a sender closes. A `nil` channel blocks forever, which is the idiom for disabling a `select` case.

## Further reading

- [The Go Memory Model](https://go.dev/ref/mem) — go.dev (specification). The happens-before edges that channel operations create; Chapter 8 builds on it directly.
- [`runtime/chan.go` and `runtime/select.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/chan.go) — the Go source (source). `chansend`, `send`/`sendDirect`, and `selectgo`; about 1,600 readable lines that contain everything in this chapter.
- [Go Concurrency Patterns: Pipelines and cancellation](https://go.dev/blog/pipelines) — The Go Blog (article). The canonical patterns; read it now for the shapes, and revisit after Chapter 10 for how `context` replaced half of it.
