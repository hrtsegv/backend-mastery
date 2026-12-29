# sluice — P4.3, the capstone

A distributed log: partitions on several brokers, replicated, with groups of consumers, a small
Raft group that decides who leads, and producers that may repeat what they've sent.

**Specification and build guide:** `docs/22-advanced-projects/12-project-sluice.md`

This directory contains the test bench, not the solution. You write a broker as a state machine,
with `func New(c sluicesim.Config) (sluicesim.Broker, error)`, and as a first test:

```go
package sluice_test

import (
	"testing"

	"backend-mastery/sluice"
	"backend-mastery/sluice/sluicesim"
)

func TestLog(t *testing.T) { sluicesim.Suite(t, "log", 200, sluice.New) }
// ... "consumers", "controller", "replication", "producers", "everything"
```

A failure names a seed. `sluicesim.Run` repeats this one run, with the last 60 events.

| File | Contains |
|---|---|
| `sluicesim/sluicesim.go` | the interface that you implement. Part of the specification |
| `sluicesim/disk.go` | the file system: simulated, or a real directory with `sluicesim.Dir` |
| `sluicesim/truth.go` | what must never happen. Read it when a message surprises you |
| `sluicesim/world.go`, `clients.go`, `finish.go` | the servers, the network, the trouble, producers and readers |

```bash
go test ./sluicesim                                    # tests the test bench: 40 s
go test ./sluicesim -run Reference -seeds 1000         # looks longer for false alarms: 3 min
go test ./sluicesim -run Rare -look 4000 -v            # two errors that it doesn't find: 80 s
```

The bench is tested with a correct broker, which has to pass all levels, and with 39 errors planted
in it, which have to be found. That broker is in `log_test.go`, `cluster_test.go` and
`broker_test.go`. **Don't read them before your own passes:** they show how somebody else has
divided the problem. `simple_test.go` is a naive broker that fails at every level, and no spoiler.
