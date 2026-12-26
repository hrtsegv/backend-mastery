// Command failoverlab lets a primary with two followers fail 2,000 times and counts the
// confirmed writes that the new primary doesn't have, for five ways to confirm a write.
//
//	go run ./12-replication-and-consistency/failoverlab      # 5 s, no server needed
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	rate   = 500.0 // writes per second
	crash  = 10.0  // the primary fails at this moment
	trials = 2000
	disk   = 0.0005
)

type mode struct {
	name     string
	wait     int     // followers that must have the write before it is confirmed
	fallback float64 // after this time, stop waiting (0: never)
}

var modes = []mode{
	{"asynchronous", 0, 0},
	{"semi-synchronous, gives up after 1 s", 1, 1},
	{"wait for one of two followers", 1, 0},
	{"wait for both followers", 2, 0},
}

type situation struct {
	name    string
	cutFor  float64 // the followers lose the primary this long before it fails
	missing bool    // the follower with the most data can't be reached during the failover
	naive   bool    // follower 0 is promoted, whatever it has
}

var situations = []situation{
	{"sudden crash", 0, false, false},
	{"network fails 5 s before", 5, false, false},
	{"crash, follower 0 is always promoted", 0, false, true},
	{"crash, best follower not reachable", 0, true, false},
}

type result struct {
	lost    int // confirmed, and the new primary doesn't have it
	waiting int // not confirmed at the moment of the crash: the client knows nothing
	extra   int // of these: the new primary has it
}

func main() {
	fmt.Printf("%d failovers each, %.0f writes per second\n\n", trials, rate)
	reports := make([]string, len(situations))
	var wg sync.WaitGroup
	for i, s := range situations {
		wg.Go(func() { reports[i] = report(s) })
	}
	wg.Wait()
	fmt.Print(strings.Join(reports, ""))
	fmt.Println("time until a write is confirmed, no failure")
	r := rand.New(rand.NewPCG(12, 3))
	times := make([]sim.Sample, len(modes))
	for range 200 {
		for _, w := range before(r, situation{}) {
			for i, m := range modes {
				if c := m.confirmed(w); !math.IsInf(c, 1) {
					times[i].Add(c - w.at)
				}
			}
		}
	}
	for i, m := range modes {
		t := &times[i]
		fmt.Printf("%-40s p50 %6.1f ms   p99 %6.1f ms   p99.9 %7.1f ms\n", m.name, t.Q(0.5)*1e3, t.Q(0.99)*1e3, t.Q(0.999)*1e3)
	}
}

func report(s situation) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s\n%-40s %18s %10s %8s %14s %10s\n", s.name, "", "failovers with loss", "mean lost", "worst", "extra writes", "waiting")
	r := rand.New(rand.NewPCG(12, 2))
	with, worst := make([]int, len(modes)), make([]int, len(modes))
	sum := make([]result, len(modes))
	for range trials {
		writes := before(r, s)
		for i, m := range modes {
			x := failover(writes, m, s)
			if x.lost > 0 {
				with[i]++
			}
			worst[i] = max(worst[i], x.lost)
			sum[i].lost += x.lost
			sum[i].extra += x.extra
			sum[i].waiting += x.waiting
		}
	}
	for i, m := range modes {
		fmt.Fprintf(&out, "%-40s %18.1f%% %10.1f %8d %14.1f %10.1f\n", m.name, 100*float64(with[i])/trials,
			float64(sum[i].lost)/trials, worst[i], float64(sum[i].extra)/trials, float64(sum[i].waiting)/trials)
	}
	fmt.Fprintln(&out)
	return out.String()
}

// write is one write: when it began, when each follower had it, and when the primary knew.
type write struct {
	at        float64
	has, acks [2]float64
}

func (m mode) confirmed(w write) float64 {
	own := w.at + disk
	if m.wait == 0 {
		return own
	}
	acks := w.acks
	slices.Sort(acks[:])
	limit := math.Inf(1)
	if m.fallback > 0 {
		limit = w.at + m.fallback
	}
	return max(own, min(acks[m.wait-1], limit))
}

// before simulates the seconds before the crash.
func before(r *rand.Rand, s situation) (writes []write) {
	followers := [2]*follower{newFollower(r), newFollower(r)}
	for at := 0.0; at < crash; at += r.ExpFloat64() / rate {
		w := write{at: at}
		for i, f := range followers {
			w.has[i], w.acks[i] = f.receive(r, at, crash-s.cutFor)
		}
		writes = append(writes, w)
	}
	return writes
}

// failover promotes a follower. What was already on its way still arrives.
func failover(writes []write, m mode, s situation) (x result) {
	var last [2]int
	for i, w := range writes {
		for f := range last {
			if w.has[f] <= crash+0.001 {
				last[f] = i + 1
			}
		}
	}
	keeps := max(last[0], last[1])
	if s.missing {
		keeps = min(last[0], last[1])
	} else if s.naive {
		keeps = last[0]
	}
	for i, w := range writes {
		switch confirmed := m.confirmed(w) <= crash; {
		case confirmed && i >= keeps:
			x.lost++
		case !confirmed:
			x.waiting++
			if i < keeps {
				x.extra++
			}
		}
	}
	return x
}

// follower receives writes in order. Now and then it stands still for a moment.
type follower struct{ last, nextPause float64 }

func newFollower(r *rand.Rand) *follower { return &follower{nextPause: r.ExpFloat64() * 20} }

func (f *follower) receive(r *rand.Rand, sent, cut float64) (has, ack float64) {
	if sent >= cut {
		return math.Inf(1), math.Inf(1)
	}
	at := max(f.last, sent+0.0003+r.ExpFloat64()*0.0002) + 0.0000001
	if at > f.nextPause {
		at = max(at, f.nextPause+0.1+r.Float64()*1.9)
		f.nextPause = at + r.ExpFloat64()*20
	}
	f.last = at
	return at, at + disk + 0.0003 + r.ExpFloat64()*0.0002
}
