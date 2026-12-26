package pgolab

import (
	"encoding/json"
	"testing"
)

// Most conditions compare a number, as in real rules. This is what the profile can tell.
func rules() []Node {
	var out []Node
	for i := range 60 {
		out = append(out, &And{[]Node{
			&Compare{"total", '>', 10 * i},
			&Compare{"items", '<', 90 - i},
			&Not{&Compare{"average", '=', i}},
			&Compare{"tags", '>', i % 4},
			&Or{[]Node{&Compare{"total", '<', 40 * i}, &Country{"de"}, &HasTag{"vip"}}},
		}})
	}
	return out
}

func orders() []*Order {
	var out []*Order
	for i := range 64 {
		out = append(out, &Order{Country: []string{"DE", "FR", "at"}[i%3], Total: i * 37 % 900, Items: 1 + i%12, Tags: []string{"new", "web", "vip-2"}[:i%4]})
	}
	return out
}

var matches int

func BenchmarkRules(b *testing.B) {
	list, os := rules(), orders()
	for b.Loop() {
		n := 0
		for _, o := range os {
			for _, r := range list {
				if r.Eval(o) {
					n++
				}
			}
		}
		matches = n
	}
}

func TestRules(t *testing.T) {
	n := 0
	for _, o := range orders() {
		for _, r := range rules() {
			if r.Eval(o) {
				n++
			}
		}
	}
	if n == 0 || n == 64*60 {
		t.Fatalf("%d of %d rules match: this benchmark takes only one path", n, 64*60)
	}
}

// What many handlers do: decode JSON, look at it, and write JSON.
func BenchmarkHandler(b *testing.B) {
	in, err := json.Marshal(orders())
	if err != nil {
		b.Fatal(err)
	}
	list := rules()[:4]
	for b.Loop() {
		var os []*Order
		if err := json.Unmarshal(in, &os); err != nil {
			b.Fatal(err)
		}
		keep := os[:0]
		for _, o := range os {
			for _, r := range list {
				if r.Eval(o) {
					keep = append(keep, o)
					break
				}
			}
		}
		out, err := json.Marshal(keep)
		if err != nil {
			b.Fatal(err)
		}
		matches = len(out)
	}
}
