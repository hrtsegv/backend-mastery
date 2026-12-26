# scheduler — P3.4

A distributed scheduler: one leader assigns shards to workers, workers run jobs under a
lease, and cron schedules survive the failure of any process. Jobs run at least once, and
their results count once.

**Specification and build guide:** `docs/13-consensus-and-coordination/15-project-scheduler.md`

```bash
go test -race ./...
```
