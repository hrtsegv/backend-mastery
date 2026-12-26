// Command pressurelab shows what a queue is good for and what it is not, where the
// work waits when a dependency becomes slow, and how credits divide work between
// fast and slow consumers. Virtual time.
//
//	go run ./10-scalability/pressurelab      # about 10 s, no server needed
package main

import (
	"fmt"
	"sync"

	"backend-mastery/labs/internal/sim"
)

// ---- 1. One service with a queue of limited length ----

const (
	workers = 8
	work    = 0.008 // so 1,000 requests per second
	patient = 1.0   // seconds until the caller gives up
)

type load func(now float64) float64

type queueResult struct {
	offered, refused, late, inTime int
	p99                            float64
	drained                        float64 // seconds after the overload until the wait is short again
}

// serve runs a service whose queue holds `size` requests (-1: no limit).
func serve(seed uint64, size int, rate load, from, to, end float64) queueResult {
	s := sim.New(seed)
	st, r, times := s.Station(workers), queueResult{}, &sim.Sample{}
	r.drained = -1
	s.Arrivals(func(now float64) float64 {
		if now > end {
			return 0
		}
		return rate(now)
	}, func() {
		at := s.Now()
		counts := at >= from && at < to
		if counts {
			r.offered++
		}
		if size >= 0 && st.Busy == workers && st.Queue.Len() >= size {
			if counts {
				r.refused++
			}
			return
		}
		st.Do(s.Rand.ExpFloat64()*work, func() {
			took := s.Now() - at
			if at >= to && r.drained < 0 && took < 0.1 {
				r.drained = at - to
			}
			if !counts {
				return
			}
			times.Add(took)
			if took > patient {
				r.late++
			} else {
				r.inTime++
			}
		})
	})
	s.Run(end)
	r.p99 = times.Q(0.99)
	return r
}

// ---- 2. A service whose dependency becomes slow ----

type chainResult struct {
	needsC, others [3]float64 // share answered in time: before, during and after
	waitingB       int        // highest number of requests inside B
}

// chain sends 1,000 requests per second to B. Half of them need C, which becomes ten
// times slower for 30 s. B can work on 100 requests at a time. At most `limit` of
// them may be waiting for C; the others get an error at once.
func chain(seed uint64, limit int) chainResult {
	const slowFrom, slowTo, end = 20.0, 50.0, 90.0
	s := sim.New(seed)
	c, inside, calling := s.Station(20), 0, 0
	var waiting sim.Queue[func()]
	r := chainResult{}
	var ok, all [2][3]int
	leave := func() {
		inside--
		if waiting.Len() > 0 {
			inside++
			waiting.Pop()()
		}
	}
	s.Arrivals(func(float64) float64 { return 1000 }, func() {
		at, kind := s.Now(), s.Rand.IntN(2)
		phase := 0
		if at >= slowTo+10 {
			phase = 2
		} else if at >= slowFrom+5 && at < slowTo {
			phase = 1
		} else if at >= slowFrom {
			return // the transitions are not counted
		}
		all[kind][phase]++
		answer := func(good bool) {
			if good && s.Now()-at <= patient {
				ok[kind][phase]++
			}
			leave()
		}
		run := func() {
			if kind == 1 { // does not need C
				s.After(s.Rand.ExpFloat64()*0.010, func() { answer(true) })
				return
			}
			if limit > 0 && calling >= limit {
				s.After(0.0002, func() { answer(false) })
				return
			}
			calling++
			w := s.Rand.ExpFloat64() * 0.020
			if s.Now() >= slowFrom && s.Now() < slowTo {
				w *= 10
			}
			c.Do(w, func() { calling--; answer(true) })
		}
		if inside >= 100 {
			waiting.Push(run)
		} else {
			inside++
			run()
		}
		r.waitingB = max(r.waitingB, inside+waiting.Len())
	})
	s.Run(end)
	for p := range 3 {
		r.needsC[p] = 100 * float64(ok[0][p]) / float64(max(1, all[0][p]))
		r.others[p] = 100 * float64(ok[1][p]) / float64(max(1, all[1][p]))
	}
	return r
}

// ---- 3. Credits ----

