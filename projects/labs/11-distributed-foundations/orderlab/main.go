// Command orderlab orders events without clocks: Lamport timestamps and vector clocks for
// a small trace, how much each of them can say about a large one, and version vectors in
// a store that keeps several versions of a value.
//
//	go run ./11-distributed-foundations/orderlab      # about 2 s, no server needed
package main

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
)

type vector []int

func (a vector) atMost(b vector) bool {
	for i := range a {
		if a[i] > b[i] {
			return false
		}
	}
	return true
}

// before means "happened before": at most as large everywhere, and not equal.
func (a vector) before(b vector) bool { return a.atMost(b) && !b.atMost(a) }

type event struct {
	name    string
	process int
	from    int // index of the event that sent the message received here, or -1
	lamport int
	vector  vector
}

// stampAll gives every event its timestamps. The events must be listed in an order in
// which each message is sent before it is received.
func stampAll(events []event, processes int) {
	clock := make([]int, processes)
	vectors := make([]vector, processes)
	for i := range vectors {
		vectors[i] = make(vector, processes)
	}
	for i := range events {
		e := &events[i]
		p := e.process
		if e.from >= 0 {
			m := events[e.from]
			clock[p] = max(clock[p], m.lamport)
			for k := range m.vector {
				vectors[p][k] = max(vectors[p][k], m.vector[k])
			}
		}
		clock[p]++
		vectors[p][p]++
		e.lamport, e.vector = clock[p], slices.Clone(vectors[p])
	}
}

func relation(a, b event) string {
	switch {
	case a.vector.before(b.vector):
		return a.name + " happened before " + b.name
	case b.vector.before(a.vector):
		return b.name + " happened before " + a.name
	}
	return a.name + " and " + b.name + " are concurrent"
}

// ---- A store that keeps several versions ----

type versions map[string]int // counter for each server or client

func (a versions) covers(who string, n int) bool { return a[who] >= n }
func (a versions) descends(b versions) bool {
	for k, n := range b {
		if a[k] < n {
			return false
		}
	}
	return true
}
func (a versions) merge(b versions) versions {
	out := maps.Clone(a)
	if out == nil {
		out = versions{}
	}
	for k, n := range b {
		out[k] = max(out[k], n)
	}
	return out
}

// store holds the versions of one key. Each kind decides differently what a write replaces.
type store interface {
	read() (values []string, seen versions)
	write(value, client string, seen versions)
}

// one keeps a single value: the last write wins.
type one struct{ value string }

func (s *one) read() ([]string, versions)    { return []string{s.value}, nil }
func (s *one) write(v, _ string, _ versions) { s.value = v }

// plain has one version vector for all values together, with one entry per server.
type plain struct {
	values []string
	clock  versions
}

func (s *plain) read() ([]string, versions) { return slices.Clone(s.values), maps.Clone(s.clock) }
func (s *plain) write(v, _ string, seen versions) {
	if seen.descends(s.clock) {
		s.values = nil
	}
	s.values = append(s.values, v)
	s.clock = s.clock.merge(seen)
	s.clock["server"]++
}

// dotted remembers for each value which write created it (its "dot").
type dotted struct {
	values []struct {
		value string
		n     int
	}
	clock versions
}

func (s *dotted) read() ([]string, versions) {
	var out []string
	for _, v := range s.values {
		out = append(out, v.value)
	}
	return out, maps.Clone(s.clock)
}
func (s *dotted) write(v, _ string, seen versions) {
	s.clock = s.clock.merge(seen)
	s.clock["server"]++
	keep := s.values[:0]
	for _, old := range s.values {
		if !seen.covers("server", old.n) {
			keep = append(keep, old)
		}
	}
	s.values = append(keep, struct {
		value string
		n     int
	}{v, s.clock["server"]})
}

func union(values []string) map[string]bool {
	set := map[string]bool{}
	for _, v := range values {
		for item := range strings.FieldsSeq(v) {
			set[item] = true
		}
	}
	return set
}

