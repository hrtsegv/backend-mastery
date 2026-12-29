---
title: "The runtime will not find your deadlock"
description: The four conditions for deadlock and which one to break, lock ordering, the recursive-RLock trap, exactly when Go's deadlock detector fires and the three things that silence it (measured), livelock as synchronized retry, and why Go's RWMutex cannot starve a writer.
---

# The runtime will not find your deadlock

A service stops responding. It is not crashed, CPU is at zero, memory is flat, the health check — which only checks that the process accepts connections — is green. A goroutine dump shows two goroutines in `sync.(*Mutex).Lock`, each holding the lock the other wants, and 3,000 request goroutines queued behind them. It has been like this for forty minutes.

The engineer on call has used Go for years and has seen `fatal error: all goroutines are asleep - deadlock!` many times, in small programs and in tests. The runtime has a deadlock detector. Why didn't it fire?

Because it essentially never does in a real service, and this chapter measures exactly why. Then it covers what does work: breaking one of the four conditions for deadlock by design — lock ordering, never holding a lock across a wait — plus the Go-specific trap in `RWMutex`, livelock in the form it actually takes, and starvation, including a measurement of whether Go's `RWMutex` can starve a writer.

:::tip[Predict first]
Two goroutines take two mutexes in opposite orders and deadlock; `main` then blocks forever. Does the runtime report `all goroutines are asleep - deadlock!` in each of these programs?

(a) Just that. (b) That, plus a `time.Ticker` nobody reads from. (c) That, plus one goroutine sleeping in `time.Sleep(time.Hour)`. (d) That, plus a goroutine blocked in `net.Listener.Accept` — i.e. any server. (e) Program (a), built on Linux with `import _ "net"` added and a C compiler installed.
:::

## The four conditions, and which one to break

A deadlock needs all four Coffman conditions at once:

1. **Mutual exclusion** — a resource can be held by only one party.
2. **Hold and wait** — a party holds one resource while waiting for another.
3. **No preemption** — a resource cannot be taken away from its holder.
4. **Circular wait** — a cycle of parties, each waiting for a resource the next holds.

Break any one and deadlock is impossible. In Go, the practical options are:

