// Command joinlab adds a sixth node to a cache of five while it is in use, in
// several ways, and counts how many values the database has to load. Then it changes
// the group while clients still use the old list, and counts outdated answers.
// Virtual time; the values live for ten minutes.
//
//	go run ./10-scalability/joinlab      # about 10 s, no server needed
package main

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
)

const (
	keys   = 200_000
	rate   = 5000 // requests per second
	ttl    = 600.0
	full   = 200 // points of a node on the ring
	joinAt = 30
	length = 330
)

func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// owners calculates the node of every key for a ring on which node i has points[i].
func owners(points []int) []uint8 {
	type point struct {
		at   uint64
		node int
	}
	var ring []point
	for n, count := range points {
		for i := range count {
			ring = append(ring, point{mix(uint64(n)<<32 | uint64(i)), n})
		}
	}
	slices.SortFunc(ring, func(a, b point) int { return cmp.Compare(a.at, b.at) })
	out := make([]uint8, keys)
	for k := range out {
		h := mix(uint64(k) + 1<<40)
		i := sort.Search(len(ring), func(i int) bool { return ring[i].at >= h })
		out[k] = uint8(ring[i%len(ring)].node)
	}
	return out
}

func modulo(n uint64) []uint8 {
	out := make([]uint8, keys)
	for k := range out {
		out[k] = uint8(mix(uint64(k)+1<<40) % n)
	}
	return out
}

type popularity struct{ cum []float64 }

func newPopularity(s float64) popularity {
	cum, sum := make([]float64, keys), 0.0
	for k := range cum {
		sum += math.Pow(float64(k+1), -s)
		cum[k] = sum
	}
	for k := range cum {
		cum[k] /= sum
	}
	return popularity{cum}
}
func (p popularity) next(r *rand.Rand) int {
	return min(sort.SearchFloat64s(p.cum, r.Float64()), keys-1)
}
func (p popularity) share(k int) float64 {
	if k == 0 {
		return p.cum[0]
	}
	return p.cum[k] - p.cum[k-1]
}

type change struct {
	at    int // second
	owner []uint8
}

// join returns the loads and hits of each second.
func join(pop popularity, first []uint8, changes []change, askPrevious bool) (loads, hits []int) {
	r := rand.New(rand.NewPCG(3, 10))
	expires := make([][]float64, 6)
	for n := range expires {
		expires[n] = make([]float64, keys)
	}
	for k := range keys { // a cache that has been running for a long time
		if l := pop.share(k) * rate * ttl; r.Float64() < l/(1+l) {
			expires[first[k]][k] = r.Float64() * ttl
		}
	}
	loads, hits = make([]int, length), make([]int, length)
	owner, previous := first, first
	for i := range length * rate {
		now := float64(i) / rate
		s := int(now)
		if len(changes) > 0 && s >= changes[0].at {
			owner, changes = changes[0].owner, changes[1:]
		}
		k := pop.next(r)
		n := owner[k]
		if expires[n][k] > now {
			hits[s]++
			continue
		}
		if old := previous[k]; askPrevious && old != n && expires[old][k] > now {
			expires[n][k] = expires[old][k] // with the time that is left, not a new TTL
			hits[s]++
			continue
		}
		loads[s]++
		expires[n][k] = now + ttl*(0.9+0.2*r.Float64())
	}
	return loads, hits
}

// lists lets 50 clients learn about each change at different times. A writer deletes
// the key from the node that is right according to its own list.
func lists(pop popularity, refuse, cleared, drop bool) (stale [3]int, oldest float64) {
	const clients, writes, spread = 50, 50, 30.0
	r := rand.New(rand.NewPCG(4, 10))
	five, six := owners([]int{full, full, full, full, full, 0}), owners([]int{full, full, full, full, full, full})
	// The sixth node joins at 60 s, is taken out at 200 s and comes back at 320 s.
	views, starts := [][]uint8{five, six, five, six}, []float64{0, 60, 200, 320}
	type entry struct {
		version int
		until   float64
	}
	cache := make([][]entry, 6)
	for n := range cache {
		cache[n] = make([]entry, keys)
	}
	version, written := make([]int, keys), make([]float64, keys)
	view, learns := make([]int, clients), make([]float64, clients)
	current := 0
	for i := range 460 * rate {
		now := float64(i) / rate
		if current+1 < len(starts) && now >= starts[current+1] {
			current++
			for c := range learns {
				learns[c] = now + r.Float64()*spread
			}
			if current == 3 && cleared {
				clear(cache[5])
			}
			if drop { // every node forgets the keys that it does not own any more
				for k, n := range views[current] {
					for other := range cache {
						if other != int(n) {
							cache[other][k] = entry{}
						}
					}
				}
			}
		}
		c := r.IntN(clients)
		if view[c] < current && (refuse || now >= learns[c]) {
			view[c] = current // with refusal, the first request already corrects the client
		}
		k := pop.next(r)
		e := &cache[views[view[c]][k]][k]
		if r.IntN(rate/writes) == 0 {
			version[k]++
			written[k] = now
			*e = entry{}
			continue
		}
		if e.until <= now {
			*e = entry{version[k], now + ttl}
			continue
		}
		if e.version < version[k] {
			phase := current - 1
			if phase >= 0 {
				stale[phase]++
				oldest = max(oldest, now-written[k])
			}
		}
	}
	return stale, oldest
}

