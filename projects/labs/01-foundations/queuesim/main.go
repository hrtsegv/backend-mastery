// queuesim simulates a FIFO service with c identical servers and measures
// response time (queueing delay + service time) as utilization rises.
//
// Arrivals are Poisson (exponential inter-arrival times). Service times are
// exponential ("M/M/c") or constant ("M/D/c"). The mean service time is
// fixed at 10 ms; utilization is varied by changing the arrival rate.
//
//	go run .
package main

import (
	"container/heap"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

const (
	meanService = 10 * time.Millisecond
	jobs        = 400_000
)

func main() {
	rng := rand.New(rand.NewPCG(1, 2)) // fixed seed: reproducible
	utils := []float64{0.30, 0.50, 0.70, 0.80, 0.90, 0.95, 0.98}

	for _, cfg := range []struct {
		name     string
		servers  int
		constant bool
	}{
		{"M/M/1  (1 server, exponential service)", 1, false},
		{"M/D/1  (1 server, constant service)", 1, true},
		{"M/M/8  (8 servers, exponential service)", 8, false},
	} {
		fmt.Printf("\n%s — mean service %v\n", cfg.name, meanService)
		fmt.Printf("%6s %10s %10s %10s %10s %12s\n", "util", "mean", "p50", "p99", "p99.9", "M/M/1 theory")
		for _, u := range utils {
			rt := simulate(rng, cfg.servers, u, cfg.constant)
			slices.Sort(rt)
			theory := "-"
			if cfg.servers == 1 && !cfg.constant {
				// M/M/1 mean response time: S / (1 - u)
				theory = fmtMs(time.Duration(float64(meanService) / (1 - u)))
			}
			fmt.Printf("%5.0f%% %10s %10s %10s %10s %12s\n",
				u*100, fmtMs(mean(rt)), fmtMs(pct(rt, 0.50)), fmtMs(pct(rt, 0.99)), fmtMs(pct(rt, 0.999)), theory)
		}
	}
}

// simulate returns the response time of each job for a FIFO queue feeding
// `servers` identical servers at the given utilization.
func simulate(rng *rand.Rand, servers int, util float64, constant bool) []time.Duration {
	// Total capacity is servers/meanService jobs per second; arrival rate is
	// util times that.
	lambda := util * float64(servers) / meanService.Seconds() // jobs per second

	free := &minHeap{} // time at which each server becomes free
	for range servers {
		heap.Push(free, 0.0)
	}

	resp := make([]time.Duration, 0, jobs)
	t := 0.0 // simulation clock, seconds
	for range jobs {
		t += rng.ExpFloat64() / lambda // next arrival
		service := meanService.Seconds()
		if !constant {
			service = rng.ExpFloat64() * meanService.Seconds()
		}
		earliest := heap.Pop(free).(float64)
		start := math.Max(t, earliest)
		done := start + service
		heap.Push(free, done)
		resp = append(resp, time.Duration((done-t)*float64(time.Second)))
	}
	return resp
}

func mean(d []time.Duration) time.Duration {
	var s time.Duration
	for _, v := range d {
		s += v
	}
	return s / time.Duration(len(d))
}

func pct(sorted []time.Duration, p float64) time.Duration {
	i := int(p * float64(len(sorted)-1))
	return sorted[i]
}

func fmtMs(d time.Duration) string { return fmt.Sprintf("%.1f ms", float64(d)/1e6) }

type minHeap []float64

func (h minHeap) Len() int           { return len(h) }
func (h minHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h minHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *minHeap) Push(x any)        { *h = append(*h, x.(float64)) }
func (h *minHeap) Pop() any          { old := *h; n := len(old); x := old[n-1]; *h = old[:n-1]; return x }
