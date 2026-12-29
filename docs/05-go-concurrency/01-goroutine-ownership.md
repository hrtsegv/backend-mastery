---
title: "Every goroutine needs an owner"
description: The four questions to answer for every goroutine, the eight shapes a leak takes, what a leak actually retains, and how to find leaks — including Go 1.26's reachability-based leak profile and the two shapes it cannot see.
---

# Every goroutine needs an owner

A service's memory grows by about 40 MB a day. It is restarted weekly by a deploy, so nobody notices until a quiet holiday week without deploys ends in an OOM kill. The goroutine count, which nobody was graphing, had been climbing by a few thousand a day: a "fetch with timeout" helper abandoned its worker goroutine every time the timeout won, and each abandoned worker was still holding the response buffer it had been about to send.

Nothing about that code looked wrong. It compiled, it passed its tests, `-race` was clean, and it returned the right answer every time. **A goroutine leak is not a bug the toolchain looks for, because `go f()` asks nothing of you.** This chapter is about the discipline that replaces the missing check: every goroutine has an owner who can answer four questions about it. Along the way you will measure what leaks cost, and find out exactly which leaks Go 1.26's new leak detector can and cannot see.

Module 04 gave you the mechanisms — what a goroutine costs (Chapter 3), how it is scheduled (Chapter 5), how channels block and wake it (Chapter 6). This module is about programs built from them.

:::tip[Predict first]
Here are eight ways to leak a goroutine: (1) a worker sends its result on an unbuffered channel after the caller has timed out and stopped listening; (2) a goroutine receives from a channel nobody ever sends on; (3) `for range ch` over a channel the producer never closes; (4) a `for { select { case <-jobs: } }` loop with no cancellation case; (5) a goroutine blocked in `mu.Lock()` on a mutex that an early `return` never unlocked; (6) a goroutine in `wg.Wait()` whose second `Done` is on an error path that did not run; (7) a goroutine receiving from a channel stored in a package-level variable; (8) a `for range ticker.C` loop over a ticker nobody stops.

Go 1.26 ships an experimental profile that finds leaked goroutines automatically. **Which of the eight can it find?** And: 10,000 leaked goroutines each closing over a 64 KiB buffer — how much memory is that?
:::

## Baseline

Concurrency is structuring a program as independently executing pieces; parallelism is executing more than one of them at the same instant. Go gives you cheap concurrency (a goroutine starts with a stack of 2 KiB on Linux, 8 KiB on Windows — Module 04, Chapter 3) and gets parallelism from `GOMAXPROCS` Ps (Chapter 5). You already know that. The part that is not obvious is what the `go` statement *doesn't* give you.

## What `go` does not give you

`go f()` starts a goroutine and returns nothing. There is no handle, no ID you are meant to use, no way to wait for it, no way to stop it, no way to learn whether it panicked or finished. **[Guaranteed]** — by omission: the language specification defines the `go` statement and says nothing about joining or cancelling the result.

Compare what you get from a thread in most runtimes (a handle you join), a Rust `std::thread::spawn` (a `JoinHandle`), or a Kotlin coroutine (a `Job` that belongs to a scope and is cancelled with it). Go's designers chose the minimum deliberately — a **trade-off** in the taxonomy, not an oversight — so that goroutines stay cheap and so that the synchronization you need is expressed explicitly with the tools you choose. The cost of that choice is that lifecycle management is *entirely your code's responsibility*, and code that does not manage it compiles and runs perfectly well until it doesn't.

So ownership has to be a convention. The convention is four questions, and a goroutine whose four answers you cannot give is a leak waiting for a trigger:

1. **Who starts it?** Which function, under what condition, how many times per request or per second?
2. **Who stops it?** What event makes it return — a channel close, a `ctx.Done()`, the end of its input? What guarantees that event happens?
3. **Who waits for it?** Which code blocks until it has actually exited — a `WaitGroup`, an `errgroup`, a `done` channel? If nobody waits, what stops the program from exiting (or the request from completing) while it is still running?
4. **What does it hold, and what happens to that on cancellation?** Connections, file handles, locks, buffers, semaphore slots. A goroutine that stops but does not release is still a leak — of the resource instead of the goroutine.

Most production goroutine bugs are a missing answer to question 2 or 3. Most production *outages* from goroutines are question 4: the goroutine itself costs a few KiB, but it is holding the last connection in the pool.

## The goroutine-per-request model, and its implicit bound

`net/http` is the model everyone copies. Its accept loop does exactly one thing per connection (Go 1.26 `net/http/server.go`):

```go
go c.serve(connCtx)
```

