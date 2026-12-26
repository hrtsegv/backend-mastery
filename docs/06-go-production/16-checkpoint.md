---
title: "Checkpoint · Go Production Engineering"
sidebar_label: Checkpoint
description: A code review of a plausible service with fifteen production defects, ranked by blast radius, plus five exercises drawn from the module's measurements — the p50 that improved during an outage, pool sizing, a retry policy, a compatible API change, and what is running in production.
---

# Checkpoint · Go Production Engineering

This checkpoint tests the module's capabilities: structuring a service so it is testable, designing errors a caller can act on, validating configuration, configuring an HTTP server and client correctly, sizing a pool, choosing client-side resilience with its trade-offs stated, instrumenting without lying, and knowing what you shipped.

Attempt every part in `notes/` before opening a solution. Time budget: **90 minutes** for the whole checkpoint. Part 1 is the main event and is worth half of it — treat it as a real review in which you must also decide what to fix *first*, which is the part most reviews skip.

## Part 1 — the code review

:::warning[Attempt first]
This is a complete, working order service. It compiles, `go vet` is clean, its tests pass, and it has been in production for six months. Review it.

Produce three things: **(a)** every production defect you find, **(b)** a ranking by blast radius — specifically, which defects can harm something *outside* this service — and **(c)** the three you would fix first, with the change for each.

```go
// FLAWED: do not copy
package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	_ "github.com/lib/pq"
)

type Config struct {
	Addr        string
	DatabaseURL string
	Password    string
	MaxConns    int
	PricingURL  string
}

func loadConfig() Config {
	maxConns, _ := strconv.Atoi(os.Getenv("MAX_CONNS"))
	return Config{
		Addr:        os.Getenv("ADDR"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		Password:    os.Getenv("DB_PASSWORD"),
		MaxConns:    maxConns,
		PricingURL:  os.Getenv("PRICING_URL"),
	}
}

type Server struct {
	db  *sql.DB
	cfg Config
}

type Order struct {
	ID       string `json:"id"`
	Items    []Item `json:"items"`
	Total    int64  `json:"total_cents"`
	Customer string `json:"customer_id"`
}

type Item struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

var ErrNotFound = fmt.Errorf("order not found")

func (s *Server) priceItem(sku string) (int64, error) {
	for i := 0; i < 5; i++ {
		resp, err := http.DefaultClient.Get(s.cfg.PricingURL + "?sku=" + sku)
		if err != nil {
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			continue
		}
		var out struct{ Cents int64 }
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			continue
		}
		return out.Cents, nil
	}
	return 0, fmt.Errorf("pricing unavailable")
}

func (s *Server) loadCustomer(id string) (string, error) {
	rows, err := s.db.Query("SELECT name FROM customers WHERE id = $1", id)
	if err != nil {
		log.Printf("query customer: %v", err)
		return "", fmt.Errorf("load customer: %v", err)
	}
	if rows.Next() {
		var name string
		rows.Scan(&name)
		return name, nil
	}
	return "", ErrNotFound
}

func (s *Server) CreateOrder(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	body, _ := io.ReadAll(r.Body)

	var o Order
	if err := json.Unmarshal(body, &o); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}

	if _, err := s.loadCustomer(o.Customer); err != nil {
		log.Printf("create order: %v", err)
		http.Error(w, err.Error(), 500)
		return
	}

	tx, err := s.db.Begin()
	if err != nil {
		log.Fatalf("begin: %v", err)
	}
	for _, it := range o.Items {
		cents, err := s.priceItem(it.SKU)
		if err != nil {
			log.Printf("price %s: %v", it.SKU, err)
			http.Error(w, err.Error(), 500)
			return
		}
		o.Total += cents * int64(it.Qty)
	}
	// Re-read the customer's credit limit for the check below.
	var limit int64
	s.db.QueryRow("SELECT credit_limit FROM customers WHERE id = $1", o.Customer).Scan(&limit)
	if o.Total > limit {
		http.Error(w, "over limit", 402)
		return
	}
	if _, err := tx.Exec("INSERT INTO orders (id, customer_id, total_cents) VALUES ($1,$2,$3)",
		o.ID, o.Customer, o.Total); err != nil {
		log.Printf("insert: %v", err)
		http.Error(w, err.Error(), 500)
		return
	}
	tx.Commit()

	requestDuration.WithLabelValues(r.URL.Path).Observe(time.Since(start).Seconds())
	json.NewEncoder(w).Encode(o)
}

func main() {
	cfg := loadConfig()
	log.Printf("starting with config %+v", cfg)

	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	db.SetMaxOpenConns(cfg.MaxConns)
	defer db.Close()

	s := &Server{db: db, cfg: cfg}
	http.HandleFunc("/orders", s.CreateOrder)
	log.Fatal(http.ListenAndServe(cfg.Addr, nil))
}
```
:::

