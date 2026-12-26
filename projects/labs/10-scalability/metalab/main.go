// Command metalab lets a service lose most of its capacity for a while and gives it
// back. Whether the system recovers depends on the load, on how long the trouble
// lasted, and on what callers do when they get no answer. Virtual time.
//
//	go run ./10-scalability/metalab      # about 20 s, no server needed
package main

import (
	"fmt"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	workers = 10
	work    = 0.010 // so 1,000 requests per second
	patient = 1.0   // seconds until a caller gives up and perhaps tries again
	start   = 20.0  // the trouble begins
)

type system struct {
	name     string
	attempts int     // per request, the first one included
	budget   float64 // retries allowed, as a share of first attempts (0: no budget)
	skip     bool    // the server leaves out requests whose caller has given up ...
	margin   float64 // ... or will do so within this time
	queue    int     // most requests that wait (0: no limit)
	backoff  float64 // mean pause before a retry, seconds
	// what somebody does during the incident, at the time `act`
	act     float64
	capAdd  int     // more workers
	restart bool    // all waiting work is lost
	shed    float64 // share of first attempts that is refused at the edge ...
	shedFor float64 // ... for this long
	noRetry bool
}

type attempt struct {
	at, until float64
	answered  *bool
}

type second struct{ first, sent, ok, wasted, waiting int }

// run returns what happened in each second. The capacity falls to `left` of its
// value for `trouble` seconds.
func run(seed uint64, y system, rate, trouble, left, length float64) []second {
	s := sim.New(seed)
	out := make([]second, int(length)+1)
	at := func() *second { return &out[min(int(s.Now()), len(out)-1)] }
	var q sim.Queue[attempt]
	busy, extra, tokens := 0, 0, 10.0
	epoch := 0
	speed := func() float64 {
		if s.Now() >= start && s.Now() < start+trouble {
			return left
		}
		return 1
	}
	var next func()
	next = func() {
		for q.Len() > 0 {
			a := q.Pop()
			if y.skip && s.Now() >= a.until-y.margin {
				continue
			}
			e := epoch
			s.After(s.Rand.ExpFloat64()*work/speed(), func() {
				if e != epoch {
					return // this worker was restarted
				}
				if s.Now() < a.until && !*a.answered {
					*a.answered = true
					at().ok++
				} else {
					at().wasted++
				}
				next()
			})
			return
		}
		busy--
	}
	var send func(left int)
	send = func(left int) {
		at().sent++
		answered := new(bool)
		a := attempt{s.Now(), s.Now() + patient, answered}
		retry := func() {
			if left <= 1 || y.noRetry && s.Now() >= y.act {
				return
			}
			if y.budget > 0 {
				if tokens < 1 {
					return
				}
				tokens--
			}
			s.After(s.Rand.Float64()*2*y.backoff, func() { send(left - 1) })
		}
		if y.queue > 0 && q.Len() >= y.queue {
			retry()
			return
		}
		q.Push(a)
		s.After(patient, func() {
			if !*answered {
				retry()
			}
		})
		if busy < workers+extra {
			busy++
			next()
		}
	}
	if y.act > 0 {
		s.After(y.act, func() {
			extra = y.capAdd
			for range min(extra, q.Len()) {
				busy++
				next()
			}
			if y.restart {
				epoch++
				busy, q = 0, sim.Queue[attempt]{}
			}
		})
	}
	var watch func()
	watch = func() { at().waiting = q.Len(); s.After(1, watch) }
	watch()
	s.Arrivals(func(float64) float64 { return rate }, func() {
		at().first++
		if y.shed > 0 && s.Now() >= y.act && s.Now() < y.act+y.shedFor && s.Rand.Float64() < y.shed {
			return
		}
		tokens = min(100, tokens+y.budget)
		send(y.attempts)
	})
	s.Run(length)
	return out[:int(length)]
}

// Results of back for a system that is not normal again when the run ends.
const (
	stuck    = -1 // the queue is not getting shorter
	draining = -2
)

// back is the number of seconds after `from` until nearly all requests are answered in
// time for ten seconds in a row.
func back(v []second, from int) int {
	good := 0
	for i := from; i < len(v); i++ {
		if float64(v[i].ok) >= 0.93*float64(v[i].first) {
			if good++; good == 10 {
				return i - 9 - from
			}
		} else {
			good = 0
		}
	}
	if last := len(v) - 1; v[last].waiting < v[last-60].waiting*99/100 {
		return draining
	}
	return stuck
}

func each[T any](n int, f func(i int) T) []T {
	out, wg := make([]T, n), sync.WaitGroup{}
	limit := make(chan struct{}, 12) // these runs need memory
	for i := range n {
		wg.Go(func() {
			limit <- struct{}{}
			out[i] = f(i)
			<-limit
		})
	}
	wg.Wait()
	return out
}

