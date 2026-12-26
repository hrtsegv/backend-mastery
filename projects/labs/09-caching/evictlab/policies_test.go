package main

import (
	"slices"
	"testing"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

// hitsOf replays a small sequence such as "abcab" and marks the hits.
func hitsOf(p policy, seq string) string {
	out := ""
	for _, c := range seq {
		if p.access(uint32(c)) {
			out += "+"
		} else {
			out += "."
		}
	}
	return out
}

func TestSmallSequences(t *testing.T) {
	for _, c := range []struct {
		name string
		make func(int) policy
		seq  string
		want string
	}{
		{"FIFO evicts a although it was just used", newFIFO, "abcada", "...+.."},
		{"LRU keeps a and evicts b", newLRU, "abcadab", "...+.+."},
		{"LFU keeps a, used most", newLFU, "aaabcda", ".++...+"},
		{"SIEVE spares a once and evicts b", newSieve, "abcadab", "...+.+."},
	} {
		if got := hitsOf(c.make(3), c.seq); got != c.want {
			t.Errorf("%s: %s gives %s, want %s", c.name, c.seq, got, c.want)
		}
	}
}

func TestNoPolicyBeatsTheOptimumOrOverflows(t *testing.T) {
	z, r, reqs := cachelab.NewZipf(2_000, 0.8), cachelab.Rand(1), make([]uint32, 50_000)
	for i := range reqs {
		reqs[i] = uint32(z.Next(r))
	}
	best := 100 * float64(optimum(reqs, 100)) / float64(len(reqs))
	for _, p := range policies {
		if got := ratio(p.make(100), reqs); got > best {
			t.Errorf("%s: %.2f%% is more than the optimum of %.2f%%", p.name, got, best)
		}
	}
	a := newARC(100).(*arc)
	for _, k := range reqs {
		a.access(k)
		if in := a.t1.Len() + a.t2.Len(); in > 100 || len(a.in) > 200 {
			t.Fatalf("ARC holds %d keys and %d entries in total", in, len(a.in))
		}
	}
}

// The optimum by brute force: try every victim on tiny inputs.
func TestOptimum(t *testing.T) {
	var brute func(in []uint32, reqs []uint32) int
	brute = func(in []uint32, reqs []uint32) int {
		if len(reqs) == 0 {
			return 0
		}
		if slices.Contains(in, reqs[0]) {
			return 1 + brute(in, reqs[1:])
		}
		if len(in) < 2 {
			return brute(append(slices.Clone(in), reqs[0]), reqs[1:])
		}
		best := 0
		for i := range in {
			next := slices.Clone(in)
			next[i] = reqs[0]
			best = max(best, brute(next, reqs[1:]))
		}
		return best
	}
	r := cachelab.Rand(5)
	for range 200 {
		reqs := make([]uint32, 12)
		for i := range reqs {
			reqs[i] = uint32(r.IntN(5))
		}
		if got, want := optimum(reqs, 2), brute(nil, reqs); got != want {
			t.Fatalf("%v: got %d hits, want %d", reqs, got, want)
		}
	}
}
