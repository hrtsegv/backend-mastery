---
title: "Cancellation reaches only what listens"
description: Which blocking operations honour a cancelled context and which never will, measured; how to make the deaf ones listen; what a check interval costs in a CPU loop; and the rules for writing library code that cancels correctly.
---

# Cancellation reaches only what listens

A request times out after 2 seconds. The client gets its error, the handler returns, and the dashboards look fine. Meanwhile the handler's worker goroutine is still blocked in `mu.Lock()` behind a slow cache refresh, holding a database connection it acquired before the lock. It will get the lock in 40 seconds, run its query, and throw the result away. Under load there are hundreds of these, the connection pool is empty, and every new request now times out too.

Everyone involved "used context". The handler passed `r.Context()` down; the worker accepted a `ctx` parameter. The context *was* cancelled, on time. **Cancellation is a message, not a force**: it reaches only the operations that were written to check for it, and a surprising number of the blocking operations you use every day never check. This chapter measures which ones, shows how to make the deaf ones listen, and turns that into rules for code that cancels correctly.

Module 04's Chapter 10 covered how `context` works — the implementations, what deriving costs, `cancel()`'s synchronous walk over its children. Module 03 covered deadlines *across* services (timeouts decrease inward; propagate the remaining budget). This chapter is the part between: what happens *inside* your process after the cancel.

:::tip[Predict first]
A goroutine is blocked in each of these operations when its context is cancelled. For each, predict whether it returns **promptly**, or **never** (until the operation completes for its own reasons):

`select` on a channel with a `ctx.Done()` case · a plain `<-ch` · `sync.Mutex.Lock` · `semaphore.Weighted.Acquire(ctx, 1)` · `sync.WaitGroup.Wait` · `time.Sleep(time.Hour)` · `net.Conn.Read` · `http.Client.Do` with a request built from the context · a read from an `os.Pipe`.

Then: how long does "promptly" take?
:::

## What actually returns

`projects/labs/05-go-concurrency/cancellab` blocks a goroutine in each operation, cancels its context, and measures cancel-to-return — or gives up after 2 seconds and prints `NEVER`. Linux (the lab container, 16 vCPUs, kernel 6.18), median of five trials:

```
blocking operation                     cancel -> return
------------------                     ----------------
select on chan + ctx.Done()            26µs             cancellable by construction
plain channel receive                  NEVER            ctx is not consulted
sync.Mutex.Lock                        NEVER            no ctx-aware Lock exists
semaphore.Weighted.Acquire(ctx)        37µs             x/sync: the ctx-aware lock
sync.WaitGroup.Wait                    NEVER            no ctx-aware Wait exists
time.Sleep(1h)                         NEVER            not cancellable
timer + select on ctx.Done()           32µs             the cancellable sleep
net.Conn.Read                          NEVER            ctx is not consulted
net.Conn.Read + AfterFunc deadline     35µs             context.AfterFunc sets a past deadline
http.Client.Do(req with ctx)           337µs            net/http wires ctx to the connection
os.Pipe read                           NEVER            a file read: ctx is not consulted
os.Pipe read + AfterFunc deadline      62µs             works only where pipes are pollable
CPU loop, ctx.Err() every 1e6 iters    344µs            cooperative: latency = check interval
```

**Six of the thirteen never return.** Not "return slowly" — the goroutine is parked until the operation completes for its own reasons, and the context is irrelevant to it. That is the whole chapter in one table, and three things in it are worth saying explicitly.

**The cancellable ones are cancellable because someone wrote a `select`.** There is no mechanism by which a context interrupts a goroutine. `ctx.Done()` is a channel (Module 04, Chapter 6), so the only way to react to it is to be waiting on it — in a `select` alongside whatever else you are waiting for. `semaphore.Weighted.Acquire` returns in 37 µs because its implementation is a `select` on your context and its own wait channel. `http.Client.Do` returns in 337 µs because `net/http` watches the context and closes the connection when it fires. Every row that works is a row where a library author did that work for you.

