---
title: "Stack versus heap"
description: How the compiler decides where a value lives, the escape-analysis rules and their surprises, why "does not escape" is not the same as "on the stack", contiguous stacks and what growing one costs, and what a goroutine actually costs.
---

# Stack versus heap

A hot path allocates on every request and nobody can see why: the code creates a small struct, uses it, and drops it. A team "optimizes" by passing a pointer instead of a value and the allocation count goes *up*. A service with 100,000 goroutines uses 800 MB more memory than the "goroutines start at 2 KB" arithmetic predicts. A benchmark proves a function allocates nothing; in production the same function allocates on every call.

Where a value lives — stack or heap — is decided by the compiler, per value, by **escape analysis**, and it is the single largest lever on a Go program's allocation rate, which is in turn the largest lever on GC cost (Chapter 4). This chapter is the rules, the surprises, and the two measurements that make the last two stories above make sense.

:::tip[Predict first]
For each, does the value go on the stack or the heap? (a) `p := Point{1,2}; return p.X + p.Y`. (b) `p := &Point{1,2}; return p.X + p.Y`. (c) `func New() *Point { p := Point{1,2}; return &p }`. (d) `b := make([]byte, 64)` used locally. (e) `b := make([]byte, n)` where `n` is a function parameter, used locally. Then: 100,000 goroutines parked on a channel — how much memory?
:::

## The two places

The **stack** is per-goroutine, grows and shrinks with the call chain, and costs essentially nothing: allocating is moving a pointer, freeing is returning from the function, and the garbage collector never looks at it. The **heap** is shared, requires the allocator to find space, and — the expensive part — must be traced and reclaimed by the GC (Chapter 4).

So the compiler puts values on the stack whenever it can prove that is safe. "Safe" means one thing: **the value must not be reachable after the function returns**, because the stack frame is gone. Proving that is **escape analysis**.

Note what does *not* decide it. Not `new` versus a literal — both can be stack-allocated. Not whether you take the address — taking `&x` is fine as long as the pointer does not outlive the frame. Not the type. The single question is *lifetime*, and the compiler answers it by following pointers.

## The rules, as the compiler applies them

A value escapes to the heap if the compiler cannot prove it dies with the frame. The cases you meet in practice:

| Situation | Escapes? | Why |
|---|---|---|
| Value used only locally | no | dies with the frame |
| Address taken, used only locally | **no** | the pointer dies with the frame too |
| Pointer returned from the function | **yes** | outlives the frame |
| Stored into a global, or into something reachable from one | yes | outlives the frame |
| Sent on a channel | yes | another goroutine may hold it |
| Captured by a closure that escapes | yes | the closure outlives the frame |
| Assigned through a pointer parameter (`*dst = &x`) | yes | the caller keeps it |
| Passed to a function the compiler cannot see (indirect/interface call it cannot devirtualize) | yes, conservatively | it cannot prove what the callee does |
| Too large for the stack | yes | there is a size limit |
| Size not known at compile time | usually yes | the frame's size must be known |

Measured, from `projects/labs/04-go-runtime/escape` (`go build -gcflags='-m'`):

```
escape.go:18:2:  moved to heap: p                      // NewPoint returns &p
escape.go:23:10: p does not escape                     // Sum(p *Point) just reads it
escape.go:29:7:  &Point{...} does not escape           // Local() takes an address, uses it locally
escape.go:42:21: Point{...} does not escape            // boxed into an interface, but devirtualized
escape.go:48:27: n escapes to heap                     // passed to fmt (interface{} + reflection)
escape.go:53:11: make([]byte, 64) does not escape      // constant size, local use
escape.go:72:2:  moved to heap: x                      // captured by a returned closure
escape.go:78:8:  &Point{...} escapes to heap           // sent on a channel
```

And the allocation counts that confirm them:

```
NewPoint-16        1 allocs/op   16 B/op
Local-16           0 allocs/op    0 B/op
ViaInterface-16    0 allocs/op    0 B/op
ToFmt-16           1 allocs/op    5 B/op
SmallSlice-16      0 allocs/op    0 B/op
ClosureLocal-16    0 allocs/op    0 B/op
ClosureEscapes-16  2 allocs/op   24 B/op
```

