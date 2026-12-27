// Toillab calculates with the work that comes back every week.
//
//	team      when does a team have no time left to save time?
//	tasks     which of twelve tasks do you automate first?
//	rotation  how many people should take turns at being on call?
//	releases  1,000 changes in small and in large packages
//
// All numbers at the top of each part are assumptions. Put in your own.
//
//	go run ./21-production-engineering/toillab           # all four
//	go run ./21-production-engineering/toillab team      # only one
package main

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
)

func main() {
	parts := []struct {
		name string
		run  func()
	}{{"team", team}, {"tasks", tasks}, {"rotation", rotation}, {"releases", releases}}
	found := false
	for _, p := range parts {
		if len(os.Args) > 1 && !slices.Contains(os.Args[1:], p.name) {
			continue
		}
		if found {
			fmt.Println()
		}
		found = true
		p.run()
	}
	if !found {
		fmt.Println("Which part: team, tasks, rotation or releases?")
		os.Exit(2)
	}
}

// ---- team

const (
	hours   = 180.0 // per week: six people with 30 hours each
	growth  = 0.008 // more repeated work per week, because the number of users grows by half per year
	saves   = 0.05  // an hour of automating saves 3 minutes in every week that follows ...
	easy    = 60.0  // ... as long as there are 60 hours of repeated work. Later, less: the easy things are done
	promise = 110.0 // hours per week that are promised for new features
	years   = 2
)

func team() {
	rules := []struct {
		name string
		// improve returns the hours for automating, if so many are free after the repeated work.
		improve func(free float64) float64
	}{
		{"new features only", func(float64) float64 { return 0 }},
		{"features first, automate if time is left", func(free float64) float64 { return max(0, free-promise) }},
		{"a tenth of the time first, whatever happens", func(free float64) float64 { return min(free, hours/10) }},
	}
	play := func(start float64, improve func(float64) float64, someoneLeaves bool) (repeated, features float64) {
		repeated = start
		for week := range 52 * years {
			have := hours
			if someoneLeaves && week >= 20 && week < 40 { // until the successor has started
				have -= hours / 6
			}
			work := min(repeated, have)
			auto := improve(have - work)
			features += have - work - auto
			repeated += repeated*growth - auto*saves*min(1, repeated/easy)
		}
		return min(repeated, hours), features
	}
	fmt.Printf("Six people, two years. Repeated work at the end, in hours per week (of %.0f), and hours for features in total\n\n%-46s", hours, "It begins with")
	starts := []float64{40, 60, 70, 80}
	for _, s := range starts {
		fmt.Printf(" %14s", fmt.Sprintf("%.0f h per week", s))
	}
	fmt.Printf(" %16s\n", "60, one leaves")
	for _, r := range rules {
		fmt.Printf("%-46s", r.name)
		for _, s := range starts {
			repeated, features := play(s, r.improve, false)
			fmt.Printf(" %14s", fmt.Sprintf("%3.0f / %5.0f", repeated, features))
		}
		repeated, features := play(60, r.improve, true)
		fmt.Printf(" %16s\n", fmt.Sprintf("%3.0f / %5.0f", repeated, features))
	}
}

// ---- tasks

type task struct {
	name     string
	minutes  float64 // each time
	perWeek  float64
	automate float64 // hours
}

func (t task) weekly() float64 { return t.minutes * t.perWeek / 60 }

func tasks() {
	const budget, upkeep, weeks = 8.0, 0.002, 52 // hours per week; share of the hours that each automation costs per week
	list := []task{
		{"practice losing a region", 480, 0.08, 50},
		{"monthly report", 240, 0.25, 24},
		{"set up a new customer", 120, 1.5, 80},
		{"copy a database for tests", 90, 2, 30},
		{"release by hand", 60, 3, 60},
		{"renew certificates", 45, 0.3, 8},
		{"correct an invoice", 30, 4, 90},
		{"read the night's error mails", 20, 7, 10},
		{"free space on a disk", 15, 3, 6},
		{"give somebody a permission", 10, 15, 12},
		{"answer 'where is my order?'", 8, 25, 16},
		{"restart the importer", 5, 10, 4},
	}
	payback := func(t task) float64 { return t.automate / t.weekly() }
	fmt.Printf("%-32s %10s %10s %12s %12s\n", "Task", "min each", "h per week", "h to build", "pays after")
	byPayback := slices.Clone(list)
	slices.SortFunc(byPayback, func(a, b task) int { return cmp.Compare(payback(a), payback(b)) })
	sum := 0.0
	for _, t := range byPayback {
		sum += t.weekly()
		fmt.Printf("%-32s %10.0f %10.1f %12.0f %12s\n", t.name, t.minutes, t.weekly(), t.automate, fmt.Sprintf("%.0f weeks", payback(t)))
	}
	fmt.Printf("%-32s %10s %10.1f\n\n", "together", "", sum)
	saved := func(order []task) (total float64) {
		var done []task
		left, i := order[0].automate, 0
		for range weeks {
			for _, t := range done {
				total += t.weekly() - t.automate*upkeep
			}
			for b := budget; b > 0 && i < len(order); {
				use := min(b, left)
				b, left = b-use, left-use
				if left == 0 {
					done = append(done, order[i])
					if i++; i < len(order) {
						left = order[i].automate
					}
				}
			}
		}
		return total
	}
	longest, most := slices.Clone(list), slices.Clone(list)
	slices.SortFunc(longest, func(a, b task) int { return cmp.Compare(b.minutes, a.minutes) })
	slices.SortFunc(most, func(a, b task) int { return cmp.Compare(b.weekly(), a.weekly()) })
	fmt.Printf("%.0f hours per week for automating, one year. Hours saved in this year:\n", budget)
	fmt.Printf("  the longest task first            %4.0f\n", saved(longest))
	fmt.Printf("  the most hours per week first     %4.0f\n", saved(most))
	fmt.Printf("  what pays for itself soonest      %4.0f\n", saved(byPayback))
}