<details>
<summary>Solution</summary>

**Fifteen defects.** Grouped by what they endanger, because that is what the ranking depends on.

*Defects that can harm other systems — the ones that rank first:*

| # | defect | mechanism | chapter |
|---|---|---|---|
| 1 | `http.DefaultClient.Get` with no timeout | the handler waits as long as the pricing service takes; in-flight work is set by the slowest dependency, not by this service. Measured in Chapter 1: 1,033 concurrent requests and 1,032 handlers still running after the load stopped | 1, 6, 10 |
| 2 | 5 attempts, no backoff, no jitter, no budget, retrying *everything* | 5× load delivered to a dependency precisely when it is failing, including for a `400` that will never succeed. Chapter 10 measured 1.24× from three attempts; this is worse and unbounded fleet-wide | 10 |
| 3 | no request context on the outbound call (`http.DefaultClient.Get`, not `NewRequestWithContext`) | a client disconnect ends nothing; the service keeps feeding an overloaded dependency on behalf of callers who left | 1, 6, 10 |
| 4 | `db.SetMaxOpenConns(cfg.MaxConns)` with `MaxConns` possibly 0, no `MaxIdleConns`, no `ConnMaxLifetime` | `0` means *unlimited*, so the fleet can open unbounded connections to a shared database; `MaxIdleConns` stays at 2, producing silent churn (Chapter 9: 54 opens for work needing 32); no lifetime means no recovery from failover | 5, 9 |
| 5 | `requestDuration.WithLabelValues(r.URL.Path)` | unbounded metric cardinality — every distinct path is a series at ~250 bytes, multiplying every other label, and it can exhaust a metrics backend other teams share | 11 |

*Defects that break this service:*

