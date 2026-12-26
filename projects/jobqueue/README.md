# jobqueue — P2.7

A durable job queue with one interface and one test suite for two implementations: on the
write-ahead log from P2.2, and on a PostgreSQL table. Leases, retries, dead letters and
order per key.

**Specification and build guide:** `docs/14-messaging/14-project-job-queue.md`

```bash
go test -race ./...
```
