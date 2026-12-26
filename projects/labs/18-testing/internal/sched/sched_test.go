package sched

import (
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
)

// lost is the oldest race of all: two threads read a number, add one, and write it back.
func lost(r *Run) func() error {
	n := 0
	for _, name := range []string{"a", "b"} {
		r.Go(name, func(t *Thread) {
			t.Step("read")
			v := n
			t.Step("write")
			n = v + 1
		})
	}
	return func() error {
		if n != 2 {
			return errors.New("an addition is lost")
		}
		return nil
	}
}

func TestAll(t *testing.T) {
	// Two threads with two steps each: 4!/(2!·2!) = 6 orders. Two of them are right.
	if runs, bad := All(-1, lost, nil); runs != 6 || bad != 4 {
		t.Errorf("%d runs, %d bad, want 6 and 4", runs, bad)
	}
	if runs, bad := All(0, lost, nil); runs != 2 || bad != 0 {
		t.Errorf("without a switch: %d runs, %d bad, want 2 and 0", runs, bad)
	}
}

func TestReplay(t *testing.T) {
	for seed := range uint64(50) {
		first := &Run{}
		check := lost(first)
		if err := first.Execute(Random(rand.New(rand.NewPCG(seed, 0)))); err != nil {
			t.Fatal(err)
		}
		second := &Run{}
		again := lost(second)
		if err := second.Execute(Replay(first.Steps)); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(first.Trace, second.Trace) || (check() == nil) != (again() == nil) {
			t.Fatalf("seed %d: the repetition is different\n%v\n%v", seed, first.Trace, second.Trace)
		}
	}
}

func TestDeadlock(t *testing.T) {
	var x, y Mutex
	build := func(r *Run) func() error {
		x, y = Mutex{}, Mutex{}
		r.Go("a", func(t *Thread) { x.Lock(t); y.Lock(t); y.Unlock(); x.Unlock() })
		r.Go("b", func(t *Thread) { y.Lock(t); x.Lock(t); x.Unlock(); y.Unlock() })
		return func() error { return nil }
	}
	if _, bad := All(-1, build, nil); bad == 0 {
		t.Error("two locks in opposite directions, and no deadlock is found")
	}
}
