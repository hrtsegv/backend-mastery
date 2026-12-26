// Command retrylab sends purchases through a chain of services while the bank at its end
// is slow, and compares what the users are told with what the bank did. Virtual time.
//
//	go run ./11-distributed-foundations/retrylab      # about 2 s, no server needed
package main

import (
	"fmt"
	"sync"

	"backend-mastery/labs/internal/sim"
)

// policy describes the chain app -> gateway -> orders -> payments -> bank.
type policy struct {
	name     string
	timeouts [4]float64 // for each attempt of app, gateway, orders, payments
	attempts [4]int
	deadline float64 // for the whole purchase, passed along the chain; 0: none
	key      bool    // the bank executes each key once
	ask      bool    // after a timeout, the app asks for the result until it is known
}

var policies = []policy{
	{"1 s and 3 attempts in every service", [4]float64{1, 1, 1, 1}, [4]int{3, 3, 3, 3}, 0, false, false},
	{"3 attempts at the end only, timeouts 8, 4, 2, 1 s", [4]float64{8, 4, 2, 1}, [4]int{1, 1, 1, 3}, 0, false, false},
	{"the same with 3.3, 3.2, 3.1, 1 s", [4]float64{3.3, 3.2, 3.1, 1}, [4]int{1, 1, 1, 3}, 0, false, false},
	{"deadline of 4 s for all, 3 attempts at the end", [4]float64{4, 4, 4, 1}, [4]int{1, 1, 1, 3}, 4, false, false},
	{"... and an idempotency key", [4]float64{4, 4, 4, 1}, [4]int{1, 1, 1, 3}, 4, true, false},
	{"... and the app asks what became of it", [4]float64{4, 4, 4, 1}, [4]int{1, 1, 1, 3}, 4, true, true},
}

type purchase struct {
	calls, charged int
	answered       bool // the user has seen a result
	success        bool
	running        int // executions in the bank
	stored         bool
	late           int // bank calls that began after the user had seen the result
}

// bank answers after a while. Whoever hangs up doesn't stop it.
func bank(s *sim.Sim, p policy, x *purchase, done func()) {
	x.calls++
	if x.answered {
		x.late++
	}
	took := s.Rand.ExpFloat64() * 0.080
	if s.Rand.Float64() < 0.30 {
		took = 1 + 5*s.Rand.Float64()
	}
	if p.key && x.stored {
		took = 0.005 // the result is known already
	}
	x.running++
	s.After(took, func() {
		x.running--
		if !p.key || !x.stored {
			x.charged++
			x.stored = true
		}
		done()
	})
}

// call lets service i do its work: up to n attempts to reach the next one.
func call(s *sim.Sim, p policy, i int, deadline float64, x *purchase, done func(ok bool)) {
	if i == len(p.timeouts) {
		bank(s, p, x, func() { done(true) })
		return
	}
	var try func(n int)
	try = func(n int) {
		if n == p.attempts[i] {
			done(false)
			return
		}
		wait := p.timeouts[i]
		if deadline > 0 {
			if wait = min(wait, deadline-s.Now()-0.010*float64(i)); wait < 0.050 {
				done(false) // no time left, so don't begin
				return
			}
		}
		over := false
		s.After(0.001, func() {
			call(s, p, i+1, deadline, x, func(ok bool) {
				if over {
					return // the caller has given up long ago
				}
				over = true
				if ok {
					done(true)
				} else {
					try(n + 1)
				}
			})
		})
		s.After(wait, func() {
			if !over {
				over = true
				try(n + 1)
			}
		})
	}
	try(0)
}

type result struct {
	paid, clean, ghost, unknown, twice, calls, late, p99 float64
	most                                                 int
}

func run(p policy, seed uint64) result {
	const n = 20_000
	s := sim.New(seed)
	purchases, times := make([]*purchase, n), &sim.Sample{}
	for i := range purchases {
		x := &purchase{}
		purchases[i] = x
		s.After(float64(i)*0.01, func() {
			start, deadline := s.Now(), 0.0
			if p.deadline > 0 {
				deadline = start + p.deadline
			}
			finish := func(ok bool) {
				x.answered, x.success = true, ok
				times.Add(s.Now() - start)
			}
			call(s, p, 0, deadline, x, func(ok bool) {
				if ok || !p.ask {
					finish(ok)
					return
				}
				// "We are checking your payment": ask until nothing is running any more.
				var poll func()
				poll = func() {
					if x.stored || x.running == 0 {
						finish(x.stored)
						return
					}
					s.After(0.5, poll)
				}
				poll()
			})
		})
	}
	s.Run(n*0.01 + 300)
	r := result{p99: times.Q(0.99)}
	for _, x := range purchases {
		switch {
		case x.success:
			r.paid++
		case x.charged == 0:
			r.clean++
		default:
			r.ghost++
		}
		if x.charged > 1 {
			r.twice++
		}
		r.most = max(r.most, x.charged)
		r.calls += float64(x.calls)
		r.late += float64(x.late)
	}
	for _, v := range []*float64{&r.paid, &r.clean, &r.ghost, &r.twice} {
		*v *= 100.0 / n
	}
	r.calls /= n
	r.late /= n
	return r
}

func main() {
	fmt.Println("The bank usually answers in 80 ms, but 30% of the calls take 1 to 6 s. It can't be interrupted. 20,000 purchases")
	fmt.Printf("%-52s %9s %14s %14s %9s %6s %11s %8s\n", "", "told", "told \"failed\"", "told \"failed\"", "charged", "", "bank calls", "p99 of")
	fmt.Printf("%-52s %9s %14s %14s %9s %6s %11s %8s\n", "app -> gateway -> orders -> payments -> bank", "\"paid\"", "and not paid", "but charged", "twice+", "most", "per order", "the app")
	out, wg := make([]result, len(policies)), sync.WaitGroup{}
	for i, p := range policies {
		wg.Go(func() { out[i] = run(p, 7) })
	}
	wg.Wait()
	for i, r := range out {
		fmt.Printf("%-52s %8.1f%% %13.1f%% %13.1f%% %8.1f%% %6d %11.2f %6.1f s\n", policies[i].name, r.paid, r.clean, r.ghost, r.twice, r.most, r.calls, r.p99)
	}
	fmt.Printf("\nWith the first policy, %.2f bank calls per order begin after the user has already seen a result.\n", out[0].late)
	fmt.Println("If the bank doesn't answer at all, one click can cause this many calls: 3 × 3 × 3 × 3 =", 3*3*3*3)
}
