// Package explore visits every state that a small protocol can reach, in all orders of
// events. It is a tiny model checker: no cleverness, only patience.
package explore

import (
	"fmt"
	"hash/maphash"
	"runtime"
	"sync"
)

// A Protocol describes what can happen. S must contain everything that matters.
type Protocol[S comparable] struct {
	Start []S
	// Next calls emit for each step that is possible in s. The label says what happens,
	// and is only turned into text for the steps of a counterexample.
	Next func(s S, emit func(label Label, to S))
	// Broken says what is wrong with s, or "" if nothing is.
	Broken func(s S) string
	Text   func(label Label) string
}

// Label is a kind of step and up to three details.
type Label struct{ Kind, A, B, C int8 }

// Result is what a search has found.
type Result[S comparable] struct {
	States int
	// The shortest way to a broken state, if there is one.
	Problem string
	Trace   []string
	Last    S
	Full    bool // every reachable state was visited
}

// Search goes through the states in the order of their distance from the start, so that
// the first broken one has the shortest explanation. It stops there, or after limit states.
func Search[S comparable](p Protocol[S], limit int) Result[S] {
	parent := make(map[S]S, 1024)
	var queue []S
	for _, s := range p.Start {
		if _, seen := parent[s]; !seen {
			parent[s] = s
			queue = append(queue, s)
		}
	}
	var found *S
	for head := 0; head < len(queue) && found == nil; head++ {
		s := queue[head]
		p.Next(s, func(_ Label, to S) {
			if found != nil {
				return
			}
			if _, seen := parent[to]; seen {
				return
			}
			parent[to] = s
			queue = append(queue, to)
			if p.Broken(to) != "" {
				found = &to
			}
		})
		if len(queue) > limit {
			return Result[S]{States: len(queue)}
		}
	}
	r := Result[S]{States: len(queue), Full: found == nil}
	if found == nil {
		return r
	}
	r.Problem, r.Last = p.Broken(*found), *found
	for at := *found; parent[at] != at; at = parent[at] {
		text := "?"
		p.Next(parent[at], func(l Label, to S) {
			if to == at && text == "?" {
				text = p.Text(l)
			}
		})
		r.Trace = append([]string{text}, r.Trace...)
	}
	return r
}

// All visits every reachable state and tells visit how many steps lead out of it. A state
// without any is the end of a run.
func All[S comparable](p Protocol[S], visit func(s S, steps int)) (states int) {
	seen := make(map[S]bool, 1024)
	var queue []S
	for _, s := range p.Start {
		if !seen[s] {
			seen[s] = true
			queue = append(queue, s)
		}
	}
	for head := 0; head < len(queue); head++ {
		steps := 0
		p.Next(queue[head], func(_ Label, to S) {
			steps++
			if !seen[to] {
				seen[to] = true
				queue = append(queue, to)
			}
		})
		visit(queue[head], steps)
	}
	return len(queue)
}

// Check visits every reachable state like Search, but keeps only a 128-bit hash of each,
// and treats states as equal if same returns the same representative for them. So it can
// handle more states, and in return it can't explain how it got to a broken one.
func Check[S comparable](p Protocol[S], same func(S) S, limit int) (states int, problem string, full bool) {
	a, b := maphash.MakeSeed(), maphash.MakeSeed()
	seen := make(map[[2]uint64]struct{}, 1024)
	isNew := func(s S) bool {
		h := [2]uint64{maphash.Comparable(a, s), maphash.Comparable(b, s)}
		if _, ok := seen[h]; ok {
			return false
		}
		seen[h] = struct{}{}
		return true
	}
	var now, later []S
	for _, s := range p.Start {
		if s = same(s); isNew(s) {
			now = append(now, s)
		}
	}
	for len(now) > 0 {
		// Workers calculate the next steps of a part each. The hashes are kept in one place.
		workers := runtime.GOMAXPROCS(0) / 2
		parts := make([][]S, workers)
		var wg sync.WaitGroup
		for w := range workers {
			wg.Go(func() {
				for i := w; i < len(now); i += workers {
					p.Next(now[i], func(_ Label, to S) { parts[w] = append(parts[w], same(to)) })
				}
			})
		}
		wg.Wait()
		later = later[:0]
		for _, part := range parts {
			for _, s := range part {
				if !isNew(s) {
					continue
				}
				if problem := p.Broken(s); problem != "" {
					return len(seen), problem, false
				}
				later = append(later, s)
			}
		}
		if len(seen) > limit {
			return len(seen), "", false
		}
		now, later = later, now
	}
	return len(seen), "", true
}

// Print shows a counterexample, one step per line.
func (r Result[S]) Print(indent string) {
	for i, t := range r.Trace {
		fmt.Printf("%s%2d. %s\n", indent, i+1, t)
	}
	fmt.Printf("%s    → %s\n", indent, r.Problem)
}
