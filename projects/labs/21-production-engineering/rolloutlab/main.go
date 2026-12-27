// Rolloutlab brings one new version to 100 instances in eight ways. The version has one of six
// faults, or none. How many requests fail before the old version is back?
//
// Then: how many requests does a canary need until its silence means something? And why does a
// version sometimes look worse than itself?
//
//	go run ./21-production-engineering/rolloutlab
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

const (
	rate   = 2000. // requests per second
	normal = .001  // of them fail on an ordinary day
	tick   = 10.   // seconds
	runs   = 400

	alert = .01      // of all requests in five minutes, and somebody is called
	human = 10 * 60. // seconds until they've looked, understood and decided
	day   = 24 * 3600.
	limit = 4. // the comparison stops the rollout at this many standard deviations
)

// fault says which share of requests fails on new and old instances. share is how much of the
// fleet is new, age is for how long a new instance has been running, in seconds.
type fault struct {
	name   string
	starts bool
	new    func(share, age float64) float64
	old    func(share float64) float64
}

func same(float64) float64 { return normal }

var faults = []fault{
	{"doesn't start", false, func(_, _ float64) float64 { return 1 }, same},
	{"2% of calls fail", true, func(_, _ float64) float64 { return normal + .02 }, same},
	{"0.1 -> 0.3%", true, func(_, _ float64) float64 { return .003 }, same},
	{"dies after 3 h", true, func(_, age float64) float64 {
		if age > 3*3600 {
			return .5
		}
		return normal
	}, same},
	{"if 60% are new", true, func(share, _ float64) float64 {
		if share > .6 {
			return .3
		}
		return normal
	}, func(share float64) float64 {
		if share > .6 {
			return .3
		}
		return normal
	}},
	{"hurts the old", true, func(_, _ float64) float64 { return normal },
		func(share float64) float64 { return normal + .05*share }},
}

var good = fault{"none", true, func(_, _ float64) float64 { return normal }, same}

type step struct{ share, minutes float64 }

type plan struct {
	name     string
	steps    []step
	ready    bool    // a new instance only gets requests when it says that it's ready
	compare  bool    // stop if new and old instances differ
	bothWays bool    // ... also if the old ones are worse
	alone    bool    // an alarm brings the old version back, without waiting for a person
	undo     float64 // seconds for the way back, if everything is new
}

var plans = []plan{
	{"everything at once", []step{{1, 0}}, false, false, false, false, 180},
	{"rolling, 25% at a time", []step{{.25, 1}, {.5, 1}, {.75, 1}, {1, 0}}, true, false, false, false, 180},
	{"blue/green, switch at once", []step{{1, 0}}, true, false, false, false, 10},
	{"1% for 10 min, one graph for all", []step{{.01, 10}, {.25, 1}, {.5, 1}, {.75, 1}, {1, 0}}, true, false, false, false, 180},
	{"1% for 10 min, compared", []step{{.01, 10}, {.25, 1}, {.5, 1}, {.75, 1}, {1, 0}}, true, true, false, false, 180},
	{"1, 5, 25, 50%, 10 min each", []step{{.01, 10}, {.05, 10}, {.25, 10}, {.5, 10}, {1, 0}}, true, true, true, false, 180},
	{"... and back by itself on an alarm", []step{{.01, 10}, {.05, 10}, {.25, 10}, {.5, 10}, {1, 0}}, true, true, true, true, 180},
	{"... and 4 hours at 5%", []step{{.01, 10}, {.05, 240}, {.25, 10}, {.5, 10}, {1, 0}}, true, true, true, true, 180},
}

