// Command asklab calculates which question is worth asking before you draw a design.
//
// The assignment is one sentence: "Customers want to see where their parcel is." Twelve
// questions are open. For every combination of answers, rules say which design is right, and a
// table says how many weeks a wrong decision costs. Nothing is random in the first two parts:
// all 93,312 combinations are calculated.
//
//	go run ./20-system-design/asklab    # 10 s
package main

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
)

// ---- the assignment: questions, plausible answers, and how likely each one is

type question struct {
	short   string
	answers []string
	p       []float64
}

const (
	parcels = iota
	scans
	looks
	peak
	age
	tell
	history
	lose
	order
	photos
	down
	where
	nQuestions
)

var questions = [nQuestions]question{
	parcels: {"How many parcels per day?", []string{"20,000", "300,000", "4 million", "40 million"}, []float64{.30, .35, .25, .10}},
	scans:   {"How many scans per parcel?", []string{"5", "12", "30"}, []float64{.25, .50, .25}},
	looks:   {"How often do people look?", []string{"2 times", "8 times", "30 times"}, []float64{.30, .50, .20}},
	peak:    {"How high is the peak?", []string{"x 3", "x 8", "x 20"}, []float64{.30, .50, .20}},
	age:     {"How old may the status be?", []string{"2 seconds", "1 minute", "15 minutes"}, []float64{.15, .60, .25}},
	tell:    {"Do we inform people?", []string{"no, they look", "mail", "mail, and shops by webhook"}, []float64{.40, .40, .20}},
	history: {"How long is it kept?", []string{"30 days", "1 year", "10 years"}, []float64{.40, .40, .20}},
	lose:    {"May a scan get lost?", []string{"yes", "no, it's evidence"}, []float64{.50, .50}},
	order:   {"Do scans arrive in order?", []string{"yes", "no"}, []float64{.30, .70}},
	photos:  {"Are there photos?", []string{"no", "yes"}, []float64{.50, .50}},
	down:    {"What if it's down for an hour?", []string{"annoying", "drivers stand still"}, []float64{.70, .30}},
	where:   {"Where are the users?", []string{"one country", "several continents"}, []float64{.70, .30}},
}

var number = map[int][]float64{
	parcels: {20e3, 300e3, 4e6, 40e6},
	scans:   {5, 12, 30},
	looks:   {2, 8, 30},
	peak:    {3, 8, 20},
	history: {30, 365, 3650},
}

type world [nQuestions]int

func (w world) n(q int) float64 { return number[q][w[q]] }

// ---- the design: eight decisions, and the rules that say which option is right

type decision struct {
	name    string
	options []string
	right   func(w world) int
	// weeks[built][needed]: work until it's repaired, or wasted because it wasn't needed
	weeks [][]float64
}

const (
	writesPerServer = 30_000 // commits per second, Module 8, Chapter 10
	readsPerServer  = 50_000 // lookups by key, with a large reserve
	tableLimit      = 2e12   // bytes that one team can still handle in one table
	rowBytes        = 250    // a scan with its indexes
)

var decisions = []decision{
	{"where the scans are stored", []string{"one PostgreSQL", "partitions and an archive", "several shards"},
		func(w world) int {
			perDay := w.n(parcels) * w.n(scans)
			switch {
			case perDay/86400*w.n(peak) > writesPerServer:
				return 2
			case perDay*rowBytes*w.n(history) > tableLimit:
				return 1
			}
			return 0
		}, [][]float64{{0, 3, 26}, {1, 0, 22}, {20, 18, 0}}},
	{"where reads go", []string{"the primary", "replicas or a cache"},
		func(w world) int {
			if w.n(parcels)*w.n(looks)/86400*w.n(peak) > readsPerServer {
				return 1
			}
			return 0
		}, [][]float64{{0, 2}, {1, 0}}},
	{"a log in front of the database", []string{"no", "yes"},
		func(w world) int {
			if w[down] == 1 || w[lose] == 1 && w[tell] == 2 {
				return 1
			}
			return 0
		}, [][]float64{{0, 5}, {6, 0}}},
	{"what the status is", []string{"the last scan that arrived", "calculated from all scans"},
		func(w world) int {
			if w[order] == 1 || w[lose] == 1 {
				return 1
			}
			return 0
		}, [][]float64{{0, 12}, {1, 0}}},
	{"photos", []string{"none", "object storage"},
		func(w world) int { return w[photos] }, [][]float64{{0, 2}, {1, 0}}},
	{"how news reach the browser", []string{"it asks", "a connection stays open"},
		func(w world) int {
			if w[age] == 0 {
				return 1
			}
			return 0
		}, [][]float64{{0, 4}, {5, 0}}},
	{"informing people", []string{"nothing", "outbox and mail", "mail and webhooks"},
		func(w world) int { return w[tell] }, [][]float64{{0, 4, 8}, {3, 0, 4}, {7, 4, 0}}},
	{"regions", []string{"one", "one, with a CDN", "several"},
		func(w world) int {
			if w[where] == 0 {
				return 0
			}
			return 1 + w[down]
		}, [][]float64{{0, 3, 30}, {1, 0, 26}, {25, 22, 0}}},
}

