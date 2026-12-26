// Command hashlab compares ways to find the node of a key: how evenly they divide a
// million keys, how many keys move when the group changes, what a lookup costs, and
// what bounded loads do to a popular key.
//
//	go run ./10-scalability/hashlab      # about 15 s, no server needed
//
// Only the times depend on the machine.
package main

import (
	"cmp"
	"fmt"
	"math"
	"math/bits"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"time"
)

const keys = 1_000_000

func mix(x uint64) uint64 { // the finalizer of SplitMix64: defined, and the same everywhere
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// A picker returns the node of a key. Nodes have numbers that they keep for life.
type picker interface {
	pick(h uint64) int
	bytes() int
}

type modulo []int

func (m modulo) pick(h uint64) int { return m[h%uint64(len(m))] }
func (m modulo) bytes() int        { return 8 * len(m) }

type point struct {
	at   uint64
	node int
}
type ring []point

// newRing hashes "node, number" for each point. Keys must not hash the same input: if
// key 17 and a point have equal hashes, one node gets a run of keys on top of its share.
func newRing(nodes []int, points int) ring {
	r := make(ring, 0, len(nodes)*points)
	for _, n := range nodes {
		for i := range points {
			r = append(r, point{mix(uint64(n)<<32 | uint64(i)), n})
		}
	}
	slices.SortFunc(r, func(a, b point) int { return cmp.Compare(a.at, b.at) })
	return r
}

func (r ring) next(h uint64) int {
	i := sort.Search(len(r), func(i int) bool { return r[i].at >= h })
	return i % len(r)
}
func (r ring) pick(h uint64) int { return r[r.next(h)].node }
func (r ring) bytes() int        { return 16 * len(r) }

// rendezvous asks every node for a score and takes the highest.
type rendezvous []int

func (v rendezvous) pick(h uint64) int {
	best, node := uint64(0), v[0]
	for _, n := range v {
		if s := mix(h ^ uint64(n)*0x9e3779b97f4a7c15); s > best {
			best, node = s, n
		}
	}
	return node
}
func (v rendezvous) bytes() int { return 8 * len(v) }

// jump is the algorithm of Lamping and Veach. It returns a position, not a node, so
// a node can only be added or removed at the end of the list.
type jump []int

func (j jump) pick(h uint64) int {
	b, i := int64(-1), int64(0)
	for i < int64(len(j)) {
		b = i
		h = h*2862933555777941757 + 1
		i = int64(float64(b+1) * (float64(int64(1)<<31) / float64(h>>33+1)))
	}
	return j[b]
}
func (j jump) bytes() int { return 8 * len(j) }

// maglev fills a table by letting the nodes choose in turns, each in its own order.
type maglev []int32

const maglevSize = 65537 // a prime number

func newMaglev(nodes []int) maglev {
	table, next := make(maglev, maglevSize), make([]uint64, len(nodes))
	for i := range table {
		table[i] = -1
	}
	for filled := 0; ; {
		for i, n := range nodes {
			offset, skip := mix(uint64(n))%maglevSize, mix(uint64(n)+1e9)%(maglevSize-1)+1
			for {
				at := (offset + next[i]*skip) % maglevSize
				next[i]++
				if table[at] < 0 {
					table[at] = int32(n)
					break
				}
			}
			if filled++; filled == maglevSize {
				return table
			}
		}
	}
}
func (m maglev) pick(h uint64) int { return int(m[h%maglevSize]) }
func (m maglev) bytes() int        { return 4 * len(m) }

// slots is a table that somebody maintains: 16,384 slots, each owned by one node.
type slots []int32

const slotCount = 16384

func newSlots(n int) slots {
	s := make(slots, slotCount)
	for i := range s {
		s[i] = int32(i % n)
	}
	return s
}

// give moves slots, one at a time, from the fullest node to the emptiest.
func (s slots) give(nodes []int) slots {
	out, count := slices.Clone(s), map[int32]int{}
	for _, n := range nodes {
		count[int32(n)] = 0
	}
	var free []int
	for i, n := range out {
		if _, ok := count[n]; ok {
			count[n]++
		} else {
			free = append(free, i)
		}
	}
	pick := func(sign int) (node int32) {
		best := math.MinInt
		for _, n := range nodes {
			if c := sign * count[int32(n)]; c > best {
				best, node = c, int32(n)
			}
		}
		return node
	}
	for _, i := range free {
		to := pick(-1)
		out[i] = to
		count[to]++
	}
	for {
		from, to := pick(1), pick(-1)
		if count[from]-count[to] <= 1 {
			return out
		}
		out[slices.Index(out, from)] = to
		count[from]--
		count[to]++
	}
}
func (s slots) pick(h uint64) int { return int(s[h%slotCount]) }
func (s slots) bytes() int        { return 4 * len(s) }

func sequence(n int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = i
	}
	return s
}

func moved(hs []uint64, a, b picker) float64 {
	n := 0
	for _, h := range hs {
		if a.pick(h) != b.pick(h) {
			n++
		}
	}
	return 100 * float64(n) / float64(len(hs))
}

