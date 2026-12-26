// Command commitlab looks at a transaction over two keys whose client can die at any
// moment, in the style of Percolator: whoever finds a lock may finish or undo the
// transaction. The first part tries all orders of events. The second part adds up round
// trips for five ways to commit.
//
//	go run ./13-consensus-and-coordination/commitlab      # 1 s, no server needed
package main

import (
	"fmt"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
)

func main() {
	percolator()
	latencies()
}

type label = explore.Label

// A key has a lock, and a record that says whether the transaction counts for it. Every
// step below reads and changes one key atomically, which any single database can do.
type key struct {
	locked bool
	record int8 // 0: nothing yet, 1: committed, 2: rolled back
}

type state struct {
	primary, second key
	asked           [2]bool // the client's requests for the two locks have arrived, in any order
	client          int8    // 0: collecting locks, 1: primary committed, 2: finished, 3: gave up
	reader          int8    // 0: hasn't looked, 1: has found the second key locked, 2: primary is undone, 3: ... is committed, 4: done
	dead            bool
}

type variant struct {
	name    string
	guess   bool // the reader decides from the lock that it has found, without looking at the primary key
	blind   bool // the client commits the primary key without checking that its lock is still there
	noTrace bool // undoing removes a lock, but doesn't record that the transaction is over
}

const (
	lock = iota
	commitPrimary
	commitSecond
	dies
	look
	askPrimary
	finish
)

func (v variant) next(s state, emit func(label, state)) {
	if !s.dead && s.client < 2 {
		t := s
		t.dead = true
		emit(label{Kind: dies}, t)
		switch {
		case s.client == 1:
			t = s
			if s.second.locked {
				t.second = key{record: 1}
			}
			t.client = 2
			emit(label{Kind: commitSecond}, t)
		case s.asked[0] && s.asked[1]:
			t = s
			ok := s.primary.locked || v.blind
			t.client = 3
			if ok {
				t.primary, t.client = key{record: 1}, 1
			}
			emit(label{Kind: commitPrimary, B: b2i(ok)}, t)
		}
	}
	// Requests that have been sent can arrive although the client is already dead.
	for i := range 2 {
		if !s.asked[i] {
			t := s
			t.asked[i] = true
			k := []*key{&t.primary, &t.second}[i]
			ok := k.record == 0
			k.locked = ok
			if !ok {
				t.client = 3
			}
			emit(label{Kind: lock, A: int8(i), B: b2i(ok)}, t)
		}
	}
	undo := func(k *key) {
		*k = key{record: 2}
		if v.noTrace {
			*k = key{}
		}
	}
	// The reader (or a cleaner) can come at any time, also while the client is only slow.
	switch s.reader {
	case 0:
		if s.second.locked {
			t := s
			t.reader = 1
			emit(label{Kind: look}, t)
		}
	case 1:
		t := s
		switch {
		case v.guess:
			t.reader = 2
			emit(label{Kind: askPrimary, B: 9}, t)
		case s.primary.record == 1:
			t.reader = 3
			emit(label{Kind: askPrimary, B: 1}, t)
		default:
			undo(&t.primary)
			t.reader = 2
			emit(label{Kind: askPrimary, B: 2}, t)
		}
	case 2, 3:
		t := s
		if s.second.locked {
			if s.reader == 3 {
				t.second = key{record: 1}
			} else {
				undo(&t.second)
			}
		}
		t.reader = 4
		emit(label{Kind: finish, A: s.reader}, t)
	}
}

func b2i(b bool) int8 {
	if b {
		return 1
	}
	return 0
}

