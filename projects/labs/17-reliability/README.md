# Module 17 labs

Go programs on reliability, and one shell drill. Only `restorelab` needs Docker. Everything
listens on `127.0.0.1` with free ports, and nothing on your system is changed.

From `projects/labs/`:

| Command | Chapter | Time |
|---|---|---|
| `go run ./17-reliability/slilab` | 1: one month, eight definitions of "available" (simulation) | 2 s |
| `go run ./17-reliability/budgetlab` | 2: eight policies for an empty error budget (simulation) | 1 s |
| `go run ./17-reliability/fatelab [file]` | 3: what falls with what. Also reads a file of your own | 1 s |
| `go run ./17-reliability/graphlab` | 4: timeouts and retries over five layers | 5 s |
| `go run ./17-reliability/bulklab` | 5: a silent dependency, seven designs | 12 s |
| `go run ./17-reliability/breakerlab` | 5: three traps of a circuit breaker | 11 s |
| `go run ./17-reliability/healthlab` | 6: five health checks, two faults | 11 s |
| `go run ./17-reliability/cascadelab [-seed n]` | 7: one of ten servers dies (simulation) | 10 s |
| `./17-reliability/restorelab/run.sh` | 8: seven backups, seven checks (**needs Docker**) | 55 s |
| `go run ./17-reliability/drlab` | 9: how plans decay (simulation) | 1 s |
| `go run ./17-reliability/chaoslab` | 10: six experiments, before and after the repair | 30 s |
| `go run ./17-reliability/incidentlab -play` | 11: you're on call | as long as you like |
| `go run ./17-reliability/incidentlab` | 11: three strategies, 20,000 incidents each (simulation) | 1 s |
| `go run ./17-reliability/blackoutlab [-seed n]` | 14: the incident of the checkpoint, with repairs (simulation) | 10 s |

**Spoiler:** `blackoutlab` gives away the solution of the checkpoint. Look at it afterwards.

```bash
go vet ./17-reliability/...
go test -race ./17-reliability/...
```

## Notes

- `internal/fault` is a TCP proxy that can refuse, stay silent, delay, and slow down. Copy it
  into your own projects for the reliability pass.
- `internal/fleet` is the engine behind `cascadelab` and `blackoutlab`: instances with queues,
  health checks, restarts, an autoscaler, a database with a limit, and clients that retry. It
  runs on the simulator in `labs/internal/sim`. All settings are in `fleet.Config`.
- **The simulations rest on assumptions**: probabilities, durations, the behavior of people. They
  are constants at the top of each program. Replace them with yours. Trust the order of the rows
  more than the numbers.
- `healthlab` runs ten times and `graphlab` twenty times as fast as real life. `graphlab` converts
  its times back.
- The programs with real servers (`graphlab`, `bulklab`, `healthlab`, `chaoslab`) give slightly
  different numbers in each run. Close what else needs the processor.
- `restorelab` starts PostgreSQL 18.7 in a container without a port and without a volume, and
  the container is removed at the end. It runs with `fsync=off`, so its times are lower limits.
- The numbers in the chapters were measured on 2026-12-26 with Go 1.26.6 on Ubuntu 24.04 (Linux
  6.8.0-155), a Ryzen 7 5800U on mains power, with everything on one computer.
