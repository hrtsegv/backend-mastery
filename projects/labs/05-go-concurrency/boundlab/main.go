// Command boundlab pushes a burst of work through a downstream with fixed
// capacity (a stand-in for a database pool of 50 connections) and compares
// unbounded spawning with the bounded alternatives. The downstream sets the
// throughput; the bound decides only where the queue lives and what it costs.
//
//	go run ./05-go-concurrency/boundlab
//	go run ./05-go-concurrency/boundlab -sweep
package main

import (
	"flag"
	"fmt"
	"runtime"
	"runtime/metrics"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
)

var (
	items    = flag.Int("items", 50_000, "burst size")
	capacity = flag.Int("capacity", 50, "downstream concurrency (e.g. DB pool size)")
	service  = flag.Duration("service", 2*time.Millisecond, "downstream service time per item")
	payload  = flag.Int("payload", 16<<10, "bytes each in-flight item holds")
	sweep    = flag.Bool("sweep", false, "sweep the worker bound instead")
)

// downstream admits `capacity` callers at a time, like a connection pool.
type downstream struct{ slots chan struct{} }

func (d *downstream) call() {
	d.slots <- struct{}{}
	time.Sleep(*service)
	<-d.slots
}

var sink atomic.Int64

// item is the per-item work: hold a payload (the decoded request, say) for
// the duration, and call the downstream once.
func item(d *downstream) {
	buf := make([]byte, *payload)
	buf[len(buf)-1] = 1
	d.call()
	sink.Add(int64(buf[len(buf)-1]))
}

type strategy struct {
	name string
	run  func(d *downstream, lat *latencies)
}

func main() {
	flag.Parse()
	if *sweep {
		doSweep()
		return
	}
	ideal := time.Duration(float64(*items) / float64(*capacity) * float64(*service))
	fmt.Printf("%d items, downstream capacity %d, service %v, payload %d KiB/item\n",
		*items, *capacity, *service, *payload>>10)
	fmt.Printf("Little's Law floor: %d / (%d / %v) = %v\n\n", *items, *capacity, *service, ideal.Round(time.Millisecond))

	strategies := []strategy{
		{"unbounded: go per item", func(d *downstream, lat *latencies) {
			var wg sync.WaitGroup
			for range *items {
				wg.Go(func() { item(d); lat.done() })
			}
			wg.Wait()
		}},
		{"worker pool (W=capacity)", func(d *downstream, lat *latencies) {
			jobs := make(chan struct{})
			var wg sync.WaitGroup
			for range *capacity {
				wg.Go(func() {
					for range jobs {
						item(d)
						lat.done()
					}
				})
			}
			for range *items {
				jobs <- struct{}{}
			}
			close(jobs)
			wg.Wait()
		}},
		{"semaphore, go per item", func(d *downstream, lat *latencies) {
			sem := make(chan struct{}, *capacity)
			var wg sync.WaitGroup
			for range *items {
				sem <- struct{}{}
				wg.Go(func() { defer func() { <-sem }(); item(d); lat.done() })
			}
			wg.Wait()
		}},
		{"errgroup.SetLimit", func(d *downstream, lat *latencies) {
			var g errgroup.Group
			g.SetLimit(*capacity)
			for range *items {
				g.Go(func() error { item(d); lat.done(); return nil })
			}
			g.Wait()
		}},
	}

	fmt.Printf("%-26s %9s %11s %11s %10s %10s\n", "strategy", "wall", "peak gor.", "peak heap", "p50", "p99")
	for _, s := range strategies {
		runtime.GC()
		d := &downstream{slots: make(chan struct{}, *capacity)}
		stop := startSampler()
		t0 := time.Now()
		lat := &latencies{start: t0}
		s.run(d, lat)
		wall := time.Since(t0)
		peakG, peakH := stop()
		p50, p99 := lat.pct(50), lat.pct(99)
		fmt.Printf("%-26s %9v %11d %9.0f MiB %10v %10v\n", s.name, wall.Round(time.Millisecond),
			peakG, float64(peakH)/(1<<20), p50.Round(time.Millisecond), p99.Round(time.Millisecond))
	}
	fmt.Println("\n(latency: from the burst arriving at t0 to the item finishing, for every strategy)")
}

// doSweep varies the worker bound W with the downstream fixed, to show
// throughput plateauing at W = capacity.
func doSweep() {
	n := 10_000
	fmt.Printf("sweep: %d items, downstream capacity %d, service %v\n\n", n, *capacity, *service)
	fmt.Printf("%8s %10s %14s\n", "W", "wall", "items/s")
	for _, w := range []int{5, 10, 25, 50, 100, 500, 5000} {
		d := &downstream{slots: make(chan struct{}, *capacity)}
		var g errgroup.Group
		g.SetLimit(w)
		t0 := time.Now()
		for range n {
			g.Go(func() error { item(d); return nil })
		}
		g.Wait()
		wall := time.Since(t0)
		fmt.Printf("%8d %10v %14.0f\n", w, wall.Round(time.Millisecond), float64(n)/wall.Seconds())
	}
}

// latencies records, per item, the time from the burst's arrival to the
// item's completion -- what a caller who submitted it at t0 waits, wherever
// the queue happens to be (goroutines, a channel, or the producer itself).
type latencies struct {
	start time.Time
	mu    sync.Mutex
	d     []time.Duration
}

func (l *latencies) done() {
	d := time.Since(l.start)
	l.mu.Lock()
	l.d = append(l.d, d)
	l.mu.Unlock()
}
func (l *latencies) pct(p int) time.Duration {
	sort.Slice(l.d, func(i, j int) bool { return l.d[i] < l.d[j] })
	return l.d[(len(l.d)-1)*p/100]
}

// startSampler polls goroutine count and live heap every 2 ms and returns a
// function that stops it and reports the peaks.
func startSampler() func() (uint64, uint64) {
	samples := []metrics.Sample{
		{Name: "/sched/goroutines:goroutines"},
		{Name: "/memory/classes/heap/objects:bytes"},
	}
	var peakG, peakH uint64
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(2 * time.Millisecond)
		defer t.Stop()
		for {
			metrics.Read(samples)
			peakG = max(peakG, samples[0].Value.Uint64())
			peakH = max(peakH, samples[1].Value.Uint64())
			select {
			case <-done:
				return
			case <-t.C:
			}
		}
	}()
	return func() (uint64, uint64) { close(done); <-finished; return peakG, peakH }
}
