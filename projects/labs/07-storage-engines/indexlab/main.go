// Command indexlab counts work, not device I/O: sorted uint64 keys, dense and
// sparse indexes, and the dirty-leaf footprint of a batch in a page model.
package main

import (
	"fmt"
	"math/rand/v2"
	"sort"
)

func main() {
	const n, block = 100_000, 256
	keys := make([]uint64, n)
	for i := range keys {
		keys[i] = uint64(i * 2)
	}
	fences := make([]uint64, 0, (n+block-1)/block)
	for i := 0; i < n; i += block {
		fences = append(fences, keys[i])
	}
	const target = uint64(123456)
	comparisons := 0
	b := sort.Search(len(fences), func(i int) bool {
		comparisons++
		return fences[i] > target
	}) - 1
	if b >= 0 {
		for i := b * block; i < min((b+1)*block, n); i++ {
			comparisons++
			if keys[i] >= target {
				break
			}
		}
	}
	fmt.Printf("dense entries=%d sparse entries=%d point comparisons=%d\n", n, len(fences), comparisons)
	comparisons = 0
	start := sort.Search(n, func(i int) bool {
		comparisons++
		return keys[i] >= target
	})
	count := 0
	for i := start; i < n && keys[i] < target+200; i++ {
		count++
	}
	fmt.Printf("range results=%d hash-scan keys=%d ordered comparisons+results=%d\n", count, n, comparisons+count)
	const leafKeys, updates = 128, 1000
	leaves := (n + leafKeys - 1) / leafKeys
	rng := rand.New(rand.NewPCG(7, 11))
	for _, random := range []bool{false, true} {
		dirty := map[int]bool{}
		for i := 0; i < updates; i++ {
			key := i
			if random {
				key = rng.IntN(n)
			}
			dirty[key/leafKeys] = true
		}
		fmt.Printf("page model: random=%-5t updates=%d dirty-leaves=%d/%d\n", random, updates, len(dirty), leaves)
	}
}
