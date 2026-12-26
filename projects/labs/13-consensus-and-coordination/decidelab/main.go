// Command decidelab lets three servers agree on a value with eight protocols that somebody
// could propose in the first hour. It tries all orders of events, with messages that take
// any time and at most one server that crashes.
//
//	go run ./13-consensus-and-coordination/decidelab      # 8 s, no server needed
package main

import (
	"fmt"
	"math/bits"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
)

const n = 3

type label = explore.Label

// state is large enough for all protocols. Values are 1, 2, 3, and 0 means "none".
type state struct {
	input   [n]int8
	said    [2][n]int8  // what a server has told everybody, in round 1 and 2
	heard   [2][n]uint8 // from whom a server has heard, in round 1 and 2
	decided [n]int8
	dead    int8 // 1 to 3, or 0
}

func (s state) alive(i int) bool { return int(s.dead) != i+1 }

const (
	crash = iota
	say
	hear
	decide
	learn
	timeout
)

var names = [n]string{"A", "B", "C"}

// words are the names of the values, and what it is called to tell them to everybody.
type words struct {
	tell    string
	inputs  [4]string
	results [4]string
}

var (
	numbers  = [4]string{"-", "1", "2", "3"}
	telling  = words{"tells everybody", numbers, numbers}
	voting   = words{"votes for", numbers, numbers}
	twoWords = words{"votes", [4]string{"-", "no", "yes"}, [4]string{"-", "ABORT", "COMMIT"}}
)

func (w words) text(l label) string {
	who := names[l.A]
	switch l.Kind {
	case crash:
		return who + " crashes"
	case say:
		return fmt.Sprintf("%s %s %s%s", who, w.tell, w.inputs[l.B], []string{"", ", in round 2"}[l.C])
	case hear:
		return fmt.Sprintf("%s receives this from %s%s", who, names[l.B], []string{"", ", for round 2"}[l.C])
	case decide:
		return fmt.Sprintf("%s decides %s", who, w.results[l.B])
	case learn:
		return fmt.Sprintf("%s hears the decision of %s", who, names[l.B])
	}
	return fmt.Sprintf("%s waits no longer and decides %s", who, w.results[l.B])
}

// A rule adds the steps of one protocol for server i. Everything else is the same for all:
// crashes, and messages that arrive in any order.
type rule func(s state, i int, emit func(label, state))

func protocol(r rule, w words, start []state) explore.Protocol[state] {
	return explore.Protocol[state]{
		Start: start, Text: w.text,
		Next: func(s state, emit func(label, state)) {
			for i := range n {
				if !s.alive(i) {
					continue
				}
				if s.dead == 0 {
					t := s
					t.dead = int8(i + 1)
					emit(label{Kind: crash, A: int8(i)}, t)
				}
				for round := range 2 {
					for j := range n {
						// Whoever has decided doesn't have to listen any more.
						if s.decided[i] == 0 && s.said[round][j] != 0 && s.heard[round][i]>>j&1 == 0 {
							t := s
							t.heard[round][i] |= 1 << j
							emit(label{Kind: hear, A: int8(i), B: int8(j), C: int8(round)}, t)
						}
					}
				}
				r(s, i, emit)
			}
		},
		Broken: func(s state) string {
			for i := range n {
				for j := range i {
					if s.decided[i] != 0 && s.decided[j] != 0 && s.decided[i] != s.decided[j] {
						return fmt.Sprintf("%s has decided %s, and %s has decided %s", names[j], w.results[s.decided[j]], names[i], w.results[s.decided[i]])
					}
				}
			}
			return ""
		},
	}
}

func speak(s state, i, round int, v int8, emit func(label, state)) {
	if s.said[round][i] == 0 {
		s.said[round][i] = v
		s.heard[round][i] |= 1 << i
		emit(label{Kind: say, A: int8(i), B: v, C: int8(round)}, s)
	}
}

func settle(s state, i int, v int8, kind int8, emit func(label, state)) {
	if s.decided[i] == 0 {
		s.decided[i] = v
		emit(label{Kind: kind, A: int8(i), B: v}, s)
	}
}

// follow takes over what somebody else has decided.
func follow(s state, i int, emit func(label, state)) {
	for j := range n {
		if s.decided[i] == 0 && s.decided[j] != 0 {
			t := s
			t.decided[i] = s.decided[j]
			emit(label{Kind: learn, A: int8(i), B: int8(j)}, t)
		}
	}
}

func smallest(s state, i, round int) int8 {
	v := int8(9)
	for j := range n {
		if s.heard[round][i]>>j&1 == 1 {
			v = min(v, s.said[round][j])
		}
	}
	return v
}

// winner is a value that two servers have voted for, as far as i knows.
func winner(s state, i, round int) int8 {
	for j := range n {
		for k := range j {
			if s.heard[round][i]>>j&1 == 1 && s.heard[round][i]>>k&1 == 1 && s.said[round][j] == s.said[round][k] {
				return s.said[round][j]
			}
		}
	}
	return 0
}

