# metricsdb — P4.1

A metrics database: agents that scrape your services, two stores with a log, compressed
blocks, merging and retention, and a program that answers questions in a small language.

**Specification and build guide:** `docs/22-advanced-projects/02-project-metrics-database.md`

This directory contains the test bench, not the solution. You write `metricsdb.go` with
`func Open(c dbtest.Config) (dbtest.DB, error)` and, as a first test:

```go
package metricsdb_test

import (
	"testing"

	"backend-mastery/metricsdb"
	"backend-mastery/metricsdb/dbtest"
)

func TestAppend(t *testing.T)  { dbtest.Suite(t, "append", 200, metricsdb.Open) }
func TestCrashes(t *testing.T) { dbtest.Suite(t, "crashes", 200, metricsdb.Open) }
// ... "blocks", "questions", "limits", "damage", "everything"
func TestTogether(t *testing.T) { dbtest.Together(t, metricsdb.Open) } // with -race
```

A failure names a seed. `dbtest.Run` repeats this one run.

| File | Contains |
|---|---|
| `dbtest/dbtest.go` | the interface that you implement. Part of the specification |
| `dbtest/truth.go` | the exact meaning of every question. Read it, but don't build like this |
| `dbtest/disk.go` | the file system: simulated, or a real directory with `dbtest.Dir` |
| `dbtest/pour.go` | the load generator for the load test |

```bash
go test ./dbtest                   # tests the test bench: 25 s
go test ./dbtest -seeds 1000       # looks longer for false alarms: 2 min
```

The bench is tested with a correct store, which has to pass all levels, and with 24 errors
planted in it, which have to be found. That store is in `dbtest/store_test.go`. **Don't read
it before your own passes:** it shows how somebody else has divided the problem.
