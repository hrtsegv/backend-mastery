// Command redlocklab compares two ways to hold a lock for a limited time: Redlock, which
// asks five independent servers, and a lock service with consensus. Five kinds of trouble,
// in virtual time.
//
//	go run ./13-consensus-and-coordination/redlocklab      # 11 s, no server needed
package main

import (
	"fmt"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	servers = 5
	ttl     = 10.0 // seconds
	clients = 5
	hours   = 200
)

type trouble struct {
	name                                 string
	restart, wait, jump, pause, slowness bool
}

// lockServer is one independent Redis: a key with an expiry time, on the server's own clock.
type lockServer struct {
	holder  int
	expires float64
	offset  float64 // how far its clock is ahead
	down    float64 // until when it doesn't answer
}

// Each client reads the file at the beginning of its work and writes it at the end. Three
// kinds of storage: it accepts everything, it refuses a write with a smaller token than the
// largest one it has seen in a write, and the same but it looks at the tokens of reads, too.
const (
	acceptAll = iota
	checkWrites
	checkAll
)

type file struct{ version, highest int }

type outcome struct {
	acquired, both int    // both: times when somebody got the lock although another one was still working
	lost           [3]int // lost updates at each kind of storage
}

func main() {
	fmt.Printf("%d clients want a lock with a TTL of %.0f s, work for 1 to 5 s with it, and write at the end. %d simulated hours\n", clients, ttl, hours)
	fmt.Println("One request in ten to a single server gets lost. Each trouble happens every 5 minutes on average")
	fmt.Printf("\n%-54s %37s %65s\n", "", "Redlock, five servers", "with consensus")
	fmt.Printf("%-54s %10s %12s %13s %10s %12s %13s %13s %13s\n", "", "acquired", "two holders", "lost updates", "acquired", "two holders", "lost updates", "token: writes", "and reads")
	troubles := []trouble{
		{name: "nothing happens"},
		{name: "a server restarts and has forgotten its keys", restart: true},
		{name: "the same, but it waits for one TTL before it answers", restart: true, wait: true},
		{name: "a server's clock jumps ahead by 10 s", jump: true},
		{name: "a client stands still for 0 to 20 s", pause: true},
		{name: "one answer takes 0 to 20 s", slowness: true},
	}
	results := make([][2]outcome, len(troubles))
	var wg sync.WaitGroup
	for i, t := range troubles {
		for k := range 2 {
			wg.Go(func() { results[i][k] = run(t, k == 1) })
		}
	}
	wg.Wait()
	for i, t := range troubles {
		a, b := results[i][0], results[i][1]
		fmt.Printf("%-54s %10d %12d %13d %10d %12d %13d %13d %13d\n", t.name, a.acquired, a.both, a.lost[0], b.acquired, b.both, b.lost[0], b.lost[1], b.lost[2])
	}
}

// run simulates the clients. With consensus, the five servers behave like one that never
// forgets anything, measures durations with a clock that doesn't jump, and counts.
func run(t trouble, consensus bool) (o outcome) {
	s := sim.New(7)
	var srv [servers]lockServer
	n := servers
	if consensus {
		n = 1
	}
	need := n/2 + 1
	counter := 0 // of the lock service with consensus
	var files [3]file
	working := map[int]float64{}
	pauseNext := false
	slowNext := false

	if t.restart || t.jump || t.pause || t.slowness {
		s.Arrivals(func(float64) float64 { return 1.0 / 300 }, func() {
			i := s.Rand.IntN(n)
			switch {
			case t.pause:
				pauseNext = true
			case t.slowness:
				slowNext = true
			case consensus: // a restart or a wrong clock of one server changes nothing
			case t.restart:
				srv[i].holder, srv[i].expires = 0, 0
				if t.wait {
					srv[i].down = s.Now() + ttl
				}
			case t.jump:
				srv[i].offset += 10
			}
		})
	}
	var try func(me int)
	try = func(me int) {
		start := s.Now()
		got := 0
		for i := range n {
			x := &srv[i]
			clock := s.Now() + x.offset
			if !consensus && s.Rand.Float64() < 0.1 {
				continue // lost
			}
			if s.Now() >= x.down && (x.holder == 0 || x.expires <= clock) {
				x.holder, x.expires = me, clock+ttl
				got++
			}
		}
		took := 0.002 * float64(n)
		if slowNext {
			took += s.Rand.Float64() * 20
			slowNext = false
		}
		giveBack := func() {
			for i := range n {
				if srv[i].holder == me {
					srv[i].holder = 0
				}
			}
		}
		s.After(took, func() {
			// The rule of Redlock: a majority, and the time that is left is what the
			// asking hasn't used up, minus a margin for the clocks.
			valid := start + ttl - 0.01*ttl - 0.002
			if got < need || s.Now() >= valid {
				giveBack()
				s.After(0.1+s.Rand.Float64()*0.4, func() { try(me) })
				return
			}
			o.acquired++
			counter++
			token := counter
			for other, until := range working {
				if other != me && until > s.Now() {
					o.both++
					break
				}
			}
			work := 1 + s.Rand.Float64()*4
			if pauseNext {
				work += s.Rand.Float64() * 20
				pauseNext = false
			}
			working[me] = s.Now() + work
			files[checkAll].highest = max(files[checkAll].highest, token)
			read := files
			s.After(work, func() {
				delete(working, me)
				for k := range files {
					f := &files[k]
					if k != acceptAll && token < f.highest {
						continue // refused
					}
					if f.version != read[k].version {
						o.lost[k]++ // somebody has written since this client has read
					}
					f.version++
					f.highest = token
				}
				giveBack()
				s.After(0.1+s.Rand.Float64()*0.4, func() { try(me) })
			})
		})
	}
	for i := range clients {
		s.After(s.Rand.Float64(), func() { try(i + 1) })
	}
	s.Run(hours * 3600)
	return o
}