- **Break circular wait with a lock order.** If every goroutine that needs locks A and B takes A first, no cycle can form. This is the standard answer and it is a *global* property: one function that takes B then A anywhere in the program reintroduces the risk everywhere.
- **Break hold-and-wait by never holding a lock while waiting** — for another lock, a channel, I/O, a callback. This is Chapter 6's rule; it also removes most deadlocks, because most real deadlocks are a lock held across something that transitively needs the same lock.
- **Break no-preemption with timeouts** — acquire with a context (Chapter 2's semaphore) and give up. This converts a deadlock into an error, which is better, but it is a *mitigation*: the design is still wrong and the error will recur under the same interleaving. Treat a lock-acquisition timeout that fires as a bug report.

Mutual exclusion is the one you do not break; it is the reason the lock exists.

## Lock ordering in practice

For locks that are distinct objects, the order can be **by level**: document a hierarchy (`Server.mu` before `Session.mu` before `Conn.mu`) and never acquire upward. For locks that are instances of the same type — two accounts in a transfer, two shards in Chapter 6 — the order must come from the data:

```go
func Transfer(a, b *Account, amt int64) {
    first, second := a, b
    if b.id < a.id {                 // a total order on instances
        first, second = b, a
    }
    first.mu.Lock()
    defer first.mu.Unlock()
    second.mu.Lock()
    defer second.mu.Unlock()
    a.balance -= amt
    b.balance += amt
}
```

Without the swap, `Transfer(x, y)` and `Transfer(y, x)` running concurrently deadlock. Use a stable unique key (an ID, a shard index). Go does not let you order pointers at all without converting them through `unsafe`, and an ordering by address would be unreadable in review even if it were allowed.

The hard part is not writing the order; it is keeping it. Lock orders are violated through **calls**: a method holding `Server.mu` calls a helper that, three calls down, takes `Session.mu` → `Server.mu` again (re-entrancy: Go's mutexes are not re-entrant, so this deadlocks a single goroutine against itself). The defences are structural: keep critical sections free of calls you do not control (Chapter 5's monitor rule), and name methods that expect the lock held (`removeLocked`) so a reviewer can see the contract.

## The `RWMutex` trap: recursive read locks

This one is specific to Go and bites experienced engineers, because it deadlocks only when a writer happens to arrive at the wrong moment.

```go
func (c *Catalog) Price(id string) int {
    c.mu.RLock()
    defer c.mu.RUnlock()
    return c.basePrice(id) + c.tax(id)       // tax() also calls c.mu.RLock()
}
```

Two read locks on the same mutex from one goroutine look harmless — readers don't exclude each other. The `sync.RWMutex` documentation says otherwise, precisely:

> If any goroutine calls RWMutex.Lock while the lock is already held by one or more readers, concurrent calls to RWMutex.RLock will block until the writer has acquired (and released) the lock, to ensure that the lock eventually becomes available to the writer. Note that this prohibits recursive read-locking.

So: the goroutine holds a read lock; a writer calls `Lock` and waits for readers to leave; the goroutine's second `RLock` now waits *behind the writer*; the writer waits for the goroutine's first read lock. A cycle, triggered only when a write lands between the two `RLock` calls — which in testing is almost never and in production is eventually. The lab's `rlock-recursive` scenario reproduces it on demand. **Never take a read lock you might already hold.** The same `*Locked` naming convention is the fix.

Note what this rule buys, which you will measure in the starvation section: it is exactly what stops a stream of readers from starving a writer.

## When the runtime notices, measured

The detector is `checkdead` in `runtime/proc.go`. It runs when threads go idle and reports a deadlock only if **no thread is running** and **no P has a pending timer** — and then calls `fatal`, which cannot be recovered. `projects/labs/05-go-concurrency/deadlab` runs each program from the prediction as a child process with a 3-second timeout. Linux (lab container), with the lab built `CGO_ENABLED=0`, plus one cgo build:

```
abba                     detected in 10ms: "fatal error: all goroutines are asleep - deadlock!"
abba+unwatched ticker    detected in 10ms: "fatal error: all goroutines are asleep - deadlock!"
abba+sleeping goroutine  HUNG — killed after 3s, runtime said nothing
abba+listener            HUNG — killed after 3s, runtime said nothing
rlock-recursive          detected in 60ms: "fatal error: all goroutines are asleep - deadlock!"
abba, cgo build          HUNG — killed after 3s, runtime said nothing
```

Windows gave the same pattern for the five non-cgo rows. Three things silence the detector, and every production service has at least one of them:

- **Any goroutine waiting on a timer** — `time.Sleep`, a `select` on `time.After`, a goroutine ranging over a ticker. `checkdead` sees a pending timer and assumes the timer will eventually wake something. Every service has background loops on tickers.
- **Any goroutine blocked in network I/O.** A thread waits in the netpoller (Module 02, Chapter 6) and counts as running. Every server has a listener.
- **cgo.** A cgo binary keeps an extra thread for C-to-Go callbacks, and `checkdead` discounts that thread only in non-cgo builds (`if !iscgo && cgoHasExtraM …`), so in a cgo build it never sees zero running threads. The consequential detail: **on Linux, importing `net` makes a binary use cgo by default when a C compiler is available** (for the system DNS resolver). Bisecting in the lab container, a program that differed only by `import _ "net"` went from detected to hung; building it with `CGO_ENABLED=0` or `-tags netgo` restored detection. **[Implementation detail]** of the Go 1.26 runtime and toolchain defaults.

And one row that looks like it should hang but doesn't: the **unwatched ticker is detected**. Since Go 1.23, a channel timer is placed in the timer heap only while some goroutine is blocked on its channel (`needsAdd`: `!t.isChan || t.blocked > 0` in `runtime/time.go`), so a ticker nobody reads is not pending work. **[Implementation detail]**, and a good example of why "I read the source" needs "and I measured it" beside it.

The conclusion is not subtle. **The deadlock detector is a feature of small programs and tests.** A service must find its own deadlocks, and the tools are the ones from Chapter 1:

- **The goroutine dump** — `/debug/pprof/goroutine?debug=2`, or `SIGQUIT` (Module 02, Chapter 9) for a full dump to stderr. A deadlock shows as goroutines in `sync.(*Mutex).Lock` or `sync.(*RWMutex).RLock` with wait durations of many minutes, and the lock holders somewhere in the same dump. Read the dump for the cycle.
- **The goroutine leak profile** (Chapter 1, experimental in Go 1.26) can find goroutines blocked on mutexes that nothing runnable can reach — which includes a deadlocked pair whose locks are held only by each other.
- **A liveness check that exercises the code path**, not just the listener. A health check that acquires the locks it guards (with a timeout) would have turned the opening story's forty minutes into a restart.

## Livelock: synchronized retries

A livelock is the opposite failure: everyone is active, nobody makes progress, because each party's reaction to the others keeps the conflict alive. The textbook example — two polite people stepping aside in the same direction in a corridor — is real in code but rare, because goroutine scheduling noise breaks up the symmetry. (An earlier version of this lab had two goroutines trying locks in opposite orders and backing off by a fixed interval; it did not livelock at all — the scheduler desynchronized them within a few rounds.)

The form that happens in production is **synchronized retry**: many clients fail at the same moment because a shared dependency blipped, then all retry after the same fixed delay, arrive together, overload the dependency together, fail together, and repeat. The lab models it — 50 clients fail at once, then retry every 20 ms against a server that can admit one request per 1 ms slot:

```
fixed 20 ms retry  all 50 admitted after    902ms,  1170 attempts (23.4 per client)
jittered 0-40 ms   all 50 admitted after     88ms,   145 attempts (2.9 per client)
```

With a fixed retry interval, the clients stay in lockstep: every 20 ms all remaining clients arrive in the same slot and one gets through. It takes **902 ms and 23 attempts per client** to admit 50 requests the server could have admitted in 50 ms. Randomize the retry delay and the same 50 clients get through in **88 ms with 2.9 attempts each — 10× faster, with 8× less load on the struggling server**.

That is why **jitter is not optional** on any retry, reconnect, or periodic task that many instances run: the external event (an outage, a deploy, a cron schedule) synchronizes them, and only randomness desynchronizes them. It is also why Raft uses randomized election timeouts ([Module 13](../13-consensus-and-coordination/03-raft-elections-and-replication.md)) — without them, candidates split the vote in lockstep forever. [Module 6](../06-go-production/10-client-resilience.md) develops retries fully (exponential backoff, retry budgets), and [Module 17](../17-reliability/04-timeouts-across-the-graph.md) over a whole chain of services; the rule for now is: **never retry on a fixed interval.**

## Starvation: can a writer starve on `RWMutex`?

Starvation is progress for the system but not for one party. The classic worry with reader/writer locks is that a continuous stream of overlapping readers never lets the reader count reach zero, so a writer waits forever. The lab measures Go's `RWMutex` under exactly that — 15 goroutines holding read locks in continuous overlap for a second, one writer trying every millisecond:

```
reads 43816; writer acquired 681 times; writer wait p50 109µs  p99 1.343ms  max 1.498ms
```

**The writer is not starved**: 681 acquisitions in a second, worst wait 1.5 ms. That is the documented behaviour quoted above — once a writer is waiting, new `RLock`s block — so the writer waits only for the reads *already in flight* to drain. **[Guaranteed]** by the documentation. The price of that guarantee is the recursive-`RLock` deadlock. One design decision, both results.

`sync.Mutex` bounds starvation differently — the 1 ms starvation mode from Module 04, Chapter 7. So within Go's standard primitives, starvation is bounded by design. Where it does happen in services is at a higher level:

- **Unfair queues** — a LIFO work queue, or a priority queue whose high-priority stream never ends, starves the low-priority items.
- **Oversubscription** — Module 04, Chapter 5: a goroutine is guaranteed a turn, not a prompt one; with 4× more runnable goroutines than Ps, a latency-sensitive goroutine waited 34 ms at the median.
- **Head-of-line blocking** — Chapter 3's bounded pool where slow items occupy every slot.
- **Barging** — `sync.Mutex`'s normal mode, which Module 04 measured, lets a woken waiter lose repeatedly until the 1 ms threshold.

## What breaks this design

- **Lock ordering is global and unenforced.** One violation anywhere reintroduces the risk everywhere, and no tool checks it at compile time. Keep the number of locks any code path can hold at once small — one, ideally.
- **Timeouts hide deadlocks.** A lock-acquisition timeout that fires turns a hang into intermittent errors that are harder to diagnose. Log every one with a goroutine dump.
- **The runtime detector gives false confidence.** It works in tests and never in services; do not treat its silence as evidence.
- **Health checks that do not exercise locks** report a deadlocked process as healthy indefinitely.
- **Jitter needs a range.** Too narrow and clients stay synchronized; too wide and recovery is slow. Full jitter over the backoff interval ([Module 6](../06-go-production/10-client-resilience.md)) is the usual default.

## Experiment

The claims under test: *the detector fires only with no running threads, no pending timers, and no cgo; synchronized retries livelock and jitter fixes it; Go's `RWMutex` does not starve writers.*

```bash
cd projects/labs
docker run --rm -v "$PWD/..":/w -w /w/labs bem-lab sh -c '
  CGO_ENABLED=0 go build -o /tmp/deadlab ./05-go-concurrency/deadlab &&
  CGO_ENABLED=1 go build -o /tmp/deadlab-cgo ./05-go-concurrency/deadlab &&
  /tmp/deadlab -cgo-binary /tmp/deadlab-cgo'
```

Predict, then measure:

1. Add a scenario where a goroutine ranges over a ticker (`for range t.C {}`) alongside the deadlock. Predict the result from `needsAdd` before running.
2. In `rlock-recursive`, remove the writer goroutine. Does it still deadlock? Explain from the documentation why the writer is necessary.
3. In the livelock experiment, change the jitter range from 0–40 ms to 18–22 ms. Predict the time and attempts. What does this say about "a little jitter"?
4. In the starvation experiment, replace `sync.RWMutex` with a hand-written reader/writer lock that lets new readers in while a writer waits. Measure the writer's wait. (This is how naive reader/writer locks starve writers.)
5. Deadlock the lab's `abba+listener` scenario deliberately, send it `SIGQUIT`, and find the cycle in the goroutine dump. How long does it take you?

## Exercises

1. **Diagnose.** The opening story. From a goroutine dump showing `goroutine 88 [sync.Mutex.Lock, 41 minutes]` in `(*Pool).Return` and `goroutine 91 [sync.Mutex.Lock, 41 minutes]` in `(*Pool).evict`, explain how you would find the cycle, and why the runtime reported nothing. Then design the health check that would have caught it.
2. **Review.** Where can this deadlock, under what interleaving, and what is the fix?

   ```go
   func (s *Store) Move(from, to string) error {
       s.shards[s.idx(from)].mu.Lock()
       defer s.shards[s.idx(from)].mu.Unlock()
       s.shards[s.idx(to)].mu.Lock()
       defer s.shards[s.idx(to)].mu.Unlock()
       // ...
   }
   ```

   (Two problems: one is ordering, the other appears when `from` and `to` hash to the same shard.)
3. **Reasoning.** Explain why a lock-acquisition timeout is a mitigation rather than a fix, and describe what should happen operationally every time one fires.
4. **Estimation.** 2,000 service instances reconnect to a database after a 30 s outage, each retrying every 5 s; the database can accept 100 new connections per second. Estimate how long reconnection takes with fixed retries and with full jitter over 5 s. What changes if each instance opens 20 connections?
5. **Design.** A cache has a global `RWMutex` and methods `Get`, `Set`, and `GetOrCompute(key, fn)`, where `fn` may call `Get` on other keys. Design the locking so that it cannot deadlock, and say which rule from this chapter each part of your design follows.

## Common misconceptions

- **"Go detects deadlocks."** Only when no thread is running, no timer is pending, and the binary is not cgo. Measured: silent with one sleeping goroutine, with a listener, or in a cgo build — so in essentially every service.
- **"Importing `net` is harmless for tooling."** On Linux with a C compiler present it makes the build cgo by default, which alone disables the detector. (`CGO_ENABLED=0` or `-tags netgo` restores it.)
- **"Read locks can't deadlock with each other."** Recursive `RLock` deadlocks when a writer arrives in between — documented, and reproduced by the lab.
- **"Timeouts fix deadlocks."** They convert a hang into an error. The cycle is still there.
- **"Backing off before retrying prevents overload."** Not if everyone backs off by the same amount. Measured: 10× slower recovery and 8× more attempts with a fixed interval than with jitter.
- **"Readers can starve writers on `RWMutex`."** Not Go's: new readers block once a writer waits. Measured: writer p99 wait 1.3 ms under a continuous reader flood.

## Interview perspective

Deadlock questions separate people who can recite the four conditions from people who can *use* them: "which condition would you break here, and how?" is the real question, and "impose a lock order, keyed by a stable ID" or "don't hold the lock across the call" are the strong answers. Knowing that Go's detector does not fire in servers — and being able to say why (timers, the netpoller, cgo) — is a strong operational signal. The recursive-`RLock` trap is a favourite at Go-heavy companies precisely because it survives testing. For retry questions, jitter should come up unprompted, with the reason: synchronized clients.

## Solution to the prediction

(a) **Detected** — no running threads, no pending timers. (b) **Detected** — since Go 1.23 a channel timer is only in the heap while someone is blocked on its channel, so an unread ticker is not pending work. (c) **Hangs silently** — a sleeping goroutine is a pending timer, and the runtime assumes it will wake something. (d) **Hangs silently** — a thread waits in the netpoller and counts as running; this is every server. (e) **Hangs silently** — `import _ "net"` makes the Linux build use cgo by default, and a cgo binary always has an extra thread that `checkdead` does not discount. The detector is for small programs and tests; a service finds its deadlocks with goroutine dumps and health checks that exercise its locks.

## Summary

- Deadlock needs mutual exclusion, hold-and-wait, no preemption, and circular wait. Break circular wait with a global lock order (keyed by a stable ID for same-type instances) and hold-and-wait by never holding a lock across a wait. Timeouts are a mitigation.
- `RWMutex` forbids recursive read locking: a waiting writer blocks new readers, including the goroutine that already holds a read lock.
- Go's detector fires only with no running thread, no pending timer, and no cgo. Measured: silenced by one sleeping goroutine, a listener, or a cgo build — and on Linux importing `net` makes builds cgo by default. Services find deadlocks with goroutine dumps, the leak profile, and liveness checks that exercise their locks.
- Livelock in practice is synchronized retry: measured 902 ms and 23 attempts per client with a fixed interval against 88 ms and 2.9 with jitter. Never retry on a fixed interval.
- Go's `RWMutex` does not starve writers (measured p99 wait 1.3 ms under a constant reader flood) — the same rule that makes recursive `RLock` deadlock. Starvation in services comes from unfair queues, oversubscription, and head-of-line blocking.

## Further reading

- [System Deadlocks](https://doi.org/10.1145/356586.356588) — E. G. Coffman, M. J. Elphick, A. Shoshani (paper, ACM Computing Surveys, 1971). The four conditions, from the source.
- [`runtime/proc.go`: `checkdead`](https://github.com/golang/go/blob/go1.26.6/src/runtime/proc.go) and [`runtime/time.go`: `needsAdd`](https://github.com/golang/go/blob/go1.26.6/src/runtime/time.go) — the Go source (source). Thirty lines between them explain every row of the detection table.
- *Exponential Backoff and Jitter* — Marc Brooker, AWS Architecture Blog (article, 2015). Simulations of exactly this chapter's livelock and the jitter variants; [Module 6](../06-go-production/10-client-resilience.md) builds on it.
