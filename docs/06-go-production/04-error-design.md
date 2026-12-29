---
title: "An error is a value someone has to make a decision with"
sidebar_label: Error design
description: Sentinel vs typed errors, what wrapping costs (~160 ns and ~100 B per layer, charged at creation), the %w-vs-%v failure that keeps its message, one error boundary per layer, and a service error taxonomy that maps to HTTP and gRPC without a switch in every handler.
---

# An error is a value someone has to make a decision with

A `404` becomes a `500`. The diff responsible changed `fmt.Errorf("load order: %w", err)` to `fmt.Errorf("load order: %v", err)` while tidying a log line. The message is byte-identical, the tests pass — they assert on the message — and `errors.Is(err, ErrNotFound)` three layers up now returns false, so the handler takes its default branch. Meanwhile the same failure appears four times in the logs, because each layer logged it before returning it, and the alert on `error` lines fires at four times the real rate.

Both of those are design failures, not coding mistakes: the error carried its information in a string instead of a value, and no layer had been assigned the job of deciding. This chapter is about designing errors so that the code receiving them can decide something, and about the two measured costs — wrapping and logging — that decide where in a service that work belongs.

:::tip[Predict first]
A handler is four layers above a store that returns `ErrNotFound`. Each layer wraps with `%w`. Predict: (1) the cost in nanoseconds and bytes of wrapping, per layer; (2) the cost of calling `.Error()` on the five-deep result; (3) the cost of `errors.Is` against the sentinel at depth 10, and of an `errors.Is` that does *not* match; (4) how many log lines and bytes one failed request produces if every layer logs before returning, versus only the boundary.

Then: which of `%w` and `%v` produces a longer message, and which tool catches the difference?
:::

## What errors cost

`projects/labs/06-go-production/errlab`, six rounds through `benchstat`, on the machine from Chapter 1:

```
                          sec/op          B/op       allocs/op
SentinelReturn-16        2.217n ± 16%     0.00        0
ErrorsNew-16             20.18n ± 51%    16.00        1
TypedError-16            30.05n ± 15%    64.00        1
WrapDepth1-16            174.8n ± 58%    56.00        2
WrapDepth5-16            777.4n ±  6%     376.0       6
WrapDepth10-16           1.579µ ±  9%     984.0      11
StackCapture-16          359.8n ±  3%    64.00        1
StackCaptureFormatted-16 754.7n ±  3%     632.0       7
IsDepth1-16              8.793n ±  4%     0.00        0
IsDepth5-16              22.27n ±  3%     0.00        0
IsDepth10-16             39.39n ±  6%     0.00        0
IsMiss-16                42.05n ±  4%     0.00        0
AsDepth5-16              130.0n ±  2%     8.00        1
AsTypeDepth5-16           19.4n ±  1%     0.00        0
MessageFormat-16         2.017n ± 51%     0.00        0
```

(`AsTypeDepth5` was added later, with `As` measured again next to it at 125 ns.) Four facts to build on.

**Wrapping costs about 160 ns and 100 bytes per layer** (175 ns at depth 1, 777 at 5, 1.58 µs at 10 — roughly linear per layer, with the per-layer byte count growing as the message does). **Inspection is nearly free**: `errors.Is` is 8.8–42 ns with *zero* allocations, and even a complete miss walking ten layers is 42 ns. So the asymmetry runs the opposite way to most people's intuition: producing errors is the expensive half, examining them is not. Checking five sentinels in a handler costs ~200 ns; wrapping once costs more.

**The surprise is `MessageFormat`: 2 ns and zero allocations to format a ten-layer error.** That is because **[Implementation detail]** `fmt.Errorf` in Go 1.26 formats eagerly — it builds the full message at construction and stores it, so `Error()` afterwards is a field read. The consequence is the one design rule in this chapter you can derive from a number: **you pay the ~160 ns and ~100 B per layer on every failing path, whether or not anything ever reads the string.** A handler that returns `ErrNotFound` for a missing key on a hot read path, wrapped five layers deep, spends 777 ns and 376 bytes per miss producing a message nobody logs. Returning the bare sentinel costs 2.2 ns and nothing.

**A stack trace is 360 ns to capture and 755 ns to format**, which is what error libraries that attach a stack to every error charge per error. That is affordable for genuinely exceptional errors and not affordable for expected ones — the same split again.

That gives the policy:

> **Expected errors are values, returned unwrapped or wrapped once. Unexpected errors get context at every layer that can add some.** The question to ask at each `return err` is not "should I add context" but "is this path one the service takes routinely?"

