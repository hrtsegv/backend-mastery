// Command samplelab decides which traces to keep. Ten minutes of traffic pass through five
// services: 500 requests per second, 0.1% of them with an error, 1% slow. The lab compares
// deciding at the start, at the end, and in each service separately, and counts what is left:
// how many errors, how many complete traces, and how much is stored and held in memory.
//
//	go run ./15-observability/samplelab      # 1 s, no server needed
package main

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
)

const (
	rate      = 500 // requests per second
	seconds   = 600
	services  = 5
	perSvc    = 4   // spans per service
	spanBytes = 333 // uncompressed, as costlab measures it
	slowAfter = 1.0
)

type trace struct {
	id       uint64
	at       float64
	duration float64
	failed   bool // in the last service
	rare     bool // a route with one request in 5,000
}

type result struct {
	kept, errors, slow, rare, broken int
	spans                            int
	weightAll, weightErr             float64 // each kept trace counts 1/probability
}

func main() {
	r := rand.New(rand.NewPCG(1, 16))
	traces := make([]trace, rate*seconds)
	var all result
	for i := range traces {
		t := trace{id: r.Uint64(), at: float64(i) / rate, duration: 0.05 + 0.05*r.ExpFloat64(), failed: r.Float64() < 0.001, rare: r.IntN(5000) == 0}
		if r.Float64() < 0.01 {
			t.duration = 1 + r.ExpFloat64()*2
		}
		if r.Float64() < 0.0001 {
			t.duration = 20 + 40*r.Float64() // an export that takes up to a minute
		}
		traces[i] = t
		all.add(t, services, 1)
	}

	fmt.Printf("%d traces in ten minutes: %d with an error, %d slower than %.0f s, %d on a rare route\n\n", len(traces), all.errors, all.slow, slowAfter, all.rare)
	fmt.Printf("%-52s %7s %7s %7s %6s %7s %8s\n", "", "kept", "errors", "slow", "rare", "broken", "GB/day")
	show := func(name string, x result) {
		fmt.Printf("%-52s %7d %7d %7d %6d %7d %8.1f\n", name, x.kept, x.errors, x.slow, x.rare, x.broken, float64(x.spans)*spanBytes*86400/seconds/1e9)
	}
	show("everything", all)

	var head result
	for _, t := range traces {
		if chance(t.id, "head") < 0.01 {
			head.add(t, services, 100)
		}
	}
	show("head: 1%, decided once, all services follow", head)

	var each result
	for _, t := range traces {
		n := 0
		for s := range services {
			if chance(t.id, fmt.Sprint("service", s)) < 0.01 {
				n++
			}
		}
		if n > 0 {
			each.add(t, n, 0)
		}
	}
	show("each service decides for itself: 1%", each)

	tail := func(wait float64, collectors int) (x result) {
		for _, t := range traces {
			// With several collectors and no routing by trace ID, each sees some of the services.
			parts := map[int]int{}
			for s := range services {
				c := 0
				if collectors > 1 {
					c = int(chance(t.id, fmt.Sprint("route", s)) * float64(collectors))
				}
				parts[c] |= 1 << s
			}
			keptServices := 0
			forced := false
			for _, mask := range parts {
				// The error is in the last service, and the length is only visible in the first.
				// A collector decides when wait is over. What ends later, it does not know.
				done := t.duration <= wait
				sawError := t.failed && mask&(1<<(services-1)) != 0 && done
				sawSlow := t.duration > slowAfter && mask&1 != 0 && done
				if sawError || sawSlow || chance(t.id, "rest") < 0.005 {
					keptServices += bits(mask)
					forced = forced || sawError || sawSlow
				}
			}
			if keptServices > 0 {
				w := 200.0
				if forced {
					w = 1
				}
				x.add(t, keptServices, w)
			}
		}
		return x
	}
	t10 := tail(10, 1)
	show("tail: errors, slow, 0.5% of the rest. Wait 10 s", t10)
	show("  the same, but wait only 2 s", tail(2, 1))
	show("  the same, 3 collectors without routing by trace ID", tail(10, 3))

	fmt.Printf("\nWhat the collector must hold while it waits, at least: %d requests/s × %d spans × %d bytes × wait\n", rate, services*perSvc, spanBytes)
	for _, w := range []float64{2, 10, 30} {
		fmt.Printf("   %2.0f s   %4.0f MB\n", w, rate*services*perSvc*spanBytes*w/1e6)
	}

	fmt.Println("\nThe error ratio, calculated from what is left (the truth is", fmt.Sprintf("%.2f%%)", 100*float64(all.errors)/float64(all.kept)))
	fmt.Printf("   %-10s %18s %22s\n", "", "count the traces", "count 1/probability")
	for _, x := range []struct {
		name string
		result
	}{{"head 1%", head}, {"tail", t10}} {
		fmt.Printf("   %-10s %17.2f%% %21.2f%%\n", x.name, 100*float64(x.errors)/float64(x.kept), 100*x.weightErr/x.weightAll)
	}

	fmt.Println("\nHow likely is it that a head sample contains at least one example of a fault?")
	fmt.Printf("   %-28s %8s %8s %8s\n", "the fault happens", "1%", "5%", "20%")
	for _, n := range []int{1, 10, 100, 500} {
		fmt.Printf("   %4d times                  ", n)
		for _, p := range []float64{.01, .05, .2} {
			fmt.Printf(" %7.0f%%", 100*(1-math.Pow(1-p, float64(n))))
		}
		fmt.Println()
	}
}

func (r *result) add(t trace, servicesKept int, weight float64) {
	r.kept++
	r.spans += servicesKept * perSvc
	r.weightAll += weight
	if t.failed {
		r.errors++
		r.weightErr += weight
	}
	if t.duration > slowAfter {
		r.slow++
	}
	if t.rare {
		r.rare++
	}
	if servicesKept < services {
		r.broken++
	}
}

// chance is a number between 0 and 1 that depends only on the trace ID and the salt. So all
// who use the same salt decide the same, without talking to each other.
func chance(id uint64, salt string) float64 {
	h := fnv.New64a()
	fmt.Fprint(h, salt, ":", id)
	x := h.Sum64()
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	return float64(x>>11) / (1 << 53)
}

func bits(m int) (n int) {
	for ; m > 0; m &= m - 1 {
		n++
	}
	return
}
