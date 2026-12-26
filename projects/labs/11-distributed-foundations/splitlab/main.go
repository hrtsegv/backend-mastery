// Command splitlab breaks the network between five servers in six ways and counts how
// long there are two leaders, or none, with three ways to choose a leader. Virtual time.
//
//	go run ./11-distributed-foundations/splitlab      # about 1 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
)

const (
	servers  = 5
	step     = 0.05 // seconds between two heartbeats
	patience = 1.0  // silence after which a server is considered dead
	from, to = 30.0, 90.0
	end      = 120.0
)

// A fault says whether a packet from a to b arrives.
type fault struct {
	name string
	cut  func(now float64, a, b int) bool
	// paused servers do nothing. When they wake up, they first finish what they were doing.
	paused func(now float64, a int) bool
}

func never(float64, int) bool { return false }

var faults = []fault{
	{"clean split: {0, 1} and {2, 3, 4}", func(_ float64, a, b int) bool { return (a < 2) != (b < 2) }, never},
	{"0 can send, but receives nothing", func(_ float64, _, b int) bool { return b == 0 }, never},
	{"0 receives, but nobody hears it", func(_ float64, a, _ int) bool { return a == 0 }, never},
	{"only the link between 0 and 1 is broken", func(_ float64, a, b int) bool { return a+b == 1 }, never},
	{"0 is cut off for 2 s, connected for 2 s, ...", func(now float64, a, b int) bool { return (a == 0 || b == 0) && int(now/2)%2 == 0 }, never},
	{"no fault, but 0 stops for 5 s every 20 s", func(float64, int, int) bool { return false }, func(now float64, a int) bool { return a == 0 && int(now)%20 >= 15 }},
}

type server struct {
	heard   [servers]float64 // when a heartbeat arrived last
	leader  bool
	term    int // for elections
	voted   int // the last term in which this server voted
	acks    [servers]float64
	follow  float64 // when a legitimate leader was heard last
	wait    float64 // random time before a candidacy
	resumed bool
}

type outcome struct {
	two, none   float64
	changes     int
	old, fenced int // writes by a leader that has been replaced: all, and accepted with a check
}

func run(f fault, method int) outcome {
	r := rand.New(rand.NewPCG(uint64(method), 3))
	s := make([]server, servers)
	for i := range s {
		s[i].wait = patience + r.Float64()
	}
	var out outcome
	lastLeader, newest := -1, 0
	highest := 0 // what the storage has seen
	for tick := 0; float64(tick)*step < end; tick++ {
		now := float64(tick) * step
		broken := now >= from && now < to
		asleep := func(i int) bool { return broken && f.paused(now, i) }
		arrives := func(a, b int) bool {
			return a == b || !asleep(a) && !asleep(b) && !(broken && f.cut(now, a, b))
		}
		for i := range s {
			s[i].resumed = !asleep(i) && now >= from && now-step >= from && now-step < to && f.paused(now-step, i)
		}

		// A server that wakes up finishes its write before it looks at the clock.
		writes := func(i int) {
			term := s[i].term
			if method < 2 {
				return
			}
			if term < newest {
				out.old++
				if term >= highest {
					out.fenced++
				}
			}
			highest = max(highest, term)
		}
		for i := range s {
			if s[i].leader && !asleep(i) && s[i].resumed {
				writes(i)
			}
		}

		for a := range s {
			for b := range s {
				if arrives(a, b) {
					s[b].heard[a] = now
				}
			}
		}
		for i := range s {
			if asleep(i) {
				continue
			}
			alive, first := 0, -1
			for j := range s {
				if now-s[i].heard[j] <= patience {
					alive++
					if first < 0 {
						first = j
					}
				}
			}
			switch method {
			case 0:
				s[i].leader = first == i
			case 1:
				s[i].leader = first == i && alive > servers/2
			case 2:
				election(s, i, now, r, arrives, &newest)
			}
		}
		if method == 2 {
			for i := range s {
				if s[i].leader && !asleep(i) {
					writes(i)
				}
			}
		}
		leaders, who := 0, -1
		for i := range s {
			if s[i].leader && !asleep(i) {
				leaders++
				who = i
			}
		}
		if now >= from && now < to {
			switch {
			case leaders >= 2:
				out.two += step
			case leaders == 0:
				out.none += step
			}
		}
		if now >= from && leaders == 1 && who != lastLeader {
			if lastLeader >= 0 {
				out.changes++
			}
		}
		if leaders == 1 {
			lastLeader = who
		}
	}
	return out
}

// election is the part of Raft that chooses a leader: one vote per term, a majority, and
// a leader that resigns when a majority stops answering.
func election(s []server, i int, now float64, r *rand.Rand, arrives func(a, b int) bool, newest *int) {
	me := &s[i]
	if me.leader {
		answering := 0
		for j := range s {
			if arrives(i, j) && s[j].term <= me.term {
				s[j].term, s[j].follow = me.term, now
				if j != i {
					s[j].leader = false
				}
				if arrives(j, i) {
					me.acks[j] = now
				}
			}
			if now-me.acks[j] <= patience {
				answering++
			}
		}
		if answering <= servers/2 {
			me.leader = false
			me.follow, me.wait = now, patience+r.Float64()
		}
		return
	}
	if now-me.follow < me.wait {
		return
	}
	// Ask first whether an election could be won, without increasing the term (pre-vote).
	me.follow, me.wait = now, patience+r.Float64()
	would := 0
	for j := range s {
		if arrives(i, j) && arrives(j, i) && (j == i || now-s[j].follow >= patience) && !s[j].leader {
			would++
		}
	}
	if would <= servers/2 {
		return
	}
	me.term = max(me.term, me.voted) + 1
	for j := range s { // terms of the voters
		if arrives(i, j) && arrives(j, i) {
			me.term = max(me.term, s[j].voted+1)
		}
	}
	votes := 0
	for j := range s {
		if arrives(i, j) && arrives(j, i) && s[j].voted < me.term && (j == i || now-s[j].follow >= patience) {
			s[j].voted, s[j].term = me.term, max(s[j].term, me.term)
			votes++
		}
	}
	if votes > servers/2 {
		me.leader = true
		*newest = max(*newest, me.term)
		for j := range s {
			me.acks[j] = now
		}
	}
}

func main() {
	methods := []string{"the lowest number that I hear", "... if I hear a majority", "votes, terms and a majority that answers"}
	fmt.Printf("Five servers. A fault from second %.0f to %.0f. A server counts as dead after %.0f s of silence\n", from, to, patience)
	for m, name := range methods {
		fmt.Printf("\n%d. Leader is: %s\n", m+1, name)
		fmt.Printf("   %-46s %14s %12s %9s", "", "two leaders", "no leader", "changes")
		if m == 2 {
			fmt.Printf(" %24s %18s", "writes by an old leader", "with a term check")
		}
		fmt.Println()
		for _, f := range faults {
			o := run(f, m)
			fmt.Printf("   %-46s %12.1f s %10.1f s %9d", f.name, o.two, o.none, o.changes)
			if m == 2 {
				fmt.Printf(" %24d %18d", o.old, o.fenced)
			}
			fmt.Println()
		}
	}
}
