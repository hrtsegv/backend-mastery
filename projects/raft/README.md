# raft — P3.2

Raft, built from the paper: elections with pre-vote, log replication, persistence with the
WAL from P2.2, snapshots, and linearizable reads with ReadIndex. `minikv` is the state
machine.

**Specification and build guide:** `docs/13-consensus-and-coordination/13-project-raft.md`

This directory contains the test bench, not the solution. You write `raft.go` and, as a
first test:

```go
package raft_test

import (
	"testing"

	"backend-mastery/raft"
	"backend-mastery/raft/raftsim"
)

func TestElections(t *testing.T)   { raftsim.Suite(t, "elections", 200, raft.New) }
func TestReplication(t *testing.T) { raftsim.Suite(t, "replication", 200, raft.New) }
// ... "crashes", "reads", "snapshots", "everything"
```

`raft.New` has the type `raftsim.New`. A failure names a seed. `raftsim.Run` repeats this
one run, with the last 40 events before the error.

```bash
go test ./raftsim                 # tests the test bench: 20 s
go test -race -short ./...
```

`raftsim` is tested with etcd's Raft library, which has to pass all levels, and with the
same library plus five errors, which have to be found. That adapter is in
`raftsim/raftsim_test.go`. Don't read it before your own version works: it shows how
somebody else has divided the problem.
