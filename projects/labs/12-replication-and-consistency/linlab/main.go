// Command linlab checks recorded histories with Porcupine. It answers two questions that
// decide whether such a test is worth anything: how do you record an operation without an
// answer, and how long does the check take?
//
//	go run ./12-replication-and-consistency/linlab      # 18 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"backend-mastery/labs/12-replication-and-consistency/internal/register"

	"github.com/anishathalye/porcupine"
)

// record is one operation with more knowledge than a client has.
type record struct {
	write      bool
	value      int
	start, end float64
	effect     float64 // the moment at which the store did it, or -1: never
	answered   bool
	client     int
}

// simulate lets clients use a store with one copy. A share `silent` of the writes gets no
// answer. Half of those have happened, some of them only after the client gave up. A share
// `stale` of the reads returns the value before the current one, which is a bug.
func simulate(r *rand.Rand, clients, n int, silent, stale float64) []record {
	var all []record
	for c := range clients {
		now := r.Float64()
		for range n / clients {
			o := record{client: c, start: now, write: r.IntN(2) == 0, answered: true}
			o.end = now + 0.2 + r.ExpFloat64()
			o.effect = o.start + r.Float64()*(o.end-o.start)
			if o.write && r.Float64() < silent {
				o.answered = false
				o.end = o.start + 5 // the timeout of the client
				o.effect = -1
				if r.IntN(2) == 0 {
					o.effect = o.start + r.ExpFloat64()*4
				}
			}
			now = o.end + r.ExpFloat64()*0.3
			all = append(all, o)
		}
	}
	slices.SortFunc(all, func(a, b record) int {
		if a.effect < b.effect {
			return -1
		}
		return 1
	})
	value, previous := 0, 0
	for i := range all {
		switch o := &all[i]; {
		case o.write:
			o.value = i + 1
			if o.effect >= 0 {
				previous, value = value, o.value
			}
		case r.Float64() < stale:
			o.value = previous
		default:
			o.value = value
		}
	}
	return all
}

type recording int

const (
	leaveOut recording = iota
	doneAtTimeout
	openEnd
)

func (how recording) history(all []record) (ops []porcupine.Operation) {
	ns := func(t float64) int64 { return int64(t * 1e6) }
	for _, o := range all {
		switch {
		case !o.write:
			ops = append(ops, register.Read(o.client, 0, o.value, ns(o.start), ns(o.end)))
		case o.answered || how == doneAtTimeout:
			ops = append(ops, register.Write(o.client, 0, o.value, ns(o.start), ns(o.end)))
		case how == openEnd:
			ops = append(ops, register.Write(o.client, 0, o.value, ns(o.start), register.Never))
		}
	}
	return ops
}

func main() {
	const histories = 1000
	fmt.Printf("1. %d histories, 5 clients, 100 operations, 5%% of the writes get no answer\n", histories)
	fmt.Printf("%-44s %24s %24s\n", "writes without an answer are recorded as", "correct store: alarms", "1% old reads: alarms")
	for how, name := range []string{"not there", "done when the client gave up", "still running, forever"} {
		r := rand.New(rand.NewPCG(12, 4))
		wrong, found := 0, 0
		for range histories {
			if !porcupine.CheckOperations(register.Model, recording(how).history(simulate(r, 5, 100, 0.05, 0))) {
				wrong++
			}
			if !porcupine.CheckOperations(register.Model, recording(how).history(simulate(r, 5, 100, 0.05, 0.01))) {
				found++
			}
		}
		fmt.Printf("%-44s %23.1f%% %23.1f%%\n", name, 100*float64(wrong)/histories, 100*float64(found)/histories)
	}

	fmt.Println("\n2. time for one correct history of 1,000 operations on one key, median of 5 (at most 1 s)")
	for _, silent := range []float64{0, 0.05} {
		for _, clients := range []int{2, 5, 10, 15, 20} {
			fmt.Printf("%3d clients, %1.0f%% of the writes without an answer: %s\n", clients, silent*100, check(clients, silent))
		}
	}
}

func check(clients int, silent float64) string {
	r := rand.New(rand.NewPCG(12, 5))
	var times []time.Duration
	unknown := 0
	for range 5 {
		ops := openEnd.history(simulate(r, clients, 1000, silent, 0))
		start := time.Now()
		if porcupine.CheckOperationsTimeout(register.Model, ops, time.Second) == porcupine.Unknown {
			unknown++
		}
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	return fmt.Sprintf("%v, %d of 5 without a result", times[2].Round(100*time.Microsecond), unknown)
}
