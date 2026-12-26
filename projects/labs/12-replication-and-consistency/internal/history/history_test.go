package history

import (
	"math/rand/v2"
	"testing"
)

func random(r *rand.Rand) []Op {
	var ops []Op
	next := map[string]int{}
	clock := map[string]float64{}
	for range 7 {
		p, k := string(rune('A'+r.IntN(3))), string(rune('x'+r.IntN(2)))
		o := Op{Proc: p, Key: k, Write: r.IntN(2) == 0}
		o.Start = clock[p] + r.Float64()*3
		o.End = o.Start + r.Float64()*3
		clock[p] = o.End + 0.01
		if o.Write {
			next[k]++
			o.Value = next[k]
		} else {
			o.Value = r.IntN(next[k] + 1)
		}
		ops = append(ops, o)
	}
	return ops
}

// Every stronger model has to imply the weaker ones, and each step must exclude something.
func TestModelsAreOrdered(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	count := map[string]int{}
	for range 20000 {
		ops := random(r)
		allowed := true
		for i := len(Models) - 1; i >= 0; i-- {
			ok := Models[i].Check(ops)
			if ok && !allowed {
				t.Fatalf("%s allows it, a weaker model doesn't:\n%s", Models[i].Name, Draw(ops))
			}
			allowed = ok
		}
		count[Strongest(ops)]++
	}
	for _, name := range []string{"linearizable", "sequential", "causal", "PRAM", "none of them"} {
		if count[name] == 0 {
			t.Errorf("no example for %q among %v", name, count)
		}
	}
}

// A store with one copy can only produce linearizable histories.
func TestOneCopyIsLinearizable(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 5000 {
		ops := random(r)
		at := make([]float64, len(ops)) // the moment at which each takes effect
		for i, o := range ops {
			at[i] = o.Start + r.Float64()*(o.End-o.Start)
		}
		for i, o := range ops {
			if o.Write {
				continue
			}
			best := -1.0
			ops[i].Value = 0
			for j, w := range ops {
				if w.Write && w.Key == o.Key && at[j] < at[i] && at[j] > best {
					best, ops[i].Value = at[j], w.Value
				}
			}
		}
		if !Linearizable(ops) {
			t.Fatalf("one copy, and not linearizable:\n%s", Draw(ops))
		}
	}
}

func TestUnknownWriteMayHappenLaterOrNever(t *testing.T) {
	for _, h := range []string{
		"A w x 1 0 ?\nB r x 0 5 6\nB r x 1 7 8",
		"A w x 1 0 ?\nB r x 0 5 6\nB r x 0 7 8",
	} {
		if !Linearizable(Parse(h)) {
			t.Errorf("must be allowed:\n%s", h)
		}
	}
	if Linearizable(Parse("A w x 1 0 ?\nB r x 1 5 6\nB r x 0 7 8")) {
		t.Error("a value that was seen may not disappear again")
	}
}
