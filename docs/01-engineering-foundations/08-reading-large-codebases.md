---
title: "Reading large codebases"
description: A method for answering a precise question about an unfamiliar system in bounded time — entry points, one path end to end, invariants, state transitions, tests, history — practiced on sync.Once and singleflight.
---

# Reading large codebases

"Does our gRPC client retry on `UNAVAILABLE`?" A senior engineer answers in twenty minutes with file names and a line number. A mid-level engineer spends a day reading `grpc-go` top to bottom and answers "I think so". The difference is not reading speed. The senior engineer knew what to look for, where such things live, and when to stop.

Most of your career is spent in code you did not write: your team's service, a dependency that is misbehaving, a runtime whose behavior you need to predict, an open-source system you are evaluating. The skill is not "understanding the codebase" — nobody understands a 300,000-line codebase — but **answering a precise question about it in bounded time**, and leaving behind a note that saves the next person the search. This chapter teaches the method and practices it on two small, excellent pieces of Go: `sync.Once` and `golang.org/x/sync/singleflight`. Every later module has a source expedition that uses the same method on something bigger.

:::tip[Predict first]
Without looking at the source: two goroutines call `once.Do(f)` at the same instant. Does the *second* caller return before or after `f` has finished executing? Where, mechanically, would that guarantee be implemented — and what would break if it were implemented with a single compare-and-swap instead?
:::

## The method

**1. Write the question down.** "Understand the scheduler" is not a question. "What happens to a goroutine blocked in a syscall when the P is needed elsewhere?" is. A precise question tells you where to stop; without one, you read until you are tired.

**2. Get the shape in ten minutes.** The README, the top-level directory layout (`cmd/`, `internal/`, `pkg/`, or whatever the project uses), `go.mod` for what it depends on, the size (`find . -name '*.go' | xargs wc -l`), and the test file names — which enumerate what the authors considered worth testing. Do not read code yet. You are building a map.

**3. Find the entry points.** `func main`, HTTP handlers, gRPC service registrations, the top of the request path, the top of the data path. `grep -rn 'func main\|http.Handle\|RegisterServer\|func (s \*Server) Serve'` finds them in most Go projects. Entry points are where control enters; everything else is reachable from them.

**4. Follow one path end to end, top-down, without branching.** Pick the path your question is about — one request, one message, one write — and trace it from entry to exit. Keep a scratch call stack in your notes: `Serve → conn.serve → ServeHTTP → handler → ...`. When the path forks, note the fork and keep going down the branch that matters to your question. Resist the urge to understand each function fully; you need its role in the path, not its internals.

**5. Find the central data structure and its invariants.** Every subsystem has one or two structs at its center — the connection, the log, the call, the state machine. Read their definitions and their comments *slowly*. Invariants live in three places: comments containing "must", "guarantees", "protected by", "only after"; the placement of mutex fields (a `mu` above a group of fields protects that group, by convention — **[Common practice]**); and assertions. This is the most valuable ten minutes in the whole exercise.

**6. Find where state changes.** Writes to the central struct, lock acquisitions, channel sends, atomic operations. `grep -n 'mu.Lock\|\.Store(\|<-'` on the core file. The transitions are where bugs live and where your question is usually answered.

**7. Read the tests as documentation.** Test names enumerate behaviors; table-driven cases enumerate edge cases; a test that exists for a bug has the bug's number in it. If your question is "what happens when X", search the tests for X before the code.

