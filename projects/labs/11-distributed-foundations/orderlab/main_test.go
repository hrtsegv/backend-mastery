package main

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// The vectors must say "happened before" exactly when there is a way from one event to
// the other along processes and messages, and Lamport timestamps must never contradict.
func TestVectorsDescribeCausality(t *testing.T) {
	for seed := range uint64(20) {
		r := rand.New(rand.NewPCG(seed, 1))
		const n, processes = 120, 5
		events := make([]event, n)
		for i := range events {
			events[i] = event{process: r.IntN(processes), from: -1}
			if i > 0 && r.IntN(3) == 0 {
				events[i].from = r.IntN(i)
			}
		}
		stampAll(events, processes)
		reach := make([][n]bool, n) // reach[b][a]: a happened before b
		for b := range events {
			last := -1
			for a := range b {
				if events[a].process == events[b].process {
					last = a
				}
			}
			for _, direct := range []int{last, events[b].from} {
				if direct >= 0 {
					reach[b][direct] = true
					for a := range reach[direct] {
						reach[b][a] = reach[b][a] || reach[direct][a]
					}
				}
			}
		}
		for a := range events {
			for b := range events {
				if got := events[a].vector.before(events[b].vector); got != reach[b][a] {
					t.Fatalf("seed %d: %d before %d: vectors say %v, the graph says %v", seed, a, b, got, reach[b][a])
				}
				if reach[b][a] && events[a].lamport >= events[b].lamport {
					t.Fatalf("seed %d: Lamport timestamps %d and %d contradict causality", seed, events[a].lamport, events[b].lamport)
				}
			}
		}
	}
}

func TestDottedStoreKeepsOnlyConcurrentValues(t *testing.T) {
	s := &dotted{clock: versions{}}
	s.write("a", "", nil)
	s.write("b", "", nil) // did not see a
	values, seen := s.read()
	if slices.Sort(values); strings.Join(values, " ") != "a b" {
		t.Fatalf("two concurrent writes: got %v", values)
	}
	s.write("c", "", seen) // saw both
	if values, _ = s.read(); strings.Join(values, " ") != "c" {
		t.Fatalf("a write that saw everything: got %v", values)
	}
}