One goroutine per connection, and — for HTTP/1.1 — requests on that connection handled serially inside it. This is why Go servers are written as straight-line blocking code: the scheduler (Chapter 5 of Module 04) turns every blocking read into a parked goroutine rather than a blocked thread.

Answer the four questions for `c.serve`: `Serve` starts it; the connection closing (or `Shutdown` — Chapter 10) stops it; `Shutdown` waits for it; it holds a connection and the request's resources. All four answered — **by the library**.

What the library does *not* answer is how many. `net/http.Server` has no limit on concurrent connections: there is no such field in Go 1.26. (`golang.org/x/net/netutil.LimitListener` adds one around the listener.) The number of goroutines is bounded only by how many connections the kernel will accept (Module 02, Chapter 5's backlog and `RLIMIT_NOFILE`). Module 03 showed what the timeouts on those connections should be; Chapter 3 of this module is about bounding the work they fan out into. The point here: even the canonical example has one of its four answers ("how many?") delegated to something else, and you should know what that something is.

## Eight ways to leak

`projects/labs/05-go-concurrency/leaklab` produces each shape from the prediction 1,000 times:

```
baseline 1 goroutines; after 8 x 1000 leak shapes: 8001
```

Every one of them compiled, ran, and returned normally. The table is the diagnosis and the fix for each; the pattern across them is more useful than any row:

| # | Shape | Which question is unanswered | Fix |
|---|---|---|---|
| 1 | Worker sends to an unbuffered channel after the caller timed out | Who stops it — the send can never complete | Buffer the result channel to the number of senders, so the send always completes |
| 2 | Receive from a channel nobody sends on | Who stops it | Receive in a `select` with `ctx.Done()`; or restructure so the sender owns the lifetime |
| 3 | `for range ch`, producer never closes | Who stops it — `range` ends only on close | The producer closes, on every path: `defer close(ch)` |
| 4 | `for { select { case <-jobs: } }` with no done case | Who stops it | Add `case <-ctx.Done(): return` |
| 5 | Blocked in `mu.Lock()`; an early return skipped `Unlock` | Who stops it — and what does it hold | `mu.Lock(); defer mu.Unlock()` — always, unless you have measured that `defer` matters (it does not, since Go 1.14) |
| 6 | Blocked in `wg.Wait()`; a `Done` was on an error path | Who waits — the waiter itself became the leak | `defer wg.Done()` at the top; better, `wg.Go(f)` (Go 1.25), which cannot miss it |
| 7 | Receiving from a channel held by a package variable | Who stops it | Same as 2 — and see the detection section for why this one is worse |
| 8 | `for range ticker.C` over a ticker nobody stops | Who stops it — tickers never close their channel | `select` on `ctx.Done()` alongside the ticker; `defer t.Stop()` |

The fix for shape 1 deserves its own paragraph, because it is the most common leak in Go and the fix looks like a hack but is the correct design:

```go
func fetch(ctx context.Context) (int, error) {
    res := make(chan int, 1)   // capacity 1: the worker's send always completes
    go func() { res <- slowCall() }()
    select {
    case v := <-res:
        return v, nil
    case <-ctx.Done():
        return 0, ctx.Err()     // the worker still finishes, sends into the buffer, and exits
    }
}
```

The worker's lifetime is now bounded by `slowCall`, not by whether anyone listens. The buffered value is garbage-collected with the channel. For *N* workers racing ("first response wins"), the buffer must be *N*. This does not stop `slowCall` from running to completion — if that matters, `slowCall` must take the `ctx` too, which is Chapter 2's subject.

## What a leak costs

The goroutine is the cheap part. `leaklab` leaks 10,000 goroutines that each close over a 64 KiB buffer — a stand-in for the response body, request struct, or decoded payload a real worker holds:

```
cost of 10000 leaked goroutines, each holding a 64 KiB buffer:
  stacks in use  +  19.2 MiB  (2.0 KiB each)
  heap in use    + 632.0 MiB  (retained by the goroutines, not collectable)
```

(Linux, Go 1.26.6.) The stacks are the 2 KiB every goroutine starts with, exactly; these goroutines never needed more, and a real one that has made a few calls holds 4 or 8. The heap is the real cost: **a blocked goroutine's stack is a GC root** (Module 04, Chapter 4), so everything reachable from it is live forever. The GC cannot help you; from its point of view that memory is in use.

And memory is the *best* case. Rank what a leaked goroutine can hold by how fast it takes a service down:

- **A lock** — every other goroutine that needs it blocks too. One leak freezes a subsystem.
- **A pool slot** (database connection, semaphore permit, HTTP connection) — each leak shrinks the pool by one; at *pool size* leaks, every request waits forever. With a pool of 20 and one leak per thousand requests, that is an outage after 20,000 requests.
- **A file descriptor** — `EMFILE` at the process limit (Module 02, Chapter 3).
- **Memory** — the slow one from the opening story.

A measurement note that belongs in Chapter 11 of Module 04 and nearly made it into this one: the first version of this experiment reported **+7.1 MiB** of heap, not 632. The goroutine's body used the buffer as `_ = buf[0]` — a blank read of a constant index, which the compiler removed as dead code, so the closure never captured `buf` and nothing was retained. `runtime.KeepAlive(buf)` is the correct way to say "this must stay live until here". The lab's source keeps the comment explaining it.

## Finding leaks

Four tools, from always-on to targeted.

**Watch the count.** `runtime.NumGoroutine()` exported as a gauge (`runtime/metrics` has `/sched/goroutines:goroutines`, and Go 1.26 also breaks it down into `/sched/goroutines/waiting`, `/runnable`, and `/running`, plus a cumulative `/sched/goroutines-created:goroutines`). A leak is a count that grows with *cumulative* traffic rather than *concurrent* traffic — or, equivalently, a *waiting* count that tracks the created counter instead of the request rate. The Module 04 checkpoint's "9,000 goroutines for 200 concurrent requests" was found this way.

**Read the goroutine profile grouped by stack.** `/debug/pprof/goroutine?debug=1` groups identical stacks with a count. A leak has an unmistakable signature — one stack with a count that dwarfs everything else. Real output for shape 1:

```
goroutine profile: total 1001
1000 @ 0x7ff69a16ae2e 0x7ff69a1012fc 0x7ff69a100ef7 0x7ff69a1cf2f6 0x7ff69a171661
#	0x7ff69a1cf2f5	main.fetch.func1+0x35	…/gprof/main.go:11
```

1,000 goroutines parked on one line. `?debug=2` gives full stacks with the wait reason and duration (`[chan send, 12 minutes]`), which answers "is it stuck, or just slow?" in one read.

**Check in tests.** Compare `runtime.NumGoroutine()` before and after a test, with a short grace period for goroutines that are genuinely finishing — or use `go.uber.org/goleak`, which does this properly (filters known runtime goroutines, retries, prints the offending stacks). A leak caught in a unit test costs minutes; the same leak in production costs the opening story. Chapter 12 builds this into the test suite.

**Go 1.26's leak profile.** Go 1.26 adds a `goroutineleak` profile behind `GOEXPERIMENT=goroutineleakprofile` (**[Implementation detail]**, experimental — the API and availability may change). It is worth understanding because it *proves* leaks rather than guessing from counts, and the way it proves them tells you exactly what it can miss.

The idea is reachability. A goroutine blocked on a channel, mutex, `WaitGroup`, or `Cond` can only be woken by some other goroutine operating on that same primitive. If the primitive is **not reachable from any goroutine that could still run**, nothing can ever wake the blocked one: it is leaked, provably. So the runtime runs a special GC cycle (`goroutineLeakGC` in `runtime/mgc.go`) that marks memory starting only from goroutines that might be runnable, iterates until no more are found, and declares every remaining blocked goroutine leaked (`findGoroutineLeaks` transitions them to a `_Gleaked` status). It considers channel waits (`isChanWait`: send, receive, `select`) and sync waits (`isSyncWait`: `Cond.Wait`, `Mutex.Lock`, `RWMutex.RLock`/`Lock`, `WaitGroup.Wait`).

Now the prediction's answer, measured — `leaklab -profile` attributes each reported stack to the shape that created it:

```
goroutineleak profile — leaked goroutines found, by shape:
  send, caller gave up      1000 of 1000
  receive, nobody sends     1000 of 1000
  range, never closed       1000 of 1000
  select without done       1000 of 1000
  mutex never unlocked      1000 of 1000
  waitgroup never done      1000 of 1000
  blocked on a global          0 of 1000
  ticker, never stopped        0 of 1000
  cost() 64 KiB holders    10000 of 10000
```

Six of eight, exactly, with no false positives. The two misses are not bugs in the detector; they are the boundary of the idea:

- **Blocked on a global.** A package-level variable is always reachable, so *some* goroutine could in principle send on that channel. The detector cannot prove otherwise and correctly stays silent. Leaks through long-lived shared structures — a global registry, a channel stored in a server struct that lives forever — are the ones reachability cannot find, and in real services they are common.
- **Ticker never stopped.** The goroutine is not blocked forever: the ticker fires every hour and the runtime's timer system holds it. That loop is not deadlocked, it is *unowned* — it will run until the process exits. No reachability argument can tell "runs forever by design" from "runs forever by mistake".

So the leak profile is excellent at the most common class — goroutines blocked on something only they can see — and blind to "alive but unwanted". The goroutine count and the `?debug=1` grouping remain necessary. It also costs a full GC cycle per request, so it is a diagnostic you fetch, not a metric you scrape.

## Patterns that answer the four questions by construction

Every pattern below is a way of making ownership structural rather than remembered:

- **The function that starts a goroutine waits for it before returning.** This is the single strongest rule in the module, and Chapter 11 names it (structured concurrency). If `Process` starts ten workers, `Process` does not return until they have exited. `errgroup.Group.Wait` and `WaitGroup.Wait` are the mechanisms.
- **Every blocking operation in a goroutine is in a `select` with a cancellation case**, or has a bounded lifetime by construction (shape 1's buffered channel).
- **The sender closes; there is one sender, or the senders are counted.** (Module 04, Chapter 6.) Receivers stop by `range` ending.
- **A long-lived goroutine is started by a type with a `Close` or `Stop` method** that signals it and waits for it:

  ```go
  type Refresher struct {
      stop chan struct{}
      done chan struct{}
  }

  func (r *Refresher) Close() {
      close(r.stop)   // who stops it
      <-r.done        // who waits for it
  }
  ```

  and whose loop does `defer close(r.done)`. This is the long-lived counterpart of "the caller waits".
- **Resources are released by the goroutine that holds them, with `defer`, as its first statements.** Question 4 answered at the top of the function, where a reviewer sees it.

## What breaks this design

Ownership by convention has limits worth stating plainly:

- **Nothing enforces it.** The compiler accepts any `go` statement, and no tool checks that someone waits for it. The four questions are a review discipline; one unowned goroutine in a library you depend on is outside your control.
- **"Who waits" moves the problem.** The owner that waits for its goroutines inherits their worst-case lifetime — and if one of them is blocked on something that never happens, the owner blocks too. Waiting turns a silent leak into a visible hang, which is better, but only if the blocked operation is cancellable (Chapter 2).
- **Detection is partial.** Counts and grouped profiles find leaks that grow; the leak profile finds goroutines blocked on unreachable primitives; nothing finds a goroutine that is alive, reachable, and simply unwanted — the unstopped ticker loop — except reading the code.
- **Library boundaries hide goroutines.** A client library that starts a background goroutine per connection, or per call, has made ownership decisions for you. Read its `Close` contract before trusting it, and include its goroutines in your leak checks (Chapter 12).

## Experiment

The claims under test: *leaks are silent; their cost is what they retain; reachability finds some and not others.*

```bash
cd projects/labs
go run ./05-go-concurrency/leaklab
GOEXPERIMENT=goroutineleakprofile go run ./05-go-concurrency/leaklab -profile
```

Predict, then measure:

1. Change the 64 KiB buffer in `cost()` to 1 MiB. Predict the heap and stack numbers before running. Which one scales, and why does the other not move?
2. Fix shape 1 with `make(chan int, 1)` and re-run with `-profile`. The goroutine count should drop by 1,000 — confirm it, then explain why the goroutines exit *even though nobody receives the value*.
3. Move shape 7's channel from a package variable into the closure (make it local). Predict whether the profile now finds it. Then explain in one sentence what that says about leaks through long-lived structs.
4. Write shape 9 yourself: a goroutine blocked in `select {}` (no cases). Does the leak profile report it? Read `isChanWait` in `runtime/runtime2.go` before you guess.
5. Revert the `runtime.KeepAlive(buf)` fix to `_ = buf[0]` and re-run `cost()`. Confirm the 7 MiB result, then use `go build -gcflags=-m` to find the line that proves `buf` stopped being captured.

## Exercises

1. **Answer the four questions** for each goroutine in a service you work on. For each one where you cannot answer question 3 ("who waits?"), write down what happens to its work if the process receives `SIGTERM` while it is running.
2. **Diagnose.** A service's goroutine count rises by ~2,000 per hour and falls to near zero at each deploy. `?debug=1` shows 40,000 goroutines on one stack in `(*Client).watch`, blocked in `chan receive`. The leak profile reports nothing. Give the two most likely structures that produce exactly this, and how each explains the leak profile's silence.
3. **Review.** What is wrong, which question is unanswered, and what is the fix?

   ```go
   func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
       go s.audit.Record(r.Context(), r.URL.Path)   // fire and forget
       fmt.Fprintln(w, "ok")
   }
   ```

   (Hint: there are two separate problems. One involves what `r.Context()` does when the handler returns.)
4. **Estimation.** A service leaks one goroutine per 500 requests, each holding a 32 KiB decode buffer and one connection from a pool of 50. At 400 requests/second, how long until the pool is exhausted, and how much heap has leaked by then? Which one pages you first?
5. **Design.** Write the `Start`/`Close` shape for a background cache refresher that must (a) stop within 100 ms of `Close`, (b) never refresh concurrently with itself, and (c) not leak if `Close` is called twice. Say which of the four questions each line of your code answers.

## Common misconceptions

- **"Goroutines are cheap, so leaking a few is fine."** The goroutine is 2 to 8 KiB of stack. What it retains is unbounded — measured at 632 MiB for 10,000 goroutines holding 64 KiB each — and what it *holds* (a lock, a pool slot) can take the service down at a count of one.
- **"The GC will clean up blocked goroutines."** A blocked goroutine's stack is a GC root. It is never collected, and neither is anything it references.
- **"`-race` would have caught it."** Leaks are not races. A leaking program can be perfectly race-free, and usually is.
- **"The new leak profile finds leaks."** It finds goroutines blocked on primitives that are *unreachable* from anything runnable. Anything reachable from a global or a long-lived struct, and anything alive-but-unwanted like an unstopped ticker loop, is invisible to it by design.
- **"Fire-and-forget is fine for background work."** It is fine only if someone else answers the four questions — and in a request handler, the request's context is cancelled when the handler returns, so the "background" work is usually cancelled mid-flight.
- **"A buffered result channel is a hack."** It is the design that makes the worker's lifetime independent of the caller's. The buffer size is the number of senders.

## Interview perspective

"Find the bug" questions in Go interviews are disproportionately goroutine leaks, and the strongest answer to any of them names the unanswered question — "nothing stops this goroutine once the caller times out" — before proposing a fix. For "design a worker pool" or "fetch from three replicas and take the first", state ownership up front: who starts the workers, what stops them, who waits, and what happens on cancellation. Knowing that a blocked goroutine is a GC root, and being able to explain why a reachability-based detector cannot find a leak through a global, are both strong signals that you understand the runtime rather than the idioms.

## Solution to the prediction

The Go 1.26 leak profile finds **six of the eight**: the abandoned send, the orphan receive, the never-closed `range`, the `select` without a done case, the mutex never unlocked, and the `WaitGroup` never done — 1,000 of 1,000 each. It misses **the goroutine blocked on a package-level channel** (a global is always reachable, so a sender could exist and the detector cannot prove otherwise) and **the ticker loop** (it is not blocked forever — the ticker fires — so it is unowned rather than deadlocked). And 10,000 leaked goroutines each closing over 64 KiB retain **632 MiB of heap plus 19 MiB of stack** (2 KiB each on Linux): the goroutines are cheap, what they hold is not, and none of it can be collected because a blocked goroutine's stack is a GC root.

## Summary

- `go f()` returns no handle; joining, stopping, and error reporting are entirely your code's job. Ownership is a convention, and the convention is four questions: who starts it, who stops it, who waits for it, what does it hold.
- `net/http` answers all four for its per-connection goroutines — except "how many", which it leaves to the kernel.
- Eight leak shapes, all silent and race-free; the common one — a worker sending to a caller that timed out — is fixed with a result channel buffered to the number of senders.
- A leak's cost is what it retains (measured: 632 MiB for 10,000 goroutines holding 64 KiB) and, worse, what it holds: a lock or a pool slot can take a service down at a count of one.
- Find leaks with the goroutine count, the `?debug=1` grouped profile, leak checks in tests, and — experimentally in Go 1.26 — the `goroutineleak` profile, which proves leaks by reachability and therefore cannot see leaks through globals or alive-but-unwanted loops.
- Make ownership structural: the starter waits, every block has a cancellation case, the sender closes, long-lived goroutines belong to a type with `Close`, and resources are released with `defer` by the goroutine that holds them.

## Further reading

- [`runtime/mgc.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/mgc.go) — the Go source (source). `goroutineLeakGC` and `findGoroutineLeaks` are short and explain the leak profile's guarantees and its blind spots better than any description.
- [`go.uber.org/goleak`](https://pkg.go.dev/go.uber.org/goleak) — package documentation (docs). The standard leak check for tests; read its option list to see which runtime goroutines it has to ignore and why.
- [Go Concurrency Patterns: Pipelines and cancellation](https://go.dev/blog/pipelines) — The Go Blog (article). The original statement of "the sender closes" and of explicit cancellation, written before `context` existed; the reasoning has aged better than the code.