**8. Use history for "why".** `git log -S 'symbol'` finds the commit that introduced or changed a symbol; `git blame` finds the commit behind a line; commit messages and linked reviews (Go's source is full of `golang.org/cl/NNN` references) explain the reasoning. Code says what; history says why.

**9. Run it and instrument it.** For a dynamic question — does this happen, in what order, how often — reading is slow and running is fast. Add a `println`, run one test with `go test -run 'TestName' -v`, use the race detector, attach a debugger (`dlv test`), take a profile. Module 04 adds the runtime tools.

**10. Write half a page.** Responsibilities, the path, the central structure and its invariants, where the transition you cared about happens, and two or three things you would worry about in production. Put it where the next person will find it. The note is the deliverable; the reading was the cost.

The method is bounded: steps 2–3 take fifteen minutes, steps 4–6 take an hour for most questions, steps 7–9 take as long as the question deserves. If you are three hours in with no answer, your question was not precise enough, or the answer is dynamic and you should be running it rather than reading it.

### Tools

For Go specifically: `go doc pkg.Symbol` for documentation without leaving the terminal; `gopls` (through your editor) for *references* and *implementations*, which are the two searches `grep` does badly; `go list -deps ./...` and `go mod graph` for dependency structure; `go env GOROOT` and `go env GOMODCACHE` to find the standard library and downloaded modules — every dependency's source is on your disk, readable, and the `pkg/mod` copy is exactly the version you build against; `go build -gcflags=-m` for what the compiler decided; `git log -S` and `git blame` for history.

## Expedition 1: `sync.Once`

The question: *how does `Once` guarantee that every caller of `Do` returns only after `f` has completed, and what does that cost on the fast path?* The file is `$(go env GOROOT)/src/sync/once.go`; it is under a hundred lines including comments. This is the Go 1.26 version.

The central structure:

```go
type Once struct {
	_ noCopy

	// done indicates whether the action has been performed.
	// It is first in the struct because it is used in the hot path.
	// The hot path is inlined at every call site.
	// Placing done first allows more compact instructions on some architectures (amd64/386),
	// and fewer instructions (to calculate offset) on other architectures.
	done atomic.Bool
	m    Mutex
}
```

Three things in nine lines. `noCopy` makes `go vet` complain if a `Once` is copied after use — a struct containing a mutex must not be copied, and this is how the standard library enforces it statically. The `done` flag is an *atomic* — reads of it need no lock. And the comment about field order is a performance note from someone who measured: the flag is first so that the inlined fast path computes its address with fewer instructions. **[Implementation detail]**, and a good example of what a performance comment should look like: the reason, and the architectures it matters on.

The transition:

```go
func (o *Once) Do(f func()) {
	// Note: Here is an incorrect implementation of Do:
	//
	//	if o.done.CompareAndSwap(false, true) {
	//		f()
	//	}
	//
	// Do guarantees that when it returns, f has finished.
	// This implementation would not implement that guarantee:
	// given two simultaneous calls, the winner of the cas would
	// call f, and the second would return immediately, without
	// waiting for the first's call to f to complete.
	// This is why the slow path falls back to a mutex, and why
	// the o.done.Store must be delayed until after f returns.

	if !o.done.Load() {
		// Outlined slow-path to allow inlining of the fast-path.
		o.doSlow(f)
	}
}

func (o *Once) doSlow(f func()) {
	o.m.Lock()
	defer o.m.Unlock()
	if !o.done.Load() {
		defer o.done.Store(true)
		f()
	}
}
```

The authors answered the prediction question in a comment, and the comment is the most instructive part of the file. The obvious implementation — one compare-and-swap — is wrong, because the loser of the race would return while `f` is still running, and would then use whatever `f` was supposed to initialize. The guarantee that *every* `Do` returns only after `f` completes (**[Guaranteed]**, in the package documentation: "no call to Do returns until the one call to f returns") requires the losers to *wait*, and waiting requires a mutex.

Now walk the two paths.

*Fast path.* `Do` loads `done`; if it is set, return. One atomic load — on amd64 a plain `MOV`, since loads are already acquire-ordered on that architecture (**[Implementation detail]** of the hardware, not the language) — and no function call, because `Do` is small enough to inline and `doSlow` is outlined precisely to keep it that way. This is the cost of `Once` after initialization: roughly the cost of reading a field.

*Slow path.* Take the mutex. Check `done` **again** — because between the first load and acquiring the lock, another goroutine may have completed `f` and released the lock; without the second check, `f` would run twice. This is the double-checked locking pattern, and here it is correct because the flag is atomic (in languages without an atomic here, the pattern is famously broken). Then `defer o.done.Store(true)` and call `f`. The store is deferred so it happens *after* `f` returns — and, because it is a `defer`, it also happens if `f` panics, which is why the documentation says "if f panics, Do considers it to have returned; future calls of Do return without calling f."

Why does the fast path's plain `Load` see everything `f` did? This is a memory-model question, and the package documentation answers it: "the return from f synchronizes before the return from any call of once.Do(f)." Mechanically: `f` returns, then the deferred atomic store publishes `done = true`; a later atomic load that observes `true` is ordered after that store (atomics in Go are sequentially consistent — **[Guaranteed]** by the memory model); therefore everything `f` wrote before returning is visible to the caller that saw `done`. The mutex handles the concurrent case; the atomic handles the *after-the-fact* case. Both are needed. Module 04 spends a chapter on exactly this reasoning.

Two questions to answer yourself before moving on: what happens if `f` calls `once.Do` on the same `Once` (the documentation tells you; find the mechanism)? And why is `o.m.Unlock` deferred rather than called after `f()` — what would a panic in `f` do to the lock otherwise?

## Expedition 2: `singleflight`

The question: *when several goroutines ask for the same key at once, what exactly does each one get, and what happens if the one doing the work panics or hangs?* The package is `golang.org/x/sync/singleflight` (v0.23.0 here); find it with `go env GOMODCACHE` after `go get golang.org/x/sync`. It is the mechanism behind cache-stampede prevention in Module 09, and it is about 200 lines.

Shape first: a `Group` and a `call`.

```go
// call is an in-flight or completed singleflight.Do call
type call struct {
	wg sync.WaitGroup

	// These fields are written once before the WaitGroup is done
	// and are only read after the WaitGroup is done.
	val any
	err error

	// These fields are read and written with the singleflight
	// mutex held before the WaitGroup is done, and are read but
	// not written after the WaitGroup is done.
	dups  int
	chans []chan<- Result
}

// Group represents a class of work and forms a namespace in
// which units of work can be executed with duplicate suppression.
type Group struct {
	mu sync.Mutex       // protects m
	m  map[string]*call // lazily initialized
}
```

The invariants are written on the fields. `val` and `err` are written once before `wg.Done` and read only after `wg.Wait` — the `WaitGroup` is what makes that safe without a lock (the memory model guarantees that a `Wait` returning after a `Done` observes everything before the `Done`). `dups` and `chans` are protected by `Group.mu` until the call completes. When you see comments like these, you are looking at code written by someone who reasoned about the memory model explicitly; the comments are the proof.

The transition, in `Do`:

```go
func (g *Group) Do(key string, fn func() (any, error)) (v any, err error, shared bool) {
	g.mu.Lock()
	if g.m == nil {
		g.m = make(map[string]*call)
	}
	if c, ok := g.m[key]; ok {
		c.dups++
		g.mu.Unlock()
		c.wg.Wait()

		if e, ok := c.err.(*panicError); ok {
			panic(e)
		} else if c.err == errGoexit {
			runtime.Goexit()
		}
		return c.val, c.err, true
	}
	c := new(call)
	c.wg.Add(1)
	g.m[key] = c
	g.mu.Unlock()

	g.doCall(c, key, fn)
	return c.val, c.err, c.dups > 0
}
```

Read it as two roles. The **leader** — the first caller for a key — creates a `call`, registers it in the map under the lock, releases the lock, and runs `fn` via `doCall`. A **follower** — any caller that finds the key present — increments `dups`, releases the lock, and blocks on `wg.Wait()` until the leader finishes; then it returns the leader's `val` and `err` with `shared = true`. The lock is held only for the map lookup and mutation, never during `fn`: a slow `fn` for one key does not block callers for other keys.

Now the follower's return: if the leader's `fn` panicked, the follower *re-panics* with the leader's panic value (wrapped with the leader's stack trace); if the leader called `runtime.Goexit`, the follower does too. That answers the first half of the question: a follower gets exactly what the leader got, including its failure modes — a design decision worth noticing, since it means one bad input can panic *every* concurrent caller for that key.

