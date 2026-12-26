// Command paxoslab takes Paxos apart. The first part tries all orders of events for the
// complete protocol and for versions in which one rule is missing. The second part lets
// several proposers disturb each other, in virtual time.
//
//	go run ./13-consensus-and-coordination/paxoslab      # 8 s, no server needed
package main

import (
	"fmt"
	"math/bits"
	"sync"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
	"backend-mastery/labs/internal/sim"
)

func main() {
	rules()
	duels()
}

const (
	acceptors = 3
	ballots   = 4 // 1 to 4. Odd ones belong to proposer X, even ones to proposer Y
)

type label = explore.Label

// Messages are never removed, so they can arrive late, twice, or not at all.
type state struct {
	promised [acceptors]int8 // the highest ballot that this acceptor has promised
	ballot   [acceptors]int8 // the last ballot in which it has accepted something
	value    [acceptors]int8 // ... and what: 1 = X, 2 = Y
	// For each ballot: which acceptors have promised, and what they had accepted before.
	promises [ballots + 1]uint8
	before   [ballots + 1][acceptors][2]int8 // ballot and value
	proposed [ballots + 1]int8
	accepted [ballots + 1]uint8
}

// variant is Paxos with a rule changed.
type variant struct {
	name           string
	ownValue       bool // the proposer ignores what has been accepted before
	anyValue       bool // it takes over some accepted value, not the one of the highest ballot
	keepAccepting  bool // an acceptor accepts although it has promised a higher ballot
	forget         bool // promises are kept in memory only, and an acceptor can restart
	phase1, phase2 int  // how many acceptors are needed
}

const (
	promise = iota
	propose
	accept
	restart
)

func value(b int8) int8 { return 2 - b%2 }

func (v variant) next(s state, emit func(label, state)) {
	for b := int8(1); b <= ballots; b++ {
		for a := range acceptors {
			if s.promises[b]>>a&1 == 0 && b > s.promised[a] {
				t := s
				t.promised[a] = b
				t.promises[b] |= 1 << a
				t.before[b][a] = [2]int8{s.ballot[a], s.value[a]}
				emit(label{Kind: promise, A: int8(a), B: b}, t)
			}
			if s.proposed[b] != 0 && s.accepted[b]>>a&1 == 0 && (b >= s.promised[a] || v.keepAccepting) {
				t := s
				t.promised[a], t.ballot[a], t.value[a] = max(b, s.promised[a]), b, s.proposed[b]
				t.accepted[b] |= 1 << a
				emit(label{Kind: accept, A: int8(a), B: b, C: s.proposed[b]}, t)
			}
		}
		if s.proposed[b] == 0 {
			// The proposer may use any sufficient set of the promises that have been made.
			for set := uint8(1); set < 1<<acceptors; set++ {
				if set&^s.promises[b] == 0 && bits.OnesCount8(set) == v.phase1 {
					for _, x := range v.choose(s, b, set) {
						t := s
						t.proposed[b] = x
						emit(label{Kind: propose, A: int8(set), B: b, C: x}, t)
					}
				}
			}
		}
	}
	if v.forget {
		for a := range acceptors {
			if s.promised[a] > s.ballot[a] {
				t := s
				t.promised[a] = s.ballot[a]
				emit(label{Kind: restart, A: int8(a)}, t)
			}
		}
	}
}

func (v variant) choose(s state, b int8, set uint8) []int8 {
	highest, x := int8(0), value(b)
	var seen []int8
	for a := range acceptors {
		if old := s.before[b][a]; set>>a&1 == 1 && old[0] > 0 {
			seen = append(seen, old[1])
			if old[0] > highest {
				highest, x = old[0], old[1]
			}
		}
	}
	switch {
	case v.ownValue:
		return []int8{value(b)}
	case v.anyValue && len(seen) > 0:
		return seen
	}
	return []int8{x}
}

func (v variant) broken(s state) string {
	first := int8(0)
	for b := int8(1); b <= ballots; b++ {
		if bits.OnesCount8(s.accepted[b]) >= v.phase2 {
			if first != 0 && s.proposed[first] != s.proposed[b] {
				return fmt.Sprintf("%s was chosen in ballot %d, and %s in ballot %d", names[s.proposed[first]], first, names[s.proposed[b]], b)
			}
			first = b
		}
	}
	return ""
}

var names = [3]string{"-", "X", "Y"}

func text(l label) string {
	switch l.Kind {
	case promise:
		return fmt.Sprintf("ballot %d: A%d promises to ignore everything below %d", l.B, l.A+1, l.B)
	case propose:
		who := ""
		for a := range acceptors {
			if l.A>>a&1 == 1 {
				who += fmt.Sprintf(" A%d", a+1)
			}
		}
		return fmt.Sprintf("ballot %d: the proposer has promises from%s and proposes %s", l.B, who, names[l.C])
	case accept:
		return fmt.Sprintf("ballot %d: A%d accepts %s", l.B, l.A+1, names[l.C])
	}
	return fmt.Sprintf("A%d restarts and has forgotten its promise", l.A+1)
}

