# replkv — P3.1

A key-value store on three nodes with one leader: three ways to confirm a write, four ways
to read, a failover, and a test bench that proves or disproves for each combination what
it guarantees.

**Specification and build guide:** `docs/12-replication-and-consistency/12-project-replicated-kv.md`

```bash
go test -race ./...
```
