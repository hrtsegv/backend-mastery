# gateway — P4.2

An API gateway: it finds the service for a request, asks who the customer is, limits,
forwards, repeats what may be repeated, and gets new tables while it's running.

**Specification and build guide:** `docs/22-advanced-projects/07-project-api-gateway.md`

This directory contains the test bench, not the solution. You write `gateway.go` with
`func New(c gatetest.Config) (gatetest.Gateway, error)` and, as a first test:

```go
package gateway_test

import (
	"testing"

	"backend-mastery/gateway"
	"backend-mastery/gateway/gatetest"
)

func TestForward(t *testing.T) { gatetest.Suite(t, "forward", 100, gateway.New) }
func TestReaders(t *testing.T) { gatetest.Suite(t, "readers", 100, gateway.New) }
// ... "identity", "faults", "limits", "changes", "stopping", "everything"
```

A failure names a level and a seed. The seed fixes what customers and services do, but not
the order of two things at the same moment. If an error doesn't come back, use `-count 20`.

| File | Contains |
|---|---|
| `gatetest/gatetest.go` | the interface that you implement. Part of the specification |
| `gatetest/truth.go` | which table is wrong, and what a table says about a request. Part of the specification |
| `gatetest/judge.go` | everything that's checked. Look here if you don't understand a message |
| `gatetest/simple_test.go` | the gateway that most articles describe. It fails at every level |

```bash
go test ./gatetest                          # tests the test bench: 20 s
go test ./gatetest -run Levels -seeds 1000  # looks longer for false alarms: 3 min
```

The bench is tested with a correct gateway, which has to pass all levels, and with 34 errors
planted in it, which have to be found. That gateway is in `gatetest/gateway_test.go`. **Don't
read it before your own passes:** it shows how somebody else has divided the problem.
