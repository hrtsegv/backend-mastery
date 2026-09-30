// Command flakerate measures how often two kinds of concurrency test fail by
// chance: a sleep-synchronized assertion (idle vs. a loaded machine), and a
// check-then-act race left to the scheduler vs. forced with a test seam.
//
//	go run ./05-go-concurrency/testlab/cmd/flakerate
package main

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/05-go-concurrency/testlab"
)

func main() {
	fmt.Println(`== "Inc(); time.Sleep(d); assert Value() == 1", 2,000 trials ==`)
	fmt.Println()
	for _, load := range []bool{false, true} {
		stop := make(chan struct{})
		if load { // a busy CI runner: 4x more runnable goroutines than Ps
			for range 4 * runtime.GOMAXPROCS(0) {
				go func() {
					for {
						select {
						case <-stop:
							return
						default:
						}
					}
				}()
			}
		}
		label := "idle machine  "
		if load {
			label = "loaded machine"
		}
		for _, d := range []time.Duration{50 * time.Microsecond, time.Millisecond, 10 * time.Millisecond} {
			fail := 0
			for range 2000 {
				c := testlab.NewCounter()
				c.Inc()
				time.Sleep(d)
				if c.Value() != 1 {
					fail++
				}
				c.Close()
			}
			fmt.Printf("  %s  sleep %-6v  failed %4d of 2000 (%.2f%%)\n", label, d, fail, 100*float64(fail)/2000)
		}
		close(stop)
	}
	fmt.Println()

	fmt.Println("== two concurrent WithdrawBuggy(80) on a balance of 100: how often overdrawn? ==")
	fmt.Println()
	const trials = 20_000
	natural := 0
	for range trials {
		a := testlab.NewAccount(100)
		var wg sync.WaitGroup
		wg.Go(func() { a.WithdrawBuggy(80) })
		wg.Go(func() { a.WithdrawBuggy(80) })
		wg.Wait()
		if a.Balance() < 0 {
			natural++
		}
	}
	fmt.Printf("  left to the scheduler:   %5d of %d (%.3f%%)\n", natural, trials, 100*float64(natural)/trials)

	forced := 0
	for range 1000 {
		a := testlab.NewAccount(100)
		var arrived atomic.Int32
		release := make(chan struct{})
		a.SetAfterCheckForTest(func() { // both goroutines pass the check before either acts
			if arrived.Add(1) == 2 {
				close(release)
			}
			<-release
		})
		var wg sync.WaitGroup
		wg.Go(func() { a.WithdrawBuggy(80) })
		wg.Go(func() { a.WithdrawBuggy(80) })
		wg.Wait()
		if a.Balance() < 0 {
			forced++
		}
	}
	fmt.Printf("  forced with a test seam: %5d of 1000 (%.1f%%)\n\n", forced, 100*float64(forced)/1000)
}
