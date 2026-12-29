---
title: "Checkpoint · Go Concurrency"
sidebar_label: Checkpoint
description: Six flawed implementations — a leaking fetcher, an unbounded batch endpoint, a pipeline that leaks and silently skips data, a racy cache, a shutdown that hangs, and a deadlock the runtime never reported — to diagnose, fix, and cover with the test that would have caught each. Attempt each before opening its solution.
---

# Checkpoint · Go Concurrency

This checkpoint tests the module's capabilities: answering the four ownership questions for every goroutine, bounding concurrency from a downstream's capacity, making errors and cancellation flow through a pipeline, telling which tool catches which concurrency bug, ordering a shutdown, and — in every part — writing the test that would have caught the bug *without* sleeping.

Attempt every part in `notes/05-go-concurrency/checkpoint.md` before opening a solution. Budget about three hours. For each part, give four things: **the mechanism**, **the fix**, **the test** (named, and how it avoids timing assumptions), and **which tool, if any, would have caught it** (the runtime, `go vet`, `-race`, the goroutine leak profile, or none). Where a number is asked for, give it with its derivation.

## Part 1 — the fetcher that leaks

:::warning[Attempt first]
A service wraps a backend call in a timeout. Its goroutine count rises by about 1,800 an hour and falls back only on a deploy; memory rises with it. Nothing else looks wrong: error rates are normal, `-race` is clean in CI.

```go
// FLAWED: do not copy
func (c *Client) Get(key string) ([]byte, error) {
    res := make(chan []byte)
    go func() {
        v, err := c.backend.Fetch(key)   // no context; p50 5 ms, but occasionally 30 s
        if err == nil {
            res <- v
        }
    }()
    select {
    case v := <-res:
        return v, nil
    case <-time.After(200 * time.Millisecond):
        return nil, errTimeout
    }
}
```

`/debug/pprof/goroutine?debug=1` shows:

```
goroutine profile: total 41907
40211 @ 0x46e2ae 0x4082cc 0x407f37 0x9a2c15 0x474641
#	0x9a2c14	example.com/store.(*Client).Get.func1+0x74	/src/store/client.go:7
```

(1) Name the leak and which of Chapter 1's four questions is unanswered. There are two distinct ways the goroutine fails to finish promptly — name both. (2) The service handles 600 requests/second through `Get`, and each response is ~24 KiB. What timeout rate does the observed leak imply, and how much memory leaks per hour? (3) Fix it. (4) Write the test that catches the leak deterministically, without sleeping. (5) Would Go 1.26's goroutine leak profile report these goroutines? Would `-race`?
:::

<details>
<summary>Solution</summary>

**(1) The leak.** Chapter 1's shape 1 — *a worker sends to a caller who stopped listening*. When the timeout wins, `Get` returns and nobody will ever receive from `res`; when `Fetch` eventually succeeds, the goroutine blocks on `res <- v` forever. Question 2, "who stops it?", has no answer. The profile's signature — 40,211 goroutines on one line, `client.go:7`, the send — is the diagnosis. The second way is question 4, "what does it hold?": `Fetch` takes no context, so a 30-second backend call runs, holding its connection and buffers, for 30 s after the caller has given up — and then leaks permanently on the send (Chapter 2: without a context, you can stop *waiting* but not the *work*).

**(2) The estimate.** Only calls that time out and then still get an answer leak for good, one goroutine each. (If `Fetch` ends with an error, the goroutine skips the send and exits.) 1,800 an hour is 0.5 per second; against 600 calls per second that is a **timeout rate of at least 0.08%** — consistent with a p50 of 5 ms and a rare slow tail, and far too low to show on an error-rate dashboard. Each leaked goroutine holds its ~24 KiB response plus its stack. A stack starts at 2 KiB on Linux and has grown in the fetch, so take 8 KiB as a careful guess (Module 04): 1,800 × 32 KiB ≈ **56 MiB per hour**, about 1.3 GiB a day, which frequent deploys were hiding. The first quiet week without a deploy ends with an OOM kill. On a bad backend day the timeout rate rises by orders of magnitude, and so does the leak.

**(3) The fix.**

