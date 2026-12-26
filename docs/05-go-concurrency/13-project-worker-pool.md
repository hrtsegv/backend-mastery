---
title: "Project P1.4 · Worker pool and pipeline"
sidebar_label: "Project: Worker pool and pipeline"
description: Build a bounded worker pool with backpressure, rejection, a panic policy, and a bounded graceful shutdown, plus a small generic pipeline library with batching and ordered fan-out — and reproduce this module's measurements with your own code.
---

# Project P1.4 · Worker pool and pipeline

**Module:** 05 · Go Concurrency · **Level:** 1 · **Builds on:** — · **Code:** `projects/workerpool/`

## Why are we building this?

Every chapter of this module measured something with a lab written for the purpose. This project asks you to build the two components those labs kept reaching for — a bounded worker pool and a pipeline — as a library you would be willing to put in a production service, and then to reproduce the module's numbers with it.

Reading about bounded concurrency is not enough, because the hard parts are not the happy path. They are the edges: a `Submit` racing with `Shutdown` (and a send on a closed channel), a cancelled caller whose job is already queued, a panic in a job, a stage that fails while upstream is blocked on a send, a straggler holding an ordered window closed, a shutdown budget that runs out with work still queued. Each of those is a chapter of this module, and each is a test you will write.

## What concepts does it teach?

- **Ownership (Chapter 1)** — every goroutine the library starts is stopped and waited for by the library; the tests prove it with a leak check.
- **Cancellation (Chapter 2)** — `Submit` and every stage honour a context; a cancelled caller neither blocks nor leaks.
- **Bounded concurrency and backpressure (Chapter 3)** — the pool's worker count and queue are the bound; `Submit` blocks, `TrySubmit` rejects.
- **Pipelines (Chapter 4)** — the stage template, first-error cancellation, batching, and ordered fan-out with a bounded reorder window.
- **Structured concurrency (Chapter 11)** — the pipeline is one scope: `Wait` returns only after every stage has stopped, with the first error.
- **Graceful shutdown (Chapter 10)** — stop accepting, drain, bound the time, and report what was abandoned instead of losing it silently.
- **Testing concurrent code (Chapter 12)** — `synctest` for timers, test seams for the dangerous interleavings, leak checks, `-race` stress.

## What are we deliberately NOT implementing?

