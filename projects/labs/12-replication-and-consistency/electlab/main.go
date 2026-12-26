// Command electlab looks at two holes that remain although there is a lock with fencing
// tokens: the lock service itself fails over, and the new leader has the wrong data.
//
//	go run ./12-replication-and-consistency/electlab      # 2 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
)

func main() {
	lockService()
	successors()
}

// lockService tries all orders of eight events: A gets the lock, the lock service copies
// this to its replica, the replica takes over, B gets the lock, and both write twice.
func lockService() {
	const (
		aLocks = iota
		copies
		takesOver
		bLocks
		aWrites1
		aWrites2
		bWrites1
		bWrites2
		events
	)
	after := [][2]int{{aLocks, copies}, {aLocks, takesOver}, {takesOver, bLocks}, {aLocks, aWrites1}, {aWrites1, aWrites2}, {bLocks, bWrites1}, {bWrites1, bWrites2}}
	type outcome struct{ orders, two, sameToken, mixed int }
	fmt.Println("1. the lock service fails over: all orders of events")
	fmt.Printf("%-52s %8s %14s %12s %18s\n", "", "orders", "two holders", "same token", "old write accepted")
	for _, waits := range []bool{false, true} {
		var o outcome
		var order []int
		var place func(done int)
		place = func(done int) {
			if len(order) == events {
				o.orders++
				primary, replica := 0, 0 // the last token that each one knows
				tokenA, tokenB, highest := 0, 0, 0
				current, bWrote, two, mixed := &primary, false, false, false
				write := func(token int, isA bool) {
					if token == 0 || token < highest { // the check at the storage
						return
					}
					highest = token
					if isA && bWrote {
						mixed = true
					}
					bWrote = bWrote || !isA
				}
				for _, e := range order {
					switch e {
					case aLocks:
						primary++
						if waits {
							replica = primary // confirmed only after it has been copied
						}
						tokenA = primary
					case copies:
						if current == &primary {
							replica = primary
						}
					case takesOver:
						current = &replica
					case bLocks:
						if *current == tokenA {
							break // the lock is taken, and B has to wait
						}
						*current++
						tokenB, two = *current, true
					case aWrites1, aWrites2:
						write(tokenA, true)
					case bWrites1, bWrites2:
						write(tokenB, false)
					}
				}
				if two {
					o.two++
					if tokenA == tokenB {
						o.sameToken++
					}
				}
				if mixed {
					o.mixed++
				}
				return
			}
		next:
			for e := range events {
				if done>>e&1 == 1 {
					continue
				}
				for _, p := range after {
					if p[1] == e && done>>p[0]&1 == 0 {
						continue next
					}
				}
				order = append(order, e)
				place(done | 1<<e)
				order = order[:len(order)-1]
			}
		}
		place(0)
		name := "the lock is confirmed, then copied"
		if waits {
			name = "the lock is copied, then confirmed"
		}
		fmt.Printf("%-52s %8d %14d %12d %18d\n", name, o.orders, o.two, o.sameToken, o.mixed)
	}
}

type entry struct{ term, id int }

// rule says whether server a is a better successor than b.
type rule struct {
	name   string
	asks   int // how many servers have to answer, the candidate included
	better func(a, b []entry) bool
}

func lastTerm(log []entry) int {
	if len(log) == 0 {
		return 0
	}
	return log[len(log)-1].term
}

var rules = []rule{
	{"any of three", 3, func(a, b []entry) bool { return false }},
	{"the longest log of three", 3, func(a, b []entry) bool { return len(a) > len(b) }},
	{"the newest last term, then the longest, of three", 3, newest},
	{"the same, but only two are asked", 2, newest},
}

func newest(a, b []entry) bool {
	if lastTerm(a) != lastTerm(b) {
		return lastTerm(a) > lastTerm(b)
	}
	return len(a) > len(b)
}

// successors replaces the leader of five servers again and again. A write is confirmed
// when three servers have it. Which rule never loses a confirmed one?
func successors() {
	const runs = 50_000
	fmt.Printf("\n2. five servers, a write is confirmed by three of them, five changes of the leader, %d runs\n", runs)
	for _, rule := range rules {
		r := rand.New(rand.NewPCG(12, 11))
		bad, lost, confirmedTotal := 0, 0, 0
		for range runs {
			l, c := lead(r, rule)
			if l > 0 {
				bad++
			}
			lost += l
			confirmedTotal += c
		}
		fmt.Printf("%-52s runs with a loss: %5.1f%%   confirmed writes lost: %5.2f%% (%d)\n", rule.name, 100*float64(bad)/runs, 100*float64(lost)/float64(confirmedTotal), lost)
	}
}

func lead(r *rand.Rand, rule rule) (lost, total int) {
	var logs [5][]entry
	confirmed := map[int]bool{}
	leader, id := 0, 0
	for term := 1; term <= 6; term++ {
		if term > 1 { // the old leader is gone for the moment; some others answer
			var candidates []int
			for _, i := range r.Perm(5) {
				if i != leader && len(candidates) < rule.asks {
					candidates = append(candidates, i)
				}
			}
			leader = candidates[0]
			for _, i := range candidates[1:] {
				if rule.better(logs[i], logs[leader]) {
					leader = i
				}
			}
		}
		// Which servers can the new leader reach? Sometimes hardly any.
		reach := r.Perm(5)[:r.IntN(6)]
		for range r.IntN(4) {
			id++
			logs[leader] = append(logs[leader][:len(logs[leader]):len(logs[leader])], entry{term, id})
			copies := 1
			for _, i := range reach {
				if i != leader && r.IntN(4) > 0 {
					logs[i] = logs[leader] // a follower takes over the log of its leader
					copies++
				}
			}
			if copies >= 3 {
				for _, e := range logs[leader] {
					if e.term == term {
						confirmed[e.id] = true
					}
				}
			}
		}
	}
	has := map[int]bool{}
	for _, e := range logs[leader] {
		has[e.id] = true
	}
	for id := range confirmed {
		if !has[id] {
			lost++
		}
	}
	return lost, len(confirmed)
}