The second half is in `doCall`, which is the most intricate code in the package because it distinguishes three ways `fn` can end: normal return, panic, and `runtime.Goexit` (which is not a panic and cannot be recovered). It uses two nested deferred functions and two flags:

```go
func (g *Group) doCall(c *call, key string, fn func() (any, error)) {
	normalReturn := false
	recovered := false

	// use double-defer to distinguish panic from runtime.Goexit,
	// more details see https://golang.org/cl/134395
	defer func() {
		// the given function invoked runtime.Goexit
		if !normalReturn && !recovered {
			c.err = errGoexit
		}

		g.mu.Lock()
		defer g.mu.Unlock()
		c.wg.Done()
		if g.m[key] == c {
			delete(g.m, key)
		}

		if e, ok := c.err.(*panicError); ok {
			// In order to prevent the waiting channels from being blocked forever,
			// needs to ensure that this panic cannot be recovered.
			if len(c.chans) > 0 {
				go panic(e)
				select {} // Keep this goroutine around so that it will appear in the crash dump.
			} else {
				panic(e)
			}
		} else if c.err == errGoexit {
			// Already in the process of goexit, no need to call again
		} else {
			// Normal return
			for _, ch := range c.chans {
				ch <- Result{c.val, c.err, c.dups > 0}
			}
		}
	}()

	func() {
		defer func() {
			if !normalReturn {
				if r := recover(); r != nil {
					c.err = newPanicError(r)
				}
			}
		}()

		c.val, c.err = fn()
		normalReturn = true
	}()

	if !normalReturn {
		recovered = true
	}
}
```

