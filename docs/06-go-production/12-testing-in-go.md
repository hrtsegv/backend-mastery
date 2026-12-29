---
title: "Coverage measures execution; only an assertion measures behaviour"
sidebar_label: Testing in Go
description: A 17-case table test and 35 million fuzz executions both missed a boundary bug that 24 enumerated cases found instantly — why coverage-guided search has no gradient toward a scalar, the seed that finds it in under a second, what 75% coverage from a suite asserting nothing looks like, and fakes, golden files and integration tests that stay fast.
---

# Coverage measures execution; only an assertion measures behaviour

A parser ships with 17 table-test cases covering every documented input form, every error, each case named. Coverage is 79.5%. A fuzz target states the parser's invariants rather than its examples and runs 35 million executions across two configurations. Everything passes.

The bug is still there, and it is not subtle once seen: for a zero-length resource the parser returns a range of `{First: 0, Last: -1}` with a nil error, which a handler turns into `data[0:0]` on a good day and a wrong `Content-Range: bytes 0--1/0` on the wire every time. What found it was 24 cases in a loop, written in four lines.

This chapter is about building a test suite that finds things, which turns out to be less about tools than about what each tool is *structurally* capable of noticing.

:::tip[Predict first]
A hand-written HTTP `Range` header parser has a bug at a boundary: one specific resource size produces an invalid range with no error.

(1) A 17-case table test covers every documented form and error. Does it find the bug?
(2) A fuzz target asserts the output invariants (`First >= 0`, `Last >= First`, `Last < size`, `Length > 0`) and runs for 30 seconds at ~400,000 executions/second. Does it?
(3) If not, what would you change about the fuzz target?
(4) A second test suite calls the parser on 18 inputs and asserts only that it does not panic. Predict its statement coverage, and the real suite's.
:::

## What each tool is capable of noticing

`projects/labs/06-go-production/testlab`. Four attempts at the same bug.

**The table test: 17 cases, passes.** Every documented form (`bytes=0-499`, `bytes=500-`, `bytes=-500`), every error (wrong unit, malformed, unsatisfiable, overflow), the clamping cases, named subtests. It is a good table test. It fixes `size` at 1000 for every case, because that is what you do when you are enumerating *header* forms — and the bug lives in the other parameter.

**The fuzz target: 12,009,339 executions in 30 seconds, passes.** This is the right shape for a fuzz target — it states properties rather than examples:

```go
func FuzzParseRange(f *testing.F) {
    f.Add("bytes=0-499", int64(1000))
    f.Add("bytes=-500", int64(1000))

    f.Fuzz(func(t *testing.T, header string, size int64) {
        if size < 0 {
            t.Skip()
        }
        r, err := ParseRange(header, size)
        if err != nil {
            return // any rejection is acceptable; we only constrain acceptance
        }
        if ierr := invariants(r, size); ierr != nil {
            t.Fatalf("ParseRange(%q, %d) returned %+v: %v", header, size, r, ierr)
        }
    })
}
```

**The narrowed fuzz target: 22,623,687 executions in 60 seconds, passes.** The obvious diagnosis for attempt two is that the fuzzer cannot find one `int64` in 2⁶⁴, so the second target takes a `uint16` and widens it — the search space for `size` is now 65,536 values, including the one that matters. Still nothing, after 22 million more executions.

**The enumerated sweep: 24 cases, fails immediately.**

```
ParseRange("bytes=-1", 0)   = {First:0 Last:-1}: Last = -1 < First = 0 (Content-Range: bytes 0--1/0)
ParseRange("bytes=-500", 0) = {First:0 Last:-1}: Last = -1 < First = 0 (Content-Range: bytes 0--1/0)
24 cases examined (4 sizes x 6 forms)
```

Four sizes (0 through 3) × six header forms, in a nested loop.

### Why 24 beat 35,000,000

The explanation is the useful part, and it generalizes. **Go's fuzzing is coverage-guided**: it keeps inputs that reach new code and mutates those, which is what lets it explore the *structure* of an input space enormously faster than random search. The bug here requires `size == 0` exactly — and when `size` is 0 the parser takes **precisely the same branches** as when `size` is 500 and the suffix is clamped. Hitting the bug produces no new coverage, so the fuzzer has no signal that it is getting warmer, and the corpus never retains a step toward it. Narrowing to 65,536 values did not help because the search is not uniform: mutations that change nothing observable are not kept.

