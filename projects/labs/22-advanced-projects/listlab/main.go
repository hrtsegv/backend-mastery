// listlab compares two ways to call a record final: a majority of the copies has it, or everybody on
// a list has it. Machines sometimes stand still for a moment, and the question is who has to wait.
package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
)

const (
	hours      = 2
	perSecond  = 500
	stallEvery = 100.0 // seconds, per machine
	stallMin   = 0.1
	stallMax   = 1.0
)

// machine knows when it stands still.
type machine []struct{ from, to float64 }

func newMachine(r *rand.Rand) (m machine) {
	for t := 0.0; t < hours*3600+10; {
		from := t + r.ExpFloat64()*stallEvery
		t = from + stallMin + r.Float64()*(stallMax-stallMin)
		m = append(m, struct{ from, to float64 }{from, t})
	}
	return m
}

// done says when something is finished that begins at t and needs d seconds of work.
func (m machine) done(t, d float64) float64 {
	i := sort.Search(len(m), func(i int) bool { return m[i].to > t })
	if t+d < m[i].from {
		return t + d
	}
	return m[i].to + d - max(0, m[i].from-t)
}

type design struct {
	name   string
	copies int
	need   func(ends []float64) float64 // sorted ends of the followers' writes
}

func main() {
	designs := []design{
		{"majority of 3", 3, func(e []float64) float64 { return e[0] }},
		{"majority of 5", 5, func(e []float64) float64 { return e[1] }},
		{"list with 2", 2, func(e []float64) float64 { return e[0] }},
		{"list with 3", 3, func(e []float64) float64 { return e[1] }},
	}
	fmt.Printf("%d hours, %d records per second. Each machine stands still every %.0f s on average, for %.1f to %.0f s\n\n",
		hours, perSecond, stallEvery, stallMin, stallMax)
	fmt.Printf("%-15s %8s %8s %8s %8s %14s %12s\n", "", "copies", "p50", "p99", "p99.9", "over 100 ms", "of those, the")
	fmt.Printf("%-15s %8s %8s %8s %8s %14s %12s\n", "", "", "ms", "ms", "ms", "of the time", "leader's")
	for _, d := range designs {
		var ms []machine
		for i := range d.copies {
			ms = append(ms, newMachine(rand.New(rand.NewPCG(uint64(i), 1)))) // the same ones in all designs
		}
		r := rand.New(rand.NewPCG(7, 7))
		n := hours * 3600 * perSecond
		lat := make([]float64, 0, n)
		slow, leader := 0, 0
		for i := range n {
			t := float64(i) / perSecond
			work := func() float64 { return 0.0008 + r.ExpFloat64()*0.0004 } // network and disk
			own := ms[0].done(t, 0.0001)
			ends := make([]float64, 0, 4)
			for _, m := range ms[1:] {
				ends = append(ends, m.done(own, work()))
			}
			slices.Sort(ends)
			end := ms[0].done(d.need(ends), 0.0001) // the leader has to notice it
			lat = append(lat, (end-t)*1000)
			if end-t > 0.1 {
				slow++
				if ms[0].done(t, 0.002)-t > 0.1 {
					leader++
				}
			}
		}
		slices.Sort(lat)
		q := func(p float64) float64 { return lat[int(p*float64(n-1))] }
		fmt.Printf("%-15s %8d %8.1f %8.1f %8.1f %13.2f%% %11.0f%%\n", d.name, d.copies, q(0.5), q(0.99), q(0.999),
			100*float64(slow)/float64(n), 100*float64(leader)/float64(slow))
	}

	fmt.Println("\nCopies that are needed so that a confirmed record survives, and signs of life in an idle cluster:")
	fmt.Printf("%-40s %14s %14s\n", "", "majority", "list")
	for f := 1; f <= 2; f++ {
		fmt.Printf("%-40s %14d %14d\n", fmt.Sprintf("%d machine(s) lost for ever", f), 2*f+1, f+1)
	}
	// Three copies. A group sends 10 heartbeats per second to 2 followers, and each is answered.
	// With a list, 10 brokers report to 3 controllers, and these are one group.
	for _, p := range []int{100, 10_000, 100_000} {
		fmt.Printf("%-40s %14d %14d\n", fmt.Sprintf("messages per second, %d partitions", p), p*2*10*2, 10*3*2+2*10*2)
	}
}
