// Command detectlab compares ways to decide from heartbeats that a server is dead: fixed
// timeouts and two forms of the phi accrual detector, in three environments. Virtual time.
//
//	go run ./11-distributed-foundations/detectlab      # about 3 s, no server needed
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sync"
)

const (
	days   = 30
	window = 1000 // intervals that the adaptive detectors remember
)

// An environment says how long a heartbeat travels, how often it gets lost, and how often
// the sender stops for a while, for example for garbage collection or a busy hypervisor.
type environment struct {
	name       string
	interval   float64 // seconds between two heartbeats
	delay      func(*rand.Rand) float64
	lost       float64
	pauseEvery float64 // heartbeats
	pause      func(*rand.Rand) float64
}

var environments = []environment{
	{"quiet: one data center, 0.5 ms", 1, func(r *rand.Rand) float64 { return 0.0005 + r.ExpFloat64()*0.0002 }, 0, 0, nil},
	{"busy: a pause of 1 to 4 s about every 17 minutes", 1, func(r *rand.Rand) float64 { return 0.0005 + r.ExpFloat64()*0.020 }, 0.0001, 1000, func(r *rand.Rand) float64 { return 1 + 3*r.Float64() }},
	{"far: 80 ms and more, 5% of the packets are lost", 1, func(r *rand.Rand) float64 { return 0.080 + r.ExpFloat64()*0.040 }, 0.05, 0, nil},
	{"saving: like 3, but a heartbeat only every 5 s", 5, func(r *rand.Rand) float64 { return 0.080 + r.ExpFloat64()*0.040 }, 0.05, 0, nil},
}

// A detector says after which silence it suspects the server, given the mean and the
// standard deviation of the last intervals.
type detector struct {
	name  string
	after func(mean, dev float64) float64
}

func fixed(t float64) detector {
	return detector{fmt.Sprintf("timeout %g s", t), func(float64, float64) float64 { return t }}
}

// normal assumes a normal distribution, as in the paper, with a smallest deviation of
// 100 ms. phi = -log10(probability that a heartbeat still arrives this late).
func normal(phi float64) detector {
	z := math.Sqrt2 * math.Erfcinv(2*math.Pow(10, -phi))
	return detector{fmt.Sprintf("phi %g, normal distribution", phi), func(mean, dev float64) float64 { return mean + z*max(dev, 0.1) }}
}

// exponential is the form in Cassandra: only the mean counts.
func exponential(phi float64) detector {
	return detector{fmt.Sprintf("phi %g, exponential (Cassandra)", phi), func(mean, _ float64) float64 { return phi * math.Ln10 * mean }}
}

var detectors = []detector{fixed(1.5), fixed(3), fixed(5), fixed(10), normal(1), normal(3), normal(8), normal(12), exponential(1), exponential(3), exponential(8)}

type result struct{ falsePerDay, mean, worst float64 }

func observe(e environment, seed uint64) []result {
	r := rand.New(rand.NewPCG(seed, 2))
	out := make([]result, len(detectors))
	ring, at, count := make([]float64, window), 0, 0
	sum, squares := 0.0, 0.0
	sent, last := 0.0, 0.0
	crashes := 0
	for sent < days*86400 {
		sent += e.interval
		if e.pauseEvery > 0 && r.Float64() < 1/e.pauseEvery {
			sent += e.pause(r)
		}
		if r.Float64() < e.lost {
			continue
		}
		arrived := max(sent+e.delay(r), last)
		gap := arrived - last
		if count >= window {
			mean := sum / window
			dev := math.Sqrt(max(0, squares/window-mean*mean))
			// Would the server have been suspected before this heartbeat arrived? And if it
			// had crashed at a random moment after the last one was sent?
			crashedAfter := r.Float64() * e.interval
			crashes++
			for i, d := range detectors {
				t := d.after(mean, dev)
				if gap > t {
					out[i].falsePerDay++
				}
				out[i].mean += max(0, t-crashedAfter)
				out[i].worst = max(out[i].worst, t)
			}
			old := ring[at]
			sum, squares = sum-old, squares-old*old
		}
		ring[at] = gap
		at = (at + 1) % window
		sum, squares, count = sum+gap, squares+gap*gap, count+1
		last = arrived
	}
	for i := range out {
		out[i].falsePerDay /= days
		out[i].mean /= float64(crashes)
	}
	return out
}

func main() {
	fmt.Printf("One server sends heartbeats for %d days, one per second in environments 1 to 3\n", days)
	results, wg := make([][]result, len(environments)), sync.WaitGroup{}
	for i, e := range environments {
		wg.Go(func() { results[i] = observe(e, uint64(i)) })
	}
	wg.Wait()
	for i, e := range environments {
		fmt.Printf("\n%d. %s\n", i+1, e.name)
		fmt.Printf("   %-34s %24s %24s %12s\n", "suspected after", "false suspicions per day", "a crash is found after", "at most")
		for k, d := range detectors {
			r := results[i][k]
			fmt.Printf("   %-34s %24.1f %22.1f s %10.1f s\n", d.name, r.falsePerDay, r.mean, r.worst)
		}
	}
}