// run returns how many requests failed because of the new version, and whether it was stopped.
func (p plan) run(f fault, rng *rand.Rand) (failed float64, stopped bool) {
	if !f.starts && p.ready {
		return 0, true // The first new instance never gets a request, and the rollout waits.
	}
	type cohort struct{ share, since float64 }
	var fleet []cohort
	share, next, at := 0., 0, 0.
	var bad, all [2]float64 // since the step began: 0 is new, 1 is old
	var last []float64      // share of failed requests in the last five minutes
	called := math.Inf(1)
	for t := 0.; t < day; t += tick {
		if next < len(p.steps) && t >= at {
			fleet = append(fleet, cohort{p.steps[next].share - share, t})
			share, at = p.steps[next].share, t+60*p.steps[next].minutes
			next++
			bad, all = [2]float64{}, [2]float64{}
		}
		n := rate * tick
		var errs [2]float64
		for _, c := range fleet {
			errs[0] += draw(n*c.share*f.new(share, t-c.since), rng)
		}
		errs[1] = draw(n*(1-share)*f.old(share), rng)
		failed += errs[0] + errs[1] - n*normal
		for i, part := range []float64{share, 1 - share} {
			bad[i] += errs[i]
			all[i] += n * part
		}
		last = append(last, (errs[0]+errs[1])/n)
		if len(last) > 30 {
			last = last[1:]
		}
		if len(last) == 30 && mean(last) > alert && math.IsInf(called, 1) {
			called = t
			if !p.alone {
				called += human
			}
		}
		z := worse(bad, all)
		if t >= called || p.compare && (z > limit || p.bothWays && z < -limit) {
			// The way back: from here to the old version, evenly.
			back := p.undo * max(share, .1)
			for s := 0.; s < back; s += tick {
				left := 1 - s/back
				failed += n * ((1-share*left)*f.old(share*left) - normal)
				for _, c := range fleet {
					failed += n * c.share * left * f.new(share*left, t+s-c.since)
				}
			}
			return failed, true
		}
	}
	return failed, false
}

// worse says by how many standard deviations the new instances are worse than the old ones.
func worse(bad, all [2]float64) float64 {
	if all[0] == 0 || all[1] == 0 || bad[0]+bad[1] < 10 {
		return 0
	}
	p := (bad[0] + bad[1]) / (all[0] + all[1])
	return (bad[0]/all[0] - bad[1]/all[1]) / math.Sqrt(p*(1-p)*(1/all[0]+1/all[1]))
}

// draw is a random count with the given mean.
func draw(mean float64, rng *rand.Rand) float64 {
	if mean > 50 {
		return math.Max(0, math.Round(mean+math.Sqrt(mean)*rng.NormFloat64()))
	}
	n, p := 0., rng.Float64()
	for e := math.Exp(-mean); p > e; n++ {
		p *= rng.Float64()
	}
	return n
}

func main() {
	fmt.Printf("%.0f requests/s, %.1f%% fail on an ordinary day. Failed because of the new version, median of %d\n\n",
		rate, 100*normal, runs)
	fmt.Printf("%-34s", "")
	for _, f := range faults {
		fmt.Printf("%17s", f.name)
	}
	fmt.Printf("%12s %14s\n", "good: done", "false alarms")
	var wg sync.WaitGroup
	rows := make([]string, len(plans))
	for i, p := range plans {
		wg.Go(func() {
			rng := rand.New(rand.NewPCG(21, uint64(i)))
			rows[i] = fmt.Sprintf("%-34s", p.name)
			for _, f := range faults {
				var all []float64
				for range runs {
					n, _ := p.run(f, rng)
					all = append(all, n)
				}
				slices.Sort(all)
				rows[i] += fmt.Sprintf("%17s", thousands(all[runs/2]))
			}
			minutes, alarms := 0., 0
			for _, s := range p.steps {
				minutes += s.minutes
			}
			for range runs {
				if _, stopped := p.run(good, rng); stopped {
					alarms++
				}
			}
			rows[i] += fmt.Sprintf("%8.0f min %13.1f%%", minutes, 100*float64(alarms)/runs)
		})
	}
	wg.Wait()
	for _, r := range rows {
		fmt.Println(r)
	}
	silence()
	warmup()
	surge()
}

// silence: how many requests until a rise of the error rate is seen, nine times out of ten?
func silence() {
	fmt.Printf("\nHow long does a canary have to run until it notices a rise? (9 of 10 times, %.0f standard deviations)\n\n", limit)
	fmt.Printf("%-16s %10s %26s %26s\n", "Errors", "requests", "2,000/s: 1% / 5% / 25%", "50/s: 1% / 5% / 25%")
	for _, p := range []float64{.0015, .002, .003, .01, .05} {
		// The old fleet is much larger, so its error rate is taken as known.
		n := math.Pow((limit*math.Sqrt(normal*(1-normal))+1.28*math.Sqrt(p*(1-p)))/(p-normal), 2)
		row := fmt.Sprintf("0.1 -> %-5s%%    %10s", fmt.Sprintf("%.4g", 100*p), thousands(n))
		for _, r := range []float64{2000, 50} {
			var cells string
			for _, share := range []float64{.01, .05, .25} {
				cells += fmt.Sprintf("%9s", length(n/(r*share)))
			}
			row += cells
		}
		fmt.Println(row)
	}
}

