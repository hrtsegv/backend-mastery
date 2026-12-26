// Command mrclab shows what a hit ratio does to a database, and how the hit
// ratio depends on the size of the cache. It computes the LRU hit ratio for all
// cache sizes at once, from the reuse distance of each request (Mattson, 1970).
//
//	go run ./09-caching/mrclab        # no server needed, 15 seconds
package main

import (
	"fmt"
	"math/bits"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

// distances returns, for each request, how many different keys were requested
// since the last request for the same key, that key included. An LRU cache of
// size C has a hit exactly when the distance is at most C. 0 means "never seen".
func distances(reqs []int, keys int) []int {
	tree := make([]int, len(reqs)+1) // Fenwick tree: 1 where a key was last seen
	add := func(i, v int) {
		for i++; i < len(tree); i += i & -i {
			tree[i] += v
		}
	}
	sum := func(i int) (s int) { // over positions 0..i
		for i++; i > 0; i -= i & -i {
			s += tree[i]
		}
		return s
	}
	last, out, seen := make([]int, keys), make([]int, len(reqs)), 0
	for i := range last {
		last[i] = -1
	}
	for i, k := range reqs {
		if p := last[k]; p >= 0 {
			out[i] = seen - sum(p) + 1
			add(p, -1)
		} else {
			seen++
		}
		add(i, 1)
		last[k] = i
	}
	return out
}

func main() {
	fmt.Println("1. 10,000 requests/s; a hit takes 0.5 ms, a miss 20 ms")
	fmt.Println("   hit ratio | to the database | mean latency | if the cache is lost, load grows by")
	for _, h := range []float64{0, 0.50, 0.90, 0.95, 0.98, 0.99, 0.999} {
		miss := 1 - h
		fmt.Printf("   %8.1f%% | %11.0f/s   | %7.2f ms   | %6.0fx\n", 100*h, 10_000*miss, h*0.5+miss*20, 1/miss)
	}

	fmt.Println("\n2. reuse distance of a small sequence")
	small, names := []int{0, 1, 2, 0, 1, 3, 0, 2}, "abcd"
	fmt.Print("   request  ")
	for _, k := range small {
		fmt.Printf("%3c", names[k])
	}
	fmt.Print("\n   distance ")
	for _, d := range distances(small, 4) {
		if d == 0 {
			fmt.Print("  -")
		} else {
			fmt.Printf("%3d", d)
		}
	}
	fmt.Println()

	const keys, warm, total = 1_000_000, 2_000_000, 6_000_000
	fmt.Printf("\n3. LRU hit ratio by cache size, for %d keys (after %d warm-up requests)\n", keys, warm)
	sizes := []int{1_000, 10_000, 50_000, 100_000, 200_000, 500_000}
	fmt.Print("   popularity       ")
	for _, s := range sizes {
		fmt.Printf(" | %5.1f%%", 100*float64(s)/keys)
	}
	fmt.Println(" of the keys fit")
	for _, s := range []float64{0, 0.6, 0.8, 1.0, 1.2} {
		z, r, reqs := cachelab.NewZipf(keys, s), cachelab.Rand(1), make([]int, total)
		for i := range reqs {
			reqs[i] = z.Next(r)
		}
		var byLog [40][]int // distances grouped by size, to count quickly
		for _, d := range distances(reqs, keys)[warm:] {
			if d > 0 {
				byLog[bits.Len(uint(d))] = append(byLog[bits.Len(uint(d))], d)
			}
		}
		fmt.Printf("   Zipf s = %-3.1f     ", s)
		for _, size := range sizes {
			hits := 0
			for _, g := range byLog {
				for _, d := range g {
					if d <= size {
						hits++
					}
				}
			}
			fmt.Printf(" | %5.1f%%", 100*float64(hits)/(total-warm))
		}
		fmt.Printf("    top key: %.1f%% of requests\n", 100*z.Share(1))
	}
}
