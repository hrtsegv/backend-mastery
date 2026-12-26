// Command leaselab plays 200 years of a lock service: its own outages, and the crashes of those
// who hold a lock. How long should a lease be?
//
//	go run ./20-system-design/leaselab    # 1 s
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
)

const (
	locks   = 1000 // each protects one piece of work that must run exactly once
	crashes = 20.0 // per day: a holder dies without giving its lock back
	reload  = 60.0 // seconds until a new holder really works (it reads its state first)

	// The Chubby paper counted 61 outages in 700 days of a cell.
	outagesPerYear = 61.0 / 700 * 365
)

// outages returns 61 lengths in seconds. The paper says: most 15 s or less, 52 under 30 s, and
// nine longer ones. The exact lengths are ours.
func outages() []float64 {
	var out []float64
	for i := range 36 {
		out = append(out, 4+11*float64(i)/35) // 4 to 15 s
	}
	for i := range 16 {
		out = append(out, 15.5+14*float64(i)/15) // to 29.5 s
	}
	for i := range 9 {
		out = append(out, 35*math.Pow(1200.0/35, float64(i)/8)) // to 20 minutes
	}
	return out
}

// ---- 1. who talks to the service?

func load() {
	const sessions = 90_000
	fmt.Printf("1. %s processes have a session. Three signs of life per lease.\n", group(sessions))
	fmt.Printf("   %-10s %16s %24s\n", "lease", "messages/s", "with proxies, 1,000 each")
	for _, l := range []float64{5, 12, 30, 60} {
		fmt.Printf("   %-10s %16s %24s\n", fmt.Sprintf("%.0f s", l), group(int(sessions/(l/3))), fmt.Sprintf("%.0f", sessions/1000/(l/3)))
	}
}

// ---- 2. how long should it be?

// A holder that can't reach the service any more has three phases. First its lease goes on, so
// it works. Then comes the grace period: it doesn't give up yet, but it can't know whether
// somebody else has the lock. Then it gives up, and somebody has to begin again.
type choice struct {
	lease, grace float64
	worksOn      bool // during the grace period, because the storage refuses old holders (fencing)
}

func (c choice) String() string {
	s := fmt.Sprintf("%.0f s", c.lease)
	if c.grace > 0 {
		s += fmt.Sprintf(" + %.0f s, ", c.grace) + map[bool]string{false: "waits", true: "works on"}[c.worksOn]
	}
	return s
}

// left is how much of the lease remains at a random moment: it's renewed after a third.
func (c choice) left(r *rand.Rand) float64 { return c.lease * (1 - r.Float64()/3) }

// idle returns how long the work of one lock stands still in an outage, and whether somebody
// has to begin again.
func (c choice) idle(outage, left float64) (float64, bool) {
	switch {
	case outage > left+c.grace && c.worksOn:
		return outage - left - c.grace + reload, true
	case outage > left+c.grace:
		return outage - left + reload, true
	case outage > left && !c.worksOn:
		return outage - left, false
	}
	return 0, false
}

func duration() {
	const years = 200
	fmt.Printf("\n2. %d locks, %.0f crashes of a holder per day, %.0f outages of the service per year.\n", locks, crashes, outagesPerYear)
	fmt.Printf("   %-24s %9s %10s | %s\n", "", "blocked", "new start", "hours without work per year")
	fmt.Printf("   %-24s %9s %10s | %8s %8s %8s\n", "lease + grace period", "after a", "per lock", "crashes", "outages", "longer")
	fmt.Printf("   %-24s %9s %10s | %8s %8s %8s\n", "", "crash", "and year", "", "to 30 s", "outages")
	lengths := outages()
	for _, c := range []choice{{5, 0, false}, {12, 0, false}, {30, 0, false}, {60, 0, false}, {300, 0, false}, {12, 45, false}, {12, 45, true}} {
		r := rand.New(rand.NewPCG(20, 8))
		n := int(crashes * 365 * years)
		blocked := 0.0
		for range n {
			blocked += c.left(r)
		}
		short, long, again := 0.0, 0.0, 0
		for range int(math.Round(outagesPerYear * years)) {
			length := lengths[r.IntN(len(lengths))]
			for range locks {
				idle, lost := c.idle(length, c.left(r))
				if lost {
					again++
				}
				if length <= 30 {
					short += idle
				} else {
					long += idle
				}
			}
		}
		fmt.Printf("   %-24s %7.0f s %10.1f | %8.0f %8.0f %8.0f\n", c, blocked/float64(n), float64(again)/locks/years,
			blocked/3600/years, short/3600/years, long/3600/years)
	}
}

// ---- 3. a lock for each job, or for each worker?

func size() {
	const jobs, workers = 5000.0, 64.0
	fmt.Printf("\n3. %s jobs per second. Two for the same customer must never run at the same time.\n", group(jobs))
	fmt.Printf("   %-46s %14s %17s\n", "", "messages/s", "standing still in")
	fmt.Printf("   %-46s %14s %17s\n", "", "to the service", "outages to 30 s")
	r := rand.New(rand.NewPCG(20, 9))
	still := func(c choice) float64 { // minutes per year
		sum := 0.0
		for _, length := range outages() {
			for range 1000 {
				if length <= 30 {
					idle, _ := c.idle(length, c.left(r))
					sum += idle / 1000
				}
			}
		}
		return sum / 700 * 365 / 60
	}
	perJob := 0.0
	for _, length := range outages() {
		if length <= 30 {
			perJob += length
		}
	}
	fmt.Printf("   %-46s %14s %11.1f min/y\n", "a lock for each job", group(jobs*2), perJob/700*365/60)
	for _, c := range []choice{{12, 0, false}, {12, 45, true}} {
		fmt.Printf("   %-46s %14.0f %11.1f min/y\n", "for each of 64 workers, "+c.String(), workers/(c.lease/3), still(c))
	}
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func main() {
	load()
	duration()
	size()
}
