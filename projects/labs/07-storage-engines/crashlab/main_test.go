package main

import "testing"

func TestPublicationAtEveryCut(t *testing.T) {
	for cut, s := range protocol(true, true) {
		for _, value := range outcomes(s) {
			if value == "empty" || s.ack && value != "new" {
				t.Fatalf("cut %d: acknowledged=%t recovered=%q", cut, s.ack, value)
			}
		}
	}
}

func TestMissingBarriersHaveCounterexamples(t *testing.T) {
	for _, p := range [][2]bool{{false, true}, {true, false}} {
		states := protocol(p[0], p[1])
		found := false
		for _, value := range outcomes(states[len(states)-1]) {
			found = found || value != "new"
		}
		if !found {
			t.Fatalf("missing barrier %v did not expose an acknowledged loss", p)
		}
	}
}