- **Durability.** Queued jobs live in memory and are lost when the process dies. That is Module 14's durable job queue ([P2.7](../14-messaging/14-project-job-queue.md)); here, the pool's job is to *report* what it abandons.
- **Priorities and fairness across tenants.** One FIFO queue. Weighted fair queuing is a [Module 10](../10-scalability/10-admission-control.md) extension.
- **Adaptive concurrency.** The worker count is fixed at construction. Adjusting it from observed latency ([Module 10](../10-scalability/10-admission-control.md)) is an extension.
- **Retries.** A failed job is reported, not retried. Retry policy belongs to the caller ([Module 17](../17-reliability/04-timeouts-across-the-graph.md#the-repair-starts-at-the-user)).
- **Distribution.** One process. Distributing work across machines is Modules 13–14.

## What assumptions are we making?

- **Jobs honour their context.** A job that ignores cancellation can hold a worker, and a shutdown, until it finishes on its own (Chapter 2). The pool can bound how long it *waits*; it cannot stop a deaf job.
- **Jobs are independent.** No job waits on another job in the same pool — a job that submits to its own pool and waits for the result can deadlock the pool when every worker does it (Chapter 7's hold-and-wait, with worker slots as the resource).
- **Per-job work is much larger than a channel hand-off** (~350 ns, Module 04) for the pool. For the pipeline, it is not — which is why batching is part of the specification.

## What would break at larger scale?

- **Per-item hand-offs.** At a few hundred thousand items per second the channel operations dominate (Chapter 4 measured ~600 ns per stage per item); batching is mandatory, not optional.
- **One queue, one lock.** Every `Submit` and every worker's receive touch the same channel. At high rates and many cores, that is contention (Module 04, Chapter 7); sharding into per-worker queues with work stealing is the fix — and is what the Go scheduler itself does with Ps.
- **Ordered fan-out under long tails.** The reorder window's memory or the throughput loss (Chapter 4: 2× slower with a 64-item window and 20 ms stragglers) grows with tail latency.
- **In-memory backlog at shutdown.** Anything queued beyond what the budget can drain is abandoned on every deploy. Above a few seconds of backlog, the queue belongs in a broker.

## How could we evolve it?

- Per-worker queues with work stealing (Module 04's scheduler, applied to your own code).
- Adaptive worker count from latency (Module 10's concurrency limits).
- A durable backend for the queue ([P2.7](../14-messaging/14-project-job-queue.md), Module 14).
- Instrumentation — queue depth, wait time, run time, rejections — once [Module 15](../15-observability/11-project-instrumentation-pass.md) is reached.
- Per-key ordering by partitioning (Chapter 4), so ordered pipelines need no reorder window.

---

## Specification

### Interface

```go
// Package workerpool provides a bounded worker pool and a small library of
// pipeline stages built on the same principles.
package workerpool

var (
    ErrClosed = errors.New("workerpool: closed")
    ErrFull   = errors.New("workerpool: queue full")
)

type PanicPolicy int

const (
    PanicCrash   PanicPolicy = iota // let a panic in a job crash the process (the default)
    PanicAsError                    // recover it and report it as the job's error, with the stack
)

type Config struct {
    Workers  int           // concurrent jobs; required, > 0
    Queue    int           // jobs waiting beyond the running ones; 0 = hand off directly
    OnError  func(error)   // called for every failed job (from the worker goroutine)
    Panics   PanicPolicy
}

type Pool struct { /* ... */ }

func New(cfg Config) *Pool

// Submit enqueues job, blocking while the queue is full. It returns ctx.Err()
// if ctx ends first, and ErrClosed if the pool is shutting down. It never
// panics, including when racing with Shutdown.
func (p *Pool) Submit(ctx context.Context, job func(context.Context) error) error

// TrySubmit enqueues job only if there is room now; otherwise it returns ErrFull
// (or ErrClosed).
func (p *Pool) TrySubmit(job func(context.Context) error) error

// Shutdown stops accepting jobs, lets queued and running jobs finish, and
// returns when all workers have exited or ctx ends. On ctx expiry it cancels
// running jobs' contexts, waits for the workers to return, and reports how
// many queued jobs were abandoned without running.
func (p *Pool) Shutdown(ctx context.Context) (abandoned int, err error)

func (p *Pool) Stats() Stats // Submitted, Rejected, Completed, Failed, Panicked, Running, Queued

// ---- pipeline ----

type Pipeline struct { /* an errgroup and its context */ }

func NewPipeline(ctx context.Context) (*Pipeline, context.Context)

// Source runs gen in the pipeline; gen emits items until it returns.
func Source[T any](p *Pipeline, gen func(ctx context.Context, emit func(T) error) error) <-chan T

type MapOptions struct {
    Workers int  // fan-out; default 1
    Ordered bool // preserve input order
    Window  int  // ordered only: max items in flight ahead of the oldest unemitted one
    Buffer  int  // output channel buffer; default 0
}

func Map[In, Out any](p *Pipeline, in <-chan In, opt MapOptions,
    f func(context.Context, In) (Out, error)) <-chan Out

// Batch groups items into slices of at most size, flushing a partial batch
// after maxWait since its first item arrived.
func Batch[T any](p *Pipeline, in <-chan T, size int, maxWait time.Duration) <-chan []T

func Sink[T any](p *Pipeline, in <-chan T, f func(context.Context, T) error)

// Wait returns when every stage has stopped: nil, or the first error.
func (p *Pipeline) Wait() error
```

Two design decisions to notice. `Shutdown` *returns* the abandoned count instead of logging it: the caller decides whether abandoned work is an incident (Chapter 10). And the pipeline API makes it impossible to start a stage outside a `Pipeline`, which makes the whole pipeline one structured scope (Chapter 11) by construction.

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| At most `Workers` jobs run at once | any submission pattern | `TestPoolConcurrencyBound` |
| `Submit` blocks when the queue is full, and returns `ctx.Err()` promptly when its context ends while blocked | saturated pool | `TestSubmitBackpressure`, `TestSubmitRespectsContext` |
| A `Submit` cancelled while blocked does not enqueue its job | cancel during wait | `TestCancelledSubmitNotRun` |
| `TrySubmit` never blocks; returns `ErrFull` when full | saturated pool | `TestTrySubmitRejects` |
| `Submit`/`TrySubmit` racing with `Shutdown` return `ErrClosed` or succeed — never panic | concurrent Submit and Shutdown, stress | `TestSubmitShutdownRace` (`-race -count=200`) |
| `Shutdown` runs every job accepted before it began, within its context | normal shutdown | `TestShutdownDrains` |
| On `Shutdown` deadline: running jobs' contexts are cancelled, workers exit, abandoned count is exact | backlog larger than budget | `TestShutdownDeadlineReportsAbandoned` |
| A panicking job crashes (`PanicCrash`) or becomes a `Failed` error carrying the stack (`PanicAsError`) | both policies | `TestPanicPolicy` (crash case in a child process) |
| No goroutine outlives `Shutdown` / `Wait` | every test | leak check in `TestMain` |
| The first stage error cancels every stage; `Wait` returns it after all stages stop | a middle stage fails with upstream blocked | `TestPipelineErrorStopsEveryStage` |
| Ordered `Map` emits in input order, with at most `Window` items in flight | random per-item latency | `TestOrderedMapOrder`, `TestOrderedWindowBound` |
| `Batch` flushes at `size`, or `maxWait` after the first item of a partial batch | slow trickle and bursts | `TestBatchFlush` (with `synctest`) |

### Non-goals

Durability, priorities, retries, dynamic resizing, distribution.

## Design

**The pool's core.** A job channel of capacity `Queue`, `Workers` goroutines ranging over it, a `sync.WaitGroup` for the workers, and a context that `Shutdown` cancels when its deadline passes. Workers run each job with a context derived from that one. The whole design is Chapter 3's worker pool plus Chapter 1's `Close` shape — until you meet the first hard part.

**The hard part: `Submit` racing with `Shutdown`.** `Shutdown` must stop new submissions and let workers drain. The obvious implementation — `close(jobs)` — makes any concurrent `Submit` panic with "send on closed channel" (Module 04, Chapter 6). A `closed` flag checked before the send has a check-then-act race (Chapter 8): the flag is false, `Shutdown` closes the channel, the send panics. Two correct designs:

- **Never close the job channel.** `Shutdown` closes a separate `quit` channel; `Submit` selects on `jobs <- job`, `<-quit`, and `<-ctx.Done()`; workers select on `jobs` and `quit` and drain what is left before exiting. Simple and panic-free — but "drain what is left" needs care, because a `Submit` may still win the `select` just after `quit` closes. Decide whether that job is accepted (and must run) or rejected, and make the answer deterministic.
- **Close under a lock with a submitter count.** `Submit` takes a read lock (or increments a counter) around its send; `Shutdown` takes the write lock, sets `closed`, and only then closes the channel. The send can block while holding the read lock, so this design must not let a blocked `Submit` stop `Shutdown` from proceeding — which is Chapter 6's "never hold a lock across a wait", in a new form.

Build the first; understand why the second is harder. `TestSubmitShutdownRace` is the test that separates the designs that work from the ones that work on your laptop.

**Shutdown with a budget.** Two phases inside one context: (1) stop accepting and let workers drain; (2) if the context ends first, cancel the jobs' base context so running jobs stop (they honour it — an assumption), wait for workers to return, and count what is still queued as abandoned. `Shutdown` must still return promptly if a job ignores cancellation: waiting for the workers is bounded by the caller's context too, and the goroutines it cannot stop are the one leak you report instead of hiding.

**The pipeline.** `NewPipeline` is `errgroup.WithContext`. Every stage function (`Source`, `Map`, `Batch`, `Sink`) starts its goroutines with the group's `Go`, uses Chapter 4's stage template — `defer close(out)`, `range` the input, every send in a `select` with `ctx.Done()` — and returns its errors. That is the entire error-propagation design, and it is why the stage functions take a `*Pipeline` rather than a context.

**Ordered `Map`.** Fan out to `Workers` goroutines; tag each item with a sequence number; a collector goroutine keeps a map (or ring buffer) of finished results and emits in order. A semaphore of size `Window`, acquired before dispatching item *i* and released when *i* is emitted, bounds memory — and is exactly what makes a straggler stall the whole stage (Chapter 4's measurement). Implement both unordered and ordered paths and keep the unordered one free of any reorder overhead.

**`Batch`.** A loop over a `select` on the input and a timer that starts when the first item of a partial batch arrives. Chapter 9 matters here: use the timer's `Reset`/`Stop` semantics of Go 1.23+ (no drain idiom), and test it with `synctest` so an hour of trickling input runs in milliseconds.

## Build guide

**Milestone 1 — the bounded pool.** `New`, `Submit`, workers, `Shutdown` without a deadline. *Test:* `TestPoolConcurrencyBound` (count running jobs with an atomic high-water mark), `TestShutdownDrains`, a leak check.

**Milestone 2 — backpressure and rejection.** Blocking `Submit` with context, `TrySubmit`. *Test:* the backpressure, context, and rejection tests. The subtle one is `TestCancelledSubmitNotRun`: if `Submit` returns `ctx.Err()`, the job must not run later.

**Milestone 3 — the Submit/Shutdown race.** *Test:* many goroutines submitting in a loop while another calls `Shutdown`; assert no panic, every accepted job ran, every rejected job returned `ErrClosed`. Run under `-race -count=200 -cpu=1,4,16` (Chapter 12). Expect your first version to fail — rarely.

**Milestone 4 — the shutdown budget and the panic policy.** Deadline handling, abandoned count, `PanicAsError` with `runtime.Stack`. *Test:* the deadline test with a known backlog; the panic test, where the `PanicCrash` case runs in a child process (the lab technique from Chapters 7 and 11).

**Milestone 5 — the pipeline.** `NewPipeline`, `Source`, unordered `Map`, `Sink`, `Wait`. *Test:* `TestPipelineErrorStopsEveryStage` — a three-stage pipeline whose middle stage fails while the source is blocked on a send; assert `Wait` returns the error and no goroutine remains. This is Chapter 4's naive-versus-errgroup experiment, as a regression test.

**Milestone 6 — ordered `Map` and `Batch`.** *Test:* order preserved under random per-item latency; window never exceeded (instrument the collector's buffer size); `Batch` flushes by size and by time under `synctest`.

**Milestone 7 — measurement.** Below.

## Testing

- Every guarantees-table row, by its named test.
- **Leak check in `TestMain`** for the whole package: `goleak.VerifyTestMain`, or the stack-matching helper from Chapter 12's lab (not a before/after goroutine count — Chapter 12 measured why).
- **Chaos test.** 32 goroutines for 2 seconds: submitting jobs with random durations, random failures (~5%), random panics under `PanicAsError` (~1%), random caller cancellations; `Shutdown` with a random budget partway through. Assert: concurrency bound never exceeded; `Submitted = Completed + Failed + Panicked + Rejected-after-accept + Abandoned` exactly; no leaks; no panics escaping. Under `-race`, `-count=50`, and `-cpu=1,4,16`.
- **A seam for the dangerous interleaving.** Add a test hook between `Submit`'s "is the pool open?" decision and its send, and use it to force a `Shutdown` into that gap deterministically (Chapter 12). If your design has no such gap, the test documents that.

## Measurement

In `projects/workerpool/REPORT.md`, with the machine and clock regime stated (Module 04, Chapter 11):

1. **The bound sweep.** Put your pool in front of a simulated downstream of capacity 50 and service time 2 ms, sweep `Workers` from 5 to 5,000, and plot throughput. Predict the knee with Little's Law first; compare with Chapter 3's sweep.
2. **Memory under a burst.** 50,000 jobs each holding 16 KiB, submitted all at once: peak heap with your pool against a goroutine per job (Chapter 3 measured 763 MiB against ~47 MiB).
3. **Pipeline overhead.** Per-item cost of a 4-stage pipeline with trivial work, unbatched and with `Batch(128)` in front. Compare with Chapter 4's 600 ns per stage per item and 13–32 ns batched.
4. **Order under stragglers.** 20,000 items, 8 workers, 50 µs per item, a 20 ms straggler every 1,000: unordered, ordered with an unbounded window, ordered with windows of 64 and 1,024. Report time and peak buffer.
5. **Shutdown.** With a backlog of *N* jobs at 25 ms each and a budget of 1 s, the time to shut down and the abandoned count, for *N* = 10, 40, 100. Predict the abandoned count from the numbers before running.

## Definition of done

- [ ] Interface implemented; every guarantees-table row verified by its named test
- [ ] Chaos test passing under `-race` with `-count=50` and `-cpu=1,4,16`
- [ ] Leak check in `TestMain`, stack-based
- [ ] `go vet` clean (including `copylocks` and `waitgroup`); `go test -race ./...` clean
- [ ] `REPORT.md` with the five measurements and a prediction beside each
- [ ] `DESIGN.md`: the Submit/Shutdown design and the race it prevents; the shutdown budget; the panic policy and when to choose each; why the pipeline API takes a `*Pipeline`; what is not guaranteed for jobs that ignore cancellation
- [ ] Instrumented (once Module 15 is reached)

## Extensions

- Per-worker queues with work stealing; measure contention against the single channel at 16 cores with the mutex profile.
- An adaptive worker count that follows the downstream's latency (Module 10).
- `Map` with per-key partitioning, so ordered processing per key needs no reorder window (Chapter 4).
- Replace the in-memory queue with P2.7's durable queue behind the same `Submit` interface, and make "abandoned" mean "left in the broker".
- A leak-checking test helper for users of your library, built on the Go 1.26 goroutine leak profile where available.

## Interview perspective

"Implement a worker pool" is one of the most common Go coding exercises, and most answers stop at "N goroutines ranging over a channel". Having built this, you can answer the follow-ups that actually matter: what happens when `Submit` races with shutdown (and why closing the job channel panics), how you bound shutdown and what you do with abandoned work, what your panic policy is and why, how an error in one pipeline stage stops the others, and what ordering costs under stragglers — each with the test that proves it and a number from your report.