Two of these are the answers people get wrong. **`Local()` takes the address of a local struct and allocates nothing** — taking `&` does not mean the heap. And **`ViaInterface` boxes a value into an interface and allocates nothing**, because the compiler devirtualized the call (Chapter 1) and the box never had to exist. Conversely, **`ToFmt` allocates for an `int`**, because passing anything to `fmt` puts it in an `interface{}` that the compiler must assume escapes — which is why logging in a hot path is an allocation source (Chapter 1's inlining story, from the other side).

## "Does not escape" is not "on the stack"

Here is the subtlety that the measurement forced, and it is worth the chapter on its own.

`make([]byte, n)` with a non-constant `n` is reported by `-m` as **"does not escape"** — and it *still allocates on the heap at run time*, because the frame's size must be known at compile time and `n` is not. Escape analysis answers "does this outlive the frame?"; the *stack allocation* additionally requires a compile-time-known, bounded size. Measured:

```
DynamicSlice-16       (constant 64 passed)     0 B/op
DynamicSliceVar-16    (package var = 64)      64 B/op
DynamicSliceBig-16    (package var = 1 MiB)  1.000Mi B/op
```

The first row is also a lesson in its own right: passing the *constant* 64 let the compiler inline the function, constant-fold `n`, and stack-allocate — so **the benchmark measured something that would not happen in production**, where the size comes from a variable. A benchmark that passes constants where the real code passes variables measures a different program. (Module 01's Chapter 9 hygiene rule "make sure the work actually happens" has a sibling: *make sure the work is the same work*.)

So the mental model is two questions, not one: **does it outlive the frame?** (escape analysis) and **is its size known and small enough?** (stack allocation). A value needs "no" and "yes" to stay on the stack.

## The stack itself: contiguous, growable, copied

A goroutine's stack starts small — **2 KiB** (**[Implementation detail]**) — and grows on demand. Go uses **contiguous stacks**: when a function's prologue detects that the remaining stack is insufficient, it calls `runtime.morestack`, which allocates a new stack **twice the size**, **copies the old one into it**, adjusts every pointer that pointed into the old stack, and resumes. Shrinking happens during garbage collection, when a stack using less than a quarter of its space may be halved.

Copying the stack is why Go can have cheap goroutines *and* no stack-overflow-by-default: the stack is not a fixed reservation (the thread-per-connection model in Module 02's Chapter 6 reserved ~12 MB of address space per thread), it is a right-sized allocation that moves. The cost is that **pointers into the stack must be findable and adjustable**, which is why Go does not let you keep a C-style pointer into a stack frame across the boundary, and why `unsafe` tricks involving stack addresses are so dangerous.

What growth costs, measured:

```
StackDepth10000-16          126.5µ     // deep call on an already-grown stack
StackGrowthRepeated-16      729.2µ     // the same call in a fresh goroutine each time
```

The same work costs **5.8× more** (a repeat run on a different day gave 127.2 µs and 692.0 µs — 5.4×, so treat the effect as “between five and six times”) when the goroutine must grow its stack from 2 KiB up to the depth-10,000 size on the way down — roughly nine doublings, each copying everything so far. Once grown, the stack stays grown (until a GC shrinks it), so the cost is paid once per goroutine, not per call. The practical consequence: a goroutine-per-request server whose handler recurses deeply, or uses large stack frames, pays this on every request, because every request gets a fresh goroutine with a fresh 2 KiB stack. Deep recursion and large stack-allocated arrays are the two ways to trigger it.

Per-frame cost for an already-grown stack is small and linear — about 12–15 ns per frame in the same measurement, which is function-call overhead, not stack machinery.

## What a goroutine actually costs

Now the third opening story, and the answer to the second prediction. "Goroutines start at 2 KiB" is true and misleading. Measured — 100,000 goroutines, each running a closure with a `defer` and parked on a channel receive:

```
at start                                 goroutines=      2  StackInuse=    0.2 MB
100000 goroutines parked on a channel    goroutines= 100002  StackInuse=  781.5 MB
    8.00 KB of stack per goroutine
after they exit + GC                     goroutines=      2  StackInuse=    9.2 MB
```

**8 KiB each, not 2** — because these goroutines *ran* before parking, and running grew their stacks past the initial 2 KiB (the closure, the `defer`, the channel receive). 100,000 goroutines is **781 MB of stack**, and that memory appears in `StackInuse`, not `HeapAlloc` — so a service with many goroutines shows the cost in a runtime metric most dashboards do not plot, and its heap profile (Chapter 11) will not show it at all. That is the reconciliation with Module 02's virtual-memory chapter: goroutine stacks are part of the process's RSS but not part of the Go heap.

Note also the last line: after all 100,000 exited and a GC ran, `StackInuse` settled at 9.2 MB rather than 0.2 — the runtime keeps freed stacks in per-P and global pools for reuse rather than returning them immediately.

And creation itself: **~900 ns** for a create-park-finish cycle in isolation (`BenchmarkGoroutineCreate`), rising to ~5 µs each when creating 100,000 at once under scheduler contention. Cheap — three orders of magnitude cheaper than a thread (Module 02's Chapter 1) — but not free, and "just spawn a goroutine per item" over millions of items is a real cost.

## Reducing allocations, in order of leverage

Given all of the above, the interventions that actually work, most valuable first:

1. **Pre-size slices and maps** (`make([]T, 0, n)`) — turns log-many growth allocations into one (Chapter 2).
2. **Return values, not pointers**, for small structs that the caller does not need to retain — the pointer is what forces the escape.
3. **Avoid `interface{}`/`any` in hot paths** — boxing allocates (Chapter 9), and `fmt` is the most common offender. Structured logging with typed fields exists partly for this.
4. **Reuse buffers** — `sync.Pool` (Chapter 7) or a per-worker scratch buffer, when profiling shows a specific allocation dominating.
5. **Reduce pointer density** — `[]Item` beats `[]*Item` for GC scanning as well as allocation (Chapters 2, 4).

And the anti-pattern, because it is common: **passing pointers "to avoid copying" small structs makes things worse** — it forces the value to the heap (escape), costs an allocation and GC work, and adds an indirection, all to avoid copying 16 bytes that would have been two register moves. Copy small values; pass pointers when you need to mutate or when the value is genuinely large. The second opening story is exactly this.

## Experiment

The claim under test: *taking an address does not mean the heap; "does not escape" does not mean stack; stack growth costs 5.8×; a goroutine costs 8 KB in practice.*

```bash
cd projects/labs
go build -gcflags='-m' ./04-go-runtime/escape 2>&1 | grep -E 'escape|heap'
go test ./04-go-runtime/escape -run '^$' -bench . -benchmem -count 6
go test ./04-go-runtime/stacks -run TestGoroutineCost -v
go test ./04-go-runtime/stacks -run '^$' -bench 'StackDepth10000|StackGrowthRepeated' -count 6
```

Predict, then look:

1. Write ten small functions and predict each one's escape behaviour before running `-m`. Score yourself. The ones you get wrong are the rules worth re-reading.
2. Change `Sum(p *Point)` to store `p` in a package-level variable. Re-run `-m` — what changed, and did the *caller's* allocation count change too?
3. In `stacks`, change `recurse`'s frame padding from `[64]byte` to `[8]byte` and re-run `StackGrowthRepeated`. Does the growth cost fall? Why?
4. Run `TestGoroutineCost` with the goroutine body changed to a bare `<-stop` (no closure variables, no defer). Does the per-goroutine stack drop toward 2 KiB?

## Exercises

1. **Estimation.** A service runs one goroutine per connection with 50,000 connections, each goroutine running a handler that uses ~6 KiB of stack. Estimate `StackInuse`. Which runtime metric would show this, and would a heap profile?
2. **Debugging.** A function's benchmark reports 0 allocs/op but production profiles show it allocating heavily. Give three mechanisms that produce this discrepancy (one of them is in this chapter's measurements) and how you would confirm each.
3. **Code review.** A colleague changes `func process(c Config)` to `func process(c *Config)` "to avoid copying" a 48-byte struct. Assess the change: what does it cost, what does it save, and what would make it the right call?
4. **Reasoning.** Explain why Go can grow stacks by copying when C cannot, and what that implies about holding pointers into a goroutine's stack from outside it.

## Common misconceptions

- **"Taking a pointer allocates."** Only if the pointer outlives the frame. Measured: `&Point{}` used locally allocates nothing.
- **"`-m` saying 'does not escape' means stack."** It means it does not outlive the frame; a size not known at compile time still goes to the heap. Measured: `make([]byte, n)` with a variable `n` allocates 64 B while `-m` says "does not escape".
- **"Goroutines cost 2 KB."** 2 KiB is the *initial* stack; goroutines that run grow. Measured at 8 KiB each for 100,000 realistic goroutines — 781 MB.
- **"Goroutine stacks show up in the heap profile."** They are in `StackInuse`, not `HeapAlloc`; a heap profile will not show them.
- **"Passing pointers is faster than copying."** For small structs it is usually slower: it forces a heap allocation, adds GC work, and adds an indirection.

## Interview perspective

Escape analysis is a favourite because it separates people who have measured from people who have read: "when does a value go on the heap?" (lifetime, not `&`, not `new`), "how would you find out?" (`-gcflags=-m`, `-benchmem`), "why did passing a pointer make it slower?" (escape → allocation → GC). The goroutine-cost question — "what does a goroutine cost, and where does that memory show up?" — catches almost everyone who has only read the "2 KB" number.

## Solution to the prediction

(a) **Stack** — used locally. (b) **Stack** — taking the address does not force the heap; the pointer dies with the frame (measured: 0 allocs). (c) **Heap** — the pointer outlives the frame (`moved to heap: p`, 1 alloc). (d) **Stack** — constant size, local use (0 allocs). (e) **Heap** — escape analysis says "does not escape", but the size is not known at compile time, so it is heap-allocated anyway (measured: 64 B/op). 100,000 goroutines parked on a channel: **~781 MB**, about 8 KiB each — not 200 MB — because goroutines that have run have grown past the 2 KiB initial stack, and the memory appears in `StackInuse`, not the heap.

## Summary

- The compiler puts a value on the stack unless it can escape the frame; `&` does not force the heap, `new` does not, and the type does not — only lifetime does.
- "Does not escape" and "stack-allocated" are different: a size unknown at compile time goes to the heap regardless (measured 0 B/op with a constant, 64 B/op with a variable — and the constant-argument benchmark was measuring a different program).
- Stacks start at 2 KiB, grow by doubling and *copying* (adjusting pointers), and shrink during GC; paying growth in a fresh goroutine cost 5.8× the same work on a grown stack.
- 100,000 realistic goroutines cost ~8 KiB each — 781 MB of `StackInuse`, invisible to heap profiles; creation is ~900 ns in isolation.
- Highest-leverage allocation fixes: pre-size, return values not pointers for small structs, keep `any`/`fmt` out of hot paths, reuse buffers, reduce pointer density — and do not pass pointers to "avoid copying" small structs.

## Further reading

- [Go escape analysis flags and the compiler's `escape.go`](https://github.com/golang/go/blob/go1.26.6/src/cmd/compile/internal/escape/escape.go) — the Go source (source). `-m -m` output plus the analysis code; the rules in this chapter are its behaviour, and reading the source is how you settle an argument about a specific case.
- [Contiguous stacks design document](https://go.dev/s/contigstacks) — Go design docs (docs, 2013). Why Go moved from segmented ("hot split") stacks to copying ones, and what pointer adjustment requires; the reasoning behind the 5.8× measurement.
- [A Guide to the Go Garbage Collector](https://go.dev/doc/gc-guide) — go.dev/doc/gc-guide (docs). The section on allocation and the heap goal connects this chapter's allocation rate to Chapter 4's GC frequency directly.
