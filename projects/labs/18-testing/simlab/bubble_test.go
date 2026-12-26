package main

import (
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Three goroutines in a bubble share a random generator with a fixed seed. The clock is
// simulated, so nothing depends on the speed of the computer. Is the run always the same?
func bubble(t *testing.T, seed uint64, sameTime bool) (trace string) {
	synctest.Test(t, func(t *testing.T) {
		rnd := rand.New(rand.NewPCG(seed, 1))
		var mu sync.Mutex // no data race, and still another order each time
		events := make(chan string)
		for id := range 3 {
			offset := time.Duration(0)
			if !sameTime {
				offset = time.Duration(id+1) * time.Microsecond // nobody wakes up together
			}
			go func() {
				time.Sleep(offset)
				for range 5 {
					time.Sleep(10 * time.Millisecond)
					mu.Lock()
					n := rnd.IntN(100)
					mu.Unlock()
					events <- fmt.Sprint(id, ":", n, " ")
				}
			}()
		}
		for range 15 {
			trace += <-events
		}
	})
	return trace
}

func TestIsABubbleReproducible(t *testing.T) {
	for _, same := range []bool{true, false} {
		traces := map[string]int{}
		for range 1000 {
			traces[bubble(t, 1, same)]++
		}
		what := "timers at the same time"
		if !same {
			what = "timers at different times"
		}
		t.Logf("%-28s 1000 runs with one seed: %d different traces", what, len(traces))
		if !same && len(traces) != 1 {
			t.Error("only one goroutine is awake at a time, so there should be one trace")
		}
	}
}
