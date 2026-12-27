// Pushlab is about changes that aren't code. Part one sends twelve wrong files to a service, past six
// checks. Part two asks what a program should do with a file that it can't read. Part three asks
// which of 4,096 combinations of flags are worth a test.
//
//	go run ./21-production-engineering/pushlab
package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

func main() {
	files()
	unreadable()
	flags()
}

func files() {
	s := &setting{requests: record(10_000), day: "2026-12-27"}
	for i := range 100 {
		v := 2
		if i%10 == 0 {
			v = 1
		}
		s.versions = append(s.versions, v)
	}
	s.order = rand.New(rand.NewPCG(3, 4)).Perm(100)
	header := func(first string) {
		fmt.Printf("%-47s %8s", first, "at once")
		for _, c := range checks {
			fmt.Printf("%9s", c.name)
		}
		fmt.Println()
	}
	show := func(all []change) {
		found := make([]int, len(checks))
		for _, w := range all {
			b := w.edit(good())
			failed, _ := minute(s.requests, s.fleet(good(), b, 100), s.day)
			fmt.Printf("%-47s %7.1f%%", w.name, 100*float64(failed[1])/float64(len(s.requests)))
			for i, c := range checks {
				r := c.run(s, good(), b)
				if r != "" {
					found[i]++
				}
				fmt.Printf("%9s", r)
			}
			fmt.Println()
		}
		fmt.Printf("%-47s %8s", "", "")
		for _, n := range found {
			fmt.Printf("%9s", fmt.Sprintf("%d/%d", n, len(all)))
		}
		fmt.Println()
	}
	header("Twelve mistakes. Which check stops them?")
	show(wrong)
	fmt.Println()
	header("Ten ordinary changes. Which check complains?")
	show(right)
	at, _ := minute(s.requests, s.fleet(good(), wrong[8].edit(good()), 100), s.day)
	_, steps := s.steps(good(), wrong[8].edit(good()))
	normal, _ := minute(s.requests, s.fleet(good(), write(good()), 100), s.day)
	fmt.Printf("\nThe switch, ten minutes until somebody has taken it back: %d requests fail. In steps: %d\n",
		10*(at[1]-normal[1]), steps-normal[1])
	later, _ := minute(s.requests, s.fleet(good(), wrong[11].edit(good()), 100), "2027-01-01")
	fmt.Printf("The last one, on January 1: %.0f%% fail\n", 100*float64(later[1])/float64(len(s.requests)))
	best(s)
}

// best looks for the smallest set of checks that finds as much as all six together.
func best(s *setting) {
	found := make([]int, len(checks)) // one bit for each mistake
	all := 0
	for i, c := range checks {
		for j, w := range wrong {
			if c.run(s, good(), w.edit(good())) != "" {
				found[i] |= 1 << j
			}
		}
		all |= found[i]
	}
	for size := 1; size <= len(checks); size++ {
		for set := range 1 << len(checks) {
			got, names := 0, []string{}
			for i := range checks {
				if set>>i&1 == 1 {
					got |= found[i]
					names = append(names, checks[i].name)
				}
			}
			if len(names) == size && got == all {
				fmt.Printf("The smallest set that finds as much as all six: %s\n", strings.Join(names, " + "))
				return
			}
		}
	}
}

// unreadable: a new file every five minutes, and for one hour something is wrong with them. A
// hundred instances. Now and then one is replaced, and after half an hour, 30 are added.
func unreadable() {
	fmt.Printf("\nFor one hour, the files can't be read. What does the program do?\n\n")
	fmt.Printf("%-40s %34s %34s\n", "", "every second one is bad", "all of them are bad")
	fmt.Printf("%-40s", "")
	for range 2 {
		fmt.Printf(" %13s %8s %11s", "capacity lost", "at worst", "file's age")
	}
	fmt.Println()
	for _, w := range []struct {
		name         string
		stops, saved bool
	}{
		{"it stops", true, false},
		{"it keeps the last one that worked", false, false},
		{"... and has it after a restart, too", false, true},
	} {
		fmt.Printf("%-40s", w.name)
		for _, all := range []bool{false, true} {
			rng := rand.New(rand.NewPCG(5, 6))
			running := make([]bool, 100)
			for i := range running {
				running[i] = true
			}
			lost, have, age, oldest, worst := 0, 0, 0, 0, 0.0
			for t := range 60 {
				bad := all || t/5%2 == 0
				if bad {
					age++
				} else {
					age = 0
				}
				oldest = max(oldest, age)
				if t == 30 {
					running = append(running, make([]bool, 30)...)
				}
				gone := 0
				for i := range running {
					if rng.IntN(300) == 0 { // replaced once in five hours: releases, moves, crashes
						running[i] = false
					}
					switch {
					case !bad, w.saved:
						running[i] = true
					case w.stops:
						running[i] = false
					}
					have++
					if !running[i] {
						lost++
						gone++
					}
				}
				worst = max(worst, float64(gone)/float64(len(running)))
			}
			fmt.Printf(" %12.0f%% %7.0f%% %7d min", 100*float64(lost)/float64(have), 100*worst, oldest)
		}
		fmt.Println()
	}
}