func describe(n int) string {
	switch n {
	case stuck:
		return "stuck"
	case draining:
		return "draining"
	}
	return fmt.Sprintf("%d s", n)
}

func main() {
	const left = 0.1
	three := system{attempts: 3, backoff: 0.05}

	fmt.Println("1. 1,000 requests/s are possible, 700/s arrive, callers try up to three times; 10% capacity from second 20 to 30")
	fmt.Printf("   %-26s", "second")
	at := []int{10, 21, 25, 29, 31, 35, 45, 60, 120, 299}
	for _, t := range at {
		fmt.Printf("%7d", t)
	}
	v := run(1, three, 700, 10, left, 300)
	for _, row := range []struct {
		name string
		of   func(second) int
	}{{"attempts sent", func(s second) int { return s.sent }}, {"answered in time", func(s second) int { return s.ok }}, {"finished for nobody", func(s second) int { return s.wasted }}} {
		fmt.Printf("\n   %-26s", row.name)
		for _, t := range at {
			fmt.Printf("%7d", row.of(v[t]))
		}
	}

	fmt.Println("\n\n2. Seconds until normal again after the trouble; or the state after 5 more minutes: still draining, or stuck")
	loads, lengths := []float64{300, 400, 500, 700, 900}, []float64{1, 2, 5, 10, 30, 120}
	for _, attempts := range []int{1, 3} {
		fmt.Printf("   %d attempt(s): trouble lasts", attempts)
		for _, l := range lengths {
			fmt.Printf("%9.0f s", l)
		}
		y := three
		y.attempts = attempts
		res := each(len(loads)*len(lengths), func(i int) string {
			l := lengths[i%len(lengths)]
			return describe(back(run(uint64(i), y, loads[i/len(lengths)], l, left, start+l+300), int(start+l)))
		})
		for i, load := range loads {
			fmt.Printf("\n   %22.0f/s   ", load)
			for j := range lengths {
				fmt.Printf("%11s", res[i*len(lengths)+j])
			}
		}
		fmt.Println()
	}

	fmt.Println("\n3. Two minutes of trouble at 700/s, with different designs")
	designs := []system{
		{name: "3 attempts, no pause", attempts: 3},
		{name: "3 attempts, pauses of 2 s on average", attempts: 3, backoff: 2},
		{name: "3 attempts, retry budget of 10%", attempts: 3, backoff: 0.05, budget: 0.1},
		{name: "3 attempts, server leaves out expired requests", attempts: 3, backoff: 0.05, skip: true},
		{name: "same, also with less than 100 ms left", attempts: 3, backoff: 0.05, skip: true, margin: 0.1},
		{name: "3 attempts, at most 100 requests wait", attempts: 3, backoff: 0.05, queue: 100},
		{name: "budget, expired left out, at most 100 wait", attempts: 3, backoff: 0.05, budget: 0.1, skip: true, queue: 100},
	}
	fmt.Printf("   %-48s %14s %24s %26s\n", "", "normal after", "answered during trouble", "attempts per request then")
	for i, r := range each(len(designs), func(i int) []second { return run(uint64(100+i), designs[i], 700, 120, left, 440) }) {
		first, sent, ok := 0, 0, 0
		for _, x := range r[30:140] {
			first, sent, ok = first+x.first, sent+x.sent, ok+x.ok
		}
		fmt.Printf("   %-48s %14s %21.0f/s %26.2f\n", designs[i].name, describe(back(r, 140)), float64(ok)/110, float64(sent)/float64(first))
	}

	fmt.Println("\n4. The first design is stuck. Somebody acts two minutes after the trouble has ended")
	const act = 260.0
	acts := []system{
		{name: "nothing"},
		{name: "50% more capacity", capAdd: 5},
		{name: "three times the capacity", capAdd: 20},
		{name: "restart: the waiting work is lost", restart: true},
		{name: "refuse 50% at the edge for 60 s", shed: 0.5, shedFor: 60},
		{name: "refuse 90% at the edge for 60 s", shed: 0.9, shedFor: 60},
		{name: "restart, and refuse 50% for 60 s", restart: true, shed: 0.5, shedFor: 60},
		{name: "switch off the retries", noRetry: true},
	}
	for i, r := range each(len(acts), func(i int) string {
		y := acts[i]
		y.attempts, y.backoff, y.act = 3, 0.05, act
		return describe(back(run(uint64(200+i), y, 700, 120, left, 860), int(act)))
	}) {
		fmt.Printf("   %-48s %14s\n", acts[i].name, r)
	}
}
