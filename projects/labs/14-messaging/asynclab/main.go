// Command asynclab simulates a shop that needs four other services for every order: once by
// calling them one after the other, once by putting a message into a queue. What does the
// customer notice when one of the services is slow or down, and what is still to be paid
// afterwards?
//
//	go run ./14-messaging/asynclab      # 3 s, no server needed
package main

import (
	"fmt"

	"backend-mastery/labs/internal/sim"
)

func main() {
	outage()
	drain()
	overload()
}

const (
	rate    = 50.0 // orders per second
	down    = 600.0
	up      = 1200.0
	end     = 3600.0
	timeout = 2.0
)

// outage: the mail service is down for ten minutes.
func outage() {
	fmt.Println("1. 50 orders per second for an hour. The mail service is down from minute 10 to 20")
	fmt.Printf("   %-44s %10s %10s %10s %14s\n", "", "p50", "p99", "failed", "last mail late")

	// Synchronous: payment, stock, mail and statistics, one after the other.
	{
		s := sim.New(1)
		var took sim.Sample
		orders, failed := 0, 0
		work := sim.Exp(0.02)
		s.Arrivals(func(float64) float64 { return rate }, func() {
			if s.Now() > end {
				return
			}
			orders++
			d, bad := 0.0, false
			for i := range 4 {
				if i == 2 && s.Now() >= down && s.Now() < up {
					d, bad = d+timeout, true
					break
				}
				d += work(s.Rand)
			}
			took.Add(d)
			if bad {
				failed++
			}
		})
		s.Run(end)
		row("four calls, timeout 2 s", &took, failed, orders, "-")
	}

	// Asynchronous: payment and stock are called, the rest gets a message.
	{
		s := sim.New(1)
		var took sim.Sample
		orders := 0
		work, publish := sim.Exp(0.02), sim.Exp(0.003)
		var waiting sim.Queue[float64]
		busy, worst := 0, 0.0
		const workers = 4
		var next func()
		next = func() {
			for busy < workers && waiting.Len() > 0 && (s.Now() < down || s.Now() >= up) {
				placed := waiting.Pop()
				busy++
				s.After(work(s.Rand), func() {
					busy--
					worst = max(worst, s.Now()-placed)
					next()
				})
			}
		}
		s.After(up, func() { next() })
		s.Arrivals(func(float64) float64 { return rate }, func() {
			if s.Now() > end {
				return
			}
			orders++
			took.Add(work(s.Rand) + work(s.Rand) + publish(s.Rand))
			waiting.Push(s.Now())
			next()
		})
		s.Run(end)
		row("two calls and one message", &took, 0, orders, fmt.Sprintf("%.0f s", worst))
	}
}

func row(name string, d *sim.Sample, failed, orders int, late string) {
	fmt.Printf("   %-44s %7.0f ms %7.0f ms %8.1f %% %14s\n", name, d.Q(0.5)*1000, d.Q(0.99)*1000, 100*float64(failed)/float64(orders), late)
}

// drain: how long does it take until the queue is empty again?
func drain() {
	fmt.Println("\n2. The same outage of 10 minutes. How long does the queue need afterwards?")
	fmt.Printf("   %-22s %12s %16s %16s %18s\n", "capacity of workers", "utilization", "backlog", "empty after", "computed")
	for _, capacity := range []float64{52.5, 55, 62.5, 75, 100, 200} {
		s := sim.New(2)
		n, peak, empty := 0, 0, -1.0
		var tick func()
		working := false
		tick = func() {
			if n == 0 || s.Now() < up && s.Now() >= down {
				working = false
				if n == 0 && s.Now() > up && empty < 0 {
					empty = s.Now() - up
				}
				return
			}
			working = true
			s.After(s.Rand.ExpFloat64()/capacity, func() { n--; tick() })
		}
		s.After(up, func() { peak = n; tick() })
		s.Arrivals(func(float64) float64 { return rate }, func() {
			n++
			if !working && (s.Now() < down || s.Now() >= up) {
				tick()
			}
		})
		s.Run(40_000)
		fmt.Printf("   %14.1f per s %10.0f %% %16d %12.0f min %14.0f min\n", capacity, 100*rate/capacity, peak, empty/60, rate*(up-down)/(capacity-rate)/60)
	}
}

// overload: demand is above capacity for an hour. A queue moves the problem, it doesn't solve it.
func overload() {
	fmt.Println("\n3. Peak: 60 orders per second for one hour, workers for 50. What does a limit for the queue change?")
	fmt.Printf("   %-30s %14s %18s %14s\n", "limit", "refused", "wait at the end", "longest wait")
	for _, limit := range []int{0, 5000, 500, 50} {
		s := sim.New(3)
		var q sim.Queue[float64]
		busy := false
		refused, total, longest, last := 0, 0, 0.0, 0.0
		var next func()
		next = func() {
			if q.Len() == 0 {
				busy = false
				return
			}
			busy = true
			at := q.Pop()
			last = s.Now() - at
			longest = max(longest, last)
			s.After(s.Rand.ExpFloat64()/50, next)
		}
		s.Arrivals(func(float64) float64 { return 60 }, func() {
			total++
			if limit > 0 && q.Len() >= limit {
				refused++
				return
			}
			q.Push(s.Now())
			if !busy {
				next()
			}
		})
		s.Run(3600)
		name := "none"
		if limit > 0 {
			name = fmt.Sprint(limit)
		}
		fmt.Printf("   %-30s %12.1f %% %16.1f s %12.1f s\n", name, 100*float64(refused)/float64(total), last, longest)
	}
}
