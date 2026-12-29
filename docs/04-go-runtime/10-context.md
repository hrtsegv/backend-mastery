---
title: "context"
description: What deriving a context costs, why Value lookup is a linear walk, what cancel() actually does to its children and why that makes it O(n) and blocking, and the one wrapping mistake that spawns a goroutine per request.
---

# `context`

`context.Context` is the most-used type in Go server code and the least-examined. It is passed through every function signature, checked in every loop, and almost never measured. This chapter measures it.

Three things you will learn that change how you write code: `Value` lookup is a linear walk and costs about 14 ns per level; `cancel()` is **O(number of children) and blocks the caller** — 169 ms at 100,000 children, measured; and there is exactly one way to wrap a `Context` that silently spawns a goroutine per derived context, which is narrower and more specific than the folklore says.

This chapter builds on Chapter 6 (`Done()` is a channel and `close` is a broadcast) and Chapter 7 (`cancelCtx` is a mutex plus a map).

:::tip[Predict first]
How much does `context.WithCancel(parent)` allocate, and how much more does `context.WithTimeout(parent, d)` allocate? Then: a request context has 20 values attached; how long does `ctx.Value(k)` take for the oldest key, and how long for a key that is not there? And finally: you call `cancel()` on a context with 100,000 derived children — how long before `cancel()` returns?
:::

## The four shapes

Everything in the package is one of four implementations, and knowing which one you are holding answers most questions. The `Context` *interface* and its semantics are **[Guaranteed]**; every structure and cost below is **[Implementation detail]** of Go 1.26 — which matters here more than usual, because the goroutine-leak condition at the end of this chapter is a property of the implementation, not of the interface:

| Type | What it is |
|---|---|
| `emptyCtx` | `Background()` / `TODO()`. No state; `Done()` returns `nil`, which blocks forever. |
| `valueCtx` | `{Context, key, val}` — one key-value pair and a parent pointer. |
| `cancelCtx` | a `sync.Mutex`, a lazily created `done` channel, a `children map[canceler]struct{}`, and an error. |
| `timerCtx` | a `cancelCtx` plus a `time.Timer` and a deadline. |

Note what `cancelCtx` is not: it is not a goroutine, and it does not hold a channel until someone asks. The `done` channel is created **lazily** on the first `Done()` call (`done atomic.Value // created lazily, closed by first cancel call`), which is why the measurements below distinguish deriving a context from using it.

## What deriving one costs

Measured (`projects/labs/04-go-runtime/ctxlab`, Windows 11, Go 1.26, i7-11850H):

```
WithValue-16          129.0n ±  7%      48 B/op    1 allocs/op
WithCancel-16         536.2n ± 10%      96 B/op    2 allocs/op
WithCancelDone-16     772.2n ±  5%     208 B/op    3 allocs/op   // + one Done() call
WithTimeout-16        1.502µ ±  1%     272 B/op    4 allocs/op
```

Four things worth taking away:

- **`WithCancel` is about half a microsecond**, not free. Two allocations for the context and the `CancelFunc` closure.
- **The `Done()` channel is a third of the cost and 112 of the bytes**, and you only pay it if something actually waits. A context derived and cancelled without anyone selecting on it never allocates a channel.
- **`WithTimeout` is 3× `WithCancel`** — a `time.Timer` has to be created, registered in a per-P timer heap (Chapter 5), and removed on cancel. This is the one to notice: a middleware chain that adds a timeout at four layers pays this four times per request.
- **`WithValue` is cheap** — one 48-byte node. The cost is not in creating it.

At one request per context these numbers are noise against a 2 ms handler. They stop being noise when a context is derived per *item* rather than per request — a per-message `WithTimeout` in a consumer loop at 50,000 messages per second is 75 ms of CPU per second, 7.5% of a core, plus 13 MB/s of allocation feeding the GC (Chapter 4).

## `Value` is a linked list, and you walk it

`valueCtx.Value(key)` compares its own key and otherwise asks its parent. There is no map, no index — it is a linear walk up the chain:

```
ValueDepth1-16         17.68n ±  2%
ValueDepth5-16         79.62n ± 14%
ValueDepth20-16        280.9n ±  3%
ValueDepth50-16        708.8n ± 10%
ValueMissDepth20-16    341.4n ±  2%
```

Cleanly linear at **~14 ns per level**, and zero allocations. A *miss* is the worst case: it walks the entire chain and then through the root as well — 341 ns against 281 ns for the deepest hit at depth 20.

Practical consequences, in order of how often they bite:

