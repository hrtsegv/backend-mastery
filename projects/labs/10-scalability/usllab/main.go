// Command usllab measures how much faster a program gets with more workers, and fits
// the Universal Scalability Law to the result:
//
//	X(n) = λn / (1 + σ(n-1) + κn(n-1))
//
// σ is the part of the work that only one worker can do at a time. κ is the cost of
// keeping every pair of workers informed about each other.
//
//	go run ./10-scalability/usllab      # about 40 s; close other programs first
//
// One core alone runs at a higher clock speed than eight together, and two threads
// share each core. To keep this out of the fit, a program without anything shared
// runs in turns with the others, and all results are divided by its result.
package main

import (
	"flag"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var (
	round  = flag.Duration("round", 150*time.Millisecond, "length of one measurement")
	rounds = flag.Int("rounds", 7, "measurements per point; the median counts")
)

type cell struct {
	n atomic.Int64
	_ [56]byte // a cache line of its own
}

var (
	mu      sync.Mutex
	config  sync.RWMutex
	total   int64
	cells   [64]cell
	sink    atomic.Uint64
	workers int
)

// spin is work that needs nothing but the CPU.
func spin(x uint64, steps int) uint64 {
	for range steps {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
	}
	return x
}

const steps = 2000 // about 3 µs

var programs = []struct {
	name string
	op   func(id int, x uint64) uint64
}{
	{"nothing shared", func(_ int, x uint64) uint64 { return spin(x, steps) }},
	{"5% of the work under one lock", func(_ int, x uint64) uint64 {
		x = spin(x, steps*95/100)
		mu.Lock()
		x = spin(x, steps*5/100)
		total++
		mu.Unlock()
		return x
	}},
	{"short work, one read lock", func(_ int, x uint64) uint64 {
		x = spin(x, steps/10)
		config.RLock()
		x ^= uint64(total & 1)
		config.RUnlock()
		return x
	}},
	{"short work, reads all the others", func(id int, x uint64) uint64 {
		x = spin(x, steps/10)
		cells[id].n.Add(1)
		sum := int64(0)
		for i := range workers {
			sum += cells[i].n.Load()
		}
		return x ^ uint64(sum&1)
	}},
}

func measure(op func(int, uint64) uint64, n int) float64 {
	workers = n
	var stop atomic.Bool
	var done atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for id := range n {
		wg.Go(func() {
			x, count := uint64(id)*7919+1, int64(0)
			for !stop.Load() {
				for range 20 {
					x = op(id, x)
				}
				count += 20
			}
			sink.Add(x)
			done.Add(count)
		})
	}
	time.Sleep(*round)
	stop.Store(true)
	wg.Wait()
	return float64(done.Load()) / time.Since(start).Seconds()
}

func usl(n, lambda, sigma, kappa float64) float64 {
	return lambda * n / (1 + sigma*(n-1) + kappa*n*(n-1))
}

// fit finds λ, σ and κ with the smallest relative error, by a search that narrows.
func fit(ns, xs []float64) (lambda, sigma, kappa float64) {
	loss := func(s, k float64) (float64, float64) {
		// For given σ and κ, the best λ for relative errors has a closed form.
		a, b := 0.0, 0.0
		for i, n := range ns {
			r := usl(n, 1, s, k) / xs[i]
			a, b = a+r, b+r*r
		}
		l, sum := a/b, 0.0
		for i, n := range ns {
			d := usl(n, l, s, k)/xs[i] - 1
			sum += d * d
		}
		return sum, l
	}
	best, width := math.Inf(1), 0.5
	for range 40 {
		s0, k0 := sigma, kappa
		for i := -10; i <= 10; i++ {
			for j := -10; j <= 10; j++ {
				s, k := max(0, s0+width*float64(i)/10), max(0, k0+width*float64(j)/100)
				if e, l := loss(s, k); e < best {
					best, lambda, sigma, kappa = e, l, s, k
				}
			}
		}
		width *= 0.7
	}
	return lambda, sigma, kappa
}

func report(name string, ns, xs []float64, unit string) {
	l, s, k := fit(ns, xs)
	fmt.Printf("  %-34s σ = %.4f, κ = %.6f", name, s, k)
	if k > 1e-7 {
		peak := math.Sqrt((1 - s) / k)
		fmt.Printf("; highest at n = %.0f with %.3g%s", peak, usl(peak, l, s, k), unit)
	} else if s > 0 {
		fmt.Printf("; never more than %.1f times one worker", 1/s)
	}
	fmt.Println()
}

func main() {
	flag.Parse()
	counts := []int{1, 2, 3, 4, 6, 8, 12, 16}
	counts = slices.DeleteFunc(counts, func(n int) bool { return n > runtime.GOMAXPROCS(0) })
	got := make([][][]float64, len(programs)) // program, count, round
	for p := range got {
		got[p] = make([][]float64, len(counts))
	}
	measure(programs[0].op, runtime.GOMAXPROCS(0)) // warm up
	for range *rounds {
		for c, n := range counts {
			for p := range programs {
				got[p][c] = append(got[p][c], measure(programs[p].op, n))
			}
		}
	}
	median := func(v []float64) float64 { slices.Sort(v); return v[len(v)/2] }
	fmt.Printf("%d logical CPUs, Go %s; operations per second in thousands\n\n  %-34s", runtime.GOMAXPROCS(0), runtime.Version(), "workers")
	for _, n := range counts {
		fmt.Printf("%8d", n)
	}
	raw := make([][]float64, len(programs))
	for p, prog := range programs {
		fmt.Printf("\n  %-34s", prog.name)
		for c := range counts {
			raw[p] = append(raw[p], median(got[p][c]))
			fmt.Printf("%8.0f", raw[p][c]/1000)
		}
	}
	fmt.Printf("\n\nspeedup, with 'nothing shared' as the scale (1 worker = 1, perfect = n)\n")
	ns, rel := make([]float64, len(counts)), make([][]float64, len(programs))
	for c, n := range counts {
		ns[c] = float64(n)
	}
	for p, prog := range programs {
		fmt.Printf("  %-34s", prog.name)
		for c := range counts {
			rel[p] = append(rel[p], raw[p][c]/raw[0][c]*ns[c]*raw[0][0]/raw[p][0])
			fmt.Printf("%8.1f", rel[p][c])
		}
		fmt.Println()
	}
	fmt.Printf("  %-34s", "'nothing shared', not corrected")
	for c := range counts {
		fmt.Printf("%8.1f", raw[0][c]/raw[0][0])
	}
	fmt.Println("\n\nfit")
	for p := 1; p < len(programs); p++ {
		report(programs[p].name, ns, rel[p], " times one worker")
	}

	fmt.Println("\nPostgreSQL 18.7, measured in Module 08, Chapter 10 (connections → queries per second)")
	conns := []float64{1, 8, 16, 32, 64, 256}
	report("reads", conns, []float64{13223, 105074, 210842, 226612, 237729, 129963}, "/s")
	writes := []float64{1283, 7049, 12229, 20775, 34352, 26104}
	report("updates", conns, writes, "/s")
	l, s, k := fit(conns[:4], writes[:4])
	fmt.Printf("  updates, from 1 to 32 connections only: predicts %.0f/s at 64 (measured %.0f) and %.0f/s at 256 (measured %.0f)\n", usl(64, l, s, k), writes[4], usl(256, l, s, k), writes[5])
}
