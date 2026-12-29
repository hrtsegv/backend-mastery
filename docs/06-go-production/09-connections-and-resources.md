---
title: "A pool is a concurrency limit wearing a different name"
sidebar_label: Connections and resources
description: database/sql's pool measured against a driver with no database — sizing from Little's Law, MaxIdleConns churning silently, the leak that is self-limiting only because contexts expire, the transaction that waits for itself, and db.Stats() as the diagnostic.
---

# A pool is a concurrency limit wearing a different name

A service is slow. The database is not: its CPU is at 20%, its slow-query log is empty, and `pg_stat_activity` shows four connections. The service has `MaxOpenConns` at 4, left from a copy-pasted example, and every request spends 300 ms waiting for a connection before spending 5 ms using one. Raising it to 40 fixes the latency and, two weeks later, causes a worse incident, because 30 instances × 40 connections is 1,200 and the database's limit is 500.

Neither number was derived from anything. This chapter makes pool sizing arithmetic rather than folklore, and then covers the three ways a pool fails that are not about size: churn you did not ask for, connections that are never returned, and a transaction that waits for itself.

:::tip[Predict first]
A query takes 5 ms and 64 goroutines issue queries continuously.

(1) Predict queries per second at `MaxOpenConns` of 1, 8, and 64, and give the formula.
(2) With `MaxOpenConns` 32 and `MaxIdleConns` at its default, 32 workers run for half a second and complete ~6,000 queries. How many connections does the driver open, and how many errors are reported?
(3) A handler runs a query, reads one row, returns early, and never calls `rows.Close()`. Four such requests hit a pool of 4. Is the pool exhausted?
(4) Inside `db.BeginTx`, code calls `db.QueryContext` (on `db`, not `tx`) with `MaxOpenConns` at 1. What happens?
:::

## Sizing is arithmetic

`projects/labs/06-go-production/poollab` measures `database/sql`'s pool against a driver with no database behind it — the pool logic is all in `database/sql`, so a driver that counts opens and sleeps for a fixed time measures it exactly, with no server and no fixtures:

```
  MaxOpenConns queries/s    p = N/5ms    opens      efficiency
  1            187          200          1          93%
  2            367          400          2          92%
  4            740          800          4          92%
  8            1453         1600         8          91%
  16           2827         3200         16         88%
  32           5592         6400         32         87%
  64           11207        12800        64         88%
```

