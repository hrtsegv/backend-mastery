// Slilab invents one month of a web shop, with 60,000 customers and six faults, and then asks
// eight different definitions of "available" how the month was. All of them look at the same
// requests.
//
//	go run ./17-reliability/slilab
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"
)

type kind int

const (
	fine    kind = iota
	unseen       // the request never reaches a server of ours
	crashed      // the servers are down, and the load balancer answers 502
	failed       // a server answers 500
	slow         // 200, after 12 s
	wrong        // 200, quickly, and the content is wrong
)

type class int

const (
	browse class = iota
	search
	history // the customer's own old orders
	pay
)

type request struct {
	user  int
	at    int // minute of the month
	class class
	big   bool
	kind  kind
	fault int
}

type fault struct {
	name     string
	from, to int     // minutes
	share    float64 // of the requests that match
	match    func(r *request) bool
	kind     kind
}

func at(day, hour, minute int) int { return ((day-1)*24+hour)*60 + minute }

var all = func(*request) bool { return true }

var faults = []fault{
	{"certificate expired, Saturday 20:00, 40 min", at(12, 20, 0), at(12, 20, 40), 1, all, unseen},
	{"all servers down, Tuesday 03:30, 40 min", at(15, 3, 30), at(15, 4, 10), 1, all, crashed},
	{"payment fails for 6%, 2 days", at(3, 9, 0), at(5, 9, 0), .06, func(r *request) bool { return r.class == pay }, failed},
	{"20% of all pages take 12 s, 3 h", at(20, 17, 0), at(20, 20, 0), .2, all, slow},
	{"search finds nothing, status 200, 5 h", at(24, 10, 0), at(24, 15, 0), 1, func(r *request) bool { return r.class == search }, wrong},
	{"old orders of large customers fail, 9 days", at(6, 0, 0), at(15, 0, 0), 1, func(r *request) bool { return r.big && r.class == history }, failed},
}

// Shoppers sleep at night. The curve has its peak at 20:00.
func busy(minute int) float64 {
	hour := float64(minute%1440) / 60
	return .05 + .95*math.Pow((1+math.Cos((hour-20)/24*2*math.Pi))/2, 1.5)
}

func month() []request {
	rng := rand.New(rand.NewPCG(17, 1))
	var list []request
	for u := range 60_000 {
		big := u%100 == 0 // 1% are companies, and they come almost every day
		visits := 1 + int(rng.ExpFloat64()*4)
		if big {
			visits = 30 + rng.IntN(30)
		}
		for range visits {
			start := rng.IntN(30 * 1440)
			for rng.Float64() > busy(start) {
				start = rng.IntN(30 * 1440)
			}
			pages := 5 + rng.IntN(20)
			for p := range pages {
				r := request{user: u, big: big, at: min(start+p/2, 30*1440-1), fault: -1}
				switch x := rng.Float64(); {
				case x < .15:
					r.class = search
				case x < .20 || big && x < .25:
					r.class = history
				}
				if p == pages-1 && rng.Float64() < .2 {
					r.class = pay
				}
				for i, f := range faults {
					if r.kind == fine && r.at >= f.from && r.at < f.to && f.match(&r) && rng.Float64() < f.share {
						r.kind, r.fault = f.kind, i
					}
				}
				list = append(list, r)
			}
		}
	}
	return list
}

func main() {
	started := time.Now()
	list := month()
	fmt.Printf("One month: %d requests from 60,000 customers\n\n", len(list))

	// Definitions that count requests: which ones do they see, and which are bad?
	type sli struct {
		name string
		see  func(r *request) bool
		bad  func(r *request) bool
	}
	arrives := func(r *request) bool { return r.kind != unseen }
	slis := []sli{
		{"servers: answers without 5xx", func(r *request) bool { return arrives(r) && r.kind != crashed }, func(r *request) bool { return r.kind == failed }},
		{"load balancer: answers without 5xx", arrives, func(r *request) bool { return r.kind == failed || r.kind == crashed }},
		{"load balancer: without 5xx, within 1 s", arrives, func(r *request) bool { return r.kind == failed || r.kind == crashed || r.kind == slow }},
		{"browser: right content within 1 s", all, func(r *request) bool { return r.kind != fine }},
		{"browser: the same, payments only", func(r *request) bool { return r.class == pay }, func(r *request) bool { return r.kind != fine }},
	}
	show := func(name string, good, total float64) {
		bad := 1 - good/total
		fmt.Printf("   %-46s %8.3f%%   %5.1f times the budget of 99.9%%\n", name, 100*good/total, bad/.001)
	}

	fmt.Println("1. Eight answers to the question \"how available were we?\"")
	// A probe that asks /healthz once a minute, from inside the data center. It only sees dead servers.
	down := faults[1].to - faults[1].from
	show("probe: /healthz, once a minute, from inside", float64(30*1440-down), 30*1440)
	for _, s := range slis[:2] {
		good, total := count(list, s.see, s.bad)
		show(s.name, good, total)
	}
	// Minutes: a minute is bad if more than 5% of its requests are bad at the load balancer.
	type cell struct{ bad, n int }
	minutes := make([]cell, 30*1440)
	for i := range list {
		if r := &list[i]; slis[1].see(r) {
			minutes[r.at].n++
			if slis[1].bad(r) {
				minutes[r.at].bad++
			}
		}
	}
	good, total := 0., 0.
	for _, m := range minutes {
		if m.n > 0 {
			total++
			if float64(m.bad) <= .05*float64(m.n) {
				good++
			}
		}
	}
	show("load balancer: minutes with less than 5% errors", good, total)
	for _, s := range slis[2:] {
		good, total := count(list, s.see, s.bad)
		show(s.name, good, total)
	}
	hurt, large := map[int]bool{}, map[int]bool{}
	for i := range list {
		if r := &list[i]; r.kind != fine {
			hurt[r.user] = true
			if r.big {
				large[r.user] = true
			}
		}
	}
	show("customers without any bad page", float64(60_000-len(hurt)), 60_000)
	fmt.Printf("   %-46s %8.3f%%\n", "... among the 600 large ones", 100*(1-float64(len(large))/600))

	fmt.Println("\n2. Who sees which fault? Bad requests as a share of the budget (0.1% of what the definition counts)")
	fmt.Printf("   %-46s %9s %9s %9s %9s %9s\n", "", "servers", "balancer", "+ 1 s", "browser", "payments")
	for f := range faults {
		fmt.Printf("   %-46s", faults[f].name)
		for _, s := range slis {
			bad, n := 0, 0
			for i := range list {
				if r := &list[i]; s.see(r) {
					n++
					if r.fault == f && s.bad(r) {
						bad++
					}
				}
			}
			if bad == 0 {
				fmt.Printf(" %9s", "-")
				continue
			}
			fmt.Printf(" %8.0f%%", 100*float64(bad)/float64(n)/.001)
		}
		fmt.Println()
	}

	fmt.Println("\n3. Two outages of 40 minutes")
	for _, f := range []int{0, 1} {
		people, n := map[int]bool{}, 0
		for i := range list {
			if list[i].fault == f {
				n++
				people[list[i].user] = true
			}
		}
		fmt.Printf("   %-46s %6d requests, %5d customers\n", faults[f].name, n, len(people))
	}
	fmt.Printf("\n%.1f s\n", time.Since(started).Seconds())
}

func count(list []request, see, bad func(*request) bool) (good, total float64) {
	for i := range list {
		if r := &list[i]; see(r) {
			total++
			if !bad(r) {
				good++
			}
		}
	}
	return
}