| # | defect | mechanism | chapter |
|---|---|---|---|
| 6 | `http.ListenAndServe` — no `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, `MaxHeaderBytes` | one stalled client holds a goroutine and two descriptors forever; the failure mode is descriptor exhaustion, which arrives as a cliff | 6 |
| 7 | `io.ReadAll(r.Body)` with no limit, error discarded | unbounded client-controlled allocation, and a truncated body becomes a successful order | 6, 8 |
| 8 | `s.db.QueryRow(...)` inside the open transaction, and `rows` never closed in `loadCustomer` | the transaction holds a connection while the handler asks the pool for a second one — deadlock at pool size, under load only. `loadCustomer` returns without closing `rows` on both the found and not-found paths | 9 |
| 9 | `tx` is never rolled back on any early return; `tx.Commit()`'s error is ignored | every `return` after `Begin` leaks the transaction *and* its connection until the context ends (and there is no context); an ignored `Commit` error means a lost order reported as created | 9 |
| 10 | `log.Fatalf("begin: %v", err)` in a handler | one failed `Begin` kills the process and every in-flight request with it | 6 |
| 11 | `defer resp.Body.Close()` inside a loop | up to five deferred closes accumulate until the function returns; bodies are also not drained, so connections are not reused | 6, 9 |
| 12 | no shutdown handling; `defer db.Close()` after `log.Fatal(ListenAndServe)` | the deferred close never runs; `SIGTERM` kills in-flight requests, and there is no reverse-dependency shutdown at all | 6 (Module 05, ch. 10) |

*Defects that make the first twelve hard to diagnose:*

| # | defect | mechanism | chapter |
|---|---|---|---|
| 13 | `fmt.Errorf("load customer: %v", err)` | `%v` instead of `%w`: byte-identical message, and `errors.Is(err, ErrNotFound)` upstream is now false — a `404` becomes a `500`, and nothing in the toolchain catches it | 4 |
| 14 | logged at every layer and returned (`loadCustomer` logs, `CreateOrder` logs, both return) | one failure becomes multiple log lines and multiplies the apparent error rate (Chapter 4 measured 3 lines and 403 bytes against 1 and 157) | 4 |
| 15 | `http.Error(w, err.Error(), 500)` three times, and `log.Printf("config %+v", cfg)` | the first leaks internal detail (table names, SQL, hostnames) to callers; the second prints the database password, because a `%+v` of a struct has no redaction | 4, 5, 11 |

Also worth naming, though arguably design rather than defect: every outcome is `500` with no taxonomy (Chapter 4), duration is recorded for the success path only — the `http.Error` returns all skip the `Observe` — so the metric measures nothing during an incident (Chapter 11), and the whole thing is one package with `main`, so none of it is testable without a database and a listener (Chapter 2).

**Ranking by blast radius.** The question asked which defects can harm something outside this service, and that ordering is not the same as severity to this service:

1. **#2 retry amplification** — five unbounded attempts per request, fleet-wide, aimed at a dependency that is already failing. This is the defect that turns one service's bad day into an outage for everyone using the pricing service.
2. **#4 unbounded pool** (`MaxConns` of 0 meaning unlimited) — can exhaust a shared database's connection limit, taking down every other service that uses it.
3. **#1/#3 no timeout, no context** — unbounded in-flight work; it destroys this service, and it keeps load on the dependency after callers have gone.
4. **#5 cardinality bomb** — can exhaust a shared metrics backend; harms other teams, and blinds everyone during the incident the other defects cause.
5. **#15 password in the logs** — a disclosure whose blast radius is however far your logs travel, and it does not resolve when the service is fixed.

Everything else is contained within this service, which is not the same as unimportant: #10 (`log.Fatal`) is the fastest way to a total outage, and #9 (no rollback, ignored `Commit`) is the only defect that loses data.

**The three to fix first**, and the change for each:

```go
// 1. Bound the dependency call: context, per-attempt timeout, one jittered
//    retry under a budget, and only on retryable errors.
func (s *Server) priceItem(ctx context.Context, sku string) (int64, error) {
    const maxAttempts = 2
    for attempt := 1; ; attempt++ {
        actx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
        cents, retryable, err := s.priceOnce(actx, sku)
        cancel()
        if err == nil {
            return cents, nil
        }
        if attempt >= maxAttempts || !retryable || !s.budget.Allow() {
            return 0, fmt.Errorf("price %s: %w", sku, err)
        }
        wait := time.Duration(rand.Int64N(int64(20 * time.Millisecond)))
        if dl, ok := ctx.Deadline(); ok && time.Now().Add(wait).After(dl) {
            return 0, fmt.Errorf("price %s: %w", sku, err)
        }
        select {
        case <-time.After(wait):
        case <-ctx.Done():
            return 0, ctx.Err()
        }
    }
}

// 2. Bound the pool, with validated configuration.
func (c Config) Validate() error {
    var errs []error
    if c.Addr == "" {
        errs = append(errs, errors.New("addr: required"))
    }
    if c.MaxConns < 1 || c.MaxConns > 100 {
        errs = append(errs, fmt.Errorf("maxConns: must be 1..100, got %d", c.MaxConns))
    }
    // ... every other field
    return errors.Join(errs...)
}

db.SetMaxOpenConns(cfg.MaxConns)
db.SetMaxIdleConns(cfg.MaxConns)        // not the default 2
db.SetConnMaxLifetime(5 * time.Minute)  // survive failover and rotation

