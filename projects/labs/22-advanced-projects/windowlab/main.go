// Command windowlab knows every single event of a service, and compares it with what a metrics
// database says about it. First: three meanings of "how many in the last minute". Then: what
// happens to an answer if several stores each calculate a part of it.
//
//	go run ./22-advanced-projects/windowlab    # 6 s, always the same result
package main

import (
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
)

func main() {
	increases()
	parts()
}

type point struct{ t, v float64 } // seconds

// ---- 1. three meanings of an increase

const (
	scrape = 15.0
	hour   = 3600.0
	window = 60.0
)

// lastMinusFirst takes only what lies in the window (from, to].
func lastMinusFirst(p []point, from, to float64) float64 {
	in := within(p, from, to)
	if len(in) < 2 {
		return 0
	}
	return climb(in)
}

// extrapolated does what Prometheus 3.17 does with increase(x[1m]), for counters without a start time.
func extrapolated(p []point, from, to float64) float64 {
	in := within(p, from, to)
	if len(in) < 2 {
		return 0
	}
	result, first, last := climb(in), in[0], in[len(in)-1]
	sampled := last.t - first.t
	average := sampled / float64(len(in)-1)
	start, end := first.t-from, to-last.t
	if start >= average*1.1 {
		start = average / 2
	}
	if result > 0 && first.v >= 0 {
		start = min(start, sampled*first.v/result) // a counter wasn't below 0
	}
	if end >= average*1.1 {
		end = average / 2
	}
	return result * (sampled + start + end) / sampled
}

// anchored begins with the last sample before the window.
func anchored(p []point, from, to float64) float64 {
	i := sort.Search(len(p), func(i int) bool { return p[i].t > from })
	j := sort.Search(len(p), func(i int) bool { return p[i].t > to })
	if i > 0 && p[i-1].t > from-300 {
		i--
	}
	if j-i < 2 {
		return 0
	}
	return climb(p[i:j])
}

func within(p []point, from, to float64) []point {
	i := sort.Search(len(p), func(i int) bool { return p[i].t > from })
	j := sort.Search(len(p), func(i int) bool { return p[i].t > to })
	return p[i:j]
}

func climb(p []point) (sum float64) {
	for i := 1; i < len(p); i++ {
		if p[i].v >= p[i-1].v {
			sum += p[i].v - p[i-1].v
		} else {
			sum += p[i].v
		}
	}
	return sum
}

func increases() {
	r := rand.New(rand.NewPCG(22, 5))
	cases := []struct {
		name    string
		events  func() []float64 // times within the hour
		restart bool
		missing int // scrapes that failed, one after the other
	}{
		{"10 per second, all the time", func() []float64 { return spread(r, 36_000, 0, hour) }, false, 0},
		{"6 errors in the hour, each one alone", func() []float64 { return spread(r, 6, 0, hour) }, false, 0},
		{"1,000 at once, in 5 seconds", func() []float64 { at := r.Float64() * (hour - 5); return spread(r, 1000, at, at+5) }, false, 0},
		{"10 per second, the program restarts", func() []float64 { return spread(r, 36_000, 0, hour) }, true, 0},
		{"10 per second, 4 scrapes fail", func() []float64 { return spread(r, 36_000, 0, hour) }, false, 4},
	}
	ways := []func([]point, float64, float64) float64{lastMinusFirst, extrapolated, anchored}
	fmt.Printf("1. A counter, scraped every %.0f seconds, and %.0f windows of %.0f seconds that lie side by side.\n", scrape, hour/window, window)
	fmt.Println("   The sum of all windows, compared with what really happened (average of 300 hours):")
	fmt.Printf("   %-40s %16s %16s %16s\n", "", "last - first", "extrapolated", "from before")
	for _, c := range cases {
		const runs = 300
		var sums [3]float64
		truth := 0.0
		for range runs {
			events := c.events()
			truth += float64(len(events))
			p := scrapes(r, events, c.restart, c.missing)
			for i, f := range ways {
				for w := range int(hour / window) {
					from, to := float64(w)*window, float64(w+1)*window
					sums[i] += f(p, from, to)
				}
			}
		}
		fmt.Printf("   %-40s", c.name)
		for i := range ways {
			fmt.Printf(" %15.1f%%", 100*sums[i]/truth)
		}
		fmt.Println()
	}
	// One single error, and the window of a minute that contains it.
	var says [3]map[string]int
	for i := range says {
		says[i] = map[string]int{}
	}
	const n = 10_000
	for range n {
		events := []float64{1000 + r.Float64()*60}
		p := scrapes(r, events, false, 0)
		w := math.Floor(events[0] / window)
		for i, f := range ways {
			says[i][fmt.Sprintf("%.2f", f(p, w*window, (w+1)*window))]++
		}
	}
	fmt.Println("   One single error. The window in which it happened says:")
	for i := range ways {
		fmt.Printf("     %-14s", []string{"last - first", "extrapolated", "from before"}[i])
		for _, v := range slices.Sorted(maps.Keys(says[i])) {
			fmt.Printf("  %s in %.0f%%", v, 100*float64(says[i][v])/n)
		}
		fmt.Println()
	}
}

func spread(r *rand.Rand, n int, from, to float64) []float64 {
	e := make([]float64, n)
	for i := range e {
		e[i] = from + r.Float64()*(to-from)
	}
	slices.Sort(e)
	return e
}

