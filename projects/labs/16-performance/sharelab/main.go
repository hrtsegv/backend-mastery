// Command sharelab makes four parts of a request 40% faster, one at a time, and measures what a
// user notices: once while the server has little to do, and once at more than 80% of its CPU.
//
//	go run ./16-performance/sharelab      # about 60 s, no server needed
package main

import (
	"flag"
	"fmt"
	"net/http"
	"sync"
	"time"

	"backend-mastery/labs/16-performance/internal/load"
)

// The parts of one request. The two calls run at the same time.
var parts = []struct {
	name string
	cost time.Duration
	cpu  bool
}{
	{"signature", 300 * time.Microsecond, true},
	{"prices", 9 * time.Millisecond, false},
	{"stock", 14 * time.Millisecond, false},
	{"render", 5 * time.Millisecond, true},
}

const (
	procs = 2   // cores of the server
	less  = 0.6 // of the old cost: 40% faster
	quiet = 40.0
	busy  = 320.0
)

func serve(faster string) {
	cost := map[string]time.Duration{}
	for _, p := range parts {
		cost[p.name] = p.cost
		if p.name == faster {
			cost[p.name] = time.Duration(less * float64(p.cost))
		}
	}
	load.Calibrate()
	load.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		load.Burn(cost["signature"])
		var wg sync.WaitGroup
		wg.Go(func() { time.Sleep(cost["prices"]) })
		wg.Go(func() { time.Sleep(cost["stock"]) })
		wg.Wait()
		load.Burn(cost["render"])
		fmt.Fprintln(w, "an order")
	}))
}

type row struct{ p50, p99, cpu float64 }

func measure(faster string, rate float64, d time.Duration) row {
	s := load.Start(procs, "-serve", "-faster", faster)
	defer s.Stop()
	_, get := load.Client(500)
	load.Open(rate, time.Second, 1, func(int) error { return get(s.URL) }) // open the connections
	before, began := s.CPU(), time.Now()
	r := load.Open(rate, d, 7, func(int) error { return get(s.URL) })
	used := (s.CPU() - before).Seconds() / time.Since(began).Seconds() / procs
	return row{load.Q(r.Intended, .5), load.Q(r.Intended, .99), 100 * used}
}

func main() {
	server := flag.Bool("serve", false, "internal")
	faster := flag.String("faster", "", "internal")
	d := flag.Duration("for", 9*time.Second, "duration of one measurement")
	flag.Parse()
	load.CheckPower()
	if *server {
		serve(*faster)
		return
	}

	variants := []string{""}
	for _, p := range parts {
		variants = append(variants, p.name)
	}
	// With little load, the variants don't disturb each other. At high load, they would.
	low, high := make([]row, len(variants)), make([]row, len(variants))
	var wg sync.WaitGroup
	for i, v := range variants {
		wg.Go(func() { low[i] = measure(v, quiet, *d) })
	}
	wg.Wait()
	for i, v := range variants {
		high[i] = measure(v, busy, *d)
	}

	fmt.Printf("One part is 40%% faster. Server with %d cores, open load\n\n", procs)
	fmt.Printf("%-12s %-24s | %8s %8s %6s | %8s %8s %6s\n", "", "", fmt.Sprintf("%.0f/s", quiet), "", "", fmt.Sprintf("%.0f/s", busy), "", "")
	fmt.Printf("%-12s %-24s | %8s %8s %6s | %8s %8s %6s\n", "faster part", "", "p50", "p99", "CPU", "p50", "p99", "CPU")
	for i, v := range variants {
		note := "(as it was)"
		if i > 0 {
			p := parts[i-1]
			kind := "waiting"
			if p.cpu {
				kind = "CPU"
			}
			note = fmt.Sprintf("%.1f → %.1f ms %s", load.Ms(p.cost), less*load.Ms(p.cost), kind)
		}
		fmt.Printf("%-12s %-24s | %6.1fms %6.1fms %5.0f%% | %6.1fms %6.1fms %5.0f%%\n", v, note, low[i].p50, low[i].p99, low[i].cpu, high[i].p50, high[i].p99, high[i].cpu)
	}
}
