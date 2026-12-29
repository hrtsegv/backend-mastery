---
title: "The compiler and the runtime"
description: What the toolchain does between your source and the instructions that run — the pipeline, inlining and why it matters more than it looks, devirtualization, and how to ask the compiler what it decided.
---

# The compiler and the runtime

A team extracts a three-line helper into its own function for readability, and a hot path gets 15% slower — the helper stopped being inlined, and with it went the escape analysis that had been keeping an object on the stack. Another team adds a logging call inside a loop and the loop's allocation rate triples, because the value passed to the logger now escapes. A third is told that "interface calls are slow" and rewrites working code, when the compiler had already been devirtualizing every one of those calls.

Every one of those is a *compiler* decision, made silently, and every one is visible with a flag. This module is about the Go runtime — the scheduler, the garbage collector, the memory model — but the runtime does not act alone: what the compiler decides about your code determines what the runtime has to do with it at all. This chapter is the pipeline, the two decisions that matter most (inlining and escape analysis), and how to ask what was decided rather than guess.

:::tip[Predict first]
Three versions of the same operation: a direct call on a concrete type, a call through an interface with exactly one implementation in the program, and a call through an interface whose dynamic type genuinely varies. Rank them by cost, and estimate the ratio between the fastest and the slowest. Then: does adding a `fmt.Println` inside a function change whether that function can be inlined?
:::

## The pipeline

`go build` runs a sequence you can inspect at every stage:

1. **Parse** source into an AST; **type-check** it; convert it to the compiler's own tree, the IR.
2. **Devirtualize and inline**, on that tree — replace a call with the callee's body, when the callee is known and small enough (below).
3. **Escape analysis**, still on the tree — decide, for each value, whether it can live on the stack or must go to the heap (Chapter 3).
4. **Build SSA** — static single assignment form, where the remaining optimization happens, in 57 passes in Go 1.26: constant folding, dead code elimination, common subexpression elimination, bounds-check elimination.
5. **Lower** SSA to machine instructions for the target architecture; allocate registers; emit assembly. (These are the later ones of the 57 passes.)
6. **Link** — combine packages and the runtime into one binary.

The order of 2 and 3 matters for this chapter: escape analysis sees the code *after* inlining. A decision about inlining is therefore also a decision about allocation.

