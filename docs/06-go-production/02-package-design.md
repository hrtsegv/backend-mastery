---
title: "A package is a dependency boundary, not a folder"
sidebar_label: Package design
description: What a dependency direction costs in numbers the compiler already knows — test link sets, cold build time, and the test a design forbids — plus the three ways out of an import cycle and what the standard library's own package graph demonstrates.
---

# A package is a dependency boundary, not a folder

The ticket is small: add a test for the discount arithmetic, which has been wrong twice. The function lives in `package shop`, alongside the HTTP handlers, the SQL, and the config loader, because it is all shop logic. Writing the test is fine. Running it requires a database, because the package's `init` opens a pool; adding the fake that would avoid that does not compile, because the handler's field is typed `*sql.DB` and a two-method fake is not a `*sql.DB`. The money arithmetic is twelve lines of pure integer math and it cannot be tested in isolation, and no amount of care in writing those twelve lines changed that — the *package layout* decided it.

Package design is usually argued aesthetically. It does not have to be: the compiler already computes most of the answer, and the rest shows up as the tests you cannot write. This chapter measures both on two versions of the same service, then gives the one rule that generates the rest.

:::tip[Predict first]
Two designs of one small order service, identical rules and SQL and tests. `layered/` splits it into `order` (types and rules), `store` (`database/sql`), `web` (`net/http`) and `app` (wiring). `tangled/` puts all of it in one package.

Predict: (1) how many packages the *test binary for the money arithmetic* links in each design, and whether `net/http` is among them; (2) the ratio of cold compile times for that test binary; (3) in each design, how many lines the fake needed to test the HTTP handler without a database. Then the one that catches most people: (4) when you edit a handler, which design re-runs more tests?
:::

## What the compiler already knows

`projects/labs/06-go-production/pkglab` holds both designs and measures them. Start with the standard library, because its package graph is the best available worked example of this chapter's rule:

```
errors            33 packages
io                38 packages
encoding/json     67 packages
database/sql      67 packages
log/slog          73 packages
net/http         185 packages
```

Those are transitive dependency counts (`go list -deps`). The 33 under `errors` is the floor — every Go binary links the runtime — so what a package *adds* over that floor is what importing it costs. `io` adds 5. `net/http` adds 152. **[Implementation detail]** Go 1.26; the counts move between releases, the ratio does not. The standard library is layered so that the packages everyone imports (`io`, `errors`, `context`) depend on almost nothing, and the packages that depend on everything (`net/http`) are imported by leaves. That is not an accident of history; it is the only arrangement in which `io.Reader` can be implemented by a file, a socket, a cipher, and a test fake without those four knowing about each other.

Now the two designs:

| design | package | transitive deps | links `net/http` | links `database/sql` |
|---|---|---|---|---|
| layered | `order` (rules) | **62** | no | no |
| layered | `store` | 69 | no | yes |
| layered | `web` | 189 | yes | no |
| layered | `app` (wiring) | 193 | yes | yes |
| tangled | `shop` (everything) | 190 | yes | yes |

And the number that matters, the test binary for the twelve lines of money arithmetic:

| design | packages in the test binary | `net/http` | `database/sql` | cold build (min of 3) |
|---|---|---|---|---|
| layered | **126** | no | no | **4.08 s** |
| tangled | **211** | yes | yes | **7.13 s** |

Samples were tight (4.08/4.09/4.22 and 7.13/7.19/7.23), measured with an empty `GOCACHE` so the time is the compile, on the machine named in Chapter 1. **1.75×** to compile a test of integer arithmetic, because the package it lives in also contains a web server and a database client.

A caution about that number, since this module is partly about not being fooled by your own measurements: the *first* version of this experiment ran each design's cold build once, in order, and reported layered at 8.83 s against tangled at 7.18 s — the wrong sign. The first cold build in a process pays for warming things the second does not. Alternating rounds and reporting the minimum fixed it ([Module 04, the measurement toolkit](../04-go-runtime/11-measurement-toolkit.md)); a single sample in the wrong order would have produced a chapter arguing the opposite.

