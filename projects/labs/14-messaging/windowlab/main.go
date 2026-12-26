// Command windowlab counts events per minute, as a stream processor does. Events arrive late
// and in the wrong order. When is a minute complete? And what happens after a crash?
//
//	go run ./14-messaging/windowlab      # 1 s, no server needed
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
)

type event struct {
	happened, arrived float64 // seconds
	partition         int
}

const (
	length = 3600.0
	rate   = 200.0
	window = 60.0
)

func main() {
	evs := events()
	clocks(evs)
	watermarks(evs)
	idle()
	crash(evs)
}

// events: most arrive within a second. 5% come from phones with a bad connection, and are a
// minute late on average. And the consumer of partition 0 stands still from minute 20 to 28.
func events() []event {
	r := rand.New(rand.NewPCG(4, 4))
	var evs []event
	for t := 0.0; t < length; t += r.ExpFloat64() / rate {
		e := event{happened: t, partition: r.IntN(4)}
		d := r.ExpFloat64() * 0.3
		if r.IntN(100) < 5 {
			d = r.ExpFloat64() * 60
		}
		e.arrived = t + d
		if caughtUp := 1668 / 0.99; e.partition == 0 && e.arrived >= 1200 && e.arrived < caughtUp {
			e.arrived = 1680 + (e.arrived-1200)/100 // eight minutes of events within 5 s, in their order
		}
		evs = append(evs, e)
	}
	sort.Slice(evs, func(i, j int) bool { return evs[i].arrived < evs[j].arrived })
	return evs
}

func truth(evs []event) map[int]int {
	m := map[int]int{}
	for _, e := range evs {
		m[int(e.happened/window)]++
	}
	return m
}

func clocks(evs []event) {
	fmt.Printf("1. %d events in an hour, counted per minute. Which clock decides about the minute?\n", len(evs))
	real, byArrival := truth(evs), map[int]int{}
	for _, e := range evs {
		byArrival[int(e.arrived/window)]++
	}
	fmt.Printf("   %-12s", "minute")
	ms := []int{10, 19, 20, 22, 24, 25, 28, 30}
	for _, m := range ms {
		fmt.Printf("%8d", m)
	}
	fmt.Printf("\n   %-12s", "happened")
	for _, m := range ms {
		fmt.Printf("%8d", real[m])
	}
	fmt.Printf("\n   %-12s", "arrived")
	for _, m := range ms {
		fmt.Printf("%8d", byArrival[m])
	}
	fmt.Println()
}

func watermarks(evs []event) {
	fmt.Println("\n2. By the time of the event. A minute is closed when the watermark passes its end")
	fmt.Printf("   %-52s %14s %12s %14s\n", "watermark", "result after", "too late", "worst minute")
	real := truth(evs)
	for _, v := range []struct {
		name         string
		bound        float64
		perPartition bool
		allowed      float64
	}{
		{"the newest event so far", 0, false, 0},
		{"the newest event minus 10 s", 10, false, 0},
		{"the newest event minus 60 s", 60, false, 0},
		{"the newest event minus 300 s", 300, false, 0},
		{"per partition, minus 10 s, the slowest one counts", 10, true, 0},
		{"per partition, minus 300 s", 300, true, 0},
		{"per partition, minus 10 s, corrections for 10 min", 10, true, 600},
	} {
		var newest [4]float64
		got, delay := map[int]int{}, 0.0
		late, updates, next := 0, 0, 0
		for _, e := range evs {
			newest[e.partition] = max(newest[e.partition], e.happened)
			w := slicesMax(newest)
			if v.perPartition {
				w = slicesMin(newest)
			}
			w -= v.bound
			for float64(next+1)*window <= w {
				delay += e.arrived - float64(next+1)*window
				next++
			}
			m := int(e.happened / window)
			if m < next {
				if v.allowed == 0 || w > float64(m+1)*window+v.allowed {
					late++
					continue
				}
				updates++
			}
			got[m]++
		}
		worst := 0.0
		for m := range next {
			worst = max(worst, 100*float64(real[m]-got[m])/float64(real[m]))
		}
		note := ""
		if updates > 0 {
			note = fmt.Sprintf("   %d corrections", updates)
		}
		fmt.Printf("   %-52s %12.0f s %12d %12.1f %%%s\n", v.name, delay/float64(next), late, 0-worst, note)
	}
}

func slicesMax(v [4]float64) float64 { return max(v[0], v[1], v[2], v[3]) }
func slicesMin(v [4]float64) float64 { return min(v[0], v[1], v[2], v[3]) }

// idle: one partition gets no events at all for a while.
func idle() {
	fmt.Println("\n3. At minute 10, partition 3 has no more events (its customers sleep). When are the minutes closed?")
	fmt.Printf("   %-40s %14s %18s\n", "", "minutes closed", "open events held")
	for _, limit := range []float64{0, 30} {
		r := rand.New(rand.NewPCG(5, 5))
		var newest, heard [4]float64
		next, held := 0, 0
		counts := map[int]int{}
		for t := 0.0; t < 1800; t += r.ExpFloat64() / rate {
			p := r.IntN(4)
			if p == 3 && t > 600 {
				p = 0
			}
			newest[p], heard[p] = t, t
			counts[int(t/window)]++
			w := math.Inf(1)
			for i := range newest {
				if limit > 0 && t-heard[i] > limit {
					continue // nothing heard for a while: this partition doesn't count
				}
				w = min(w, newest[i])
			}
			for float64(next+1)*window <= w-10 {
				delete(counts, next)
				next++
			}
		}
		for _, c := range counts {
			held += c
		}
		name := "the slowest partition counts"
		if limit > 0 {
			name = "without partitions that are idle for 30 s"
		}
		fmt.Printf("   %-40s %8d of 30 %18d\n", name, next, held)
	}
}

// crash: the state is in memory, a checkpoint every 10,000 events, five crashes.
func crash(evs []event) {
	fmt.Println("\n4. The processor crashes 5 times. A checkpoint every 10,000 events")
	fmt.Printf("   %-58s %12s %12s\n", "", "counted", "difference")
	for _, v := range []string{"position saved, the counts were only in memory", "counts saved, then (separately) the position", "counts and position saved together"} {
		r := rand.New(rand.NewPCG(6, 6))
		crashes := map[int]bool{}
		for len(crashes) < 5 {
			crashes[r.IntN(len(evs)/10_000)] = true
		}
		saved, savedPos, state, pos := 0, 0, 0, 0
		for pos < len(evs) {
			state++
			pos++
			if pos%10_000 != 0 {
				if n := pos / 10_000; crashes[n] && pos%10_000 == 5000 {
					delete(crashes, n)
					pos, state = savedPos, saved
				}
				continue
			}
			switch v {
			case "position saved, the counts were only in memory":
				savedPos = pos // saved stays 0
			case "counts saved, then (separately) the position":
				saved = state
				if n := pos / 10_000; crashes[n] { // the crash comes between the two steps
					delete(crashes, n)
					pos, state = savedPos, saved
					continue
				}
				savedPos = pos
			default:
				saved, savedPos = state, pos
			}
		}
		fmt.Printf("   %-58s %12d %+12d\n", v, state, state-len(evs))
	}
	fmt.Printf("   %-58s %12d\n", "events", len(evs))
}
