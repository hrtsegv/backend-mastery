// Command readlab compares six ways to read from a Raft cluster, with the Raft library of
// etcd in virtual time: what a read costs, and whether it can return an old value when the
// leader is cut off, stands still, or has a slow clock.
//
//	go run ./13-consensus-and-coordination/readlab      # 13 s, no server needed
package main

import (
	"encoding/binary"
	"fmt"

	pb "go.etcd.io/raft/v3/raftpb"

	"backend-mastery/labs/13-consensus-and-coordination/internal/cluster"
	"backend-mastery/labs/internal/sim"
)

type mode int

const (
	local mode = iota
	unchecked
	library
	lease
	readIndex
	throughLog
)

var modes = []string{"any server, from its memory", "the leader, without asking", "the lease mode of the library", "a lease that counts from sending", "the leader asks a majority (ReadIndex)", "as an entry in the log"}

// world is a cluster with a counter. A writer increases it, and readers look at it.
type world struct {
	*cluster.Cluster
	mode      mode
	value     []uint64 // of each server
	confirmed uint64   // the highest value that the writer knows to be written
	next      uint64
	reads     map[uint64]*read
	id        uint64

	until [4]float64 // the end of each server's lease, on its own clock

	latency             sim.Sample
	answered, old       int
	oldest              float64 // age of the oldest answer, in seconds
	confirmedAt         []float64
	sent, measure, give float64
}

type read struct {
	server int
	start  float64
	least  uint64 // what was confirmed when the read began
	index  uint64
	renews bool // not a client, but the lease of the server
	done   func()
}

func newWorld(seed uint64, m mode, oneway float64) *world {
	w := &world{mode: m, value: make([]uint64, 4), reads: map[uint64]*read{}, confirmedAt: []float64{0}, give: 1}
	w.Cluster = cluster.New(seed, cluster.Config{
		Servers: 3, Tick: 0.1, HeartbeatTicks: 1, ElectionTicks: 10, Inflight: 256, Patience: 1, Fsync: sim.Exp(0.001), LeaseReads: m == library,
		Delay: func(int, int) float64 { return oneway },
		Apply: func(id int, e *pb.Entry) {
			if d := e.GetData(); len(d) == 9 {
				n := binary.BigEndian.Uint64(d[1:])
				if d[0] == 'w' {
					w.value[id] = n
					if w.Server(id).IsLeader() && n > w.confirmed {
						w.confirmed = n
						for uint64(len(w.confirmedAt)) <= n {
							w.confirmedAt = append(w.confirmedAt, w.Now())
						}
					}
				} else if r := w.reads[n]; r != nil && r.server == id {
					w.answer(n)
				}
			}
			for n, r := range w.reads { // reads that were waiting for this index
				if r.server == id && r.index > 0 && r.index <= e.GetIndex() {
					w.answer(n)
				}
			}
		},
		Read: func(id int, index uint64, ctx []byte) {
			n := binary.BigEndian.Uint64(ctx)
			if r := w.reads[n]; r != nil && r.server == id {
				if w.Server(id).Applied >= index {
					w.answer(n)
				} else {
					r.index = index
				}
			}
		},
	})
	if m == lease {
		for id := 1; id <= 3; id++ {
			w.renew(id)
		}
	}
	return w
}

// renew asks the majority ten times per second whether this server still leads. A follower
// that has heard from its leader doesn't vote for anybody else for at least 0.9 s (nearly 10
// ticks). It has heard from it after the question was SENT, so the lease counts from there.
func (w *world) renew(id int) {
	const lasts = 0.8 // a margin for the clocks, too
	s := w.Server(id)
	if s.IsLeader() {
		s.Do(func() {
			w.id++
			n, start := w.id, s.Clock()
			w.reads[n] = &read{server: id, renews: true, start: w.Now()}
			w.reads[n].done = func() { w.until[id] = max(w.until[id], start+lasts) }
			s.ReadIndex(binary.BigEndian.AppendUint64(nil, n))
		})
	}
	w.After(0.1, func() { w.renew(id) })
}

func (w *world) write() {
	if l := w.Leader(); l != nil {
		w.next++
		l.Propose(binary.BigEndian.AppendUint64([]byte{'w'}, w.next))
	}
}

func (w *world) read(server int) {
	s := w.Server(server)
	w.id++
	n := w.id
	w.reads[n] = &read{server: server, start: w.Now(), least: w.confirmed}
	switch w.mode {
	case local, unchecked:
		s.Do(func() {
			if w.mode == local || s.IsLeader() {
				w.answer(n)
			}
		})
	case lease:
		s.Do(func() {
			if s.IsLeader() && s.Clock() < w.until[server] {
				w.answer(n)
			} else {
				s.ReadIndex(binary.BigEndian.AppendUint64(nil, n))
			}
		})
	case library, readIndex:
		s.ReadIndex(binary.BigEndian.AppendUint64(nil, n))
	case throughLog:
		s.Propose(binary.BigEndian.AppendUint64([]byte{'r'}, n))
	}
}

