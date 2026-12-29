---
title: "Interfaces, generics, reflection, unsafe"
description: What boxing allocates and when it does not, GC-shape stenciling and the dictionary that comes with it, what reflection really costs, and the four rules that make unsafe.Pointer legal.
---

# Interfaces, generics, reflection, unsafe

Four ways to write code that works on more than one type, in increasing order of power and decreasing order of the compiler's ability to help you. This chapter is about what each one costs and, more usefully, *where* the cost comes from — because in every case the expensive part is not the one people expect.

Chapter 2 gave you the data layout: an interface value is two words, `{itab, data}`. Chapter 1 showed the compiler removing interface dispatch entirely when it can prove the type. This chapter picks up from both.

:::tip[Predict first]
`n` is an `int` variable. Which of these allocate, and how much: `any(n)` when `n` is 42, `any(n)` when `n` is `1 << 20`, `any(s)` where `s` is a struct of 8 bytes, `any(ptr)` where `ptr` is a `*Counter`? And the constant, `any(1 << 20)`? Then: a generic function `F[T any](x T)` called with `*Counter` and with `*Doubler` — how many copies of `F` does the compiler emit? And called with `int` and `float64`?
:::

## Boxing: where the allocation comes from

Putting a value into an interface means making the two-word `{itab, data}` pair. The `data` word is a *pointer*. So a value that is not already a pointer has to be put somewhere that a pointer can point at — and if the interface value outlives the function, that somewhere is the heap (Chapter 3's rules; a box that doesn't escape sits on the stack and costs no allocation).

Measured (`projects/labs/04-go-runtime/dispatch`, boxing a value that varies every iteration):

```
BoxPointer-16     4.209n ± 10%      0 B/op    0 allocs/op   // *Counter
BoxSmallInt-16    4.452n ±  5%      0 B/op    0 allocs/op   // int in 0..255
BoxLargeInt-16    18.65n ±  6%      8 B/op    1 allocs/op   // int outside that range
BoxStruct-16      19.26n ±  8%      8 B/op    1 allocs/op   // struct{ n int }
BoxBigStruct-16   29.34n ±  8%     32 B/op    1 allocs/op   // struct{ A,B,C,D int }
```

Four rules explain every row:

- **A pointer boxes for free.** It already is a pointer; it goes straight into the `data` word. This is why `any(&x)` never allocates and `any(x)` might.
- **Constants box for free.** The compiler puts a read-only copy of the value into the binary and points at it. `any(1 << 20)` and `any("id")` allocate nothing, however often they run.
- **Small values box for free**, because the runtime keeps a `staticuint64s [256]uint64` table and `convT64` hands back `&staticuint64s[val]` when the value fits (**[Implementation detail]**, Go 1.26, `runtime/iface.go`). This is why boxing an HTTP status code or a small loop counter shows zero allocations and boxing a timestamp shows one — and why a microbenchmark using small numbers will tell you boxing is free when it is not. An 8-byte struct without pointers goes the same way, so `any(struct{ n int }{42})` is free too.
- **Everything else allocates**, sized to the value: 8 bytes for a one-word struct, 32 for a four-word one. `runtime.convT64`, `convTstring`, `convTslice`, and friends are the functions to look for in assembly and in a CPU profile.

The practical shape of this: a logging call `log.Info("x", val)` with a variadic `...any` boxes every argument. In a hot loop that is one allocation per argument per call, which is Chapter 4's allocation *rate* and therefore GC pressure. The fix is usually not to remove the logging but to make it conditional, or to use an API that takes typed arguments.

One more trap, worth its own sentence because it costs people hours: **a benchmark that boxes a constant measures nothing.** `sink = any(1 << 20)` in a loop shows 0 allocs/op, because the value was boxed at compile time. Put the same number into a variable the compiler can't see through and it's 8 bytes per iteration again, also when the variable never changes. The lab's benchmarks compute the value in every iteration for exactly this reason, and the comment saying so is in the source.

## Interface dispatch, separated from memory layout

The usual "interfaces are slow" benchmark compares a `[]int` with a `[]SomeInterface` and blames dispatch for a difference that is mostly *memory layout* — the interface slice is 1,024 pointers to scattered heap objects, the int slice is one contiguous array (Chapter 2). To isolate dispatch you need the same objects both ways:

```
SumConcrete-16          1.592µ ± 3%     // []int, contiguous
SumGeneric-16           1.516µ ± 1%     // same loop, generic
SumPointers-16          1.727µ ± 1%     // []*Counter, scattered, DIRECT calls
SumInterface-16         7.817µ ± 1%     // []Adder, THE SAME OBJECTS, indirect calls
SumInterfaceMixed-16    7.919µ ± 1%     // same, dynamic type alternating
```