func main() {
	pop := newPopularity(0.9)
	points := func(sixth int) []uint8 { return owners([]int{full, full, full, full, full, sixth}) }
	five := points(0)
	variants := []struct {
		name    string
		first   []uint8
		changes []change
		ask     bool
	}{
		{"nothing changes", five, nil, false},
		{"hash mod N, from 5 to 6", modulo(5), []change{{joinAt, modulo(6)}}, false},
		{"ring, the new node at once", five, []change{{joinAt, points(full)}}, false},
		{"ring, 20 → 50 → 100 → 200 points, 60 s each", five, []change{{joinAt, points(20)}, {joinAt + 60, points(50)}, {joinAt + 120, points(100)}, {joinAt + 180, points(full)}}, false},
		{"ring, five equal steps of 40 points, 45 s each", five, []change{{joinAt, points(40)}, {joinAt + 45, points(80)}, {joinAt + 90, points(120)}, {joinAt + 135, points(160)}, {joinAt + 180, points(full)}}, false},
		{"ring, at once, asking the previous owner", five, []change{{joinAt, points(full)}}, true},
	}
	type result struct{ loads, hits []int }
	results, wg := make([]result, len(variants)), sync.WaitGroup{}
	for i, v := range variants {
		wg.Go(func() {
			l, h := join(pop, v.first, v.changes, v.ask)
			results[i] = result{l, h}
		})
	}
	wg.Wait()
	mean := func(v []int, from, to int) float64 {
		sum := 0
		for _, x := range v[from:to] {
			sum += x
		}
		return float64(sum) / float64(to-from)
	}
	fmt.Printf("1. A sixth node joins five at second %d: %d requests/s, %d keys, TTL %.0f s\n", joinAt, rate, keys, ttl)
	fmt.Printf("   %-46s %9s", "database loads per second", "before")
	at := []int{0, 1, 5, 30, 60, 120, 180, 270}
	for _, t := range at {
		fmt.Printf("%7s", fmt.Sprintf("+%d", t))
	}
	fmt.Printf("%14s %13s %18s\n", "worst second", "extra loads", "lowest hit ratio")
	before := mean(results[0].loads, 0, length)
	for i, v := range variants {
		fmt.Printf("   %-46s %9.0f", v.name, mean(results[i].loads, 10, joinAt))
		for _, t := range at {
			fmt.Printf("%7d", results[i].loads[joinAt+t])
		}
		extra, lowest, worst := 0.0, 1.0, 0
		for s := joinAt; s < length; s++ {
			extra += float64(results[i].loads[s]) - before
			lowest = min(lowest, float64(results[i].hits[s])/rate)
			worst = max(worst, results[i].loads[s])
		}
		fmt.Printf("%14d %13.0f %17.0f%%\n", worst, max(extra, 0), 100*lowest)
	}

	fmt.Println("\n2. 50 clients learn about a new list within 30 s; 50 writes per second delete keys")
	fmt.Println("   the sixth node joins at 60 s, is taken out at 200 s, comes back at 320 s")
	fmt.Printf("   %-58s %10s %10s %10s %16s\n", "outdated answers", "joins", "leaves", "returns", "oldest")
	cases := []struct {
		name                  string
		refuse, cleared, drop bool
	}{
		{"every client uses its own list", false, false, false},
		{"nodes refuse requests with an older list", true, false, false},
		{"... and a node that returns is empty", true, true, false},
		{"... and every node drops keys that it no longer owns", true, true, true},
	}
	type outcome struct {
		stale  [3]int
		oldest float64
	}
	outs := make([]outcome, len(cases))
	for i, c := range cases {
		wg.Go(func() { outs[i].stale, outs[i].oldest = lists(pop, c.refuse, c.cleared, c.drop) })
	}
	wg.Wait()
	for i, c := range cases {
		o := outs[i]
		fmt.Printf("   %-58s %10d %10d %10d %14.0f s\n", c.name, o.stale[0], o.stale[1], o.stale[2], o.oldest)
	}
}