// ---- the calculation

type model struct {
	worlds []world
	need   [][]int       // need[d][world]: the right option
	p      []float64     // how likely each world is
	weeks  [][][]float64 // weeks[d][built][needed]
}

func newModel() *model {
	m := &model{need: make([][]int, len(decisions))}
	var walk func(q int, w world)
	walk = func(q int, w world) {
		if q == nQuestions {
			m.worlds = append(m.worlds, w)
			return
		}
		for a := range questions[q].answers {
			w[q] = a
			walk(q+1, w)
		}
	}
	walk(0, world{})
	for d, dec := range decisions {
		m.need[d] = make([]int, len(m.worlds))
		for i, w := range m.worlds {
			m.need[d][i] = dec.right(w)
		}
	}
	return m
}

// guess returns the same model with these probabilities and costs.
func (m *model) guess(prob func(q, a int) float64, weeks func(w float64) float64) *model {
	g := &model{worlds: m.worlds, need: m.need, p: make([]float64, len(m.worlds))}
	for i, w := range m.worlds {
		g.p[i] = 1
		for q, a := range w {
			g.p[i] *= prob(q, a)
		}
	}
	for _, dec := range decisions {
		var rows [][]float64
		for i := range dec.weeks {
			var row []float64
			for _, x := range dec.weeks[i] {
				row = append(row, weeks(x))
			}
			rows = append(rows, row)
		}
		g.weeks = append(g.weeks, rows)
	}
	return g
}

// know answers the questions in asked, and then takes the option with the least expected
// rework for every decision. It returns the expected weeks and how often everything is right.
func (m *model) know(asked []int) (weeks, allRight float64) {
	group := func(w world) int {
		g := 0
		for _, q := range asked {
			g = g*len(questions[q].answers) + w[q]
		}
		return g
	}
	groups := 1
	for _, q := range asked {
		groups *= len(questions[q].answers)
	}
	of := make([]int, len(m.worlds))
	for i, w := range m.worlds {
		of[i] = group(w)
	}
	choice := make([][]int, len(decisions))
	for d := range decisions {
		n := len(decisions[d].options)
		sum := make([]float64, groups*n) // probability of each needed option, per group
		for i := range m.worlds {
			sum[of[i]*n+m.need[d][i]] += m.p[i]
		}
		choice[d] = make([]int, groups)
		for g := range groups {
			best := -1.0
			for built := range n {
				cost := 0.0
				for needed := range n {
					cost += sum[g*n+needed] * m.weeks[d][built][needed]
				}
				if best < 0 || cost < best {
					best, choice[d][g] = cost, built
				}
			}
			weeks += best
		}
	}
	for i := range m.worlds {
		ok := true
		for d := range decisions {
			ok = ok && choice[d][of[i]] == m.need[d][i]
		}
		if ok {
			allRight += m.p[i]
		}
	}
	return weeks, allRight
}

// changes returns how often another answer to q (drawn by its probabilities) leads to
// another right design, if everything else stays the same.
func (m *model) changes(q int, prob func(q, a int) float64) float64 {
	step := 1
	for k := nQuestions - 1; k > q; k-- {
		step *= len(questions[k].answers)
	}
	total, other := 0.0, 0.0
	for i, w := range m.worlds {
		for a := range questions[q].answers {
			if a == w[q] {
				continue
			}
			j := i + (a-w[q])*step
			p := m.p[i] * prob(q, a)
			total += p
			for d := range decisions {
				if m.need[d][i] != m.need[d][j] {
					other += p
					break
				}
			}
		}
	}
	if total == 0 {
		return 0 // the answer is certain
	}
	return other / total
}

func (m *model) greedy(n int) []int {
	var asked []int
	for range n {
		best, at := -1.0, 0
		for q := range nQuestions {
			if contains(asked, q) {
				continue
			}
			if w, _ := m.know(append(asked[:len(asked):len(asked)], q)); best < 0 || w < best {
				best, at = w, q
			}
		}
		asked = append(asked, at)
	}
	return asked
}

