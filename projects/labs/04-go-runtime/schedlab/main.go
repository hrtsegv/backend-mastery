// schedlab makes scheduler behaviour visible: how a latency-sensitive
// goroutine fares against CPU-bound ones, what asynchronous preemption buys,
// and what a blocking syscall does to thread count.
//
//	go run ./04-go-runtime/schedlab
//	GOMAXPROCS=2 go run ./04-go-runtime/schedlab
//	GODEBUG=schedtrace=1000 go run ./04-go-runtime/schedlab
//	go run ./04-go-runtime/schedlab -trace /tmp/trace.out   # then: go tool trace /tmp/trace.out
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/trace"
	"slices"
	"sync/atomic"
	"time"
)

func main() {
	tracePath := flag.String("trace", "", "write a runtime/trace to this path")
	flag.Parse()

	if *tracePath != "" {
		f, err := os.Create(*tracePath)
		if err != nil {
			panic(err)
		}
		defer f.Close()
		if err := trace.Start(f); err != nil {
			panic(err)
		}
		defer trace.Stop()
	}

	fmt.Printf("GOMAXPROCS=%d NumCPU=%d\n\n", runtime.GOMAXPROCS(0), runtime.NumCPU())

	// A "heartbeat" goroutine wants to wake every millisecond. Its gap
	// distribution is scheduler latency, measured from inside the program.
	for _, spinners := range []int{0, runtime.GOMAXPROCS(0) - 1, runtime.GOMAXPROCS(0) * 4} {
		gaps := heartbeat(spinners, 3*time.Second)
		slices.Sort(gaps)
		fmt.Printf("%3d CPU-bound goroutines + 1 heartbeat: p50 %8v  p99 %8v  max %8v\n",
			spinners,
			gaps[len(gaps)/2].Round(10*time.Microsecond),
			gaps[len(gaps)*99/100].Round(10*time.Microsecond),
			gaps[len(gaps)-1].Round(10*time.Microsecond))
	}

	fmt.Println("\n(a tight loop with no function calls is preempted only because the")
	fmt.Println(" runtime signals the thread — asynchronous preemption, Go 1.14+)")
}

// heartbeat starts n goroutines that spin without yielding, then measures the
// gaps between wake-ups of a goroutine that sleeps 1 ms in a loop.
func heartbeat(n int, d time.Duration) []time.Duration {
	var stop atomic.Bool
	for range n {
		go func() {
			x := 0
			for !stop.Load() { // the Load is the only thing resembling a scheduling point
				for range 1000 {
					x++
				}
			}
			sink = x
		}()
	}
	defer stop.Store(true)

	var gaps []time.Duration
	last := time.Now()
	deadline := last.Add(d)
	for time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		now := time.Now()
		gaps = append(gaps, now.Sub(last))
		last = now
	}
	return gaps
}

var sink int
