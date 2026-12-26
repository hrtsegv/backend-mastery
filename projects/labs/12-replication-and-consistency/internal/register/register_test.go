package register

import (
	"math/rand/v2"
	"testing"

	"backend-mastery/labs/12-replication-and-consistency/internal/history"

	"github.com/anishathalye/porcupine"
)

// Two checkers that were written independently have to agree.
func TestPorcupineAgreesWithTryingAllOrders(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	yes, no := 0, 0
	for range 20000 {
		var slow []history.Op
		var fast []porcupine.Operation
		written := 0
		for i := range 8 {
			start := int64(r.IntN(40) * 2) // even: starts, odd: ends, so that they never meet
			end := start + int64(r.IntN(10)*2) + 1
			o := history.Op{Proc: string(rune('A' + i)), Key: "x", Start: float64(start), End: float64(end)}
			if r.IntN(2) == 0 {
				written++
				o.Write, o.Value = true, written
				if r.IntN(5) == 0 {
					o.End, end = history.Unknown, Never
				}
				fast = append(fast, Write(i, 0, o.Value, start, end))
			} else {
				o.Value = r.IntN(written + 1)
				fast = append(fast, Read(i, 0, o.Value, start, end))
			}
			slow = append(slow, o)
		}
		want := history.Linearizable(slow)
		if got := porcupine.CheckOperations(Model, fast); got != want {
			t.Fatalf("porcupine says %v, all orders say %v:\n%s", got, want, history.Draw(slow))
		}
		if want {
			yes++
		} else {
			no++
		}
	}
	if min(yes, no) < 1000 {
		t.Errorf("one-sided test: %d linearizable, %d not", yes, no)
	}
}