// ---- rotation

func rotation() {
	const perWeek, atNight, kinds, remember, simulated = 2.0, 0.4, 15, 26, 400 // years
	fmt.Printf("%.0f incidents per week, %.0f%% at night, %d kinds of incidents\n\n", perWeek, 100*atNight, kinds)
	fmt.Printf("%-10s %18s %18s %34s\n", "People", "weeks per year", "broken nights", "has seen this in the last 6 months")
	for _, n := range []int{2, 3, 4, 6, 8, 12, 20} {
		rng := rand.New(rand.NewPCG(21, uint64(n)))
		weights, sum := make([]float64, kinds), 0.0 // some kinds are frequent, most are rare
		for i := range weights {
			weights[i] = 1 / float64(i+1)
			sum += weights[i]
		}
		last := make([][]int, n)
		for i := range last {
			last[i] = make([]int, kinds)
			for k := range last[i] {
				last[i][k] = math.MinInt32
			}
		}
		known, all := 0, 0
		for week := range 52 * simulated {
			person := week % n
			for range 14 { // half a day each
				if rng.Float64() >= perWeek/14 {
					continue
				}
				x, k := rng.Float64()*sum, 0
				for x > weights[k] && k < kinds-1 {
					x -= weights[k]
					k++
				}
				all++
				if week-last[person][k] <= remember {
					known++
				}
				last[person][k] = week
			}
		}
		fmt.Printf("%-10d %18.0f %18.0f %33.0f%%\n", n, 52/float64(n), 52*perWeek*atNight/float64(n), 100*float64(known)/float64(all))
	}
}

// ---- releases

func releases() {
	const (
		changes = 10_000 // the result is given for 1,000
		perDay  = 20.0
		faulty  = 0.02
		notice  = 15.0 // minutes until a bad release has been noticed and is back
		test    = 20.0 // minutes for each step of the search for the change that's to blame
	)
	fmt.Printf("1,000 changes, %.0f per working day, %.0f%% of them are faulty\n\n", perDay, 100*faulty)
	fmt.Printf("%-22s %10s %10s %12s %14s %20s %18s\n", "In one release", "releases", "fail", "that is", "bad minutes", "search, each time", "waiting time")
	rng := rand.New(rand.NewPCG(21, 0))
	isFaulty := make([]bool, changes) // the same changes for each size
	for i := range isFaulty {
		isFaulty[i] = rng.Float64() < faulty
	}
	for _, size := range []int{1, 5, 20, 100} {
		count, failed, search, waiting := 0, 0, 0.0, 0.0 // waiting in days, for good changes
		good := 0
		for release := range changes / size {
			bad := 0
			for i := range size {
				if isFaulty[release*size+i] {
					bad++
				}
			}
			extra := 0.0 // days until this package is out
			count++
			for left, rest := bad, size; left > 0; left, rest = left-1, rest-1 {
				failed++
				count++ // once more, without the change that's to blame
				find := math.Ceil(math.Log2(float64(rest))) * test
				search += find
				extra += (notice + find) / (8 * 60)
			}
			good += size - bad
			waiting += float64(size-bad) * (float64(size-1)/2/perDay + extra)
		}
		k := 1000.0 / changes
		each := 0.0
		if failed > 0 {
			each = search / float64(failed)
		}
		wait := fmt.Sprintf("%.1f days", waiting/float64(good))
		if d := waiting / float64(good); d < 0.5 {
			wait = fmt.Sprintf("%.0f min", d*8*60)
		}
		name := fmt.Sprintf("%d changes", size)
		if size == 1 {
			name = "1 change"
		}
		fmt.Printf("%-22s %10.0f %10.0f %12s %14.0f %20s %18s\n", name, float64(count)*k, float64(failed)*k,
			fmt.Sprintf("%.0f%%", 100*float64(failed)/float64(count)), float64(failed)*k*notice, fmt.Sprintf("%.0f min", each), wait)
	}
}