Throughput tracks `MaxOpenConns / query_latency` at 87–93% of theory across six doublings. This is [Little's Law](../01-engineering-foundations/04-littles-law-and-queues.md) and nothing more, and it gives the only sizing formula worth remembering:

> **Busy connections = throughput × mean query latency. `MaxOpenConns` = that ÷ 0.6 to 0.7.** A service needing 2,000 queries/s at 5 ms keeps 10 connections busy on average, so give it about 15.

The division is not caution for its own sake. With exactly 10 connections the pool is 100% busy, and [Module 01's](../01-engineering-foundations/04-littles-law-and-queues.md) queue applies: real arrivals are random, and at full utilization the wait for a connection has no limit. The lab's callers hide this, because each one waits for its answer before it asks again.

The missing 7–13% is mostly the lab's own clock: `time.Sleep(5 * time.Millisecond)` takes about 5.4 ms on this machine, which alone explains 93%. The pool's mutex is a small part, at the largest sizes.

Two things that formula makes obvious, which the opening story got wrong in both directions:

- **The pool size *is* your concurrency limit against the database.** It is the bound from Chapter 1, in the place where it matters most, and it is usually the only one a service has.
- **Raising it past what the database can serve does not add throughput; it moves the queue.** Waiting in your process shows up as `WaitDuration` in `db.Stats()` and is survivable; waiting in the database shows up as 1,200 connections, each with its own server-side memory and scheduler cost, and a connection limit you hit during an incident. **[Common practice]** Size pools so that `instances × MaxOpenConns` leaves headroom under the database's limit, and put a connection pooler (PgBouncer and equivalents) in front when that arithmetic does not work.

The two knobs people forget: `MaxOpenConns` is per `*sql.DB`, so two `sql.Open` calls are two pools; and a read replica deserves its own pool with its own number, because its latency is different.

## `MaxIdleConns`: churn with no errors

```
  configuration              queries    opens      closes    errors
  open 32, idle 2 (default)  6033       54         52        0
  open 32, idle 8            6255       32         24        0
  open 32, idle 32           6479       32         0         0
```

**[Implementation detail]** Go 1.26: `MaxIdleConns` defaults to **2**. Above that, a connection handed back to the pool is *closed* rather than kept, so a busy service dials continuously — 54 opens and 52 closes for work that needs 32 connections, with **zero errors** and a 7% throughput difference that no dashboard would attribute to this.

52 closes are not many, and that is the lab's fault again: 32 callers without a pause use 32 connections, and a returned connection goes straight to a waiter. Real arrivals come at random. The lab's second table sends 2,000 queries per second in that way, which keeps about 5 connections busy (added on 2026-12-29, same machine, on battery):

```
  configuration              queries    opens      closes    errors
  open 32, idle 2            3881       1629       1627      0
  open 32, idle 8            4019       212        204       0
  open 32, idle 32           4004       14         0         0
```

**With the default, four queries in ten open a new connection.** This is exactly [Module 03's `http.Transport` finding](../03-networking/11-connection-management.md) (`MaxIdleConnsPerHost = 2`, producing 630 dials for 2,000 requests) in the standard library's other pool, and it is the same lesson: **a pool misconfiguration produces silent churn, not errors.** Against a real database each of those dials is a TCP handshake, a TLS handshake and an authentication round trip — single-digit milliseconds, charged to a request that looks like it is "just doing a query".

Set `MaxIdleConns` equal to `MaxOpenConns` unless you have a reason. `SetConnMaxIdleTime` is the right tool for releasing capacity after a quiet period; a low `MaxIdleConns` is not.

## `ConnMaxLifetime`: churn you do choose

```
  ConnMaxLifetime        queries    opens      opens per 1000 queries
  0 (unlimited)          3882       16         4.1
  500ms                  3970       32         8.1
  50ms                   3784       192        50.7
  5ms                    3278       1318       402.1
```

A lifetime is how a pool survives things it cannot detect: a database failover that leaves half-open connections ([Module 03's](../03-networking/03-tcp-connections.md) "a successful write proves nothing"), a DNS change that should move traffic to a new primary, a proxy that silently drops idle connections, a credential rotation. Without it, a connection opened on Tuesday is still in use on Friday, pointing wherever it pointed on Tuesday.

The cost is dials, and it is linear in how aggressive you are. **[Common practice]** minutes, not seconds — 5 to 30 minutes covers failover and DNS without measurable churn. The combination worth copying:

```go
db.SetMaxOpenConns(n)              // from target throughput x query latency
db.SetMaxIdleConns(n)              // not the default 2
db.SetConnMaxLifetime(5 * time.Minute)   // survive failover, DNS, rotation
db.SetConnMaxIdleTime(1 * time.Minute)   // release capacity after a quiet spell
```

## The leak, and why it usually does not bite

The classic bug: a query whose `Rows` is never closed, because the handler returned early.

```go
// FLAWED: do not copy
rows, err := db.QueryContext(ctx, "SELECT id")
if err != nil {
    return err
}
if rows.Next() {
    var id int64
    if err := rows.Scan(&id); err != nil {
        return err
    }
    return nil        // <- rows never closed, never exhausted
}
```

A connection is returned to the pool when the `Rows` is exhausted *or* closed. Neither happened. Four such requests against a pool of four should exhaust it — and the measurement says it depends entirely on the context:

```
  (a) leaked rows, but the request context is cancelled afterwards:
      leak 1: err=<nil> open=1 inUse=0 idle=1
      leak 4: err=<nil> open=1 inUse=0 idle=1
      a correct query afterwards: err=<nil> after 0s

  (b) the same leaked rows on a context that is never cancelled:
      leak 1: err=<nil> open=1 inUse=1 idle=0
      leak 2: err=<nil> open=2 inUse=2 idle=0
      leak 3: err=<nil> open=3 inUse=3 idle=0
      leak 4: err=<nil> open=4 inUse=4 idle=0
      a correct query afterwards: err=context deadline exceeded ... after 300ms
      stats: inUse=4 idle=0 waitCount=1 waitDuration=301ms
```

**[Implementation detail]** Go 1.26: `database/sql` closes the `Rows` when the query's context is done, so a handler whose `defer cancel()` runs — or whose request context is cancelled when the client disconnects — gets the connection back. `database/sql` sets **no finalizer** on `Rows`: nothing collects it, so this is the *only* rescue mechanism.

That produces an unusually precise and unusually useful rule:

> **A missing `rows.Close()` is a time bomb whose fuse is the context.** With a request-scoped context it leaks only for the request's lifetime. With `context.Background()` — a background job, a cache warmer, a startup task, a migration — it leaks permanently, and four of them take a pool of four.

So the places to audit are not handlers, which are usually saved by their context, but anything using `context.Background()`, anything that stores `Rows` beyond a function, and `QueryRow` without `Scan` (which also holds a connection until `Scan` runs). `defer rows.Close()` immediately after the error check remains the rule — it is free, and it does not depend on reasoning about context lifetimes.

The signature in production is specific and worth memorizing: **`InUse` pinned at `MaxOpenConns`, `Idle` at zero, `WaitCount` and `WaitDuration` climbing**, while the database itself is idle. That combination means the connections are checked out by your own code and not in use by the database.

## The transaction that waits for itself

```
  query on db while a tx is open (pool of 1): context deadline exceeded
    (the connection it waits for is the one the transaction is holding) after 400ms
  stats: inUse=0 waitCount=1
```

A transaction holds a connection for its whole life. Code inside the transaction that queries `db` instead of `tx` asks the pool for a *second* connection — and with the pool at its limit, waits for the one the transaction is holding. With `MaxOpenConns` at 1 it deadlocks immediately; with 40 it needs 40 concurrent transactions, which means **it appears under load and never in a test**, and it presents as a total stall rather than a slowdown.

Two defences, and the second is the one that scales:

```go
// A transaction is a resource with an owner (Module 05, chapter 1): pass it.
func (s *Store) Transfer(ctx context.Context, from, to string, cents int64) error {
    tx, err := s.db.BeginTx(ctx, nil)
    if err != nil {
        return err
    }
    defer tx.Rollback() // no-op after Commit; the safety net for every early return

    if err := s.debit(ctx, tx, from, cents); err != nil {   // takes the tx
        return err
    }
    if err := s.credit(ctx, tx, to, cents); err != nil {
        return err
    }
    return tx.Commit()
}

// Both helpers take the narrow interface, so they cannot reach the pool even by
// accident -- and they work identically inside or outside a transaction.
type querier interface {
    ExecContext(context.Context, string, ...any) (sql.Result, error)
    QueryContext(context.Context, string, ...any) (*sql.Rows, error)
    QueryRowContext(context.Context, string, ...any) *sql.Row
}
```

The `querier` interface is Chapter 2's consumer-declared interface doing real work: a function that accepts it *cannot* open a second connection, because it has no access to `*sql.DB`. That converts a runtime deadlock under load into a compile-time impossibility, which is the kind of trade this module keeps recommending.

## `db.Stats()` is the diagnostic

Everything above has a distinct signature in `sql.DBStats`, which is why exporting it (Chapter 11) is worth the ten lines:

| symptom | `InUse` | `Idle` | `WaitCount` / `WaitDuration` | opens | cause |
|---|---|---|---|---|---|
| pool too small | at max | 0 | climbing steadily | stable | raise `MaxOpenConns`, or reduce query latency |
| leaked rows | **at max** | **0** | climbing | stable | unclosed `Rows` on a long-lived context |
| idle churn | varies | low | 0 | **climbing fast** | `MaxIdleConns` below `MaxOpenConns` |
| lifetime churn | varies | normal | 0 | climbing steadily | `ConnMaxLifetime` too short |
| self-deadlock | at max | 0 | climbing, **never resolving** | stable | query on `db` inside a transaction |

The distinction between rows 1 and 2 is the one that matters at 3 a.m., and it is not in `db.Stats()` alone: a pool that is too small is *busy* at the database, and a leaked pool is *idle* at the database. Compare `InUse` with the database's own active-query count, and the two cases separate immediately.

## The other pools

`database/sql` is the pool with the most knobs, not the only one. The same three questions — how many, how long, and who returns them — apply to each, and each has a different answer:

- **`http.Transport`** (Module 03): `MaxIdleConnsPerHost` defaults to 2, and a response body that is not fully read *and* closed never returns its connection — the exact analogue of unclosed `Rows`. Chapter 1 measured the other half of this: an abandoned request costs one connection, so per-attempt timeouts and reuse trade off.
- **gRPC** (Chapter 7): one `ClientConn` multiplexes everything, so there is no pool to size — the bound is `MaxConcurrentStreams`, and the failure mode is a single connection concentrating failure rather than exhaustion.
- **`pgx`** used directly has its own pool (`pgxpool`) with different semantics from `database/sql`: no prepared-statement indirection, a binary protocol, per-connection statement caching, and `MinConns` as well as `MaxConns`. Numbers measured through `database/sql` do not transfer, and `pgxpool.Config.MaxConnLifetimeJitter` exists because a fleet-wide synchronized lifetime produces a dial storm ([Module 05's](../05-go-concurrency/07-deadlocks-livelocks-starvation.md) jitter lesson).
- **File descriptors** underlie all of them, and they are a *process-wide* budget: pools, listeners, log files and inbound connections draw on the same `RLIMIT_NOFILE` ([Module 02, chapter 3](../02-operating-systems/03-file-descriptors.md)). Chapter 6's stalled connections and this chapter's pools can exhaust it together while each looks individually reasonable.

## What breaks this design?

- **A fixed pool size is right for one latency.** Size for 5 ms queries and a dependency that degrades to 50 ms silently cuts your throughput tenfold; the pool does not adapt, it queues. The honest responses are alerting on `WaitDuration`, a separate pool for slow queries, or per-query deadlines so the queue is bounded rather than infinite.
- **Pools hide capacity planning until they cannot.** `instances × MaxOpenConns` is a number that grows with every autoscaling event and appears in no one's design document. It is the most common way a service takes down a shared database during a traffic spike.
- **A connection pooler changes the semantics you measured.** PgBouncer in transaction mode makes session state (prepared statements, `SET`, advisory locks, temporary tables) unreliable; the pool arithmetic improves and a class of bugs appears. Module 08 takes this up properly.
- **`ConnMaxLifetime` creates synchronized churn.** A fleet started together, with the same lifetime, re-dials together. Jitter it.
- **The context rescue is an implementation detail, not a contract.** Code that leaks `Rows` and survives because its context expires is correct by accident, and a future change to `database/sql` or a move to `pgxpool` removes the rescue.
- **Measuring the pool with a fake driver measures the pool, not the database.** Everything here is `database/sql`'s behaviour. Real sizing needs the database's own view — active connections, lock waits, replication lag — and that is Module 08.

## Experiment

The claims under test: *throughput is `MaxOpenConns / latency`; `MaxIdleConns`'s default churns silently; `ConnMaxLifetime` costs dials in proportion; an unclosed `Rows` leaks only until its context ends; and a query on `db` inside a transaction waits for itself.*

```bash
cd projects
go run ./labs/06-go-production/poollab
```

Predict, then measure:

1. Set `MaxOpenConns` to 64 with only 8 concurrent callers. Predict throughput before running, and say which of the two numbers is the real limit.
2. In the sizing sweep, make the query latency 50 ms instead of 5 ms. Predict the throughput at `MaxOpenConns` 16 and the pool size needed for 2,000 queries/s. This is the arithmetic a production incident needs in under a minute.
3. In leak case (a), raise the number of leaked queries to 40 against a pool of 4 but keep the cancels. Predict whether it ever exhausts, then explain the result in terms of what closes the `Rows`.
4. Change `leakyQuery` to use `QueryRowContext` without calling `Scan`. Predict whether the connection is held, and check `db.Stats()`.
5. Give the self-deadlock case `MaxOpenConns` 8 and run 8 concurrent transactions that each query `db`. Confirm it deadlocks, then convert the helpers to take the `querier` interface and confirm it cannot compile the bug.
6. Add a `db.Stats()` sampler printing `InUse`, `Idle`, `WaitCount` and `WaitDuration` every 50 ms, and run each section with it. Which single field would have told you the cause fastest in each case?

## Exercises

1. **Estimation.** A service runs 30 instances; each needs 1,500 queries/s at a p99 of 8 ms. Compute `MaxOpenConns` per instance and the fleet total. PostgreSQL's `max_connections` is 500. Decide what to change, and compute the pooler's required capacity if you add one.
2. **Code review.** Name the defect and the symptom: `rows, _ := db.Query(...)` with no `Close`; `db.SetMaxOpenConns(100)` with no `SetMaxIdleConns`; a repository method taking `*sql.DB` and called inside a transaction; `defer db.Close()` in a request handler; `ConnMaxLifetime: 30 * time.Second` on a 200-instance fleet.
3. **Debugging.** p99 is 400 ms, the database is at 15% CPU with no slow queries, and `db.Stats()` shows `InUse` 25 of 25 with `WaitCount` rising. Give the two candidate causes, the one measurement that separates them, and the fix for each.
4. **Design.** A service has fast reads (2 ms), slow reports (800 ms), and writes (10 ms) against one database. Design the pool topology, give each pool a size with its arithmetic, and say what each one's exhaustion does to the others.
5. **Implementation.** Write the `querier` interface and convert one of your own repositories so every method takes it. Then write the test that proves a method cannot acquire a second connection — the test is the deliverable.
6. **Failure injection.** Add the leak from this chapter to a background job using `context.Background()`, run it under load, and record how long until the service stops serving and what the logs say at that moment.

## Common misconceptions

- **"A bigger pool is faster."** Throughput is `MaxOpenConns / latency` only while the database keeps up; past that, a bigger pool moves the queue into the database and converts a visible `WaitDuration` into a connection-limit outage.
- **"The defaults are reasonable."** `MaxOpenConns` is unlimited and `MaxIdleConns` is 2 — a combination that will open as many connections as there are concurrent queries and then close most of them again. Measured: 54 opens for work needing 32.
- **"A pool misconfiguration shows up as errors."** It shows up as churn and latency, with zero errors — the same silent failure as `http.Transport`'s idle mismatch.
- **"A missing `rows.Close()` always leaks a connection."** Measured: with a request-scoped context that gets cancelled, the connection comes back, because `database/sql` closes the `Rows` when the context is done. On `context.Background()` it leaks permanently. The bug is the same; the blast radius is the context.
- **"The GC will clean up unclosed rows."** `database/sql` sets no finalizer on `Rows`. Nothing cleans it up but closing it or ending its context.
- **"`db.Stats()` tells you the pool is too small."** `InUse` at max is identical for "too small" and "leaked". The database's own activity is what distinguishes them.
- **"Transactions are just a BEGIN."** A transaction holds a connection for its entire life, so a transaction is a connection you have reserved — and querying `db` while holding one is a deadlock waiting for enough concurrency.

## Interview perspective

"How do you size a connection pool?" is a question with an actual answer, and most candidates do not give it: target throughput × query latency, divided by the utilization you want (0.6 to 0.7), with the fleet multiplication done out loud and the database's connection limit named as the constraint. Following it with "and the pool size is the service's concurrency limit against the database, so it is also a load-shedding mechanism" connects it to the resilience material. The highest-signal specifics: that `MaxIdleConns` defaults to 2 and produces silent churn, that a transaction holds a connection so querying `db` inside one deadlocks at pool size, and that `InUse` at maximum looks the same for an undersized pool and a leak — with the database's own activity as the discriminator. Expect "what does `ConnMaxLifetime` protect you from" (failover, DNS, credential rotation, idle-dropping proxies) and "why jitter it" (synchronized fleet-wide re-dialling).

## Solution to the prediction

(1) **187, 1,453 and 11,207 queries/s** for `MaxOpenConns` 1, 8 and 64 — `MaxOpenConns / query_latency`, at 87–93% of theory.

(2) **54 opens and 52 closes, with zero errors**, because `MaxIdleConns` defaults to 2 and a connection that returns while two are idle is closed rather than kept. With arrivals at random times instead of 32 busy callers, the same setting opens 1,629 connections for 3,881 queries.

(3) **It depends on the context, which is the interesting part.** With a request-scoped context that is cancelled afterwards, the connection returns each time (`InUse 0, Idle 1`) because `database/sql` closes the `Rows` when its context is done. With `context.Background()`, `InUse` climbs 1, 2, 3, 4 and the pool is exhausted; the next correct query waits out its 300 ms deadline and fails.

(4) It **deadlocks**: the query waits for a connection that the transaction is holding, and fails at the context deadline (400 ms) with `WaitCount` 1. At `MaxOpenConns` N it takes N concurrent transactions, so it appears under load and never in a test.

## Summary

- Busy connections = target throughput × query latency, measured at 87–93% of theory over six doublings. Divide by 0.6 to 0.7 for `MaxOpenConns`, or random arrivals wait. The pool size is the service's concurrency limit against the database, and `instances × MaxOpenConns` must fit under the database's limit.
- Raising the pool past the database's capacity moves the queue rather than removing it: `WaitDuration` in your process becomes a connection-limit outage in the database.
- `MaxIdleConns` defaults to 2 and churns silently: with random arrivals, 1,629 opens for 3,881 queries against 14 when it equals `MaxOpenConns`, and zero errors. Set it to `MaxOpenConns`; use `ConnMaxIdleTime` to release capacity instead.
- `ConnMaxLifetime` buys survival of failover, DNS changes and rotation, and costs dials in proportion (4.1 → 402 opens per 1,000 queries from unlimited to 5 ms). Minutes, and jitter it across a fleet.
- An unclosed `Rows` leaks until its context ends: harmless-looking in a handler, permanent on `context.Background()`. `database/sql` sets no finalizer, so `defer rows.Close()` is the only rule that does not require reasoning about lifetimes.
- A transaction holds a connection; querying `db` inside one waits for itself and deadlocks at pool size, under load only. Pass `tx` through a consumer-declared `querier` interface so the bug cannot compile.
- Export `db.Stats()`. `InUse` at max with `WaitCount` climbing is either an undersized pool or a leak — the database's own activity tells you which.

## Further reading

- [`database/sql/sql.go`: `conn`, `putConn`, `connRequests`, `maybeOpenNewConnections`](https://github.com/golang/go/blob/go1.26.6/src/database/sql/sql.go) — the Go source (source). The pool is a mutex, a free list and a set of waiters, from which a *random* one gets the next connection (`TakeRandom`), so a long wait is bad luck and not a place in a queue.
- [`database/sql` package documentation — `SetMaxOpenConns`, `SetMaxIdleConns`, `SetConnMaxLifetime`, `DBStats`](https://pkg.go.dev/database/sql#DB.SetMaxOpenConns) — Go team (docs). The documented contracts, including that a connection returns when `Rows` is closed or exhausted.
- [Configuring `sql.DB` for better performance](https://www.alexedwards.net/blog/configuring-sqldb) — Alex Edwards (blog). The clearest short treatment of the four knobs together, with the fleet-multiplication point made explicitly.
- [`pgxpool`](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool) — pgx documentation (docs). What changes when you skip `database/sql`: `MinConns`, lifetime jitter, and why the numbers here do not transfer.
