---
title: "An API is a promise about what you will not change"
sidebar_label: API design
description: Construction shapes measured (all seven cost one allocation, so it is not a performance decision), zero values that work, where generics pay in a signature, and nine API changes tried on a real caller — including the one that compiles and swaps two values.
---

# An API is a promise about what you will not change

Three teams depend on your package. You add a field to a `Config` struct — additive, surely safe — and two of them stop compiling, because they used an unkeyed literal. You rename a field to something clearer and the third breaks. You add a method to an interface you own and a team that implemented it outside your package breaks. Then you swap two adjacent string fields into a more logical order, everything compiles, every test passes, and a service writes the hostname into the service-name column for a week.

The last one is the only real incident in that list, and it is the one that the compiler and the tests let through. This chapter is about designing Go APIs so that the changes you will want to make later are the ones that do not break anyone — and about knowing precisely which changes those are, because the compiler will tell you if you ask it.

:::tip[Predict first]
Rank these by allocations per construction: positional arguments; a config struct; functional options built at the call site; functional options built once and reused; a struct whose zero value is usable. Write down how many allocations the four-option version costs over the positional one.

Then, for each change to a published package, predict breaks / safe: adding a struct field; adding an interface method; adding a parameter to a function; adding a *variadic* parameter; adding a method to a concrete type; returning an interface where you returned a concrete type; renaming a field; swapping two adjacent same-typed fields.
:::

## Construction is not a performance decision

The functional-options pattern attracts the objection that it allocates a closure per option. `projects/labs/06-go-production/apilab` measures seven construction shapes building the identical five-field struct, eight rounds each, summarized with `benchstat`:

```
                       sec/op         B/op        allocs/op
Positional-16       72.98n ±  1%     64.00 ± 0%   1.000 ± 0%
ConfigStruct-16     66.99n ± 19%     64.00 ± 0%   1.000 ± 0%
Options-16          65.79n ± 11%     64.00 ± 0%   1.000 ± 0%
OptionsPrebuilt-16  65.64n ± 11%     64.00 ± 0%   1.000 ± 0%
ZeroValue-16        54.94n ± 23%     64.00 ± 0%   1.000 ± 0%
OptionsNoInline-16  66.90n ± 33%     64.00 ± 0%   1.000 ± 0%
OptionsValidating-16 70.93n ± 4%     64.00 ± 0%   1.000 ± 0%
```

**One allocation of 64 bytes — the object itself — in every shape, and 55–73 ns with ±11–33% run-to-run variation.** The differences are inside the noise; this comparison cannot rank them, and saying so is the result. The four option closures never reach the heap.

That is worth understanding rather than just noting, because the instinct that options allocate is not stupid — it is just wrong here. `-gcflags=-m` shows why: at the definition site `func literal escapes to heap` (the closure outlives `WithTimeout`), but at the call site, with `WithTimeout` and `New` both inlinable, the compiler reports `opts does not escape` and keeps the slice and closures in the caller's frame. The interesting case is `OptionsNoInline`, where `New` is marked `//go:noinline`: still one allocation. Escape analysis is interprocedural enough to see that the constructor only *calls* the options and never stores them, so the caller can still stack-allocate them ([Module 04, stack vs. heap](../04-go-runtime/03-stack-vs-heap.md)). **[Implementation detail]** Go 1.26 on amd64; the rule that generalizes is the one from Module 04 — a closure escapes when something retains it, not when it is passed.

So choose a construction shape for its effect on *callers and future changes*, which is what the rest of the chapter is about. The cost only returns if you put options on a per-request object in a hot path, and even then it is this allocation, not four.

The honest ranking on the criteria that do differ:

| shape | adding an option later | required vs. optional is visible | can validate at construction | reads well at the call site |
|---|---|---|---|---|
| positional args | **breaks every caller** | yes — all required | yes | poor past three params |
| config struct | safe *unless* a caller used an unkeyed literal | no — everything looks optional | yes | good |
| functional options | safe | yes — required args are positional | yes, and can return an error | good |
| usable zero value | safe | no | **no** — deferred to first use | best, and no constructor to find |