```go
func (c *Client) Get(ctx context.Context, key string) ([]byte, error) {
    ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
    defer cancel()                      // tells a slow Fetch to stop
    res := make(chan []byte, 1)         // the send always completes, listener or not
    go func() {
        if v, err := c.backend.Fetch(ctx, key); err == nil {
            res <- v
        }
    }()
    select {
    case v := <-res:
        return v, nil
    case <-ctx.Done():
        return nil, ctx.Err()
    }
}
```

The buffer fixes the permanent leak (the goroutine's lifetime no longer depends on anyone listening); the context fixes the 30-second one (the fetch is told to stop when `Get` returns). Both are needed. If `Fetch` cannot accept a context, the second is only mitigated.

**(4) The test.** A fake backend whose `Fetch` blocks until its context ends (or until a test-controlled channel is closed), and a stack-based leak check (Chapter 12 — a before/after `NumGoroutine` comparison flaked in the lab):

```go
func TestGetTimeoutLeavesNoFetcher(t *testing.T) {
    c := &Client{backend: &blockingBackend{}}     // returns only when ctx ends
    base := running("(*Client).Get.func1")
    if _, err := c.Get(context.Background(), "k"); !errors.Is(err, context.DeadlineExceeded) {
        t.Fatalf("err = %v, want deadline exceeded", err)
    }
    eventually(t, time.Second, func() bool { return running("(*Client).Get.func1") == base })
}
```

`eventually` polls with a deadline that matters only when there is a real leak; `goleak.VerifyNone(t)` does the same with less code. On the flawed code, a fake that returns *after* the timeout leaves the goroutine blocked on the send and the test fails every run.

**(5) Tools.** The **leak profile would report the blocked senders**: `res` is a local channel, unreachable from anything runnable once `Get` has returned (Chapter 1 measured 1,000 of 1,000 for this shape). It would *not* report a fetch that is still running — that goroutine is not blocked on a concurrency primitive. **`-race` reports nothing**: there is no data race. Neither does `go vet`.

**What a weak answer misses.** Only buffering the channel, leaving the 30-second fetches holding connections. Estimating without using the observation to infer the timeout rate. A test that sleeps and counts goroutines.

</details>

## Part 2 — the batch endpoint

:::warning[Attempt first]
```go
// FLAWED: do not copy
func (h *Handler) Batch(w http.ResponseWriter, r *http.Request) {
    var ids []string
    json.NewDecoder(r.Body).Decode(&ids)
    results := make([]Record, len(ids))
    var wg sync.WaitGroup
    for i, id := range ids {
        wg.Go(func() {
            rec, err := h.db.Get(r.Context(), id) // pool: 40 connections, 4 ms per query
            if err == nil {
                results[i] = rec                  // each Record ~12 KiB once decoded
            }
        })
    }
    wg.Wait()
    json.NewEncoder(w).Encode(results)
}
```

A partner sends 150,000 IDs in one request. The pod has 2 GiB of memory.

(1) Predict what happens, with numbers: peak goroutines, peak memory, and how long the request takes if it survives. (2) Is there a data race on `results`? (3) Fix it, with the bound derived from Little's Law. (4) The service handles up to 20 concurrent `Batch` requests. Does your fix protect the database? (5) What does the endpoint return when one of 150,000 lookups fails, and what should it?
:::

<details>
<summary>Solution</summary>

**(1) The prediction.** Throughput is set by the database pool: 40 connections / 4 ms = **10,000 lookups per second**, so 150,000 lookups take **15 s** at best whatever the code does (Chapter 3: `min(W, C) / S`). The unbounded spawn does not make it faster; it starts ~150,000 goroutines in about a second, and nearly all of them wait for a pool connection.

Two things need memory. The **stacks** come at once: a goroutine starts with 2 KiB, and waiting inside `database/sql` takes a bit more than that, so each one holds 4 KiB, together ~600 MiB. The **records** come with time: 10,000 per second × 12 KiB ≈ 120 MiB per second, 1.7 GiB at the end, which is inherent to returning them all in one response. Finished goroutines don't help much, because the runtime gives stack memory back slowly. So ~0.6 GiB at the start, plus ~0.12 GiB for every second: the 2 GiB are full after 11 or 12 seconds. **OOM-killed**, taking every other request on the pod with it (Chapter 3's opening story).

I ran it: `database/sql` with a fake driver, 40 connections, 4 ms per query, 12 KiB records, in a container with 2 GiB (Linux, Go 1.26.6):

