// Command gaplab follows samples from the agents to two stores that sometimes fail. How long is
// nobody able to see the present, how many holes are left, and what does it cost to accept samples
// that are late?
//
//	go run ./22-advanced-projects/gaplab    # 10 s, always the same result
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
)

const (
	perMinute = 4 // scrapes
	hourTicks = 60 * perMinute
	yearTicks = 365 * 24 * hourTicks
	never     = math.MaxInt32
)

func main() {
	outage()
	late()
	reading()
}

// link is the way from the agents to one store. The agents keep what they couldn't deliver.
type link struct {
	arrived []int32 // for each scrape, the tick at which the store has it
	backlog []int32 // scrapes that wait, the oldest first
	keep    int     // ticks: what's older is thrown away
	speed   float64 // how many times the normal load the store can take
	order   order
	credit  float64
}

type order int

const (
	oldest  order = iota
	newest        // always the newest one that's still here
	present       // the scrape of this moment, and after that the oldest
)

func (l *link) tick(now int, up bool) {
	l.backlog = append(l.backlog, int32(now))
	for len(l.backlog) > 0 && now-int(l.backlog[0]) > l.keep {
		l.backlog = l.backlog[1:]
	}
	if !up {
		l.credit = 0
		return
	}
	for l.credit += l.speed; l.credit >= 1 && len(l.backlog) > 0; l.credit-- {
		last := len(l.backlog) - 1
		if l.order == newest || l.order == present && int(l.backlog[last]) == now {
			l.arrived[l.backlog[last]] = int32(now)
			l.backlog = l.backlog[:last]
		} else {
			l.arrived[l.backlog[0]] = int32(now)
			l.backlog = l.backlog[1:]
		}
	}
	if len(l.backlog) == 0 {
		l.credit = 0
	}
}

// ---- 1. after an outage

func outage() {
	fmt.Println("1. A store was away for 30 minutes. The agents have kept everything, and now they send it.")
	fmt.Printf("   %-10s | %-22s | %-22s | %-22s\n", "store can", "the oldest first", "the newest first", "present, then oldest")
	fmt.Printf("   %-10s", "take")
	for range 3 {
		fmt.Printf(" | %6s %8s %6s", "blind", "complete", "latest")
	}
	fmt.Println()
	for _, speed := range []float64{1.2, 1.5, 2, 5, 15} {
		fmt.Printf("   %4.1f times", speed)
		for _, how := range []order{oldest, newest, present} {
			const down = 30 * perMinute
			l := &link{arrived: make([]int32, 20*hourTicks), keep: math.MaxInt32, speed: speed, order: how}
			for i := range l.arrived {
				l.arrived[i] = never
			}
			blind, complete, latest := 0, 0, 0
			for now := range len(l.arrived) {
				l.tick(now, now >= down)
				if now < down {
					continue
				}
				if l.arrived[now] > int32(now) {
					blind = now + 1 - down
				}
				if len(l.backlog) > 0 {
					complete = now + 1 - down
				}
			}
			for t, a := range l.arrived {
				if a != never {
					latest = max(latest, int(a)-t)
				}
			}
			fmt.Printf(" | %6.0f %8.0f %6.0f", float64(blind)/perMinute, float64(complete)/perMinute, float64(latest)/perMinute)
		}
		fmt.Println()
	}
	fmt.Println("   (minutes. blind: from the store's return until the present is visible. latest: how old the oldest sample was when it arrived)")
}

// ---- 2. what it costs to accept late samples

