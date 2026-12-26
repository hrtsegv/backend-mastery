// Command gatelab collects real measurements of three functions: the old version, the same
// version once more, and one that does 5% more work. Then it lets eight rules decide 10,000 times
// whether a change made the program slower. How often are they wrong? All of it happens on a
// quiet computer and on one with neighbours. At the end, it looks at a quantity that isn't noisy.
//
//	go run ./16-performance/gatelab           # about 40 s, no server needed
//	go run ./16-performance/gatelab -clock    # 16 s: does the clock of this computer stay the same?
package main

import (
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/16-performance/internal/load"
)

const (
	samples = 150
	each    = 40 * time.Millisecond // one line of `go test -bench -count` in small
	runs    = 10
)

//go:noinline
func work(n int) uint64 {
	x := uint64(n) | 1
	m := map[uint64]uint64{}
	for i := range n {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		if i%16 == 0 {
			m[x%256] += x
		}
	}
	return uint64(len(m)) + x
}

func bench(n int) float64 {
	began, ops := time.Now(), 0
	for time.Since(began) < each {
		load.Sink += work(n)
		ops++
	}
	return float64(time.Since(began).Nanoseconds()) / float64(ops)
}

type data struct{ old, same, worse []float64 }

func collect() data {
	var d data
	for range samples {
		d.old = append(d.old, bench(20_000))
		d.same = append(d.same, bench(20_000))
		d.worse = append(d.worse, bench(21_000))
	}
	return d
}

// neighbours uses other cores at random times, like other jobs on the same machine.
func neighbours(on *atomic.Bool) {
	for i := range 2 * runtime.NumCPU() / 3 {
		go func() {
			r := rand.New(rand.NewPCG(uint64(i), 1))
			for on.Load() {
				for end := time.Now().Add(time.Duration(r.IntN(1500)) * time.Millisecond); time.Now().Before(end) && on.Load(); {
					load.Burn(time.Millisecond)
				}
				time.Sleep(time.Duration(r.IntN(1500)) * time.Millisecond)
			}
		}()
	}
}

func mean(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func median(v []float64) float64 {
	v = slices.Sorted(slices.Values(v))
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

// differ is the test that benchstat uses (Mann-Whitney), with a normal approximation.
func differ(a, b []float64) (p float64) {
	u := 0.0
	for _, x := range a {
		for _, y := range b {
			if x < y {
				u++
			} else if x == y {
				u += 0.5
			}
		}
	}
	n, m := float64(len(a)), float64(len(b))
	z := (math.Abs(u-n*m/2) - 0.5) / math.Sqrt(n*m*(n+m+1)/12)
	return math.Erfc(z / math.Sqrt2)
}

// ratio compares each run with its neighbour in time. If the computer becomes slower, both do.
func ratio(a, b []float64) float64 {
	r := make([]float64, len(a))
	for i := range a {
		r[i] = b[i] / a[i]
	}
	return median(r)
}

type rule struct {
	name  string
	runs  int
	apart bool // the old numbers come from another time
	alarm func(old, now []float64) bool
}

var rules = []rule{
	{"1 run each, alarm above 5%", 1, false, func(a, b []float64) bool { return b[0] > 1.05*a[0] }},
	{"10 runs each, mean, above 5%", runs, false, func(a, b []float64) bool { return mean(b) > 1.05*mean(a) }},
	{"10 runs each, median, above 3%", runs, false, func(a, b []float64) bool { return median(b) > 1.03*median(a) }},
	{"  the old 10 are from another time", runs, true, func(a, b []float64) bool { return median(b) > 1.03*median(a) }},
	{"10 pairs, median of the ratios, above 3%", runs, false, func(a, b []float64) bool { return ratio(a, b) > 1.03 }},
	{"30 pairs, median of the ratios, above 3%", 3 * runs, false, func(a, b []float64) bool { return ratio(a, b) > 1.03 }},
	{"10 runs each, p < 0.05", runs, false, func(a, b []float64) bool { return median(b) > median(a) && differ(a, b) < 0.05 }},
	{"10 runs each, p < 0.05 and above 3%", runs, false, func(a, b []float64) bool { return median(b) > 1.03*median(a) && differ(a, b) < 0.05 }},
}

// rate lets a rule decide many times. The runs of old and new follow each other in turn, so both
// sides see the same minute. Only with apart, the old ones are from somewhere else.
func rate(r rule, old, now []float64) float64 {
	rng := rand.New(rand.NewPCG(3, 9))
	alarms := 0
	const times = 10_000
	a, b := make([]float64, r.runs), make([]float64, r.runs)
	for range times {
		at := rng.IntN(samples - r.runs + 1)
		from := at
		if r.apart {
			from = rng.IntN(samples - r.runs + 1)
		}
		copy(a, old[from:])
		copy(b, now[at:])
		if r.alarm(a, b) {
			alarms++
		}
	}
	return float64(alarms) / times
}

// ---------------------------------------------------------------- growth

func linear(ids []int) int {
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		seen[id] = struct{}{}
	}
	return len(seen)
}

func quadratic(ids []int) int {
	var seen []int
	for _, id := range ids {
		if !slices.Contains(seen, id) {
			seen = append(seen, id)
		}
	}
	return len(seen)
}

// growth is the time for 8n divided by the time for n: about 8 if the time is proportional.
func growth(f func([]int) int, n int) float64 {
	best := func(n int) float64 {
		ids := rand.New(rand.NewPCG(1, 1)).Perm(n)
		b := math.Inf(1)
		for range 7 {
			began := time.Now()
			load.Sink += uint64(f(ids))
			b = min(b, float64(time.Since(began)))
		}
		return b
	}
	return best(8*n) / best(n)
}

// clock keeps four cores busy and prints how much work they do in each second. On a computer that
// is fit for measurements, all the numbers are the same.
func clock() {
	fmt.Print("Work per ns, second by second, with 4 busy cores:\n  ")
	for range 16 {
		var total atomic.Int64 // rounds per µs, of all four
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				const n = 200_000
				began, rounds := time.Now(), 0
				for time.Since(began) < time.Second {
					load.Spin(n)
					rounds += n
				}
				total.Add(int64(float64(rounds) / float64(time.Since(began).Microseconds())))
			})
		}
		wg.Wait()
		fmt.Printf(" %.2f", float64(total.Load())/4/1000)
	}
	fmt.Println()
}