// 3. Bound the server and the handler.
srv := &http.Server{
    Addr: cfg.Addr, Handler: mux,
    ReadHeaderTimeout: 5 * time.Second,
    ReadTimeout:       30 * time.Second,
    WriteTimeout:      30 * time.Second,
    IdleTimeout:       90 * time.Second,
    MaxHeaderBytes:    1 << 20,
}
// and in the handler:
ctx, cancel := context.WithTimeout(r.Context(), 400*time.Millisecond)
defer cancel()
body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
if err != nil {
    http.Error(w, "bad request", http.StatusBadRequest)   // not err.Error()
    return
}
```

**What a weak answer misses.** Three things, in order of how often. First, **the retry loop reads as defensive and is the most dangerous line in the file** — reviewers routinely approve it. Second, **the ranking**: listing fifteen defects without deciding what to fix first is the part of a real review that creates value, and "can this harm someone else" is the ordering that matters. Third, the **`%v`-for-`%w`** and the **`%+v` of a config containing a password** both look like logging style and are a behaviour change and a disclosure respectively.

**Follow-ups a strong interviewer would ask.** Why is `MaxConns = 0` worse than `MaxConns = 5`? (Because zero means unlimited, so the failure is unbounded and lands on a shared resource.) After fixing the timeouts, what new failure appears? (More visible errors, and connection churn from abandoned attempts — Chapter 1 measured 2,584 dials for 2,584 abandoned requests.) Which of these fifteen would your test suite have caught? (Almost none: they are all behaviour under failure, which is the module's whole argument.)

</details>

## Part 2 — the dashboard that improved

:::warning[Attempt first]
At 02:00 a service's dashboard shows: p50 request latency **down** from 50 ms to 2 ms, p99 roughly unchanged, CPU **down** 40%, error rate up from 0.1% to 4%. No deploy. The dependency team reports their own error rate at 5% and their latency normal. Your latency alert (p99 > 500 ms) did not fire; the error-rate alert (> 10%) did not fire either.

Explain what is happening, say why each of the four metrics moved the way it did, and give the two changes to the metrics that would have alerted correctly.
:::

<details>
<summary>Solution</summary>

**Mechanism.** The dependency is failing ~5% of calls, and this service's failure path is *cheaper* than its success path: a failed call returns in a millisecond or two instead of doing 50 ms of real work. So as the failure rate rises, the undifferentiated latency distribution fills with cheap failures.

Chapter 11 reproduced this arithmetically — the all-outcomes p50 falls from 50.0 ms to 1.6 ms as the failure rate rises to 80%, while the success-only p50 never moves:

```
  failure rate          p50 all    p99 all     p50 ok     p99 ok
  0                 %     50.0ms     59.8ms     50.0ms     59.8ms
  50                %      2.0ms     59.6ms     50.0ms     59.8ms
  80                %      1.6ms     59.0ms     49.9ms     59.8ms
```

Metric by metric: **p50 down** because the median request is now a fast failure. **p99 unchanged** because the slowest 1% are still successful requests doing full work. **CPU down** because failing is cheap. **Error rate up but under the threshold** — 4% against a 10% alert — because the threshold was set for a total outage, not a partial one.

Note also the 4% versus the dependency's 5%: those are consistent, because this service retries some failures successfully. If your rate were *higher* than theirs, that would indicate amplification (Chapter 10).

**The two changes.**

1. **Split duration by outcome.** The same label set on the histogram as on the counter, so every percentile can be filtered to successes. The success-path p50 would have stayed at 50 ms and the failure-path p50 would have appeared at 2 ms — two honest signals instead of one meaningless average.
2. **Alert on the error *ratio* with a sensitive threshold, and specifically on the `Internal` ratio** (Chapter 4). An error rate going from 0.1% to 4% is a **40× change**, which is what the alert should be on — a rate relative to baseline, or an SLO burn rate — not an absolute 10%.

**What a weak answer misses.** Concluding the service got faster, or blaming the dependency and stopping. The real finding is that *the monitoring was wrong*, and the fix is in the metrics rather than the code. Also missed: that p99 being flat is itself the clue, because a genuine slowdown moves p99 first.

**Follow-ups.** What would the graph look like if the failure were a *timeout* rather than a fast rejection? (p50 and p99 both rise to the timeout; latency alerts work, and the error rate rises too.) Which is more dangerous to run with? (The fast-failure case, because nothing fires.)

</details>

## Part 3 — size the pool

:::warning[Attempt first]
A service runs on 24 instances. Each must serve 900 requests/s. Each request makes exactly one query whose p99 is 6 ms and whose p50 is 2 ms. PostgreSQL's `max_connections` is 400, and two other services (12 and 9 instances) share it with pools of 10 each.

Compute `MaxOpenConns` per instance, show the arithmetic, and state what you would set `MaxIdleConns` and `ConnMaxLifetime` to and why. Then: the dependency's p99 degrades to 60 ms. What happens, and what do you want to have in place before it does?
:::

<details>
<summary>Solution</summary>

**The arithmetic.** Chapter 9 measured throughput as `MaxOpenConns / query_latency` at 87–93% of theory. Sizing on p99 rather than p50 gives headroom for the slow tail:

```
per instance: 900 req/s x 0.006 s = 5.4 concurrent queries
              + ~15% for pool overhead and burst  -> 7
