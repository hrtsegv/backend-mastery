# memcache — P1.6

A bounded in-process cache: sharded, limited in bytes, LRU and TinyLFU, TTLs with
jitter, single-flight loading, old values while refreshing, and negative caching.
A load that began before a `Delete` or a `Set` never stores its result.

**Specification and build guide:** `docs/09-caching/10-project-in-memory-cache.md`

```bash
go test -race -count=20 -cpu=1,4,16 ./...
```
