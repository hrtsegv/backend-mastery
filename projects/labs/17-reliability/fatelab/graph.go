package main

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// need is one requirement. It is met if at least one of the alternatives works.
type need struct {
	any  []string
	soft bool // written with ~ : it's nice to have
	boot bool // written with ^ : only needed to start, and not while running
}

// Graph says what each part needs. A file has one line for each:
//
//	shop: db-a|db-b, sessions, ^config, ~reviews
type Graph map[string][]need

func Parse(r io.Reader) (Graph, error) {
	g := Graph{}
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		line, _, _ := strings.Cut(s.Text(), "#")
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, rest, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return nil, fmt.Errorf("line %d: want \"name: needs\"", n)
		}
		if g[name] == nil {
			g[name] = []need{}
		}
		for _, f := range strings.Split(rest, ",") {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			var x need
			if after, ok := strings.CutPrefix(f, "~"); ok {
				f, x.soft = after, true
			}
			if after, ok := strings.CutPrefix(f, "^"); ok {
				f, x.boot = after, true
			}
			for _, a := range strings.Split(f, "|") {
				x.any = append(x.any, strings.TrimSpace(a))
			}
			g[name] = append(g[name], x)
		}
	}
	for _, needs := range maps.Clone(g) { // things that are only mentioned need nothing
		for _, x := range needs {
			for _, a := range x.any {
				if g[a] == nil {
					g[a] = []need{}
				}
			}
		}
	}
	return g, s.Err()
}

func (g Graph) names() []string { return slices.Sorted(maps.Keys(g)) }

// Without returns everything that stops working in a running system if the given parts fail.
func (g Graph) Without(failed ...string) map[string]bool {
	down := map[string]bool{}
	for _, f := range failed {
		down[f] = true
	}
	for changed := true; changed; {
		changed = false
		for name, needs := range g {
			if down[name] {
				continue
			}
			for _, x := range needs {
				if !x.soft && !x.boot && !slices.ContainsFunc(x.any, func(a string) bool { return !down[a] }) {
					down[name], changed = true, true
					break
				}
			}
		}
	}
	return down
}

// Stuck returns what can never start if everything is off, because it waits for itself.
func (g Graph) Stuck() []string {
	up := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for name, needs := range g {
			if !up[name] && !slices.ContainsFunc(needs, func(x need) bool {
				return !x.soft && !slices.ContainsFunc(x.any, func(a string) bool { return up[a] })
			}) {
				up[name], changed = true, true
			}
		}
	}
	return slices.DeleteFunc(g.names(), func(n string) bool { return up[n] })
}

// Circles returns the parts of Stuck that depend on themselves. The others only wait for them.
func (g Graph) Circles() []string {
	stuck := map[string]bool{}
	for _, n := range g.Stuck() {
		stuck[n] = true
	}
	reach := func(from string) map[string]bool {
		seen, todo := map[string]bool{}, []string{from}
		for len(todo) > 0 {
			n := todo[0]
			todo = todo[1:]
			for _, x := range g[n] {
				for _, a := range x.any {
					if !x.soft && stuck[a] && !seen[a] {
						seen[a] = true
						todo = append(todo, a)
					}
				}
			}
		}
		return seen
	}
	return slices.DeleteFunc(g.Stuck(), func(n string) bool { return !reach(n)[n] })
}

// Twins are alternatives that aren't independent: one failure takes all of them away.
type Twins struct {
	Of      string
	Any     []string
	Because []string
}

func (g Graph) Twins() (list []Twins) {
	seen := map[string]bool{}
	for _, name := range g.names() {
		for _, x := range g[name] {
			key := strings.Join(x.any, "|")
			if len(x.any) < 2 || seen[key] {
				continue
			}
			seen[key] = true
			t := Twins{Of: name, Any: x.any}
			for _, f := range g.names() {
				down := g.Without(f)
				if !slices.ContainsFunc(x.any, func(a string) bool { return !down[a] }) {
					t.Because = append(t.Because, f)
				}
			}
			if t.Because != nil {
				list = append(list, t)
			}
		}
	}
	return list
}

type Blast struct {
	Name string
	Down int
}

// Blasts returns the parts whose failure takes the most others with it.
func (g Graph) Blasts() (list []Blast) {
	for _, n := range g.names() {
		list = append(list, Blast{n, len(g.Without(n)) - 1})
	}
	slices.SortStableFunc(list, func(a, b Blast) int { return cmp.Compare(b.Down, a.Down) })
	return list
}
