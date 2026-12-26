// Command sessionlab sends reads to replicas in five ways and counts what users notice:
// their own write is missing, time runs backward, an answer appears without its question.
//
//	go run ./12-replication-and-consistency/sessionlab      # 2 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
	"sort"

	"backend-mastery/labs/internal/sim"
)

const (
	users    = 200
	think    = 0.5 // seconds between two actions of a user
	duration = 1200.0
	shards   = 2 // questions are in shard 0, answers in shard 1
	replicas = 3 // 0 is the leader
)

// position is a place in the log of each shard.
type position [shards]int

func (p *position) merge(q position) {
	for i := range p {
		p[i] = max(p[i], q[i])
	}
}

// shard has one log. applied[r][i] is the moment at which replica r shows entry i.
type shard struct {
	applied [replicas][]float64
	needs   []position // what the author of each entry had seen
	pause   [replicas]float64
}

func (s *shard) write(r *rand.Rand, now float64, seen position) int {
	for i := range replicas {
		at := now
		if i > 0 {
			at += 0.005 + r.ExpFloat64()*0.02
			if n := len(s.applied[i]); n > 0 {
				at = max(at, s.applied[i][n-1])
			}
			if at > s.pause[i] { // now and then a replica stands still
				at = max(at, s.pause[i]+0.5+r.Float64()*2.5)
				s.pause[i] = at + r.ExpFloat64()*60
			}
		}
		s.applied[i] = append(s.applied[i], at)
	}
	if n := len(s.needs); n > 0 {
		seen.merge(s.needs[n-1])
	}
	s.needs = append(s.needs, seen)
	return len(s.needs)
}

// shows returns how many entries replica i shows at the moment now.
func (s *shard) shows(i int, now float64) int {
	return sort.Search(len(s.applied[i]), func(k int) bool { return s.applied[i][k] > now })
}

type policy int

const (
	anyReplica policy = iota
	fixedReplica
	leaderAfterWrite
	token
	leaderOnly
)

var names = []string{"any replica", "a fixed replica per user", "the leader for 1 s after a write", "any replica, with a position", "only the leader"}

type user struct {
	home      int
	lastWrite float64
	wrote     position // own writes
	read      position // the newest that was ever shown
	needs     position // everything that a user must have seen by now, own writes included
}

type counts struct {
	reads, atLeader, own, backward, orphans int
}

func main() {
	fmt.Printf("%d users for %.0f minutes, 30%% writes, a replica is about 25 ms behind and sometimes stands still for 0.5 to 3 s\n\n", users, duration/60)
	fmt.Printf("%-34s %12s %12s %14s %12s\n", "reads go to", "own write", "time runs", "answer without", "reads at")
	fmt.Printf("%-34s %12s %12s %14s %12s\n", "", "missing", "backward", "question", "the leader")
	for p := anyReplica; p <= leaderOnly; p++ {
		c := run(p)
		pct := func(n int) float64 { return 100 * float64(n) / float64(c.reads) }
		fmt.Printf("%-34s %11.2f%% %11.2f%% %13.2f%% %11.1f%%\n", names[p], pct(c.own), pct(c.backward), pct(c.orphans), pct(c.atLeader))
	}
}

func run(p policy) (c counts) {
	s := sim.New(12)
	var store [shards]*shard
	for i := range store {
		store[i] = &shard{}
		for r := range replicas {
			store[i].pause[r] = s.Rand.ExpFloat64() * 60
		}
	}
	act := func(u *user) {
		now := s.Now()
		if s.Rand.Float64() < 0.3 {
			k := s.Rand.IntN(shards)
			n := store[k].write(s.Rand, now, u.needs)
			u.wrote[k], u.needs[k], u.lastWrite = n, max(u.needs[k], n), now
			return
		}
		// A page shows the answers, and then the questions.
		for k := shards - 1; k >= 0; k-- {
			i := s.Rand.IntN(replicas)
			switch {
			case p == leaderOnly, p == leaderAfterWrite && now-u.lastWrite < 1:
				i = 0
			case p == fixedReplica:
				i = u.home
			case p == token:
				for try := 0; try < 2 && store[k].shows(i, now) < u.needs[k]; try++ {
					i = (i + 1) % replicas
				}
				if store[k].shows(i, now) < u.needs[k] {
					i = 0
				}
			}
			n := store[k].shows(i, now)
			c.reads++
			if i == 0 {
				c.atLeader++
			}
			switch {
			case n < u.wrote[k]:
				c.own++
			case n < u.read[k]:
				c.backward++
			case n < u.needs[k]:
				c.orphans++
			}
			u.read[k] = max(u.read[k], n)
			u.needs[k] = max(u.needs[k], n)
			if n > 0 {
				u.needs.merge(store[k].needs[n-1])
			}
		}
	}
	for range users {
		u := &user{home: s.Rand.IntN(replicas), lastWrite: -10}
		var loop func()
		loop = func() { act(u); s.After(s.Rand.ExpFloat64()*think, loop) }
		s.After(s.Rand.Float64()*think, loop)
	}
	s.Run(duration)
	return c
}