// scrapes returns the samples of a counter that began long before, at 5,000,000.
func scrapes(r *rand.Rand, events []float64, restart bool, missing int) (p []point) {
	offset, base := r.Float64()*scrape, 5_000_000.0
	again := math.Inf(1)
	if restart {
		again = r.Float64() * hour
	}
	gap := 1 + r.IntN(230-missing)
	for i := range int(hour/scrape) + 2 {
		t := offset + float64(i-1)*scrape
		if missing > 0 && i >= gap && i < gap+missing {
			continue
		}
		n := float64(sort.SearchFloat64s(events, t))
		if t >= again {
			n -= float64(sort.SearchFloat64s(events, again)) + base
		}
		p = append(p, point{t, n + base})
	}
	return p
}

// ---- 2. one answer from several stores

func parts() {
	const (
		stores    = 3
		instances = 60
		routes    = 20
		trials    = 2000
	)
	r := rand.New(rand.NewPCG(22, 6))
	type row struct {
		name      string
		wrong     int
		sum, most float64
	}
	rows := map[string]*row{}
	var order []string
	note := func(name string, got, want float64) {
		x := rows[name]
		if x == nil {
			x = &row{name: name}
			rows[name] = x
			order = append(order, name)
		}
		if off := math.Abs(got-want) / math.Abs(want); off > 1e-9 {
			x.wrong++
			x.sum += off
			x.most = max(x.most, off)
		}
	}
	for range trials {
		// The rates of all series, each of them on one of the stores.
		var by [stores][]float64
		var all []float64
		var perRoute [routes]float64
		var perStore [stores][routes]float64
		for i := range instances {
			busy := math.Exp(r.NormFloat64())
			for route := range routes {
				v := busy * math.Exp(r.NormFloat64()*1.2) * 100 / float64(route+3)
				s := int(hash(uint64(i*routes+route)^r.Uint64()) % stores)
				by[s] = append(by[s], v)
				all = append(all, v)
				perRoute[route] += v
				perStore[s][route] += v
			}
		}
		sums, counts, least, most, avgs, medians := 0.0, 0.0, math.Inf(1), 0.0, 0.0, []float64(nil)
		for _, v := range by {
			sums += sum(v)
			counts += float64(len(v))
			least, most = min(least, slices.Min(v)), max(most, slices.Max(v))
			avgs += sum(v) / float64(len(v)) / stores
			medians = append(medians, quantile(v, 0.5))
		}
		note("sum of the sums", sums, sum(all))
		note("largest of the largest (min: the same)", most, slices.Max(all))
		note("average of the averages, 1,200 series", avgs, sum(all)/float64(len(all)))
		few, total, n := 0.0, 0.0, 0.0
		for _, v := range by { // the first few series of each store are one small service
			mine := v[:1+r.IntN(4)]
			few += sum(mine) / float64(len(mine)) / stores
			total, n = total+sum(mine), n+float64(len(mine))
		}
		note("the same, a service with 3 to 12 series", few, total/n)
		note("all sums / all counts", sums/counts, sum(all)/counts)
		note("middle one of the medians", quantile(medians, 0.5), quantile(all, 0.5))
		// The five busiest routes: every store sends only its own five.
		top := func(v []float64) []int {
			idx := make([]int, len(v))
			for i := range idx {
				idx[i] = i
			}
			slices.SortFunc(idx, func(a, b int) int { return -cmp(v[a], v[b]) })
			return idx[:5]
		}
		var sent [routes]float64
		for _, s := range perStore {
			for _, route := range top(s[:]) {
				sent[route] += s[route]
			}
		}
		got, want := 0.0, 0.0
		for _, route := range top(perRoute[:]) {
			want += perRoute[route]
		}
		for _, route := range top(sent[:]) {
			got += sent[route]
		}
		note("the top 5 of everybody's top 5", got, want)

		// By time: a counter, 9 samples, cut into two blocks in the middle.
		p := make([]point, 9)
		v := 0.0
		for i := range p {
			v += 1000 + r.Float64()*1000
			p[i] = point{float64(i) * scrape, v}
		}
		note("increase: block 1 + block 2", climb(p[:5])+climb(p[5:]), climb(p))
		note("the same, block 2 knows the sample before", climb(p[:5])+climb(p[4:]), climb(p))
	}
	fmt.Printf("\n2. Three stores (or two blocks) calculate, and one program puts it together. %d attempts:\n", trials)
	fmt.Printf("   %-44s %9s %14s %14s\n", "", "wrong", "by, on average", "at worst")
	for _, name := range order {
		x := rows[name]
		avg := 0.0
		if x.wrong > 0 {
			avg = x.sum / float64(x.wrong)
		}
		fmt.Printf("   %-44s %8.0f%% %13.1f%% %13.1f%%\n", x.name, 100*float64(x.wrong)/trials, 100*avg, 100*x.most)
	}
	// How much travels: 1,000,000 series, 5 minutes, 40 services, 60 steps.
	fmt.Println("\n   sum by (service) (rate(...[5m])) over 100,000 series of 40 services, one hour, 60 steps:")
	samples := 100_000 * (65 * 4)
	fmt.Printf("     the samples travel:       %8.1f MB\n", float64(samples)*1.5/1e6)
	fmt.Printf("     each store's sums travel: %8.3f MB\n", float64(stores*40*60*16)/1e6)
}

func hash(x uint64) uint64 {
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	return x ^ x>>33
}

func cmp(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func sum(v []float64) (s float64) {
	for _, x := range v {
		s += x
	}
	return s
}

func quantile(v []float64, q float64) float64 {
	v = slices.Clone(v)
	slices.Sort(v)
	return v[int(q*float64(len(v)-1))]
}