func rules() {
	variants := []variant{
		{name: "complete", phase1: 2, phase2: 2},
		{name: "the proposer always proposes its own value", ownValue: true, phase1: 2, phase2: 2},
		{name: "it takes over any accepted value, not the newest", anyValue: true, phase1: 2, phase2: 2},
		{name: "acceptors accept in spite of a newer promise", keepAccepting: true, phase1: 2, phase2: 2},
		{name: "acceptors forget promises when they restart", forget: true, phase1: 2, phase2: 2},
		{name: "one promise is enough, two have to accept", phase1: 1, phase2: 2},
		{name: "three have to promise, one accepts", phase1: 3, phase2: 1},
	}
	fmt.Printf("1. One decision, %d acceptors, %d ballots by two proposers, all orders of events\n", acceptors, ballots)
	results := parallel(len(variants), func(i int) explore.Result[state] {
		v := variants[i]
		return explore.Search(explore.Protocol[state]{Start: []state{{}}, Next: v.next, Broken: v.broken, Text: text}, 1<<23)
	})
	for i, r := range results {
		if r.Problem == "" {
			fmt.Printf("%-52s %8d states, all visited: %v, never two values\n", variants[i].name, r.States, r.Full)
		} else {
			fmt.Printf("%-52s two values chosen after %d steps\n", variants[i].name, len(r.Trace))
		}
	}
	for i, r := range results {
		if r.Problem != "" {
			fmt.Printf("\n   %s:\n", variants[i].name)
			r.Print("   ")
		}
	}
}

// parallel calls f for 0 to n-1 at the same time and returns the results in order.
func parallel[T any](n int, f func(i int) T) []T {
	out := make([]T, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { out[i] = f(i) })
	}
	wg.Wait()
	return out
}

// duels: each proposer wants a decision as fast as possible. If it is refused, it tries
// again with a higher ballot. How long until something is chosen?
func duels() {
	const runs = 2_000
	fmt.Printf("\n2. Five acceptors, one-way delay 0.5 to 1.5 ms. Time until a value is chosen, %d runs\n", runs)
	fmt.Printf("%-36s %-11s %9s %9s %9s %9s\n", "after a refusal", "proposers", "p50", "p99", "worst", "ballots")
	for _, m := range []struct {
		name    string
		backoff float64
	}{
		{"try again at once", 0},
		{"wait 0 to 10 ms, then try again", 0.010},
		{"wait 0 to 50 ms, then try again", 0.050},
	} {
		counts := []int{1, 2, 5, 10}
		for _, line := range parallel(len(counts), func(i int) string {
			var times sim.Sample
			tried := 0
			for run := range runs {
				t, b := duel(uint64(run), counts[i], 1, m.backoff)
				tried += b
				times.Add(t * 1000)
			}
			return fmt.Sprintf("%-36s %-11d %6.1f ms %6.1f ms %6.1f ms %9.1f", m.name, counts[i], times.Q(0.5), times.Q(0.99), times.Q(1), float64(tried)/runs)
		}) {
			fmt.Println(line)
		}
	}
}

func duel(seed uint64, proposers int, vary, backoff float64) (chosenAt float64, tried int) {
	const n, majority, end = 5, 3, 60.0
	s := sim.New(seed)
	delay := func() float64 { return 0.001 * (1 - vary/2 + vary*s.Rand.Float64()) }
	var promised [n]int
	accepted := map[int]int{} // by ballot
	chosenAt = -1             // never
	var try func(p, round int)
	try = func(p, round int) {
		if chosenAt >= 0 {
			return
		}
		tried++
		ballot := round*proposers + p
		promises, refused := 0, false
		again := func(seen int) {
			if refused {
				return
			}
			refused = true // go on with the next ballot that is higher than what I have seen
			s.After(s.Rand.Float64()*backoff, func() { try(p, seen/proposers+1) })
		}
		for a := range n {
			s.After(delay(), func() {
				if ballot < promised[a] {
					seen := promised[a]
					s.After(delay(), func() { again(seen) })
					return
				}
				promised[a] = ballot
				s.After(delay(), func() {
					if promises++; promises != majority || refused {
						return
					}
					for b := range n {
						s.After(delay(), func() {
							if ballot < promised[b] {
								seen := promised[b]
								s.After(delay(), func() { again(seen) })
								return
							}
							promised[b] = ballot
							if accepted[ballot]++; accepted[ballot] == majority && chosenAt < 0 {
								chosenAt = s.Now()
							}
						})
					}
				})
			})
		}
	}
	for p := range proposers {
		s.After(0.0005*float64(p), func() { try(p, 1) })
	}
	s.Run(end)
	return chosenAt, tried
}
