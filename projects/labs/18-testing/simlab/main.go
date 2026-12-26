// Command simlab runs a payment workflow in a simulated world and looks for seven planted
// errors, with five kinds of trouble. Then it checks what "reproducible" really means.
//
//	go run ./18-testing/simlab [-seeds 5000]        # 20 s
//	go run ./18-testing/simlab -bug askThenFail     # the shortest story of one error
//	go test ./18-testing/simlab -v                  # how reproducible is synctest?
package main

import (
	"flag"
	"fmt"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var kinds = []struct {
	name string
	f    func(seed uint64) faults
}{
	{"no faults", func(uint64) faults { return faults{} }},
	{"only crashes", func(uint64) faults { return faults{crashes: 60} }},
	{"as in real life", func(uint64) faults {
		return faults{loss: 0.002, slow: 0.002, crashes: 3600, pauses: 3600, outages: 3600}
	}},
	{"everything, strong", func(uint64) faults {
		return faults{loss: 0.1, slow: 0.1, crashes: 60, pauses: 60, outages: 100}
	}},
	{"swarm", swarm},
}

const orders = 20

// parallel calls f for the seeds 1 to n on all processors.
func parallel(n int, f func(seed uint64)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := next.Add(1); i <= int64(n); i = next.Add(1) {
				f(uint64(i))
			}
		})
	}
	wg.Wait()
}

func main() {
	seeds := flag.Int("seeds", 5000, "runs per error and kind of trouble")
	only := flag.String("bug", "", "tell the shortest story of this error")
	flag.Parse()
	debug.SetGCPercent(1000) // many short lives: it's faster to collect the garbage rarely
	if *only != "" {
		story(bug(slices.Index(bugNames, *only)))
		return
	}

	fmt.Printf("1. In how many of %d runs is the error found? (%d orders per run)\n\n%-20s", *seeds, orders, "")
	for _, n := range bugNames[1:] {
		fmt.Printf("%14s", n)
	}
	fmt.Printf("%14s\n", "none")
	start := time.Now()
	runs := 0
	var simulated atomic.Int64
	for _, k := range kinds {
		fmt.Printf("%-20s", k.name)
		for _, b := range []bug{freshKey, timeoutIsNo, cancelLate, lostShip, askThenFail, keyForgotten, slotLeak, none} {
			var bad atomic.Int64
			parallel(*seeds, func(seed uint64) {
				w := newWorld(seed, k.f(seed), b, orders)
				if w.run() != "" {
					bad.Add(1)
				}
				simulated.Add(int64(w.seconds))
			})
			runs += *seeds
			fmt.Printf("%14d", bad.Load())
		}
		fmt.Println()
	}
	real := time.Since(start).Seconds()
	fmt.Printf("\n%d runs = %.0f days of simulated time in %.1f s\n", runs, float64(simulated.Load())/86400, real)

	fmt.Println("\n2. Run every seed twice and compare the traces")
	for _, unfair := range []bool{false, true} {
		var differ atomic.Int64
		parallel(1000, func(seed uint64) {
			var h [2]uint64
			for i := range h {
				w := newWorld(seed, swarm(seed), none, orders)
				w.unfair, w.trace = unfair, true
				w.run()
				h[i] = w.hash
			}
			if h[0] != h[1] {
				differ.Add(1)
			}
		})
		name := "as written"
		if unfair {
			name = "with one loop over a Go map in it"
		}
		fmt.Printf("   %-36s%d of 1000 seeds give two different runs\n", name, differ.Load())
	}
}

// story looks for the run with the fewest events that shows the error, with a single order.
func story(b bug) {
	if b < 1 {
		fmt.Println("the errors are:", bugNames[1:])
		return
	}
	var mu sync.Mutex
	var best *world
	parallel(20_000, func(seed uint64) {
		w := newWorld(seed, swarm(seed), b, 1)
		w.trace = true
		if w.run() == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if best == nil || w.events < best.events || w.events == best.events && w.hash < best.hash {
			w2 := newWorld(seed, swarm(seed), b, 1)
			w2.keep = true
			w2.run()
			best = w2
		}
	})
	if best == nil {
		fmt.Println("not found")
		return
	}
	for _, l := range best.log {
		fmt.Println(l)
	}
	fmt.Println("→", best.problem)
}
