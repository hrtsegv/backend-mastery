// Drlab asks how long a move to the second region takes, if the instructions for it were last
// tried out some time ago. All probabilities and durations are assumptions, see the constants.
//
//	go run ./17-reliability/drlab
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	steps    = 16  // of the instructions
	rot      = .02 // chance per month and step that a change elsewhere breaks it
	work     = 3.  // minutes for a step that works
	surprise = 35. // minutes for a step that doesn't, median
	notice   = 5.  // minutes until somebody is there
	decide   = 30. // minutes until somebody dares to say "we move", median
	spread   = .8  // of the durations that depend on people (sigma of a lognormal distribution)
	runs     = 200_000
)

func main() {
	rng := rand.New(rand.NewPCG(17, 9))
	people := func(median float64) float64 { return median * math.Exp(rng.NormFloat64()*spread) }
	fmt.Printf("%d steps, each breaks with %.0f%% per month. The promise is 60 minutes\n\n", steps, 100*rot)
	fmt.Printf("%-44s %14s %12s %10s %10s %12s\n", "", "no surprise", "surprises", "median", "p90", "within 60 min")
	for _, v := range []struct {
		name    string
		every   float64 // months between two drills
		decided bool    // the decision follows a rule that was agreed on beforehand
	}{
		{"never tried, three years old", -36, false},
		{"a drill every 12 months", 12, false},
		{"a drill every 3 months", 3, false},
		{"a drill every month", 1, false},
		{"... and a rule for the decision", 1, true},
		{"moved every week, as routine", .25, true},
	} {
		var total []float64
		calm, broken := 0, 0
		for range runs {
			age := v.every * rng.Float64() // the disaster comes at a random time between two drills
			if v.every < 0 {
				age = -v.every
			}
			t := notice
			if v.decided {
				t += 5
			} else {
				t += people(decide)
			}
			n := 0
			for range steps {
				t += work
				if rng.Float64() < 1-math.Pow(1-rot, age) {
					t += people(surprise)
					n++
				}
			}
			broken += n
			if n == 0 {
				calm++
			}
			total = append(total, t)
		}
		slices.Sort(total)
		in, _ := slices.BinarySearch(total, 60)
		fmt.Printf("%-44s %13.0f%% %12.1f %6.0f min %6.0f min %11.0f%%\n", v.name, 100*float64(calm)/runs, float64(broken)/runs, total[runs/2], total[runs*9/10], 100*float64(in)/runs)
	}
}