The decision procedure that follows: **required arguments are positional parameters; optional ones are options or fields. If every field is optional, you want a usable zero value and no constructor at all.**

## A zero value that works is the strongest API in Go

`var buf bytes.Buffer`, `var mu sync.Mutex`, `var wg sync.WaitGroup`, `http.Server{}`, `slog.HandlerOptions{}` — all usable with no constructor. This is the standard library's most consistent design decision and the one most often skipped in service code, where `NewThing` is reflexive.

The property it buys is not convenience; it is that **a zero value cannot be constructed wrongly, and it can be embedded in another struct whose own zero value then works.** The moment a type requires `New`, every struct containing it must have a constructor too, and the requirement propagates up the whole graph.

The design work is choosing what zero means for each field, and the standard library's answer is consistent: zero means *the sensible default*, not *invalid*.

```go
type Cache struct {
    TTL      time.Duration // 0 means "no expiry"
    MaxItems int           // 0 means "unbounded"
    Clock    func() time.Time // nil means time.Now
}

func (c *Cache) now() time.Time {
    if c.Clock == nil {
        return time.Now()
    }
    return c.Clock()
}
```

Two rules make this work, and both are violated constantly:

- **Resolve zero at use, not at construction**, with a small accessor like `now()` above. Resolving in a constructor means the zero value is broken again.
- **Never let zero mean "invalid" for a field a caller must set.** `MaxConns: 0` meaning "rejected everything" is a configuration outage waiting for a deploy (Chapter 5 measures that failure directly). If a field has no sensible default, it is a required argument and belongs in the constructor's signature, not in a struct.

Where a usable zero value is *not* achievable — the type needs a connection, a goroutine, or a validated invariant — say so by making the zero value fail loudly and immediately rather than subtly: a nil-check in every method that returns a clear error beats a nil map panic three frames deep.

## Interfaces: at the consumer, and as small as the call site

Chapter 2 established where an interface is declared and why. The API-design consequences:

- **Accept interfaces, return concrete types.** Accepting an interface lets callers substitute; returning a concrete type lets them use everything you offer and lets you add methods later without breaking anyone (the compatibility table below confirms adding a method to a concrete type is safe). Returning an interface narrows the caller to what you anticipated and makes every later addition a breaking change to that interface.
- **One-method interfaces are the goal, not a curiosity.** `io.Reader` is the shape to aim for. A fourteen-method `Repository` is a dependency with extra steps.
- **Do not export an interface for one implementation.** Callers who want a seam can declare their own; `go doc` readers do not benefit from indirection that has no second case.
- **An exported interface is the most expensive promise in the table.** You can never add a method without breaking every external implementation. If you expect to grow it, either keep it unexported, or document that only your types may implement it — the standard library enforces this with an unexported method in the interface, as `testing.TB` does with its method `private()`.

## Generics in a signature: three places they pay

Module 04 measured generics' runtime cost (GC-shape stenciling, zero overhead for value shapes, one dictionary per shape — [Module 04, chapter 9](../04-go-runtime/09-interfaces-generics-reflection-unsafe.md)). The API question is different: where does a type parameter make a *signature* better?

They pay in exactly three situations:

1. **The function relates two types that must agree** and would otherwise be `any` plus a runtime check: `func Keys[K comparable, V any](m map[K]V) []K`.
2. **A container must preserve the caller's type** — a cache, a pool, a result wrapper. `Cache[string, *Order]` beats `Cache` returning `any` with a type assertion at every call site.
3. **A constraint expresses a real requirement** the caller must satisfy, such as `cmp.Ordered` for a sorted structure.

They do not pay as a way to avoid writing two small functions, and they actively hurt in a signature a caller has to read: a parameter list with four type parameters and a constraint interface is worse documentation than two concrete functions. The rule worth holding: **add a type parameter when removing it would force `any` and a type assertion on the caller; otherwise do not.**

## What actually breaks a caller

