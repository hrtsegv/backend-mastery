---
title: "Structured concurrency: no goroutine outlives its scope"
sidebar_label: Structured concurrency
description: What structured concurrency guarantees, how errgroup approximates it (read in full), what Go deliberately leaves out — including panic propagation, with a measured hazard — and the patterns that make a whole service structured, from a request's fan-out to main.
---

# Structured concurrency: no goroutine outlives its scope

A handler fans out to three backends, combines their answers, and returns. One day a backend returns malformed data, a parsing goroutine panics on a nil map, and the whole server process dies — every in-flight request on every connection with it. The team is baffled: `net/http` recovers panics in handlers, they have seen it log the stack traces. It does — in the *handler's* goroutine. The panic was in a goroutine the handler started, and nothing recovers that.

The same week, a different handler's error path starts returning success for requests whose background writes had failed, because the function that started the writes returned before they finished and nobody was waiting to hear about it.

Chapter 1's four questions are about individual goroutines. This chapter is about the discipline that answers all four *structurally*, for every goroutine at once: **no goroutine outlives the scope that started it.** It measures what that buys over bare `go` and `WaitGroup`, reads `errgroup` — the closest thing Go has — in full, and is precise about what Go deliberately leaves out, including a measured hazard in how panics interact with it.

:::tip[Predict first]
A function starts 8 subtasks. Subtask 3 fails after 10 ms; the others take 1 s but stop when their context is cancelled. For (a) bare `go` statements, (b) a `sync.WaitGroup`, and (c) `errgroup.WithContext`: when does the function return, does the caller see the error, and how many goroutines are still running when it returns?

Then: a subtask in an `errgroup` panics. The caller of `Wait` has a deferred `recover`. Does it catch the panic?
:::

## The idea

The term comes from Nathaniel J. Smith's essay *Notes on structured concurrency, or: Go statement considered harmful* (2018), and the title is aimed squarely at this language. The argument is the one Dijkstra made against `goto`: a `go` statement lets control flow split and never rejoin, so you can no longer reason about a function by reading it — its effects may continue after it returns, its errors may go nowhere, and it cannot be cancelled as a unit.