There is a second half to it, and it is the half you can use. **Go's fuzzer changes an integer by at most 100 per step.** All seeds above have size 1,000. Size 0 is ten steps away, every step looks like the one before, and none is kept. So move the seed. `FuzzParseRangeNear` is the same target with the single seed `("bytes=-500", 90)`:

```
--- FAIL: FuzzParseRangeNear (0.37s)
    ParseRange("bytes=-1", 0) returned {First:0 Last:-1}: Last = -1 < First = 0
```

Found in 0.4 seconds, in each of four runs. With the seed at 100 it took 0.8 seconds, at 150 three, and at 300 nothing came up in 25 seconds. A fuzzer searches the neighbourhood of its seeds, so the seeds are where your knowledge goes in: give it one near every boundary that you can name (0, 1, the maximum, the length of a buffer). **[Implementation detail]** Go 1.26's fuzzing engine (`internal/fuzz/mutator.go`).

That gives a decision rule worth more than a tool preference:

> **Fuzzing finds bugs that live in the *shape* of the input — malformed structure, panics, unbalanced parsing, round-trip failures — because shape changes coverage. It is poor at bugs that need one specific *value* with no structural consequence. Those are found by enumerating a small domain exhaustively.**

Which is why both belong in a suite, and why the cheapest high-value test most parsers lack is a nested loop over the boundary values of every numeric parameter: 0, 1, 2, max, max−1. Twenty-four cases cost nothing to run and nothing to write.

A corollary about fuzzing that is easy to miss: the fuzz target above is still the *right* code. It states invariants, so it will catch the next structural bug, it builds a corpus that becomes regression tests (`testdata/fuzz/`), and it runs in CI as a seed-corpus replay for free. The lesson is not that fuzzing is overrated; it is that "we fuzzed it" is not a claim about value ranges.

## What coverage tells you, measured

Two suites against the same parser:

| suite | asserts | coverage |
|---|---|---|
| 18 calls, `_, _ = r, err` | **nothing** (only "it does not panic") | **75.0%** |
| 17-case table + golden file | every documented form and output | 79.5% |

**Four and a half points separate a suite that verifies nothing from a suite that verifies everything the parser documents.** Coverage is a measure of lines executed, and a line is executed identically whether or not anyone looked at the result.

So the honest use of coverage is narrow and still worthwhile:

- **As a finder of *un*covered code.** The 20% nobody executes is a real signal — usually error paths, which is where the bugs are.
- **As a trend, per package, with a floor rather than a target.** A number going down in a PR is informative; a number of 85% is not a statement about quality, and a *target* of 85% is an instruction to write assertions-free tests.
- **Never as a release gate on its own**, because the cheapest way to satisfy it is the first row of that table.

The question that replaces "what is our coverage" is **"what does this test fail for?"** A test that cannot fail for any realistic defect is overhead with a green tick.

## Table tests: the shape, and its one real failure mode

Go's table test is the right default, and the details that make it work are small:

```go
for _, tc := range []struct {
    name   string
    header string
    want   Range
    errIs  error
}{
    {"explicit range", "bytes=0-499", Range{0, 499}, nil},
    {"suffix longer than resource", "bytes=-5000", Range{0, 999}, nil},
    {"reversed", "bytes=500-100", Range{}, ErrUnsatisfia},
} {
    t.Run(tc.name, func(t *testing.T) {
        got, err := ParseRange(tc.header, size)
        if tc.errIs != nil {
            if !errors.Is(err, tc.errIs) {       // Chapter 4: never on message text
                t.Fatalf("err = %v, want %v", err, tc.errIs)
            }
            return
        }
        ...
    })
}
```

- **`t.Run` with a name**, so a failure reports `TestParseRange/reversed` rather than a line number, and `-run 'TestParseRange/reversed'` reruns exactly it.
- **`errors.Is` on a sentinel**, never a string comparison — Chapter 4 measured why: `%v` and `%w` produce byte-identical messages and opposite `Is` behaviour.
- **Anonymous struct slice inline**, so the cases are next to the assertions.
- **`t.Fatalf` for a precondition and `t.Errorf` for an independent check**, so one bad case does not hide five others.

The failure mode is the one this chapter opened with: **a table enumerates one dimension well and silently fixes the others.** Seventeen header forms at a single size is not a test of a two-parameter function. When a function takes more than one interesting input, the table should be a *product* of their small domains, not a list of the interesting values of one.

## Fakes, not mocks

Chapter 2 measured the design consequence: a consumer-declared interface made the fake six lines, and a handler holding `*sql.DB` made it uncompilable. The testing consequence follows.

