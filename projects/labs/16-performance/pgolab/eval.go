// Package pgolab is a small rule engine, to see what a compiler can do with a CPU profile. Rules
// are trees of nodes behind an interface, and each node is a small function: many calls whose
// target the compiler can't know, but a profile can tell it.
//
//	go test ./16-performance/pgolab -run '^$' -bench . -cpuprofile /tmp/rules.pprof
//	go test ./16-performance/pgolab -run '^$' -bench . -count 8 > /tmp/without.txt
//	go test ./16-performance/pgolab -run '^$' -bench . -count 8 -pgo /tmp/rules.pprof > /tmp/with.txt
//	benchstat /tmp/without.txt /tmp/with.txt
package pgolab

import "strings"

type Order struct {
	Country string
	Total   int
	Items   int
	Tags    []string
}

type Node interface{ Eval(o *Order) bool }

type (
	And     struct{ List []Node }
	Or      struct{ List []Node }
	Not     struct{ Node Node }
	Compare struct {
		Field string
		Op    byte // '<', '>' or '='
		Value int
	}
	Country struct{ Name string }
	HasTag  struct{ Prefix string }
)

func (a *And) Eval(o *Order) bool {
	for _, n := range a.List {
		if !n.Eval(o) {
			return false
		}
	}
	return true
}

func (a *Or) Eval(o *Order) bool {
	for _, n := range a.List {
		if n.Eval(o) {
			return true
		}
	}
	return false
}

func (n *Not) Eval(o *Order) bool { return !n.Node.Eval(o) }

func (c *Compare) Eval(o *Order) bool {
	v := value(o, c.Field)
	switch c.Op {
	case '<':
		return v < c.Value
	case '>':
		return v > c.Value
	}
	return v == c.Value
}

// value is small enough to be inlined into Compare.Eval, with or without a profile.
func value(o *Order, field string) int {
	switch field {
	case "total":
		return o.Total
	case "items":
		return o.Items
	case "tags":
		return len(o.Tags)
	case "average":
		if o.Items == 0 {
			return 0
		}
		return o.Total / o.Items
	case "country":
		return len(o.Country)
	}
	return -1
}

func (c *Country) Eval(o *Order) bool { return strings.EqualFold(o.Country, c.Name) }

func (h *HasTag) Eval(o *Order) bool {
	for _, t := range o.Tags {
		if strings.HasPrefix(t, h.Prefix) {
			return true
		}
	}
	return false
}
