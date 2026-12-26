# Module 16 labs

Go programs on performance. One needs PostgreSQL, and the others nothing but Go. Most of them
start a second process of their own as a server, so that the load generator and the measured
program don't share a scheduler and a garbage collector.

From `projects/labs/`:

| Command | Chapter | Time |
|---|---|---|
| `go run ./16-performance/sharelab` | 1: four parts of a request become 40% faster | 60 s |
| `go run ./16-performance/loadlab` | 2: load tests that miss a stop of one second; test data | 45 s |
| `go run ./16-performance/loadlab -serve-stall :18080` | 2: only the server with the fault, to check your own load tool | until Ctrl+C |
| `go run ./16-performance/taillab` | 3: fan-out, hedging, retries, load balancing (simulation) | 15 s |
| `go run ./16-performance/proflab` | 4: how exact a CPU profile is, and who pays for garbage | 35 s |
| `go test ./16-performance/pgolab -run '^$' -bench .` | 4: PGO. All four commands are in `eval.go` | 5 s |
| `go run ./16-performance/alloclab` | 5: allocations, `GOGC`, `GOMEMLIMIT`, pools | 50 s |
| `go run ./16-performance/mixlab` | 6: long calculations next to short requests; portions | 50 s |
| `go test ./16-performance/localitylab -run '^$' -bench .` | 7: memory layout | 10 s |
| `GOEXPERIMENT=simd go test ./16-performance/localitylab -run '^$' -bench Sum` | 7: with SIMD (amd64 only) | 10 s |
| `go run ./16-performance/copylab` | 8: sending files, compressing answers (Linux only) | 15 s |
| `go run ./16-performance/rttlab` | 9: a database at four distances (**needs PostgreSQL**) | 30 s |
| `go run ./16-performance/gatelab` | 10: how often a rule for regressions is wrong | 40 s |
| `go test ./16-performance/catalog -run '^$' -bench . -benchmem` | 11: the catalog | 60 s |
| `go run ./16-performance/rulelab` | 13: the incident of the checkpoint, with repairs | 55 s |

**Spoiler:** `rulelab` gives away the solution of the checkpoint. Look at it afterwards.

For `rttlab`:

```bash
cd 08-databases && docker compose up -d --wait primary && cd ..
go run ./16-performance/rttlab
cd 08-databases && docker compose down -v      # deletes the data
```

```bash
go vet ./16-performance/...
go test ./16-performance/...
```

## Before you trust a number

- **Run one lab at a time**, and close what else needs the processor. The labs use all cores.
- **Use mains power.** On battery, many laptops change their clock during a run. On the computer
  of the author, a load on four cores runs at half speed for eight seconds, and then twice as
  fast, without any change to the program. The labs print a warning if they notice (Linux only).
  `go test -bench` doesn't.
- **Compare rows, not computers.** The ratios should be similar on yours, and the absolute times won't be.

## Notes

- `internal/load` contains the load generators. The important line is in `Open`: the time is
  measured from the moment at which a request *should* have started.
- `load.Burn(d)` does as much work as fits into `d` on an idle core. The parent process measures
  this once and passes it on to its servers, so that all rows do the same work.
- Hardware counters (Chapter 7) need Linux and `docker run --cap-add PERFMON` with the image
  from `linux/Dockerfile`. Nothing has to be changed on your own system. If you built the image
  before Module 16, build it again: `perf` is new in it.
- `proflab` and `copylab` write temporary files and delete them again.
- The numbers in the chapters were measured on 2026-12-26 with Go 1.26.6 on Ubuntu 24.04 (Linux
  6.8.0-155), a Ryzen 7 5800U on mains power, with everything on one computer.