| after | goroutines | stacks | resident memory |
|---|---|---|---|
| 1 s | 147,000 | 581 MiB | 756 MiB |
| 8 s | 86,500 | 580 MiB | 1,482 MiB |
| 13 s | 42,800 | 579 MiB | 1,998 MiB |
| a moment later | killed, exit code 137 | | |

It died when about 107,000 of 150,000 lookups were done. That's the unpleasant part: the pod does 13 seconds of work for nothing, and the partner's client sends the request again.

**(2) The race.** No: each goroutine writes only `results[i]` for its own `i` (confinement, Chapter 5), and `wg.Wait` provides the happens-before edge for the encoder's reads. Since Go 1.22 the loop variables are per-iteration (Chapter 8), so capturing `i` and `id` is correct in a module at `go 1.22`+. It is a good sign if you checked this rather than assumed a race.

**(3) The fix.** Bound to the downstream's capacity, and bound the request itself:

```go
const maxBatch = 10_000
if len(ids) > maxBatch {
    http.Error(w, "batch too large", http.StatusRequestEntityTooLarge)
    return
}
g, ctx := errgroup.WithContext(r.Context())
g.SetLimit(40)                                   // = pool size: more only queues at the pool
for i, id := range ids {
    g.Go(func() error {
        rec, err := h.db.Get(ctx, id)
        if err != nil {
            return fmt.Errorf("id %s: %w", id, err)
        }
        results[i] = rec
        return nil
    })
}
if err := g.Wait(); err != nil { … }
```

`SetLimit(40)` makes peak goroutines ~41 and moves the queue out of the heap and into the loop (backpressure — Chapter 3). The 1.7 GiB of *results* remains: with the limit alone, the same 150,000 IDs took 17.5 s and 1.8 GiB in my run. It survived, just. With at most 10,000 IDs it's 1.2 s and 126 MiB. That's why the size limit (or streaming the response, or making the endpoint asynchronous) is part of the fix, not an afterthought.

**(4) Twenty concurrent batches.** No. Bounds multiply across layers (Chapter 3): 20 × 40 = 800 concurrent `Get`s against 40 connections — the pool queues them, which is safe for the database but means one partner's batch starves every other request that needs a connection. The bound belongs on the scarce resource: a **process-wide** semaphore (or a separate, smaller pool — a bulkhead) for batch traffic.

**(5) Partial failure.** As written, a failed lookup leaves a zero `Record` in the response with no indication — silent data corruption from the client's point of view. With `errgroup.WithContext` as above, the first error cancels the rest and the endpoint returns an error for the whole batch, which is honest but wasteful for 1 failure in 150,000. The right design is a product decision stated in the API: per-item status in the response (collect errors into a slice indexed like `results`; `errgroup` returns only the first — Chapter 11), and cancel early only on errors that doom the whole batch (the database is down).

**Tests.** A fake `db` with 40 slots and a counter of concurrent calls: assert the high-water mark ≤ 40 for a 10,000-ID batch; assert the handler rejects 10,001 IDs; assert per-item errors appear in the response. No timing assertions needed.

**What a weak answer misses.** Believing more goroutines is faster. Counting the memory at the end only, and not asking when the limit is reached. Bounding per request only. Not bounding the request size. Calling the `results` writes a race.

</details>

## Part 3 — the import that leaves something behind

:::warning[Attempt first]
A worker imports files, one `Import` call per file. Its goroutine count rises with every file that fails, and never falls. A dump shows dozens of goroutines in `chan send`, some for hours, so there's a ticket: *"Import hangs on an invalid record."* A second ticket comes from a customer: their file was reported as imported, and the second half of it is missing.

```go
// FLAWED: do not copy
func Import(r io.Reader, st Store) error {
    recs := make(chan Record)
    valid := make(chan Record, 100)
    errc := make(chan error, 1)

    go func() {
        defer close(recs)
        dec := json.NewDecoder(r)
        for {
            var rec Record
            if err := dec.Decode(&rec); err != nil {
                return
            }
            recs <- rec
        }
    }()
    go func() {
        defer close(valid)
        for rec := range recs {
            if err := rec.Validate(); err != nil {
                errc <- err
                return
            }
            valid <- rec
        }
    }()
    for rec := range valid {
        if err := st.Put(rec); err != nil {
            return err
        }
    }
    select {
    case err := <-errc:
        return err
    default:
        return nil
    }
}
```

