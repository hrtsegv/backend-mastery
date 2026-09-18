# connpool — P1.3

A bounded connection pool: fair wait queue, idle reaping, max lifetime,
health checking, cancellation, leak detection.

**Specification and build guide:** `docs/03-networking/17-project-connection-pool.md`

The hard part is correctness under concurrency — the chaos and fairness tests,
and the hand-off race with a cancelled waiter.

```bash
go test -race -count=50 ./...    # timing bugs appear at iteration 37, not 1
```
