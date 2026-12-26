# Module 10 labs

Go programs on queues, capacity, partitioning, hashing, load balancing, limits and
metastable failures. Nearly all are simulations in virtual time: they need no server
and give the same numbers on every machine.

From `projects/labs/`:

| Command | Chapter | Kind | Time |
|---|---|---|---|
| `go run ./10-scalability/kneelab` | 1: load, variance, servers, pooling | simulation | 10 s |
| `go run ./10-scalability/planlab` | 2: capacity plan, autoscaler, cost of a day | calculation, simulation | 1 s |
| `go run ./10-scalability/demandlab` | 3: a bottleneck that the average hides | simulation | 5 s |
| `go run ./10-scalability/usllab` | 3: contention and coherence | **measurement** | 40 s |
| `go run ./10-scalability/fanlab` | 4: 10,000 watchers, directly and through relays | **measurement**, Linux | 25–40 s |
| `go run ./10-scalability/partlab` | 5: hot keys, splits, indexes, shuffle sharding | calculation | 5 s |
| `go run ./10-scalability/hashlab` | 6: seven ways to find a node | calculation, lookup times **measured** | 10 s |
| `go run ./10-scalability/joinlab` | 6: a sixth node, and two member lists | simulation | 2 s |
| `go run ./10-scalability/balancelab` | 7: five algorithms | simulation | 7 s |
| `go run ./10-scalability/pressurelab` | 8: queue length, bulkhead, credits | simulation | 1 s |
| `go run ./10-scalability/creditlab` | 8: bytes that a sender can hand over | **measurement** | 3 s |
| `go run ./10-scalability/limitlab` | 9: one limit for 50 instances | simulation | 1 s |
| `go run ./10-scalability/limitlab -redis <address>` | 9: `gcra.lua` on a real Redis | **measurement** | 10 s |
| `go run ./10-scalability/shedlab` | 10: queue orders, priorities, adaptive limits | simulation | 1 s |
| `go run ./10-scalability/metalab` | 11: failures that sustain themselves | simulation | 8 s |

```bash
go vet ./10-scalability/...
go test ./internal/sim/            # checks the simulator against Erlang C
```

The Redis of [Module 09](../09-caching/README.md) is good enough for `limitlab`:

```bash
(cd 09-caching && docker compose up -d --wait redis)
go run ./10-scalability/limitlab -redis 127.0.0.1:56379
(cd 09-caching && docker compose down)
```

It deletes and writes the key `limitlab:customer-17` and nothing else.

## How the simulations work

`../internal/sim` is a discrete-event simulator of about 200 lines. It keeps a list of
future events, takes the earliest one, sets the clock to its time, and runs it. Nothing
sleeps, so an hour of virtual time takes a second. `Arrivals` produces random requests
at a rate that may change over time, and `Station` is a group of workers with one queue.
Read it first if you want to change a lab, and write your own experiments with it.

Every run uses fixed seeds. To see how much of a result is chance, change the seed.

## Notes

- `usllab` uses all cores. Close other programs.
- `fanlab` starts processes of its own and opens 10,000 connections over loopback, so
  `ulimit -n` must be above 20,000. Its ports begin at 27100, below the range for
  outgoing connections (32768 and up). With a port from that range, a client that keeps
  dialing while the server is down can be connected to itself, and occupies the port.
- `fanlab` measures how long all watchers need to come back after a restart. The result
  has two typical values, 2 to 3 s and 15 s. Chapter 4 explains the second one.

## Recorded environment

2026-12-25: Go 1.26.6, grpc-go 1.84.0, go-redis 9.24.1, Redis 8.12.2 in Docker, Ubuntu
24.04, Linux 6.8.0-155, Ryzen 7 5800U (8 cores, 16 threads), **on battery**. Repeated
runs of the measurements differed by up to a factor of two in absolute speed. Compare
lines of one run only.
