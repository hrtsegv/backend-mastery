// polllab is about consumers: how they wait for something new, and how a group remembers how far it
// has got. Everything is simulated.
package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
)

func main() {
	waiting()
	fmt.Println()
	bookmarks()
}

// waiting: 200 readers, each with a partition of its own, into which something comes now and then.
func waiting() {
	const readers, seconds, way = 200, 600.0, 0.0005 // way: half a millisecond in each direction
	fmt.Println("200 readers for 10 minutes, one record every 2 s in each partition")
	fmt.Printf("%-34s %16s %12s %12s\n", "", "requests/s", "p50", "p99")
	show := func(name string, requests int, lat []float64) {
		slices.Sort(lat)
		fmt.Printf("%-34s %16.0f %9.1f ms %9.1f ms\n", name, float64(requests)/seconds, 1000*lat[len(lat)/2], 1000*lat[len(lat)*99/100])
	}
	arrivals := func(r *rand.Rand) (at []float64) {
		for t := r.ExpFloat64() * 2; t < seconds; t += r.ExpFloat64() * 2 {
			at = append(at, t)
		}
		return at
	}
	for _, every := range []float64{0.010, 0.100, 1} {
		requests, lat := 0, []float64{}
		for i := range readers {
			r := rand.New(rand.NewPCG(uint64(i), 1))
			at := arrivals(r)
			for t := r.Float64() * every; t < seconds+every; t += every + 2*way {
				requests++
				for len(at) > 0 && at[0] <= t+way {
					lat = append(lat, t+2*way-at[0])
					at = at[1:]
				}
			}
		}
		show(fmt.Sprintf("asks again after %.0f ms", every*1000), requests, lat)
	}
	for _, wait := range []float64{0.5, 10} {
		requests, lat := 0, []float64{}
		for i := range readers {
			r := rand.New(rand.NewPCG(uint64(i), 1))
			at := arrivals(r)
			for t := r.Float64() * 0.01; t < seconds; { // t: when it asks
				requests++
				arrived := t + way
				answer := arrived + wait
				if len(at) > 0 && at[0] < answer {
					answer = max(arrived, at[0])
				}
				for len(at) > 0 && at[0] <= answer {
					lat = append(lat, answer+way-at[0])
					at = at[1:]
				}
				t = answer + way
			}
		}
		show(fmt.Sprintf("the broker waits for up to %g s", wait), requests, lat)
	}
}

// A group: 12 partitions with 100 records per second each, 4 members. Now and then, one stands still
// for so long that the others take over, and then it comes back and goes on.
const (
	partitions = 12
	members    = 4
	rate       = 100.0 // records per second and partition
	step       = 0.1   // seconds
	session    = 10.0
	length     = 24 * 3600.0
)

type rule struct {
	name    string
	checks  bool // the broker compares the generation
	rereads int  // the member asks for its place again: 0 never, 1 if it has missed a generation, 2 always
}

type member struct {
	stoppedAt, until float64 // it stands still
	in               bool
	gen              int                 // that it knows
	at               [partitions]float64 // where it is
	owns             [partitions]bool    // as far as it knows
}

func bookmarks() {
	fmt.Println("A group with 12 partitions, 24 hours, 100 records per second and partition. Each of 4 members")
	fmt.Println("stands still every 20 minutes, for up to 30 s. After 10 s, the others take over:")
	fmt.Printf("%-44s %16s %18s %14s\n", "", "bookmark moved", "records that the", "handled")
	fmt.Printf("%-44s %16s %18s %14s\n", "", "back", "group did again", "twice")
	for _, x := range []rule{
		{"the broker accepts every bookmark", false, 1},
		{"it checks the generation", true, 0},
		{"... and who missed one asks for its place", true, 1},
		{"... and everybody asks after every change", true, 2},
	} {
		simulate(x)
	}
}

func simulate(x rule) {
	r := rand.New(rand.NewPCG(3, 3))
	var ms [members]member
	var mark [partitions]float64 // the bookmarks
	var done [partitions]float64 // the furthest that anybody has handled
	owner := [partitions]int{}
	gen, back := 1, 0
	var again, twice float64
	assign := func() {
		var in []int
		for i := range ms {
			if ms[i].in {
				in = append(in, i)
			}
		}
		for p := range owner {
			if len(in) > 0 {
				owner[p] = in[p%len(in)]
			}
		}
	}
	for i := range ms {
		ms[i].in, ms[i].gen = true, 0
	}
	assign()
	for t := 0.0; t < length; t += step {
		end := t * rate
		for i := range ms { // the broker looks for members who are silent
			if m := &ms[i]; m.in && m.until > t && t-m.stoppedAt > session {
				m.in = false
				gen++
				assign()
			}
		}
		for i := range ms {
			m := &ms[i]
			if m.until > t {
				continue
			}
			commit := func() {
				for p := range owner {
					if !m.owns[p] || x.checks && m.gen != gen {
						continue
					}
					if m.at[p] < mark[p]-1 {
						back++
						again += mark[p] - m.at[p]
					}
					mark[p] = m.at[p]
				}
			}
			commit() // what it had handled before it stood still, or in the last step
			if !m.in {
				m.in = true
				gen++
				assign()
			}
			if m.gen != gen {
				for p := range owner {
					had := m.owns[p]
					m.owns[p] = owner[p] == i
					if m.owns[p] && (!had || x.rereads == 2 || x.rereads == 1 && m.gen != gen-1) {
						m.at[p] = mark[p]
					}
				}
				m.gen = gen
			}
			for p := range owner {
				if m.owns[p] {
					to := min(end, m.at[p]+rate*step*20) // it can handle 20 times as much as comes
					if m.at[p] < done[p] {
						twice += min(to, done[p]) - m.at[p]
					}
					m.at[p] = to
					done[p] = max(done[p], to)
				}
			}
			if r.Float64() < step/1200 {
				m.stoppedAt, m.until = t, t+r.Float64()*30
			}
		}
	}
	fmt.Printf("%-44s %16d %18.0f %14.0f\n", x.name, back, again, twice)
}