- **A lookup in a hot loop multiplies.** Pull the value out of the context once at the top of the handler and pass it as a parameter. `ctx.Value` in a per-row loop over a 10,000-row result set with a depth-10 chain is 1.4 ms of pure chain-walking.
- **Chain depth is cumulative across middleware.** Request ID, trace span, auth principal, tenant, logger, deadline, feature flags — seven middlewares is a depth-7 chain before your handler starts, and every framework in the chain adds more.
- **Use unexported key types.** `type ctxKey int` (or an empty struct) in your own package, never a `string`. A string key can collide silently with another package's, and the comparison is also slower.

The design rule this produces, which the package documentation states and everyone violates: **context values are for request-scoped data that crosses API boundaries, not for passing optional arguments.** If a function needs a value to do its job, it should take a parameter. The context is for things that must travel through code that does not know about them — trace IDs, deadlines, cancellation.

## Checking cancellation is cheap; deriving is not

```
ErrCheck-16            10.02n ± 10%      // ctx.Err()
DoneSelect-16          17.84n ± 13%      // select on a cached <-chan
DoneSelectNoCache-16   25.54n ±  2%      // select on ctx.Done(), fetched each time
```

All three are cheap enough to do in a loop. Two small notes:

- **Hoist `ctx.Done()` out of a loop** if the loop is hot: calling it each iteration costs ~8 ns extra for the interface call and the `atomic.Value` load. That is a real 40% on the check itself, and completely irrelevant unless the loop body is tiny.
- **`ctx.Err()` is cheaper than a `select`** and is the right check when you are not also waiting on something else. `if ctx.Err() != nil { return ctx.Err() }` at the top of a loop body is idiomatic and fast.

## `cancel()` is O(n) and it blocks you

This is the result that changes designs.

`cancelCtx.cancel` takes the mutex, closes its own `done` channel, and then **walks its `children` map calling `cancel` on each child, synchronously**, before returning. Nothing in the documentation promises this — **[Implementation detail]** — but it has been true for every release of the package, and the numbers below are what it costs. Measured — cancelling a root with N derived contexts, each with a goroutine waiting on `Done()`:

```
contexts   cancel() returned in   all observed in   per context
     100              0s                  0s
    1000            380µs               380µs           379ns
   10000         11.196ms            11.196ms         1.119µs
  100000        169.295ms           169.295ms         1.692µs
```

Read the second column again: **`cancel()` itself does not return for 169 ms** at 100,000 children. It is not "signal and let them find out" — the calling goroutine does all the work. And the per-child cost *rises* with N (379 ns → 1.69 µs). The likely reason is memory: 100,000 contexts, channels and waiting goroutines don't fit into the caches any more. A cache-miss profile would show it; I haven't taken one.

Where this bites in production:

- A long-lived root context with a child per connection, on a server with 50,000 connections: shutting down blocks a goroutine for tens of milliseconds, while holding the root's lock, which blocks every concurrent derive.
- A worker pool deriving a child context per job from one root and **never calling the child's `cancel`**: the children map grows without bound. This is the classic `context` leak — `go vet`'s `lostcancel` check exists for it, and the `children` map is what leaks. (A derived context whose `cancel` *is* called removes itself from the parent, which is why `defer cancel()` is not optional even when the work finished successfully.)
- Deeply nested derivation turns one `cancel()` into a recursive walk of the whole subtree, all on the caller's stack.

The design guidance: **bound the number of contexts below any one `cancel`, keep the tree shallow, and always call `cancel`.** Groups under one root don't help the one who cancels the root: the walk still visits every descendant. They help when you can cancel group by group, from several goroutines or with pauses, and because each group has a lock of its own for the derives. If 100,000 things only need to learn that the server is stopping, let them share one context: closing one channel wakes them all.

## The wrapping mistake, precisely

Folklore says "wrapping `Context` in your own type makes `context` spawn goroutines". That is true of exactly one kind of wrapping, and the lab pins down which.

When you derive a child, `propagateCancel` needs the nearest ancestor `*cancelCtx` so it can register in its `children` map. It finds it by asking the parent for an **internal key** via `Value()`. If that lookup succeeds, the child is registered — cheap, no goroutine. If it fails, there is one more chance: a parent with its own `AfterFunc(func()) func() bool` method is asked to call back. If it has none either, `context` has no way to be notified, so it falls back to:

```go
goroutines.Add(1)
go func() {
    select {
    case <-parent.Done():
        child.cancel(false, parent.Err(), Cause(parent))
    case <-child.Done():
    }
}()
```

One goroutine per derived context. Measured with three parents and 1,000 derivations each:

```
parent *cancelCtx directly:          +0 goroutines for 1000 derived contexts
parent wrapped by embedding:         +0 goroutines for 1000 derived contexts
parent wrapped, Value not delegated: +1000 goroutines for 1000 derived contexts
```

So the actual rule is narrower than the folklore and easy to follow:

```go
type myCtx struct {
    context.Context      // embed: Value() is promoted and delegates. Safe.
    RequestID string
}
```