func waitFor(count int) rule {
	return func(s state, i int, emit func(label, state)) {
		speak(s, i, 0, s.input[i], emit)
		if bits.OnesCount8(s.heard[0][i]) >= count {
			settle(s, i, smallest(s, i, 0), decide, emit)
		}
	}
}

// leader: A decides. If others may lose patience, B decides instead of A at some time.
func leader(patience bool) rule {
	return func(s state, i int, emit func(label, state)) {
		if i == 0 {
			settle(s, i, s.input[i], decide, emit)
		}
		if i == 1 && patience {
			settle(s, i, s.input[i], timeout, emit)
		}
		follow(s, i, emit)
	}
}

// oneVote: everybody votes for the first proposal that they see, their own included.
func oneVote(again bool) rule {
	return func(s state, i int, emit func(label, state)) {
		if s.said[0][i] == 0 {
			for j := range n { // any of the three proposals can arrive first
				speak(s, i, 0, s.input[j], emit)
			}
		}
		for round := range 2 {
			if v := winner(s, i, round); v != 0 {
				settle(s, i, v, decide, emit)
			}
		}
		if again && s.decided[i] == 0 && s.said[0][i] != 0 && bits.OnesCount8(s.heard[0][i]) >= 2 && winner(s, i, 0) == 0 {
			speak(s, i, 1, smallest(s, i, 0), emit)
		}
		if again && winner(s, i, 1) == 0 {
			return // decisions could be passed on as well, but this changes nothing
		}
		follow(s, i, emit)
	}
}

const (
	abort  = 1
	commit = 2
)

// twoPhase: A is the coordinator. The inputs are votes: 1 = no, 2 = yes.
func twoPhase(patience bool) rule {
	return func(s state, i int, emit func(label, state)) {
		speak(s, i, 0, s.input[i], emit)
		switch {
		case s.input[i] == abort && s.said[0][i] != 0:
			settle(s, i, abort, decide, emit) // whoever has voted no knows the result
		case i == 0 && s.heard[0][0] == 7 && smallest(s, 0, 0) == commit:
			settle(s, 0, commit, decide, emit)
		case i == 0 && smallest(s, 0, 0) == abort || i == 0 && s.heard[0][0] != 7:
			settle(s, 0, abort, decide, emit) // a no, or the coordinator has waited long enough
		case patience && i != 0 && s.said[0][i] != 0:
			settle(s, i, abort, timeout, emit)
		}
		follow(s, i, emit) // participants also ask each other
	}
}

func main() {
	var any, sorted, votes []state
	for a := int8(1); a <= 3; a++ {
		for b := int8(1); b <= 3; b++ {
			for c := int8(1); c <= 3; c++ {
				s := state{input: [n]int8{a, b, c}}
				any = append(any, s)
				if a <= b && b <= c {
					sorted = append(sorted, s) // enough if the servers have equal roles
				}
				if max(a, b, c) <= 2 {
					votes = append(votes, s)
				}
			}
		}
	}
	protocols := []struct {
		name  string
		rule  rule
		words words
		start []state
	}{
		{"1. tell everybody, wait for one other, take the smallest", waitFor(2), telling, sorted},
		{"2. the same, but wait for all", waitFor(3), telling, sorted},
		{"3. A decides, everybody asks A", leader(false), telling, any},
		{"4. the same, and B decides if A is silent", leader(true), telling, any},
		{"5. one vote each, two votes win", oneVote(false), voting, sorted},
		{"6. the same, and vote again if nobody has won", oneVote(true), voting, sorted},
		{"7. two-phase commit", twoPhase(false), twoWords, votes},
		{"8. the same, and participants abort if A is silent", twoPhase(true), twoWords, votes},
	}
	fmt.Println("Three servers, all inputs, all orders of events, at most one crash")
	fmt.Printf("%-58s %8s  %-14s %-22s %s\n", "", "states", "disagreement", "waits, nobody crashed", "waits after a crash")
	var examples []func()
	for _, p := range protocols {
		proto := protocol(p.rule, p.words, p.start)
		disagree, stuck, stuckDead := false, false, false
		states := explore.All(proto, func(s state, steps int) {
			if proto.Broken(s) != "" {
				disagree = true
			}
			if steps > 0 && (s.dead != 0 || steps > n) {
				return
			}
			// The end of a run: only crashes are left to happen.
			for i := range n {
				if s.alive(i) && s.decided[i] == 0 {
					if s.dead == 0 {
						stuck = true
					} else {
						stuckDead = true
					}
				}
			}
		})
		fmt.Printf("%-58s %8d  %-14s %-22s %s\n", p.name, states, yes(disagree), yes(stuck), yes(stuckDead))
		if disagree {
			examples = append(examples, func() {
				fmt.Printf("\n%s\n", p.name)
				r := explore.Search(proto, 1<<22)
				fmt.Printf("     inputs: A %s, B %s, C %s\n", p.words.inputs[r.Last.input[0]], p.words.inputs[r.Last.input[1]], p.words.inputs[r.Last.input[2]])
				r.Print("    ")
			})
		}
	}
	fmt.Println("\nThe shortest way to two different decisions:")
	for _, e := range examples {
		e()
	}
}

func yes(b bool) string {
	if b {
		return "YES"
	}
	return "-"
}
