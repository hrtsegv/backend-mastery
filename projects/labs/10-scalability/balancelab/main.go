// Command balancelab compares load-balancing algorithms: with equal servers, with a
// slow one, with one that fails quickly, and with information that is out of date.
// 20 servers with 8 workers each; a request takes 10 ms on average. Virtual time.
//
//	go run ./10-scalability/balancelab      # about 20 s, no server needed
package main

import (
	"fmt"
	"math"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	servers, workers = 20, 8
	work             = 0.010
	seconds          = 60.0
	warmup           = 5.0
)

// view is what one balancer knows: only its own requests.
type view struct {
	inFlight [servers]int
	latency  [servers]float64 // smoothed
	turn     int
}

type policy struct {
	name string
	pick func(s *sim.Sim, v *view) int
}

func two(s *sim.Sim, cost func(i int) float64) int {
	a := s.Rand.IntN(servers)
	b := s.Rand.IntN(servers - 1)
	if b >= a {
		b++
	}
	if cost(b) < cost(a) {
		return b
	}
	return a
}

func least(s *sim.Sim, cost func(i int) float64) int {
	best, found, ties := math.Inf(1), 0, 0
	for i := range servers {
		switch c := cost(i); {
		case c < best:
			best, found, ties = c, i, 1
		case c == best: // equal ones by chance, not always the first
			if ties++; s.Rand.IntN(ties) == 0 {
				found = i
			}
		}
	}
	return found
}

var policies = []policy{
	{"random", func(s *sim.Sim, _ *view) int { return s.Rand.IntN(servers) }},
	{"round robin", func(_ *sim.Sim, v *view) int { v.turn = (v.turn + 1) % servers; return v.turn }},
	{"least requests in progress", func(s *sim.Sim, v *view) int {
		return least(s, func(i int) float64 { return float64(v.inFlight[i]) })
	}},
	{"better of two, by requests", func(s *sim.Sim, v *view) int {
		return two(s, func(i int) float64 { return float64(v.inFlight[i]) })
	}},
	{"better of two, by latency × requests", func(s *sim.Sim, v *view) int {
		return two(s, func(i int) float64 { return v.latency[i] * float64(v.inFlight[i]+1) })
	}},
}

type setup struct {
	balancers  int
	load       float64
	slow       float64 // server 0 needs this many times as long (0: as long as the others)
	failing    bool    // server 0 answers every request with an error after 0.5 ms
	punish     bool    // an error counts as a latency of one second
	staleEvery float64 // all balancers see the true totals, but only as of the last refresh
}

type outcome struct{ p50, p99, wait99, toFirst, failed float64 }

func run(seed uint64, p policy, c setup) outcome {
	s := sim.New(seed)
	st := make([]*sim.Station, servers)
	for i := range st {
		st[i] = s.Station(workers)
	}
	views := make([]*view, c.balancers)
	for i := range views {
		views[i] = &view{turn: s.Rand.IntN(servers)}
		for j := range servers {
			views[i].latency[j] = work
		}
	}
	truth, board := &view{}, &view{}
	if c.staleEvery > 0 {
		var refresh func()
		refresh = func() { *board = *truth; s.After(c.staleEvery, refresh) }
		refresh()
	}
	times, waits, all, first, failed := &sim.Sample{}, &sim.Sample{}, 0, 0, 0
	s.Arrivals(func(float64) float64 { return c.load * servers * workers / work }, func() {
		v := views[s.Rand.IntN(len(views))]
		known := v
		if c.staleEvery > 0 {
			known = board
		}
		i, at := p.pick(s, known), s.Now()
		v.inFlight[i]++
		truth.inFlight[i]++
		counts := at > warmup
		if counts {
			all++
			if i == 0 {
				first++
			}
		}
		w := s.Rand.ExpFloat64() * work
		if i == 0 && c.slow > 0 {
			w *= c.slow
		}
		finish := func(bad bool) {
			took := s.Now() - at
			v.inFlight[i]--
			truth.inFlight[i]--
			seen := took
			if bad && c.punish {
				seen = 1
			}
			if seen > v.latency[i] {
				v.latency[i] = seen // bad news counts at once, good news slowly
			} else {
				v.latency[i] += (seen - v.latency[i]) * 0.05
			}
			if counts {
				if bad {
					failed++
				} else {
					times.Add(took)
					waits.Add(took - w)
				}
			}
		}
		if i == 0 && c.failing {
			s.After(0.0005, func() { finish(true) })
			return
		}
		st[i].Do(w, func() { finish(false) })
	})
	s.Run(seconds)
	return outcome{1000 * times.Q(0.5), 1000 * times.Q(0.99), 1000 * waits.Q(0.99), 100 * float64(first) / float64(all), 100 * float64(failed) / float64(all)}
}

