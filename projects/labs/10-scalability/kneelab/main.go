// Command kneelab asks how busy a server may be before waiting takes over, and what
// changes the answer: variance, the number of servers, and how the work is divided.
// It simulates in virtual time.
//
//	go run ./10-scalability/kneelab      # about 20 s, no server needed
package main

import (
	"fmt"
	"math"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const work = 0.010 // mean service time, seconds

type result struct{ mean, p99 float64 } // of the waiting time

// run sends jobs to `stations` groups of `servers` servers and returns the waits.
func run(seed uint64, stations, servers int, rho, arrivalCV2 float64, service sim.Dist, mean float64, jobs int) *sim.Sample {
	s, waits := sim.New(seed), &sim.Sample{}
	sts := make([]*sim.Station, stations)
	for i := range sts {
		sts[i] = s.Station(servers)
	}
	gap := sim.Varied(mean/(rho*float64(servers*stations)), arrivalCV2)
	left := jobs
	var next func()
	next = func() {
		at, w := s.Now(), service(s.Rand)
		sts[s.Rand.IntN(stations)].Do(w, func() { waits.Add(s.Now() - at - w) })
		if left--; left > 0 {
			s.After(gap(s.Rand), next)
		}
	}
	next()
	s.Run(math.Inf(1))
	return waits
}

// grid runs f for all cells at the same time and returns the results in order.
func grid[T any](rows, cols int, f func(r, c int) T) [][]T {
	out, wg := make([][]T, rows), sync.WaitGroup{}
	for r := range rows {
		out[r] = make([]T, cols)
		for c := range cols {
			wg.Go(func() { out[r][c] = f(r, c) })
		}
	}
	wg.Wait()
	return out
}

// kingman is the approximation of the mean wait for one server, in service times.
func kingman(rho, ca2, cs2 float64) float64 { return rho / (1 - rho) * (ca2 + cs2) / 2 }

// sakasegawa extends it to c servers.
func sakasegawa(c int, rho, ca2, cs2 float64) float64 {
	return math.Pow(rho, math.Sqrt(2*float64(c+1))-1) / (float64(c) * (1 - rho)) * (ca2 + cs2) / 2
}

func main() {
	fmt.Println("1. One server: mean wait in service times, simulated (Kingman's formula)")
	rhos := []float64{0.5, 0.7, 0.8, 0.9, 0.95}
	cases := []struct {
		name     string
		ca2, cs2 float64
	}{
		{"regular arrivals, equal jobs", 0, 0}, {"random arrivals, equal jobs", 1, 0}, {"random arrivals, random jobs", 1, 1},
		{"random arrivals, a few long jobs", 1, 9}, {"bursts, random jobs", 9, 1},
	}
	w := grid(len(cases), len(rhos), func(r, c int) float64 {
		return run(uint64(10*r+c), 1, 1, rhos[c], cases[r].ca2, sim.Varied(work, cases[r].cs2), work, 3_000_000).Mean() / work
	})
	fmt.Printf("   %-36s %-12s", "", "Ca², Cs²")
	for _, rho := range rhos {
		fmt.Printf("%14.0f%%", 100*rho)
	}
	for r, k := range cases {
		fmt.Printf("\n   %-36s %-12s", k.name, fmt.Sprintf("%.0f, %.0f", k.ca2, k.cs2))
		for c, rho := range rhos {
			fmt.Printf("%15s", fmt.Sprintf("%.1f (%.1f)", math.Abs(w[r][c]), kingman(rho, k.ca2, k.cs2)))
		}
	}

	fmt.Println("\n\n2. More servers behind one queue (Ca² = Cs² = 1)")
	servers := []int{1, 2, 4, 8, 16, 64, 256}
	at := []float64{0.7, 0.8, 0.9, 0.95}
	m := grid(len(servers), len(at), func(r, c int) result {
		s := run(uint64(100+10*r+c), 1, servers[r], at[c], 1, sim.Exp(work), work, 3_000_000)
		return result{mean: s.Mean() / work, p99: s.Q(0.99) / work}
	})
	fmt.Printf("   %-9s %-47s   %-47s %s\n", "servers", "mean wait in service times (formula)", "p99 wait in service times", "highest load with a p99 wait")
	fmt.Printf("   %-9s", "")
	for range 2 {
		for _, rho := range at {
			fmt.Printf("%11.0f%%", 100*rho)
		}
		fmt.Print("  ")
	}
	fmt.Println(" of one service time")
	for r, c := range servers {
		fmt.Printf("   %-9d", c)
		for i, rho := range at {
			fmt.Printf("%12s", fmt.Sprintf("%.2f (%.2f)", m[r][i].mean, sakasegawa(c, rho, 1, 1)))
		}
		fmt.Print("  ")
		for i := range at {
			fmt.Printf("%12.2f", m[r][i].p99)
		}
		// Exact for this model: P(wait > t) = ErlangC · exp(-(c - offered)·t/work)
		best := 0.0
		for rho := 0.001; rho < 1; rho += 0.001 {
			if sim.ErlangC(c, rho*float64(c))*math.Exp(-float64(c)*(1-rho)) <= 0.01 {
				best = rho
			}
		}
		fmt.Printf("  %17.0f%%\n", 100*best)
	}

	fmt.Println("\n3. Sixteen workers at 80%, divided in different ways (a random queue is chosen)")
	split := []int{1, 4, 16}
	d := grid(len(split), 1, func(r, _ int) result {
		s := run(uint64(200+r), split[r], 16/split[r], 0.8, 1, sim.Exp(work), work, 3_000_000)
		return result{mean: s.Mean() * 1000, p99: s.Q(0.99) * 1000}
	})
	for r, n := range split {
		fmt.Printf("   %2d queues with %2d workers: mean wait %5.1f ms, p99 %6.1f ms\n", n, 16/n, d[r][0].mean, d[r][0].p99)
	}

	fmt.Println("\n4. One slow report among a hundred requests: 99% take 2 ms, 1% take 300 ms, 8 workers")
	const small, large, share = 0.002, 0.300, 0.01
	mean := (1-share)*small + share*large
	second := (1-share)*small*small + share*large*large
	fmt.Printf("   mean %.2f ms, Cs² = %.0f; reports are 1%% of the requests and %.0f%% of the work\n", 1000*mean, second/(mean*mean)-1, 100*share*large/mean)
	type mix struct{ p50, p99, slow float64 }
	// Reports go through a station of their own when there is one. With a cap, they
	// first need one of a few permits and then share the queue with everybody else.
	mixed := func(seed uint64, rho float64, shared, own, permits int) mix {
		s, a, b := sim.New(seed), &sim.Sample{}, &sim.Sample{}
		one := s.Station(shared)
		report := func(done func()) { one.Do(large, done) }
		if own > 0 {
			two := s.Station(own)
			report = func(done func()) { two.Do(large, done) }
		}
		var waiting sim.Queue[func()]
		direct := report
		if permits > 0 {
			report = func(done func()) {
				start := func() {
					direct(func() {
						permits++
						if waiting.Len() > 0 {
							permits--
							waiting.Pop()()
						}
						done()
					})
				}
				if permits == 0 {
					waiting.Push(start)
					return
				}
				permits--
				start()
			}
		}
		s.Arrivals(func(float64) float64 { return rho * 8 / mean }, func() {
			at := s.Now()
			if s.Rand.Float64() < share {
				report(func() { b.Add(s.Now() - at) })
			} else {
				one.Do(small, func() { a.Add(s.Now() - at) })
			}
		})
		s.Run(8000)
		return mix{a.Q(0.5) * 1000, a.Q(0.99) * 1000, b.Q(0.99) * 1000}
	}
	loads := []float64{0.5, 0.7}
	plans := []struct {
		name                 string
		shared, own, permits int
	}{{"all in one queue", 8, 0, 0}, {"3 workers for requests, 5 for reports", 3, 5, 0}, {"one queue, at most 5 reports at a time", 8, 0, 5}}
	x := grid(len(loads), len(plans), func(r, c int) mix {
		return mixed(uint64(300+10*r+c), loads[r], plans[c].shared, plans[c].own, plans[c].permits)
	})
	for r, rho := range loads {
		for c, plan := range plans {
			v := x[r][c]
			fmt.Printf("   load %.0f%%, %-40s requests p50 %5.1f ms, p99 %6.1f ms; reports p99 %6.0f ms\n", 100*rho, plan.name+":", v.p50, v.p99, v.slow)
		}
	}

	fmt.Println("\n5. The same minute on two dashboards: 8 workers, 60% load, and 130% for ten seconds")
	s := sim.New(400)
	st := s.Station(8)
	perSecond, used := make([]sim.Sample, 60), make([]float64, 61)
	s.Arrivals(func(now float64) float64 {
		if now >= 20 && now < 30 {
			return 1.3 * 8 / work
		}
		return 0.6 * 8 / work
	}, func() {
		at := s.Now()
		st.Do(s.Rand.ExpFloat64()*work, func() {
			if i := int(at); i < 60 {
				perSecond[i].Add(s.Now() - at)
			}
		})
	})
	all := sim.Sample{}
	for i := range 60 {
		before := st.Used
		s.Run(float64(i + 1))
		used[i] = (st.Used - before) / 8
	}
	s.Run(70)
	sum := 0.0
	for i := range 60 {
		sum += used[i]
	}
	for i := range perSecond {
		for q := 0.0005; q < 1; q += 0.001 {
			all.Add(perSecond[i].Q(q))
		}
	}
	fmt.Printf("   averages of one minute: CPU %.0f%%, p99 %.0f ms\n   second by second:", 100*sum/60, 1000*all.Q(0.99))
	for _, i := range []int{10, 19, 20, 22, 25, 29, 32, 36, 40} {
		fmt.Printf("\n     %2d s: CPU %3.0f%%, p50 %5.0f ms, p99 %5.0f ms", i, 100*min(used[i], 1), 1000*perSecond[i].Q(0.5), 1000*perSecond[i].Q(0.99))
	}
	fmt.Println()

	fmt.Println("\n6. Servers needed so that at most 20% of the jobs wait (exact, Erlang C)")
	for _, offered := range []int{1, 10, 100, 1000, 10000} {
		c := offered + 1
		for sim.ErlangC(c, float64(offered)) > 0.2 {
			c++
		}
		fmt.Printf("   work for %5d servers: %5d needed, %4d spare = %.1f × √%d, utilization %.0f%%\n", offered, c, c-offered, float64(c-offered)/math.Sqrt(float64(offered)), offered, 100*float64(offered)/float64(c))
	}
}
