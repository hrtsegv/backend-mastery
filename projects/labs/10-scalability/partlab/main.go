// Command partlab calculates what a partition key does to the capacity of a
// partitioned store: how much of it can be used, what automatic splitting changes,
// what a secondary index costs, and how many customers one bad customer can hurt.
//
//	go run ./10-scalability/partlab      # about 5 s, no server needed
package main

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	limit   = 1000.0 // writes per second that one partition can do
	tenants = 10_000
)

func hash(parts ...int) uint64 {
	h := fnv.New64a()
	fmt.Fprint(h, parts)
	x := h.Sum64()
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	return x ^ x>>33
}

// weights gives tenant k a weight of 1/(k+1), as in Module 08's shardlab.
func weights() []float64 {
	w, sum := make([]float64, tenants), 0.0
	for k := range w {
		w[k] = 1 / float64(k+1)
		sum += w[k]
	}
	for k := range w {
		w[k] /= sum
	}
	return w
}

func main() {
	w := weights()
	fmt.Printf("1. Writes per second until the first partition is full (each one can do %.0f/s)\n", limit)
	fmt.Printf("   %-46s", "partitions")
	counts := []int{8, 16, 64, 256}
	for _, n := range counts {
		fmt.Printf("%18d", n)
	}
	fmt.Println()
	schemes := []struct {
		name  string
		share func(n int) float64 // of the busiest partition
	}{
		{"range by time: all new rows at the end", func(int) float64 { return 1 }},
		{"hash of the tenant", func(n int) float64 {
			load := make([]float64, n)
			for k, x := range w {
				load[hash(k)%uint64(n)] += x
			}
			return slices.Max(load)
		}},
		{"hash of tenant and one of 16 suffixes", func(n int) float64 {
			load := make([]float64, n)
			for k, x := range w {
				for s := range 16 {
					load[hash(k, s)%uint64(n)] += x / 16
				}
			}
			return slices.Max(load)
		}},
		{"same, but only for the 20 largest tenants", func(n int) float64 {
			load := make([]float64, n)
			for k, x := range w {
				if k >= 20 {
					load[hash(k)%uint64(n)] += x
					continue
				}
				for s := range 16 {
					load[hash(k, s)%uint64(n)] += x / 16
				}
			}
			return slices.Max(load)
		}},
		{"hash of the order number", func(n int) float64 {
			load := make([]float64, n)
			for i := range 2_000_000 {
				load[hash(i)%uint64(n)] += 1.0 / 2_000_000
			}
			return slices.Max(load)
		}},
	}
	for _, s := range schemes {
		fmt.Printf("   %-46s", s.name)
		for _, n := range counts {
			usable := limit / s.share(n)
			fmt.Printf("%18s", fmt.Sprintf("%.0f (%.0f%%)", usable, 100*usable/(limit*float64(n))))
		}
		fmt.Println()
	}
	fmt.Printf("   the largest tenant has %.1f%% of the writes: at most %.0f/s, however many partitions there are\n", 100*w[0], limit/w[0])

	fmt.Println("\n2. Ranges that split when they are too busy: 8,000 writes/s, one split per range and round")
	fmt.Printf("   %-34s", "busiest partition, writes/s")
	const rounds = 8
	for i := range rounds {
		fmt.Printf("%9s", fmt.Sprintf("round %d", i))
	}
	fmt.Println()
	for _, c := range []struct {
		name string
		key  func(r *rand.Rand, round int) float64 // position of a new key, 0 to 1
	}{
		{"names, unevenly distributed", func(r *rand.Rand, _ int) float64 { return math.Pow(r.Float64(), 4) }},
		{"one very popular key", func(r *rand.Rand, _ int) float64 {
			if r.Float64() < 0.4 {
				return 0.3
			}
			return r.Float64()
		}},
		{"time", func(r *rand.Rand, round int) float64 { return (float64(round) + r.Float64()) / rounds }},
	} {
		r := rand.New(rand.NewPCG(5, 10))
		bounds := []float64{0, 1} // borders of the ranges
		fmt.Printf("   %-34s", c.name)
		for round := range rounds {
			const n = 80_000
			keys := make([]float64, n)
			for i := range keys {
				keys[i] = c.key(r, round)
			}
			slices.Sort(keys)
			next, busiest, from := []float64{0}, 0.0, 0
			for i := 1; i < len(bounds); i++ {
				to, _ := slices.BinarySearch(keys, bounds[i])
				if i == len(bounds)-1 {
					to = n
				}
				load := float64(to-from) / n * 8000
				busiest = max(busiest, load)
				if load > limit { // split where half of the recent writes are on each side
					if at := keys[(from+to)/2]; at > bounds[i-1] {
						next = append(next, at)
					}
				}
				next, from = append(next, bounds[i]), to
			}
			bounds = slices.Compact(next)
			fmt.Printf("%9.0f", busiest)
		}
		fmt.Printf("   (%d ranges)\n", len(bounds)-1)
	}

	fmt.Println("\n3. A secondary index: partition operations per second for 10,000 requests/s")
	fmt.Println("   local index: a write stays in one partition, a query by the index asks all")
	fmt.Println("   global index: a write also changes the index (old and new entry), a query asks one, then fetches 10 rows")
	fmt.Printf("   %-26s %16s %16s %16s\n", "queries by the index", "local, 8", "local, 64", "global")
	for _, q := range []float64{0.01, 0.1, 0.5, 0.9} {
		local := func(n float64) float64 { return 10_000 * ((1 - q) + q*n) }
		global := 10_000 * ((1-q)*3 + q*11)
		fmt.Printf("   %-26s %16.0f %16.0f %16.0f\n", fmt.Sprintf("%.0f%%, the rest writes", 100*q), local(8), local(64), global)
	}

	fmt.Println("\n4. One customer sends requests that crash every worker they reach: 100 workers, 1,000 customers")
	r := rand.New(rand.NewPCG(6, 10))
	const workers, customers, own, trials = 100, 1000, 5, 400
	for _, s := range []struct {
		name string
		pick func(c int, perm []int) []int
	}{
		{"all customers use all workers", func(_ int, _ []int) []int {
			all := make([]int, workers)
			for i := range all {
				all[i] = i
			}
			return all
		}},
		{"20 fixed groups of 5 workers", func(c int, _ []int) []int {
			g := c % (workers / own) * own
			return []int{g, g + 1, g + 2, g + 3, g + 4}
		}},
		{"5 workers chosen for each customer", func(_ int, perm []int) []int { return slices.Clone(perm[:own]) }},
	} {
		for _, bad := range []int{1, 3} {
			none, some, worst := 0.0, 0.0, 0.0
			for range trials {
				sets := make([][]int, customers)
				for c := range sets {
					sets[c] = s.pick(c, r.Perm(workers))
				}
				dead := map[int]bool{}
				for _, c := range r.Perm(customers)[:bad] {
					for _, x := range sets[c] {
						dead[x] = true
					}
				}
				all := 0
				for _, set := range sets {
					lost := 0
					for _, x := range set {
						if dead[x] {
							lost++
						}
					}
					switch {
					case lost == len(set):
						all++
					case lost > 0:
						some++
					}
				}
				none += float64(all - bad) // without the bad ones themselves
				worst = max(worst, float64(all-bad))
			}
			fmt.Printf("   %-36s %d bad: %6.1f other customers have no worker left (at most %3.0f), %6.1f have lost some\n", s.name, bad, max(0, none/trials), max(0, worst), some/trials)
		}
	}
}