func table[T any](rows, cols int, f func(r, c int) T) [][]T {
	out, wg := make([][]T, rows), sync.WaitGroup{}
	for r := range rows {
		out[r] = make([]T, cols)
		for c := range cols {
			wg.Go(func() { out[r][c] = f(r, c) })
		}
	}
	wg.Wait()
	return out
}

func main() {
	cases := []struct {
		name string
		setup
	}{
		{"all equal", setup{balancers: 10, load: 0.7}},
		{"server 1 four times slower", setup{balancers: 10, load: 0.7, slow: 4}},
	}
	x := table(len(policies), len(cases), func(r, c int) outcome { return run(uint64(10*r+c), policies[r], cases[c].setup) })
	fmt.Printf("1. 10 balancers, 70%% load; each one knows only its own requests\n   %-38s %16s %36s\n", "", "all equal", "server 1 is four times slower")
	fmt.Printf("   %-38s %16s %22s %24s\n", "", "p50 / p99", "p50 / p99", "requests to server 1")
	for r, p := range policies {
		fmt.Printf("   %-38s %16s %22s %23.1f%%\n", p.name, fmt.Sprintf("%.0f / %.0f ms", x[r][0].p50, x[r][0].p99),
			fmt.Sprintf("%.0f / %.0f ms", x[r][1].p50, x[r][1].p99), x[r][1].toFirst)
	}

	fmt.Println("\n2. The number of balancers: p99 of the waiting time in ms, all servers equal, 85% load")
	counts := []int{1, 10, 100, 1000}
	y := table(len(policies), len(counts), func(r, c int) outcome {
		return run(uint64(100+10*r+c), policies[r], setup{balancers: counts[c], load: 0.85})
	})
	fmt.Printf("   %-38s", "balancers")
	for _, n := range counts {
		fmt.Printf("%8d", n)
	}
	for r, p := range policies {
		fmt.Printf("\n   %-38s", p.name)
		for c := range counts {
			fmt.Printf("%8.0f", y[r][c].wait99)
		}
	}

	fmt.Println("\n\n3. Server 1 answers every request with an error after 0.5 ms: share of all requests that fail, 70% load")
	few := []int{1, 10, 100}
	f := table(len(policies), 2*len(few), func(r, c int) outcome {
		return run(uint64(400+10*r+c), policies[r], setup{balancers: few[c%len(few)], load: 0.7, failing: true, punish: c >= len(few)})
	})
	fmt.Printf("   %-38s %24s %34s\n   %-38s", "", "as it is", "an error counts as 1 s", "balancers")
	for range 2 {
		for _, n := range few {
			fmt.Printf("%9d", n)
		}
		fmt.Print("      ")
	}
	for r, p := range policies {
		fmt.Printf("\n   %-38s", p.name)
		for c := range 2 * len(few) {
			fmt.Printf("%8.1f%%", f[r][c].failed)
			if c == len(few)-1 {
				fmt.Print("      ")
			}
		}
	}

	fmt.Println("\n\n4. Everybody sees the true totals, but refreshed only now and then: p99 in ms, 70% load")
	ages := []float64{0.0001, 0.01, 0.1, 1}
	z := table(2, len(ages), func(r, c int) outcome {
		return run(uint64(200+10*r+c), policies[2+r], setup{balancers: 10, load: 0.7, staleEvery: ages[c]})
	})
	fmt.Printf("   %-38s", "refreshed every")
	for _, a := range ages {
		fmt.Printf("%10s", fmt.Sprintf("%g ms", a*1000))
	}
	for r, name := range []string{"the least loaded", "better of two random ones"} {
		fmt.Printf("\n   %-38s", name)
		for c := range ages {
			fmt.Printf("%10.0f", z[r][c].p99)
		}
	}
	rnd := run(300, policies[0], setup{balancers: 10, load: 0.7})
	fmt.Printf("\n   %-38s%10.0f\n", "random, which needs no information", rnd.p99)
}
