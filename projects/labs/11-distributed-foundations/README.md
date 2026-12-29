# Module 11 labs

Go programs on unknown outcomes, failure detection, clocks, logical time, delivery,
retries, membership, split brain, CAP and end-to-end checks. Most are simulations in
virtual time or complete enumerations: they need no server and give the same numbers on
every machine.

From `projects/labs/`:

| Command | Chapter | Kind | Time |
|---|---|---|---|
| `go run ./11-distributed-foundations/unknownlab` | 1: six failures, three errors, and what a repetition hides | **real connections** | 10 s |
| `go run ./11-distributed-foundations/detectlab` | 2 and 7: timeouts and phi in four environments | simulation | 3 s |
| `go run ./11-distributed-foundations/clocklab` | 3: this machine's clock, wrong order, HLC, commit wait | part 1 **measured**, Linux | 1 s |
| `go run ./11-distributed-foundations/orderlab` | 4: Lamport, vectors, several versions of a value | simulation | 2 s |
| `go run ./11-distributed-foundations/oncelab` | 5: every crash point, every overlap, how long to remember | enumeration | 1 s |
| `go run ./11-distributed-foundations/keylab` | 5: four idempotency keys, and a slow provider | **PostgreSQL** | 7 s |
| `go run ./11-distributed-foundations/retrylab` | 6: what users are told, and what the bank did | simulation | 2 s |
| `go run ./11-distributed-foundations/swimlab` | 7: SWIM with a server that is only slow | simulation | 2 s |
| `go run ./11-distributed-foundations/splitlab` | 8: six broken networks, three ways to choose a leader | simulation | 1 s |
| `go run ./11-distributed-foundations/caplab` | 9: refuse, or answer with what is there | simulation | 1 s |
| `go run ./11-distributed-foundations/e2elab` | 10: damage that every hop declares correct | simulation | 2 s |

```bash
go vet ./11-distributed-foundations/...
go test -race ./11-distributed-foundations/...   # vectors, HLC, a refused repetition
```

`keylab` uses the PostgreSQL of [Module 08](../08-databases/README.md). It creates the
schema `keylab` and drops it at the end:

```bash
(cd 08-databases && docker compose up -d --wait primary)
go run ./11-distributed-foundations/keylab
(cd 08-databases && docker compose down)
```

## Notes

- The simulations use `internal/sim`, which the [Module 10 guide](../10-scalability/README.md)
  explains.
- `keylab` contains two flawed implementations on purpose. They are marked.
- `clocklab` only reads the state of the clock. No lab changes the time of your machine,
  and you shouldn't either: databases, certificates and `make` depend on it.
- In `swimlab`, one server gets the CPU only for moments. When a real process wakes up, its
  timers have expired and the answers are still waiting in the socket, so timers run first.

## Recorded environment

2026-12-25: Go 1.26.6, pgx 5.13.0, PostgreSQL 18.7 in Docker, Ubuntu 24.04, Linux
6.8.0-155, Ryzen 7 5800U (8 cores, 16 threads), **on battery**. Only the times in `keylab`
depend on the machine.
