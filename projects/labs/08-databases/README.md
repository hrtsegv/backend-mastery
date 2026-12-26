# Module 08 labs

A real PostgreSQL 18.7 primary, a streaming replica and PgBouncer in Docker, plus
SQL scripts, shell drills and Go programs that use them. Chapter 14 adds an
optional Cassandra 5.0 node.

## Start and stop

From this directory:

```bash
docker compose up -d --build --wait primary replica pgbouncer   # first start clones the replica
docker compose exec primary psql -U postgres -d lab             # a psql prompt
docker compose down                                             # stop, keep the data
docker compose down -v                                          # stop and delete the data
```

| Service | Address | Notes |
|---|---|---|
| `primary` | `127.0.0.1:55432` | user `postgres`, password `lab`, database `lab` |
| `replica` | `127.0.0.1:55433` | asynchronous, uses the slot `replica1` |
| `pgbouncer` | `127.0.0.1:56432` | database `lab`: transaction mode; `lab_session`: session mode |
| `cassandra` | not published | profile `nosql`, needs about 2 GB of memory |

The ports listen on localhost only, and the password is not a secret. Do not
reuse this configuration for anything but experiments.

## SQL scripts

```bash
docker compose exec -T primary psql -U postgres -d lab -X -f /sql/02-layout.sql
```

| Script | Chapter | Time |
|---|---|---|
| `02-layout.sql` | Padding, versions in a page, HOT and fillfactor, TOAST | 15 s |
| `03-indexes.sql` | Index types, column order, index-only scans, cost of writes | 65 s |
| `03b-skipscan.sql` | Skip scan in PostgreSQL 18, conditions that hide an index | 5 s |
| `04-planner.sql` | Cost by hand, joins, old statistics, generic plans, the `LIMIT` trap | 40 s |
| `05-mvcc.sql` | Versions, `VACUUM`, freezing | 3 s |
| `08-wal.sql` | Full-page images after a checkpoint | 6 s |
| `11-schema.sql` | Keys, constraints, JSONB updates. Two errors are intended | 65 s |
| `12-partitions.sql` | Pruning, dropping, planning time. One error is intended | 65 s |
| `13-ops.sql` | Locks and duration of schema changes. One error is intended | 30 s |

Each script creates its own schema and drops it at the end.

## Shell drills

| Script | What it does | Time |
|---|---|---|
| `commit.sh` | Commits per second at each durability level (Chapters 8 and 9) | 60 s |
| `crash.sh on\|off` | Kills the primary with `SIGKILL` and counts lost commits | 10 s |
| `pitr.sh` | Restores to a point in time, in a temporary cluster | 7 s |
| `replication.sh` | Replay conflict, slot that keeps WAL, logical replication | 40 s |
| `failover.sh` | Lost writes and split brain, then rebuilds the replica | 10 s |
| `pool.sh` | Throughput by connection count, memory, PgBouncer | 70 s |
| `cassandra.sh` | Partition keys, timestamps, tombstones (start the profile first) | 80 s |

`crash.sh` and `failover.sh` stop or replace *this lab's* containers only.
`failover.sh` deletes and recreates the replica's volume.

## Go programs

From `projects/labs/`:

```bash
go run ./08-databases/querypath     # where the time of a query goes; batched reads and writes
go run ./08-databases/bloatlab      # a table under an old snapshot, 50 s
go run ./08-databases/isolab        # five anomalies at four levels, then contention
go run ./08-databases/locklab       # lock queue behind ALTER TABLE, deadlock
go run ./08-databases/queuelab      # FOR UPDATE against SKIP LOCKED
go run ./08-databases/replicalab    # stale reads, waiting for an LSN
go run ./08-databases/connlab       # cost of connecting, what transaction mode breaks
go run ./08-databases/shardlab      # resharding arithmetic, needs no database
go vet ./08-databases/...
go test -race ./08-databases/...    # tests shardlab only
```

Override the addresses with `PGLAB_PRIMARY`, `PGLAB_REPLICA` and
`PGLAB_PGBOUNCER`. The programs create and drop their own tables. `isolab`
contains transactions that are wrong on purpose. Those are the experiment.

## Recorded environment

2026-12-25: Go 1.26.6, pgx 5.13.0, PostgreSQL 18.7, PgBouncer 1.26.2, Cassandra
5.0, Docker on Ubuntu 24.04, Linux 6.8.0-155, Ryzen 7 5800U (16 threads), ext4 on
a WDC PC SN530. PostgreSQL uses its default memory settings (128 MB of shared
buffers).

- Go programs connect over TCP through Docker's port forwarding, which adds to
  every round trip. `pgbench` in the shell scripts uses a Unix socket inside the
  container.
- Primary and replica share one CPU and one SSD, and have no real network between
  them. Orders of magnitude and rankings carry over to other systems. Absolute
  numbers do not.
- The laptop ran mostly on battery. The module's landing page compares the main
  results with a second series on mains power: faster, some different factors, and
  the same conclusions.
- Run one measurement at a time.
