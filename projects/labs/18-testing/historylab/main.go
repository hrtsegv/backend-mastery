// Command historylab records what clients of a small replicated register see while things
// break, and decides whether one copy could explain it. Which fault shows which error? How
// fast can it be checked? And what remains of 200 events if you leave out what isn't needed?
//
//	go run ./18-testing/historylab    # 30 s
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anishathalye/porcupine"
)

const length = 1000.0 // ms

// nemesis makes a plan: 60 operations, and faults of the given kinds.
func nemesis(seed uint64, faults int, kinds ...string) plan {
	r := rand.New(rand.NewPCG(seed, 5))
	p := plan{seed: seed, own: true}
	for i := range 60 {
		kind := "read"
		if r.IntN(3) == 0 {
			kind = "write"
		}
		p.events = append(p.events, event{id: i + 1, at: r.Float64() * length, kind: kind})
	}
	if len(kinds) > 0 {
		for i := range faults {
			at := r.Float64() * length
			p.events = append(p.events, event{id: 100 + i, at: at, kind: kinds[r.IntN(len(kinds))], node: r.IntN(3), until: at + 20 + r.Float64()*130})
		}
	}
	return p
}

var worlds = []struct {
	name  string
	kinds []string
}{
	{"no faults", nil},
	{"a node is cut off", []string{"cut"}},
	{"a node is slow", []string{"slow"}},
	{"a node restarts", []string{"crash"}},
	{"all of them", []string{"cut", "slow", "crash"}},
}

func parallel(n int, f func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := int(next.Add(1)); i <= n; i = int(next.Add(1)) {
				f(i)
			}
		})
	}
	wg.Wait()
}

func main() {
	const runs = 5000
	fmt.Printf("1. Impossible histories among %d (60 operations each, 8 faults)\n\n%-20s", runs, "")
	bugs := []bug{oneIsEnough, readOne, noWriteBack, clock, forgets, none}
	for _, b := range bugs {
		fmt.Printf("%13s", bugNames[b])
	}
	fmt.Println()
	for _, w := range worlds {
		fmt.Printf("%-20s", w.name)
		for _, b := range bugs {
			var bad atomic.Int64
			parallel(runs, func(i int) {
				if !possible(run(nemesis(uint64(i), 8, w.kinds...), b)) {
					bad.Add(1)
				}
			})
			fmt.Printf("%13d", bad.Load())
		}
		fmt.Println()
	}

	compare()
	speed()
	shorten()
}

// compare checks the fast check: does Porcupine always say the same?
func compare() {
	var same, differ, bad atomic.Int64
	parallel(20_000, func(i int) {
		b := bug(i % 6)
		p := nemesis(uint64(i), 8, "cut", "slow", "crash")
		p.events = p.events[30:] // fewer operations, so that Porcupine has no trouble
		h := run(p, b)
		mine, theirs := possible(h), porcupine.CheckOperations(register, operations(h))
		if mine != theirs {
			differ.Add(1)
			return
		}
		same.Add(1)
		if !mine {
			bad.Add(1)
		}
	})
	fmt.Printf("\n2. The fast check and Porcupine agree on %d histories (%d of them impossible) and differ on %d\n", same.Load(), bad.Load(), differ.Load())
}

// speed measures both with histories of a correct register and many clients at once.
func speed() {
	fmt.Printf("\n3. Time to check 1,000 operations on one key, median of 9\n%10s%16s%16s\n", "clients", "Porcupine", "fast check")
	for _, clients := range []int{2, 5, 10, 15, 20, 50} {
		var slow, fast []time.Duration
		late := 0
		for seed := range 9 {
			h := busy(uint64(seed), clients, 1000)
			start := time.Now()
			if porcupine.CheckOperationsTimeout(register, operations(h), time.Second) == porcupine.Unknown {
				late++
			}
			slow = append(slow, time.Since(start))
			start = time.Now()
			if !possible(h) {
				panic("a correct register")
			}
			fast = append(fast, time.Since(start))
			if late > 4 {
				break // so the median is above the limit
			}
		}
		slices.Sort(slow)
		slices.Sort(fast)
		s := "> 1 s"
		if late <= 4 {
			s = slow[4].Round(10 * time.Microsecond).String()
		}
		fmt.Printf("%10d%16s%16s\n", clients, s, fast[len(fast)/2].Round(time.Microsecond))
	}
}