`SumPointers` and `SumInterface` traverse identical heap objects in identical order. The only difference is the itab indirection, and it costs **4.5×** — about 6 ns per element on this machine. That is the honest number for interface dispatch in a tight loop, and it is large because the indirect call defeats inlining, which defeats everything downstream of inlining.

The negative result is as interesting: **`SumInterfaceMixed` is within 1.3% of `SumInterface`.** Alternating the dynamic type on every element — worst case for indirect-branch prediction — changed nothing measurable. The cost is the indirection and the lost inlining, not misprediction. If you have been avoiding heterogeneous interface slices for branch-prediction reasons, that concern does not show up here.

And the perspective that matters: 6 ns per element is enormous in a loop over a million elements and irrelevant in an HTTP handler that takes 2 ms. Interfaces are a design tool; spend them where the call frequency is low and the flexibility is worth something, and avoid them in the innermost loop. The standard library does exactly this — `io.Reader` everywhere at the boundaries, concrete types inside the hot paths.

## Generics: GC-shape stenciling, and the dictionary

Go does not specialize a generic function per type argument (C++ templates, full monomorphization) and does not box everything (Java erasure). It stencils **per GC shape**: types that look identical to the garbage collector share one compiled body, and the differences are passed at run time in a **dictionary**.

You can see this directly. Building the lab's generic functions and listing the emitted symbols:

```
dispatch.AddOnce[go.shape.*uint8]     // ← every pointer type collapses to this
dispatch.AddOnce[*dispatch.Counter]   // ← a thin shim that supplies the dictionary
dispatch.SumG[go.shape.int]           // ← int has its own shape
dispatch.SumG[int]
```

`AddOnce` instantiated with `*Counter` — and with `*Doubler`, and with any other pointer type — compiles to **one** body, `AddOnce[go.shape.*uint8]`, because to the GC every pointer is the same shape. Each call site gets a shim that passes a dictionary describing the real type. `SumG[int]`, by contrast, gets its own body: `int` is a distinct shape, and the arithmetic is compiled directly.

That single design decision explains the entire performance profile of Go generics:

- **Generics over value types with distinct shapes cost nothing.** `SumGeneric` measured at 0.95× `SumConcrete` — indistinguishable, and if anything marginally faster in this run. The generic loop is compiled to the same machine code as the concrete one.
- **Generics over pointer types go through a dictionary**, and method calls on a type parameter become dictionary-mediated indirect calls — much closer to interface dispatch than to a direct call, and usually not inlinable. `AddOnce` on a `*Counter` did not beat the interface version by any margin worth reporting.
- **Binary size stays bounded**, unlike full monomorphization. This is the thing the design bought.

So the rule of thumb is the opposite of the C++ intuition: **use generics to avoid boxing and to get type safety over value types; do not expect them to beat an interface when the type parameter is a pointer with methods.** If you are writing `F[T Reader](r T)` and it is hot, you have not escaped the indirect call — you have moved it into a dictionary.

Where generics clearly win regardless of shape: containers and algorithms that would otherwise use `any` (`slices`, `maps`, a typed cache, a worker pool of `T`), because they eliminate boxing *and* the type assertions on the way out.

## Reflection: the price of not knowing

```
ReflectCall-16      433.8n ± 17%     40 B/op     3 allocs/op
```

A few hundred nanoseconds and three allocations per call, against roughly 1.5 ns and zero for a direct call — **two to three orders of magnitude**, and the allocations mean it also feeds the GC. `reflect.Value.Call` must build an argument slice, check assignability at run time, and box the results.

That does not make reflection wrong. It makes it a **boundary** tool: use it where the work is inherently dynamic and happens once per request or less — JSON and protobuf marshalling, ORM field mapping, dependency injection at startup, test helpers, `database/sql` scanning. Do not use it inside a loop, and do not use it where a type switch or an interface would do.

Two practical notes:

- **Cache the reflective work.** `reflect.TypeOf` and `MethodByName` lookups can be computed once per type and stored in a map, leaving only the `Call` in the hot path. This is what `encoding/json` does with its field caches, and it is why the standard decoder is much faster than a naive reflective one.
- **The generated-code alternative is usually 10–100× faster.** `easyjson`, protobuf's generated marshallers, and `sqlc` exist precisely because reflection is the bottleneck in serialization-heavy services. If a CPU profile shows `reflect.*` at the top, code generation is the answer, not micro-optimization.

## `unsafe`: the four things it is actually for

`unsafe.Pointer` bypasses the type system, and — this is the part people miss — it also bypasses the *garbage collector's* assumptions (Chapter 4). The GC needs to know where pointers are; `unsafe` lets you hide one, and a hidden pointer is a use-after-free waiting to happen.

