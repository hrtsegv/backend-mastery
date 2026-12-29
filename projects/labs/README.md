# labs

Runnable experiments referenced from the curriculum, one directory per module.
Each experiment is a small `main` package (or a `_test.go` with benchmarks)
that demonstrates a claim from a chapter. They are measurements, not
benchmarks: single runs with fixed iteration counts, meant to be read, run,
modified, and re-run.

Your numbers will differ from the ones printed in the chapters. That is the point.

## Module 01 (any OS)

```bash
go run ./01-foundations/ladder      # the latency ladder on your hardware
go run ./01-foundations/queuesim    # queueing delay vs. utilization
go run ./01-foundations/tail        # latency distributions and fan-out
go test ./01-foundations/labcheck -run '^$' -bench . -benchmem -count 6
go run -race ./01-foundations/racy  # needs a C compiler (Ubuntu: build-essential)
```

## Module 02 (Linux only)

The `02-operating-systems` programs carry a `//go:build linux` constraint and
read `/proc`, `/sys/fs/cgroup`, and Linux-only syscalls. Run them on Linux, in WSL2,
or in the lab container, which also has `strace`, `ss`, `vmstat`, `iostat`,
`pidstat`, `lsof`, and `taskset`:

```bash
docker build -t bem-lab linux                                  # once, from projects/labs

# From the repository root. The volumes keep Go's build and module caches
# between runs; --tmpfs gives the write-path experiment a memory filesystem.
docker run --rm -it --tmpfs /scratch \
  -v "$PWD/projects:/work" -v bem-gocache:/tmp/go-build -v bem-gomod:/go/pkg/mod \
  -w /work/labs bem-lab bash
```

Inside the container (each chapter names the flags it needs, for example
`--cpus=2`, `--memory=256m --memory-swap=256m`, `--pids-limit=64`,
`--sysctl net.core.somaxconn=8`, `--init`):

```bash
go run ./02-operating-systems/threads        # blocking syscalls pin OS threads
go run ./02-operating-systems/ctxswitch      # goroutine switch vs. thread switch
go run ./02-operating-systems/vmem           # reserve vs. touch vs. release
go run ./02-operating-systems/heapvsrss      # GOGC / GOMEMLIMIT vs. what the kernel sees
go run ./02-operating-systems/fds            # descriptor table, dup, EMFILE
go run ./02-operating-systems/fdleak         # a body leak exhausting descriptors
go run ./02-operating-systems/fdleak -rescue # what can still close a leaked connection, 9 s
go run ./02-operating-systems/c10k -n 5000   # netpoller vs. thread-per-connection
strace -c -f -o /tmp/st.txt ./httpsrv -n 1000  # after: go build -o httpsrv ./02-operating-systems/httpsrv
go run ./02-operating-systems/coldwarm       # page cache: cold vs. warm, mincore
go run ./02-operating-systems/writepath      # write vs. fdatasync vs. fsync vs. O_DIRECT vs. O_SYNC
go run ./02-operating-systems/atomicrename   # overwrite-in-place vs. rename
```

On Windows, mount the repository from the Windows side (`9p`) only for
building; do file-I/O experiments in `/tmp` (overlay) or `/scratch` (tmpfs)
inside the container, never on the mount — its semantics are not Linux's.

## Modules 03 to 06

Each program names its command, flags and requirements in the comment at the top of
its `main.go`, and the chapter that uses it shows the output. Module 03's `tc netem`
experiments need the container above with `--cap-add NET_ADMIN`. Two programs contain
data races on purpose: `04-go-runtime/memlab` and `05-go-concurrency/racelab`.

`04-go-runtime/loadlab` is the evidence of Module 04's checkpoint and shows its solutions, so run
it afterwards. It needs 2 GB of free memory and ten seconds per run.

Two programs belong to the grand checkpoints and **give their answers away**: open them only
when the checkpoint says so. Both need Linux and no container.

- `03-networking/grandlab` ([Stage 1](../../docs/03-networking/19-grand-checkpoint-stage-1.md)):
  the incident takes 70 s, `-one` 85 s. `grandlab/hour` calculates the story's timeline.