## Sentinel, typed, or opaque

Three shapes, and the choice follows from what the *caller* must decide.

**Sentinel** — `var ErrNotFound = errors.New("order: not found")`. Use when the only decision is which of a few known outcomes occurred, and there is no payload. Free to return (2.2 ns), cheap to check, and part of your API surface forever (Chapter 3: a sentinel is a promise).

**Typed** — a struct implementing `error`, with the fields the caller needs:

```go
type ValidationError struct {
    Field  string
    Reason string
}

func (e *ValidationError) Error() string {
    return fmt.Sprintf("invalid %s: %s", e.Field, e.Reason)
}
```

Use when the caller needs data, not just identity — which field failed, how long to wait, which key conflicted. The test is simple: **if a caller would otherwise parse your error message, the data belongs in a type.** `net.Error` (with `Timeout()`), `*url.Error`, and `*pq.Error` all exist for this reason.

**Opaque** — return an error whose type the caller cannot inspect, documenting only that it failed. Correct more often than it is used: if no caller should branch on the cause, exposing the cause creates a dependency you must keep. Wrapping with `%w` always exposes; `%v` deliberately does not, and that is the only legitimate use of `%v` on an error.

Two rules that keep this from rotting:

- **`Unwrap` is a promise.** Exposing a wrapped error means callers may `errors.Is` it, and changing what you wrap is then a breaking change — so a library that wraps `*pq.Error` has made PostgreSQL part of its API.
- **Pointer receivers for typed errors, and compare with `errors.As`, not `==`.** Two `ValidationError` values with the same fields are `==`-equal, which makes accidental equality tests pass for the wrong reason.

## The `%w`-versus-`%v` failure, measured

The lab's first demonstration, verbatim:

```
  wrapped with %w: "load order: order: not found"
  wrapped with %v: "load order: order: not found"
  identical messages:    true
  errors.Is with %w:     true
  errors.Is with %v:     false   <- a 404 just became a 500
  errors.Unwrap of the %v version: <nil>
```