// warmup deploys a version that is the same as the old one. Its cache is empty at first.
func warmup() {
	const deploys, minutes, perMinute = 200, 10, 1200
	type server struct {
		cache map[uint64]int
		order []uint64
	}
	// ask returns the time of one request in ms: 1 with the cache, 20 more without.
	ask := func(s *server, z *rand.Zipf, rng *rand.Rand) float64 {
		k := z.Uint64()
		t := .5 + rng.ExpFloat64()
		if _, ok := s.cache[k]; !ok {
			t += 20
			s.cache[k] = 1
			s.order = append(s.order, k)
			if len(s.cache) > 20_000 { // the oldest goes
				delete(s.cache, s.order[0])
				s.order = s.order[1:]
			}
		}
		return t
	}
	var mu sync.Mutex
	alarms := map[string]int{}
	var slow [minutes + 1][2]float64
	var wg sync.WaitGroup
	for part := range 8 {
		wg.Go(func() {
			rng := rand.New(rand.NewPCG(21, uint64(100+part)))
			z := rand.NewZipf(rng, 1.1, 10, 1_000_000)
			for range deploys / 8 {
				var s [3]*server // new, old, and an old one that has just been started
				for i := range s {
					s[i] = &server{cache: map[uint64]int{}}
				}
				for range 300_000 {
					ask(s[1], z, rng)
				}
				hit := [3]bool{}
				for m := 1; m <= minutes; m++ {
					var sum, sq [3]float64
					for range perMinute {
						for i := range s {
							t := ask(s[i], z, rng)
							sum[i] += t
							sq[i] += t * t
						}
					}
					variance := func(i int) float64 { m := sum[i] / perMinute; return sq[i]/perMinute - m*m }
					for _, i := range []int{1, 2} {
						d := (sum[0] - sum[i]) / perMinute / math.Sqrt((variance(0)+variance(i))/perMinute)
						hit[i] = hit[i] || d > limit
					}
					mu.Lock()
					slow[m][0] += sum[0] / perMinute / deploys
					slow[m][1] += sum[1] / perMinute / deploys
					mu.Unlock()
				}
				mu.Lock()
				for i, name := range map[int]string{1: "old instances that have been running", 2: "an old one, started at the same time"} {
					if hit[i] {
						alarms[name]++
					}
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	fmt.Printf("\nThe same version again, %d times. A cache of 20,000 entries is empty at first\n\n", deploys)
	fmt.Printf("  mean time in minute 1 / 3 / 10: new %.1f / %.1f / %.1f ms, old %.1f ms\n",
		slow[1][0], slow[3][0], slow[10][0], slow[1][1])
	for _, name := range []string{"old instances that have been running", "an old one, started at the same time"} {
		fmt.Printf("  compared with %-40s %5.1f%% false alarms\n", name, 100*float64(alarms[name])/deploys)
	}
}

// surge is the arithmetic of a rolling update in Kubernetes with its defaults, 25% and 25%.
func surge() {
	fmt.Printf("\nA rolling update with the defaults of Kubernetes, if each instance is at 80%%\n\n")
	fmt.Printf("%10s %12s %18s %14s\n", "instances", "at most", "available at least", "load on each")
	for _, n := range []float64{2, 3, 4, 8, 10, 20} {
		up, down := math.Ceil(.25*n), math.Floor(.25*n)
		fmt.Printf("%10.0f %12.0f %18.0f %13.0f%%\n", n, n+up, n-down, 80*n/(n-down))
	}
}

func mean(x []float64) (m float64) {
	for _, v := range x {
		m += v
	}
	return m / float64(len(x))
}

func length(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second))
	switch {
	case d < 90*time.Second:
		return fmt.Sprintf("%.0f s", d.Seconds())
	case d < 90*time.Minute:
		return fmt.Sprintf("%.0f min", d.Minutes())
	case d < 48*time.Hour:
		return fmt.Sprintf("%.0f h", d.Hours())
	}
	return fmt.Sprintf("%.0f days", d.Hours()/24)
}

func thousands(x float64) string {
	n := int(math.Round(max(x, 0)))
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