Step 6 is worth a sentence: **the runtime is linked into every Go binary**. The scheduler, the garbage collector, the memory allocator, the netpoller (Module 02's Chapter 6) — they are Go code compiled into your program, not a separate VM or a shared library. That is why a Go binary is several megabytes, why it has no external dependency, and why "the runtime" is something you can read the source of and, in this module, will.

The flags that show each stage:

```bash
go build -gcflags='-m'          # inlining and escape decisions (add -m -m for reasons)
go build -gcflags='-S'          # the generated assembly
go build -gcflags='-d=ssa/check_bce/debug=1'   # bounds-check elimination
GOSSAFUNC=FuncName go build .   # an HTML dump of every SSA pass for one function
go tool objdump -s 'pkg\.Func' ./binary        # disassemble a compiled function
go tool compile -bench=/dev/stdout x.go        # where compile time went
```

`GOSSAFUNC` is the spectacular one: it writes `ssa.html` showing the function after each of those passes, with the final assembly. You will not need it often, but the first time a loop is mysteriously fast or slow, it shows exactly what the compiler did.

## Inlining, and why it matters more than it looks

Inlining replaces a call with the callee's body. The obvious benefit is removing the call overhead — a few nanoseconds. The much larger benefit is that **inlining enables every other optimization**: once the body is in the caller, the compiler can constant-fold the arguments, eliminate branches that are now provably dead, keep values in registers, and — critically — run escape analysis across the merged code, which is how a value that "escapes" into a function can turn out not to escape at all.

Go's inliner is deliberately conservative. It works on a **cost budget**: each node in the function's AST costs roughly one unit, and a function whose body exceeds **80 units** is not inlined (**[Implementation detail]**, `cmd/compile/internal/inline`; the budget and the rules change between releases). Some constructs make a function non-inlinable outright. The list has shrunk over the years: in Go 1.26 a function that contains `defer`, `go`, or `recover` is never inlined, while loops, `select`, closures, type switches, and `range` over a function no longer block it. Size blocks the rest. A call that is not itself inlined costs **57 units plus its arguments**, so one `fmt.Println` nearly uses up the budget: a function whose whole body is `fmt.Println(*p)` costs 82 and is rejected. That is the answer to the second prediction, and it is the mechanism behind "I added a log line and it got slower".

Ask, rather than guess:

```bash
go build -gcflags='-m' ./04-go-runtime/escape 2>&1 | grep 'can inline\|cannot inline'
```

```
escape.go:14:6: can inline Point.Area
escape.go:17:6: can inline NewPoint
escape.go:23:6: can inline Sum
escape.go:64:6: can inline ClosureLocal
escape.go:66:7: can inline ClosureLocal.func1
```

`-m -m` adds the reason, including the cost when a function is rejected (`function too complex: cost 95 exceeds budget 80`), which tells you exactly how much you would have to remove.

Two practical consequences. **Do not manually inline for speed** — write the small function and let the compiler decide; it is right more often than you are, and the readable version is usually the fast one. But **do check** when a hot path regresses after a refactor: `-m` is a two-second diagnosis. And if a function *must* be inlined and is just over budget, the fix is to split the cold part out (the "outlined slow path" pattern — `sync.Once.Do` in Module 01's expedition does exactly this: the fast path stays tiny and inlinable, and the slow path is a separate `doSlow`).

## Devirtualization: the compiler beats your intuition

An interface method call is an indirect call through the itab (Chapter 2), which cannot be inlined — *unless* the compiler can prove which concrete type is behind the interface, in which case it replaces the indirect call with a direct one and then inlines it. That is **devirtualization**, and it is why the received wisdom "interfaces are slow" is often wrong.

The compiler tells you directly. Building the benchmarks of `projects/labs/04-go-runtime/dispatch` with `-m`:

```
dispatch_test.go:35:15: devirtualizing a.Add to *Counter
dispatch_test.go:35:15: inlining call to (*Counter).Add
```

Line 35 is an *interface* call. The compiler proved the dynamic type, rewrote the indirect call as a direct one, and then inlined it — two optimizations, the second only possible because of the first.

Measuring it needs care, because a single method call is one or two nanoseconds and a benchmark at that scale measures mostly itself. So do the work 1,024 times per iteration instead, and compare four shapes that differ in exactly one respect each (`projects/labs/04-go-runtime/dispatch`, summing 1,024 elements):

```
SumConcrete-16          1.592µ ± 3%     // []int, direct calls
SumGeneric-16           1.516µ ± 1%     // the same loop, generic over ~int | ~float64
SumPointers-16          1.727µ ± 1%     // []*Counter, scattered on the heap, direct calls
SumInterface-16         7.817µ ± 1%     // []Adder, same objects, indirect calls
```

`SumPointers` and `SumInterface` walk *the same 1,024 heap objects*; the only difference is whether the call goes through an itab. So the dispatch cost is **4.5×**, cleanly separated from memory layout — and generics cost nothing at all here (0.95×, Chapter 9 explains when they do).

The lesson is not "interfaces are free" and not "interfaces are slow". It is that **the cost depends on what the compiler can prove**: a call site whose type it can pin down becomes a direct, inlinable call, and one it cannot stays an indirect call at roughly 4.5× in a tight loop — and you can check which you have with `-m` instead of believing folklore.

:::warning[About this module's absolute numbers]
This machine — Windows 11, Go 1.26, i7-11850H, `GOMAXPROCS=16` — is a laptop, and it moves between two clock regimes roughly 2.5–3× apart depending on power state and thermals. Ratios measured *within one run* are stable to a few percent and reproduce across regimes; absolute nanoseconds do not. Every comparison in this module is therefore stated as a ratio, and Chapter 11 turns this annoyance into the chapter on measuring things properly. If you want to know which regime a run was in, run `projects/labs/01-foundations/ladder` first: an uncontended atomic add reads ~7 ns in the fast regime and ~21 ns in the throttled one.
:::

## Reading assembly, briefly

You will rarely need to, and when you do it is usually to answer one specific question: did the bounds check get eliminated, did this value stay in a register, did that call get inlined. The workflow:

```bash
go build -gcflags='-S' ./pkg 2>&1 | less        # assembly for the whole package
go tool objdump -s 'main\.hotFunc' ./binary     # one function from the built binary
```

What to look for, in order of usefulness: `CALL` instructions (a call you expected to be inlined is still there), `runtime.` calls (`runtime.newobject` = a heap allocation, `runtime.growslice` = a slice reallocation, `runtime.mapaccess` = a map lookup, `runtime.convT64` = interface boxing — Chapter 9), and `panicIndex`/`panicSliceB` (a bounds check that was *not* eliminated). Seeing `runtime.newobject` in a loop you believed was allocation-free is the fastest possible confirmation of an escape-analysis surprise.

Bounds-check elimination deserves a mention because it is the optimization people most often defeat by accident: the compiler removes the check when it can prove the index is in range. `for i := range s { s[i]... }` proves it; `for i := 0; i < n; i++ { s[i]... }` with an unrelated `n` does not. `-d=ssa/check_bce/debug=1` lists every check that survived.

## What the runtime adds

The compiler emits calls into the runtime for everything that cannot be done with plain instructions, and knowing the names makes both assembly and profiles readable:

| Runtime function | Emitted for | Chapter |
|---|---|---|
| `runtime.newobject`, `runtime.makeslice`, `runtime.makemap` | heap allocation | 3, 4 |
| `runtime.growslice` | `append` beyond capacity | 2 |
| `runtime.mapaccess1`, `runtime.mapassign` | map operations | 2 |
| `runtime.convT64`, `runtime.convTstring`, `runtime.convTslice` | boxing a value into an interface | 9 |
| `runtime.gcWriteBarrier` | a pointer write while the GC is marking | 4 |
| `runtime.morestack` | the stack must grow | 3 |
| `runtime.chansend`, `runtime.chanrecv`, `runtime.selectgo` | channel and select operations | 6 |
| `runtime.lock2`, `internal/sync.runtime_SemacquireMutex` | mutex contention | 7 |
| `runtime.mallocgc` | the allocator, under all of the above | 4 |

When a CPU profile (Chapter 11) is topped by `runtime.mallocgc` and `runtime.gcWriteBarrier`, the program is allocation-bound, not compute-bound — and the fix is upstream, in what the compiler was forced to put on the heap.

## Version dependence, and how to be honest about it

Everything in this chapter is **[Implementation detail]**: the inlining budget, the devirtualization cases, which constructs block inlining, the SSA passes. None of it is in the language specification, all of it has changed across releases, and all of it will change again. Two consequences for how you work:

- **Never build correctness on it.** A program that is correct only because a value happened to stay on the stack is not correct.
- **Re-measure on the version you ship.** A performance claim from a blog post about Go 1.19 may be false on 1.26 — the compiler may have fixed it, or changed the trade-off. Every number in this module names Go 1.26 for that reason.

The stable parts are the *language specification* and the *memory model* (Chapter 8) — those you may rely on, and the distinction between "the spec guarantees this" and "the current compiler does this" is one of the most useful habits this module builds.

## Experiment

The claim under test: *inlining and devirtualization are visible, and they decide costs you would otherwise guess at.*

```bash
cd projects/labs
go build -gcflags='-m' ./04-go-runtime/escape 2>&1 | grep 'inline'
go test -c -o /dev/null -gcflags='-m -m' ./04-go-runtime/dispatch 2>&1 |
  grep -i 'devirtual\|inlin' | head
go test ./04-go-runtime/dispatch -run '^$' -bench 'Concrete|Interface|Reflect' -count 6
GOSSADIR=/tmp/ssa GOSSAFUNC=SumIface go test -c -o /dev/null ./04-go-runtime/dispatch
```

`dispatch` contains only test files, so `go build` has nothing to compile there; `go test -c` compiles the tests without running them. The last command prints the path of the HTML file; open it.

Predict, then look:

1. Add a `fmt.Println` to `Sum` in `escape.go` and re-run `-m`. Is it still inlinable? What does `-m -m` report as the cost?
2. Make `InterfacePolymorphic`'s slice contain only `*Counter` (one type). Does the benchmark speed up to the monomorphic number? Does `-m` report devirtualization?
3. Find a `CALL runtime.newobject` in the assembly of a function you believed did not allocate (`-gcflags='-S'`). Then confirm with `-benchmem`.

## Exercises

1. **Debugging.** A hot function regressed 15% after a refactor that extracted a helper. Give the two-command diagnosis, the likely mechanism (inlining budget, and what it took with it), and two fixes that keep the refactor.
2. **Reasoning.** Explain why inlining matters more for what it *enables* than for the call overhead it removes. Use escape analysis as the example.
3. **Reading.** In `cmd/compile/internal/inline/inl.go`, find the inlining budget constant and the list of things that make a function non-inlinable in your Go version. How does the list differ from what this chapter says?
4. **Measurement.** Take a hot function from a service you operate. Check with `-m` whether it is inlined, whether anything it calls is devirtualized, and whether `-S` shows `runtime.newobject`. Write down one thing you learned that you would have guessed wrong.

## Common misconceptions

- **"Interface calls are slow."** A monomorphic interface call is devirtualized and inlined — measured at the same cost as a concrete call. Only call sites whose type the compiler can't prove pay for the indirect call (4.5× in a tight loop).
- **"Inlining just saves the call overhead."** It enables constant folding, dead-code elimination, and escape analysis across the boundary; the second-order effects dominate.
- **"I should inline hot functions by hand."** Write the small function; check with `-m`. Manual inlining makes code worse and is usually unnecessary.
- **"The compiler's optimizations are guaranteed."** They are implementation details that change between releases; the spec and the memory model are what you may rely on.
- **"Adding a log line can't change performance."** It can push a function over the inlining budget and make its arguments escape — two effects, both measurable with `-m`.

## Interview perspective

Compiler questions at Go shops are usually a probe for whether you measure or believe: "are interfaces expensive?" (it depends on devirtualization — here is how to check), "why did this get slower after a refactor?" (inlining budget, escape analysis), "how do you know this doesn't allocate?" (`-m`, `-benchmem`, `-S` for `runtime.newobject`). Strong answers name the flag that answers the question; weak answers recite folklore.

## Solution to the prediction

Concrete and monomorphic-interface calls cost **the same**, because the compiler devirtualizes the interface call and inlines it. A call whose type it can't prove costs **4.5×** in the loop above: a real indirect call that can't be inlined. (Reflection, which wasn't in the question, is slower by two to three orders of magnitude: 434 ns for one call in Chapter 9.) And yes, adding `fmt.Println` nearly always stops a small function from being inlined: no rule forbids it, but the call costs 57 of the 80 units before its arguments are counted — and losing inlining can also lose the escape analysis that kept values on the stack.

## Summary

- The toolchain parses, type-checks, devirtualizes and inlines, runs escape analysis, builds and optimizes SSA, emits machine code, and links the runtime into every binary.
- Inlining runs on a cost budget (~80 units, **[Implementation detail]**); its main value is enabling constant folding, dead-code elimination, and escape analysis across the call boundary — which is why a refactor or an added log line can cost more than the call it added.
- Devirtualization turns a monomorphic interface call into a direct, inlinable call: measured at the same cost as a concrete call, where an indirect call costs 4.5× in a tight loop and reflection two to three orders of magnitude.
- `-m`, `-m -m`, `-S`, `GOSSAFUNC`, and `objdump` answer "what did the compiler decide" in seconds; `runtime.newobject`, `growslice`, `convT64`, and `gcWriteBarrier` are the names to look for.
- All of it is implementation detail that changes between releases: never rely on it for correctness, always re-measure on the version you ship.

## Further reading

- [The Go compiler's README and `cmd/compile` documentation](https://github.com/golang/go/blob/go1.26.6/src/cmd/compile/README.md) — the Go source (docs/source). The pipeline stage by stage, written by the people who maintain it; the SSA README explains what `GOSSAFUNC` shows you.
- [Inlining optimisations in Go](https://dave.cheney.net/2020/04/25/inlining-optimisations-in-go) — Dave Cheney (blog). The clearest explanation of the cost budget and why inlining enables other optimizations; dated on specifics, right on the model.
- [Profile-guided optimization](https://go.dev/doc/pgo) — go.dev/doc/pgo (docs). Profile-guided optimization uses a profile to devirtualize and inline more aggressively; worth knowing exists, and a natural follow-on to this chapter.
