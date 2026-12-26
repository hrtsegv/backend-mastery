package main

import (
	"math/rand/v2"
	"testing"
)

// Three promises of a hybrid logical clock: it only moves forward, a message arrives
// later than it was sent, and it is never ahead of the fastest clock in the group.
func TestHybridClock(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	nodes := cluster(r, 5, 200_000)
	fastest := nodes[0].offset
	for _, n := range nodes {
		fastest = max(fastest, n.offset)
	}
	last := make([]stamp, len(nodes))
	now := int64(1e12)
	for range 200_000 {
		now += r.Int64N(50)
		from, to := r.IntN(len(nodes)), r.IntN(len(nodes))
		sent := nodes[from].tick(now)
		if !last[from].less(sent) {
			t.Fatal("the clock did not move forward")
		}
		last[from] = sent
		if from == to {
			continue
		}
		got := nodes[to].receive(now, sent)
		if !sent.less(got) || !last[to].less(got) {
			t.Fatalf("sent %v, received %v, before that %v", sent, got, last[to])
		}
		last[to] = got
		if got.wall > now+fastest {
			t.Fatalf("%d µs ahead of the fastest clock", got.wall-now-fastest)
		}
	}
}