// flags: twelve of them are switched one after the other. A bug needs one, two or three of them in a
// certain state. Which tests find it before a customer does?
func flags() {
	const n, runs = 12, 5000
	type set struct {
		name        string
		tests       int
		plan, night int
	}
	sets := []*set{{name: "everything off, everything on"}, {name: "today, and each flag switched alone"},
		{name: "all pairs"}, {name: "100 by chance"}, {name: "before each switch: what comes next"},
		{name: "... and every flag that's on, off again"}}
	pairs := allPairs(n)
	plans, nights, counted := 0, 0, 0
	rng := rand.New(rand.NewPCG(7, 8))
	for range runs {
		today := rng.IntN(1 << n)
		// The bug: these flags, in this state.
		size := []int{1, 1, 1, 1, 1, 1, 2, 2, 2, 3}[rng.IntN(10)]
		mask := 0
		for _, f := range rng.Perm(n)[:size] {
			mask |= 1 << f
		}
		want := rng.IntN(1<<n) & mask
		hit := func(state int) bool { return state&mask == want }
		if hit(today) {
			continue // Customers know this one already.
		}
		counted++
		order := rng.Perm(n)
		states := []int{today}
		for _, f := range order {
			states = append(states, states[len(states)-1]^1<<f)
		}
		planned := -1 // after how many switches do customers meet it?
		for i, s := range states {
			if hit(s) {
				planned = i
				break
			}
		}
		// Instead, at some moment before that, somebody switches a flag off in a hurry.
		at := rng.IntN(n + 1)
		emergency, on := false, states[at]
		if on != 0 && (planned < 0 || at < planned) {
			f := rng.IntN(n)
			for on>>f&1 == 0 {
				f = rng.IntN(n)
			}
			emergency = hit(on ^ 1<<f)
		}
		if planned > 0 {
			plans++
		}
		if emergency {
			nights++
		}
		var chance []int
		for range 100 {
			chance = append(chance, rng.IntN(1<<n))
		}
		alone := []int{today}
		for f := range n {
			alone = append(alone, today^1<<f)
		}
		upTo := func(k int) (next, off []int) {
			for i := 1; i <= min(k+1, n); i++ {
				next = append(next, states[i])
				for f := range n {
					if states[i-1]>>f&1 == 1 {
						off = append(off, states[i-1]^1<<f)
					}
				}
			}
			return next, off
		}
		for i, s := range sets {
			tests := func(k int) []int {
				next, off := upTo(k)
				if k == n {
					for f := range n {
						if states[n]>>f&1 == 1 {
							off = append(off, states[n]^1<<f)
						}
					}
				}
				return [][]int{{0, 1<<n - 1}, alone, pairs, chance, next, append(off, next...)}[i]
			}
			any := func(all []int) bool {
				for _, t := range all {
					if hit(t) {
						return true
					}
				}
				return false
			}
			if planned > 0 && any(tests(planned-1)) {
				s.plan++
			}
			if emergency && any(tests(at)) {
				s.night++
			}
			s.tests += len(tests(n))
		}
	}
	fmt.Printf("\n12 flags, and each is switched once. Bugs that a test finds before customers do:\n\n")
	fmt.Printf("%-46s %8s %16s %24s\n", "", "tests", "in the plan", "after a hasty switch-off")
	for _, s := range sets {
		fmt.Printf("%-46s %8.0f %15.0f%% %23.0f%%\n", s.name, float64(s.tests)/float64(counted),
			100*float64(s.plan)/float64(plans), 100*float64(s.night)/float64(nights))
	}
}

// allPairs builds a small set of combinations in which any two flags have all four states.
func allPairs(n int) []int {
	rng := rand.New(rand.NewPCG(9, 10))
	type pair struct{ a, b, state int }
	open := map[pair]bool{}
	for a := range n {
		for b := range a {
			for s := range 4 {
				open[pair{a, b, s}] = true
			}
		}
	}
	covers := func(t int, p pair) bool { return t>>p.a&1 == p.state&1 && t>>p.b&1 == p.state>>1 }
	var tests []int
	for len(open) > 0 {
		best, most := 0, -1
		for range 1000 {
			t, k := rng.IntN(1<<n), 0
			for p := range open {
				if covers(t, p) {
					k++
				}
			}
			if k > most {
				best, most = t, k
			}
		}
		for p := range open {
			if covers(best, p) {
				delete(open, p)
			}
		}
		tests = append(tests, best)
	}
	return tests
}
