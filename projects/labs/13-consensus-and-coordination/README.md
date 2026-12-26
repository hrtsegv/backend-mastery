# Module 13 labs

Go programs on agreement: how it fails, what Paxos and Raft do about it, and what locks,
transactions and schedulers can build on it. Eleven are simulations, calculations or
complete searches and give the same results on every machine. Three use a real etcd
cluster or PostgreSQL.

From `projects/labs/`:

| Command | Chapter | Kind | Time |
|---|---|---|---|
| `go run ./13-consensus-and-coordination/decidelab` | 1: eight ways to agree, all of them wrong or stuck | all orders | 8 s |
| `go run ./13-consensus-and-coordination/paxoslab` | 2: Paxos without one of its rules; duels of proposers | all orders, simulation | 8 s |
| `go run ./13-consensus-and-coordination/raftlab` | 3: messages, outages and throughput of a Raft cluster | simulation with etcd's library | 10 s |
| `go run ./13-consensus-and-coordination/safetylab` | 4: Raft without one of its rules | all orders, random runs | 20 s |
| `go run ./13-consensus-and-coordination/memberlab` | 5: majorities that don't overlap; how long a new server needs | all orders, calculation | 20 s |
| `go run ./13-consensus-and-coordination/readlab` | 6: six ways to read from a Raft cluster | simulation with etcd's library | 13 s |
| `go run ./13-consensus-and-coordination/etcdlab` | 7: costs, limits and failures of three servers | **etcd**, measured | 90 s |
| `go run ./13-consensus-and-coordination/preparelab` | 8: a coordinator dies between two databases | **PostgreSQL**, measured | 5 s |
| `go run ./13-consensus-and-coordination/commitlab` | 8: Percolator without one of its rules; latency of five designs | all orders, calculation | 1 s |
| `go run ./13-consensus-and-coordination/sagalab` | 9: an orchestrator without one of its protections; which step first | all orders, calculation | 1 s |
| `go run ./13-consensus-and-coordination/redlocklab` | 10: Redlock and a lock service with consensus, in trouble | simulation | 11 s |
| `go run ./13-consensus-and-coordination/locklab` | 10: a holder that stands still; 100 clients want one lock | **etcd**, measured | 9 s |
| `go run ./13-consensus-and-coordination/ownerlab` | 11: who owns a shard; a cron job and its failover | simulation, table | 13 s |
| `go run ./13-consensus-and-coordination/effectlab` | 12: sessions in a replicated state machine; an effect outside of it | simulation, table | 1 s |

```bash
go vet ./13-consensus-and-coordination/...
go test -race ./13-consensus-and-coordination/...   # the model of Raft, with and without each rule
```

The three labs with real servers use this directory's `compose.yaml`: etcd on ports 52379
to 52381 and PostgreSQL on 55434, only reachable from this computer.

```bash
(cd 13-consensus-and-coordination && docker compose up -d --wait)
go run ./13-consensus-and-coordination/etcdlab
go run ./13-consensus-and-coordination/preparelab
go run ./13-consensus-and-coordination/locklab
(cd 13-consensus-and-coordination && docker compose down -v)
```

`etcdlab` kills and starts containers of this compose project, `preparelab` restarts its
PostgreSQL. If you stop `etcdlab` with Ctrl-C, some may be missing afterwards: run
`docker compose up -d --wait` again.

## Notes

- `internal/explore` tries all orders of events of a small protocol and prints the shortest
  one that goes wrong. `internal/raftmodel` describes Raft for it, with a switch for every
  rule. "Nothing found" holds for the size of the model, for example three servers, three
  terms and three entries. It isn't a proof.
- `internal/cluster` runs etcd's Raft library in virtual time. It replaces
  `crypto/rand.Reader`, because the library takes its random election timeouts from there.
  So a process can only simulate one cluster at a time, and shouldn't do anything else.
- `sagalab` has exactly one refusal and one crash per run, `redlocklab` one kind of trouble
  at a time. Real systems have several at once.

## Recorded environment

2026-12-26: Go 1.26.6, etcd 3.7.5 with its client 3.7.5, etcd-io/raft 3.7.0, pgx 5.13.0,
PostgreSQL 18.7, all servers in Docker on one machine: Ubuntu 24.04, Linux 6.8.0-155,
Ryzen 7 5800U (8 cores, 16 threads), one NVMe disk, **on battery**.