func (w *world) answer(n uint64) {
	r := w.reads[n]
	delete(w.reads, n)
	if r != nil && r.renews {
		r.done()
		return
	}
	if r == nil || w.Now()-r.start > w.give || w.Now() < w.measure {
		return // the client has given up, or we are not measuring yet
	}
	w.answered++
	w.latency.Add((w.Now() - r.start) * 1000)
	if v := w.value[r.server]; v < r.least {
		w.old++
		w.oldest = max(w.oldest, r.start-w.confirmedAt[v+1]) // since when there was a newer value
	}
}

func main() {
	costs()
	faults()
}

func costs() {
	fmt.Println("1. What a read costs in a healthy cluster. Three servers, 100 writes and 1,000 reads per second")
	fmt.Printf("   %-40s %21s %21s %10s\n", "", "same region (0.25 ms)", "far apart (45 ms)", "")
	fmt.Printf("   %-40s %10s %10s %10s %10s %10s\n", "", "p50", "p99", "p50", "p99", "messages")
	for m := range modes {
		line := fmt.Sprintf("   %-40s", modes[m])
		messages := 0.0
		for _, oneway := range []float64{0.00025, 0.045} {
			w := newWorld(1, mode(m), oneway)
			w.Run(4)
			w.measure = w.Now()
			w.Arrivals(func(float64) float64 { return 100 }, w.write)
			w.Run(5)
			before := w.Msgs
			w.Run(10)
			without := w.Msgs - before
			w.measure = w.Now()
			w.Arrivals(func(float64) float64 { return 1000 }, func() {
				id := w.Leader().ID
				if w.mode == local {
					id = w.Rand.IntN(3) + 1
				}
				w.read(id)
			})
			before = w.Msgs
			w.Run(15)
			if oneway < 0.01 {
				messages = float64(w.Msgs-before-without) / float64(w.answered)
			}
			line += fmt.Sprintf(" %7.1f ms %7.1f ms", w.latency.Q(0.5), w.latency.Q(0.99))
		}
		fmt.Printf("%s %10.1f\n", line, max(messages, 0))
	}
}

func faults() {
	const runs = 100
	fmt.Printf("\n2. The leader is in trouble for 5 s, %d runs. Clients read from it 100 times per second, as long as it\n", runs)
	fmt.Println("   believes that it leads. Others write to whoever leads. Old: a newer value was confirmed before the read began")
	kinds := []struct {
		name string
		hurt func(w *world, l *cluster.Server)
	}{
		{"cut off from the others", func(w *world, l *cluster.Server) {
			until := w.Now() + 5
			w.Cut = func(a, b int) bool { return (a == l.ID) != (b == l.ID) && w.Now() < until }
		}},
		{"stands still", func(w *world, l *cluster.Server) { l.Pause(5) }},
		{"cut off, and its clock runs at half speed", func(w *world, l *cluster.Server) {
			l.SetSpeed(0.5)
			until := w.Now() + 5
			w.Cut = func(a, b int) bool { return (a == l.ID) != (b == l.ID) && w.Now() < until }
		}},
	}
	for _, k := range kinds {
		fmt.Printf("\n   The leader %s\n", k.name)
		fmt.Printf("   %-40s %14s %14s %14s %14s\n", "", "answered", "old", "runs with old", "oldest")
		for m := unchecked; m <= throughLog; m++ {
			answered, old, bad, oldest := 0, 0, 0, 0.0
			for run := range runs {
				w := newWorld(uint64(run), m, 0.00025)
				w.Arrivals(func(float64) float64 { return 50 }, w.write)
				w.Run(4 + w.Rand.Float64()*2)
				for w.Leader() == nil {
					w.Run(w.Now() + 0.5)
				}
				l := w.Leader()
				w.measure = w.Now()
				w.Arrivals(func(float64) float64 { return 100 }, func() {
					if l.IsLeader() {
						w.read(l.ID)
					}
				})
				k.hurt(w, l)
				w.Run(w.Now() + 8)
				answered += w.answered
				old += w.old
				if w.old > 0 {
					bad++
				}
				oldest = max(oldest, w.oldest)
			}
			fmt.Printf("   %-40s %14d %14d %14d %12.1f s\n", modes[m], answered, old, bad, oldest)
		}
	}
}