## The rule: dependencies point toward what changes least

Everything else in this chapter follows from one rule.

> **Dependencies point inward, toward the code with the fewest reasons to change.** The domain — types and rules — imports nothing of your infrastructure. Infrastructure imports the domain. Exactly one package imports everything and wires it together.

In the layered design, `order` is that center: 62 dependencies, all standard library, none of them infrastructure. `store` imports `order` and `database/sql`; `web` imports `order` and `net/http`; neither imports the other. `app` imports both and is imported by nothing — so changing the wiring recompiles nothing else, and there is exactly one file where you can see the whole program.

The second half of the rule is where Go differs from languages with dependency-injection frameworks:

> **An interface belongs in the package that calls it, not the package that implements it.**

`web` declares what it needs from storage and nothing more:

```go
// in package web -- declared by the consumer, two methods, not the store's whole surface
type Repo interface {
    Save(ctx context.Context, o *order.Order) error
    Get(ctx context.Context, id string) (*order.Order, error)
}

type Handler struct{ Repo Repo }
```

`store.Store` satisfies `Repo` without importing `web` and without naming it — Go's structural interface satisfaction is what makes this work, and it is the single most important thing to understand about designing Go packages. The consequences are concrete rather than philosophical:

- The fake for `web`'s tests is **two methods and six lines**, in `web`'s own test file. No database, no driver, no container, no mock framework, no code generation.
- `store` can grow ten more methods without widening what `web` depends on.
- There is no `interfaces` package, no `Repository` interface with fourteen methods that three implementations must each stub out. If you find yourself writing a one-implementation interface in the *producer* package "for testability", you have moved the declaration to the wrong side.

In the tangled design, the handler reaches for `*sql.DB` directly, and the test you want to write does not type-check. The toolchain says so exactly:

```
vet: shop/shop_test.go:13:19: cannot use fakeStore{} (value of struct type fakeStore)
     as *sql.DB value in struct literal
```

That error is the answer to prediction (3): six lines in one design, impossible in the other without either a real database or an implementation of `database/sql/driver` (Chapter 9 writes one, for its own reasons). **This, not build time, is the cost of a bad dependency direction** — build time is an annoyance, an untestable rule is a permanent tax on every change to that rule.

## Where the blast-radius argument fails

The usual argument for splitting packages is incremental rebuilds, and the lab measures it:

```
layered    edit order   -> recompile 4 of 4: order store web app
layered    edit store   -> recompile 2 of 4: store app
layered    edit web     -> recompile 2 of 4: web app
layered    edit app     -> recompile 1 of 4: app
tangled    edit shop    -> recompile 1 of 1: shop
```

Read honestly, this *favours the god package*: one package always recompiles "1 of 1", and the layered design recompiles everything whenever the domain type changes. Package count is the wrong denominator, and anyone defending a layout on rebuild-time grounds should check whether their numbers say what they think.

The test-cache behaviour is a second trap, and worth knowing for its own sake. Editing a handler in the tangled design invalidated **no** cached test results at all — not even the money tests sharing its package:

```
tangled, cosmetic (a comment) edit:      order cached, web cached, shop cached
tangled, behavioural (422 -> 400) edit:  order cached, web cached, shop cached
layered, behavioural (422 -> 400) edit:  order cached, web RE-RAN (now failing), shop cached
```

**[Implementation detail]** Go 1.26's build and test caches are content-based, not timestamp-based: an edit that changes no generated code invalidates nothing, and here the tangled handler's change was pruned from the test binary entirely because no test in that package calls `ServeHTTP`. In the layered design the same edit re-ran `web`'s tests — because `web` has a handler test, which it has because it *can*. So the cache rewards the tangled design for having no handler test. That is the shape of most tooling arguments about package layout: the tool measures what it can see, and what it cannot see is the test that was never written.