fleet:        24 x 7 = 168
other users:  12 x 10 + 9 x 10 = 210
total:        378 of 400 -> 94.5% of max_connections
```

378 of 400 is **too tight**: it leaves 22 connections for a deploy, a `psql` session, a migration, or an autoscaling event, and PostgreSQL also needs superuser slots reserved. Two defensible resolutions: size on p50 with a smaller bound (`900 × 0.002 = 1.8`, round to 4 → 96 fleet-wide, total 306, 77%), accepting queueing during tail latency; or keep 7 and put a connection pooler in front, which is the answer once the fleet is going to grow.

**`MaxIdleConns` = `MaxOpenConns` = 7.** The default of 2 would close 5 of every 7 returned connections — Chapter 9 measured 54 opens for work needing 32, with zero errors to indicate it. **`ConnMaxLifetime` = 5 minutes, jittered**, to survive failover, DNS change and credential rotation without measurable churn (Chapter 9: 4.1 opens per 1,000 queries unlimited versus 402 at 5 ms, so minutes cost nothing). Add `ConnMaxIdleTime` ≈ 1 minute to give capacity back between peaks.

**At 60 ms p99.** Required concurrency becomes `900 × 0.060 = 54` per instance against a pool of 7, so requests queue in the pool. With a request deadline, they fail at it and the service sheds; without one, they queue until the caller gives up and `WaitDuration` grows without bound — Chapter 1's collapse, reached through the pool instead of the HTTP client.

What you want in place first: a **request deadline** so the queue is bounded (it is also a concurrency bound — Chapter 1 measured the deadline bounding in-flight work below the explicit limit), **`db.Stats()` exported** so `WaitCount` and `WaitDuration` are visible (Chapter 9's signature table), an **alert on `WaitDuration`** rather than on latency, and a decision made in advance about whether to shed or queue. Raising the pool at that moment is the wrong instinct: the database is now serving 10× slower, and more connections means more concurrent slow queries.

**What a weak answer misses.** Sizing on p50 without saying so; forgetting the fleet multiplication entirely; omitting the other two services; setting `MaxOpenConns` without `MaxIdleConns`; and reaching for a bigger pool when latency degrades.

**Follow-ups.** Why not set the pool to 54 so the degraded case is covered? (It makes the normal case 54 idle-capable connections per instance, 1,296 fleet-wide — far past the limit — and it removes the shedding that protects the database.) What does a pooler in transaction mode break? (Session state: prepared statements, `SET`, advisory locks, temporary tables.)

</details>

## Part 4 — choose a retry policy

:::warning[Attempt first]
Three dependencies, and you must specify timeout, retry, backoff, budget, breaker and hedging for each, with a one-line justification per decision:

- **A** an idempotent `GET` to a search service: p50 8 ms, p99 120 ms, and it fails independently about 0.5% of the time.
- **B** a `POST` to a payment provider: p50 300 ms, p99 2 s, no idempotency support in its API.
- **C** an internal gRPC call to a service that is CPU-saturated at peak and returns `ResourceExhausted` when it sheds.

Then: for which of the three would a circuit breaker make things *worse*, and why?
:::

<details>
<summary>Solution</summary>

**A — search, idempotent, independent failures.** The textbook case for retries *and* the only candidate here for hedging. Per-attempt timeout ~200 ms (above its p99, not near its median — Chapter 1 measured a too-tight timeout producing 2,584 dials for 2,584 abandoned requests); 2 attempts; full-jittered backoff; a 10% budget; **hedge at ~150 ms** (above p95, never near the median), which Chapter 10 measured cutting p99 from 102 ms to 37 ms for 1.05× load. No breaker: failures are independent and not load-induced, so shedding would reject requests that would succeed.

**B — payment, non-idempotent.** Per-attempt timeout generous (3 s, above its p99) because abandoning a payment mid-flight creates the ambiguity you cannot resolve; **do not retry**. A timeout tells you nothing about whether the charge happened, and without idempotency support a retry risks a double charge. The correct engineering responses, in order: ask the provider for idempotency keys; if unavailable, implement your own reconciliation (record intent before calling, query the provider's status afterwards); and surface the ambiguity to the caller rather than guessing. No hedging under any circumstances — a hedge on a non-idempotent operation is a deliberate double charge.

**C — gRPC, load-shedding.** `ResourceExhausted` means "I am overloaded", so retrying immediately is the one thing guaranteed to make it worse. Per-attempt timeout from its measured p99; **1 retry at most**, long jittered backoff, and a **strict budget** (5%), honouring any `Retry-After` the service sends. This is the one dependency where **a circuit breaker is appropriate**, because its failure *is* load-induced: shedding at the client lets it recover, which is the condition under which Chapter 10 found a breaker pays.

**Where a breaker makes things worse: A and B.** For **A**, failures are independent of load, so Chapter 10's measurement applies directly: the breaker took success from 79.8% to 75.3%, worse than no retry at all, because an open breaker also rejects the calls that would have succeeded. There that was 20% of them; here, at a 0.5% failure rate, it would be nearly all. For **B**, a breaker adds a second failure mode to an operation whose outcome is already ambiguous: a request rejected by the breaker definitely did not happen, but the breaker opened because of requests whose outcomes are *unknown*, and rejecting new payments because old ones timed out is a business decision disguised as a library setting.

**What a weak answer misses.** Applying one policy to all three; retrying B at all; hedging anything non-idempotent; treating a breaker as an unconditional good; and setting per-attempt timeouts near the median, which is the most common real misconfiguration.

**Follow-ups.** What single metric tells you a retry policy is hurting? (Requests received by the dependency per request you served — Chapter 10's `dep load`.) What do you do when the budget denies a retry? (Fail immediately: Chapter 10 measured that this also *improves* p99, 401 ms to between 102 and 272 ms, because the retries it declines never join the dependency's queue.)

</details>

## Part 5 — make the change compatible

:::warning[Attempt first]
A published package used by 40 internal services exposes:

```go
type Options struct {
    Host    string
    Port    int
    Timeout time.Duration
}