Opinions about compatibility are unnecessary — the compiler decides. `apilab/compat` applies nine changes to a library in a throwaway module and reports whether the consumer still builds and still behaves:

| Change to the library | Consumer | What the caller sees |
|---|---|---|
| Baseline, no change | compiles | `host=localhost name=orders port=8080` |
| Add a field to an exported struct | **breaks** | `too few values in struct literal of type lib.Config` |
| Add a method to an exported interface | **breaks** | `myStore does not implement lib.Store (missing method Set)` |
| Add a parameter to an exported func | **breaks** | `not enough arguments in call to lib.Connect` |
| Add a variadic parameter to an exported func | compiles | same behaviour |
| Add a method to an exported concrete type | compiles | same behaviour |
| Add a new exported function | compiles | same behaviour |
| Return an interface instead of a concrete type | compiles | same behaviour |
| Rename an exported field | **breaks** | `cfg.Name undefined (type lib.Config has no field or method Name)` |
| Swap two same-typed exported fields | compiles | **silent change:** `host=orders name=localhost port=8080` |

Reading the table into rules:

- **Adding a struct field breaks unkeyed literals.** This is why `go vet`'s `composites` check exists and why the standard library's own structs are routinely extended: callers are expected to use keyed literals. **[Common practice]** If you publish a struct, document that it must be constructed with field names; if you cannot rely on that, add an unexported zero-width field so an unkeyed literal cannot compile at all.
- **Adding a variadic parameter is safe for call sites** (existing calls still compile) but changes the function's *type*, so anyone storing it in a variable or passing it as a value breaks. A narrow, useful escape hatch.
- **Returning an interface instead of a concrete type compiled here** — because this consumer only called a method both shapes have. It breaks the moment a caller uses anything else on the concrete type, which is why "accept interfaces, return structs" is about preserving your own freedom as much as the caller's.
- **The last row is the one to remember.** Swapping `Host` and `Name` compiled and produced `host=orders name=localhost`: the consumer's unkeyed literal silently means something new. Nothing reports the *change*. `go vet` does report the consumer's *literal* (`struct literal uses unkeyed fields`), in the same words before and after the swap, and `go test` does not run that check. So a consumer is protected by `go vet ./...` as a step of its own in CI. The library's author cannot know who runs it, and is protected only by never reordering exported fields. Two `string` parameters next to each other in a function signature have the same hazard and no check at all, which is the argument for a named type (`type Hostname string`) or for options.

**[Guaranteed]** The rule behind the table is the module system's: an import path with the same major version must remain backward compatible, and the Go 1 compatibility promise is the standard library's own version of it. What the table shows is which *source* changes satisfy that rule.

## Versioning: v2 is a different import path

When a change must break callers, Go's answer is a new major version, and it is unusually honest: `v2` is a *different import path* (`example.com/lib/v2`), so both versions can be linked into one binary and a caller migrates package by package. **[Guaranteed]** — the module reference specifies the `/vN` suffix for `N ≥ 2`.

The practical consequences:

- **A v2 is expensive in a way the version number hides.** Two import paths means two sets of types: `lib.Order` and `libv2.Order` are unrelated, so anything passing values between the halves of a half-migrated codebase needs conversion functions.
- **Prefer additive change until the design is wrong, not until it is ugly.** New function with a new name, new optional field, new option — all free by the table above.
- **`v0` is the honest place to iterate.** `v0.x` carries no compatibility promise, and using it deliberately while an API settles is better than shipping `v1.0.0` in week one and then breaking it.
- **For an internal service, none of this applies** — everything is behind `internal/`, there are no external callers, and refactoring is free. Reserve this machinery for genuinely published packages; applying library discipline to a service's internal packages is cargo cult.

## What breaks this design?

