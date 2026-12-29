# Module 09 labs

Go programs and shell drills on hit ratios, invalidation, eviction, stampedes, cold
starts and Redis. Some only calculate. The others use a real Redis 8.12.2, Memcached
1.6.47 and PostgreSQL 18.7 in Docker.

## Start and stop

From this directory:

```bash
docker compose up -d --wait     # Redis, Memcached, PostgreSQL
eval "$(./addr.sh)"             # connect to the containers directly (Linux)
docker compose down -v          # stop and delete everything
```

| Service | Address | Notes |
|---|---|---|
| `redis` | `127.0.0.1:56379` | no persistence |
| `memcached` | `127.0.0.1:51211` | 1 GB, 4 threads |
| `db` | `127.0.0.1:55439` | user `postgres`, password `lab`, database `lab` |

Without `addr.sh`, the programs use the published ports. Docker's proxy then adds
100 µs and more to each call, which is more than most of the effects measured here.

The programs call `FLUSHALL` and drop their own tables. **Point them only at these
containers**, and run one at a time. The ports listen on localhost only, and the
password is not a secret.

## Go programs

From `projects/labs/`:

| Command | Chapter | Server | Time |
|---|---|---|---|
| `go run ./09-caching/mrclab` | 1: reuse distance, miss-ratio curves | no | 15 s |
| `go run ./09-caching/tierlab` | 2: the same value in each tier | yes | 25 s |
| `go run ./09-caching/strategylab` | 3: five strategies, lost writes | yes | 15–30 s |
| `go run ./09-caching/racelab` | 4: the race and six protocols | yes | 65 s |
| `go run ./09-caching/evictlab` | 5: policies on synthetic workloads | no | 25 s |
| `go run ./09-caching/evictlab -traces <dir>` | 5: on recorded traces | no | 15 s |
| `go run ./09-caching/memlab` | 5: bytes per entry, garbage collection | yes | 15 s |
| `go run ./09-caching/stampedelab` | 6: one key that expires, many keys that expire | yes | 35 s |
| `go run ./09-caching/hotkeylab` | 6: hot keys in a cluster | no | 5 s |
| `go run ./09-caching/coldlab` | 7: a model of a cold start | no | 2 s |
| `go run ./09-caching/redislab` | 8: slow commands and their victims | yes | 20 s |
| `go run ./09-caching/worthlab` | 2 and 9: hit ratio from rate and TTL | no | 1 s |

```bash
go vet ./09-caching/...
go test -race ./09-caching/...     # tests the eviction policies
```

## Shell drills

| Script | What it does | Time |
|---|---|---|
| `traces.sh <dir>` | Downloads five recorded traces (1 MB, 43 MB unpacked) from the Caffeine project | 5 s |
| `throughput.sh` | `GET` per second for Redis, with I/O threads and pipelining, and PostgreSQL | 45 s |
| `redis.sh` | `SIGKILL` under three persistence settings, eviction, client tracking | 30 s |
| `cluster.sh` | Slots, redirects, and a failover in a six-node cluster | 15 s |

`redis.sh` and `cluster.sh` create containers of their own and remove them at the end.
The cluster has no network, so its unauthenticated cluster port is not reachable.

## Recorded environment

2026-12-25: Go 1.26.6, go-redis 9.24.1, otter 2.4.0, pgx 5.13.0, Redis 8.12.2,
Memcached 1.6.47, PostgreSQL 18.7, Docker on Ubuntu 24.04, Linux 6.8.0-155, Ryzen 7
5800U (16 threads).

- The laptop ran on mains power. An earlier series on battery took about twice as
  long, and whole runs differed by a factor of two. `tierlab` and `strategylab`
  therefore measure their alternatives in turns. Compare lines of one run only.
- This laptop pauses all programs for about 23 ms every 7 to 8 seconds. Medians do not
  notice it, but the slowest value of a run does. `redislab` has a control column for
  that. If the control is high, repeat the run.
- All servers share the machine with the clients, so there is no real network.
- `coldlab`, `hotkeylab`, `mrclab`, `worthlab` and the second part of `stampedelab`
  calculate with fixed seeds and give the same numbers everywhere. `coldlab` is a
  model of a database, not a measurement.
- In `strategylab` and `racelab`, the order of events is random. The counts change a
  little from run to run, and the ranking does not. One exception: "write DB, then set the
  new value" in `racelab` gave 8 to 13% when a `SET` took 0.4 ms, and 28 to 30% when it
  took 2 ms (2026-12-30, on battery). The lab prints this time.