Follow the three endings. *Normal:* `fn` returns, `normalReturn` becomes true, the inner defer does nothing, the outer defer marks the call done, deletes it from the map, and delivers results to any `DoChan` waiters. *Panic:* `fn` panics, the inner defer recovers it into `c.err` as a `panicError` (with the stack captured at that moment), control returns to `doCall`, `recovered` becomes true, and the outer defer re-panics — in the leader's goroutine, so the leader's caller sees the panic, and every follower re-panics on wake-up. *Goexit:* `fn` calls `runtime.Goexit`; deferred functions still run, but `recover()` returns nil because there is no panic, so neither flag is set, and the outer defer records `errGoexit`. The `golang.org/cl/134395` reference in the comment is where the reasoning was worked out; `git log` would take you there.

Two details reward attention. `if g.m[key] == c` before the delete: `Forget(key)` may have removed this call and a new leader may have registered a fresh one under the same key; deleting unconditionally would evict the wrong call. And the `go panic(e); select {}` when there are channel waiters: a panic in the current goroutine could be recovered by a `defer` further up the leader's stack, leaving `DoChan` waiters blocked forever; panicking in a *new* goroutine makes the panic unrecoverable so the process crashes loudly, and `select {}` parks the current goroutine so it still appears in the crash dump. That is a deliberate choice to fail the process rather than leak a hang, and it is documented in the comment.

Back to the question. *What does each caller get?* The leader's result, whatever it was — value, error, or panic — computed once, at some time between the leader's start and finish. *What if the leader hangs?* Every follower hangs with it: `Do` takes no context, and `wg.Wait` has no timeout. That is the production worry you should write down: **singleflight couples the latency of every concurrent caller to the slowest leader**, and a leader stuck on a dead backend takes all its followers with it. `DoChan` returns a channel you can `select` on against a context — but the leader keeps running regardless, and `Forget` is the only way to let a new leader start. Module 09 uses exactly this analysis to decide how to wrap `singleflight` in a cache.

The half-page note for this expedition: *A `Group` maps keys to in-flight calls under a mutex held only for map operations. The first caller runs the function; later callers wait on a `WaitGroup` and receive the same result, including panics. Completion deletes the map entry (unless `Forget` already did) and fans results out to `DoChan` waiters. Invariants: `val`/`err` written before `Done`, read after `Wait`; `dups`/`chans` under the mutex until done. Worries: no cancellation — a hung leader hangs all followers; panics propagate to every waiter; a panicking leader with channel waiters crashes the process by design.*

