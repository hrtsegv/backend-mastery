// Command clocklab asks this machine how wrong its clock may be, and simulates servers
// whose clocks differ: events in the wrong order, lost writes, hybrid logical clocks,
// and the price of waiting until a timestamp is certainly in the past.
//
//	go run ./11-distributed-foundations/clocklab      # about 3 s, Linux for part 1
package main

import (
	"fmt"
	"math/rand/v2"
	"time"

	"golang.org/x/sys/unix"
)

// ---- Hybrid logical clocks ----

// stamp is a hybrid timestamp: the largest physical time seen so far, in microseconds,
// and a counter for events that share it.
type stamp struct {
	wall  int64
	count int
}

func (a stamp) less(b stamp) bool { return a.wall < b.wall || a.wall == b.wall && a.count < b.count }

// node is a server with a clock that is wrong by a constant.
type node struct {
	offset int64 // µs
	hlc    stamp
}

func (n *node) physical(now int64) int64 { return now + n.offset }

// tick is called for a local event and before sending.
func (n *node) tick(now int64) stamp {
	if p := n.physical(now); p > n.hlc.wall {
		n.hlc = stamp{p, 0}
	} else {
		n.hlc.count++
	}
	return n.hlc
}

// receive is called when a message with a timestamp arrives.
func (n *node) receive(now int64, m stamp) stamp {
	p, old := n.physical(now), n.hlc
	n.hlc.wall = max(p, old.wall, m.wall)
	switch {
	case n.hlc.wall == old.wall && n.hlc.wall == m.wall:
		n.hlc.count = max(old.count, m.count) + 1
	case n.hlc.wall == old.wall:
		n.hlc.count = old.count + 1
	case n.hlc.wall == m.wall:
		n.hlc.count = m.count + 1
	default:
		n.hlc.count = 0
	}
	return n.hlc
}

func cluster(r *rand.Rand, n int, sigma float64) []*node {
	nodes := make([]*node, n)
	for i := range nodes {
		nodes[i] = &node{offset: int64(r.NormFloat64() * sigma)}
	}
	return nodes
}

func main() {
	fmt.Println("1. What the kernel of this machine says about its own clock")
	var t unix.Timex
	if state, err := unix.Adjtimex(&t); err != nil {
		fmt.Println("  ", err)
	} else {
		unit := time.Microsecond
		if t.Status&unix.STA_NANO != 0 {
			unit = time.Nanosecond
		}
		fmt.Printf("   synchronized: %v, correction in progress: %v\n", state != unix.TIME_ERROR, time.Duration(t.Offset)*unit)
		fmt.Printf("   estimated error: %v, maximum error: %v\n", time.Duration(t.Esterror)*time.Microsecond, time.Duration(t.Maxerror)*time.Microsecond)
		fmt.Printf("   frequency correction: %.1f ppm = %.1f s per day\n", float64(t.Freq)/65536, float64(t.Freq)/65536*86400/1e6)
	}

	fmt.Println("\n2. How far a clock runs away if nobody corrects it")
	fmt.Printf("   %-10s %12s %12s %12s %12s\n", "drift", "1 minute", "1 hour", "1 day", "1 week")
	for _, ppm := range []float64{10, 50, 200} {
		fmt.Printf("   %-10s", fmt.Sprintf("%.0f ppm", ppm))
		for _, d := range []time.Duration{time.Minute, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
			fmt.Printf(" %12v", time.Duration(float64(d)*ppm/1e6).Round(10*time.Microsecond))
		}
		fmt.Println()
	}

	fmt.Println("\n3. Server A writes and sends a message; B receives it and writes. Share of pairs in which B's timestamp is not larger")
	fmt.Printf("   %-26s %14s %14s %14s %12s\n", "typical clock error", "after 0.25 ms", "after 1 ms", "after 10 ms", "HLC, 0.25 ms")
	for _, sigma := range []float64{50, 1_000, 10_000, 100_000} {
		fmt.Printf("   %-26v", time.Duration(sigma)*time.Microsecond)
		wrongHLC := 0
		const pairs = 200_000
		for _, delay := range []int64{250, 1_000, 10_000} {
			r, wrong := rand.New(rand.NewPCG(3, uint64(sigma))), 0
			for i := range pairs {
				nodes := cluster(r, 2, sigma)
				now := int64(1e12) + int64(i)*1000
				if nodes[1].physical(now+delay) <= nodes[0].physical(now) {
					wrong++
				}
				if delay == 250 {
					sent := nodes[0].tick(now)
					if got := nodes[1].receive(now+delay, sent); !sent.less(got) {
						wrongHLC++
					}
				}
			}
			fmt.Printf(" %13.1f%%", 100*float64(wrong)/pairs)
		}
		fmt.Printf(" %11.1f%%\n", 100*float64(wrongHLC)/pairs)
	}

	fmt.Println("\n4. Five servers, one is 500 ms fast. 100 writes/s to one key for 60 s, each through a random server; the largest timestamp wins")
	fmt.Printf("   %-44s %18s %22s\n", "", "writes that vanish", "longest time in which")
	fmt.Printf("   %-44s %18s %22s\n", "", "without an error", "nothing changed")
	for _, mode := range []string{"wall clock", "HLC, the servers don't talk to each other", "HLC, each write knows the value it replaces"} {
		r := rand.New(rand.NewPCG(4, 1))
		nodes := cluster(r, 5, 500)
		nodes[0].offset = 500_000
		var current stamp
		lost, total, lastChange, longest, ahead := 0, 0, int64(1e12), int64(0), int64(0)
		for now := int64(1e12); now < 1e12+60e6; now += int64(r.ExpFloat64() * 10_000) {
			n := nodes[r.IntN(len(nodes))]
			var s stamp
			switch mode {
			case "wall clock":
				s = stamp{n.physical(now), 0}
			case "HLC, the servers don't talk to each other":
				s = n.tick(now)
			default:
				s = n.receive(now, current)
			}
			total++
			if current.less(s) {
				current = s
				longest = max(longest, now-lastChange)
				lastChange = now
			} else {
				lost++
			}
			if n != nodes[0] {
				ahead = max(ahead, n.hlc.wall-n.physical(now))
			}
		}
		fmt.Printf("   %-44s %10d of %d %22v\n", mode, lost, total, time.Duration(longest)*time.Microsecond)
		if ahead > 0 && mode[len(mode)-8:] == "replaces" {
			fmt.Printf("   ... and the correct servers now produce timestamps up to %v in the future\n", time.Duration(ahead)*time.Microsecond)
		}
	}

	fmt.Println("\n5. Waiting until a timestamp is certainly in the past (commit wait, 2 × uncertainty)")
	fmt.Printf("   %-22s %14s %34s\n", "uncertainty (±)", "each write", "dependent writes per second")
	for _, e := range []time.Duration{50 * time.Microsecond, time.Millisecond, 4 * time.Millisecond, 7 * time.Millisecond, 100 * time.Millisecond} {
		fmt.Printf("   %-22v %14v %34.0f\n", e, 2*e, 1/(2*e).Seconds())
	}
}
