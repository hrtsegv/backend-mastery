// Command hiddenlab runs a harmless-looking function many times with the same argument and
// counts the different results. Then it takes a component that repeats failed calls, and
// separates the decision from the waiting: all 1,821 courses of events in a moment.
//
//	go run ./18-testing/hiddenlab       # 1 s
//	go test ./18-testing/hiddenlab -v   # the same component with synctest
package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type sale struct {
	id     int
	city   string
	amount float64
	at     time.Time
}

// hidden says which of the inputs that aren't arguments the report uses.
type hidden struct {
	clock, zone, mapOrder, floats, chance, host bool
}

// report makes a small text out of the sales. Everything it needs seems to be in its argument.
func report(sales []sale, h hidden) string {
	var b strings.Builder
	if h.clock {
		fmt.Fprintf(&b, "Report of %s\n", time.Now().Format("2006-01-02 15h"))
	}
	if h.host {
		name, _ := os.Hostname()
		fmt.Fprintf(&b, "created on %s\n", name)
	}
	days := map[string]int{}
	cities := map[string]float64{}
	for _, s := range sales {
		at := s.at
		if h.zone {
			at = at.Local()
		}
		days[at.Format("02 Jan")]++
		cities[s.city] += s.amount
	}
	// The best city. If two are equal, the order of the map decides.
	names := make([]string, 0, len(cities))
	for c := range cities {
		names = append(names, c)
	}
	if !h.mapOrder {
		slices.Sort(names)
	}
	best := names[0]
	for _, c := range names {
		if cities[c] > cities[best] {
			best = c
		}
	}
	fmt.Fprintf(&b, "best city: %s\n", best)
	keys := make([]string, 0, len(days))
	for d := range days {
		keys = append(keys, d)
	}
	slices.Sort(keys)
	for _, d := range keys {
		fmt.Fprintf(&b, "%s: %d\n", d, days[d])
	}
	// The sum, calculated in eight parts at the same time.
	var mu sync.Mutex
	var wg sync.WaitGroup
	sum := 0.0
	parts := make([]float64, 8)
	for p := range parts {
		wg.Go(func() {
			part := 0.0
			for i := p; i < len(sales); i += len(parts) {
				part += sales[i].amount
			}
			parts[p] = part
			mu.Lock()
			sum += part // in the order in which they finish. a+b+c isn't always c+b+a
			mu.Unlock()
		})
	}
	wg.Wait()
	if !h.floats {
		sum = 0
		for _, p := range parts {
			sum += p
		}
	}
	fmt.Fprintf(&b, "sum: %v\n", sum)
	if h.chance {
		fmt.Fprintf(&b, "one of them: %d\n", sales[rand.IntN(len(sales))].id)
	}
	return b.String()
}

func sales() []sale {
	r := rand.New(rand.NewPCG(3, 3))
	cities := []string{"Berlin", "Cairo", "Lima"}
	var all []sale
	amount := 0.0
	for i := range 60 {
		if i%3 == 0 { // the three cities sell the same, so there's no best one
			amount = r.Float64() * 1000
		}
		all = append(all, sale{i, cities[i%3], amount, time.Date(2026, 12, 20+r.IntN(5), r.IntN(24), 0, 0, 0, time.UTC)})
	}
	return all
}

func different(n int, f func() string) int {
	seen := map[string]bool{}
	for range n {
		seen[f()] = true
	}
	return len(seen)
}

func part1() {
	all := sales()
	fmt.Println("1. The same argument, 1,000 calls: how many different results?")
	line := func(name string, h hidden) {
		here := different(1000, func() string { return report(all, h) })
		zones := map[string]bool{}
		for _, z := range []string{"UTC", "America/Lima", "Asia/Tokyo"} {
			loc, err := time.LoadLocation(z)
			if err != nil {
				panic(err)
			}
			was := time.Local
			time.Local = loc
			zones[report(all, h)] = true
			time.Local = was
		}
		note := ""
		if len(zones) > 1 && here == 1 {
			note = "   but 3 computers in 3 time zones: " + fmt.Sprint(len(zones))
		}
		fmt.Printf("   %-42s%5d%s\n", name, here, note)
	}
	line("everything hidden", hidden{true, true, true, true, true, true})
	line("only the clock", hidden{clock: true})
	line("only the name of the computer", hidden{host: true})
	line("only the time zone of the computer", hidden{zone: true})
	line("only the order of a map", hidden{mapOrder: true})
	line("only the order of an addition", hidden{floats: true})
	line("only chance", hidden{chance: true})
	line("nothing hidden", hidden{})
}

func main() {
	part1()
	part2()
}
