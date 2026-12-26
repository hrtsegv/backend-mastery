// Budgetlab plays through 4,000 years of a team that delivers changes, and compares what
// happens when the error budget is empty. All durations and probabilities are assumptions. They
// stand in the constants, so that you can replace them with those of your team.
//
//	go run ./17-reliability/budgetlab
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
)

const (
	days    = 364
	years   = 4000
	perDay  = 8         // changes finished on each working day
	faulty  = .01       // of the changes cause an incident
	budget  = 28 * 1.44 // minutes in 28 days, for 99.9%
	detect  = 8.        // minutes until somebody is at work on it
	undo    = 7.        // minutes to roll back a release
	stuck   = .02       // chance per change that a release can't be rolled back because of it
	search  = 12.       // minutes per halving of the list of suspects, if it can't
	canary  = .05       // of the users get a release first, for an hour
	caught  = .7        // of the faults are noticed there
	improve = .85       // factor for all fault rates per week in which the team works on nothing else
	least   = .4        // and it can't get better than this
)

type policy struct {
	name   string
	every  int // days between releases
	canary bool
	freeze bool // no releases while the budget is empty
	work   bool // during a freeze: no new changes either, but work on reliability
}

type result struct{ outage, inside, delivered, delay, largest float64 }

func play(p policy, rng *rand.Rand) result {
	var lost [days]float64 // minutes per day
	var waiting []int      // days on which the waiting changes were finished
	var r result
	quality := 1.
	incidents := func(day, k int) {
		for range k {
			if rng.Float64() >= faulty*quality {
				continue
			}
			minutes := detect + undo
			if rng.Float64() < 1-math.Pow(1-stuck, float64(k)) {
				minutes = detect + undo + search*math.Log2(float64(k)+1)
			}
			minutes *= .5 + rng.Float64()
			if p.canary && rng.Float64() < caught {
				minutes *= canary
			}
			lost[day] += minutes
			r.outage += minutes
		}
	}
	for day := range days {
		used := 0.
		for d := max(0, day-28); d < day; d++ {
			used += lost[d]
		}
		empty := used > budget
		if !empty {
			r.inside++
		}
		frozen := p.freeze && empty
		workday := day%7 < 5
		if workday && !(frozen && p.work) {
			for range perDay {
				waiting = append(waiting, day)
			}
		}
		if workday && frozen && p.work {
			quality = max(least, quality*math.Pow(improve, .2))
		}
		if !workday || frozen {
			continue
		}
		if p.every == 0 { // each change is a release of its own
			for range waiting {
				incidents(day, 1)
			}
			r.largest = 1
		} else if (day%7)%p.every != 0 && len(waiting) <= p.every*perDay {
			continue
		} else {
			incidents(day, len(waiting))
			r.largest = max(r.largest, float64(len(waiting)))
		}
		for _, d := range waiting {
			r.delay += float64(day - d)
			r.delivered++
		}
		waiting = waiting[:0]
	}
	r.delay /= max(1, r.delivered)
	r.inside /= days
	return r
}

func main() {
	fmt.Printf("%d changes per working day, %.0f%% of them faulty. SLO 99.9%% over 28 days: %.0f minutes\n\n", perDay, 100*faulty, budget)
	fmt.Printf("%-62s %10s %10s %10s %10s %10s\n", "", "outage", "days with", "changes", "days until", "largest")
	fmt.Printf("%-62s %10s %10s %10s %10s %10s\n", "", "per year", "budget", "per year", "delivered", "release")
	for _, p := range []policy{
		{name: "one release per week, budget ignored", every: 5},
		{name: "one release per week, freeze when empty", every: 5, freeze: true},
		{name: "one release per day, budget ignored", every: 1},
		{name: "one release per day, freeze when empty", every: 1, freeze: true},
		{name: "one release per day, freeze, and the team repairs the causes", every: 1, freeze: true, work: true},
		{name: "every change by itself, budget ignored", every: 0},
		{name: "every change by itself, first to 5% of the users", every: 0, canary: true},
		{name: "... and freeze with repairs when empty", every: 0, canary: true, freeze: true, work: true},
	} {
		rng := rand.New(rand.NewPCG(17, 2))
		var s result
		for range years {
			r := play(p, rng)
			s.outage += r.outage
			s.inside += r.inside
			s.delivered += r.delivered
			s.delay += r.delay
			s.largest = max(s.largest, 0) + r.largest
		}
		fmt.Printf("%-62s %6.0f min %9.0f%% %10.0f %10.1f %10.0f\n", p.name, s.outage/years, 100*s.inside/years, s.delivered/years, s.delay/years, s.largest/years)
	}

	fmt.Println("\nHow many incidents fit into the budget of 30 days? A person needs 5 minutes to be there, 15 to understand, 5 to act")
	for _, nines := range []float64{.99, .995, .999, .9995, .9999, .99999} {
		b := (1 - nines) * 30 * 1440
		fmt.Printf("   %-8s %7.1f min   %5.1f incidents with a person, %6.1f with an automatic failover of 30 s\n", fmt.Sprintf("%.5g%%", 100*nines), b, b/25, b/.5)
	}
}