- `06-go-production/grandlab` ([Stage 2](../../docs/06-go-production/17-grand-checkpoint-stage-2.md)):
  60 s, and about 4 GiB of free memory, because the leak is real.

Their tests pass as they are. With `-impl flawed` (Stage 2 also has `-impl pr`) they fail on
purpose, for example `go test ./06-go-production/grandlab/flight -impl pr`.

## Modules 07 to 23

These have guides of their own, with setup, commands, running times and the recorded
environment:

- [07 Storage Engines](07-storage-engines/README.md): no server needed.
- [08 Databases](08-databases/README.md): PostgreSQL, PgBouncer and Cassandra in Docker.
- [09 Caching](09-caching/README.md): partly Redis, Memcached and PostgreSQL in Docker.
- [10 Scalability & Load](10-scalability/README.md): mostly simulations, no server needed.
- [11 Distributed Foundations](11-distributed-foundations/README.md): mostly simulations; one lab uses the PostgreSQL of Module 08.
- [12 Replication & Consistency](12-replication-and-consistency/README.md): mostly simulations; two labs use PostgreSQL with its replica.
- [13 Consensus & Coordination](13-consensus-and-coordination/README.md): mostly simulations and complete searches; three labs use etcd or PostgreSQL.
- [14 Messaging & Event-Driven Systems](14-messaging/README.md): mostly Kafka, NATS, RabbitMQ and PostgreSQL in Docker; four labs need no server.
- [15 Observability](15-observability/README.md): Prometheus, OpenTelemetry Collector, Jaeger and Grafana in Docker for three labs; the others need no server. `shoplab` is a small shop with four incidents to search for.
- [16 Performance Engineering](16-performance/README.md): one lab uses the PostgreSQL of Module 08; the others need no server. Run them one at a time and on mains power.
- [17 Reliability Engineering](17-reliability/README.md): simulations and small real services; one drill uses PostgreSQL in Docker. `internal/fault` is a proxy for your own chaos experiments.
- [18 Testing & Verification](18-testing/README.md): searches with planted errors; two labs use PostgreSQL in Docker. `internal/disk` (a disk that forgets) and `internal/sched` (a scheduler for tests) are for your own projects. Much of the code is wrong on purpose.
- [19 Security](19-security/README.md): each lab carries out its attacks itself, on this computer only; two use PostgreSQL in Docker. `reviewlab/bank.go` is flawed on purpose.
- [20 System Design](20-system-design/README.md): simulations, calculations and small engines (a time series store, a log store, a code for pieces, a search engine) for the case studies, a gateway as a real process, real bookings of a hotel (`roomlab`, data under CC BY 4.0), and an interviewer (`drill`); `blocklab` uses Redis, PostgreSQL and NATS in Docker. `eightlab` contains the solution to a part of the checkpoint, so run it afterwards.
- [21 Production Engineering](21-production-engineering/README.md): releases, schema changes and new passwords under load; five labs use PostgreSQL or a small Kubernetes in Docker, the others need no server. `k3slab` starts a privileged container; its guide says what that means for your computer. `wronglab` contains the solutions to two parts of the checkpoint.
- [22 Advanced Projects](22-advanced-projects/README.md): what the steps of a metrics database cost, all orders of moving data to the disk, what a question means, two stores with outages, broken connections and what may be repeated, the order of checks under attack, shapes of requests, what quiet customers cost, and for the capstone: a majority against a list, one `Sync` for many files, bookmarks that move back, a takeover, all orders of replication in a small world, the memory for repetitions, a reader of old data, rules for a new format, and relays that die or run twice. Only `relaylab -pg` needs Docker; `headlab`, `crowdlab` and `cachelab` need Linux, `headlab` and `epochlab` 4 GB of memory, `filelab`, `takeoverlab` and `cachelab` a real disk.
- [23 Expert Practice](23-expert-practice/README.md): which files of a repository change together, three
  flawed pull requests with proofs, a flawed design in all
  orders, a real job queue whose worker gets killed, an incident across four systems, and the pull
  request of the graduation

The simulator of Modules 10 to 14 and 17 is in `internal/sim`. `internal/pg` starts PostgreSQL for
Modules 18, 19 and 21.
