// Package history describes what clients saw of a store with registers, and checks it
// against consistency models by trying all orders. This is slow for long histories and
// obviously correct for short ones. The initial value of every key is 0, and every
// write of a key must write a different value.
package history

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Op is one operation as its client saw it.
type Op struct {
	Proc       string
	Write      bool
	Key        string
	Value      int     // the value written, or the value that was read
	Start, End float64 // End is Unknown if no answer arrived
}

// Unknown is the end of an operation without an answer. It may take effect at any time.
var Unknown = math.Inf(1)

// Parse reads one operation per line: process, w or r, key, value, start, end.
// The end may be "?".
func Parse(text string) []Op {
	var ops []Op
	for line := range strings.Lines(strings.TrimSpace(text)) {
		var o Op
		var kind, end string
		if _, err := fmt.Sscan(line, &o.Proc, &kind, &o.Key, &o.Value, &o.Start, &end); err != nil {
			panic(fmt.Sprintf("%q: %v", line, err))
		}
		o.Write, o.End = kind == "w", Unknown
		if end != "?" {
			if _, err := fmt.Sscan(end, &o.End); err != nil {
				panic(err)
			}
		}
		ops = append(ops, o)
	}
	return ops
}

// Order searches for one sequence of all ops in which every read returns the last write
// before it, and in which i comes before j whenever before(i, j).
func Order(ops []Op, before func(i, j int) bool) (order []int, ok bool) {
	type state struct {
		done uint32
		last [4]int8 // per key: the last write, plus 1
	}
	keys := map[string]int{}
	for _, o := range ops {
		if _, known := keys[o.Key]; !known {
			keys[o.Key] = len(keys)
		}
	}
	if len(ops) > 32 || len(keys) > 4 {
		panic("history: too long for a search through all orders")
	}
	dead := map[state]bool{}
	var try func(s state) bool
	try = func(s state) bool {
		if len(order) == len(ops) {
			return true
		}
		if dead[s] {
			return false
		}
	next:
		for i, o := range ops {
			if s.done>>i&1 == 1 {
				continue
			}
			for j := range ops {
				if j != i && s.done>>j&1 == 0 && before(j, i) {
					continue next
				}
			}
			n, k := s, keys[o.Key]
			if o.Write {
				n.last[k] = int8(i + 1)
			} else if now := s.last[k]; now == 0 && o.Value != 0 || now > 0 && ops[now-1].Value != o.Value {
				continue
			}
			n.done |= 1 << i
			order = append(order, i)
			if try(n) {
				return true
			}
			order = order[:len(order)-1]
		}
		dead[s] = true
		return false
	}
	return order, try(state{})
}

// known drops reads without an answer: they tell us nothing. Writes without an answer
// stay, but they need not have happened, so callers try both.
func known(ops []Op) (rest []Op) {
	for _, o := range ops {
		if o.Write || o.End != Unknown {
			rest = append(rest, o)
		}
	}
	return rest
}

func sameProc(ops []Op) func(i, j int) bool {
	return func(i, j int) bool { return i < j && ops[i].Proc == ops[j].Proc }
}

// Linearizable: one order for all, and it respects real time.
func Linearizable(ops []Op) bool {
	ops = known(ops)
	// An unknown write that never happened is the same as one that happens last.
	_, ok := Order(ops, func(i, j int) bool { return ops[i].End < ops[j].Start })
	return ok
}

// Sequential: one order for all, and it respects the order of each process.
func Sequential(ops []Op) bool {
	ops = known(ops)
	_, ok := Order(ops, sameProc(ops))
	return ok
}

// Causal: every process has an order of its own for all writes and its own reads.
// All of them respect causality: the order of each process, and "read what was written".
func Causal(ops []Op) bool {
	ops = known(ops)
	n := len(ops)
	reach := make([][]bool, n)
	for i := range ops {
		reach[i] = make([]bool, n)
		for j := range ops {
			from := ops[i].Write && !ops[j].Write && ops[i].Key == ops[j].Key && ops[i].Value == ops[j].Value
			reach[i][j] = from || sameProc(ops)(i, j)
		}
	}
	for k := range n {
		for i := range n {
			for j := range n {
				reach[i][j] = reach[i][j] || reach[i][k] && reach[k][j]
			}
		}
	}
	for i := range n {
		if reach[i][i] {
			return false
		}
	}
	return perProc(ops, func(i, j int) bool { return reach[i][j] })
}

// PRAM: every process has an order of its own, and sees the writes of each other
// process in the order in which that process made them.
func PRAM(ops []Op) bool {
	ops = known(ops)
	return perProc(ops, sameProc(ops))
}

func perProc(ops []Op, before func(i, j int) bool) bool {
	checked := map[string]bool{}
	for _, me := range ops {
		if checked[me.Proc] {
			continue
		}
		checked[me.Proc] = true
		var mine []Op
		var index []int
		for i, o := range ops {
			if o.Write || o.Proc == me.Proc {
				mine, index = append(mine, o), append(index, i)
			}
		}
		if _, ok := Order(mine, func(i, j int) bool { return before(index[i], index[j]) }); !ok {
			return false
		}
	}
	return true
}

// Models are ordered from the strongest to the weakest.
var Models = []struct {
	Name  string
	Check func([]Op) bool
}{{"linearizable", Linearizable}, {"sequential", Sequential}, {"causal", Causal}, {"PRAM", PRAM}}

// Strongest names the strongest model that allows the history.
func Strongest(ops []Op) string {
	for _, m := range Models {
		if m.Check(ops) {
			return m.Name
		}
	}
	return "none of them"
}

// Draw shows the history as one line per process, with time from left to right.
func Draw(ops []Op) string {
	const scale = 4
	var procs []string
	lines := map[string][]byte{}
	for _, o := range ops {
		if _, seen := lines[o.Proc]; !seen {
			procs = append(procs, o.Proc)
		}
		kind, right := "r", "]"
		if o.Write {
			kind = "w"
		}
		width := int((o.End - o.Start) * scale)
		if o.End == Unknown {
			width, right = 7*scale, "?"
		}
		text := fmt.Sprintf("%s %s=%d", kind, o.Key, o.Value)
		text = "[" + text + strings.Repeat(" ", max(0, width-2-len(text))) + right
		line := lines[o.Proc]
		for len(line) < int(o.Start*scale) {
			line = append(line, ' ')
		}
		lines[o.Proc] = append(line, text...)
	}
	var b strings.Builder
	for _, p := range procs {
		fmt.Fprintf(&b, "%s  %s\n", p, lines[p])
	}
	return b.String()
}

// Ranked replaces the times by their positions in the order of all starts and ends, so
// that a history with very different durations can be drawn.
func Ranked(ops []Op) []Op {
	var times []float64
	for _, o := range ops {
		times = append(times, o.Start)
		if o.End != Unknown {
			times = append(times, o.End)
		}
	}
	slices.Sort(times)
	rank := func(t float64) float64 {
		if t == Unknown {
			return Unknown
		}
		return 2.5 * float64(slices.Index(times, t))
	}
	ops = slices.Clone(ops)
	for i := range ops {
		ops[i].Start, ops[i].End = rank(ops[i].Start), rank(ops[i].End)
	}
	return ops
}