(1) Is the first ticket right? Trace exactly what happens after the validator finds an invalid record. Does `Import` return? What is stuck, where? (2) What is left behind when `st.Put` fails? (3) Explain the second ticket: what does `Import` do when the file is cut off in the middle of a record? (4) Rewrite it with the stage template. (5) Write the test for each of the three bugs. Which one would `-race` find?
:::

<details>
<summary>Solution</summary>

**(1) The validation error.** The ticket is wrong. The validator sends on `errc` (buffered, so that succeeds), returns, and its `defer close(valid)` runs. The main loop's `range valid` drains the buffered records, sees the close, ends, and the `select` returns the error — **so `Import` does return the validation error.** What is stuck is the **decoder goroutine**: it is blocked on `recs <- rec` with no reader, forever (Chapter 4's measured case — "then 1 goroutine still blocked"). That's one leaked goroutine per failed file, with its decoder, its buffer and the open file. The dump shows exactly this, and it was read as "Import hangs". A dump tells you what is stuck. It doesn't tell you who is waiting for it, and here nobody is.

I ran it with 2,000 records and an invalid one at position 1,000: an error, 999 records stored, one goroutine left. Note the 999: an error doesn't mean that nothing was written, so the caller must be able to import the file again.

**(2) The store error.** `Import` returns `st.Put`'s error immediately — leaving **both** goroutines stuck: the validator blocked on `valid <- rec` once the 100-slot buffer fills, and the decoder blocked on `recs <- rec`. (Measured: two goroutines left after a failure at record 50.) Stopping has to flow *upstream*, and nothing here does it (Chapter 4: "errors flow downstream naturally; stopping must flow upstream deliberately").

**(3) The decode error.** The decoder `return`s on *any* error, including a malformed document, and treats it like end of input: `close(recs)` runs, everything downstream finishes normally, and **`Import` returns `nil` having silently imported a prefix of the file.** That is the customer's ticket. This is the most dangerous of the three — no leak, no error, missing data, and nothing in any log. `io.EOF` must be distinguished from every other error, and the other errors must be returned.

**(4) The rewrite.**

```go
func Import(ctx context.Context, r io.Reader, st Store) error {
    g, ctx := errgroup.WithContext(ctx)
    recs := make(chan Record)
    valid := make(chan Record, 100)

    g.Go(func() error {
        defer close(recs)
        dec := json.NewDecoder(r)
        for {
            var rec Record
            if err := dec.Decode(&rec); err == io.EOF {
                return nil
            } else if err != nil {
                return fmt.Errorf("decode: %w", err)          // bug 3
            }
            select {
            case recs <- rec:
            case <-ctx.Done():                                // bugs 1 and 2
                return ctx.Err()
            }
        }
    })
    g.Go(func() error {
        defer close(valid)
        for rec := range recs {
            if err := rec.Validate(); err != nil {
                return fmt.Errorf("record %s: %w", rec.ID, err)
            }
            select {
            case valid <- rec:
            case <-ctx.Done():
                return ctx.Err()
            }
        }
        return nil
    })
    g.Go(func() error {
        for rec := range valid {
            if err := st.Put(ctx, rec); err != nil {
                return fmt.Errorf("put %s: %w", rec.ID, err)
            }
        }
        return nil
    })
    return g.Wait()
}
```

Every stage closes its output with `defer`, every send selects on `ctx.Done()`, every error is returned to the group, and `Wait` returns the first error after every stage has stopped (Chapters 4 and 11). The `errc` side channel is gone.

**(5) Tests.** All three with a stack-based leak check (Chapter 12) and no sleeps: (a) input with an invalid record at position 1,000 — assert the error mentions it and no goroutine remains; (b) a fake store that fails on the 50th `Put` — same assertions (this one needs the 100-slot buffer to fill, so use at least 200 records); (c) a truncated JSON document — assert `Import` returns a decode error, **not nil**. **`-race` finds none of them**: they are leaks and a logic error, with no data races.

**What a weak answer misses.** Believing the ticket: `Import` returns, the decoder leaks. Missing bug 3 entirely — the silent partial import is the worst of the three.

</details>

## Part 4 — the cache

