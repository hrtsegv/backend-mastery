# streamproc — P3.5

Counts events per key and window of event time. Workers share the partitions of a log, and
store position, state and result in one transaction, so that a crash in the middle of a
batch loses nothing and counts nothing twice.

**Specification and build guide:** `docs/14-messaging/15-project-event-processing.md`

```bash
go test -race ./...
```
