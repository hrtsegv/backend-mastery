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
| `sluicereal/` | the second bench, for phases 6 to 9: it starts your `sluiced` as real processes (Linux only) |

```bash
go test ./sluicesim                                    # tests the test bench: 80 s
go test -race -timeout 30m ./sluicesim                 # the same with the race detector: 11 min
go test ./sluicesim -run Reference -seeds 1000         # looks longer for false alarms: 3 min
go test ./sluicesim -run Rare -look 4000 -v            # two errors that it doesn't find: 80 s
```

`sluicereal` needs two functions from you, one that starts a broker and one that connects a client.
Then it makes load, measures, kills, cuts connections, takes the power away, and compares in the end
what everybody was told with what's still there. Try it with the reference broker first:

```bash
go test ./sluicesim -run TestRealLoad -real -parts 100 -inflight 5 -stats   # phase 6
go test ./sluicesim -run TestRealChaos -real -v -secs 15                    # phase 7
go test ./sluicesim -run TestRealStrangers -real -v                         # phase 8
go test ./sluicesim -run TestRealRestart -real -v                           # phase 8
go test ./sluicesim -run TestRealRollback -real -v                          # phase 8: it has to fail
```

`-fast "journal,balance"` switches improvements on, `-fast all` all of them, and `-broken "name"`
plants an error. The files of the brokers are in `$TMPDIR`. It has to be on a real disk: on a
`tmpfs`, `Sync` costs nothing.

The simulation is tested with a correct broker, which has to pass all levels, and with 39 errors planted
in it, which have to be found. That broker is in `log_test.go`, `cluster_test.go`,
`broker_test.go`, `journal_test.go`, `server_test.go` and `identity_test.go`. **Don't read them
before your own passes:** they show how somebody else has divided the problem. `simple_test.go` is a naive broker that fails at every level, and no spoiler.
