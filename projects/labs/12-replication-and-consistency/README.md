# Module 12 labs

Go programs on copies: what they buy, what a failover loses, what readers can see, and how
to check it. Twelve are simulations, calculations or complete searches and give the same
results on every machine (only the times in `linlab` differ). Two use a real PostgreSQL
with a replica.

From `projects/labs/`:

| Command | Chapter | Kind | Time |
|---|---|---|---|
| `go run ./12-replication-and-consistency/copieslab` | 1: throughput, availability, durability of copies | calculation | 1 s |
| `go run ./12-replication-and-consistency/failoverlab` | 2: 2,000 failovers, four ways to confirm a write | simulation | 5 s |
| `go run ./12-replication-and-consistency/sessionlab` | 3: five ways to choose a replica | simulation | 1 s |
| `go run ./12-replication-and-consistency/modellab` | 4: which model allows which history | all orders | 1 s |
| `go run ./12-replication-and-consistency/linlab` | 5: Porcupine, unknown outcomes, the cost of a check | simulation, times **measured** | 18 s |
| `go run ./12-replication-and-consistency/jepsenlab` | 5: a small Jepsen test | **PostgreSQL** and replica | 45 s |
| `go run ./12-replication-and-consistency/txnlab` | 6: serializable, linearizable, both, neither | all orders | 1 s |
| `go run ./12-replication-and-consistency/forklab` | 6: primary and replica disagree; a canceled commit | **PostgreSQL** and replica | 3 s |
| `go run ./12-replication-and-consistency/quorumlab` | 7: W and R, impossible histories, sloppy quorums | simulation | 5 s |
| `go run ./12-replication-and-consistency/merklelab` | 7: a million records, compared with hash trees | calculation | 2 s |
| `go run ./12-replication-and-consistency/crdtlab` | 8: a counter and a cart, merged in several ways | simulation | 3 s |
| `go run ./12-replication-and-consistency/electlab` | 9: a lock service that fails over; who may take over | all orders, simulation | 1 s |
| `go run ./12-replication-and-consistency/geolab` | 10: seven designs with published round trips | calculation | 1 s |
| `go run ./12-replication-and-consistency/stocklab` | 11: 1,000 tickets, 1,300 buyers, four ways to sell | simulation | 1 s |

```bash
go vet ./12-replication-and-consistency/...
go test -race ./12-replication-and-consistency/...   # models, merge laws, two checkers compared
```

The PostgreSQL labs use the containers of [Module 08](../08-databases/README.md):

```bash
(cd 08-databases && docker compose up -d --wait primary replica)
go run ./12-replication-and-consistency/jepsenlab
go run ./12-replication-and-consistency/forklab
(cd 08-databases && docker compose down)
```

If the replica was off while other labs were running, both first wait until it has caught
up. That can take a minute. They change `synchronous_standby_names` on the primary and reset
it at the end, also after an error or Ctrl-C. Only after a `kill -9`, the setting is still
there, and then commits hang:

```bash
docker exec bem-pg-primary-1 psql -U postgres -d lab -c "SET synchronous_commit = local" \
  -c "ALTER SYSTEM RESET synchronous_standby_names" -c "SELECT pg_reload_conf()"
```

## Notes

- `internal/history` describes histories, tries all orders for four models, and draws them.
  `internal/register` is the model for [Porcupine](https://github.com/anishathalye/porcupine).
  A test compares the two on 20,000 random histories.
- The last line of `jepsenlab` (reads from both servers) is wrong by design, but a run
  rarely shows it: in the three recorded runs, it was one row of 750. `forklab` shows the
  same effect without luck.
- `geolab` contains medians that Microsoft published for Azure on 30 July 2026.

## Recorded environment

2026-12-25: Go 1.26.6, Porcupine 1.3.1, pgx 5.13.0, PostgreSQL 18.7 in Docker, Ubuntu
24.04, Linux 6.8.0-155, Ryzen 7 5800U (8 cores, 16 threads), **on battery**. Only the times
in `linlab` and `jepsenlab` depend on the machine.