The goroutine ends when either of the two contexts is done. So in a request handler these goroutines pile up while the request runs and disappear with it; under a parent that lives as long as the process, and with a forgotten `cancel`, they stay.

**Embedding `context.Context` is fine.** What breaks is implementing `Value` yourself and returning `nil` for keys you do not recognize instead of delegating to the parent. If you write a `Value` method, its last line must be `return c.parent.Value(key)`.

This is worth knowing not because you will write such a type often, but because frameworks do — and "our service has 8,000 goroutines and we only handle 200 concurrent requests" has this as one of its causes. `runtime.NumGoroutine()` against your concurrency is the check.

## The API surface worth knowing

Beyond the basics, four additions that solve real problems:

- **`WithCancelCause` / `Cause(ctx)`** (Go 1.20). `ctx.Err()` only ever says `context.Canceled` or `context.DeadlineExceeded`, which is useless for diagnosis. `cancel(fmt.Errorf("upstream returned 503"))` preserves the real reason and `Cause(ctx)` retrieves it. Use it everywhere you cancel for a reason.
- **`WithoutCancel`** (Go 1.21). Keeps the values, drops the cancellation. This is the correct way to do cleanup or audit work that must finish after the request is cancelled — previously people passed `context.Background()` and lost the trace ID.
- **`AfterFunc`** (Go 1.21). Runs a function when a context is done, without dedicating a goroutine to waiting. This is how you should write "clean up when cancelled" instead of `go func() { <-ctx.Done(); cleanup() }()`.
- **`WithDeadlineCause` / `WithTimeoutCause`** (Go 1.21). The same diagnosis improvement for timeouts.

And the rules the package documentation states, which are rules for a reason:

- **`ctx` is the first parameter, named `ctx`.** Never store one in a struct field — a `Context` belongs to a call, and a struct outlives calls. (The one accepted exception is a struct that *is* a single in-flight request.)
- **Never pass a `nil` Context.** Use `context.TODO()` if you genuinely do not have one yet; it is a marker for "this needs fixing", and it greps. **[Common practice]**, and enforced by linters in most Go codebases.
- **Always call `cancel`**, even on the success path, and `defer` it. Otherwise the parent's `children` map keeps the child, and the timer keeps the `timerCtx`.

## What breaks this design

`context` is a good design with visible seams:

- **Cancellation is advisory.** `ctx.Done()` closing does not stop anything; code must check. A function that does not take a `ctx`, or takes one and ignores it, is a hole in the whole tree — and a blocking syscall (Chapter 5) is not interruptible by it at all.
- **`Value` is untyped.** `any` in, `any` out, no compile-time checking, a type assertion at every use, and boxing (Chapter 9) on the way in.
- **Cancellation propagates down, never up.** A child cannot tell its parent anything. `errgroup` exists to fill this gap.
- **`cancel()` is synchronous**, as measured above. There is no "cancel and return".
- **It is viral.** Adding a `ctx` parameter to a leaf function means changing every caller. This is a deliberate trade — explicitness over an implicit goroutine-local — but it is a real cost, and it is why so much old code passes `context.Background()` at the boundary and loses cancellation entirely.

## Experiment

```bash
cd projects/labs
go test -run '^$' -bench . -benchmem -benchtime 2s -count 6 ./04-go-runtime/ctxlab/ > /tmp/ctx.txt
benchstat /tmp/ctx.txt
go test -run 'TestPropagate|TestCustomContext' -v ./04-go-runtime/ctxlab/
```

Predict, then measure:

1. Add `ValueDepth100`. Is the per-level cost still ~14 ns, or does it get worse? If it gets worse, why — what is the chain's memory layout (Chapter 2)?
2. In `TestPropagate`, restructure 100,000 contexts as 100 groups of 1,000 (a two-level tree) instead of one root with 100,000 children. How does `cancel()` on the root change? Explain why the total hardly changes, and what does get better.
3. Make `opaqueCtx.Value` delegate to its parent on the last line and re-run `TestCustomContextSpawnsGoroutines`. Confirm the goroutines disappear.
4. Benchmark `WithTimeout` at timeouts of 1 ns, 1 ms, and 1 hour. Does the timeout *value* affect the cost of creating it? Should it?
5. Write a benchmark for `AfterFunc` versus `go func() { <-ctx.Done(); … }()` for 10,000 contexts, comparing both time and goroutine count.

## Exercises

