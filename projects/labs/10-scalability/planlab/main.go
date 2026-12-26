// Command planlab turns requirements into machines, and then lets an autoscaler
// meet a rush. The first part is arithmetic. The second is a simulation in steps of
// one second, with the rule that Kubernetes uses.
//
//	go run ./10-scalability/planlab      # 1 s, no server needed
package main

import (
	"fmt"
	"math"
)

type plan struct {
	name     string
	perDay   float64 // requests on an average day
	peak     float64 // busiest second of a normal day, divided by the average
	event    float64 // sale, news, campaign: on top of the peak
	growth   float64 // until the plan is revised
	cpu      float64 // CPU seconds per request, measured under load
	target   float64 // highest utilization that keeps the latency goal
	zones    int
	cores    int // per instance
	replaces int // instances that a deployment takes out at once
}

func (p plan) print() {
	average := p.perDay / 86400
	busiest := average * p.peak * p.event * p.growth
	busy := busiest * p.cpu
	fmt.Printf("%s\n", p.name)
	step := func(what string, cores float64) {
		fmt.Printf("  %-58s %9.1f cores\n", what, cores)
	}
	step(fmt.Sprintf("%.0fM requests/day = %.0f/s on average, %.1f ms CPU each", p.perDay/1e6, average, 1000*p.cpu), average*p.cpu)
	step(fmt.Sprintf("daily peak ×%.1f", p.peak), average*p.peak*p.cpu)
	step(fmt.Sprintf("special events ×%.1f", p.event), average*p.peak*p.event*p.cpu)
	step(fmt.Sprintf("growth until the next revision ×%.1f  (%.0f/s)", p.growth, busiest), busy)
	step(fmt.Sprintf("no more than %.0f%% busy", 100*p.target), busy/p.target)
	lost := float64(p.zones) / float64(p.zones-1)
	withZone := busy / p.target * lost
	step(fmt.Sprintf("one of %d zones lost ×%.2f", p.zones, lost), withZone)
	n := int(math.Ceil(withZone/float64(p.cores))) + p.replaces
	n = max((n+p.zones-1)/p.zones*p.zones, p.zones)
	fmt.Printf("  = %d instances with %d cores, %d per zone (%d for deployments, then rounded up)\n", n, p.cores, n/p.zones, p.replaces)
	total := float64(n * p.cores)
	fmt.Printf("  busy on an average day: %.0f%%; at the planned peak: %.0f%%; at the peak without a zone: %.0f%%\n\n",
		100*average*p.cpu/total, 100*busy/total, 100*busy/(total/lost))
}

type scaler struct {
	name     string
	target   float64
	startup  int // seconds until a new instance takes traffic
	prepared int // instances that somebody ordered in advance, ready before the rush
}

const (
	cores  = 4
	cpu    = 0.010 // CPU seconds per request
	before = 20    // instances' worth of work before the rush
)

// Nobody gives up waiting, so the waits show how much work is left undone, and not
// what a caller would see behind a timeout.
//
// rush lets the load grow from 20 busy instances to `factor` times as many within
// `ramp` seconds and returns what the callers notice.
func rush(sc scaler, factor float64, ramp int) (worstWait float64, overloaded, highest int, asked []int) {
	ready := max(int(math.Ceil(before/sc.target)), sc.prepared)
	starting := map[int]int{} // second -> instances that become ready
	total, backlog := ready, 0.0
	var history []float64
	for t := range 1800 {
		ready += starting[t]
		progress := min(1, max(0, float64(t-60)/float64(ramp)))
		load := before * (1 + (factor-1)*progress) // in busy instances
		work := load + backlog
		done := min(work, float64(ready))
		backlog = work - done
		history = append(history, done/float64(ready))
		if wait := backlog / float64(ready); wait > 0.001 {
			overloaded++
			worstWait = max(worstWait, wait)
		}
		if t%15 == 14 { // the control loop runs every 15 s and sees the last 60 s
			window := history[max(0, len(history)-60):]
			used := 0.0
			for _, u := range window {
				used += u / float64(len(window))
			}
			// Kubernetes: ceil(ready × measured / target), with a tolerance of 10%.
			// Instances that are not ready count as idle.
			if ratio := used * float64(ready) / float64(total) / sc.target; ratio > 1.1 {
				want := int(math.Ceil(float64(ready) * used / sc.target))
				if want > total {
					starting[t+sc.startup] += want - total
					total = want
					asked = append(asked, want)
				}
			}
		}
		highest = max(highest, total)
	}
	return worstWait, overloaded, highest, asked
}

func main() {
	fmt.Print("1. From requirements to machines\n\n")
	plan{"An internal tool", 2e6, 5, 1, 1.5, 0.010, 0.5, 3, 2, 1}.print()
	plan{"A shop in one country", 500e6, 2.5, 2, 1.4, 0.006, 0.6, 3, 8, 3}.print()
	plan{"A global service", 50e9, 1.6, 1.3, 1.3, 0.004, 0.65, 3, 32, 12}.print()

	fmt.Println("2. A rush: the load of 20 busy instances grows; the autoscaler reacts to CPU")
	type rushCase struct {
		name   string
		factor float64
		ramp   int
	}
	for _, c := range []rushCase{{"×2 within 10 minutes", 2, 600}, {"×2 within 1 minute", 2, 60}, {"×4 within 1 minute", 4, 60}} {
		fmt.Printf("\n   %s\n   %-44s %8s %12s %12s %8s   %s\n", c.name, "", "at first", "longest wait", "overloaded", "highest", "orders")
		for _, sc := range []scaler{
			{"target 80%, new instance ready after 120 s", 0.8, 120, 0},
			{"target 50%, new instance ready after 120 s", 0.5, 120, 0},
			{"target 80%, new instance ready after 20 s", 0.8, 20, 0},
			{"ordered in advance for this load", 0.8, 120, int(math.Ceil(before * c.factor / 0.8))},
		} {
			wait, over, highest, asked := rush(sc, c.factor, c.ramp)
			first := max(int(math.Ceil(before/sc.target)), sc.prepared)
			fmt.Printf("   %-44s %8d %10.1f s %10d s %8d   %v\n", sc.name, first, wait, over, highest, asked)
		}
	}

	fmt.Println("\n3. One day with a peak of 2.5 times the average: machine hours")
	const day, peakLoad = 1440, 100.0 // minutes; busy instances at the peak
	shape := func(m int) float64 {    // lowest at 04:00, highest at 16:00; mean 1, peak 2.5
		x := (1 + math.Cos(2*math.Pi*float64(m-960)/day)) / 2
		return math.Pow(x, 1.75)
	}
	sum := 0.0
	for m := range day {
		sum += shape(m)
	}
	fmt.Printf("   shape: peak / average = %.1f\n", day/sum)
	for _, target := range []float64{0.8, 0.65, 0.5} {
		fixed, scaled := peakLoad/0.65*24, 0.0
		for m := range day {
			scaled += max(peakLoad*shape(m)/target, 6) / 60 // never fewer than 6
		}
		fmt.Printf("   fixed for the peak at 65%%: %5.0f; autoscaled with target %2.0f%%: %5.0f (%.0f%% less)\n", fixed, 100*target, scaled, 100*(1-scaled/fixed))
	}
}