func main() {
	fmt.Println("1. Three services and two messages")
	trace := []event{
		{name: "a1", process: 0, from: -1}, {name: "b1", process: 1, from: -1}, {name: "c1", process: 2, from: -1},
		{name: "a2", process: 0, from: -1}, {name: "b2", process: 1, from: 3}, {name: "c2", process: 2, from: -1},
		{name: "b3", process: 1, from: -1}, {name: "a3", process: 0, from: -1}, {name: "c3", process: 2, from: 6},
	}
	stampAll(trace, 3)
	fmt.Printf("   %-7s %-9s %-10s %s\n", "event", "Lamport", "vector", "")
	for _, e := range trace {
		note := ""
		if e.from >= 0 {
			note = "receives the message of " + trace[e.from].name
		}
		fmt.Printf("   %-7s %-9d %-10s %s\n", e.name, e.lamport, strings.Trim(fmt.Sprint([]int(e.vector)), "[]"), note)
	}
	for _, p := range [][2]int{{0, 8}, {2, 4}, {5, 6}, {7, 8}} {
		a, b := trace[p[0]], trace[p[1]]
		fmt.Printf("   Lamport says %d and %d; the vectors say: %s\n", a.lamport, b.lamport, relation(a, b))
	}

	fmt.Println("\n2. 5,000 random events. Of all pairs in which a has the smaller Lamport timestamp, how many are really in this order?")
	fmt.Printf("   %-12s %-22s %20s %14s %16s\n", "processes", "events with a message", "a happened before b", "concurrent", "vector, bytes")
	for _, n := range []int{3, 10, 50} {
		for _, share := range []float64{0.5, 0.05} {
			r := rand.New(rand.NewPCG(uint64(n), 11))
			events := make([]event, 5000)
			for i := range events {
				events[i] = event{process: r.IntN(n), from: -1}
				if i > 100 && r.Float64() < share {
					events[i].from = i - 1 - r.IntN(100)
				}
			}
			stampAll(events, n)
			ordered, concurrent, wrong := 0, 0, 0
			for i := range events {
				for j := range events {
					if events[i].lamport < events[j].lamport {
						switch {
						case events[i].vector.before(events[j].vector):
							ordered++
						case events[j].vector.before(events[i].vector):
							wrong++
						default:
							concurrent++
						}
					}
				}
			}
			if wrong > 0 {
				panic("a Lamport timestamp contradicts causality")
			}
			total := float64(ordered + concurrent)
			fmt.Printf("   %-12d %-22s %19.0f%% %13.0f%% %16d\n", n, fmt.Sprintf("%.0f%%", 100*share), 100*float64(ordered)/total, 100*float64(concurrent)/total, 8*n)
		}
	}

	fmt.Println("\n3. Two phones edit one shopping cart in turns. Each adds an item to what it read last, before the other one's latest write")
	fmt.Printf("   %-40s %14s %18s %16s\n", "the store keeps", "writes", "versions at once", "items missing")
	for _, writes := range []int{4, 20, 100} {
		for _, s := range []struct {
			name string
			store
		}{
			{"the last write", &one{}},
			{"versions, one vector for all", &plain{clock: versions{}}},
			{"versions, each with its own dot", &dotted{clock: versions{}}},
		} {
			type phone struct {
				values []string
				seen   versions
			}
			phones := []phone{{}, {}}
			most := 0
			for i := range writes {
				p := &phones[i%2]
				merged := slices.Sorted(maps.Keys(union(p.values)))
				merged = append(merged, fmt.Sprintf("item%d", i))
				s.write(strings.Join(merged, " "), fmt.Sprint("phone", i%2), p.seen)
				p.values, p.seen = s.read()
				most = max(most, len(p.values))
			}
			values, _ := s.read()
			fmt.Printf("   %-40s %14d %18d %16d\n", s.name, writes, most, writes-len(union(values)))
		}
	}
}
