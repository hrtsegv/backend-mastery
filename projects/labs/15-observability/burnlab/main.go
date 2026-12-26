// Command burnlab lets six alert rules watch the same month. A service promises that 99.9% of
// its requests succeed within 30 days. The lab goes through several kinds of trouble, minute by
// minute, and notes when each rule fires, how much of the error budget is gone by then, and how
// long it keeps ringing afterwards. The last two are months in which nobody should be woken up.
//
//	go run ./15-observability/burnlab      # 2 s, no server needed
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"
)

const (
	month  = 30 * 24 * 60 // minutes
	budget = 0.001        // 99.9%
	start  = 10*24*60 + 9*60
)

type rule struct {
	name string
	fire func(w *windows) bool
	hold int // "for:", in minutes
}

type scenario struct {
	name   string
	perMin float64
	length int // minutes. 0: nothing is wrong, count the alarms of the whole month
	errors func(minute int) float64
}

func main() {
	rules := []rule{
		{"errors > 0.1% for 5 min", func(w *windows) bool { return w.ratio(5) > 0.001 }, 0},
		{"errors > 5% for 5 min", func(w *windows) bool { return w.ratio(5) > 0.05 }, 0},
		{"errors > 0.1%, for: 1h", func(w *windows) bool { return w.ratio(5) > 0.001 }, 60},
		{"burn 14.4 in 1 h", func(w *windows) bool { return w.ratio(60) > 14.4*budget }, 0},
		{"page: 14.4 in 1 h + 5 min, or 6 in 6 h + 30 min", func(w *windows) bool {
			return w.ratio(60) > 14.4*budget && w.ratio(5) > 14.4*budget || w.ratio(360) > 6*budget && w.ratio(30) > 6*budget
		}, 0},
		{"ticket: 1 in 3 days + 6 h", func(w *windows) bool { return w.ratio(4320) > budget && w.ratio(360) > budget }, 0},
	}
	quiet := func(int) float64 { return 0 }
	between := func(length int, e float64) func(int) float64 {
		return func(m int) float64 {
			if m >= start && m < start+length {
				return e
			}
			return 0
		}
	}
	for _, s := range []scenario{
		{"Everything fails for 30 minutes", 6000, 30, between(30, 1)},
		{"2% fail for 5 hours", 6000, 300, between(300, 0.02)},
		{"0.3% fail for 4 days", 6000, 4 * 1440, between(4*1440, 0.003)},
		{"Every 10 minutes, everything fails for 1 minute, for 6 hours", 6000, 360, func(m int) float64 {
			if m >= start && m < start+360 && (m-start)%10 == 0 {
				return 1
			}
			return 0
		}},
		{"A healthy month. At 3 a.m., a backup lets 1% fail for 6 minutes", 6000, 0, func(m int) float64 {
			if m%1440 >= 180 && m%1440 < 186 {
				return 0.01
			}
			return 0
		}},
		{"A healthy month, but only one request per minute", 1, 0, quiet},
	} {
		run(s, rules)
	}
}

func run(s scenario, rules []rule) {
	r := rand.New(rand.NewPCG(1, 18))
	const healthy = 0.0002 // errors that always exist
	w := &windows{}
	type state struct{ since, first, last, alarms int }
	st := make([]state, len(rules))
	for i := range st {
		st[i] = state{since: -1, first: -1, last: -1}
	}
	used := make([]float64, month+1) // share of the monthly budget
	for m := range month {
		requests := s.perMin
		failed := poisson(r, requests*(healthy+s.errors(m)))
		w.add(requests, min(failed, requests))
		used[m+1] = used[m] + min(failed, requests)/(requests*month*budget)
		for i, rule := range rules {
			x := &st[i]
			if !rule.fire(w) {
				x.since = -1
				continue
			}
			if x.since < 0 {
				x.since = m
			}
			if m-x.since == rule.hold {
				x.alarms++
			}
			if m-x.since >= rule.hold {
				if m >= start && x.first < 0 {
					x.first = m
				}
				x.last = m
			}
		}
	}
	if s.length == 0 {
		fmt.Printf("%s (the month uses %.0f%% of its budget)\n", s.name, 100*used[month])
		fmt.Printf("   %-50s %10s\n", "", "alarms")
		for i, rule := range rules {
			fmt.Printf("   %-50s %10d\n", rule.name, st[i].alarms)
		}
		fmt.Println()
		return
	}
	fmt.Printf("%s (takes %.0f%% of the month's budget)\n", s.name, 100*(used[month]-healthy/budget))
	fmt.Printf("   %-50s %10s %12s %14s %8s\n", "", "fires after", "budget gone", "silent after", "alarms")
	for i, rule := range rules {
		x := st[i]
		if x.first < 0 {
			fmt.Printf("   %-50s %10s\n", rule.name, "never")
			continue
		}
		after := "during it"
		if end := start + s.length; x.last >= end {
			after = span(x.last - end + 1)
		}
		fmt.Printf("   %-50s %10s %11.1f%% %14s %8d\n", rule.name, span(x.first-start+1), 100*(used[x.first+1]-used[start]), after, x.alarms)
	}
	fmt.Println()
}

func span(minutes int) string {
	d := time.Duration(minutes) * time.Minute
	switch {
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min", minutes)
	case d < 48*time.Hour:
		return fmt.Sprintf("%.1f h", d.Hours())
	}
	return fmt.Sprintf("%.1f days", d.Hours()/24)
}

// windows answers "what was the error ratio of the last n minutes?"
type windows struct{ total, failed []float64 } // cumulative

func (w *windows) add(total, failed float64) {
	if len(w.total) == 0 {
		w.total, w.failed = []float64{0}, []float64{0}
	}
	n := len(w.total) - 1
	w.total, w.failed = append(w.total, w.total[n]+total), append(w.failed, w.failed[n]+failed)
}

func (w *windows) ratio(minutes int) float64 {
	n := len(w.total) - 1
	from := max(0, n-minutes)
	return (w.failed[n] - w.failed[from]) / (w.total[n] - w.total[from])
}

func poisson(r *rand.Rand, mean float64) float64 {
	if mean > 100 {
		return math.Max(0, math.Round(mean+math.Sqrt(mean)*r.NormFloat64()))
	}
	n, p := 0.0, r.Float64()
	for limit := math.Exp(-mean); p > limit; n++ {
		p *= r.Float64()
	}
	return n
}
