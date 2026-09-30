# ratelimit — P1.5

Token bucket, leaky bucket, fixed window, sliding window log, and sliding
window counter behind one interface, with an injected clock; a keyed limiter
with bounded state; mutex and lock-free token buckets compared under
contention.

**Specification and build guide:** `docs/05-go-concurrency/14-project-rate-limiter.md`

No `time.Sleep` in the tests: every guarantee is a statement about time, and
every test runs simulated time (an injected clock or `testing/synctest`).

```bash
go test -race -count=50 -cpu=1,4,16 ./...
```
