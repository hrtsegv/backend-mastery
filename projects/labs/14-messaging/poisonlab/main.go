// Command poisonlab simulates one partition with the events of many customers, and what a
// consumer can do with an event that fails: stop, skip, retry in another topic, or park the
// customer. It counts how long events wait, how many are never handled (they lie in the dead
// letter queue or behind an event that blocks them), and how many are handled too early:
// while an earlier event of the same customer is still missing.
//
//	go run ./14-messaging/poisonlab      # 1 s, no server needed
package main

import (
	"fmt"

	"backend-mastery/labs/internal/sim"
)

type event struct {
	customer, seq int
	at            float64
	poison        bool // fails always
	tries         int
}

type policy int

const (
	block  policy = iota // retry at the head of the partition, forever
	give                 // retry five times at the head, then dead letter queue
	skip                 // dead letter queue at once
	topics               // retry topics with 10 s, 60 s and 600 s, then dead letter queue
	park                 // the same, but later events of the same customer follow it
)

const (
	customers = 1000
	rate      = 50.0
	work      = 0.010
	length    = 3600.0
	badFrom   = 600.0 // a service that is needed for the work is down ...
	badTo     = 720.0 // ... for two minutes
)

func main() {
	for _, c := range []struct {
		name           string
		poison, outage bool
	}{{"1. One event in 20,000 can never be processed (a bug or a broken event)", true, false},
		{"2. No broken events, but a service that all events need is down for 2 minutes", false, true}} {
		fmt.Println(c.name)
		fmt.Printf("   %-44s %10s %10s %12s %12s\n", "", "p50", "max", "not handled", "too early")
		for _, p := range []struct {
			name string
			p    policy
		}{{"retry in place until it works", block}, {"retry in place 5 times, then dead letter", give}, {"dead letter queue at once", skip},
			{"retry topics (10 s, 60 s, 600 s)", topics}, {"retry topics, the customer's events follow", park}} {
			run(p.name, p.p, c.poison, c.outage)
		}
		fmt.Println()
	}
}

func run(name string, p policy, poison, outage bool) {
	s := sim.New(7)
	var q sim.Queue[*event]
	busy := false
	var wait sim.Sample
	early, total := 0, 0
	next, done := make([]int, customers), make([]int, customers)
	behind := make([][]*event, customers) // events that wait behind an event of the same customer
	parked := make([]bool, customers)
	fails := func(e *event) bool { return e.poison || outage && s.Now() >= badFrom && s.Now() < badTo }
	finish := func(e *event) {
		if done[e.customer] < e.seq {
			early++ // an earlier event of this customer is still missing
		}
		done[e.customer]++
		wait.Add(s.Now() - e.at)
	}
	delays := []float64{10, 60, 600}
	var later func(e *event)
	later = func(e *event) {
		if e.tries > len(delays) {
			return // dead letter queue. With "park", the customer stays parked until somebody looks
		}
		s.After(delays[e.tries-1], func() {
			if fails(e) {
				e.tries++
				later(e)
				return
			}
			finish(e)
			for _, x := range behind[e.customer] {
				finish(x)
			}
			behind[e.customer], parked[e.customer] = nil, false
		})
	}
	var step func()
	step = func() {
		if q.Len() == 0 {
			busy = false
			return
		}
		busy = true
		e := q.Pop()
		if parked[e.customer] {
			behind[e.customer] = append(behind[e.customer], e)
			s.After(0.001, step)
			return
		}
		var try func()
		try = func() {
			s.After(work, func() {
				if !fails(e) {
					finish(e)
					step()
					return
				}
				e.tries++
				switch {
				case p == block || p == give && e.tries < 5:
					s.After(min(30, 0.5*float64(int(1)<<min(e.tries, 6))), try)
					return
				case p == topics || p == park:
					parked[e.customer] = p == park
					later(e)
				}
				step()
			})
		}
		try()
	}
	s.Arrivals(func(float64) float64 { return rate }, func() {
		if s.Now() > length {
			return
		}
		total++
		c := s.Rand.IntN(customers)
		e := &event{customer: c, seq: next[c], at: s.Now(), poison: poison && total%20_000 == 0}
		next[c]++
		q.Push(e)
		if !busy {
			step()
		}
	})
	s.Run(length + 1200)
	fmt.Printf("   %-44s %7.0f ms %8.0f s %12d %12d\n", name, wait.Q(0.5)*1000, wait.Q(1), total-wait.Len(), early)
}
