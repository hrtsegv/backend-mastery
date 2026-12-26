# discovery — P2.6

A service registry that finds out by itself which instances are gone: heartbeats, two
failure detectors that can be exchanged, a watch API with versions, and a client that
balances requests and keeps working when the registry does not.

**Specification and build guide:** `docs/11-distributed-foundations/11-project-service-discovery.md`

```bash
go test -race ./...
```
