package main

import "maps"

// GCounter only grows. Every replica counts its own additions, and merging takes the
// maximum of each entry, so receiving something twice changes nothing.
type GCounter map[int]int

func (c GCounter) Add(replica, n int) { c[replica] += n }

func (c GCounter) Merge(o GCounter) {
	for r, n := range o {
		c[r] = max(c[r], n)
	}
}

func (c GCounter) Value() (sum int) {
	for _, n := range c {
		sum += n
	}
	return sum
}

// Dot names one addition: the n-th change of a replica.
type Dot struct{ Replica, N int }

// ORSet is a set in which an addition that a removal hasn't seen survives. It needs no
// markers for removed items: Seen says which additions this replica knows, so a dot that
// is known and not present must have been removed.
type ORSet struct {
	Seen map[int]int // per replica: all its changes up to this number are known
	Dots map[string]map[Dot]bool
}

func NewORSet() *ORSet { return &ORSet{map[int]int{}, map[string]map[Dot]bool{}} }

func (s *ORSet) Add(replica int, item string) {
	s.Seen[replica]++
	s.Dots[item] = map[Dot]bool{{replica, s.Seen[replica]}: true} // replaces what we have seen
}

func (s *ORSet) Remove(item string) { delete(s.Dots, item) }

func (s *ORSet) Has(item string) bool { return len(s.Dots[item]) > 0 }

func (s *ORSet) Merge(o *ORSet) {
	merged := map[string]map[Dot]bool{}
	keep := func(item string, d Dot) {
		if merged[item] == nil {
			merged[item] = map[Dot]bool{}
		}
		merged[item][d] = true
	}
	for item, dots := range s.Dots {
		for d := range dots {
			if o.Dots[item][d] || d.N > o.Seen[d.Replica] { // both have it, or the other can't know it
				keep(item, d)
			}
		}
	}
	for item, dots := range o.Dots {
		for d := range dots {
			if s.Dots[item][d] || d.N > s.Seen[d.Replica] {
				keep(item, d)
			}
		}
	}
	s.Dots = merged
	for r, n := range o.Seen {
		s.Seen[r] = max(s.Seen[r], n)
	}
}

func (s *ORSet) Clone() *ORSet {
	c := NewORSet()
	maps.Copy(c.Seen, s.Seen)
	for item, dots := range s.Dots {
		c.Dots[item] = maps.Clone(dots)
	}
	return c
}

// LWWSet keeps only the last change of each item, according to a clock.
type LWWSet map[string]change

type change struct {
	at      float64
	present bool
}

func (s LWWSet) Set(item string, at float64, present bool) {
	if at > s[item].at {
		s[item] = change{at, present}
	}
}

func (s LWWSet) Merge(o LWWSet) {
	for item, c := range o {
		s.Set(item, c.at, c.present)
	}
}