1. **Diagnose.** A service handling 200 concurrent requests reports 9,000 goroutines. Goroutine profiles show most of them parked in `context.(*cancelCtx).propagateCancel.func2`. Name the bug, the code shape that causes it, and the one-line fix.
2. **Reasoning.** Explain why `ctx.Done()` allocates on first call but `context.WithCancel` does not allocate a channel, and what that implies for a context that is created and cancelled with no waiters.
3. **Design.** A message consumer processes 50,000 messages per second and wants a 100 ms deadline per message. Using this chapter's numbers, estimate the CPU and allocation cost of `WithTimeout` per message, then propose a design that gets per-message deadlines for less.
4. **Review.** What is wrong here, and what is the production symptom?

   ```go
   func (s *Server) Handle(w http.ResponseWriter, r *http.Request) {
       ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
       if err := s.work(ctx); err != nil {
           http.Error(w, err.Error(), 500)
           return
       }
       go s.audit(ctx, r)
       cancel()
   }
   ```

5. **Reading.** Read `propagateCancel` and `parentCancelCtx` in `context/context.go`. Explain in one paragraph how `parentCancelCtx` finds the ancestor, and why that mechanism is what makes the wrapping rule above true.

## Common misconceptions

- **"`context.Value` is a map lookup."** It is a linear walk up a linked list, ~14 ns per level, and a miss walks the whole chain.
- **"`cancel()` just signals."** It synchronously walks the children map and cancels each one before returning: 169 ms for 100,000 children, measured.
- **"Forgetting `cancel()` only leaks a timer."** It leaks the child's entry in the parent's `children` map too, so a long-lived parent grows without bound.
- **"Wrapping `Context` spawns goroutines."** Only if your wrapper implements `Value` without delegating. Embedding the interface is free — measured at +0 goroutines for 1,000 derivations.
- **"Cancelling a context stops the work."** It closes a channel. Code that never checks, or is blocked in a syscall, continues.
- **"Use context values to avoid long parameter lists."** Request-scoped data that crosses API boundaries only. Anything a function needs in order to work is a parameter.
- **"`ctx.Err()` tells you why."** It tells you `Canceled` or `DeadlineExceeded`. Use `WithCancelCause` and `Cause(ctx)` for the reason.

## Interview perspective

`context` questions are usually shallow, which makes depth here cheap to demonstrate. "What does `WithCancel` return and why must you call `cancel`?" — the answer that mentions the parent's `children` map, not just the timer, stands out. "How is cancellation propagated?" — synchronous walk, on the caller's goroutine. "Is `ctx.Value` expensive?" — linear, ~14 ns a level, plus the design argument about what belongs there. And if you are asked to design a request pipeline, deriving a timeout per stage versus once, and knowing what that costs, is a concrete trade-off you can put numbers on.

## Solution to the prediction

`context.WithCancel(parent)` allocates **96 bytes in 2 allocations** (536 ns); `WithTimeout` allocates **272 bytes in 4** (1.50 µs) — **3×**, because of the `time.Timer` and its registration in a per-P timer heap. The `Done()` channel is not included in either: it is created lazily, and touching it adds 112 bytes and a third allocation. With 20 values attached, `ctx.Value` for the oldest key takes **281 ns** (a linear walk at ~14 ns per level) and a **miss takes 341 ns**, because it walks the entire chain and finds nothing. And `cancel()` on a context with 100,000 children **does not return for 169 ms** — it closes each child's done channel synchronously, on your goroutine, before returning.

## Summary

- Four implementations: `emptyCtx`, `valueCtx` (a linked-list node), `cancelCtx` (mutex + lazily created channel + children map), `timerCtx` (that plus a timer).
- Deriving costs 129 ns (`WithValue`), 536 ns (`WithCancel`), 1.50 µs (`WithTimeout`); the `Done()` channel is another 112 bytes, paid only if someone waits.
- `Value` is a linear walk at ~14 ns per level, and a miss is the worst case. Hoist lookups out of loops; use unexported key types; put arguments in parameters.
- `cancel()` is synchronous and O(children): 169 ms to return with 100,000 direct children. Bound the number of contexts below one `cancel`, and always `defer cancel()` — it is what removes the child from the parent's map.
- Wrapping a `Context` is safe when you embed the interface; implementing `Value` without delegating to the parent costs one goroutine per derived context — measured at +1,000 for 1,000.
- Use `WithCancelCause`/`Cause` for diagnosable cancellation, `WithoutCancel` for post-cancellation cleanup that needs the values, and `AfterFunc` instead of a goroutine that only waits.

## Further reading

- [`context/context.go`](https://github.com/golang/go/blob/go1.26.6/src/context/context.go) — the Go source (source). Around 800 lines, most of it comments; `propagateCancel`, `parentCancelCtx`, and `cancelCtx.cancel` are the three functions this chapter is about.
- [Go Concurrency Patterns: Context](https://go.dev/blog/context) — The Go Blog (article). The original motivation and the cancellation-tree model; older than the current API but still the clearest statement of the intent.
- [`golang.org/x/sync/errgroup`](https://pkg.go.dev/golang.org/x/sync/errgroup) — package documentation (docs). What to use when you need errors and cancellation to travel *up* as well as down, which `context` deliberately does not do.
