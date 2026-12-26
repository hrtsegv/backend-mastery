// Command quorumlab stores a value on three replicas without a leader. It measures how
// often a read is old for each choice of W and R, searches for histories that a single
// copy could not produce although W + R > N, and shows what a sloppy quorum is worth.
//
//	go run ./12-replication-and-consistency/quorumlab      # 5 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
	"slices"

	"backend-mastery/labs/12-replication-and-consistency/internal/history"
	"backend-mastery/labs/internal/sim"
)

const n = 3

// delay is the time of one message, in milliseconds: usually short, sometimes not.
func delay(r *rand.Rand) float64 {
	d := 0.2 + r.ExpFloat64()*0.3
	if r.Float64() < 0.02 {
		d += r.Float64() * 20
	}
	return d
}

func main() {
	oldReads()
	fmt.Println("\n2. 3 clients, 12 operations on one key, W = 2 and R = 2, 20,000 histories each")
	for _, c := range configs {
		c.report()
	}
	sloppy()
}

// oldReads writes once and reads some time after the confirmation.
func oldReads() {
	const trials = 200_000
	waits := []float64{0, 1, 5, 20}
	fmt.Println("1. share of reads that miss a confirmed write, by the time between the two")
	fmt.Printf("%-14s", "")
	for _, w := range waits {
		fmt.Printf("%8.0f ms", w)
	}
	fmt.Printf("%14s %14s\n", "write p99", "read p99")
	for _, c := range [][2]int{{1, 1}, {2, 1}, {1, 2}, {2, 2}, {3, 1}} {
		w, read := c[0], c[1]
		r := rand.New(rand.NewPCG(12, 6))
		old := make([]int, len(waits))
		var writes, reads sim.Sample
		for range trials {
			var has, acks [n]float64
			for i := range n {
				has[i] = delay(r)
				acks[i] = has[i] + delay(r)
			}
			slices.Sort(acks[:])
			done := acks[w-1]
			writes.Add(done)
			for k, wait := range waits {
				type answer struct {
					at    float64
					fresh bool
				}
				var a [n]answer
				for i := range n {
					arrive := done + wait + delay(r)
					a[i] = answer{arrive + delay(r), has[i] <= arrive}
				}
				slices.SortFunc(a[:], func(x, y answer) int {
					if x.at < y.at {
						return -1
					}
					return 1
				})
				if !slices.ContainsFunc(a[:read], func(x answer) bool { return x.fresh }) {
					old[k]++
				}
				if k == 0 {
					reads.Add(a[read-1].at - done)
				}
			}
		}
		fmt.Printf("W = %d, R = %d  ", w, read)
		for _, o := range old {
			fmt.Printf("%10.3f%%", 100*float64(o)/trials)
		}
		fmt.Printf("%11.1f ms %11.1f ms\n", writes.Q(0.99), reads.Q(0.99))
	}
}

// config is a way to run a register on a quorum.
type config struct {
	name      string
	die       float64 // share of the writes whose client dies after reaching one replica
	skew      float64 // the clocks of the clients differ by up to this many ms
	writeBack bool    // a read stores what it returns on two replicas first
	askFirst  bool    // a write asks two replicas for the highest version instead of a clock
}

var configs = []config{
	{name: "newest timestamp of two answers"},
	{name: "the same, 10% of the writers die half-way", die: 0.1},
	{name: "the same, clocks differ by up to 5 ms", skew: 5},
	{name: "reads write back what they return", die: 0.1, writeBack: true},
	{name: "the same, clocks differ by up to 5 ms", die: 0.1, writeBack: true, skew: 5},
	{name: "and writes ask for the version first", die: 0.1, writeBack: true, skew: 5, askFirst: true},
}

type version struct {
	at     float64
	client int
	value  int
}

func (v version) newer(w version) bool {
	return v.at > w.at || v.at == w.at && v.client > w.client
}

func (c config) report() {
	const histories = 20_000
	bad := 0
	var shortest []history.Op
	for seed := range uint64(histories) {
		if ops := c.run(seed, 3, 4); !history.Linearizable(ops) {
			bad++
			if m := shrink(ops); shortest == nil || len(m) < len(shortest) {
				shortest = m
			}
		}
	}
	fmt.Printf("%-44s impossible for one copy: %6.2f%%\n", c.name, 100*float64(bad)/histories)
	if shortest != nil {
		fmt.Println(history.Draw(history.Ranked(shortest)))
	}
}