func late() {
	const ( // from headlab, for a million series
		series   = 1e6
		inMemory = 392.0 / 240 // bytes per sample, compressed
		inLog    = 9.0         // bytes per sample
		again    = 33e-9       // seconds per sample when the store starts: read and compress
		labels   = 402.0       // bytes per series
		perHour  = 240.0
	)
	fmt.Println("\n2. A million series, blocks of 2 hours. A block can only be written when nothing can arrive for it any more.")
	fmt.Printf("   %-22s %12s %12s %12s\n", "accepted if late by", "memory", "log", "a start")
	for _, h := range []float64{1.0 / 6, 1, 6, 24} {
		// Just before a block is written, its 2 hours are complete, and the time for late samples has passed.
		samples := series * perHour * (2 + h)
		name := fmt.Sprintf("%.0f hours", h)
		if h < 1 {
			name = "10 minutes"
		} else if h == 1 {
			name = "1 hour"
		}
		fmt.Printf("   %-22s %9.1f GB %9.0f GB %10.0f s\n", name, (samples*inMemory+series*labels)/1e9, samples*inLog/1e9, samples*again)
	}
}

// ---- 3. two copies, and three ways to read them

func reading() {
	const (
		years = 20
		apart = 48 // hours between the new versions of the first and the second store
	)
	fmt.Printf("\n3. Two stores get everything. %d years with a new version each week, a crash about every 20 days, and a lost disk every 2 years.\n", years)
	fmt.Printf("   A dashboard and an alarm ask every 15 seconds for the last hour. Minutes per year:\n")
	fmt.Printf("   %-20s %-26s %10s %22s\n", "agents keep", "who is asked", "no answer", "holes in the answer")
	for _, keep := range []int{0, 10, 60} {
		n := years * yearTicks
		type store struct {
			link
			downUntil int
			lostUntil int32 // everything that arrived before this tick is gone
			holes     int   // scrapes of the last hour that it doesn't have
		}
		r := rand.New(rand.NewPCG(22, 7))
		var s [2]*store
		for i := range s {
			s[i] = &store{link: link{arrived: make([]int32, n), keep: keep * perMinute, speed: 5, order: present}}
			for t := range s[i].arrived {
				s[i].arrived[t] = never
			}
		}
		has := func(x *store, t, now int) bool { return x.arrived[t] <= int32(now) && x.arrived[t] >= x.lostUntil }
		type result struct{ silent, holes int }
		var first, any, both result
		for now := range n {
			for i, x := range s {
				if now%(7*24*hourTicks) == (24+apart*i)*hourTicks { // the two get their new version on different days
					x.downUntil = max(x.downUntil, now+2*perMinute)
				}
				if r.IntN(20*24*hourTicks) == 0 {
					x.downUntil = max(x.downUntil, now+(3+r.IntN(10))*perMinute)
				}
				if r.IntN(2*yearTicks) == 0 {
					x.downUntil, x.lostUntil = now+3*hourTicks, int32(now+3*hourTicks)
				}
				x.tick(now, now >= x.downUntil)
			}
			if now < hourTicks {
				continue
			}
			judge := func(res *result, use ...*store) {
				up := use[:0:0]
				for _, x := range use {
					if now >= x.downUntil {
						up = append(up, x)
					}
				}
				if len(up) == 0 {
					res.silent++
					return
				}
				seen := func(t int) bool {
					for _, x := range up {
						if has(x, t, now) {
							return true
						}
					}
					return false
				}
				for t := now - hourTicks; t < now; t++ {
					if !seen(t) {
						res.holes++
						break
					}
				}
			}
			quiet := true // nothing has happened to either of them for more than an hour
			for _, x := range s {
				quiet = quiet && now > x.downUntil+2*hourTicks
			}
			if quiet {
				continue // everything is there: no need to look
			}
			judge(&first, s[0])
			if one := s[now%2]; now >= one.downUntil {
				judge(&any, one)
			} else {
				judge(&any, s[1-now%2])
			}
			judge(&both, s[0], s[1])
		}
		name := fmt.Sprintf("%d minutes", keep)
		if keep == 0 {
			name = "nothing"
		}
		for _, x := range []struct {
			name string
			r    result
		}{{"always the first", first}, {"one that answers", any}, {"both, put together", both}} {
			f := func(ticks int) float64 { return float64(ticks) / perMinute / years }
			fmt.Printf("   %-20s %-26s %10.1f %22.1f\n", name, x.name, f(x.r.silent), f(x.r.holes))
			name = ""
		}
	}
}