```go
type fakeRepo struct {
    saved *order.Order
    err   error
}

func (f *fakeRepo) Save(_ context.Context, o *order.Order) error { f.saved = o; return f.err }
func (f *fakeRepo) Get(context.Context, string) (*order.Order, error) { return f.saved, f.err }
```

That is the whole thing: a struct with the behaviour you need and fields to inspect afterwards. What it gives up relative to a mock framework is *call verification* — "was `Save` called exactly once with these arguments" — and giving that up is usually correct, because **asserting on calls tests the implementation, while asserting on state tests the behaviour.** A refactor that changes how many times a collaborator is called should not break a test.

Three cases where a fake wins decisively, and one where it does not:

- **Error injection.** A field that makes the next call fail is simpler than any mock DSL, and it is how you test the paths Chapter 4 is about.
- **Stateful behaviour.** A fake store that is a `map` catches ordering bugs a mock returning canned values cannot.
- **Clocks.** A `func() time.Time` field (Chapter 3's usable-zero-value rule) removes every `time.Sleep` from a test. Module 05, Chapter 12 measured sleep-based tests flaking at 0.15% under load, and `testing/synctest` as the alternative for anything concurrent.
- **Where a mock is genuinely better**: verifying that an effect *did not* happen, or that an idempotent operation called a payment provider exactly once (Chapter 10). A counter field on the fake covers most of this; a framework is a convenience, not a capability.

## Golden files: cheap, and a readable specification

A golden file is the right tool when output is large, structured, and best reviewed by eye — rendered templates, generated SQL, API response bodies, formatted reports.

```go
var update = flag.Bool("update", false, "rewrite the golden file")
// go test ./pkg -run TestGolden -update
```

The committed file doubles as documentation. This one is the parser's whole behaviour at three resource sizes, legible without reading any Go:

```
size=1     bytes=0-499    -> bytes 0-0/1        len=1
size=1     bytes=500-     -> error: range: unsatisfiable
size=10    bytes=-500     -> bytes 0-9/10       len=10
size=1000  bytes=900-5000 -> bytes 900-999/1000 len=100
```

Two disciplines make this safe rather than dangerous. **Read the diff before committing an update** — `-update` makes it trivial to bless a regression, and the only defence is the reviewer. And **keep goldens deterministic**: no timestamps, no map iteration order, no addresses. A golden that changes spuriously gets regenerated reflexively, and then it asserts nothing.

## Integration tests that stay fast

Fakes verify your code; only the real dependency verifies your assumptions about *it* — that the SQL is valid, the migration applies, the unique constraint fires, the driver maps the type you expect. Chapter 9's pool measurements say nothing about whether your query parses.

The structure that keeps both affordable:

```go
func TestStore_Integration(t *testing.T) {
    if testing.Short() {
        t.Skip("integration test: needs a database")
    }
    db := startPostgres(t)   // testcontainers-go, or a docker-compose service
    ...
}
```

- **Guard with `testing.Short()` or a build tag**, so `go test -short ./...` is the fast inner loop and the full suite runs in CI. `projects/README.md` makes this a convention for this repository.
- **One container per package, not per test**, via `TestMain` — container startup is seconds and dominates everything else.
- **Migrate once, isolate per test** with a transaction rolled back, or a unique schema per test. Shared mutable state across tests is the usual source of order-dependent flakes.
- **`t.Cleanup` rather than `defer`** for teardown, so helpers can register their own cleanup.
- **Assert on the error you expect**, not merely that it failed: a unique-violation test that passes because the table does not exist is the classic false green.

## What breaks this design?

- **Boundary sweeps need you to know the boundaries.** Four sizes found this bug; a bug at size 4096 would need the right guess. The sweep is cheap insurance over the *standard* boundaries (0, 1, 2, max), not a proof.
- **Fuzzing has a maintenance cost people underestimate.** A corpus grows, seeds go stale as the API changes, and a target that skips too much input silently stops testing. A fuzz target that has not found anything in six months may be working or may be broken, and nothing distinguishes those. ([Module 18](../18-testing/06-fuzzing.md) counts how many inputs get past the first check, which does.)
- **Property-based testing is the missing middle, and the standard library has only a frozen version of it.** `testing/quick` generates random values, but it does not shrink a failing one, and it accepts no new features. The sweep above is a hand-rolled, exhaustive version of what a modern property-based library generates and shrinks. [Module 18](../18-testing/05-properties-and-models.md) takes this up properly; until then the hand-rolled loop is the pragmatic answer.
- **Fakes drift from the real thing.** A fake store that never returns a unique-constraint violation makes a code path untestable, and a fake that is too faithful becomes a second implementation to maintain. The resolution is that fakes verify *your* logic and integration tests verify the dependency's, and neither substitutes for the other. [Module 18](../18-testing/03-the-fake-that-lies.md#the-same-tests-for-both) runs one suite against both.
- **Integration tests buy confidence with wall-clock time**, and a suite that takes 20 minutes stops being run before a push. Keeping `-short` genuinely fast is the only thing that protects the inner loop.
- **Tests are code with no tests.** The weak suite above is a working demonstration: 75% coverage, green, worthless. The only check on a test is whether it has ever failed for a real defect — which argues for deliberately breaking the code and confirming the suite notices (the last exercise below).

## Experiment

The claims under test: *a 17-case table test misses the bug; 35 million fuzz executions across two targets miss it; 24 enumerated cases find it immediately, and so does the fuzzer with a seed near the boundary; a suite asserting nothing reaches 75% coverage.*

```bash
cd projects
go test ./labs/06-go-production/testlab/                                   # the suite as shipped: green
go test ./labs/06-go-production/testlab/ -run XXX -fuzz FuzzParseRange -fuzztime 30s
go test ./labs/06-go-production/testlab/ -run XXX -fuzz FuzzParseRangeConstrained -fuzztime 60s
go test -tags findbug ./labs/06-go-production/testlab/ -run TestBoundary -v  # fails, as intended
go test -tags weak -cover ./labs/06-go-production/testlab/ -run TestWeakCoverage
go test -cover ./labs/06-go-production/testlab/ -run 'TestParseRange$|TestContentRangeGolden'
```

Predict, then measure:

1. Add `f.Add("bytes=-500", int64(0))` as a seed and re-run the fuzz target. It fails instantly — which proves the bug was always reachable and the search was the problem. What does that tell you about seeding a corpus from production inputs?
2. Give `ParseRange` a *structural* bug instead — make it index `spec[dash+1]` without checking the length — and fuzz for 10 seconds. Compare the time-to-find with the boundary bug. That contrast is the chapter's rule, measured.
3. Extend the boundary sweep to sizes 0–3 *and* `math.MaxInt64` and `MaxInt64-1`. Does anything new appear? How many cases is that?
4. Write the property-based version: generate 10,000 random (header, size) pairs with `size` drawn from a small distribution, and compare time-to-find with both fuzz targets. Which would you put in CI?
5. Run the weak suite with `-coverprofile` and open `go tool cover -html`. Every line is green. Decide what, if anything, the HTML view is good for.
6. Delete one `if` from `ParseRange` (for instance the `first >= size` check) and run the full default suite. If it still passes, you have found a gap the coverage number was hiding.

## Exercises

1. **Code review.** Name the defect and what it fails to catch: a test asserting `err.Error() == "range: malformed"`; a table test with cases named `"case1"`…`"case9"`; `if err != nil { t.Skip() }`; a golden file containing `time.Now()`; a mock asserting `Save` was called twice; an integration test with no `testing.Short()` guard.
2. **Design.** Specify the test suite for Chapter 5's configuration loader: which tests are table-driven, what the fake sources are, what the boundary sweep enumerates, what belongs in a golden file, and the one test that must use the real environment.
3. **Debugging.** A suite has 92% coverage and a bug reaches production in a function whose lines are all covered. Give three distinct mechanisms by which that happens, and the single change to the suite that addresses each.
4. **Estimation.** A suite has 2,000 unit tests at 3 ms each and 60 integration tests at 1.2 s, with a container startup of 4 s per package across 8 packages. Compute the `-short` and full runtimes. Then decide what you would change to keep the inner loop under 10 seconds.
5. **Implementation.** Write the boundary sweep for a function of your own that takes two or more numeric parameters, enumerating 0, 1, 2, max−1, max for each. Report the case count and anything it found.
6. **Failure injection (the important one).** Take a test suite you trust, introduce three plausible one-line bugs into the code it covers, and record how many the suite catches. That ratio, not coverage, is what your suite is worth.

## Common misconceptions

- **"High coverage means well tested."** A suite whose only assertion is "it does not panic" reached **75.0%**, against 79.5% for the real tests. Coverage counts executed lines, not verified behaviour.
- **"Fuzzing will find edge cases for you."** Measured: 35 million executions across two targets missed a boundary bug that 24 enumerated cases found immediately, because the bug needed one scalar value, produced no new coverage, and lay ten steps from the nearest seed.
- **"A bigger fuzz budget would have found it."** The narrowed target ran twice as long over a 65,536-value domain and still missed it. Coverage-guided search does not accumulate progress on inputs that change no coverage.
- **"Fuzzing is therefore not worth it."** It is excellent at structural bugs, panics and round-trip properties, its corpus becomes free regression tests, and the target that missed this bug will catch the next parsing bug.
- **"Table tests are thorough."** They are thorough in the dimension you enumerate. Seventeen header forms at one fixed size tested one of two parameters.
- **"Mocks let you assert the interaction, which is more precise."** More precise about the implementation. State assertions survive refactors; call assertions break on them.
- **"Golden files are brittle."** They are brittle when non-deterministic. The real hazard is the opposite: `-update` makes blessing a regression a single keystroke.
- **"Integration tests are too slow to keep."** They are too slow to run on every save, which is what `-short`, one container per package and transaction isolation are for.

## Interview perspective

Testing questions are a good place to be specific and unfashionable. The strongest single point from this chapter is that coverage measures execution rather than verification — with the number attached (75% from a suite asserting nothing) rather than as an opinion. The second is knowing what each technique is structurally able to find: fuzzing for shape, exhaustive sweeps for values, tables for documented behaviour, integration tests for your assumptions about the dependency. Saying that you prefer fakes to mocks *because* call assertions test the implementation and state assertions test the behaviour lands better than naming a library. Expect "how do you test code that depends on time" (inject a clock, or `testing/synctest`; never sleep) and "how do you know your tests are any good" — where the strong answer is mutation-style: break the code deliberately and count what the suite catches.

## Solution to the prediction

(1) **No.** The 17-case table passes: it enumerates header forms thoroughly at a single fixed `size`, and the bug is in `size`.

(2) **No.** 12,009,339 executions in 30 seconds, all passing.

(3) The instinctive fix — narrowing `size` from `int64` to `uint16` so the domain is 65,536 values — **also fails**, after 22,623,687 more executions. The real answer is not a fuzzing change at all: the bug needs `size == 0` exactly and produces no new coverage when hit, so coverage-guided search has no gradient toward it. **24 enumerated cases** (sizes 0–3 × six forms) find it instantly. The change that does help the fuzzer is a seed within 100 of the boundary: 0.4 seconds.

(4) The assertion-free suite reaches **75.0%** statement coverage; the table plus golden tests reach **79.5%**.

## Summary

- Coverage measures lines executed. A suite asserting nothing reached 75.0% against the real suite's 79.5% — so use coverage to find *un*covered code and as a trend, never as a gate or a target.
- Fuzzing is coverage-guided: it excels at bugs in the *shape* of input and is structurally poor at bugs needing one specific value that changes no coverage. Measured, 35 million executions missed what 24 enumerated cases found immediately. Seeds near the boundaries repair part of that, because an integer moves by at most 100 per step.
- Keep both. A fuzz target that states invariants earns its place through the next structural bug and a free regression corpus; a nested loop over small numeric domains (0, 1, 2, max−1, max) is the cheapest test most code lacks.
- A table test is thorough only in the dimension it enumerates. For a function with two interesting parameters, take the product of their small domains.
- Name subtests with `t.Run`, assert errors with `errors.Is` on sentinels, never on message text.
- Prefer fakes to mocks: state assertions survive refactors, call assertions break on them. Inject clocks instead of sleeping.
- Golden files are cheap and double as a readable specification; keep them deterministic and read the diff before blessing an update.
- Guard integration tests with `testing.Short()`, one container per package, transaction isolation per test — and assert on the specific error, so a missing table cannot pass as a constraint violation.
- The only real measure of a suite is what it fails for. Break the code deliberately and count.

## Further reading

- [Go Fuzzing](https://go.dev/doc/security/fuzz/) — Go team (docs). How the engine works, including that it is coverage-guided and how the corpus in `testdata/fuzz/` becomes regression tests.
- [`testing` package documentation — `T.Run`, `T.Cleanup`, `Short`, `B.Loop`](https://pkg.go.dev/testing) — Go team (docs). Short, and the semantics that make subtests and cleanup composable.
- [Testing on the Toilet: Test Behavior, Not Implementation](https://testing.googleblog.com/2013/08/testing-on-toilet-test-behavior-not.html) — Google (blog). The one-page version of the fakes-over-mocks argument.
- [`testcontainers-go`](https://golang.testcontainers.org/) (docs). The ergonomic way to get a real dependency per package, with the lifecycle hooks that keep startup out of each test.