:::warning[Attempt first]
```go
// FLAWED: do not copy
type Cache struct {
    mu      sync.Mutex
    items   map[string]entry
    backend Backend           // Fetch: 8 ms p50, 400 ms p99 on a bad day
    hits    sync.Map          // key -> int64, for a "top keys" report
}

func (c *Cache) Get(ctx context.Context, k string) (string, error) {
    if v, ok := c.hits.Load(k); ok {
        c.hits.Store(k, v.(int64)+1)
    } else {
        c.hits.Store(k, int64(1))
    }

    c.mu.Lock()
    defer c.mu.Unlock()
    if e, ok := c.items[k]; ok && time.Now().Before(e.expires) {
        return e.val, nil
    }
    v, err := c.backend.Fetch(ctx, k)
    if err != nil {
        return "", err
    }
    c.items[k] = entry{val: v, expires: time.Now().Add(time.Minute)}
    return v, nil
}
```

The service reads the cache on every request (20,000/s, 99.9% hits). On the backend's bad days, the *whole service's* p99 rises to nearly 400 ms. In the first hour after a deploy, there is a short spike of backend traffic every minute. The "top keys" report is always lower than the access log, most of all for the hottest keys.

(1) Name the three bugs and the mechanism of each observed symptom. (2) For each, which tool catches it: the runtime, `go vet`, `-race`, or none? (3) Fix all three. (4) After your fix, what new failure mode must you guard against on the backend, and how? (5) Write a test for the counter bug that fails deterministically on the flawed code.
:::

<details>
<summary>Solution</summary>

**(1) Three bugs.**

- **The lock is held across `Fetch`** (Chapter 6). Every `Get` — hits included — waits for any in-flight miss. The critical section's cost is the backend's latency times everyone waiting. Count it: 0.1% of 20,000 are 20 fetches per second, one after the other. With 8 ms each, the lock is taken 16% of the time, already on a good day. On a bad day, one fetch in a hundred takes 400 ms, so about every five seconds *all* requests stand still for up to 400 ms. That's 8% of the time, more than enough to set the p99. Chapter 6 measured 15.6× lower throughput and a 12 ms hit p99 from a 5 ms fetch.
- **Every key expires exactly a minute after it was fetched, and nothing coordinates re-fetches.** After a deploy the cache is empty, all popular keys are fetched within a few seconds, and a minute later they expire together, again and again. Only slowly do they drift apart. With the lock held, re-fetches are serialized (which accidentally prevents a stampede, Chapter 6's design A); the per-minute spike is the hot keys expiring and being fetched one after another under the lock. Once you release the lock (the fix for bug 1), this becomes a genuine thundering herd — Chapter 6 measured 1,000 backend calls for one expired key.
- **The hit counter is check-then-act on `sync.Map`** (Chapter 8): `Load`, then `Store(v+1)` — concurrent increments overwrite each other. Chapter 8 measured 85% of updates lost when 8 goroutines do nothing else. In a real service the losses are far smaller, but they grow with the traffic of a key, so the hottest keys are the most wrong, and the order at the top of the report can't be trusted.

**(2) Tools.** Lock across I/O: **none** — it is not a correctness bug; the **mutex and block profiles** show it (delay attributed to the `Unlock` after the fetch, Chapter 6). The stampede: **none** in-process; the backend's request rate shows it. The counter: **none** — no data race, since every `sync.Map` call is synchronized; `-race` passes while updates are lost (Chapter 8 measured the test passing under `-race` with 87% lost).

**(3) Fixes.** Release the lock for the fetch; deduplicate fetches with `singleflight`, running the shared work on a detached context with its own timeout so one caller's cancellation does not fail the others (Chapter 6); jitter the expiry so hot keys do not expire in lockstep (Chapter 7's synchronized-retry lesson, applied to TTLs); and make the counter an atomic compound operation:

```go
ctr, _ := c.hits.LoadOrStore(k, new(atomic.Int64))
ctr.(*atomic.Int64).Add(1)
```

— or, better for a hot path, per-shard counters merged when the report runs (confinement, Chapter 5), since a single `atomic.Int64` per hot key is itself a contended cache line.

**(4) The new failure mode.** Without the lock, nothing bounds concurrent fetches of *different* missing keys. A cold start or a mass expiry now sends as many concurrent requests to the backend as there are distinct missing keys. Bound the fetch path with a semaphore sized to the backend's capacity (Chapter 3) — the lock had been doing that, badly, by accident.

