// Breakerlab looks for the edges of a circuit breaker, with a real library
// (github.com/sony/gobreaker, v2.4.0).
//
//	go run ./17-reliability/breakerlab
package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/sony/gobreaker/v2"
)

var errDown = errors.New("down")

func good() (int, error) { return 1, nil }
func bad() (int, error)  { return 0, errDown }

func ratio(share float64, least uint32) func(gobreaker.Counts) bool {
	return func(c gobreaker.Counts) bool {
		return c.Requests >= least && float64(c.TotalFailures) >= share*float64(c.Requests)
	}
}

func main() {
	fmt.Println("1. The dependency is healthy again. Does the breaker notice it?")
	for _, limit := range []time.Duration{0, 50 * time.Millisecond} {
		cb := gobreaker.NewCircuitBreaker[int](gobreaker.Settings{Timeout: 100 * time.Millisecond})
		for range 10 { // the dependency refuses, and the breaker opens (default: 6 failures in a row)
			cb.Execute(bad)
		}
		time.Sleep(120 * time.Millisecond)
		// The first request after the pause is the test. At this moment, the dependency hangs.
		go cb.Execute(func() (int, error) {
			if limit > 0 {
				time.Sleep(limit)
				return 0, errDown
			}
			select {}
		})
		time.Sleep(10 * time.Millisecond)
		ok, refused := 0, 0
		var last error
		for range 200 { // two seconds, and from now on every call would succeed
			if _, err := cb.Execute(good); err == nil {
				ok++
			} else {
				refused++
				last = err
			}
			time.Sleep(10 * time.Millisecond)
		}
		name := "the test call has no timeout"
		if limit > 0 {
			name = fmt.Sprintf("the test call has a timeout of %v", limit)
		}
		fmt.Printf("   %-40s %3d succeed, %3d refused, state %s", name, ok, refused, cb.State())
		if ok == 0 {
			fmt.Printf(" (%v)", last)
		}
		fmt.Println()
	}

	fmt.Println("\n2. \"Open if 60% fail.\" It has worked well for a long time, and then everything fails")
	for _, before := range []int{0, 1_000, 1_000_000} {
		for _, window := range []bool{false, true} {
			s := gobreaker.Settings{ReadyToTrip: ratio(.6, 10)}
			name := "since the start (Interval not set)"
			if window {
				s.Interval, s.BucketPeriod = 200*time.Millisecond, 20*time.Millisecond
				name = "in a window (Interval, BucketPeriod)"
			}
			cb := gobreaker.NewCircuitBreaker[int](s)
			for range before {
				cb.Execute(good)
			}
			time.Sleep(250 * time.Millisecond)
			failed := 0
			for cb.State() == gobreaker.StateClosed {
				cb.Execute(bad)
				failed++
			}
			fmt.Printf("   %9d good calls before, counted %-38s %9d failures until it opens\n", before, name, failed)
		}
	}

	fmt.Println("\n3. One of ten shards is down, 20,000 calls in 5 s. One breaker for all, or one for each?")
	var lines [3]string
	var wg sync.WaitGroup
	for i, v := range []struct {
		name  string
		each  bool
		share float64
	}{
		{"one breaker, opens at 50% failures", false, .5},
		{"one breaker, opens at 8% failures", false, .08},
		{"ten breakers, open at 50% failures", true, .5},
	} {
		wg.Go(func() {
			rng := rand.New(rand.NewPCG(17, 6))
			list := make([]*gobreaker.CircuitBreaker[int], 10)
			for s := range list {
				if s == 0 || v.each {
					list[s] = gobreaker.NewCircuitBreaker[int](gobreaker.Settings{
						Timeout: 50 * time.Millisecond, Interval: 200 * time.Millisecond, BucketPeriod: 20 * time.Millisecond, ReadyToTrip: ratio(v.share, 20)})
				} else {
					list[s] = list[0]
				}
			}
			ok, healthy, wasted := 0, 0, 0
			start := time.Now()
			for n := range 20_000 {
				time.Sleep(time.Until(start.Add(time.Duration(n) * 250 * time.Microsecond)))
				shard := rng.IntN(10)
				call := func() (int, error) {
					if shard == 0 {
						wasted++
						return bad()
					}
					return good()
				}
				if shard != 0 {
					healthy++
				}
				if _, err := list[shard].Execute(call); err == nil {
					ok++
				}
			}
			lines[i] = fmt.Sprintf("   %-40s %5.1f%% of the calls to healthy shards succeed, %5d calls to the dead one\n", v.name, 100*float64(ok)/float64(healthy), wasted)
		})
	}
	wg.Wait()
	for _, l := range lines {
		fmt.Print(l)
	}
}