So the case for dependency direction rests on three things that are measurable (link set 126 vs 211, cold build 4.08 s vs 7.13 s, fake size 6 lines vs impossible) and one that is not: a package you can hold in your head.

## The three ways out of an import cycle

Go has no forward declarations and no cyclic imports, and the error names the cycle precisely:

```
package cyc/order
	imports cyc/store from order.go
	imports cyc/order from store.go: import cycle not allowed
```

Treat this as a free design review — *useful abstraction*, not an inconvenience. There are exactly three fixes, and choosing the wrong one is how services acquire a `common` package.

1. **Invert one direction with a consumer-declared interface.** `order` needs to load something, so `order` declares the one-method interface it needs and `store` satisfies it. This is the right answer when the cycle comes from a *call* going the wrong way.
2. **Extract what both need into a package that depends on neither.** Right when the cycle comes from a shared *type*. The trap is naming it for its role in the build rather than its meaning — `common`, `util`, `models`, `types`, `shared`. Such a package has no reason to reject anything, so it accretes, and because everything imports it, every change to it recompiles the world and every one of its dependencies becomes a dependency of everything. If you cannot name the extracted package after a concept, you have found a design problem rather than a packaging problem.
3. **Merge the two packages.** Right more often than people expect. Two packages that each need the other's internals are one concept with a line drawn through it. Merging is also the honest first step before splitting differently.

What is *not* a fix: moving a type into a third package purely to break the cycle while the call graph stays circular; adding an `interface{}`-typed field; or using reflection to defer the dependency to runtime. Each converts a compile error into a runtime one.

## `internal/` is the only import rule the toolchain enforces

Everything above is a convention that the toolchain does not check, except this one:

```
package intl/other
	other/other.go:3:8: use of internal package intl/lib/internal/secret not allowed
```

A package under `internal/` is importable only by code rooted at `internal/`'s parent. **[Guaranteed]** by the documentation of the `go` command, which does the check; the compiler never gets to see the import. Two consequences worth acting on:

- **Default to `internal/` for a service.** A service has no external API surface; putting everything under `internal/` means a future `pkg/` or exported package is a deliberate act rather than an accident, and nobody can import your service's guts from another module.
- **It is a module-level boundary, not a privacy system within one.** Inside the same module, `internal/a` can import `internal/b` freely, so `internal/` does not stop the tangle this chapter is about. It bounds your *compatibility obligations* (Chapter 3), which is a different problem.

`pkg/` is a *historical artifact* — a convention from pre-modules Go that the toolchain has never known about and the standard library does not use. It carries no meaning; `internal/` carries a guarantee.

## By layer or by feature

The layered example above is organized by layer (`order`, `store`, `web`), which is the right shape for one feature and the wrong shape for twenty. At twenty features, a `store` package holds every table and becomes the thing everyone edits — the god package, relocated.

The useful decision procedure is not "layer vs. feature" but a question about edits: **for the change you make most often, how many packages do you touch?** Adding a field to one feature's API should touch that feature. Changing the database driver should touch one place. Those pull in different directions, and the resolution that holds up is by feature at the top, by layer inside:

```
internal/
  order/     order.go  store.go  http.go        <- one feature, layers as files
  pricing/   pricing.go store.go http.go
  platform/  db/  httpx/  config/               <- infrastructure, no domain inside
  app/       wire.go                            <- the only package that imports features
```

Features may not import each other — a cross-feature need is either a shared concept that moves down, or an interface declared by the consumer and wired in `app`. Keeping that rule is what prevents the twenty-feature version from becoming the tangled design again, and it is checkable in CI with `go list -deps` rather than by review.

## What breaks this design?

