// Command mixlab puts short requests and heavy calculations into the same process, and measures
// what the requests notice. Then it divides a million tiny jobs among goroutines, in portions of
// different sizes.
//
//	go run ./16-performance/mixlab      # about 45 s, no server needed
package main

import (
	"flag"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"runtime/metrics"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"backend-mastery/labs/16-performance/internal/load"
)

const (
	procs   = 4
	rate    = 400.0                  // short requests per second
	request = time.Millisecond       // CPU for each
	report  = 200 * time.Millisecond // CPU for one report
	step    = 200 * time.Microsecond // a report can be divided into steps
)

type plan struct {
	name    string
	reports int  // that are wanted at the same time
	limit   int  // that may run at the same time. 0: all
	yield   bool // after each step, let others go first
	apart   bool // in a process of their own, with a low priority
}

var plans = []plan{
	{name: "no reports"},
	{name: "4 reports", reports: 4},
	{name: "16 reports", reports: 16},
	{name: "64 reports", reports: 64},
	{name: "64 reports, 1 at a time", reports: 64, limit: 1},
	{name: "64 reports, 3 at a time", reports: 64, limit: 3},
	{name: "64 reports that call Gosched", reports: 64, yield: true},
	{name: "64 reports, own process, nice 19", reports: 64, apart: true},
}

// calculate keeps p.reports goroutines busy with reports and counts the finished steps.
func calculate(p plan, steps *atomic.Int64) {
	limit := make(chan struct{}, max(p.limit, 1))
	for range p.reports {
		go func() {
			for {
				if p.limit > 0 {
					limit <- struct{}{}
				}
				for range report / step {
					load.Burn(step)
					steps.Add(1)
					if p.yield {
						runtime.Gosched()
					}
				}
				if p.limit > 0 {
					<-limit
				}
			}
		}()
	}
}

// waits returns the p-th quantile of the time that goroutines have spent ready to run but
// without a processor, between two readings of the runtime's histogram.
func waits(a, b *metrics.Float64Histogram, p float64) float64 {
	var total, sum uint64
	for i := range b.Counts {
		total += b.Counts[i] - a.Counts[i]
	}
	for i := range b.Counts {
		if sum += b.Counts[i] - a.Counts[i]; float64(sum) >= p*float64(total) {
			return 1000 * min(b.Buckets[i+1], math.MaxFloat64)
		}
	}
	return 0
}

func latencies() *metrics.Float64Histogram {
	s := []metrics.Sample{{Name: "/sched/latencies:seconds"}}
	metrics.Read(s)
	return s[0].Value.Float64Histogram()
}

func serve(p plan, only bool) {
	load.Calibrate()
	var steps atomic.Int64
	if !p.apart || only {
		if only {
			syscall.Setpriority(syscall.PRIO_PROCESS, 0, 19)
		}
		calculate(p, &steps)
	}
	var first *metrics.Float64Histogram
	start := time.Now()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { load.Burn(request); fmt.Fprintln(w, "ok") })
	mux.HandleFunc("/state", func(w http.ResponseWriter, r *http.Request) {
		now := latencies()
		if first == nil {
			first = now
		}
		// The answer may arrive much later, so the time belongs into it.
		fmt.Fprint(w, time.Since(start).Seconds(), " ", float64(steps.Load())*step.Seconds()/report.Seconds(), " ", waits(first, now, .99))
	})
	load.Serve(mux)
}

type outcome struct{ p50, p99, reports, wait, cpu float64 }

func measure(i int, d time.Duration) outcome {
	p := plans[i]
	s := load.Start(procs, "-serve", strconv.Itoa(i))
	defer s.Stop()
	batch := s
	if p.apart {
		batch = load.Start(procs, "-serve", strconv.Itoa(i), "-only")
		defer batch.Stop()
	}
	_, get := load.Client(500)
	state := func(s *load.Server) (at, n, wait float64) {
		resp, err := http.Get(s.URL + "/state")
		if err == nil {
			fmt.Fscan(resp.Body, &at, &n, &wait)
			resp.Body.Close()
		}
		return
	}
	load.Open(rate, time.Second, 1, func(int) error { return get(s.URL) })
	from, before, _ := state(batch)
	state(s)
	cpu, began := s.CPU(), time.Now()
	r := load.Open(rate, d, 2, func(int) error { return get(s.URL) })
	took := time.Since(began).Seconds()
	used := (s.CPU() - cpu).Seconds() / took / procs
	to, after, _ := state(batch)
	_, _, wait := state(s)
	return outcome{load.Q(r.Intended, .5), load.Q(r.Intended, .99), (after - before) / (to - from), wait, 100 * used}
}

// ---------------------------------------------------------------- portions

var total atomic.Int64

func tiny(i int) int64 { // about 50 ns
	x := uint64(i) | 1
	for range 40 {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
	}
	return int64(x & 1)
}

func portions() {
	const n = 1_000_000
	timed := func(f func()) float64 {
		best := math.Inf(1)
		for range 5 {
			began := time.Now()
			f()
			best = min(best, load.Ms(time.Since(began)))
		}
		return best
	}
	one := timed(func() {
		sum := int64(0)
		for i := range n {
			sum += tiny(i)
		}
		total.Add(sum)
	})
	workers := runtime.GOMAXPROCS(0)
	chunked := func(size int) func() {
		return func() {
			var next atomic.Int64
			var wg sync.WaitGroup
			for range workers {
				wg.Go(func() {
					sum := int64(0)
					for {
						from := int(next.Add(int64(size))) - size
						if from >= n {
							break
						}
						for i := from; i < min(from+size, n); i++ {
							sum += tiny(i)
						}
					}
					total.Add(sum)
				})
			}
			wg.Wait()
		}
	}
	fmt.Printf("\n2. A million jobs of %.0f ns on %d threads (%d cores)\n", one*1e6/n, workers, workers/2)
	show := func(name string, ms float64) {
		fmt.Printf("   %-46s %8.1f ms %7.1f times as fast\n", name, ms, one/ms)
	}
	show("one goroutine", one)
	show("a goroutine for each job", timed(func() {
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() { total.Add(tiny(i)) })
		}
		wg.Wait()
	}))
	show(fmt.Sprintf("%d workers, a channel with one job per message", workers), timed(func() {
		jobs := make(chan int, 1024)
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				sum := int64(0)
				for i := range jobs {
					sum += tiny(i)
				}
				total.Add(sum)
			})
		}
		for i := range n {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}))
	for _, size := range []int{1, 10, 100, 1000, 10_000, 250_000} {
		show(fmt.Sprintf("%d workers, portions of %d", workers, size), timed(chunked(size)))
	}
}

func main() {
	server := flag.Int("serve", -1, "internal")
	only := flag.Bool("only", false, "internal")
	flag.Parse()
	load.CheckPower()
	if *server >= 0 {
		serve(plans[*server], *only)
		return
	}
	fmt.Printf("1. %.0f requests/s with 1 ms of CPU each, on %d cores. And reports, with 200 ms of CPU each\n", rate, procs)
	fmt.Printf("   %-34s %9s %9s %12s %18s\n", "", "p50", "p99", "reports", "p99 wait for a P")
	for i, p := range plans {
		o := measure(i, 4*time.Second)
		fmt.Printf("   %-34s %6.1f ms %6.1f ms %10.1f/s %15.1f ms\n", p.name, o.p50, o.p99, o.reports, o.wait)
	}
	portions()
}
