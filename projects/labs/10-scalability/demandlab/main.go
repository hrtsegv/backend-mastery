// Command demandlab looks for the bottleneck of a small system, and shows what
// happens when more capacity is added in the right place and in the wrong one.
// A request needs 5 ms of CPU in one of the app instances, then makes two queries of
// 4 ms. Each query goes to one of four database partitions, and 55% go to the first.
// Virtual time.
//
//	go run ./10-scalability/demandlab      # about 10 s, no server needed
package main

import (
	"fmt"
	"slices"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	appWork, queryWork = 0.005, 0.004
	appCores, dbCores  = 4, 8
	queries            = 2
	seconds            = 60.0
)

type system struct {
	name string
	apps int
	hot  float64 // share of the queries that go to the first partition
	hits float64 // share of the queries that a cache answers
	db   int     // cores per partition
}

type outcome struct {
	p50, p99, done float64
	app            float64
	parts          [4]float64
}

func (y system) run(seed uint64, rate float64) outcome {
	s := sim.New(seed)
	apps := make([]*sim.Station, y.apps)
	for i := range apps {
		apps[i] = s.Station(appCores)
	}
	var parts [4]*sim.Station
	for i := range parts {
		parts[i] = s.Station(y.db)
	}
	times, done, turn := &sim.Sample{}, 0, 0
	s.Arrivals(func(float64) float64 { return rate }, func() {
		at, left := s.Now(), queries
		var query func()
		query = func() {
			if left == 0 {
				times.Add(s.Now() - at)
				if s.Now() <= seconds {
					done++
				}
				return
			}
			left--
			if s.Rand.Float64() < y.hits {
				s.After(0.0003, query)
				return
			}
			p := 0
			if s.Rand.Float64() >= y.hot {
				p = 1 + s.Rand.IntN(3)
			}
			parts[p].Do(s.Rand.ExpFloat64()*queryWork, query)
		}
		turn++
		apps[turn%y.apps].Do(s.Rand.ExpFloat64()*appWork, query)
	})
	s.Run(seconds)
	o := outcome{p50: 1000 * times.Q(0.5), p99: 1000 * times.Q(0.99), done: float64(done) / seconds}
	for _, a := range apps {
		o.app += a.Used / seconds / appCores / float64(y.apps)
	}
	for i, p := range parts {
		o.parts[i] = p.Used / seconds / float64(y.db)
	}
	return o
}

// limits computes the highest rate that each resource allows: cores / (visits × work).
func (y system) limits() (app, hottest float64) {
	app = float64(y.apps*appCores) / appWork
	share := max(y.hot, (1-y.hot)/3)
	hottest = float64(y.db) / (queries * (1 - y.hits) * share * queryWork)
	return app, hottest
}

func main() {
	systems := []system{
		{"as it is: 3 instances", 3, 0.55, 0, dbCores},
		{"2 more instances", 5, 0.55, 0, dbCores},
		{"3 instances, cache answers 60%", 3, 0.55, 0.6, dbCores},
		{"3 instances, partitions balanced", 3, 0.25, 0, dbCores},
		{"5 instances, partitions balanced", 5, 0.25, 0, dbCores},
	}
	rates := []float64{1000, 1400, 1600, 1750, 1900, 2100, 2300, 2700, 3100, 3500, 3900}
	out, wg := make([][]outcome, len(systems)), sync.WaitGroup{}
	for i, y := range systems {
		out[i] = make([]outcome, len(rates))
		for j, rate := range rates {
			wg.Go(func() { out[i][j] = y.run(uint64(100*i+j), rate) })
		}
	}
	wg.Wait()

	fmt.Println("1. The system as it is, one minute at each rate")
	fmt.Printf("   %-10s %10s %9s %9s %6s %30s %10s\n", "requests/s", "completed", "p50 ms", "p99 ms", "app", "busy: partitions 1 to 4", "db average")
	for j, rate := range rates[:6] {
		o := out[0][j]
		average := (o.parts[0] + o.parts[1] + o.parts[2] + o.parts[3]) / 4
		fmt.Printf("   %-10.0f %10.0f %9.0f %9.0f %5.0f%% %9.0f%% %5.0f%% %5.0f%% %5.0f%% %9.0f%%\n", rate, o.done, o.p50, o.p99, 100*o.app, 100*o.parts[0], 100*o.parts[1], 100*o.parts[2], 100*o.parts[3], 100*average)
	}

	fmt.Println("\n2. What each change buys")
	fmt.Printf("   %-36s %14s %14s %26s\n", "", "limit of app", "of partition 1", "highest rate, p99 < 100 ms")
	for i, y := range systems {
		app, db := y.limits()
		best := 0.0
		for j, o := range out[i] {
			if o.p99 < 100 {
				best = max(best, rates[j])
			}
		}
		fmt.Printf("   %-36s %12.0f/s %12.0f/s %24.0f/s\n", y.name, app, db, best)
	}

	fmt.Println("\n3. More instances against an overloaded partition: 2,000 requests/s for one minute")
	for _, n := range []int{3, 5, 10} {
		o := system{"", n, 0.55, 0, dbCores}.run(uint64(900+n), 2000)
		fmt.Printf("   %2d instances: completed %4.0f/s, p99 %5.0f ms, app %2.0f%% busy, partition 1 %3.0f%%\n", n, o.done, o.p99, 100*o.app, 100*slices.Max(o.parts[:]))
	}
}
