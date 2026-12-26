# distcache — P2.5

Several cache nodes and a client that divides the keys between them: a ring with
virtual nodes, two copies per key, leases, a local tier for hot keys, versioned
membership, and a chaos test that kills a node under load. Uses `memcache` (P1.6)
for storage and `connpool` (P1.3) for connections. Milestones 8 to 10 belong to
Module 10 (`docs/10-scalability/06-consistent-hashing.md`).

**Specification and build guide:** `docs/09-caching/11-project-distributed-cache.md`

```bash
go test -race ./...
```
