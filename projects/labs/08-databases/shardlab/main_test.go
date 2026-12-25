package main

import (
	"fmt"
	"testing"
)

// Adding a shard may only move keys to the new shard, never between old ones.
func TestGrowingMovesKeysOnlyToTheNewShard(t *testing.T) {
	for name, s := range map[string][2]func(uint64) int{
		"slots": {slots(1024, 8, 8), slots(1024, 8, 9)},
		"ring":  {ring(8, 200), ring(9, 200)},
	} {
		for i := range 100_000 {
			h := hash(fmt.Sprintf("key-%d", i))
			before, after := s[0](h), s[1](h)
			if before != after && after != 8 {
				t.Fatalf("%s: key %d moved from shard %d to old shard %d", name, i, before, after)
			}
		}
	}
}

func TestSlotsStayBalancedWhileGrowing(t *testing.T) {
	for n := 8; n <= 20; n++ {
		at, count := slots(1024, 8, n), make([]int, n)
		for s := range uint64(1024) {
			count[at(s)]++
		}
		for shard, c := range count {
			if ideal := 1024 / n; c < ideal-1 || c > ideal+2 {
				t.Errorf("%d shards: shard %d has %d slots, ideal is about %d", n, shard, c, ideal)
			}
		}
	}
}
