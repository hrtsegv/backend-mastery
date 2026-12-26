# lockd — P3.3

A lock and lease service on top of the Raft from P3.2: sessions, leases, locks with a queue,
fencing tokens, and a demonstration with a small storage service of what gets lost without
them.

**Specification and build guide:** `docs/13-consensus-and-coordination/14-project-lock-service.md`

```bash
go test -race ./...
```