- **Layering costs indirection, and indirection has a floor.** Four packages for one feature is overhead when there is one feature. The domain package earns its existence when it has rules worth testing in isolation; a package of anemic structs with no behaviour is a folder, and the layering is then ceremony.
- **The consumer-declared interface duplicates.** Three consumers needing `Get` declare it three times. That is usually correct — each declares the subset it uses — but it stops being correct when they genuinely share one contract that must evolve together, and then the interface belongs in a package both import.
- **One wiring package becomes a bottleneck at scale.** Every feature touches `app`, which means merge conflicts and a file that grows without bound. The usual evolutions are per-feature constructors that `app` only calls, or a module-per-feature split — both with their own costs (Chapter 13 on module boundaries).
- **The rule does not survive a framework that owns construction.** Anything that builds your types by reflection or tags inverts the direction again: your domain acquires annotations describing its storage. The defence is to keep those types at the edge and map to domain types, and the cost is the mapping code, which is real.
- **It says nothing about distribution.** Packages are a compile-time boundary; they are not services, and a clean package graph is not an argument for splitting a binary. Modules 10 and 20 take up that decision, which has entirely different forces.

## Experiment

The claims under test: *the domain's test binary links 126 packages laid out and 211 tangled; it compiles 1.75× faster; the handler fake is six lines in one design and impossible in the other; the rebuild-blast-radius metric favours the god package; and Go's content-based cache invalidates nothing on a cosmetic edit.*

```bash
cd projects
go run ./labs/06-go-production/pkglab
go test ./labs/06-go-production/pkglab/...
```

Predict, then measure:

1. Add a `log/slog` import to `layered/order`. Predict the new dependency count and whether the test binary's count changes by the same amount; explain any difference.
2. Move `web.Repo` into `store` (producer-declared) and have `web` import it. Nothing breaks. Now add a method to the interface and count the packages that must change — that is the cost the consumer-side declaration avoids.
3. Write the handler test for `tangled/shop` without a database. You will need an implementation of `database/sql/driver`; count the lines before you finish, and compare with `web_test.go`'s fake.
4. Introduce a deliberate cycle (`order` importing `store`), see the error, then fix it all three ways from this chapter. Which fix leaves the smallest dependency set for `order`?
5. In the temp module the lab builds, change a handler in a way the test *does* exercise, and confirm the cached result is invalidated. What does the difference tell you about trusting "the tests passed" after a refactor that touches untested code?

## Exercises

1. **Design.** A service has `handlers`, `services`, `repositories`, `models`, and `utils`. Sketch the dependency graph you expect to find, name the two packages that will have become god packages, and give the sequence of refactors (in order, each compiling) to reach feature-first layout without a big-bang rewrite.
2. **Code review.** Reject or accept, with reasons: a `storage` package exporting `type Repository interface` with 14 methods, one implementation, and a `mocks` package of generated fakes. What would you ask for instead, and what do you lose?
3. **Debugging.** A colleague breaks a cycle by moving `Order` into a new package `types`. Six months later `types` has 40 structs, imports `database/sql` and `net/http`, and a one-line change to it rebuilds everything. Explain the mechanism, and give the measurement that would have shown this going wrong at month two.
4. **Estimation.** CI runs `go test ./...` on 60 packages, cold, average 3 s each when leaf-like and 7 s when they link `net/http`. 40 packages currently link it; a refactor moves 25 of those to domain-only. Estimate the saving per run, then per engineer-day at 20 runs, and say what assumption dominates the result.
5. **Implementation.** Write the CI check: fail the build if any package under `internal/*/` (features) imports another feature, or if the domain package imports `net/http` or `database/sql`. `go list -deps -json` is enough; keep it under 50 lines.
6. **Reasoning.** `net/http` has 185 transitive dependencies and is in the standard library, which is supposed to be well designed. Reconcile those two facts, and say what it implies about where in *your* graph a package like that belongs.

## Common misconceptions