Nothing in the message, the logs, a message-asserting test, or `go vet` distinguishes them. (A separate linter does: [`errorlint`](https://github.com/polyfloyd/go-errorlint) with its `-errorf` check, which `golangci-lint` can run.) This is the strongest available argument for **tests that assert on `errors.Is`, never on message text** — a test comparing `err.Error()` to a string passes in both columns, and a test asserting `errors.Is(err, ErrNotFound)` fails exactly where behaviour changed.

A second trap the lab provokes, with its real output:

```
  target **ValidationError: matched=true field=qty
  target *ValidationError via an any parameter: panic:
    errors: *target must be interface or implement error
```

`errors.As` requires a pointer to a type implementing `error`; `*ValidationError` implements it, `ValidationError` does not. Written directly, **`go vet` catches this** (`second argument to errors.As must be a non-nil pointer to either a type that implements error, or to any interface type`) — one of the better reasons to have vet in CI. Routed through a helper taking `any`, which is exactly how generic error-mapping helpers are written, vet cannot see the type and it panics in production, on a line that only runs once something has already gone wrong.

**Go 1.26 removes the trap.** `errors.AsType` takes the type instead of a target and returns the value:

```go
if ve, ok := errors.AsType[*ValidationError](err); ok {
    return ve.Field
}
```

There is no pointer to get wrong, and a type that does not implement `error` does not compile, inside a generic helper either. It also needs no reflection: 19 ns and no allocation against 125 ns and one. Use it in new code, and keep `errors.As` for modules that still support older Go versions.

## One boundary decides; the others add context

The log-amplification measurement, with a four-layer call stack:

```
  log at every layer:        3 log lines, 403 bytes per failed request
  log once at the boundary:  1 log lines, 157 bytes per failed request
```

**2.6× the log volume for the same information**, and a worse problem than volume: the error-rate graph counts three events per failure, so no dashboard reads as the truth, and deduplicating in the query is guesswork.

The rule that fixes it:

> **Handle an error exactly once. Every other layer either adds context and returns it, or returns it untouched.** Handling means: logging it, converting it to a status, retrying, or deliberately swallowing it.

In a service the boundaries are few and identifiable: the HTTP or gRPC handler, the message-consumer loop, the scheduled-job runner, and `main`. Each is the last place that sees the error, which is what makes it the right place to log — nothing above it will.

```go
// The boundary: the only layer that logs, and the only one that maps.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    order, err := h.svc.Load(r.Context(), r.PathValue("id"))
    if err != nil {
        status, msg := classify(err)
        // The full chain goes to the log; only the class goes to the caller.
        h.log.ErrorContext(r.Context(), "load order failed",
            "err", err, "status", status, "order_id", r.PathValue("id"))
        http.Error(w, msg, status)
        return
    }
    writeJSON(w, order)
}
```

Two details that matter more than they look:

- **Log the error, return the class.** The chain contains table names, SQL fragments, and internal hostnames; the caller gets `"not found"` and a status. Returning `err.Error()` to a client is the most common accidental information leak in Go services ([Module 19](../19-security/index.md) is about the rest of that problem).
- **Add context that the layer above does not already have.** `fmt.Errorf("repo.get: %w", err)` adds nothing a stack-aware logger could not infer, and costs 160 ns. `fmt.Errorf("get order %s for tenant %s: %w", id, tenant, err)` adds the two values you will want at 3 a.m. Identifiers, not layer names.

## A taxonomy, so the mapping lives in one place

A handler that switches on five sentinels and three types is the symptom of a missing taxonomy. Services have remarkably few error *classes*, and everything useful follows from naming them:

| Class | Means | HTTP | gRPC | Retryable by the caller? | Who is paged |
|---|---|---|---|---|---|
| `Invalid` | the request is wrong and will stay wrong | 400 / 422 | `InvalidArgument` | no | nobody |
| `Unauthenticated` / `Forbidden` | identity missing or insufficient | 401 / 403 | `Unauthenticated` / `PermissionDenied` | no | nobody |
| `NotFound` | the thing does not exist | 404 | `NotFound` | no | nobody |
| `Conflict` | state prevents it (version, uniqueness) | 409 | `Aborted` / `AlreadyExists` | only after re-reading | nobody |
| `Throttled` | we are shedding deliberately | 429 | `ResourceExhausted` | **yes**, after `Retry-After` | if sustained |
| `Unavailable` | a dependency failed; try again | 503 | `Unavailable` | **yes**, with backoff | if sustained |
| `Timeout` | we gave up waiting | 504 | `DeadlineExceeded` | **yes**, if idempotent | if sustained |
| `Internal` | a bug: an invariant we believed is false | 500 | `Internal` | no — it will fail again | **yes, always** |

The column that earns the table is *retryable*: it is the contract your caller's retry policy reads (Chapter 10), and it is the one piece of information a bare `500` destroys. The column that earns it twice is *who is paged* — `Internal` is the only class that is always a bug, which makes "ratio of `Internal` to all errors" a far better alert than "error rate".

Implemented, the whole mapping is one function and one type:

```go
type Class int

const (
    ClassInternal Class = iota // the zero value is the safe default: a bug, page someone
    ClassInvalid
    ClassUnauthenticated
    ClassForbidden
    ClassNotFound
    ClassConflict
    ClassThrottled
    ClassUnavailable
    ClassTimeout
)

// Error is the one error type a service's own layers produce.
type Error struct {
    Class   Class
    Op      string // "orders.Load"
    Message string // safe to show a caller
    err     error  // the cause, wrapped; nil if there is none
}

func (e *Error) Error() string {
    if e.err == nil {
        return e.Op + ": " + e.Message
    }
    return e.Op + ": " + e.err.Error()
}
func (e *Error) Unwrap() error { return e.err }

// ClassOf is the only place a cause becomes a class, so adding a dependency
// means editing one function.
func ClassOf(err error) Class {
    if e, ok := errors.AsType[*Error](err); ok {
        return e.Class
    }
    switch {
    case errors.Is(err, context.DeadlineExceeded):
        return ClassTimeout
    case errors.Is(err, context.Canceled):
        return ClassTimeout // the caller left; not our bug
    case errors.Is(err, sql.ErrNoRows):
        return ClassNotFound
    }
    return ClassInternal
}
```

`ClassInternal` as the zero value is deliberate: an unclassified error is a bug until someone says otherwise, which fails in the direction that gets noticed. The inverse default — unknown means `Unavailable` — produces services that retry their own bugs.

**[Common practice]** This is the shape Google's `status` package, `gRPC`'s canonical codes, and the error model in most large Go services converge on; the gRPC code list is worth reading as a catalogue of the distinctions that turned out to matter.

## What breaks this design?

- **Classification happens where the cause is known, and that is not always the boundary.** A `sql.ErrNoRows` from an inner query may mean `NotFound` to one caller and `Internal` to another (the row *must* exist). Classifying at the boundary gets this wrong; the fix is that the layer which knows the meaning assigns the class, and the boundary only reads it.
- **One `Error` type invites a god error.** It accretes fields — `RetryAfter`, `Fields`, `TraceID` — until it is a bag. The pressure is real; the defence is that the struct only holds what the *boundary* needs, and anything only one caller needs stays a typed error of its own.
- **`Unwrap` leaks your dependencies into your API.** Wrapping a driver error with `%w` means callers can and will `errors.Is` it, and swapping drivers then breaks them. For a published package, classify and wrap opaquely; for internal layers, exposing the cause is worth more than hiding it.
- **Context cancellation is not an error class so much as a different question.** `context.Canceled` usually means the caller left, which is not a failure of yours and should not count in your error rate — but it is indistinguishable from a cancellation you caused. Chapters 10 and 11 separate them with explicit accounting.
- **Error values are not a substitute for a trace.** A chain tells you the path through *your* code; it says nothing about which of three concurrent dependency calls was slow. Chapter 11's traces answer that, and the error chain is the wrong place to reimplement it.
- **Multi-errors break single-class mapping.** `errors.Join` returns something with several causes and therefore several classes; validation of twenty fields is the common case. Decide a precedence rule (most-specific client error wins; any `Internal` wins over everything) or the mapping becomes order-dependent.

## Experiment

The claims under test: *wrapping costs ~160 ns and ~100 B per layer and is charged at creation; `Error()` afterwards is free; `errors.Is` costs nothing and a miss pays full depth; `%v` keeps the message and breaks `Is`; logging at every layer costs 2.6× the volume.*

```bash
cd projects
go test -bench . -benchmem -count 6 ./labs/06-go-production/errlab/ | tee /tmp/err.txt
go run golang.org/x/perf/cmd/benchstat@latest /tmp/err.txt
go run ./labs/06-go-production/errlab/boundary
```

Predict, then measure:

1. Replace the five `fmt.Errorf("layer %d: %w", …)` calls with a typed error that stores the cause and formats lazily (build the message in `Error()`, not in the constructor). Predict the change to `WrapDepth5` and to `MessageFormat`; then say which shape you want on a path that fails 10,000 times a second and is never logged.
2. Add a benchmark for `errors.Is` against a chain where the sentinel is at the *top*. Compare with `IsDepth10`. What does the difference tell you about the order to check sentinels in a handler?
3. Add a `ClassOf` benchmark that checks eight classes against a ten-deep chain that matches none. Is the result fast enough to run per request? Compare with the cost of the request's one wrap.
4. In `boundary`, make the middle layer log *and* swallow the error, returning nil. Predict what the boundary logs and what the caller sees; this is the shape of most "the service returned 200 and did nothing" incidents.
5. Measure `errors.Join` of 20 validation errors, then `errors.Is` against it. Does the walk cost scale with the number of joined errors, and what does that imply for field-level validation on a large payload?

## Exercises

1. **Code review.** Reject or accept, with reasons, and name the production symptom of each: (a) `if err != nil { log.Error(err); return err }` in a repository method; (b) `return fmt.Errorf("error: %v", err)`; (c) `http.Error(w, err.Error(), 500)`; (d) `if err.Error() == "not found"`; (e) a `Repository` that returns `*pq.Error` unwrapped.
2. **Design.** Design the error type for a payments client where callers must distinguish: the card was declined (final), the gateway timed out (unknown outcome — may have charged), and a malformed request. State what each caller is expected to do, and what you expose so they can.
3. **Debugging.** A service's error rate triples at 03:00 with no deploy and no latency change. The logs show three times as many `error` lines with the same messages. Give two hypotheses and the one query that distinguishes them.
4. **Estimation.** A service handles 4,000 requests/s, 2% fail, and each failure is wrapped at 5 layers and logged at 3. Estimate bytes of log per day and CPU time spent constructing error messages. Then compute both for the version that wraps twice and logs once, and say whether either number would have been worth an engineer's week.
5. **Implementation.** Write `ClassOf` for your own service, including the HTTP and gRPC mappings, plus a table test asserting that every class maps to a distinct status and that an unclassified error maps to `Internal`. Then add the `Internal`-ratio metric from this chapter.
6. **Failure injection.** Change one `%w` to `%v` in a service you have and run the tests. If they pass, that is the finding; write the test that would have failed.

## Common misconceptions

- **"Wrapping is free."** ~160 ns and ~100 B per layer, charged when the error is *created*, not when it is logged — measured. On an expected-error path that is pure waste.
- **"`Error()` is expensive, so don't log deep chains."** Backwards: `Error()` on a ten-deep chain is 2 ns and zero allocations because `fmt.Errorf` already built the string.
- **"`%v` and `%w` differ only in style."** They produce byte-identical messages and opposite `errors.Is` behaviour. Tests on message text cannot tell them apart; tests on `errors.Is` can.
- **"`errors.Is` is slow, so cache the classification."** 8.8–42 ns with zero allocations, including a full miss.
- **"Log the error where it happens, so you have the most context."** The most context exists at the *top*, after every layer has added its identifiers. Logging at the bottom gives you the least context, three times.
- **"Returning `err.Error()` to the client is helpful."** It is an information leak and a coupling: clients start parsing it.
- **"Every error needs a stack trace."** 360 ns to capture, 755 ns to format, per error. Worth it for `Internal`; waste for `NotFound`. A wrapped chain with identifiers is usually more useful than a stack anyway, because it carries values rather than line numbers.

## Interview perspective

"How do you handle errors in Go?" is an invitation to recite `if err != nil`; the strong answer reframes it as who decides. Saying that an error is handled exactly once, at a boundary, and that every other layer adds identifiers and returns, puts you immediately in a different category. Naming the retryable/not-retryable distinction as the contract a caller's retry policy depends on connects errors to resilience, which is where senior interviews go next. Knowing that `%w` and `%v` differ invisibly in the message and visibly in `errors.Is`, and that `errors.AsType` replaces `errors.As` since Go 1.26, are concrete signals of having maintained Go in production. Expect "how do you map errors to HTTP status codes" — the answer is a taxonomy with a single mapping function, not a switch per handler, and the follow-up worth volunteering is that unclassified must default to `Internal` so unknown errors get looked at rather than retried.

## Solution to the prediction

(1) **~160 ns and ~100 B per layer** (175 ns/56 B at depth 1, 777 ns/376 B at 5, 1.58 µs/984 B at 10). (2) **2 ns and zero allocations** — `fmt.Errorf` already built the message at creation, which is why (1) is charged on every failing path whether or not anyone logs. (3) **39 ns** at depth 10, **42 ns** for a complete miss, both with zero allocations — inspection is effectively free. (4) **3 lines and 403 bytes** logging at every layer against **1 line and 157 bytes** at the boundary, 2.6×.

Neither verb produces a longer message — they are **byte-identical** — and **nothing in the toolchain catches the difference**: not the compiler, not vet, and not a test that asserts on message text. A test asserting `errors.Is` does, and so does the separate linter `errorlint`.

## Summary

- Producing errors is the expensive half (~160 ns and ~100 B per wrap, charged at creation); inspecting them is nearly free (`errors.Is` 8.8–42 ns, zero allocations). Return expected errors unwrapped; wrap what is unexpected, with identifiers rather than layer names.
- `fmt.Errorf` formats eagerly, so a ten-deep `Error()` costs 2 ns — and the wrapping cost is paid even when nothing reads the message.
- Sentinel for identity, typed for data a caller must act on, opaque when no caller should branch. `Unwrap` is a promise, and it makes your dependencies part of your API.
- `%w` and `%v` give identical messages and opposite `errors.Is` results, and neither the compiler nor vet catches it: assert on `errors.Is`, never on message text. `go vet` does catch the `errors.As` value-target mistake, unless an `any` parameter hides it. `errors.AsType` (Go 1.26) cannot be used wrongly in this way, and is six times faster.
- Handle an error exactly once, at a boundary — measured, logging at every layer cost 2.6× the volume and tripled the apparent error rate. Log the chain; return the class.
- Give the service one error taxonomy with a single `ClassOf`, carrying the retryable flag your callers' retry policy needs. Default unknown to `Internal`, and alert on the `Internal` ratio rather than the error rate.

## Further reading

- [`errors` package documentation and `fmt.Errorf`'s `%w`](https://pkg.go.dev/errors) — Go team (docs). Short, and the precise contracts for `Is`, `As`, `Unwrap`, and multi-error `Join`.
- [Working with Errors in Go 1.13](https://go.dev/blog/go1.13-errors) — Damien Neil & Jonathan Amsterdam, Go blog (blog). The design rationale for wrapping, including why `Is`/`As` exist instead of type assertions.
- [gRPC canonical error codes](https://grpc.io/docs/guides/status-codes/) — gRPC (docs). The best existing catalogue of the error distinctions that matter between services, and the source of most service taxonomies.
- [`net.Error`](https://pkg.go.dev/net#Error) and [`*url.Error`](https://pkg.go.dev/net/url#Error) — the Go source (source). Typed errors in the standard library, including `Timeout()` as the canonical "the caller needs to decide, so give them a method, not a string".
