package main

import "testing"

func TestNoFalseNegativesAfterInsertion(t *testing.T) {
	for _, bits := range []int{4, 8, 16} {
		f := newFilter(10_000, bits)
		for key := range uint64(10_000) {
			f.visit(key, true)
		}
		for key := range uint64(10_000) {
			if !f.visit(key, false) {
				t.Fatalf("false negative for key %d at %d bits", key, bits)
			}
		}
	}
}