- **"Packages are for organizing files."** They are units of dependency and compilation. The question a package answers is "what may depend on this, and what may this depend on" — a folder answers neither.
- **"Interfaces go next to their implementation."** That is the Java-shaped instinct, and in Go it widens dependencies and produces 14-method interfaces with one implementation. Declare the interface where it is called, as small as the call site needs; `io.Reader` is one method for this reason.
- **"`pkg/` and `internal/` are the standard pair."** `internal/` is documented and enforced by the `go` command; `pkg/` means nothing to the toolchain and nothing to the standard library.
- **"Splitting packages speeds up builds."** Measured here, the one-package design recompiles fewer packages on every edit. What splitting buys is small test binaries and testable rules — 126 vs 211 packages, 4.08 s vs 7.13 s for the test you run constantly.
- **"A `common` or `util` package is a pragmatic compromise."** It is a package with no criterion for rejecting anything, imported by everything. It will accrete, and because everything imports it, everything it imports becomes a universal dependency.
- **"If the tests pass after a refactor, the refactor is safe."** Measured: a behavioural handler edit invalidated nothing in the tangled design, because no test exercised that code. A green run can mean "nothing relevant ran."

## Interview perspective

"How would you structure this service?" is a question about dependency direction, and the strong answer leads with it rather than with folder names: what imports what, where the interface is declared, and which single package does the wiring. Saying "the domain package imports no infrastructure, so the pricing rules are tested without a database" demonstrates the point in one sentence. Mentioning that Go's structural typing lets the consumer declare the interface — and that this is why there is no DI framework in idiomatic Go — is a strong signal. Expect the follow-up "where do you put shared types?", where the trap is answering `common`; the better answer names the concept and says that if it cannot be named, the cycle is a design problem. "Why is `internal/` different from `pkg/`?" separates people who have read the documentation from people repeating a layout blog post. Weak answers recite hexagonal/clean architecture diagrams without being able to say what breaks if a dependency points the other way.

## Solution to the prediction

(1) **126 packages laid out, 211 tangled**, with `net/http` and `database/sql` present only in the tangled binary. (2) **1.75×** — 4.08 s against 7.13 s cold. (3) **Six lines** for `web`'s fake; in the tangled design it does not compile at all, because the handler's field is `*sql.DB`. (4) The trap: **the layered design re-runs more tests**, because the tangled design's handler edit was pruned from a test binary that never calls the handler. The tangled design looks better on both tooling metrics and is the one where the test you need cannot be written.

## Summary

- A package is a unit of dependency. The rule that generates good layouts: dependencies point inward toward the code with the fewest reasons to change, and exactly one package wires everything.
- Declare interfaces at the consumer, as narrow as the call site needs. That is what makes a six-line fake possible and what removes the need for DI frameworks and generated mocks.
- Measured on one service in two layouts: the money rules' test binary links 126 vs 211 packages and compiles in 4.08 s vs 7.13 s; the handler test is six lines vs impossible. The last of those is the cost that matters.
- Two honest counter-results: the rebuild-blast-radius metric favours the god package, and Go's content-based cache invalidated nothing when the tangled handler changed — because no test called it. Tooling measures what it can see.
- Import cycles have exactly three fixes (invert with a consumer interface, extract a *named* concept, merge). `common`/`util`/`models` is not one of them.
- `internal/` is the only import rule that the toolchain enforces; `pkg/` is a historical artifact. Default a service to `internal/`.
- Organize by feature at the top and by layer inside, forbid feature-to-feature imports, and check it in CI with `go list -deps` rather than in review.

## Further reading

- [`go` command documentation — Internal packages](https://pkg.go.dev/cmd/go#hdr-Internal_packages) — Go team (docs). The rule, stated precisely, including that it is rooted at the parent of `internal/`.
- [Organizing a Go module](https://go.dev/doc/modules/layout) — Go team (docs). The official position, which is notably more modest about layout than most blog posts.
- [`database/sql` and `database/sql/driver`](https://pkg.go.dev/database/sql/driver) — the Go source (source). The textbook dependency inversion in the standard library: a stable consumer-facing package, a tiny interface package, and drivers that import neither each other nor the pool.
- [A Philosophy of Software Design](https://web.stanford.edu/~ouster/cgi-bin/book.php), ch. 4–6 — John Ousterhout (book). Deep vs. shallow modules and information hiding; the best available articulation of why a narrow interface over substantial behaviour is the unit worth designing.
