// Command oncelab tries every point at which a consumer can crash, and every way in which
// two consumers can overlap, and counts how often the effect happens. It then calculates
// how long a consumer has to remember what it has seen.
//
//	go run ./11-distributed-foundations/oncelab      # about 2 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
	"time"
)

// world is everything that survives a crash.
type world struct {
	effects int
	key     bool // "this message has been processed"
	queued  bool // the broker still has the message
	atOther bool // the other system has seen this key
}

// step changes the world. skip means: this message has already been processed.
type step struct {
	name string
	run  func(w *world, skip *bool)
}

var (
	ack    = step{"ack", func(w *world, _ *bool) { w.queued = false }}
	effect = step{"effect", func(w *world, skip *bool) {
		if !*skip {
			w.effects++
		}
	}}
	look     = step{"look for the key", func(w *world, skip *bool) { *skip = w.key }}
	remember = step{"store the key", func(w *world, _ *bool) { w.key = true }}
	together = step{"effect and key in one transaction", func(w *world, _ *bool) {
		if !w.key {
			w.key = true
			w.effects++
		}
	}}
	withKey = step{"effect elsewhere, with the key", func(w *world, _ *bool) {
		if !w.atOther {
			w.atOther = true
			w.effects++
		}
	}}
)

type design struct {
	name  string
	steps []step
}

var designs = []design{
	{"ack, effect", []step{ack, effect}},
	{"effect, ack", []step{effect, ack}},
	{"look, effect, store key, ack", []step{look, effect, remember, ack}},
	{"look, store key, effect, ack", []step{look, remember, effect, ack}},
	{"effect + key in one transaction, ack", []step{together, ack}},
	{"effect in another system with the key, ack", []step{withKey, ack}},
}

type tally struct{ runs, none, once, more, most int }

func (t *tally) add(effects int) {
	t.runs++
	t.most = max(t.most, effects)
	switch effects {
	case 0:
		t.none++
	case 1:
		t.once++
	default:
		t.more++
	}
}

// crashes tries all runs with at most `left` crashes. The broker delivers the message
// again as long as it has not been acknowledged.
func crashes(d design, w world, left int, t *tally) {
	if !w.queued {
		t.add(w.effects)
		return
	}
	last := len(d.steps) // no crash
	for at := range last + 1 {
		if at < last && left == 0 {
			continue
		}
		next, skip := w, false
		for _, s := range d.steps[:at] {
			s.run(&next, &skip)
		}
		if at == last {
			crashes(d, next, left, t)
		} else {
			crashes(d, next, left-1, t) // died after `at` steps
		}
	}
}

// overlap tries every order in which the steps of two consumers can mix.
func overlap(d design, w world, a, b int, skipA, skipB bool, t *tally) {
	if a == len(d.steps) && b == len(d.steps) {
		t.add(w.effects)
		return
	}
	if a < len(d.steps) {
		next, skip := w, skipA
		d.steps[a].run(&next, &skip)
		overlap(d, next, a+1, b, skip, skipB, t)
	}
	if b < len(d.steps) {
		next, skip := w, skipB
		d.steps[b].run(&next, &skip)
		overlap(d, next, a, b+1, skipA, skip, t)
	}
}

func main() {
	fmt.Println("1. Every run with up to two crashes: how often did the effect happen?")
	fmt.Printf("   %-46s %6s %8s %8s %12s %6s\n", "steps of the consumer", "runs", "never", "once", "repeatedly", "most")
	for _, d := range designs {
		t := &tally{}
		crashes(d, world{queued: true}, 2, t)
		fmt.Printf("   %-46s %6d %8d %8d %12d %6d\n", d.name, t.runs, t.none, t.once, t.more, t.most)
	}

	fmt.Println("\n2. No crash, but the message was delivered to two consumers at the same time: every order of their steps")
	fmt.Printf("   %-46s %6s %8s %8s %12s\n", "steps of the consumer", "orders", "never", "once", "repeatedly")
	for _, d := range designs {
		t := &tally{}
		overlap(d, world{queued: true}, 0, 0, false, false, t)
		fmt.Printf("   %-46s %6d %8d %8d %12d\n", d.name, t.runs, t.none, t.once, t.more)
	}

	fmt.Println("\n3. How long must the keys be kept? 1% of the messages come again; 1,000 messages/s, 100 bytes per key")
	fmt.Println("   Assumption: 90% of the repetitions after 30 s on average, 9% after 1 h, 1% replayed by hand within 14 days")
	const day = 24 * time.Hour
	r := rand.New(rand.NewPCG(5, 5))
	delays := make([]time.Duration, 1_000_000)
	for i := range delays {
		switch x := r.Float64(); {
		case x < 0.90:
			delays[i] = time.Duration(r.ExpFloat64() * float64(30*time.Second))
		case x < 0.99:
			delays[i] = time.Duration(r.ExpFloat64() * float64(time.Hour))
		default:
			delays[i] = time.Duration(r.Float64() * float64(14*day))
		}
	}
	fmt.Printf("   %-10s %28s %12s\n", "kept for", "processed twice, per day", "storage")
	for _, w := range []struct {
		name string
		d    time.Duration
	}{{"5 minutes", 5 * time.Minute}, {"1 hour", time.Hour}, {"24 hours", day}, {"7 days", 7 * day}, {"15 days", 15 * day}} {
		missed := 0
		for _, d := range delays {
			if d > w.d {
				missed++
			}
		}
		perDay := float64(missed) / float64(len(delays)) * 0.01 * 1000 * 86400
		fmt.Printf("   %-10s %28.0f %9.2f GB\n", w.name, perDay, w.d.Seconds()*1000*100/1e9)
	}
}