- **Functional options hide required arguments.** `New(addr)` compiles with no options and may be nonsense. Options cannot express "exactly one of these two"; validation at construction catches it at runtime, not compile time, and the error must then be handled by every caller — which is why `NewValidating` returns `(*Server, error)` and why that is a real cost of the pattern.
- **A usable zero value conflicts with required invariants.** A type that must hold an open connection cannot have a working zero value; forcing one produces lazy initialization, which brings its own concurrency problem ([Module 05, racy patterns](../05-go-concurrency/08-racy-patterns.md)).
- **"Accept interfaces, return structs" fights testability at the boundary.** A caller who wants to fake *your* constructor needs an interface somewhere; the answer is that they declare it, which means your concrete type must stay substitutable (no unexported-method surprises).
- **Compatibility discipline slows design.** Every additive-only change leaves residue: deprecated functions, fields that mean nothing, options that do nothing. A package that has never broken anyone for five years is usually carrying five years of apology. Budget a v2 rather than accreting forever.
- **The table is about compilation, not behaviour.** Every row that says "compiles" can still be a breaking change in the sense that matters — the silent field swap is the proof. Type checking is a floor.

## Experiment

The claims under test: *all seven construction shapes cost one allocation and the differences are inside the noise; option closures do not escape even when the constructor is not inlined; and of nine API changes, four break the caller, four are safe, and one changes behaviour silently.*

```bash
cd projects
go test -bench . -benchmem -count 8 ./labs/06-go-production/apilab/ | tee /tmp/api.txt
go run golang.org/x/perf/cmd/benchstat@latest /tmp/api.txt
go run ./labs/06-go-production/apilab/compat
```

Predict, then measure:

1. Make an option that *retains* its closure — store the `[]Option` slice on the `Server` — and re-run. Predict the allocation count before you do; then explain it with `-gcflags=-m`.
2. Add a fifth and sixth option to `BenchmarkOptions`. Does per-option cost look linear? Decide whether your measurement can even answer that, given the noise in the table above.
3. Add a case to `compat`: change a method's receiver from value to pointer. Predict whether the consumer breaks, and whether the answer depends on how the consumer holds the value.
4. Add the unexported zero-width field trick to `lib.Config` and re-run the "add a field" case. What error does the consumer get now, and at which point in the library's life should that field have been added?
5. Add a case that changes an exported `const` from untyped to typed (`const Max = 100` to `const Max int32 = 100`). Predict, then measure — this one surprises most people.

## Exercises

1. **Design.** Design the constructor for a rate limiter with: a required limit, an optional burst (default = limit), an optional clock, and an optional per-key cap. Write the signature three ways (positional, config struct, options), then argue for one — including what happens when a fifth parameter is needed next quarter.
2. **Code review.** Reject or accept, with reasons: `func NewClient(cfg *Config) (*Client, error)` where `Config` has 11 exported fields, all optional, and `nil` is accepted to mean "defaults". List every way a caller can misuse this that the compiler will not catch.
3. **Debugging.** A service upgrades a dependency from v1.4.0 to v1.5.0 and starts writing the wrong value into one column. The library's changelog says "no breaking changes" and the build was clean. Name the change class, and the two code-level habits on the *consumer* side that would have prevented it.
4. **Estimation.** A published package has 40 external consumers. You want to add a required parameter to one function. Estimate the cost of (a) a v2, (b) a new function alongside the old, (c) a variadic parameter with runtime validation. State the assumption that dominates and which you would choose.
5. **Implementation.** Take a type in your own code with a `New` that only sets defaults and convert it to a usable zero value, resolving defaults at use. Count the lines removed and the call sites changed; then say whether the zero value is now constructible in an invalid state.
6. **Reasoning.** `http.Server` has 16 exported fields (Go 1.26), a usable zero value, no constructor, and has stayed compatible since Go 1. Explain how those four facts are connected, and what it implies about structs as API.

## Common misconceptions