// busy is the history of a perfect register that always has this many clients.
func busy(seed uint64, clients, n int) []op {
	r := rand.New(rand.NewPCG(seed, uint64(clients)))
	free := make([]float64, clients)
	type point struct {
		at float64
		i  int
	}
	var h []op
	var points []point
	for i := range n {
		c := i % clients
		o := op{id: i + 1, write: r.IntN(5) == 0, value: i + 1, start: free[c] + r.Float64()*0.1}
		o.end = o.start + 0.5 + r.Float64()
		free[c] = o.end
		h = append(h, o)
		points = append(points, point{o.start + (o.end-o.start)*r.Float64(), i})
	}
	slices.SortFunc(points, func(a, b point) int {
		if a.at < b.at {
			return -1
		}
		return 1
	})
	now := 0
	for _, p := range points {
		if h[p.i].write {
			now = h[p.i].value
		} else {
			h[p.i].value = now
		}
	}
	return h
}

// smaller leaves out events as long as the history stays impossible.
func smaller(p plan, b bug) (plan, int) {
	tries := 0
	fails := func(events []event) bool {
		tries++
		q := p
		q.events = events
		return !possible(run(q, b))
	}
	for size := len(p.events) / 2; size >= 1; {
		cut := false
		for i := 0; i+size <= len(p.events); {
			if without := slices.Delete(slices.Clone(p.events), i, i+size); fails(without) {
				p.events, cut = without, true
			} else {
				i += size
			}
		}
		if !cut || size > 1 {
			size /= 2
		}
	}
	return p, tries
}

func shorten() {
	fmt.Println("\n4. Events left after leaving out what isn't needed (68 before), median and range of 40 runs")
	fmt.Printf("%-14s%26s%26s%12s\n", "", "one row of random numbers", "each message its own", "repetitions")
	shortest := map[bug]plan{}
	for _, b := range bugNames[1:] {
		b := bug(slices.Index(bugNames, b))
		cell := map[bool]string{}
		var repeat int
		for _, own := range []bool{false, true} {
			var left, tries []int
			for seed := uint64(1); len(left) < 40; seed++ {
				p := nemesis(seed, 8, "cut", "slow", "crash")
				p.own = own
				if possible(run(p, b)) {
					continue
				}
				small, t := smaller(p, b)
				left, tries = append(left, len(small.events)), append(tries, t)
				if s, ok := shortest[b]; own && (!ok || len(small.events) < len(s.events)) {
					shortest[b] = small
				}
			}
			slices.Sort(left)
			slices.Sort(tries)
			cell[own] = fmt.Sprintf("%d (%d to %d)", left[20], left[0], left[39])
			repeat = tries[20]
		}
		fmt.Printf("%-14s%26s%26s%12d\n", bugNames[b], cell[false], cell[true], repeat)
	}
	fmt.Println("\n5. The shortest one for each error")
	for _, b := range []bug{oneIsEnough, readOne, noWriteBack, clock, forgets} {
		p := shortest[b]
		fmt.Printf("%s\n", bugNames[b])
		for _, e := range p.events {
			if e.until > 0 {
				fmt.Printf("    node %d: %s, %.0f to %.0f ms\n", e.node+1, e.kind, e.at, e.until)
			}
		}
		h := run(p, b)
		slices.SortFunc(h, func(a, b op) int { return int(1000 * (a.start - b.start)) })
		draw(h)
	}
}

func draw(h []op) {
	from, to := math.Inf(1), 0.0
	for _, o := range h {
		from = min(from, o.start)
		if !math.IsInf(o.end, 1) {
			to = max(to, o.end)
		}
	}
	const width = 48
	at := func(t float64) int { return int((min(t, to) - from) / (to - from) * (width - 1)) }
	for _, o := range h {
		name := fmt.Sprintf("read → %d", o.value)
		if o.write {
			name = fmt.Sprintf("write %d", o.value)
		}
		line := []byte(strings.Repeat(" ", width))
		for i := at(o.start); i <= at(o.end); i++ {
			line[i] = '-'
		}
		line[at(o.start)], line[at(o.end)] = '[', ']'
		if math.IsInf(o.end, 1) {
			line[width-1] = '>'
		}
		fmt.Printf("    %-10s %s  %6.1f to %6.1f ms\n", name, line, o.start, o.end)
	}
}