func main() {
	hs := make([]uint64, keys)
	for i := range hs {
		hs[i] = mix(uint64(i) | 1<<63) // node points never have this bit: see newRing
	}
	schemes := []struct {
		name string
		make func(nodes []int) picker
	}{
		{"hash mod N", func(n []int) picker { return modulo(n) }},
		{"ring, 100 points per node", func(n []int) picker { return newRing(n, 100) }},
		{"ring, 1,000 points per node", func(n []int) picker { return newRing(n, 1000) }},
		{"rendezvous", func(n []int) picker { return rendezvous(n) }},
		{"jump", func(n []int) picker { return jump(n) }},
		{"Maglev table, 65,537 entries", func(n []int) picker { return newMaglev(n) }},
		{"16,384 slots, assigned", nil},
	}
	sizes := []int{10, 100, 1000}
	type row struct{ fullest, add, remove, ns, kib float64 }
	rows := make([][]row, len(schemes))
	var wg sync.WaitGroup
	pickers := make([][]picker, len(schemes))
	for s, scheme := range schemes {
		rows[s], pickers[s] = make([]row, len(sizes)), make([]picker, len(sizes))
		for c, n := range sizes {
			wg.Go(func() {
				nodes := sequence(n)
				without := slices.Delete(slices.Clone(nodes), n/2, n/2+1)
				var now, more, less picker
				if scheme.make == nil {
					base := newSlots(n)
					now, more, less = base, base.give(sequence(n+1)), base.give(without)
				} else {
					now, more, less = scheme.make(nodes), scheme.make(sequence(n+1)), scheme.make(without)
				}
				count := make([]int, n)
				for _, h := range hs {
					count[now.pick(h)]++
				}
				pickers[s][c] = now
				rows[s][c] = row{
					fullest: float64(slices.Max(count)) * float64(n) / keys,
					add:     moved(hs, now, more), remove: moved(hs, now, less),
					kib: float64(now.bytes()) / 1024,
				}
			})
		}
	}
	wg.Wait()
	sink := 0
	for c := range sizes { // times one after the other, in turns, best of three
		for range 3 {
			for s := range schemes {
				p, n := pickers[s][c], 200_000
				if s == 3 {
					n = 200_000 / (1 + sizes[c]/100)
				}
				start := time.Now()
				for _, h := range hs[:n] {
					sink += p.pick(h)
				}
				ns := float64(time.Since(start).Nanoseconds()) / float64(n)
				if r := &rows[s][c]; r.ns == 0 || ns < r.ns {
					r.ns = ns
				}
			}
		}
	}
	for c, n := range sizes {
		fmt.Printf("%d nodes, %d keys; at least %.1f%% must move when one is added, %.1f%% when one is removed\n", n, keys, 100/float64(n+1), 100/float64(n))
		fmt.Printf("  %-32s %18s %14s %22s %12s %10s\n", "", "fullest / average", "moved: added", "removed, in the middle", "lookup", "memory")
		for s, scheme := range schemes {
			r := rows[s][c]
			fmt.Printf("  %-32s %18.2f %13.1f%% %21.1f%% %9.0f ns %6.0f KiB\n", scheme.name, r.fullest, r.add, r.remove, r.ns, r.kib)
		}
		fmt.Println()
	}

	fmt.Println("Bounded loads: 10,000 requests in progress on 20 nodes; the most popular of 100,000 keys has 9% of them")
	const inFlight, nodes, population = 10_000, 20, 100_000
	r := rand.New(rand.NewPCG(8, uint64(bits.Len(uint(sink))&0)))
	cum, sum := make([]float64, population), 0.0
	for k := range cum {
		sum += math.Pow(float64(k+1), -0.99)
		cum[k] = sum
	}
	requests := make([]uint64, inFlight)
	top := 0
	for i := range requests {
		k := sort.SearchFloat64s(cum, r.Float64()*sum)
		if k == 0 {
			top++
		}
		requests[i] = mix(uint64(k) + 1<<50)
	}
	fmt.Printf("  (%.1f%% measured)\n  %-28s %18s %22s %26s\n", 100*float64(top)/inFlight, "limit per node", "fullest / average", "not at the first node", "nodes that hold the top key")
	rg := newRing(sequence(nodes), 200)
	for _, c := range []float64{math.Inf(1), 2, 1.5, 1.25, 1.1} {
		load, elsewhere, holders := make([]int, nodes), 0, map[int]bool{}
		most := math.Ceil(c * inFlight / nodes)
		for _, h := range requests {
			at := rg.next(h)
			home := rg[at].node
			for float64(load[rg[at].node]) >= most {
				at = (at + 1) % len(rg)
			}
			n := rg[at].node
			load[n]++
			if n != home {
				elsewhere++
			}
			if h == mix(1<<50) {
				holders[n] = true
			}
		}
		name := "none"
		if !math.IsInf(c, 1) {
			name = fmt.Sprintf("%.2f × average", c)
		}
		fmt.Printf("  %-28s %18.2f %21.1f%% %26d\n", name, float64(slices.Max(load))*nodes/inFlight, 100*float64(elsewhere)/inFlight, len(holders))
	}
}
