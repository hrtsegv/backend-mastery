// Command bloomlab measures a seeded Bloom filter's false positives over a
// disjoint integer key set. Hashing is stable; m is a power of two and h2 odd.
package main

import (
	"fmt"
	"math"
)

type filter struct {
	words []uint64
	mask  uint64
	k     int
}

func newFilter(n, bitsPerKey int) *filter {
	m := 64
	for m < n*bitsPerKey {
		m *= 2
	}
	k := max(1, int(math.Round(float64(m)/float64(n)*math.Ln2)))
	return &filter{make([]uint64, m/64), uint64(m - 1), k}
}

func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func (f *filter) visit(key uint64, add bool) bool {
	h, step := mix(key), mix(key^0xa0761d6478bd642f)|1
	for i := 0; i < f.k; i++ {
		bit := h & f.mask
		word, flag := bit/64, uint64(1)<<(bit%64)
		if add {
			f.words[word] |= flag
		} else if f.words[word]&flag == 0 {
			return false
		}
		h += step
	}
	return true
}

func main() {
	const n = 100_000
	for _, requested := range []int{4, 8, 16} {
		f := newFilter(n, requested)
		for key := range uint64(n) {
			f.visit(key, true)
		}
		fp := 0
		for key := uint64(n); key < 2*n; key++ {
			if f.visit(key, false) {
				fp++
			}
		}
		m := float64(len(f.words) * 64)
		predicted := math.Pow(1-math.Exp(-float64(f.k)*n/m), float64(f.k))
		fmt.Printf("bits/key=%5.2f k=%2d false-positive=%5d/%d (%.4f%%) model=%.4f%%\n", m/n, f.k, fp, n, float64(fp)*100/n, predicted*100)
	}
}