**(5) The deterministic test.** Chapter 12's seam: put a hook between the `Load` and the `Store` in the counter path, and use a two-goroutine barrier so both goroutines load before either stores. On the flawed code the count after two increments is **1, every run**; on the fixed code the seam point no longer exists between a check and an act, and the test asserts 2. Left to the scheduler, Chapter 12 found the equivalent race 0 times in 20,000 runs — which is why this test cannot be written without a seam.

**What a weak answer misses.** Fixing the lock without addressing the herd it was accidentally preventing, or the unbounded fetches the fix creates. Expecting `-race` to catch the counter.

</details>

## Part 5 — the shutdown that hangs

:::warning[Attempt first]
Every deploy produces a burst of `500` errors, and most pods take about 25 seconds to terminate. The grace period is 30 s. The load balancer's drain is configured correctly (a preStop pause of 3 s).

```go
// FLAWED: do not copy
func main() {
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
    defer stop()

    db := openDB()
    q := newQueueConsumer(db)       // background goroutine writing to db
    srv := &http.Server{Addr: ":8080", Handler: routes(db, q)}  // includes /events (SSE)
    go srv.ListenAndServe()
    go q.Run()

    <-ctx.Done()
    db.Close()

    sctx, cancel := context.WithTimeout(ctx, 25*time.Second)
    defer cancel()
    log.Printf("http: Shutdown returned: %v", srv.Shutdown(sctx))
    q.Stop()                        // waits for the current job
}
```

The consumer tries a failed write up to six times, with pauses of 1, 2, 4, 8 and 10 seconds. The end of one pod's log:

```
23:07:46.041 shutdown: terminated signal received
23:07:46.041 http: Shutdown returned: context canceled
23:08:11.244 queue: job 8805 dropped after 6 tries: sql: database is closed
23:08:11.244 queue: stopped, exiting
```

The team says: "`Shutdown` uses up its 25 seconds because of `/events`. We need a shorter timeout."

(1) Explain the 500s. (2) Is the team right? Read `WithTimeout`'s first argument and the log. How long did `Shutdown` take, and where do the 25 seconds come from? What happens on a pod whose consumer is idle at that moment? (3) What else is lost on every deploy that nobody has noticed yet? (4) Rewrite the shutdown sequence with per-phase budgets that fit in 30 s. (5) How do you make `/events` end without failing in-flight requests?
:::

<details>
<summary>Solution</summary>

**(1) The 500s.** `db.Close()` runs first. In-flight requests that touch the database after that fail; the consumer, still running, fails every write. Stop each component only after everything that uses it has stopped (Chapter 10): Chapter 10 measured 16 of 16 in-flight requests failing and 34 of 64 queued jobs lost in exactly this order.

**(2) The context.** `sctx` derives from `ctx` — the signal context, **already cancelled** when `<-ctx.Done()` returned. A context derived from a cancelled parent is born cancelled, so `srv.Shutdown(sctx)` closes the listeners, polls once, and returns `context.Canceled` **immediately**. It never waits for anything. The log says so: the same millisecond.

The 25 s come from the consumer. `q.Stop()` waits for the current job, and that job tries to write to a database that `main` has closed. 1 + 2 + 4 + 8 + 10 = **25 seconds of pauses**, then the job is thrown away. That it's the same number as the timeout is a coincidence, and it cost the team its diagnosis. A shorter timeout would change nothing.

On a pod with an idle consumer, `q.Stop()` returns at once and the process ends within milliseconds, in the middle of all requests. That's the *worse* case, and in the dashboard it looks like the good one: "some pods terminate quickly".

The fix for this part: derive the shutdown context from `context.Background()`, never from the signal context. And log what `Shutdown` returns; without that line nobody would have found it.

**(3) Also lost.** On the pods that exit quickly, every in-flight HTTP request is cut when `main` returns; `/events` clients are dropped without a reconnect hint; and the consumer's current job is lost on every pod, like job 8805 above. None of these produce a 500 that anyone sees — the clients see connection resets.

**(4) The sequence.**

