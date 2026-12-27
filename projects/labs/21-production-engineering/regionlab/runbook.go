package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
)

// world is what the commands of the move change.
type world struct {
	usersInA, writesInA, standbyInB bool
	servers                         int // in B
	record                          int // entries for the shop in the DNS
	usersInB                        bool
	rng                             *rand.Rand
}

var (
	errNetwork = errors.New("timeout")
	errAlready = errors.New("already done")
)

// call is a command to the outside while the network is disturbed. In one of five cases, nothing
// happens. In one of ten, it happens and the answer gets lost.
func (w *world) call(do func() error) error {
	switch x := w.rng.Float64(); {
	case x < 0.2:
		return errNetwork
	case x < 0.3:
		_ = do()
		return errNetwork
	}
	return do()
}

// step of a move. done asks the world, not a file in which somebody has ticked it off.
type step struct {
	name string
	done func() bool
	do   func() error
}

func (w *world) steps() []step {
	return []step{
		{"send no more users to A", func() bool { return !w.usersInA },
			func() error { w.usersInA = false; return nil }},
		{"take the right to write from A", func() bool { return !w.writesInA },
			func() error { w.writesInA = false; return nil }},
		{"make B's database the original", func() bool { return !w.standbyInB },
			func() error {
				if !w.standbyInB {
					return errAlready // "server is not in standby mode"
				}
				w.standbyInB = false
				return nil
			}},
		{"start 20 more servers in B", func() bool { return w.servers >= 30 },
			func() error { w.servers += 20; return nil }},
		{"create the new address", func() bool { return w.record > 0 },
			func() error {
				if w.record > 0 {
					return errAlready
				}
				w.record++
				return nil
			}},
		{"send the users to B", func() bool { return w.usersInB },
			func() error { w.usersInB = true; return nil }},
	}
}

func (w *world) right() bool {
	return !w.usersInA && !w.writesInA && !w.standbyInB && w.servers == 30 && w.record == 1 && w.usersInB
}

// Three ways to carry out the steps. Each returns whether it reached the end by itself.
var ways = []struct {
	name string
	run  func(w *world) bool
}{
	{"a list of commands, stops at an error, 3 attempts", func(w *world) bool {
		for range 3 {
			ok := true
			for _, s := range w.steps() {
				if w.call(s.do) != nil {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}},
	{"each command up to 10 times, until it works", func(w *world) bool {
		for _, s := range w.steps() {
			ok := false
			for range 10 {
				if w.call(s.do) == nil {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
		return true
	}},
	{"each command up to 10 times, errors are ignored", func(w *world) bool {
		for _, s := range w.steps() {
			for range 10 {
				if err := w.call(s.do); err == nil || errors.Is(err, errAlready) {
					break
				}
			}
		}
		return true
	}},
	{"look first, then do it, then look again", func(w *world) bool {
		for _, s := range w.steps() {
			for range 10 {
				if s.done() {
					break
				}
				_ = w.call(s.do) // what counts is what the next look says
			}
			if !s.done() {
				return false
			}
		}
		return true
	}},
}

func runbook() {
	const moves = 100_000
	fmt.Printf("%-52s %14s %14s %14s\n", "Six steps, 3 of 10 commands give an error", "right", "stuck", "\"done\", wrong")
	for _, way := range ways {
		right, stuck, wrong := 0, 0, 0
		for i := range moves {
			w := &world{usersInA: true, writesInA: true, standbyInB: true, servers: 10, rng: rand.New(rand.NewPCG(21, uint64(i)))}
			end := way.run(w)
			switch {
			case !end:
				stuck++
			case w.right():
				right++
			default:
				wrong++
			}
		}
		pct := func(n int) string { return fmt.Sprintf("%.1f%%", 100*float64(n)/moves) }
		fmt.Printf("%-52s %14s %14s %14s\n", way.name, pct(right), pct(stuck), pct(wrong))
	}
}
