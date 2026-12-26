// Command hotkeylab calculates how a popular key loads one shard of a cache,
// and what three countermeasures do about it.
//
//	go run ./09-caching/hotkeylab     # no server needed
package main

import (
	"fmt"
	"hash/fnv"
	"math"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

const (
	rate      = 400_000.0 // requests per second to the whole cache
	keys      = 1_000_000
	instances = 50 // application instances, each with its own local cache
)

func shardOf(key string, n int) int {
	h := fnv.New64a()
	h.Write([]byte(key))
	x := h.Sum64() // FNV's low bits are weak for similar keys, so mix them
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	return int(x % uint64(n))
}

// load returns the requests per second on the busiest shard. arriving gives the
// part of a key's requests that still reaches the shared cache, and copies the
// number of keys over which each of the ten most popular keys is spread.
func load(z *cachelab.Zipf, shards, copies int, arriving func(perSecond float64) float64) (busiest, total float64) {
	per := make([]float64, shards)
	prev := 0.0
	for k := range keys {
		share := z.Share(k+1) - prev
		prev = z.Share(k + 1)
		n := 1
		if k < 10 {
			n = copies
		}
		for c := range n {
			per[shardOf(fmt.Sprintf("key:%d#%d", k, c), shards)] += arriving(share*rate) / float64(n)
		}
	}
	for _, p := range per {
		busiest, total = max(busiest, p), total+p
	}
	return busiest, total
}

func main() {
	all := func(l float64) float64 { return l }
	// A local cache that keeps a value for ttl seconds sends, per instance, one
	// request for each period of (ttl + the wait for the next request).
	local := func(ttl float64) func(float64) float64 {
		return func(l float64) float64 {
			perInstance := l / instances
			return instances * perInstance / (1 + perInstance*ttl)
		}
	}
	fmt.Printf("%.0f requests/s for %d keys, %d application instances\n\n", rate, keys, instances)
	fmt.Println(" popularity | shards | average shard | busiest shard | ratio | what is done")
	for _, s := range []float64{0.9, 1.1, 1.3} {
		z := cachelab.NewZipf(keys, s)
		for _, shards := range []int{8, 64} {
			for _, v := range []struct {
				what     string
				copies   int
				arriving func(float64) float64
			}{
				{"nothing", 1, all},
				{"top 10 keys split into 16 copies", 16, all},
				{"local cache, 1 s", 1, local(1)},
			} {
				b, t := load(z, shards, v.copies, v.arriving)
				fmt.Printf("  Zipf %.1f  | %6d | %11.0f/s | %11.0f/s | %4.1fx | %s\n", s, shards, t/float64(shards), b, b/(t/float64(shards)), v.what)
			}
		}
		fmt.Printf("  (the most popular key alone: %.1f%% of all requests, %.0f/s; with the local cache at most %d/s)\n",
			100*z.Share(1), z.Share(1)*rate, int(math.Ceil(instances/1.0)))
	}
}