```go
<-ctx.Done()
stop()                                             // a second SIGTERM now kills the process
// budget: 30 s grace - 3 s preStop - 2 s margin = 25 s
phase("http", 15*time.Second, func(c context.Context) error {
    err := srv.Shutdown(c)                         // stop accepting, finish in-flight
    if err != nil {
        srv.Close()                                // drop what did not finish
    }
    return err
})
phase("queue", 8*time.Second, q.Shutdown)          // finish the current job, report the rest
phase("db", 2*time.Second, func(context.Context) error { return db.Close() })
```

`phase` is Chapter 10's helper. The preStop pause counts: Kubernetes starts the 30 seconds before it. Each phase gets its own context from `context.Background()`; overruns are logged with a goroutine dump and make the process exit non-zero (Chapter 10). Reverse dependency order: server, then consumer, then database.

**(5) `/events`.** `Shutdown` neither cancels request contexts nor waits for anything but active connections to go idle — an SSE response is active forever, so without help `Shutdown` waits for its whole budget (Chapter 10's sequence B). Register a hook that closes a channel only long-lived handlers watch: `srv.RegisterOnShutdown(func() { close(shuttingDown) })`, and have the handler send a reconnect hint and return. Do **not** cancel `BaseContext` — Chapter 10 measured that aborting all 16 in-flight requests.

**The test.** An integration test that starts the service, drives load plus an open `/events` stream, sends the signal (or calls the shutdown function), and asserts: zero 5xx, every in-flight request completed, the stream ended with the hint, the consumer's accepted messages persisted or reported, and total time well under the budget.

**What a weak answer misses.** The already-cancelled context — the most common bug in real `main` functions. Blaming `Shutdown`'s timeout for the 25 s although the log gives the answer. Being happy about the pods that terminate quickly.

</details>

## Part 6 — the deadlock nobody reported

:::warning[Attempt first]
A pricing service answers about 1,200 `Price` calls per second at peak. It stops responding about once a month, always under peak load. It stays up, at 0% CPU, with its health check (which only checks that the port accepts connections) green, until someone restarts it. A goroutine dump taken during one incident shows, among 4,000 goroutines:

```
goroutine 1711 [sync.RWMutex.RLock, 38 minutes]:
  pricing.(*Catalog).tax(...)            catalog.go:88
  pricing.(*Catalog).Price(...)          catalog.go:61
goroutine 1712 [sync.RWMutex.Lock, 38 minutes]:
  pricing.(*Catalog).Reload(...)         catalog.go:120
goroutine 1745 [sync.RWMutex.RLock, 38 minutes]:
  pricing.(*Catalog).Price(...)          catalog.go:58
... 3,990 more like goroutine 1745 ...
```

`Price` takes `c.mu.RLock()` at line 58 and calls `c.tax()`, which takes `c.mu.RLock()` again at line 88. `Reload` takes `c.mu.Lock()` every 5 minutes.

The team has a test for "`Price` is safe during `Reload`". It starts one `Price` and one `Reload` at the same time and checks that both return. It runs a few times every day, and in the last year it failed three times. It passed on the second try each time, so it was marked as flaky.

(1) Explain the deadlock precisely, including why it needs a `Reload` at a specific moment. (2) Why did Go's runtime never print "all goroutines are asleep"? Give every reason that applies to this service. (3) What do the test's three failures mean? And why only about once a month, and under peak load? Estimate it: assume that the moment between the two locks lasts about 100 ns. (4) Fix it — two ways, one minimal and one better. (5) Write a test that reproduces the deadlock on every run on the flawed code, without sleeping. (6) What change to the health check would have turned a month of intermittent outages into automatic restarts?
:::

<details>
<summary>Solution</summary>

**(1) The mechanism.** Recursive read locking on `sync.RWMutex` (Chapter 7). Goroutine 1711 holds a read lock from line 58 and is about to take a second at line 88. Between the two, goroutine 1712 calls `Lock` for a reload. The documented rule: once a writer is waiting, new `RLock` calls block until the writer has acquired and released the lock — so 1711's second `RLock` waits for 1712, and 1712 waits for 1711's first read lock to be released. A cycle. Every other `Price` call (the 3,990 like 1745) then queues behind the waiting writer. It needs a `Reload` to arrive in the window between the two `RLock`s — a few hundred nanoseconds, once every 5 minutes.

**(2) The silent detector.** The runtime's detector fires only when no thread is running, no timer is pending, and the binary is not cgo (Chapter 7, measured). This service violates all three conditions many times over: it has a listener (a thread waits in the netpoller), almost certainly some pending timer (connection deadlines and idle timeouts are timers; the reload ticker isn't one any more, because the goroutine that would read it is itself stuck in `Lock`), and, if built on Linux with a C compiler present, `net` makes it a cgo build by default. The detector is for small programs and tests.

