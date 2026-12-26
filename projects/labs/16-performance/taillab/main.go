// Command taillab simulates a request that asks 20 of 100 servers and needs all the answers. It
// compares ways to shorten the tail, at different loads. Each server works on one part at a time
// and has a queue, so extra copies of a request cost something here. All in virtual time.
//
//	go run ./16-performance/taillab      # about 15 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	servers = 100
	fanout  = 20
	normal  = 0.004 // seconds of work, on average
	slow    = 0.060 // 1% of the parts: a cold cache, a compaction, a collection
	share   = 0.01
	mean    = (1-share)*normal + share*slow
	seconds = 100 // of virtual time
)

type copyOf struct {
	part  *part
	begun bool
}

// part is one of the 20 answers that a request needs. There may be two copies of it.
type part struct {
	done   bool
	copies []*copyOf
	finish func()
	began  func(*copyOf)
}

type server struct {
	busy  bool
	queue sim.Queue[*copyOf]
	load  int // waiting and working, without what has been withdrawn
}

type strategy struct {
	name   string
	hedge  float64 // send a second copy after this time, in seconds. 0: never
	cancel bool    // withdraw the other copy as soon as there is an answer
	budget float64 // at most this share of extra copies. 0: no limit
	tied   bool    // two copies at once. The one that begins first withdraws the other
	two    bool    // ask two servers for their queues, and take the shorter one
	enough int     // answer when this many parts are there. 0: all
}

type result struct{ p50, p99, extra, util float64 }

func work(r *rand.Rand) float64 {
	if r.Float64() < share {
		return slow
	}
	return normal * (0.5 + 0.5*r.ExpFloat64())
}

func run(seed uint64, fan int, rho float64, st strategy) result {
	s := sim.New(seed)
	all := make([]server, servers)
	var lat sim.Sample
	parts, extra, busy := 0, 0, 0.0

	var next func(i int)
	next = func(i int) {
		sv := &all[i]
		for !sv.busy && sv.queue.Len() > 0 {
			c := sv.queue.Pop()
			if c.part == nil { // withdrawn
				continue
			}
			sv.busy, c.begun = true, true
			if c.part.began != nil {
				c.part.began(c)
			}
			d := work(s.Rand)
			busy += d
			s.After(d, func() {
				sv.busy = false
				sv.load--
				if p := c.part; !p.done {
					p.done = true
					p.finish()
				}
				next(i)
			})
		}
	}
	send := func(p *part, not int) int {
		i := s.Rand.IntN(servers)
		if st.two {
			if j := s.Rand.IntN(servers); all[j].load < all[i].load {
				i = j
			}
		}
		if i == not {
			i = (i + 1) % servers
		}
		c := &copyOf{part: p}
		p.copies = append(p.copies, c)
		all[i].load++
		all[i].queue.Push(c)
		next(i)
		return i
	}
	withdraw := func(p *part, except *copyOf) {
		for _, c := range p.copies {
			if c != except && !c.begun && c.part != nil {
				c.part = nil
			}
		}
	}

	s.Arrivals(func(float64) float64 { return rho * servers / mean / float64(fan) }, func() {
		at := s.Now()
		missing := fan
		for range fan {
			parts++
			p := &part{}
			p.finish = func() {
				if st.cancel {
					withdraw(p, nil)
				}
				missing--
				if missing == 0 || st.enough > 0 && fan-missing == st.enough {
					if at > 5 && (st.enough == 0 || fan-missing == st.enough) {
						lat.Add(1000 * (s.Now() - at))
					}
				}
			}
			if st.tied {
				// The message to the other server takes half a millisecond.
				p.began = func(c *copyOf) { s.After(0.0005, func() { withdraw(p, c) }) }
			}
			first := send(p, -1)
			if st.tied && !p.done {
				extra++
				send(p, first)
			}
			if st.hedge > 0 {
				s.After(st.hedge, func() {
					if p.done || st.budget > 0 && float64(extra) > st.budget*float64(parts) {
						return
					}
					extra++
					send(p, first)
				})
			}
		}
	})
	s.Run(seconds)
	return result{lat.Q(.5), lat.Q(.99), 100 * float64(extra) / float64(parts), 100 * busy / seconds / servers}
}

func main() {
	fmt.Printf("%d servers, one part of work takes %.2f ms on average, and 1%% of the parts take %.0f ms\n\n", servers, 1000*mean, 1000*slow)

	fmt.Println("1. How long does the user wait, if a request needs answers from N servers? 40% load, in ms")
	fans := []int{1, 5, 20, 50, 100}
	a := make([]result, len(fans))
	var wg sync.WaitGroup
	for i, n := range fans {
		wg.Go(func() { a[i] = run(uint64(i), n, 0.4, strategy{}) })
	}
	wg.Wait()
	for i, n := range fans {
		fmt.Printf("   N = %-4d p50 %6.1f   p99 %6.1f\n", n, a[i].p50, a[i].p99)
	}

	loads := []float64{0.2, 0.4, 0.6, 0.75, 0.85}
	// The delay was chosen once, at 40% load: the p95 of a single part.
	const delay = 0.018
	list := []strategy{
		{name: "nothing"},
		{name: "hedge after 18 ms", hedge: delay},
		{name: "  and withdraw the loser", hedge: delay, cancel: true},
		{name: "  and at most 5% extra", hedge: delay, cancel: true, budget: 0.05},
		{name: "tied: two at once, one begins", tied: true},
		{name: "the shorter of two queues", two: true},
		{name: "  and hedge, at most 5%", two: true, hedge: delay, cancel: true, budget: 0.05},
		{name: "answer with 19 of 20 parts", enough: 19},
	}
	out := make([][]result, len(list))
	for i, st := range list {
		out[i] = make([]result, len(loads))
		for j, rho := range loads {
			wg.Go(func() { out[i][j] = run(100, fanout, rho, st) })
		}
	}
	wg.Wait()
	table := func(title string, f func(result) string) {
		fmt.Printf("\n%s\n   %-32s", title, "")
		for _, rho := range loads {
			fmt.Printf("%9.0f%%", 100*rho)
		}
		fmt.Println()
		for i, st := range list {
			fmt.Printf("   %-32s", st.name)
			for j := range loads {
				fmt.Printf("%10s", f(out[i][j]))
			}
			fmt.Println()
		}
	}
	table(fmt.Sprintf("2. p99 of a request with %d parts, in ms, by load", fanout), func(r result) string { return fmt.Sprintf("%.0f", r.p99) })
	table("3. p50, in ms", func(r result) string { return fmt.Sprintf("%.0f", r.p50) })
	table("4. Extra copies", func(r result) string { return fmt.Sprintf("%.0f%%", r.extra) })
	table("5. How busy the servers really are", func(r result) string { return fmt.Sprintf("%.0f%%", r.util) })
}