- **"Functional options are expensive."** Measured: one allocation, the same as every other shape, with the differences inside ±11–33% noise. The closures stay on the stack even when the constructor is not inlined.
- **"Adding a field to a struct is backward compatible."** It breaks unkeyed composite literals — measured, `too few values in struct literal`. It is compatible only for callers using keyed literals, which is a convention you must state.
- **"Adding a method to an interface is additive."** It breaks every implementation outside your package. Adding a method to a concrete *type* is the safe one.
- **"Return an interface so callers are not coupled to your type."** It couples them to the methods you guessed at, and makes every later addition breaking. Accept interfaces; return concrete types.
- **"If it compiles, the upgrade is safe."** The silent field swap compiled, passed the tests, and wrote the wrong column. Only `go vet` had something to say, and it said it about the literal, before the upgrade as well as after.
- **"Generics make an API more flexible."** They make it more *precise*. Added where `any` was not actually required, they make signatures harder to read with no gain to the caller.
- **"`New` is the Go way to construct things."** The standard library's most-used types have no constructor at all. `New` is for types with invariants that a zero value cannot satisfy.

## Interview perspective

API design questions are usually posed as "how would you design this client library", and the strong answer is organized around change: which parts are promises, which are free to evolve, and what the migration story is when a promise must break. Volunteering the unkeyed-literal hazard, or that adding a method to an exported interface breaks external implementers, demonstrates having maintained something rather than only consumed it. "Accept interfaces, return concrete types" is expected; being able to say *why* in terms of future additions is what distinguishes a recited rule from an understood one. Expect "how do you add a required parameter without breaking callers" — the answer is that you cannot, and the choices are a new function, a variadic with runtime validation, or v2, each with a cost you should name. A candidate who claims functional options are too slow and cannot produce a number is a useful signal in the other direction.

## Solution to the prediction

**Construction:** all five shapes are **one allocation** — the object — at 55–73 ns, differences inside the noise. The four option closures cost **zero** extra allocations, because nothing retains them; this holds even with the constructor marked `//go:noinline`.

**Compatibility:** adding a struct field **breaks** (unkeyed literals); adding an interface method **breaks**; adding a parameter **breaks**; adding a *variadic* parameter is **safe for call sites** (but changes the function's type); adding a method to a concrete type is **safe**; returning an interface instead of a concrete type **compiled here** and breaks as soon as a caller touches anything else; renaming a field **breaks** at any keyed use; swapping two adjacent same-typed fields **compiles and silently swaps the values.** `go vet` reports the caller's unkeyed literal, with or without the swap.

## Summary

- Construction-shape choice is not a performance decision: seven shapes, one allocation each, 55–73 ns, differences inside the noise. Choose for callers and for future change.
- Required arguments are positional; optional ones are options or fields. If everything is optional, prefer a usable zero value and no constructor — resolve zero at use, and never let zero mean invalid.
- Accept interfaces, return concrete types; declare interfaces at the consumer; one method is the target. An exported interface is the most expensive promise you can make.
- Add a type parameter only when its absence would force `any` plus a type assertion on the caller.
- Of nine API changes, the compiler rejects four and accepts five. One of the five, swapping two same-typed exported fields, silently changes behaviour. Never reorder exported fields; avoid positional construction of same-typed values, and run `go vet` in CI, which reports unkeyed literals.
- `v2` is a different import path, which makes breaking changes possible and expensive. Stay additive while the design is merely ugly; use `v0` while it is still wrong; skip all of it for packages under `internal/`.

## Further reading

- [Go Modules Reference — major version suffixes and compatibility](https://go.dev/ref/mod#major-version-suffixes) — Go team (docs). The `/vN` rule and what "backward compatible" formally obliges you to.
- [Keeping Your Modules Compatible](https://go.dev/blog/module-compatibility) — Jean de Klerk & Jonathan Amsterdam, Go blog (blog). The change-by-change version of this chapter's table, including the zero-width-field trick for structs.
- [`net/http`'s `Server`, `Transport`, and `bytes.Buffer`](https://pkg.go.dev/net/http#Server) — the Go source (source). Sixteen exported fields, a usable zero value, no constructor, compatible since Go 1: the design this chapter argues for, in the code that proves it works.
- [Go Proverbs](https://go-proverbs.github.io/) — Rob Pike (talk). "The bigger the interface, the weaker the abstraction" and "a little copying is better than a little dependency". ("Accept interfaces, return structs" is a later saying and not on this list.)