func (c config) run(seed uint64, clients, each int) (ops []history.Op) {
	s := sim.New(seed)
	var store [n]version
	values := 0

	// ask sends f to all replicas, and calls done after two answers.
	ask := func(f func(i int) version, done func(best version, agree bool)) {
		var got []version
		for i := range n {
			s.After(delay(s.Rand), func() {
				v := f(i)
				s.After(delay(s.Rand), func() {
					if got = append(got, v); len(got) == 2 {
						best := got[0]
						if got[1].newer(best) {
							best = got[1]
						}
						done(best, got[0] == got[1])
					}
				})
			})
		}
	}
	put := func(v version) func(int) version {
		return func(i int) version {
			if v.newer(store[i]) {
				store[i] = v
			}
			return version{}
		}
	}
	look := func(i int) version { return store[i] }

	for client := range clients {
		clock := (s.Rand.Float64()*2 - 1) * c.skew
		left := each
		var next func()
		next = func() {
			if left == 0 {
				return
			}
			left--
			at := len(ops)
			ops = append(ops, history.Op{Proc: string(rune('A' + client)), Key: "x", Start: s.Now(), End: history.Unknown})
			finish := func(value int) {
				ops[at].Value, ops[at].End = value, s.Now()
				s.After(s.Rand.ExpFloat64(), next)
			}
			if s.Rand.IntN(2) == 0 {
				ask(look, func(best version, agree bool) {
					if c.writeBack && !agree {
						ask(put(best), func(version, bool) { finish(best.value) })
						return
					}
					finish(best.value)
				})
				return
			}
			values++
			v := version{100 + s.Now() + clock, client, values}
			ops[at].Write, ops[at].Value = true, v.value
			send := func() {
				if s.Rand.Float64() < c.die {
					i := s.Rand.IntN(n)
					s.After(delay(s.Rand), func() { put(v)(i) })
					ops[at].Proc += "'"
					left = 0
					return
				}
				ask(put(v), func(version, bool) { finish(v.value) })
			}
			if c.askFirst {
				ask(look, func(best version, _ bool) { v.at = best.at + 1; send() })
				return
			}
			send()
		}
		s.After(s.Rand.Float64()*2, next)
	}
	s.Run(10_000)
	return ops
}

// shrink removes operations as long as the rest is impossible for a reason that is not
// simply a missing write.
func shrink(ops []history.Op) []history.Op {
	for again := true; again; {
		again = false
		for i := range ops {
			rest := slices.Delete(slices.Clone(ops), i, i+1)
			written := map[int]bool{0: true}
			for _, o := range rest {
				if o.Write {
					written[o.Value] = true
				}
			}
			missing := slices.ContainsFunc(rest, func(o history.Op) bool { return !o.Write && o.End != history.Unknown && !written[o.Value] })
			if !missing && !history.Linearizable(rest) {
				ops, again = rest, true
				break
			}
		}
	}
	return ops
}

// sloppy cuts five servers into {0, 1} and {2, 3, 4} for a minute. Each key belongs to
// three of them. A sloppy quorum also takes the next servers that can be reached.
func sloppy() {
	fmt.Println("\n3. five servers, cut into {0, 1} and {2, 3, 4} for 60 s, W = 2 and R = 2, 100 keys")
	for _, sloppy := range []bool{false, true} {
		s := sim.New(12)
		var store [5][100]version
		type hint struct {
			key int
			v   version
		}
		var hints []hint
		var newest [100]version
		ops, refused, reads, old, oldLater, later := 0, 0, 0, 0, 0, 0
		cut := func() bool { return s.Now() < 60 }
		s.Arrivals(func(float64) float64 { return 200 }, func() {
			key, side := s.Rand.IntN(100), s.Rand.IntN(2)
			var use []int
			for k := range 5 {
				i := (key + k) % 5
				if (k < n || sloppy) && len(use) < n && (!cut() || (i >= 2) == (side == 1)) {
					use = append(use, i)
				}
			}
			ops++
			if len(use) < 2 {
				refused++
				return
			}
			if s.Rand.IntN(2) == 0 {
				v := version{at: s.Now()}
				newest[key] = v
				for _, i := range use {
					store[i][key] = v
					if (i-key%5+5)%5 >= n {
						hints = append(hints, hint{key, v})
					}
				}
				return
			}
			s.Rand.Shuffle(len(use), func(a, b int) { use[a], use[b] = use[b], use[a] })
			best := store[use[0]][key]
			if v := store[use[1]][key]; v.newer(best) {
				best = v
			}
			if cut() {
				reads++
				if best != newest[key] {
					old++
				}
			} else {
				later++
				if best != newest[key] {
					oldLater++
				}
			}
		})
		s.After(70, func() { // ten seconds after the repair, the hints are delivered
			for _, h := range hints {
				for k := range n {
					if i := (h.key + k) % 5; h.v.newer(store[i][h.key]) {
						store[i][h.key] = h.v
					}
				}
			}
		})
		s.Run(60)
		during, no := ops, refused
		s.Run(70)
		name := "strict: only the three owners"
		if sloppy {
			name = "sloppy: the next ones help out"
		}
		fmt.Printf("%-32s refused %5.1f%%   old reads %5.1f%%   old in the 10 s after the repair %5.1f%%   hints %d\n",
			name, 100*float64(no)/float64(during), 100*float64(old)/float64(reads), 100*float64(oldLater)/float64(later), len(hints))
	}
}
