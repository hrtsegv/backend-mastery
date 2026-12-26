// Command geolab calculates what users wait for when data lives in several regions. The
// round trips are the medians that Microsoft published for Azure on 30 July 2026
// (https://learn.microsoft.com/en-us/azure/networking/azure-network-latency).
//
//	go run ./12-replication-and-consistency/geolab      # 1 s, no server needed
package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

var regions = []string{"Frankfurt", "Paris", "Sweden", "Virginia", "Virginia 2", "Washington", "São Paulo", "Singapore", "Tokyo", "Sydney"}

// Germany West Central, France Central, Sweden Central, East US, East US 2, West US 2,
// Brazil South, Southeast Asia, Japan East, Australia East. Within a region: 1 ms, assumed.
var rtt = [][]float64{
	{1, 12, 28, 94, 93, 154, 197, 166, 235, 266},
	{12, 1, 37, 87, 83, 149, 190, 162, 229, 255},
	{27, 36, 1, 100, 105, 159, 201, 190, 253, 285},
	{94, 88, 101, 1, 8, 71, 117, 224, 162, 201},
	{94, 84, 107, 9, 1, 69, 118, 228, 161, 196},
	{155, 149, 158, 73, 68, 1, 177, 162, 101, 161},
	{198, 191, 201, 118, 117, 177, 1, 331, 262, 295},
	{167, 162, 191, 224, 228, 163, 330, 1, 72, 95},
	{236, 231, 253, 162, 165, 100, 262, 72, 1, 103},
	{267, 256, 286, 202, 196, 161, 295, 95, 104, 1},
}

// users: where the requests come from.
var users = map[int]float64{0: 0.40, 3: 0.30, 7: 0.15, 6: 0.10, 9: 0.05}

// commit is the time in which a leader reaches a majority of the members, itself included.
func commit(leader int, members []int) float64 {
	var d []float64
	for _, m := range members {
		if m != leader {
			d = append(d, rtt[leader][m])
		}
	}
	slices.Sort(d)
	return max(1, d[len(members)/2-1])
}

func mean(f func(user int) float64) (sum float64) {
	for u := range regions { // in a fixed order, so that the last digits are always the same
		if share := users[u]; share > 0 {
			sum += share * f(u)
		}
	}
	return sum
}

func line(name string, read, write func(u int) float64) {
	worst := func(f func(int) float64) (w float64) {
		for u := range users {
			w = max(w, f(u))
		}
		return w
	}
	fmt.Printf("%-58s %5.0f %5.0f  %5.0f %5.0f\n", name, mean(read), worst(read), mean(write), worst(write))
}

func main() {
	near := func(members []int) func(int) float64 {
		return func(u int) float64 {
			best := math.Inf(1)
			for _, m := range members {
				best = min(best, rtt[u][m])
			}
			return best
		}
	}
	to := func(leader int, extra float64) func(int) float64 {
		return func(u int) float64 { return rtt[u][leader] + extra }
	}
	all := []int{0, 3, 6, 7, 9}
	fmt.Println("1. milliseconds that a user waits (average, worst region)")
	fmt.Printf("%-58s %11s  %11s\n", "", "read", "write")
	line("one region, Frankfurt, three zones", to(0, 0), to(0, 1))
	line("the same, plus a local replica for reads", near(all), to(0, 1))
	line("majority of Frankfurt, Paris, Sweden", to(0, 0), to(0, commit(0, []int{0, 1, 2})))
	line("majority of Frankfurt, Virginia, Singapore", to(0, 0), to(0, commit(0, []int{0, 3, 7})))
	home := func(u int) float64 { return 1 }
	line("every customer has a home region, three zones", home, func(u int) float64 { return 2 })
	line("the same, and a copy in the next region before commit", home, func(u int) float64 {
		best := math.Inf(1)
		for r := range regions {
			if r != u {
				best = min(best, rtt[u][r])
			}
		}
		return 1 + best
	})
	line("every region accepts everything, merged later", home, home)

	fmt.Println("\n2. three regions that vote, the best leader for each set: average write")
	type choice struct {
		name  string
		ms    float64
		where map[string]bool
	}
	continent := []string{"Europe", "Europe", "Europe", "America", "America", "America", "America", "Asia", "Asia", "Asia"}
	var choices []choice
	for a := range regions {
		for b := a + 1; b < len(regions); b++ {
			for c := b + 1; c < len(regions); c++ {
				set := []int{a, b, c}
				best := choice{ms: math.Inf(1)}
				for _, l := range set {
					if ms := mean(to(l, commit(l, set))); ms < best.ms {
						names := []string{regions[l] + " (leader)"}
						where := map[string]bool{}
						for _, m := range set {
							where[continent[m]] = true
							if m != l {
								names = append(names, regions[m])
							}
						}
						best = choice{strings.Join(names, ", "), ms, where}
					}
				}
				choices = append(choices, best)
			}
		}
	}
	slices.SortStableFunc(choices, func(a, b choice) int { return cmp.Compare(a.ms, b.ms) })
	for n := 1; n <= 3; n++ {
		i := slices.IndexFunc(choices, func(c choice) bool { return len(c.where) >= n })
		fmt.Printf("on %d or more continents: %4.0f ms  %s\n", n, choices[i].ms, choices[i].name)
	}
	fmt.Printf("the worst of %d sets:    %4.0f ms  %s\n", len(choices), choices[len(choices)-1].ms, choices[len(choices)-1].name)

	fmt.Println("\n3. Frankfurt and Virginia both accept changes (47 ms one way): share of changes with a conflict")
	for _, x := range []struct {
		name string
		rate float64 // changes per second of one record in the other region
	}{{"a profile, changed once a day", 1.0 / 86400}, {"a shared document, every 2 seconds", 0.5}, {"the stock of a popular product, 20 per second", 20}} {
		fmt.Printf("%-48s %8.4f%%\n", x.name, 100*(1-math.Exp(-x.rate*2*0.047)))
	}
}