The package documentation lists the patterns that are valid. The ones you will actually meet:

1. **Conversion between two pointer types with identical memory layout** — the basis of zero-copy conversions.
2. **Pointer-to-`uintptr` arithmetic and back, in a single expression.** The `uintptr` must never be stored in a variable: between the two statements the GC may move or free the object, and a `uintptr` is just a number, keeping nothing alive. This is the rule that most `unsafe` bugs break.
3. **`unsafe.Slice`, `unsafe.String`, `unsafe.SliceData`, `unsafe.StringData`** — since Go 1.17/1.20, the *supported* way to do what people used to do by hand-forging reflect headers. Prefer these; hand-built `reflect.SliceHeader` manipulation is now discouraged and was always fragile.
4. **`unsafe.Sizeof`/`Alignof`/`Offsetof`** — compile-time constants, completely safe, and the tool you used in Chapter 2.

The one idiom worth knowing by name is the zero-copy `[]byte`↔`string` conversion:

```go
func unsafeString(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }
```

It avoids a copy of the bytes. It is also **only correct if nothing ever mutates `b` afterwards**, because Go strings are immutable and the entire language assumes it — if you use such a string as a map key and then change the bytes, the entry sits in the place that belongs to the old hash, and neither the old nor the new text finds it. Use it for a read-only conversion at a measured hot spot (a parser, a cache key on a buffer you own) and nowhere else.

When to reach for `unsafe`, in one sentence: when a profile shows a copy or a conversion dominating, you have exhausted the safe options, the invariant you need is one you can state precisely, and you can write a test that runs under `-race`. Otherwise, don't. The compiler's `checkptr` instrumentation catches many pointer-arithmetic mistakes at run time (a pointer that leaves its object, a wrong alignment), and `-race` turns it on for you — the compiler's flag handling says so directly: *“-race, -msan and -asan imply -d=checkptr”*. It can't see a `uintptr` that you stored and converted back later; `go vet`'s `unsafeptr` check looks for that one in the source. Running `unsafe` code under both in CI is not optional.

## Choosing between the four

| You need | Use | Cost |
|---|---|---|
| One behaviour, many types, known at compile time, value types | **generics** | free |
| One behaviour, many types, known at compile time, pointer types with methods | generics or interface | ~equal; dictionary vs itab |
| Behaviour chosen at run time, at a boundary | **interface** | ~6 ns/call in a loop; irrelevant per request |
| Types not known until run time (serialization, ORM) | **reflection**, cached | hundreds of ns + allocations |
| Types known, but a copy is measurably killing you | **`unsafe`**, narrowly | free, plus a class of bug the compiler cannot see |

The ordering is deliberate: each row down gives up more compiler help. Move down a row only when the row above cannot express what you need — not because you benchmarked and it was faster.

## Experiment

```bash
cd projects/labs
go test -run '^$' -bench . -benchmem -benchtime 2s -count 8 ./04-go-runtime/dispatch/ > /tmp/d.txt
benchstat /tmp/d.txt

# see the shapes for yourself
go test -run '^$' -bench XXX -gcflags=-S ./04-go-runtime/dispatch/ 2>&1 |
  grep -oE 'dispatch\.(AddOnce|SumG)\[[^]]*\]' | sort -u

# and the devirtualization
go test -run '^$' -bench XXX -gcflags=-m ./04-go-runtime/dispatch/ 2>&1 | grep devirtual
```

Predict, then measure:

1. Change `BoxSmallInt` to box `i & 0x1FF` (0..511) instead of `i & 0xFF`. Predict the allocation count before running. What does the result tell you about the shape of the `staticuint64s` optimization?
2. Add `AddOnce` instantiated with a *second* pointer type and re-list the symbols. Did a new `go.shape` body appear? Now add an instantiation with a non-pointer struct type.
3. Write a `SumG` benchmark instantiated with `float64` and compare per-element cost with the `int` one. Are they separate bodies? Should they be?
4. The lab looks the method up once and times only `Call`. Move the `MethodByName` lookup into the loop and measure how much it adds. Then get a plain `func(int) int` out of the method value once, with `v.Interface().(func(int) int)`, and call that. What is left of the 433 ns?
5. Box a `string` and a `[]byte` and compare the allocation sizes with the header sizes from Chapter 2. Explain any difference.

## Exercises