**(3) The flaky test was right.** Three times it found this bug, and three times somebody pressed "run again". I ran such a test 20,000 times: **68 deadlocks, 0.34%**. At two or three runs a day, that's three a year.

In production, a reload deadlocks if at least one `Price` call is between its two locks at that moment: 1,200 calls per second × 100 ns = 0.00012. There are 12 reloads per hour, 8,640 per month. 8,640 × 0.00012 ≈ **one per month**. Twice the traffic, twice the chance: that's the peak load. (With 50,000 calls per second it would be more than one a day, and somebody would have found it long ago. Rare bugs live in services with moderate traffic.)

It could have been much easier. The same two calls, each in a loop, deadlock practically at once: 5 of 5 tries in my run, after a handful of calls. The team's test looked at the dangerous moment once per run.

**(4) Fixes.** *Minimal*: split the public and locked versions — `Price` takes `RLock` once and calls `taxLocked()`, which assumes the lock is held (the `*Locked` naming convention, Chapter 7). *Better*: the catalog is read on every request and replaced every 5 minutes — Chapter 5's copy-on-write case exactly. Build the new catalog outside any lock and publish it with `atomic.Pointer[catalogData]`; readers take no lock at all (Module 04: about the cost of reading unshared data), and there is no lock left to deadlock on. Reload is rare and the state is built once per reload, which is where copy-on-write wins.

**(5) The deterministic test.** A seam in `Price` between the two read locks (Chapter 12). Its hook signals "the reader is between its locks" and then blocks until the test releases it. The test then starts `Reload` in a goroutine and needs to know when the writer is *waiting* — `synctest.Wait` cannot tell it, because mutex waits are not durably blocking (Chapter 9). `TryRLock` can: it returns `false` as soon as a writer is pending — **[Implementation detail]**, visible in `sync/rwmutex.go`, where a pending writer makes `readerCount` negative and `TryRLock` checks for exactly that; it is the mechanism behind the documented rule that causes this bug. So the test polls `TryRLock` — releasing it when it succeeds — until it fails, and only then releases the reader. On the flawed code the reader's second `RLock` now queues behind the writer and never returns; the test waits on the reader's completion with a deadline and fails, every run (tried: 5 of 5). On the fixed code there is no second lock acquisition for the seam to sit between, and the test passes. The deadline is a failure bound, not a success guess (Chapter 12).

**(6) The health check.** Make liveness exercise the lock the service depends on: `TryRLock` in a loop with a short deadline (or call `Price` on a known item with a timeout). A deadlocked process then fails liveness and is restarted in seconds instead of 38 minutes — a mitigation that buys time while the fix ships, not a substitute for it (Chapter 7).

**What a weak answer misses.** "Readers can't deadlock each other." Expecting the runtime to detect it. Calling a test flaky without asking what the failure was: a test that fails once in 300 runs has found something that happens once in 300 runs.

</details>

## Where you should be now

If you worked through all six, you can:

- Answer the four ownership questions for any goroutine, find leaks with the grouped goroutine profile, and test for them without counting goroutines naively.
- Derive a concurrency bound from a downstream's capacity, put it on the scarce resource, and bound the request as well as the fan-out.
- Build pipelines where errors and cancellation reach every stage, and catch the silent partial result.
- Say which tool — runtime, vet, `-race`, leak profile, profiles, or none — catches each class of concurrency bug, and write a seam-based test for the ones none catches.
- Order a shutdown by dependency within a split budget, and spot a shutdown context that was cancelled before it was created.
- Diagnose a deadlock from a goroutine dump, explain why the runtime stayed silent, and fix it by removing the lock rather than guarding it better.

If several parts were guesses, the chapters to revisit are named in each solution. The next module, [06 · Go Production Engineering](../06-go-production/index.md), builds services on everything here — package and API design, error boundaries, `net/http` and gRPC in depth, retries, and the observability baseline.
