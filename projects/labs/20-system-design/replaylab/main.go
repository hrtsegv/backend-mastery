// Command replaylab applies eight rate limits to the same hour of traffic from 5,000
// customers, and counts who would have been refused. It's a dry run, as you'd do it with your
// own access log before you switch a limit on.
//
//	go run ./20-system-design/replaylab    # 3 s
package main

import (
	"container/heap"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
)

const hour = 3600.0 // seconds; everything below is in seconds

// ---- the customers

type kind int

const (
	website kind = iota
	steady
	export
	broken
	scraper
	nKinds
)

var kinds = [nKinds]struct {
	name  string
	n     int
	good  bool
	hours func(r *rand.Rand) []call
}{
	// Somebody opens a page, and the browser sends 8 to 60 requests at once.
	website: {"websites, people click", 3000, true, func(r *rand.Rand) []call {
		perSecond := 0.004 * math.Exp(r.NormFloat64()*1.3) // pages: one every 4 minutes, typically
		var out []call
		for at := r.ExpFloat64() / perSecond; at < hour; at += r.ExpFloat64() / perSecond {
			for range 8 + r.IntN(53) {
				out = append(out, call{at + 0.3*r.Float64(), length(r)})
			}
		}
		return out
	}},
	// A server sends what comes in, evenly.
	steady: {"servers, evenly", 1200, true, func(r *rand.Rand) []call {
		perSecond := 0.4 * math.Exp(r.NormFloat64()*1.1)
		var out []call
		for at := r.ExpFloat64() / perSecond; at < hour; at += r.ExpFloat64() / perSecond {
			out = append(out, call{at, length(r)})
		}
		return out
	}},
	// Once an hour, everything that's new, as fast as the answers come.
	export: {"exports, once an hour", 750, true, func(r *rand.Rand) []call {
		n := int(1500 * math.Exp(r.NormFloat64()*1.0))
		return loop(r, []float64{0, r.Float64() * 1800}[r.IntN(2)], hour, []int{4, 8, 16, 32}[r.IntN(4)], n)
	}},
	// A bug: every error is repeated at once.
	broken: {"a loop by mistake", 40, false, func(r *rand.Rand) []call {
		start := r.Float64() * 0.7 * hour
		return loop(r, start, start+300+r.ExpFloat64()*1200, 5+r.IntN(30), math.MaxInt)
	}},
	scraper: {"copies everything", 10, false, func(r *rand.Rand) []call {
		return loop(r, 0, hour, 10+r.IntN(60), math.MaxInt)
	}},
}

type call struct{ at, takes float64 }

func length(r *rand.Rand) float64 { return 0.04 * math.Exp(r.NormFloat64()*0.7) }

// loop: some connections, each sends the next request as soon as it has its answer.
func loop(r *rand.Rand, start, end float64, connections, n int) []call {
	free := make([]float64, connections)
	for i := range free {
		free[i] = start
	}
	var out []call
	for len(out) < n {
		c := 0
		for i := range free {
			if free[i] < free[c] {
				c = i
			}
		}
		if free[c] >= end {
			break
		}
		t := length(r)
		out = append(out, call{free[c], t})
		free[c] += t + 0.002
	}
	return out
}

// ---- the rules. Each one returns how many calls it refuses.

type rule struct {
	name    string
	refuses func(calls []call) int
}

// window counts per calendar minute (or second).
func window(limit int, per float64) func([]call) int {
	return func(calls []call) (refused int) {
		now, used := -1.0, 0
		for _, c := range calls {
			if w := math.Floor(c.at / per); w != now {
				now, used = w, 0
			}
			if used == limit {
				refused++
				continue
			}
			used++
		}
		return refused
	}
}

type limiter struct {
	rate, burst float64 // 0: no bucket
	parallel    int     // 0: no limit
}

func (l limiter) refuses(calls []call) (refused int) {
	level, last := 0.0, 0.0 // how full the bucket is with what has been used
	var open ends
	for _, c := range calls {
		if l.parallel > 0 {
			for len(open) > 0 && open[0] <= c.at {
				heap.Pop(&open)
			}
			if len(open) == l.parallel {
				refused++
				continue
			}
		}
		if l.rate > 0 {
			level = max(0, level-(c.at-last)*l.rate)
			last = c.at
			if level+1 > l.burst {
				refused++
				continue
			}
			level++
		}
		if l.parallel > 0 {
			heap.Push(&open, c.at+c.takes)
		}
	}
	return refused
}

type ends []float64

func (e ends) Len() int           { return len(e) }
func (e ends) Less(i, j int) bool { return e[i] < e[j] }
func (e ends) Swap(i, j int)      { e[i], e[j] = e[j], e[i] }
func (e *ends) Push(x any)        { *e = append(*e, x.(float64)) }
func (e *ends) Pop() any {
	x := (*e)[len(*e)-1]
	*e = (*e)[:len(*e)-1]
	return x
}