func text(l label) string {
	which := []string{"primary", "second"}[l.A%2]
	switch l.Kind {
	case lock:
		return "the " + which + " key: " + []string{"no lock, this transaction is over", "locked for the client"}[l.B]
	case commitPrimary:
		return "the client " + []string{"can't commit: its lock is gone", "commits the primary key. This is the moment of truth"}[l.B]
	case commitSecond:
		return "the client commits the second key"
	case dies:
		return "the client dies"
	case look:
		return "a reader finds the lock on the second key"
	case askPrimary:
		return map[int8]string{1: "the reader looks at the primary key: committed", 2: "the reader looks at the primary key: not committed. It undoes it", 9: "the reader believes that the client is dead"}[l.B]
	}
	return []string{"the reader undoes the second key", "the reader commits the second key"}[l.A-2]
}

func percolator() {
	fmt.Println("1. One transaction, two keys, one reader who cleans up. All orders of events, the client may die at any moment")
	for _, v := range []variant{
		{name: "the primary key decides"},
		{name: "the reader decides without asking the primary", guess: true},
		{name: "the client doesn't check its lock when it commits", blind: true},
		{name: "undoing leaves no trace", noTrace: true},
	} {
		p := explore.Protocol[state]{Start: []state{{}}, Next: v.next, Text: text, Broken: func(s state) string {
			// The reader has finished, or the client has. One key counts and the other can't any more.
			if s.primary.record == 1 && !s.second.locked && s.second.record != 1 && s.asked[1] || s.second.record == 1 && s.primary.record != 1 {
				return "one key has the change and the other one doesn't"
			}
			return ""
		}}
		r := explore.Search(p, 1<<20)
		if r.Problem != "" {
			fmt.Printf("\n   %s:\n", v.name)
			r.Print("   ")
			continue
		}
		blocked := 0
		states := explore.All(p, func(s state, n int) {
			// The end of a run in which a lock is left, although a reader has been there.
			if n == 0 && s.reader == 4 && (s.primary.locked || s.second.locked) {
				blocked++
			}
		})
		fmt.Printf("   %s: %d situations, never half a transaction, and %d in which a reader has to wait for a dead client\n", v.name, states, blocked)
	}
}

// latencies adds up round trips. Work on CPUs and disks isn't counted.
func latencies() {
	// Round trips in ms: from a leader to a majority of its copies (R), between the leaders
	// of the two shards (L), and to the service that hands out timestamps (T).
	type place struct {
		name    string
		r, l, t float64
	}
	places := []place{
		{"all in one region", 1, 1, 1},
		{"copies in 3 European regions", 12, 1, 1},
		{"shards on two continents", 12, 94, 94},
	}
	// For each: when does the client have its answer, and how long is a row of the other
	// shard locked, from the arrival of the first message until the decision is known there?
	designs := []struct {
		name string
		f    func(p place) (answer, locked float64)
	}{
		{"one shard: one entry in one log", func(p place) (float64, float64) { return p.r, p.r }},
		{"2PC over two logs", func(p place) (float64, float64) {
			return p.l + p.r + p.r, p.l + p.r + p.r // prepare there and copy it, then copy the decision
		}},
		{"the same, decision written in parallel", func(p place) (float64, float64) {
			return p.l + p.r, p.l + p.r
		}},
		{"Percolator: two timestamps, primary key", func(p place) (float64, float64) {
			return p.t + p.l + p.r + p.t + p.r, p.l + p.r + p.t + p.r
		}},
		{"order first, then execute (batches of 10 ms)", func(p place) (float64, float64) {
			// Wait for half a batch, copy it, get the batch of the other shard, exchange what was read.
			return 5 + p.r + p.l/2 + p.l/2, p.l / 2
		}},
	}
	fmt.Println("\n2. A transaction over two shards: time until the answer, and how often per second the same row can be changed")
	fmt.Printf("   %-46s", "")
	for _, p := range places {
		fmt.Printf(" %30s", p.name)
	}
	fmt.Println()
	for _, d := range designs {
		fmt.Printf("   %-46s", d.name)
		for _, p := range places {
			answer, locked := d.f(p)
			fmt.Printf(" %14.0f ms %10.1f /s", answer, 1000/locked)
		}
		fmt.Println()
	}
}