func main() {
	only := flag.Bool("clock", false, "only check whether the clock of the processor stays the same")
	flag.Parse()
	load.CheckPower()
	if *only {
		clock()
		return
	}
	load.Calibrate()
	quiet := collect()
	grown := [][2]float64{{growth(linear, 1000), growth(quadratic, 1000)}}
	var on atomic.Bool
	on.Store(true)
	neighbours(&on)
	time.Sleep(200 * time.Millisecond)
	noisy := collect()
	grown = append(grown, [2]float64{growth(linear, 1000), growth(quadratic, 1000)})
	on.Store(false)

	fmt.Printf("1. %d measurements of each function, one after the other in turn\n", samples)
	for i, d := range []data{quiet, noisy} {
		s := slices.Sorted(slices.Values(d.old))
		fmt.Printf("   %-18s the old version: median %.1f µs, 5%% of the runs below %.1f and 5%% above %.1f. Medians of the others: %+.1f%%, %+.1f%%\n",
			[]string{"quiet:", "with neighbours:"}[i], median(d.old)/1000, s[samples/20]/1000, s[samples-1-samples/20]/1000, 100*(median(d.same)/median(d.old)-1), 100*(median(d.worse)/median(d.old)-1))
	}

	fmt.Println("\n2. Is the new version slower? 10,000 decisions for each rule")
	fmt.Printf("   %-42s | %-34s | %-34s\n", "", "quiet", "with neighbours")
	fmt.Printf("   %-42s | %16s %17s | %16s %17s\n", "", "false alarms", "5% found", "false alarms", "5% found")
	for _, r := range rules {
		fmt.Printf("   %-42s", r.name)
		for _, d := range []data{quiet, noisy} {
			fmt.Printf(" | %15.1f%% %16.1f%%", 100*rate(r, d.old, d.same), 100*rate(r, d.old, d.worse))
		}
		fmt.Println()
	}
	fmt.Println("\n   If a rule gives a false alarm in 2.5% of the cases and 100 benchmarks are compared, at least one")
	fmt.Printf("   of them raises an alarm in %.0f%% of all pull requests\n", 100*(1-math.Pow(1-0.025, 100)))

	fmt.Println("\n3. Eight times as many IDs: how much longer does it take?")
	for i, g := range grown {
		fmt.Printf("   %-18s with a map %5s times, with a slice that is searched %5s times\n", []string{"quiet:", "with neighbours:"}[i], strconv.FormatFloat(g[0], 'f', 1, 64), strconv.FormatFloat(g[1], 'f', 1, 64))
	}
}
