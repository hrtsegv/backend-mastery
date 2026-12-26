// Command stocklab sells 1,000 tickets to 1,300 people in three regions, in four ways,
// first with a good network and then with one region cut off for half of the time.
// Every number is the average of 200 sales.
//
//	go run ./12-replication-and-consistency/stocklab      # 1 s, no server needed
package main

import (
	"fmt"

	"backend-mastery/labs/internal/sim"
)

const (
	tickets  = 1000
	buyers   = 1300
	length   = 20.0 // seconds
	from, to = 8.0, 18.0
	runs     = 200
)

var (
	names = []string{"Frankfurt", "Virginia", "Singapore"}
	share = []float64{0.50, 0.35, 0.15}
	rtt   = [3][3]float64{{0.001, 0.094, 0.166}, {0.094, 0.001, 0.224}, {0.167, 0.224, 0.001}}
)

type shop struct {
	s                        *sim.Sim
	broken                   bool
	wait                     *sim.Sample
	sold, soldOut, unreached int
}

// cut says whether messages between two regions get lost at the moment.
func (x *shop) cut(a, b int) bool {
	now := x.s.Now()
	return x.broken && a != b && (a == 2 || b == 2) && now > from && now < to
}

type answer int

const (
	yes answer = iota
	no
	unreachable
)

func main() {
	fmt.Printf("%d tickets, %d buyers in %.0f s: %v\n", tickets, buyers, length, names)
	for _, broken := range []bool{false, true} {
		fmt.Printf("\n%-34s %6s %10s %10s %12s %12s %9s %9s\n", map[bool]string{false: "good network", true: "Singapore is cut off for 10 s"}[broken],
			"sold", "too many", "refused", "refused, but", "nobody", "p50", "p99")
		fmt.Printf("%-34s %6s %10s %10s %12s %12s\n", "", "", "", "", "some left", "reachable")
		for _, way := range []struct {
			name string
			new  func(*shop) func(region int, reply func(answer))
		}{{"ask the leader in Frankfurt", leader}, {"sell locally, tell the others", local}, {"a fixed quota per region", fixed}, {"quotas, and borrow from others", borrow}} {
			var wait sim.Sample
			var sold, tooMany, soldOut, needless, unreached float64
			for seed := range uint64(runs) {
				x := &shop{s: sim.New(seed), broken: broken, wait: &wait}
				x.run(way.new(x))
				sold += float64(x.sold) / runs
				tooMany += float64(max(0, x.sold-tickets)) / runs
				soldOut += float64(x.soldOut) / runs
				needless += float64(min(x.soldOut, max(0, tickets-x.sold))) / runs
				unreached += float64(x.unreached) / runs
			}
			fmt.Printf("%-34s %6.0f %10.1f %10.0f %12.0f %12.0f %6.0f ms %6.0f ms\n", way.name, sold, tooMany, soldOut, needless, unreached, wait.Q(0.5)*1e3, wait.Q(0.99)*1e3)
		}
	}
}

func (x *shop) run(buy func(region int, reply func(answer))) {
	came := 0
	x.s.Arrivals(func(float64) float64 { return buyers / length }, func() {
		if came++; came > buyers {
			return
		}
		region, p := 0, x.s.Rand.Float64()
		for p > share[region] && region < 2 {
			p -= share[region]
			region++
		}
		start := x.s.Now()
		buy(region, func(a answer) {
			switch a {
			case yes:
				x.sold++
			case no:
				x.soldOut++
			case unreachable:
				x.unreached++
				return
			}
			x.wait.Add(x.s.Now() - start)
		})
	})
	x.s.Run(length * 1.5)
}

func leader(x *shop) func(int, func(answer)) {
	left := tickets
	return func(region int, reply func(answer)) {
		if x.cut(region, 0) {
			reply(unreachable)
			return
		}
		half := rtt[region][0] / 2
		x.s.After(half, func() {
			a := no
			if left > 0 {
				left--
				a = yes
			}
			x.s.After(half, func() { reply(a) })
		})
	}
}

func local(x *shop) func(int, func(answer)) {
	var known [3][3]int // known[a][b]: how many sales of b region a has heard of
	return func(region int, reply func(answer)) {
		k := &known[region]
		if k[0]+k[1]+k[2] >= tickets {
			reply(no)
			return
		}
		k[region]++
		n := k[region]
		reply(yes)
		for other := range 3 {
			if other == region {
				continue
			}
			var send func()
			send = func() {
				if x.cut(region, other) { // try again later
					x.s.After(1, send)
					return
				}
				x.s.After(rtt[region][other]/2, func() { known[other][region] = max(known[other][region], n) })
			}
			send()
		}
	}
}

func quotas() []int { return []int{340, 330, 330} } // nobody knew the demand in advance

func fixed(x *shop) func(int, func(answer)) {
	left := quotas()
	return func(region int, reply func(answer)) {
		if left[region] == 0 {
			reply(no)
			return
		}
		left[region]--
		reply(yes)
	}
}

// borrow asks the others for half of what they have, early enough that nobody waits.
func borrow(x *shop) func(int, func(answer)) {
	left := quotas()
	asking := [3]bool{}
	var waiting [3][]func(answer)
	ask := func(region int) {
		asking[region] = true
		open, failed := 2, false
		done := func() {
			if open--; open > 0 {
				return
			}
			asking[region] = false
			queue := waiting[region]
			waiting[region] = nil
			for _, reply := range queue {
				switch {
				case left[region] > 0:
					left[region]--
					reply(yes)
				case failed:
					reply(unreachable)
				default:
					reply(no)
				}
			}
		}
		for other := range 3 {
			if other == region {
				continue
			}
			if x.cut(region, other) {
				failed = true
				x.s.After(0.5, done) // a timeout
				continue
			}
			x.s.After(rtt[region][other]/2, func() {
				part := (left[other] + 1) / 2
				left[other] -= part
				x.s.After(rtt[region][other]/2, func() { left[region] += part; done() })
			})
		}
	}
	return func(region int, reply func(answer)) {
		if left[region] > 0 {
			left[region]--
			reply(yes)
		} else {
			waiting[region] = append(waiting[region], reply)
		}
		if left[region] < 20 && !asking[region] {
			ask(region)
		}
	}
}