**The latencies are small and the NEVERs are infinite.** 26–62 µs is a goroutine wake-up plus scheduling (Module 04 measured a hand-off at ~350 ns in isolation; here the cancel, the wake, and the measuring goroutine's own wake are all in the path). `http.Client` is an order of magnitude slower because it tears down a connection. None of that matters next to the difference between "microseconds" and "whenever the lock holder finishes".

**The same code behaves differently by platform.** The same lab on Windows:

```
windows/amd64, median of 5 trials, give up after 2s

os.Pipe read + AfterFunc deadline      NEVER            works only where pipes are pollable
```

On Linux, `os.Pipe` returns a file registered with the netpoller (Module 02, Chapter 6), so `SetReadDeadline` works and the read is interruptible. On Windows, pipes are not pollable, `SetReadDeadline` fails, and the read cannot be interrupted at all. **[Implementation detail]** of each platform's `os` package — and a reminder that "is this cancellable?" is sometimes a question about the operating system, not about Go. (The Windows run printed its other latencies as `< clock step`: `time.Now()` on that machine advances in ~0.5 ms increments, measured, so anything faster rounds to zero. A measurement-environment caveat Module 04's Chapter 11 would want you to notice before trusting a `0s`.)

## Making the deaf operations listen

Each `NEVER` has a standard workaround, and each workaround has a cost worth knowing.

**`time.Sleep` → a timer in a `select`.**

```go
t := time.NewTimer(d)
defer t.Stop()
select {
case <-t.C:
case <-ctx.Done():
    return ctx.Err()
}
```

No trade-off; there is never a reason to `time.Sleep` in code that has a context. (Chapter 9 covers timers in detail, including why `time.After` is now fine to use here since Go 1.23.)

**A plain receive or send → a `select` with `ctx.Done()`.** Also free. Every channel operation in a goroutine that has a context should be in a `select` with it, or have a documented reason not to (the channel is guaranteed to be closed promptly by its owner).

**`sync.Mutex.Lock` → a semaphore, or a shorter critical section.** There is no `LockContext`. `TryLock` is not a substitute — polling it in a loop is a spin with extra steps. The options are:

- **`semaphore.NewWeighted(1)`** from `golang.org/x/sync` — a mutex you can acquire with a context (37 µs to notice cancellation, above). It costs more than a `Mutex` uncontended, because it is a mutex plus a wait list, and it does not have `Mutex`'s spinning or barging (Module 04, Chapter 7).
- **A 1-buffered channel** used as a lock, acquired in a `select` — the same idea, standard library only.
- **Not holding the lock long enough for it to matter.** This is usually the right answer, and it is Chapter 6's subject: the opening story's lock was held across a slow refresh, which is the bug; making the lock cancellable only treats the symptom.

**`sync.WaitGroup.Wait` → wait in a goroutine, `select` on its completion.** And here is the first real trade-off:

```go
done := make(chan struct{})
go func() { wg.Wait(); close(done) }()
select {
case <-done:
case <-ctx.Done():
    return ctx.Err()   // the waiter goroutine is still blocked in wg.Wait
}
```

This returns promptly — and **leaks the waiter goroutine** until the `WaitGroup` completes (Chapter 1, shape 6). It is acceptable when the work being waited for is itself cancelled by the same context and will finish soon; it is a leak when it is not. `errgroup.Group.Wait` has exactly the same property, by design: it waits for everything, cancellation or not. Chapter 11 argues that this is correct — the function that started work should not return until the work has stopped.

**`net.Conn.Read`/`Write` → a deadline set from the context.** Connections have no context parameter, but they have deadlines, and a deadline in the past fails a blocked read immediately with a timeout error. `context.AfterFunc` (Go 1.21) runs a function when the context is cancelled, without dedicating a goroutine to waiting for it:

```go
stop := context.AfterFunc(ctx, func() {
    conn.SetReadDeadline(time.Unix(1, 0))   // any time in the past
})
defer stop()
n, err := conn.Read(buf)
```

This is the 35 µs row. It has one sharp edge that bites in connection-reusing code. `stop()` does not wait for the function to finish **[Guaranteed]** (the documentation: "The stop function does not wait for f to complete before returning"). If `stop()` returns `false`, the deadline has been, or is about to be, set — and a later `SetReadDeadline(time.Time{})` to clear it can race with it. The safe rule: **if the read was cancelled, close the connection rather than returning it to a pool.** This is what `net/http` does, and it is part of why the `http.Client` row costs 337 µs — the connection is torn down, not reused.