type Store interface {
    Get(ctx context.Context, key string) ([]byte, error)
}

func New(o Options) (*Client, error)
```

You must make four changes. For each, say whether it breaks callers, and give the compatible way to do it: **(a)** add a `TLS bool` option; **(b)** add a `Set` method to `Store`; **(c)** make `Timeout` required (currently zero means 30 s); **(d)** reorder `Host` and a new `Region string` field so related fields sit together.
:::

<details>
<summary>Solution</summary>

**(a) Add `TLS bool`** — **breaks** any caller using an unkeyed composite literal (`Options{"localhost", 8080, time.Second}`), which Chapter 3 measured as `too few values in struct literal of type lib.Config`. Compatible approach: add the field, document that `Options` must be constructed with field names, and prevent the hazard permanently by adding an unexported zero-width field so an unkeyed literal cannot compile at all. Safe for every keyed caller, and `TLS`'s zero value must mean the current behaviour.

**(b) Add `Set` to `Store`** — **breaks** every implementation outside your package, including every test fake. There is no compatible way to widen an exported interface. The options: declare a *new* interface (`SetterStore`) and type-assert for it; or, if `Store` exists so *consumers* can substitute, move the declaration to the consumer (Chapter 2) and stop exporting it. The general lesson is that an exported interface is the most expensive promise in the table.

**(c) Make `Timeout` required** — **breaks** callers semantically rather than at compile time, which is worse: their code still builds and their timeout silently changes meaning. There is no compatible way to make an optional field required. The paths are: add `NewWithTimeout(o Options, d time.Duration)` alongside the old constructor and deprecate `New`; or validate at construction and return an error for zero, which turns a silent change into a loud one at startup (Chapter 5's fail-fast) and is still a breaking change for anyone relying on the default. If it must be enforced, it is a v2 — a different import path (Chapter 3).

**(d) Reorder fields** — the dangerous one. Adding `Region string` next to `Host string` and reordering **compiles, passes `go vet`, and silently swaps the values** for any unkeyed-literal caller. Chapter 3 measured exactly this: `host=orders name=localhost`. The compatible way is *do not reorder exported fields, ever* — append the new field at the end. Field order is part of the contract whenever positional construction is possible, and nothing in the toolchain protects it.

**What a weak answer misses.** Calling (a) safe because it is "additive"; thinking (c) is compile-time detectable; and treating (d) as cosmetic — it is the only one of the four that can corrupt data silently.

**Follow-ups.** Which of these does `go vet` help with? (The `composites` check flags unkeyed literals for imported structs — so it protects (a) and (d) *at the call site*, if callers run it.) What does a v2 cost? (Two import paths and two sets of types, so a half-migrated codebase needs conversion functions.)

</details>

## Part 6 — what is running in production

:::warning[Attempt first]
An incident is traced to behaviour that exists in no commit on `main`. You have the running container and nothing else: no build log, no CI record, the image tag is `app:latest`, and the team that deployed it has rotated.

List the commands you would run against the binary and the image, say what each tells you, and name the single build-time change that would have made this a ten-second question.
:::

<details>
<summary>Solution</summary>

**The commands.**

1. **`go version -m /app`** — the whole answer, if the binary was built with VCS stamping (the default). It prints the toolchain version, every dependency module and version, the build settings (`-trimpath`, `CGO_ENABLED`, `GOARCH`, `GOAMD64`), and critically:

   ```
   build vcs=git
   build vcs.revision=fa6502d71eb97d3ec97a0fc6e3086956819f8597
   build vcs.time=2026-10-02T22:58:47Z
   build vcs.modified=true
   ```

   `vcs.modified=true` is the finding: **the binary was built from a dirty working tree**, which is exactly how behaviour exists in no commit. `vcs.revision` tells you the commit it diverged from.
2. **`govulncheck -mode=binary /app`** (Chapter 13) — reachable vulnerabilities in what actually shipped, which is also a sanity check that the dependency versions in the build info are the ones you think.
3. **`docker image inspect`** — the image's creation time and layer digests, which bound when it was built even if the tag has been reused.
4. **`file /app` / `ldd`** — static or dynamic, which tells you something about the build environment (Chapter 14).

If `go version -m` shows no `vcs` settings at all, that is itself informative: the build used `-buildvcs=false`, or built outside a repository (a copied source tree, which is consistent with the symptom).

**The one change.** **Stamp the version and expose it**, and rely on the automatic VCS stamps rather than a flag someone must remember: log revision and dirty state at startup, expose them on a `/version` endpoint, and attach them as a metric label (Chapter 11). Then "what is running" is a dashboard query rather than a forensic exercise. The second-order change is to **never deploy a dirty build** — CI builds from a clean checkout, and a release pipeline that refuses `vcs.modified=true` makes this failure impossible rather than diagnosable.

A note on `app:latest`: a mutable tag is the reason the image cannot be identified from the deployment. Deploy by digest, or by an immutable tag that includes the revision.

**What a weak answer misses.** Going straight to reading code or to the deploy history, when the artifact itself carries the answer. Also missed: that `vcs.modified` exists at all, and that the prevention is pipeline policy rather than better note-keeping.

**Follow-ups.** Why is `-ldflags -X main.Version` less trustworthy than the VCS stamps? (Nothing fails a build that forgets it, so the binary quietly says `dev`.) What does `-trimpath` have to do with any of this? (Nothing for identification, everything for being able to rebuild the same bytes and confirm the artifact matches the commit — Chapter 14.)

</details>

## Where you should be now

If Part 1 produced most of the fifteen defects *and* a ranking by blast radius, and Parts 2–6 came out close to the solutions, you have the module: you can look at a plausible Go service and see what it does under partial failure, which is what the twelve-row table in Chapter 1 was for.

The specific things to go back to if a part was hard:

- **Part 1 thin on the retry loop or the pool** — Chapters 10 and 9, and run `reslab` and `poollab` yourself; the numbers are what make these feel dangerous rather than theoretical.
- **Part 2 confusing** — Chapter 11's outcome-split table, and Chapter 1's measurement that started it.
- **Part 3 without the fleet multiplication** — Chapter 9, and [Module 01's Little's Law](../01-engineering-foundations/04-littles-law-and-queues.md), which is the same arithmetic in both chapters.
- **Part 4 applying one policy everywhere** — Chapter 10's four-number table; the point is that each mechanism has a condition under which it hurts.
- **Part 5** — Chapter 3's ten-change compatibility table, run `apilab/compat` and add the reorder case yourself.
- **Part 6** — Chapter 14, and run `go version -m` on something you have deployed.

Then: **build P2.1**. The checkpoint tests whether you can find these defects in someone else's code; the project tests whether you avoid them in your own, which is a different and harder thing.

The [Stage 2 grand checkpoint](./17-grand-checkpoint-stage-2.md) combines this module with the runtime and concurrency modules before it. Leave a few days between the two, and build the projects first.