The structured alternative puts every concurrent task inside a **scope** (Smith's "nursery") with four guarantees:

1. **The scope does not exit until every task in it has finished.** Nothing outlives the call. (Chapter 1's question 3, answered by construction.)
2. **Errors from tasks reach the scope's caller.** Concurrency becomes invisible from the outside: the function behaves like a sequential one that happens to be faster.
3. **When one task fails, the scope cancels the others.** No sibling keeps working for a result nobody will use.
4. **A crash in a task is the scope's crash**, propagated to the caller rather than lost or delivered somewhere else.

Several languages have adopted it as the *only* way to start concurrent work: Trio in Python, Kotlin's `coroutineScope`, Swift's task groups, and Java's `StructuredTaskScope` (a preview API since Java 21). Go has not; the `go` statement is still there and still unstructured. What Go has is a library that provides the first three guarantees if you use it — and a deliberate decision about the fourth.

## What each approach actually gives you

`projects/labs/05-go-concurrency/structlab`, the prediction's scenario, lab container:

```
                       returned after   error                     still running
go, fire and forget                0s   <nil>                                 8
sync.WaitGroup                 1.001s   task 3: backend refused               0
errgroup.WithContext             11ms   task 3: backend refused               0
```

- **Bare `go`**: returns instantly and reports success. The error happened, and went nowhere. Eight goroutines are still running after the function returned — they will finish, or fail, or panic, with no one to tell. Guarantees: none.
- **`WaitGroup`**: nothing outlives the call (guarantee 1), and with hand-written plumbing — a mutex and a first-error variable — the error reaches the caller (guarantee 2). But the seven healthy subtasks ran their full second for a result that was already doomed, so the call took **1.001 s** instead of 11 ms (no guarantee 3).
- **`errgroup.WithContext`**: returns after **11 ms** with the error, nothing left running. The failure cancelled the group's context; the siblings, honouring it (Chapter 2), stopped. Guarantees 1, 2, and 3.

Guarantee 3 is the one people underestimate. At one failing request a second, the `WaitGroup` version burns seven seconds of backend work per second on answers it will discard — work that, under load, is exactly what turns one failing backend into overloaded healthy ones.

## `errgroup`, read in full

`golang.org/x/sync/errgroup` is 151 lines in the version this lab uses. The fields below are **[Implementation detail]** of v0.25.0; the behaviour of `Go`, `Wait`, `SetLimit`, and `WithContext` is documented and **[Guaranteed]**. The whole mechanism fits on one screen:

```go
type Group struct {
    cancel  func(error)       // from context.WithCancelCause
    wg      sync.WaitGroup    // guarantee 1
    sem     chan token        // SetLimit (Chapter 3)
    errOnce sync.Once         // guarantee 2: the first error wins
    err     error
}

func WithContext(ctx context.Context) (*Group, context.Context) {
    ctx, cancel := context.WithCancelCause(ctx)
    return &Group{cancel: cancel}, ctx
}
```

`Go` acquires a semaphore slot if a limit is set, `wg.Add(1)`, and starts the goroutine; when `f` returns an error, `errOnce` records it and calls `cancel(err)` — **guarantee 3, and the first error becomes the context's cause**, so siblings can call `context.Cause(ctx)` and learn *why* they were cancelled, not just that they were. `Wait` waits for the `WaitGroup`, cancels the context (so it never leaks), and returns the first error.

That is all it is: a `WaitGroup`, a `sync.Once`, a cancel function, and a channel. Two consequences of its size:

- **Only the first error is returned.** Measured with three failing subtasks:

  ```
  errgroup.Wait:  shard 0 unavailable
  errors.Join:    "shard 0 unavailable\nshard 1 unavailable\nshard 2 unavailable"
  ```

  Usually right — the first failure cancels the rest, so later errors are mostly `context.Canceled` noise. When every error matters (a validation pass, a fan-out where partial failure is expected), collect them yourself into a slice indexed by task and `errors.Join` them (Go 1.20), which preserves `errors.Is`/`As` for each.
- **The group is not reusable, and its context is cancelled after `Wait`.** Don't use the derived context for anything after `Wait` returns — a common bug when the same `ctx` variable is reused for a follow-up call.

## What Go leaves out: panics

The fourth guarantee is where Go deliberately differs. The comment inside `errgroup.Go` states the decision and its reasons:

> It is tempting to propagate panics from f() up to the goroutine that calls Wait, but it creates more problems than it solves: it delays panics arbitrarily, making bugs harder to detect; it turns f's panic stack into a mere value, hiding it from crash-monitoring tools; it risks deadlocks that hide the panic entirely…

So a panic in a group's goroutine does what a panic in any goroutine does: it unwinds that goroutine's stack and **crashes the process** — **[Guaranteed]** by the language specification for any panic that is not recovered in its own goroutine. The caller's `recover` cannot see it, because `recover` only catches panics in its own goroutine. Measured, 200 runs of a subtask that panics while the caller of `Wait` has a deferred `recover`:

```
of 200 runs:
  process crashed                          200
  caller printed "Wait returned: <nil>"     44
  caller's recover caught the panic          0
```

The recover never fires. And the middle number is the hazard worth knowing: **in 44 of 200 runs, `Wait` returned `nil` to the caller before the process died.** The panicking goroutine's deferred `done()` runs during unwinding, which releases the `WaitGroup`, which lets `Wait` return — success, no error — in the moment before the runtime finishes crashing. A caller that responds, commits, or acknowledges a message in that window reports success for work that did not complete. It is a narrow window, and it is real.

It gets worse if the caller of `Wait` is `main` and has nothing left to do. Then two things race for the end of the process: the runtime, which wants to print the panic and exit with status 2, and `main`, which returns with status 0. `structlab -runs 1000` starts such programs a thousand times each (Linux, Go 1.26.6):

```
a subtask panics under          Wait returned nil first   exit status 0
errgroup                        438 of 1000               0 of 1000
errgroup, main returns at once  (not printed)             408 of 1000
wg.Add + defer wg.Done          435 of 1000               0 of 1000
WaitGroup.Go                    0 of 1000                 0 of 1000
```

**In 408 of 1,000 runs, a batch job whose work had panicked reported success to the shell**, to cron, or to Kubernetes. So "a panic crashes the process" is true only if the process lives long enough.

The last row is the way out, and it's new. Since Go 1.26, `WaitGroup.Go` catches a panic of its function, doesn't call `Done`, and panics again, so `Wait` can't return first. (In Go 1.25 it was `defer wg.Done()` like everywhere else. **[Implementation detail]**, `sync/waitgroup.go`.) `errgroup` v0.25.0 calls `wg.Add` and `Done` itself and doesn't have this protection. If a false success is expensive for you, use the `safe` wrapper below.

This is also the opening story. `net/http` recovers panics **in the handler's goroutine** (its documentation: it "recovers the panic, logs a stack trace … and either closes the network connection or sends an HTTP/2 RST_STREAM"). A goroutine the handler starts is a different goroutine, and a panic there takes down the server.

So you need a policy, and there are exactly two defensible ones:

- **Let it crash** — `errgroup`'s default and the right choice for code whose invariants may be broken by the panic. The process restarts, crash monitoring sees a real stack, nothing continues on corrupted state.
- **Convert panics to errors at a boundary** — for request-scoped fan-out in a server where one malformed request must not kill every other request. Wrap each task:

  ```go
  func safe(f func() error) func() error {
      return func() (err error) {
          defer func() {
              if r := recover(); r != nil {
                  buf := make([]byte, 4<<10)
                  err = fmt.Errorf("panic: %v\n%s", r, buf[:runtime.Stack(buf, false)])
              }
          }()
          return f()
      }
  }
  // g.Go(safe(func() error { return parse(ctx, part) }))
  ```

  Measured: `Wait returned: panic: nil map in shard 2`, process alive. This is the same policy `net/http` applies to handlers, extended to the goroutines handlers start. Log the stack loudly and count these as errors; a recovered panic is still a bug.

Choose per boundary, deliberately. What is not defensible is not choosing — which, with bare `go` in a handler, means one bad input crashes the fleet.

## What else Go lacks, and how to compensate

- **Enforcement.** Nothing stops a `go` statement anywhere. Compensate with a review rule: **every `go` statement is inside a group, or inside a type with a `Close` method that waits for it** (Chapter 1). A `go` in a handler, a library function, or a `for` loop without either is a finding.
- **Nested scopes.** A group started inside another group's task is a child scope, and cancellation flows down *if* you pass the derived context — `errgroup` does not know about parents. Pass the group's `ctx`, always; the linter-level mistake is capturing an outer `ctx` in a closure.
- **Results.** `errgroup` collects errors, not values. Write results into a slice indexed by task (each goroutine owns one index, so there is no sharing — Chapter 5's confinement) and read it after `Wait`.
- **Detached work.** Work that must outlive the request (an audit record, a cache fill) is a deliberate exception: hand it to a long-lived component that owns its own goroutines and its own shutdown (Chapter 10) — never a bare `go` with `context.WithoutCancel`.

## A structured service

The same discipline scales from one request's fan-out to the whole process. Model every long-lived component — HTTP server, queue consumer, cache refresher — as a function `Run(ctx context.Context) error` that returns when `ctx` is cancelled or when it fails, and run them all in one group in `main`:

```go
func main() {
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
    defer stop()

    g, ctx := errgroup.WithContext(ctx)
    g.Go(func() error { return api.Run(ctx) })        // returns nil on graceful stop
    g.Go(func() error { return consumer.Run(ctx) })
    g.Go(func() error { return refresher.Run(ctx) })

    if err := g.Wait(); err != nil {
        log.Printf("exiting: %v (cause: %v)", err, context.Cause(ctx))
        os.Exit(1)
    }
}
```

Now the process has the four guarantees as a whole: if the consumer's broker connection fails for good, its `Run` returns an error, the group's context is cancelled, the API server and refresher begin their graceful stops, and the process exits non-zero **after** everything has stopped — instead of limping on as a half-dead service that passes health checks and processes nothing. A signal does the same via the parent context. Chapter 10's ordering still applies inside each component's `Run` and between components that depend on each other (the store is not a group member; it is closed after `Wait` returns).

## What breaks this design

- **Structure is voluntary in Go.** One unstructured `go` anywhere breaks the guarantees for everything it touches; only review and convention enforce it.
- **Siblings must honour the context.** `errgroup` cancels; it cannot stop a task that ignores cancellation (Chapter 2). A group containing one deaf task takes as long as that task.
- **Panics crash the process** unless a boundary converts them — and in the gap between unwinding and exit, `Wait` can report success (measured, 22% and 44% of runs on two machines), and `main` can even exit with status 0.
- **First error only.** Diagnostic information from later failures is dropped unless you collect it.
- **Group-per-component in `main` couples lifetimes.** One component's permanent failure stops the service — which is usually right, and occasionally wrong for truly optional components (a metrics exporter). Those get a `Run` that logs and retries rather than returning.

## Experiment

The claims under test: *only a group with a cancelling context gives all three of: no leaks, errors reaching the caller, early stop of siblings; panics are not propagated, and `Wait` can return success first.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab sh -c '
  go build -o /tmp/structlab ./05-go-concurrency/structlab &&
  /tmp/structlab && /tmp/structlab -runs 200'
```

Predict, then measure:

1. Make one of the healthy subtasks ignore its context (plain `time.Sleep`). Predict when `errgroup.WithContext` returns now.
2. Replace `errgroup.WithContext` with a plain `errgroup.Group` (no context). Which guarantee disappears, and what does the timing show?
3. In the panic child, add a 10 ms `time.Sleep` after `g.Wait()` returns and before printing. Predict how often `Wait returned: <nil>` appears in 200 runs (`-runs 200` counts for you). Then explain why a caller that does real work after `Wait` is *more* exposed than the lab suggests.
4. Start a goroutine inside an `http.HandlerFunc` that panics, run the server, and send one request. Confirm the whole server exits. Then wrap it with `safe` and confirm it doesn't.
5. Build the "structured service" `main` above with three toy components, make one return an error after 2 s, and verify the others stop and the process exits non-zero within your shutdown budget.

## Exercises

1. **Diagnose.** Both opening stories. For each, name the missing guarantee and the one-line change that restores it.
2. **Review.** What guarantees does this function provide, and which are missing?

   ```go
   func (s *Search) Query(ctx context.Context, q string) ([]Hit, error) {
       var mu sync.Mutex
       var hits []Hit
       var wg sync.WaitGroup
       for _, shard := range s.shards {
           wg.Add(1)
           go func() {
               defer wg.Done()
               h, err := shard.Search(ctx, q)
               if err != nil {
                   log.Printf("shard %s: %v", shard.Name, err)
                   return
               }
               mu.Lock()
               hits = append(hits, h...)
               mu.Unlock()
           }()
       }
       wg.Wait()
       return hits, nil
   }
   ```

3. **Design.** Rewrite `Query` so that it returns partial results when at most one shard fails, fails fast when two or more fail, and never leaves a shard query running after it returns. Say which parts `errgroup` gives you and which you write.
4. **Reasoning.** Explain, from `errgroup`'s source, why `Wait` can return `nil` while a task is panicking, and why propagating the panic to `Wait` instead would, per the comment in the source, "risk deadlocks that hide the panic entirely".
5. **Policy.** For each of these, choose "let it crash" or "convert to error", and justify: a goroutine parsing a user-uploaded file inside a request; a background compaction goroutine in a storage engine; a fan-out to three internal services inside a request; a goroutine applying a Raft log entry to a state machine.

## Common misconceptions

- **"`WaitGroup` is structured concurrency."** It gives no-leak and nothing else. Measured: the error needed hand plumbing, and siblings ran their full second after the failure (1.001 s vs 11 ms).
- **"`errgroup` propagates panics."** It deliberately does not; the source explains why. A panic crashes the process and the caller's `recover` never sees it — 200 of 200 runs. (If `main` returns right after `Wait`, the process may even end with status 0 first.)
- **"If `Wait` returned `nil`, everything succeeded."** In 44 of 200 runs it returned `nil` while a task was in the middle of panicking.
- **"`net/http` recovers panics, so handlers are safe."** In the handler's goroutine only. A goroutine the handler starts can crash the server.
- **"`errgroup` returns all the errors."** The first one; use `errors.Join` over a per-task slice when you need them all.
- **"Structured concurrency is an academic idea."** Kotlin, Swift, Python's Trio, and Java have built it into the language or standard library; in Go it is a discipline that `errgroup` makes cheap.

## Interview perspective

"Fan out to N services and combine the results" is a staple, and the strong answer is structured by default: `errgroup.WithContext`, a bound (`SetLimit`, Chapter 3), results in an indexed slice, a decision about partial failure, and — the part that distinguishes senior answers — a stated panic policy for the goroutines, because `net/http` does not cover them. Citing Smith's essay, or saying "no goroutine outlives the function that started it" as the rule you review against, shows you have a principle rather than a set of idioms. Being able to explain `errgroup`'s implementation in four fields is a good sign you have read the code you depend on.

## Solution to the prediction

(a) **Bare `go`** returns **immediately**, reports **no error**, and leaves **8 goroutines running**. (b) **`WaitGroup`** returns after **1.001 s** — it waits for every subtask, including the seven that could have stopped — and the error reaches the caller only because the lab plumbed it by hand; **0 goroutines** left. (c) **`errgroup.WithContext`** returns after **11 ms** with the error and **0 goroutines** left: the failure cancelled the shared context and the siblings stopped. And **no**, the caller's `recover` never catches a panic in a group's goroutine — the process crashed in 200 of 200 runs — and in 44 of those runs `Wait` returned `nil` to the caller first, because the panicking goroutine's deferred `Done` released it during unwinding. A `main` that ends right there can win the race and exit with status 0.

## Summary

- Structured concurrency: every task runs in a scope that does not exit until all its tasks have finished, errors reach the scope's caller, a failure cancels siblings, and crashes propagate to the scope.
- Measured: bare `go` gives none of it (instant return, error lost, 8 goroutines leaked); `WaitGroup` gives no-leak only (1.001 s, error by hand); `errgroup.WithContext` gives the first three (11 ms, error, nothing left).
- `errgroup` is a `WaitGroup`, a `sync.Once`, `context.WithCancelCause`, and a semaphore channel. The first error wins and becomes the context's cause; use `errors.Join` when you need them all.
- Go deliberately does not propagate panics across goroutines. A panic in a task crashes the process, `recover` in the caller never sees it, and `Wait` can return `nil` first (44 of 200 runs); a program that ends right after it exits with status 0 (408 of 1,000). `WaitGroup.Go` closes this gap since Go 1.26, `errgroup` doesn't. Choose a policy per boundary: let it crash, or convert to an error with the stack. `net/http` covers only the handler's own goroutine.
- Make structure a review rule: every `go` is inside a group or a component with a waiting `Close`. Run long-lived components as `Run(ctx) error` in one group in `main`, so the service fails and stops as a unit.

## Further reading

- [Notes on structured concurrency, or: Go statement considered harmful](https://vorpus.org/blog/notes-on-structured-concurrency-or-go-statement-considered-harmful/) — Nathaniel J. Smith (essay, 2018). The argument, the nursery abstraction, and why its author thinks the `go` statement is the problem.
- [`golang.org/x/sync/errgroup`](https://pkg.go.dev/golang.org/x/sync/errgroup) — source (source). 151 lines; the panic comment and its linked issues are worth reading in full.
- [JEP 453: Structured Concurrency](https://openjdk.org/jeps/453) — OpenJDK (design document, 2023). How a mainstream language put the idea into its standard library, including the policies for failure and cancellation Go leaves to you.