**Files → nothing, on most platforms.** A regular-file read is a blocking syscall; the goroutine's thread is in the kernel (Module 04, Chapter 5), and there is no deadline to set. If a file read must be abandonable, the pattern is Chapter 1's shape 1: run it in a goroutine that sends to a buffered channel, and let the caller `select` on the result or the context. The read still completes; you have only stopped *waiting* for it. Which is the general point of the next section.

## Cancel stops the waiting, not the work

Every workaround above makes the *caller* return promptly. Whether the underlying *work* stops depends on whether that work, too, checks the context — all the way down.

This is the distinction to hold on to, because it is exactly what the opening story got wrong. The handler returned on time; the worker kept going; the database kept executing the query. A chain of calls is cancellable only if **every** blocking step in it is:

```
handler ── ctx ──> service ── ctx ──> repo.Get(ctx) ── ctx ──> db.QueryContext(ctx)
                                 └─ cache.mu.Lock()  ← not cancellable: the chain stops here
```

One deaf link and everything below it runs to completion. The practical checklist for a code path that must be cancellable is short: every channel operation in a `select` with `ctx.Done()`; every lock held briefly or replaced by a context-aware semaphore; every I/O call either context-aware (`QueryContext`, `NewRequestWithContext`, gRPC's generated clients) or deadline-bound; every loop checking `ctx.Err()` at a sensible interval.

And the complement: sometimes work *must not* stop when the caller does. Writing an audit record, releasing a distributed lock, flushing a buffer. For those, use `context.WithoutCancel(ctx)` (Module 04, Chapter 10) to keep the values and drop the cancellation — and then **give it its own timeout**, because a context with no cancellation and no deadline is an invitation to block forever:

```go
cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
defer cancel()
_ = s.locks.Release(cleanupCtx, key)
```

## CPU-bound loops: choosing the check interval

A loop doing computation has nothing to `select` on. Cancellation is cooperative: the loop must check `ctx.Err()` itself, and the check interval sets both the cost and the latency.

The two numbers you need are already measured. `ctx.Err()` costs **~10 ns** (Module 04, Chapter 10). The lab's loop does one addition per iteration and checks every 10⁶ iterations; cancellation took **344 µs** to be noticed — so each iteration is roughly 0.34 ns, and the check costs about as much as 30 iterations. That gives the design rule directly:

- **Checking every iteration** multiplies the cost of a tiny loop body many times over — here, ~30×.
- **Checking every *k* iterations** costs `10 ns / k` per iteration and gives a worst-case latency of `k × (iteration cost)`.
- So **choose *k* from a latency budget**: if cancellation must be noticed within 1 ms and an iteration costs 50 ns, *k* = 20,000 is enough, and the check adds 0.001% to the loop.

In real code the loop body is rarely a single addition; checking once per row, per item, or per batch is usually already cheap enough. The mistake to avoid is the opposite one: a loop over a million items with *no* check, which turns a cancelled request into seconds of wasted CPU.

## Writing code that cancels correctly

The rules for any function that takes a `ctx`, which is most functions in a service:

1. **`ctx` is the first parameter, and every blocking call inside uses it.** A function that accepts a context and then calls `time.Sleep`, a plain `<-ch`, or a non-context I/O method is lying in its signature.
2. **Return promptly on cancellation, and return `ctx.Err()` — or wrap it.** Callers distinguish `context.Canceled` (the caller gave up) from `context.DeadlineExceeded` (the budget ran out) with `errors.Is`, and those lead to different handling: a cancelled request needs no retry and usually no error log; a deadline exceeded is a latency signal. Wrapping (`fmt.Errorf("fetch user %d: %w", id, err)`) preserves both. `http.Client` returns a `*url.Error` that wraps the context error for exactly this reason.
3. **Do not return before your own goroutines have stopped.** A function that starts workers, sees cancellation, and returns immediately has leaked them (Chapter 1). Signal them, wait for them, then return — cancellation latency is then the slowest worker's, which is why every worker must itself be cancellable.
4. **Check before starting expensive work**, not only during it. `if err := ctx.Err(); err != nil { return err }` at the top of a function that is about to take a lock, open a transaction, or issue an RPC costs 10 ns and saves the whole operation when the caller has already gone.
5. **Never store a context in a struct to use later.** A context belongs to a call (Module 04, Chapter 10); the one stored in a struct is almost always the wrong one by the time it is used.
6. **Distinguish "stop waiting" from "stop the work"** in your API's documentation. If `Get(ctx)` returns on cancellation but the underlying fetch continues and populates a cache, say so — it is a legitimate design (singleflight does exactly this, Chapter 6), but callers need to know.

## What breaks this design

Cooperative cancellation is the right design for Go, and its costs are real:

- **It is only as good as its weakest link.** One `Mutex.Lock`, one `time.Sleep`, one non-context database call, and the chain below it is deaf. There is no compiler check. `contextcheck`-style linters catch some of it; review catches the rest, or doesn't.
- **Some operations are not cancellable on some platforms at all.** Regular-file I/O, blocking syscalls, and — on Windows — pipes. The best you can do is stop waiting.
- **Cancellation has a latency, and it is the slowest listener's.** A function that must wait for its workers inherits their worst-case response time to cancellation.
- **Cancelled work can leave state behind.** A cancelled write may have half-happened. Cancellation is not a transaction rollback; anything with side effects needs to be idempotent or compensated ([Module 14](../14-messaging/06-consumers.md) and [Module 11](../11-distributed-foundations/06-retries-as-a-protocol.md) come back to this).
- **The cleanup path needs its own budget.** Code that cleans up with the cancelled context fails immediately; code that cleans up with `context.Background()` can block forever. `WithoutCancel` plus a timeout is the answer, and it has to be written deliberately every time.

## Experiment

The claim under test: *cancellation reaches only operations that select on it, and the workarounds each have a specific cost.*

```bash
cd projects/labs
go run ./05-go-concurrency/cancellab
# with a nanosecond clock and pollable pipes:
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab go run ./05-go-concurrency/cancellab
```

Predict, then measure:

1. Change the CPU loop's check interval from 10⁶ to 10³ and to 10⁹. Predict the cancellation latency for each, then run. Separately benchmark the loop without cancellation at each interval and compute the overhead.
2. Add a row for `sync.Cond.Wait`. Predict the result from what you know about `Cond` (Module 04, Chapter 7), then write the cancellable version. What does `Cond` force you to do that a channel does not?
3. Add the `WaitGroup` workaround from this chapter as a row. It will report a prompt return. Now count goroutines before and after and confirm the leak it leaves behind.
4. Add a row for `database/sql`'s `QueryContext` against PostgreSQL in the lab (`docker run postgres:18`) with `SELECT pg_sleep(60)`. Predict whether cancellation reaches the *server*, not just the client. Then check `pg_stat_activity` while it runs, and explain what you see.
5. In the `net.Conn.Read + AfterFunc` row, after the cancelled read, call `SetReadDeadline(time.Time{})` and try to read again. Run it 10,000 times. Does it ever fail? Explain the race described above.

## Exercises

1. **Diagnose.** The opening story: requests time out at 2 s, but database connections stay checked out for 40 s and the pool empties. Draw the call chain, mark the non-cancellable link, and give two fixes — one that makes the link cancellable and one that removes the reason it blocks.
2. **Review.** What will happen on cancellation, and what is the fix?

   ```go
   func (w *Worker) Run(ctx context.Context) error {
       for {
           job, ok := <-w.jobs
           if !ok {
               return nil
           }
           if err := w.process(ctx, job); err != nil {
               return err
           }
           time.Sleep(w.pause)
       }
   }
   ```

3. **Design.** Write a `ReadMessage(ctx context.Context, conn net.Conn) ([]byte, error)` that reads one length-prefixed frame and honours cancellation. State what it does to the connection on cancellation and why.
4. **Estimation.** A report generator processes 5 million rows at 200 ns per row and must stop within 50 ms of cancellation. Choose a check interval, compute its overhead as a percentage, and say what happens to the latency guarantee if one row occasionally takes 10 ms.
5. **Reasoning.** Explain why `errgroup.Group.Wait` does not take a context, and why that is the right design rather than an omission.

## Common misconceptions

- **"Passing a context makes the code cancellable."** Only the operations that select on `ctx.Done()` or are built on context-aware APIs. Measured: 6 of 13 common blocking operations never return on cancellation.
- **"Cancellation stops the work."** It stops the waiting of whoever checks. Work below the first non-cancellable link runs to completion.
- **"`TryLock` makes a mutex cancellable."** It makes it pollable, which is a spin loop. Use a context-aware semaphore, or hold the lock for less time.
- **"Deadlines on connections are only for timeouts."** A past deadline is the standard way to cancel a blocked read, via `context.AfterFunc`. It leaves the connection unusable, so close it.
- **"Cleanup should use the request context."** It is already cancelled. Use `WithoutCancel` plus its own timeout.
- **"Checking `ctx.Err()` every iteration is the safe choice."** It can cost many times the loop body. Choose the interval from a latency budget.
- **"`os` file reads are cancellable like network reads."** Not regular files anywhere, and not pipes on Windows.

## Interview perspective

"Is this function cancellable?" is a question you can now answer by looking for the blocking operations and asking of each whether it selects on the context — which is a much stronger answer than "it takes a `ctx`". Expect follow-ups on `Mutex` (no `LockContext`, and why that is usually a sign the critical section is too long), on network reads (deadlines via `AfterFunc`), and on the difference between the caller returning and the work stopping. In a design question, stating where cancellation *cannot* reach — file I/O, a third-party library without context support — and what you will do about it is what distinguishes a senior answer.

## Solution to the prediction

**Prompt** (tens of microseconds on Linux): the `select` with `ctx.Done()` (26 µs), `semaphore.Weighted.Acquire(ctx)` (37 µs), and `http.Client.Do` with a context-bound request (337 µs — it tears down the connection). **Never**: a plain `<-ch`, `sync.Mutex.Lock`, `sync.WaitGroup.Wait`, `time.Sleep`, `net.Conn.Read`, and an `os.Pipe` read. None of those consults the context at all; each needs a workaround — a `select`, a context-aware semaphore, a timer, or a past deadline set by `context.AfterFunc` (which makes the connection and, on Linux, the pipe read return in 35–62 µs). "Promptly" means the cost of waking a parked goroutine and scheduling it; "never" means until the operation finishes for its own reasons.

## Summary

- A context cannot interrupt a goroutine; only code that selects on `ctx.Done()` notices it. Measured: of 13 common blocking operations, 6 never return on cancellation — plain channel operations, `Mutex.Lock`, `WaitGroup.Wait`, `time.Sleep`, `net.Conn.Read`, and file/pipe reads.
- Workarounds: a timer in a `select` instead of `Sleep`; a `select` around every channel operation; a context-aware semaphore instead of a mutex (or a shorter critical section); a past deadline via `context.AfterFunc` for connections, closing the connection afterwards; a buffered-result goroutine for uninterruptible I/O. The `WaitGroup` workaround leaks its waiter.
- Cancellation stops waiting, not work: a call chain is cancellable only down to its first deaf link. Cleanup that must outlive cancellation uses `WithoutCancel` plus its own timeout.
- In CPU loops, choose the check interval from a latency budget: `ctx.Err()` costs ~10 ns, so the interval sets both overhead and worst-case latency.
- Functions that take a context use it for every blocking call, return `ctx.Err()` (wrapped), wait for their own goroutines before returning, check before starting expensive work, and document whether cancellation stops the work or only the waiting.

## Further reading

- [`context.AfterFunc`](https://pkg.go.dev/context#AfterFunc) and [`golang.org/x/sync/semaphore`](https://pkg.go.dev/golang.org/x/sync/semaphore) — package documentation (docs). Short; the concurrency guarantees are stated precisely, including the ones this chapter warns about.
- [Contexts and structs](https://go.dev/blog/context-and-structs) — The Go Blog (article). The case against storing a context in a struct, with the one exception.
- [`net/http/transport.go`](https://github.com/golang/go/blob/go1.26.6/src/net/http/transport.go) — the Go source (source). How the client watches a request's context and what it does to the connection when it fires; the reference implementation of "make a deaf operation listen".
