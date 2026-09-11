// tail generates request latencies from a realistic mixture distribution and
// shows (1) why the mean misleads, (2) what fan-out does to the tail, and
// (3) why per-instance percentiles cannot be averaged.
//
//	go run .
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
)

func main() {
	rng := rand.New(rand.NewPCG(7, 11))

	// 1. A single backend: 98% of requests are "normal" (log-normal around
	//    5 ms), 2% hit a slow path (log-normal around 200 ms: a cache miss, a
	//    GC pause, a lock, a slow dependency).
	const n = 1_000_000
	lat := make([]float64, n)
	for i := range lat {
		lat[i] = sample(rng)
	}
	slices.Sort(lat)
	fmt.Println("One backend, 1,000,000 requests (ms):")
	fmt.Printf("  mean %6.1f   p50 %6.1f   p90 %6.1f   p99 %6.1f   p99.9 %6.1f   max %6.1f\n",
		mean(lat), pct(lat, .50), pct(lat, .90), pct(lat, .99), pct(lat, .999), lat[len(lat)-1])

	// 2. Fan-out: a request that calls N backends in parallel is as slow as
	//    the slowest of them.
	fmt.Println("\nFan-out to N backends in parallel (response = slowest of N), 200,000 requests:")
	fmt.Printf("  %4s %8s %8s %8s   %s\n", "N", "p50", "p99", "p99.9", "P(at least one backend > its own p99)")
	p99 := pct(lat, .99)
	for _, fan := range []int{1, 2, 10, 50, 100} {
		const m = 200_000
		res := make([]float64, m)
		hits := 0
		for i := range res {
			worst := 0.0
			slow := false
			for range fan {
				v := sample(rng)
				worst = math.Max(worst, v)
				if v > p99 {
					slow = true
				}
			}
			res[i] = worst
			if slow {
				hits++
			}
		}
		slices.Sort(res)
		fmt.Printf("  %4d %7.1f %8.1f %8.1f   measured %.1f%%   theory 1-0.99^N = %.1f%%\n",
			fan, pct(res, .50), pct(res, .99), pct(res, .999),
			100*float64(hits)/m, 100*(1-math.Pow(0.99, float64(fan))))
	}

	// 3. Averaging percentiles. Ten instances, one of them slow (bad host,
	//    noisy neighbour). The fleet p99 is NOT the mean of instance p99s.
	fmt.Println("\nTen instances, one degraded (all its latencies x6), equal traffic:")
	const per = 100_000
	all := make([]float64, 0, 10*per)
	sumP99 := 0.0
	for inst := range 10 {
		xs := make([]float64, per)
		for i := range xs {
			xs[i] = sample(rng)
			if inst == 9 {
				xs[i] *= 6
			}
		}
		slices.Sort(xs)
		sumP99 += pct(xs, .99)
		all = append(all, xs...)
	}
	slices.Sort(all)
	fmt.Printf("  mean of the ten instance p99s: %6.1f ms\n", sumP99/10)
	fmt.Printf("  true fleet p99 (merged data):  %6.1f ms\n", pct(all, .99))
	fmt.Printf("  true fleet p99.9:              %6.1f ms\n", pct(all, .999))
}

// sample draws one latency in milliseconds from the mixture.
func sample(rng *rand.Rand) float64 {
	if rng.Float64() < 0.02 {
		return lognormal(rng, 200, 0.5)
	}
	return lognormal(rng, 5, 0.35)
}

// lognormal returns a log-normally distributed value whose median is `median`
// and whose log-standard-deviation is sigma.
func lognormal(rng *rand.Rand, median, sigma float64) float64 {
	return median * math.Exp(sigma*rng.NormFloat64())
}

func mean(xs []float64) float64 {
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func pct(sorted []float64, p float64) float64 {
	return sorted[int(p*float64(len(sorted)-1))]
}