// consume gives 10,000 jobs of 10 ms to four consumers; the last one is ten times
// slower. A consumer gets a new job for each one that it finishes, and starts with
// `credits` of them. The result is the time until all are done, and the longest time
// that a job spent waiting inside a consumer. network is the time for one message.
func consume(credits int, network float64) (total, inside, idle float64) {
	const jobs = 10_000
	s := sim.New(9)
	left, busy := jobs, 0.0
	for i := range 4 {
		st, w := s.Station(1), 0.010
		if i == 3 {
			w = 0.100
		}
		var give func()
		give = func() {
			if left == 0 {
				return
			}
			left--
			s.After(network, func() {
				at := s.Now()
				st.Do(w, func() {
					inside = max(inside, s.Now()-at-w)
					total = s.Now()
					busy += w
					s.After(network, give) // the credit goes back
				})
			})
		}
		s.After(0, func() {
			for range credits {
				give()
			}
		})
	}
	s.Run(1e9)
	return total, inside, 1 - busy/(4*total)
}

func parallel[T any](n int, f func(i int) T) []T {
	out, wg := make([]T, n), sync.WaitGroup{}
	for i := range n {
		wg.Go(func() { out[i] = f(i) })
	}
	wg.Wait()
	return out
}

func main() {
	fmt.Printf("1. A service that can do 1,000 requests per second; callers wait for %.0f s\n", patient)
	fmt.Printf("   %-10s | %-40s | %s\n", "", "a burst: 5,000/s for 0.1 s, else 500/s", "overload: 1,300/s for 60 s, then 700/s")
	fmt.Printf("   %-10s | %12s %12s %13s | %10s %12s %10s %8s %16s\n", "queue", "refused", "too late", "p99", "in time/s", "refused/s", "late/s", "p99", "normal again")
	sizes := []int{0, 10, 100, 500, 1000, 5000, -1}
	type pair struct{ burst, over queueResult }
	for i, p := range parallel(len(sizes), func(i int) pair {
		return pair{
			serve(uint64(i), sizes[i], func(now float64) float64 {
				if now >= 10 && now < 10.1 {
					return 5000
				}
				return 500
			}, 10, 10.1, 20),
			serve(uint64(50+i), sizes[i], func(now float64) float64 {
				if now >= 10 && now < 70 {
					return 1300
				}
				return 700
			}, 10, 70, 200),
		}
	}) {
		name := "no limit"
		if sizes[i] >= 0 {
			name = fmt.Sprint(sizes[i])
		}
		b, o := p.burst, p.over
		fmt.Printf("   %-10s | %7d/%-4d %12d %10.0f ms | %10.0f %12.0f %10.0f %6.1f s %14.1f s\n", name, b.refused, b.offered, b.late, 1000*b.p99,
			float64(o.inTime)/60, float64(o.refused)/60, float64(o.late)/60, o.p99, o.drained)
	}

	fmt.Println("\n2. Service B works on at most 100 requests at a time; half need C, which is ten times slower for 30 s")
	fmt.Printf("   %-34s %30s %30s %14s\n", "calls from B to C", "answered: requests that need C", "requests that do not", "most inside B")
	limits := []int{0, 40}
	for i, r := range parallel(len(limits), func(i int) chainResult { return chain(uint64(80+i), limits[i]) }) {
		name := "no limit of their own"
		if limits[i] > 0 {
			name = fmt.Sprintf("at most %d, then an error", limits[i])
		}
		show := func(v [3]float64) string { return fmt.Sprintf("%.0f%% → %.0f%% → %.0f%%", v[0], v[1], v[2]) }
		fmt.Printf("   %-34s %30s %30s %14d\n", name, show(r.needsC), show(r.others), r.waitingB)
	}

	fmt.Println("\n3. 10,000 jobs of 10 ms for four consumers, one of them ten times slower; a message takes 5 ms")
	fmt.Printf("   %-24s %12s %26s %18s\n", "credits per consumer", "all done", "longest wait in a consumer", "consumers idle")
	for _, n := range []int{1, 2, 4, 20, 200, 2500} {
		total, inside, idle := consume(n, 0.005)
		fmt.Printf("   %-24d %10.1f s %24.1f s %17.0f%%\n", n, total, inside, 100*idle)
	}
}