var rules = []rule{
	{"100 per minute", window(100, 60)},
	{"1,000 per minute", window(1000, 60)},
	{"17 per second", window(17, 1)},
	{"bucket: 17/s, 17 at once", limiter{rate: 17, burst: 17}.refuses},
	{"bucket: 17/s, 200 at once", limiter{rate: 17, burst: 200}.refuses},
	{"bucket: 17/s, 5,000 at once", limiter{rate: 17, burst: 5000}.refuses},
	{"40 in parallel", limiter{parallel: 40}.refuses},
	{"17/s, 5,000; 40 in parallel", limiter{rate: 17, burst: 5000, parallel: 40}.refuses},
}

// need returns how large a bucket must be so that nothing is refused.
func need(calls []call, rate float64) float64 {
	level, last, most := 0.0, 0.0, 0.0
	for _, c := range calls {
		level = max(0, level-(c.at-last)*rate) + 1
		last = c.at
		most = max(most, level)
	}
	return most
}

var rates = []float64{1, 5, 17, 50, 200}

type report struct {
	kind    kind
	calls   int
	refused []int
	need    []float64
	busiest int // calls in the busiest second
}

func look(k kind, seed uint64) report {
	calls := kinds[k].hours(rand.New(rand.NewPCG(uint64(k)+1, seed)))
	slices.SortFunc(calls, func(a, b call) int {
		switch {
		case a.at < b.at:
			return -1
		case a.at > b.at:
			return 1
		}
		return 0
	})
	r := report{kind: k, calls: len(calls)}
	for _, l := range rules {
		r.refused = append(r.refused, l.refuses(calls))
	}
	for _, rate := range rates {
		r.need = append(r.need, need(calls, rate))
	}
	from := 0
	for i := range calls {
		for calls[i].at-calls[from].at >= 1 {
			from++
		}
		r.busiest = max(r.busiest, i-from+1)
	}
	return r
}

func main() {
	type job struct {
		k    kind
		seed uint64
	}
	jobs := make(chan job)
	var mu sync.Mutex
	var all []report
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for j := range jobs {
				r := look(j.k, j.seed)
				mu.Lock()
				all = append(all, r)
				mu.Unlock()
			}
		})
	}
	for k := range nKinds {
		for i := range kinds[k].n {
			jobs <- job{k, uint64(i)}
		}
	}
	close(jobs)
	wg.Wait()

	fmt.Println("1. One hour of traffic")
	fmt.Printf("   %-24s %9s %13s %15s %17s\n", "", "customers", "requests", "per second,", "in their busiest")
	fmt.Printf("   %-24s %9s %13s %15s %17s\n", "", "", "", "median customer", "second")
	goodCustomers, goodCalls, badCalls := 0, 0, 0
	for k := range nKinds {
		var perSecond, busiest []int
		sum := 0
		for _, r := range all {
			if r.kind == k {
				sum += r.calls
				perSecond = append(perSecond, r.calls)
				busiest = append(busiest, r.busiest)
			}
		}
		slices.Sort(perSecond)
		slices.Sort(busiest)
		fmt.Printf("   %-24s %9d %13s %15.2f %17d\n", kinds[k].name, kinds[k].n, group(sum), float64(perSecond[len(perSecond)/2])/hour, busiest[len(busiest)/2])
		if kinds[k].good {
			goodCustomers += kinds[k].n
			goodCalls += sum
		} else {
			badCalls += sum
		}
	}
	fmt.Printf("   The last two groups are 1%% of the customers and %.0f%% of the requests.\n", 100*float64(badCalls)/float64(badCalls+goodCalls))

	fmt.Printf("\n2. Who would have been refused? (%s good customers)\n", group(goodCustomers))
	fmt.Printf("   %-30s %9s %8s %8s %12s\n", "", "websites", "servers", "exports", "of the bad")
	fmt.Printf("   %-30s %9s %8s %8s %12s\n", "", "hit", "hit", "hit", "requests")
	for i, l := range rules {
		var hit [nKinds]int
		badRefused := 0
		for _, r := range all {
			if r.refused[i] > 0 {
				hit[r.kind]++
			}
			if !kinds[r.kind].good {
				badRefused += r.refused[i]
			}
		}
		fmt.Printf("   %-30s %9d %8d %8d %11.0f%%\n", l.name, hit[website], hit[steady], hit[export], 100*float64(badRefused)/float64(badCalls))
	}

	fmt.Println("\n3. How large must the bucket be, so that a good customer never notices it?")
	fmt.Printf("   %-12s %9s %9s %9s %9s\n", "rate", "half of", "99%", "99.9%", "all")
	for i, rate := range rates {
		var n []float64
		for _, r := range all {
			if kinds[r.kind].good {
				n = append(n, r.need[i])
			}
		}
		slices.Sort(n)
		at := func(q float64) string { return group(int(math.Ceil(n[min(len(n)-1, int(q*float64(len(n))))]))) }
		fmt.Printf("   %-12s %9s %9s %9s %9s\n", fmt.Sprintf("%.0f per s", rate), at(.5), at(.99), at(.999), at(1))
	}
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
