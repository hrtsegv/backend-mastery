// Command worthlab asks when a cache with a TTL is worth having. It checks the
// formula hit ratio = r*T / (1 + r*T) for one key with a simulation, and then
// applies it to many keys with different popularity.
//
//	go run ./09-caching/worthlab      # no server needed
package main

import (
	"fmt"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

// hit is the expected hit ratio of one key with r requests per second and a TTL
// of t seconds, if requests arrive independently of each other: each load is
// followed by r*t hits on average.
func hit(r, t float64) float64 { return r * t / (1 + r*t) }

func simulate(r, t float64) float64 {
	rnd, now, expires, hits := cachelab.Rand(7), 0.0, -1.0, 0
	const n = 1_000_000
	for range n {
		now += rnd.ExpFloat64() / r
		if now < expires {
			hits++
		} else {
			expires = now + t
		}
	}
	return float64(hits) / n
}

func main() {
	fmt.Println("1. one key, TTL 60 s")
	fmt.Println("   requests        | formula | simulated")
	for _, c := range []struct {
		name string
		r    float64
	}{{"1 per hour", 1. / 3600}, {"1 per 5 minutes", 1. / 300}, {"1 per minute", 1. / 60}, {"1 per 10 seconds", 0.1}, {"1 per second", 1}, {"100 per second", 100}} {
		fmt.Printf("   %-16s| %6.1f%% | %6.1f%%\n", c.name, 100*hit(c.r, 60), 100*simulate(c.r, 60))
	}

	fmt.Println("\n2. 1,000 requests/s over many keys (Zipf 0.9), unlimited memory: overall hit ratio by TTL")
	fmt.Println("   keys        |    1 s |   10 s |    60 s |  10 min |     1 h")
	for _, keys := range []int{1_000, 100_000, 5_000_000} {
		z := cachelab.NewZipf(keys, 0.9)
		fmt.Printf("   %-12d", keys)
		for _, ttl := range []float64{1, 10, 60, 600, 3600} {
			total, prev := 0.0, 0.0
			for k := range keys {
				share := z.Share(k+1) - prev
				prev = z.Share(k + 1)
				total += share * hit(share*1000, ttl)
			}
			fmt.Printf("| %5.1f%% ", 100*total)
		}
		fmt.Println()
	}

	fmt.Println("\n3. the same traffic, but split over instances that each have their own cache (100,000 keys, TTL 60 s)")
	z := cachelab.NewZipf(100_000, 0.9)
	for _, instances := range []float64{1, 10, 50, 200} {
		total, prev := 0.0, 0.0
		for k := range 100_000 {
			share := z.Share(k+1) - prev
			prev = z.Share(k + 1)
			total += share * hit(share*1000/instances, 60)
		}
		fmt.Printf("   %3.0f instances: %5.1f%% hits, %4.0f requests/s to the database\n", instances, 100*total, 1000*(1-total))
	}

	fmt.Println("\n4. lowest hit ratio at which a cache-aside read is faster on average: cache time / database time")
	for _, c := range [][2]float64{{0.1, 0.2}, {0.1, 1}, {0.1, 20}, {0.5, 0.3}} {
		if need := c[0] / c[1]; need < 1 {
			fmt.Printf("   cache %.1f ms, database %4.1f ms: %3.0f%%\n", c[0], c[1], 100*need)
		} else {
			fmt.Printf("   cache %.1f ms, database %4.1f ms: never\n", c[0], c[1])
		}
	}
}
