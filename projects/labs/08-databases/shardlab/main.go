// Command shardlab compares three ways to map keys to shards. It counts the
// keys that must move when shards are added, and shows what one large tenant
// does to an even layout. No database is involved: this is arithmetic.
// Run from projects/labs: go run ./08-databases/shardlab
package main

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"slices"
	"sort"
)

const keys = 1_000_000

func hash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	x := h.Sum64() // FNV alone spreads similar strings poorly, so mix the bits
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	return x
}

// modulo is the obvious scheme: hash(key) mod number of shards.
func modulo(n int) func(uint64) int { return func(h uint64) int { return int(h % uint64(n)) } }

// slots maps keys to a fixed number of slots and slots to shards. Adding a
// shard hands it slots; no key ever changes its slot.
func slots(nSlots int, start, n int) func(uint64) int {
	owner := make([]int, nSlots)
	for s := range owner {
		owner[s] = s % start
	}
	for shard := start; shard < n; shard++ {
		want := nSlots / (shard + 1)
		for range want { // take one slot from the fullest shard each time
			count := make([]int, shard+1)
			for _, o := range owner {
				count[o]++
			}
			fullest := slices.Index(count, slices.Max(count[:shard]))
			owner[slices.Index(owner, fullest)] = shard
		}
	}
	return func(h uint64) int { return owner[h%uint64(nSlots)] }
}

// ring is consistent hashing with v virtual points per shard.
func ring(n, v int) func(uint64) int {
	type point struct {
		at    uint64
		shard int
	}
	var pts []point
	for s := range n {
		for i := range v {
			pts = append(pts, point{hash(fmt.Sprintf("shard-%d-%d", s, i)), s})
		}
	}
	slices.SortFunc(pts, func(a, b point) int { return cmp.Compare(a.at, b.at) })
	return func(h uint64) int {
		i := sort.Search(len(pts), func(i int) bool { return pts[i].at >= h })
		return pts[i%len(pts)].shard
	}
}

func main() {
	hs := make([]uint64, keys)
	for i := range hs {
		hs[i] = hash(fmt.Sprintf("customer-%d", i))
	}
	fmt.Printf("%d keys, growing from 8 to 9 shards (the ideal is to move 1/9 = 11.1%%)\n", keys)
	fmt.Printf("%-40s %12s %22s\n", "scheme", "keys moved", "fullest / average (9)")
	for _, s := range []struct {
		name     string
		old, new func(uint64) int
	}{
		{"hash mod N", modulo(8), modulo(9)},
		{"1024 fixed slots", slots(1024, 8, 8), slots(1024, 8, 9)},
		{"consistent hashing, 1 point per shard", ring(8, 1), ring(9, 1)},
		{"consistent hashing, 200 points per shard", ring(8, 200), ring(9, 200)},
	} {
		moved, load := 0, make([]int, 9)
		for _, h := range hs {
			if s.old(h) != s.new(h) {
				moved++
			}
			load[s.new(h)]++
		}
		fmt.Printf("%-40s %11.1f%% %21.2fx\n", s.name, 100*float64(moved)/keys, float64(slices.Max(load))*9/keys)
	}

	// Tenants are rarely the same size. Zipf-like: tenant k has weight 1/k.
	fmt.Println("\n10,000 tenants with sizes 1, 1/2, 1/3, ...: sharded by tenant")
	at := slots(1024, 8, 8)
	load, total := make([]float64, 8), 0.0
	for k := 1; k <= 10_000; k++ {
		w := 1 / float64(k)
		load[at(hash(fmt.Sprintf("tenant-%d", k)))] += w
		total += w
	}
	fmt.Printf("largest tenant: %.1f%% of all data; fullest shard: %.2fx the average\n", 100/total, slices.Max(load)*8/total)

	// Asking every shard means waiting for the slowest one.
	fmt.Println("\none shard answers in 5 ms, or in 100 ms for 1% of requests; a query that asks all of them:")
	rng := rand.New(rand.NewPCG(7, 11))
	for _, n := range []int{1, 8, 64} {
		slow := 0
		for range 100_000 {
			for range n {
				if rng.IntN(100) == 0 {
					slow++
					break
				}
			}
		}
		fmt.Printf("  %2d shards: %4.1f%% of queries take 100 ms\n", n, float64(slow)/1000)
	}
}
