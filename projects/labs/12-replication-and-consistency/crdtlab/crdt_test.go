package main

import (
	"math/rand/v2"
	"reflect"
	"testing"
)

// replicasWithHistory lets three replicas change their sets and merge at random.
func replicasWithHistory(r *rand.Rand) (sets [3]*ORSet) {
	for i := range sets {
		sets[i] = NewORSet()
	}
	for range 12 {
		i, item := r.IntN(3), string(rune('a'+r.IntN(3)))
		switch r.IntN(4) {
		case 0, 1:
			sets[i].Add(i, item)
		case 2:
			sets[i].Remove(item)
		case 3:
			sets[i].Merge(sets[r.IntN(3)].Clone())
		}
	}
	return sets
}

func merged(a, b *ORSet) *ORSet {
	c := a.Clone()
	c.Merge(b)
	return c
}

// The three laws that make the order and the number of messages irrelevant.
func TestORSetMergeLaws(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	for range 20000 {
		s := replicasWithHistory(r)
		a, b, c := s[0], s[1], s[2]
		if !reflect.DeepEqual(merged(a, a), a.Clone()) {
			t.Fatal("merging the same state again changes something")
		}
		if !reflect.DeepEqual(merged(a, b), merged(b, a)) {
			t.Fatal("the order of two states matters")
		}
		if !reflect.DeepEqual(merged(merged(a, b), c), merged(a, merged(b, c))) {
			t.Fatal("the grouping of three states matters")
		}
	}
}

func TestORSetMatchesTheDefinition(t *testing.T) {
	r := rand.New(rand.NewPCG(2, 2))
	for range 20000 {
		c := newCart(r, 2)
		if d := c.compare(func(item string) bool { return c.or[0].Has(item) }); d != (difference{}) {
			t.Fatalf("OR-Set differs from its definition: %+v", d)
		}
	}
}

func TestGCounterIgnoresRepetitions(t *testing.T) {
	a, b := GCounter{}, GCounter{}
	a.Add(0, 3)
	b.Add(1, 4)
	for range 5 {
		a.Merge(b)
		b.Merge(a)
	}
	if a.Value() != 7 || b.Value() != 7 {
		t.Errorf("got %d and %d, want 7", a.Value(), b.Value())
	}
}