func contains(s []int, x int) bool {
	for _, y := range s {
		if x == y {
			return true
		}
	}
	return false
}

func main() {
	usual := func(q, a int) float64 { return questions[q].p[a] }
	all := newModel()
	m := all.guess(usual, func(w float64) float64 { return w })
	none, right := m.know(nil)
	fmt.Printf("%d combinations of answers. Without a question: %.1f weeks of rework expected,\nand everything is right in %.0f%% of them.\n\n", len(m.worlds), none, 100*right)

	fmt.Println("1. One question alone")
	fmt.Printf("   %-32s %18s %14s\n", "", "other answer,", "saves")
	fmt.Printf("   %-32s %18s %14s\n", "", "other design", "weeks")
	type row struct {
		q           int
		change, sav float64
	}
	var rows []row
	for q := range nQuestions {
		w, _ := m.know([]int{q})
		rows = append(rows, row{q, m.changes(q, usual), none - w})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].sav > rows[j].sav })
	for _, r := range rows {
		fmt.Printf("   %-32s %17.0f%% %14.1f\n", questions[r.q].short, 100*r.change, r.sav)
	}

	fmt.Println("\n2. One question after the other")
	numbers := []int{parcels, looks, scans, peak, history}
	best := m.greedy(6)
	fmt.Printf("   %-5s | %-32s %6s %6s | %-32s %6s %6s\n", "", "numbers first", "weeks", "right", "best next question", "weeks", "right")
	for k := 0; k <= len(best); k++ {
		cell := func(o []int) string {
			if k > len(o) {
				return fmt.Sprintf("%-32s %6s %6s", "", "", "")
			}
			w, r := m.know(o[:k])
			name := "(nothing asked)"
			if k > 0 {
				name = questions[o[k-1]].short
			}
			return fmt.Sprintf("%-32s %6.1f %5.0f%%", name, w, 100*r)
		}
		fmt.Printf("   %-5d | %s | %s\n", k, cell(numbers), cell(best))
	}

	fmt.Println("\n3. Which option do you take if you know nothing?")
	for d, dec := range decisions {
		n := len(dec.options)
		sum := make([]float64, n)
		for i := range m.worlds {
			sum[m.need[d][i]] += m.p[i]
		}
		at, least := 0, -1.0
		for built := range n {
			cost := 0.0
			for needed := range n {
				cost += sum[needed] * dec.weeks[built][needed]
			}
			if least < 0 || cost < least {
				at, least = built, cost
			}
		}
		fmt.Printf("   %-32s %-28s right in %3.0f%%, %4.1f weeks\n", dec.name, dec.options[at], 100*sum[at], least)
		if d == 0 {
			fmt.Printf("   %-32s (one PostgreSQL would do in %.0f%%, shards are needed in %.0f%%)\n", "", 100*sum[0], 100*sum[2])
		}
	}

	// The probabilities and the weeks are guesses. Do the results depend on them?
	const rounds = 300
	fmt.Printf("\n4. The same with other guesses: all weeks and probabilities x 0.5 to x 2, %d times\n", rounds)
	var top3 [nQuestions]atomic.Int64
	var wg sync.WaitGroup
	next := make(chan uint64)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for seed := range next {
				rng := rand.New(rand.NewPCG(20, seed))
				factor := func() float64 { return []float64{0.5, 0.7, 1, 1.4, 2}[rng.IntN(5)] }
				var p [nQuestions][]float64
				for q := range p {
					sum := 0.0
					for a := range questions[q].p {
						p[q] = append(p[q], questions[q].p[a]*factor())
						sum += p[q][a]
					}
					for a := range p[q] {
						p[q][a] /= sum
					}
				}
				g := all.guess(func(q, a int) float64 { return p[q][a] },
					func(w float64) float64 { return w * factor() })
				for _, q := range g.greedy(3) {
					top3[q].Add(1)
				}
			}
		})
	}
	for seed := range uint64(rounds) {
		next <- seed
	}
	close(next)
	wg.Wait()
	var qs []int
	for q := range nQuestions {
		if top3[q].Load() > 0 {
			qs = append(qs, q)
		}
	}
	sort.SliceStable(qs, func(i, j int) bool { return top3[qs[i]].Load() > top3[qs[j]].Load() })
	for _, q := range qs {
		fmt.Printf("   %-32s among the best three: %3.0f%%\n", questions[q].short, 100*float64(top3[q].Load())/rounds)
	}
}
