// hour computes the hour of the Stage 1 grand checkpoint in a few seconds: one
// instance with a pool of connections, a queue in front of it, and a pool that
// loses one connection every so often. There is no network in it. It produced the
// timeline in the checkpoint, and it is there to check your answers to Part 2.
//
//	go run ./03-networking/grandlab/hour
//	go run ./03-networking/grandlab/hour -pool 256
//	go run ./03-networking/grandlab/hour -rate 800 -every 37.5s
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"
)

var (
	rate     = flag.Float64("rate", 400, "requests per second")
	latency  = flag.Duration("latency", 40*time.Millisecond, "mean latency of rates")
	pool     = flag.Int("pool", 64, "size of the connection pool")
	every    = flag.Duration("every", 75*time.Second, "time between two lost connections")
	patience = flag.Duration("patience", 10*time.Second, "the balancer gives up after this")
)

type minute struct {
	took              []float64 // seconds, by the minute of arrival
	calls             int       // requests that reached rates
	usable            int
	inside, abandoned int // at the end of the minute
}

func main() {
	flag.Parse()
	rng := rand.New(rand.NewPCG(1, 1))
	mean, giveUp := latency.Seconds(), patience.Seconds()
	type job struct{ arrived, ends float64 }
	var queue []float64 // arrival times, oldest first
	var running []job
	var log []minute
	usable := func(t float64) int { return max(0, *pool-int(t/every.Seconds())) }
	at := func(t float64) *minute {
		for len(log) <= int(t/60) {
			log = append(log, minute{})
		}
		return &log[int(t/60)]
	}

	nextArrival, nextMinute, allFail := rng.ExpFloat64() / *rate, 60.0, 0
	for allFail < 3 {
		first := -1 // the running job that ends first
		for i := range running {
			if first < 0 || running[i].ends < running[first].ends {
				first = i
			}
		}
		var now float64
		switch {
		case nextMinute <= nextArrival && (first < 0 || nextMinute <= running[first].ends):
			now = nextMinute
			m := at(now - 1)
			m.usable = usable(now)
			m.inside = len(queue) + len(running)
			for _, a := range queue {
				if now-a > giveUp {
					m.abandoned++
				}
			}
			for _, j := range running {
				if now-j.arrived > giveUp {
					m.abandoned++
				}
			}
			if m.calls > 0 && len(m.took) == 0 {
				allFail++ // nothing that arrived in this minute has been answered yet
			}
			nextMinute += 60
		case first >= 0 && running[first].ends <= nextArrival:
			now = running[first].ends
			m := at(running[first].arrived)
			m.took = append(m.took, now-running[first].arrived+0.003)
			running = slices.Delete(running, first, first+1)
		default:
			now = nextArrival
			queue = append(queue, now)
			at(now)
			nextArrival += rng.ExpFloat64() / *rate
		}
		for len(queue) > 0 && len(running) < usable(now) {
			running = append(running, job{queue[0], now + mean*(0.6+0.8*rng.Float64())})
			queue = queue[1:]
			at(now).calls++
		}
	}
	// Whoever is still inside has waited too long or is about to.
	for _, a := range queue {
		at(a).took = append(at(a).took, giveUp)
	}
	for _, j := range running {
		at(j.arrived).took = append(at(j.arrived).took, giveUp)
	}

	fmt.Printf("%g requests/s, rates answers in %v, pool %d, one connection lost every %v\n\n", *rate, *latency, *pool, *every)
	fmt.Printf("%6s | %7s %7s %6s | %9s | %6s %7s %9s\n", "", "p50", "p99", "504s", "calls to", "usable", "in the", "abandoned")
	fmt.Printf("%6s | %7s %7s %6s | %9s | %6s %7s %9s\n", "minute", "ms", "ms", "/s", "rates /s", "conns", "service", "by client")
	base := 0.0
	for i, m := range log[:len(log)-1] {
		slices.Sort(m.took)
		late := 0
		for _, t := range m.took {
			if t >= giveUp {
				late++
			}
		}
		p := func(q float64) float64 { return 1000 * min(giveUp, m.took[int(q*float64(len(m.took)-1))]) }
		if i == 0 {
			base = p(0.99)
		}
		if p(0.99) < 1.05*base && (i+1)%10 != 0 {
			continue
		}
		fmt.Printf("%6d | %7.0f %7.0f %6.0f | %9.0f | %6d %7d %9d\n", i+1, p(0.5), p(0.99), float64(late)/60,
			float64(m.calls)/60, m.usable, m.inside, m.abandoned)
	}
}