1. **Diagnose.** A CPU profile of a JSON-heavy service shows 28% under `reflect.Value.*` and a heap profile shows heavy `runtime.convT64`. Give the two independent problems, and the fix for each.
2. **Reasoning.** Explain why `any(&x)` never allocates but `any(x)` may, in terms of what the interface's two words hold.
3. **Design.** You are writing a library function that must work over `int`, `int64`, and `float64`. Give the generic signature, say what the compiler will emit, and say what you would have written before generics and what it would have cost.
4. **Review.** What is wrong with this, and what is the symptom?

   ```go
   func key(b []byte) string {
       return unsafe.String(unsafe.SliceData(b), len(b))
   }

   func (c *Cache) Put(buf []byte, v Value) {
       c.m[key(buf)] = v          // buf is a reusable read buffer
   }
   ```

5. **Estimation.** A handler boxes 6 arguments into `...any` for a log line, on every request, at 20,000 requests per second. Using this chapter's numbers, estimate the bytes per second added to the heap and decide whether it matters at `GOGC=100` with a 200 MB live heap (Chapter 4).

## Common misconceptions

- **"Interfaces always allocate."** Only when the value escapes, is not already pointer-shaped, not a constant and not a small number. `any(&x)` and `any(42)` are free; `any(time.Now())` is not.
- **"Interfaces are slow."** ~6 ns per call in a tight loop, isolated from layout. Irrelevant at request granularity, significant at element granularity.
- **"Generics are compiled per type, like C++ templates."** Per *GC shape*. Every pointer type shares one body plus a dictionary.
- **"Generics are always faster than interfaces."** True for value types, roughly a wash for pointer types with methods, because the dictionary reintroduces the indirect call.
- **"Reflection is fine, it's only used at startup."** Check; serialization is usually per request, and that is where it hurts.
- **"`unsafe` is unsafe only for memory safety."** It also breaks GC assumptions and language invariants — a mutated string is a correctness bug far from the `unsafe` call.
- **"Storing a `uintptr` and converting back later is fine."** It is the single most common `unsafe` bug. The GC can move or free the object; the number keeps nothing alive.

## Interview perspective

"When does putting a value in an interface allocate?" is a precise question with a precise answer and it separates people quickly. "How are Go generics implemented?" should get GC-shape stenciling and the dictionary, not "like templates". "Why is your JSON serialization slow?" should get reflection plus a code-generation alternative. And a candidate who says "I'd use `unsafe` here" should immediately follow with the invariant it requires and how they would test it — the answer matters less than whether they know it needs one.

## Solution to the prediction

All of this for an interface value that escapes. `any(n)` with 42 — **no allocation**; 42 is in 0..255 and the runtime hands back a pointer into its `staticuint64s` table. `any(n)` with `1 << 20` — **8 bytes, one allocation**; outside the table. `any(s)` with an 8-byte struct — **8 bytes, one allocation**, unless its value happens to be below 256; a struct is not pointer-shaped. The constant `any(1 << 20)` — **no allocation**; the compiler stored the boxed value in the binary. `any(ptr)` — **no allocation**; it is already a pointer and goes straight into the interface's data word. For the generic function: `F[T any]` called with `*Counter` and `*Doubler` emits **one** shared body, `F[go.shape.*uint8]`, plus a thin shim per instantiation that supplies a dictionary — every pointer has the same GC shape. Called with `int` and `float64` it emits **two** bodies, `F[go.shape.int]` and `F[go.shape.float64]`, because those are distinct shapes; those are compiled as if you had written them by hand.

## Summary

- Boxing a value that escapes allocates, unless it is pointer-shaped, a constant, or a small number from the runtime's 256-entry static table; a benchmark that boxes a constant measures nothing.
- Interface dispatch costs 4.5× a direct call over identical heap objects (~6 ns/element here) — from the lost inlining, not from branch misprediction, which measured as no cost at all.
- Generics stencil per GC shape: all pointer types share one body plus a dictionary (so method calls stay indirect), while distinct value shapes get their own body and are free.
- Reflection costs hundreds of nanoseconds and several allocations per call; cache the type lookups, and reach for code generation when a profile blames it.
- `unsafe` is for narrow, profiled, precisely-stated invariants; prefer `unsafe.Slice`/`String`/`SliceData`/`StringData`, never store a `uintptr`, and test under `-race` (which enables `checkptr`).

## Further reading

- [Generics implementation — GC Shape Stenciling](https://github.com/golang/proposal/blob/master/design/generics-implementation-gcshape.md) — Go design documents (design doc). The dictionary design and the alternatives that were rejected; short, and it makes the symbol names above obvious.
- [`runtime/iface.go`](https://github.com/golang/go/blob/go1.26.6/src/runtime/iface.go) — the Go source (source). `convT64` and `staticuint64s` are twenty lines and explain half of this chapter's allocation results.
- [`unsafe` package documentation](https://pkg.go.dev/unsafe) — go.dev (documentation). The enumerated valid patterns; the only correct reference for what `unsafe.Pointer` conversions are legal.