## Exercises

1. **Reading.** `sync.OnceFunc` and `sync.OnceValue` (Go 1.21+, in `sync/oncefunc.go`) are built on `Once` but handle panics differently: "if f panics, the returned function will panic with the same value on every call." Read the implementation and explain how it achieves that with a `Once` that only runs `f` once, and why it sets `d.f = nil` after the call.
2. **Reading.** In `golang.org/x/sync/errgroup`, find how `SetLimit` bounds concurrent goroutines and what `TryGo` does when the limit is reached. Which primitive implements the limit, and what happens if `SetLimit` is called while goroutines are active?
3. **Reading.** `net/http`'s `Server.Shutdown` documents what it waits for and what it does not. Find the code that tracks connection states, and identify why hijacked connections (WebSockets) are excluded. Write the half-page note.
4. **History.** Using `git log -S` in a clone of the Go repository, find the commits that took `sync.Once.done` from a plain `uint32` to its current `atomic.Bool` type, and read their messages. What did each change buy?
5. **Practice.** Pick a real question about a codebase you work on — one you have been avoiding — and apply the ten steps with a 90-minute timer. Write the half page. Note which step produced the answer.

## Common misconceptions

- **"You have to understand the whole codebase first."** You have to answer a question. The map (steps 2–3) takes fifteen minutes; the rest is targeted.
- **"Reading is faster than running."** For static questions — what calls what, what the invariants are — yes. For dynamic questions — does this happen, how often, in what order — instrumenting and running is almost always faster.
- **"Comments are unreliable."** In well-maintained systems, comments on invariants (`protected by`, `must be called with`) are the most reliable thing in the file, because they are what the maintainers check reviews against. Comments on *what* code does go stale; comments on *why* and *under what lock* rarely do.
- **"The standard library is too advanced to read."** It is the most readable large Go codebase in existence, and its comments explain their reasoning. Start there.

## Interview perspective

Strong companies increasingly test code reading directly — "here is a 300-line file, tell me what it does and what is wrong with it" — and indirectly through "how does X work internally". Method beats memory: state your question, find the central structure, find the transition, and *say what you are doing* as you do it. Interviewers reward candidates who read the comments on invariants and reason about the memory model out loud; they notice candidates who scroll. And the half-page-note habit is exactly what a design-review or incident write-up requires — it is the same skill.

## Solution to the prediction

The second caller returns **after** `f` has finished — every caller does. The guarantee is implemented by the mutex in `doSlow`: the loser of the race blocks on `o.m.Lock()` until the winner's deferred `Unlock` runs, which is after `f` returns. A single compare-and-swap would let the loser return immediately while `f` is still running — the exact bug the authors describe in the comment inside `Do`, and the reason the slow path exists.

## Summary

- Read to answer a precise question in bounded time, not to "understand the codebase".
- Map (README, layout, tests), entry points, one path end to end, the central structure and its invariants, the state transitions, tests as documentation, history for why, running for dynamic questions, half a page written down.
- `sync.Once`: an atomic fast path, a mutex slow path with a double check, and a deferred store — because the obvious compare-and-swap breaks the "returns only after f" guarantee.
- `singleflight`: a mutex-protected map of in-flight calls, a `WaitGroup` per call carrying the result to followers, careful panic and `Goexit` handling — and no cancellation, which is the production worry.
- Invariants live in field comments and mutex placement; the best codebases write their memory-model reasoning down, and so should you.

## Further reading

- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments) and [Effective Go](https://go.dev/doc/effective_go) — the Go project (docs). What idiomatic Go looks like, so that deviations stand out when you read unfamiliar code.
- [The Go Memory Model](https://go.dev/ref/mem) — go.dev/ref/mem (docs). The section on `sync` and `sync/atomic` states the happens-before rules that both expeditions relied on; read it after this chapter, before Module 04.
- *Working Effectively with Legacy Code* — Michael Feathers (book). Chapters 16–17 ("I Don't Understand the Code Well Enough to Change It", "My Application Has No Structure") are the long form of this chapter's method.
