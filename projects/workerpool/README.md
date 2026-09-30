# workerpool — P1.4

A bounded worker pool (backpressure, rejection, a panic policy, a bounded
graceful shutdown that reports abandoned work) and a small generic pipeline
library (first-error cancellation, batching, ordered fan-out with a bounded
reorder window).

**Specification and build guide:** `docs/05-go-concurrency/13-project-worker-pool.md`

The hard parts are the edges, not the happy path: `Submit` racing with
`Shutdown`, a cancelled caller whose job is already queued, a stage failing
while upstream is blocked on a send, and a shutdown budget that runs out.

```bash
go test -race -count=50 -cpu=1,4,16 ./...   # the Submit/Shutdown race shows up rarely, not never
```
