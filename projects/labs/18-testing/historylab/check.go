package main

import (
	"math"
	"slices"

	"github.com/anishathalye/porcupine"
)

// possible says whether a history of one register could come from a single copy. Every write
// must write a different value. Then nobody has to try orders (Gibbons and Korach, 1997):
//
// All operations with the same value belong together: the write, and the reads that saw it.
// If the first of them ends before the last one begins, the register must have had this
// value for the whole time in between. Two such times must not overlap. And a value whose
// operations all overlap in one point must not lie completely inside the time of another.
func possible(h []op) bool {
	type group struct {
		firstEnd, lastStart float64
		write               float64 // its start
		read, written       bool
	}
	groups := map[int]*group{0: {firstEnd: math.Inf(-1), lastStart: math.Inf(-1), write: math.Inf(-1), written: true}}
	for _, o := range h {
		g := groups[o.value]
		if g == nil {
			g = &group{firstEnd: math.Inf(1), lastStart: math.Inf(-1)}
			groups[o.value] = g
		}
		g.firstEnd, g.lastStart = min(g.firstEnd, o.end), max(g.lastStart, o.start)
		if o.write {
			g.write, g.written = o.start, true
		} else {
			g.read = true
		}
	}
	type span struct{ from, to float64 }
	var held, short []span
	for _, g := range groups {
		switch {
		case !g.written || g.read && g.firstEnd < g.write:
			return false // read, but never written, or before it was written
		case !g.read && math.IsInf(g.firstEnd, 1):
			// a write without an answer that nobody has seen: perhaps it never happened
		case g.firstEnd < g.lastStart:
			held = append(held, span{g.firstEnd, g.lastStart})
		default:
			short = append(short, span{g.lastStart, g.firstEnd})
		}
	}
	slices.SortFunc(held, func(a, b span) int {
		if a.from < b.from {
			return -1
		}
		return 1
	})
	for i := 1; i < len(held); i++ {
		if held[i].from < held[i-1].to {
			return false
		}
	}
	for _, s := range short {
		i, _ := slices.BinarySearchFunc(held, s.from, func(h span, x float64) int {
			if h.from < x {
				return -1
			}
			return 1
		})
		if i > 0 && s.to < held[i-1].to {
			return false
		}
	}
	return true
}

// The same question for Porcupine, which doesn't need different values and tries orders.
var register = porcupine.Model{
	Init: func() any { return 0 },
	Step: func(state, input, output any) (bool, any) {
		if in := input.(op); in.write {
			return true, in.value
		}
		return output.(int) == state.(int), state
	},
	Equal: func(a, b any) bool { return a == b },
}

func operations(h []op) []porcupine.Operation {
	var ops []porcupine.Operation
	for _, o := range h {
		end := int64(math.MaxInt64)
		if !math.IsInf(o.end, 1) {
			end = int64(o.end * 1e6)
		}
		ops = append(ops, porcupine.Operation{ClientId: o.id, Input: o, Output: o.value, Call: int64(o.start * 1e6), Return: end})
	}
	return ops
}
