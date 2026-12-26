// Command raftlab runs the Raft library of etcd in virtual time. It prints the messages of
// one election and one write, measures how long a cluster is without a leader after a
// crash, and shows what decides the latency and the throughput of writes.
//
//	go run ./13-consensus-and-coordination/raftlab      # 10 s, no server needed
package main

import (
	"fmt"

	"go.etcd.io/raft/v3"
	pb "go.etcd.io/raft/v3/raftpb"

	"backend-mastery/labs/13-consensus-and-coordination/internal/cluster"
	"backend-mastery/labs/internal/sim"
)

func main() {
	story()
	outages()
	writes()
}

// story: three servers start, one of them becomes the leader, and a client writes x=1.
func story() {
	fmt.Println("1. Three servers start. One way takes 1 ms, writing to the disk 2 ms")
	var c *cluster.Cluster
	show := func(format string, args ...any) {
		fmt.Printf("   %7.1f ms  %s\n", c.Now()*1000, fmt.Sprintf(format, args...))
	}
	roles := map[raft.StateType]string{raft.StateCandidate: "is a candidate", raft.StatePreCandidate: "asks whether it could win", raft.StateLeader: "is the LEADER"}
	quiet := false
	c = cluster.New(4, cluster.Config{
		Servers: 3, Tick: 0.010, HeartbeatTicks: 5, ElectionTicks: 10,
		Delay: func(int, int) float64 { return 0.001 }, Fsync: sim.Const(0.002), Inflight: 256,
		Change: func(id int, term uint64, role raft.StateType) {
			if r := roles[role]; r != "" {
				show("S%d %s, term %d", id, r, term)
			}
		},
		Sent: func(m *pb.Message) {
			if text := describe(m); text != "" && !quiet {
				show("S%d → S%d  %s", m.GetFrom(), m.GetTo(), text)
			}
		},
		Apply: func(id int, e *pb.Entry) {
			what := "an empty entry"
			if len(e.GetData()) > 0 {
				what = string(e.GetData())
			}
			show("S%d knows that index %d is committed, and applies it (%s)", id, e.GetIndex(), what)
		},
	})
	c.Run(0.170)
	fmt.Println()
	show("a client sends x=1 to the leader")
	c.Leader().Propose([]byte("x=1"))
	c.Run(0.240)
}

func describe(m *pb.Message) string {
	switch m.GetType() {
	case pb.MsgPreVote:
		return fmt.Sprintf("would you vote for me in term %d? My log ends with index %d, term %d", m.GetTerm(), m.GetIndex(), m.GetLogTerm())
	case pb.MsgVote:
		return fmt.Sprintf("vote for me in term %d. My log ends with index %d, term %d", m.GetTerm(), m.GetIndex(), m.GetLogTerm())
	case pb.MsgPreVoteResp, pb.MsgVoteResp:
		return map[bool]string{false: "yes", true: "no"}[m.GetReject()]
	case pb.MsgApp:
		s := fmt.Sprintf("append after index %d, term %d:", m.GetIndex(), m.GetLogTerm())
		for _, e := range m.GetEntries() {
			data := string(e.GetData())
			if data == "" {
				data = "empty"
			}
			s += fmt.Sprintf(" [index %d, term %d, %s]", e.GetIndex(), e.GetTerm(), data)
		}
		if len(m.GetEntries()) == 0 {
			s += " nothing"
		}
		return s + fmt.Sprintf(" (committed up to %d)", m.GetCommit())
	case pb.MsgAppResp:
		return fmt.Sprintf("I have everything up to index %d", m.GetIndex())
	}
	return ""
}

type timing struct {
	name     string
	servers  int
	tick     float64
	election int // ticks. The heartbeat takes one
	delay    float64
}

// outages: the leader crashes. How long until there is a new one that can confirm a write?
// And how often does the leader change although nothing has crashed?
func outages() {
	const runs, hours = 500, 2
	fmt.Printf("\n2. The leader crashes. Time until a new one has committed something, %d runs\n", runs)
	fmt.Println("   Last column: nobody crashes, but each server stands still every 5 minutes, for 0.3 s on average (exponential)")
	fmt.Printf("   %-46s %8s %8s %8s %11s %22s\n", "", "p50", "p99", "worst", "elections", "needless changes per h")
	for _, t := range []timing{
		{"etcd's defaults: timeout 1 to 1.9 s", 3, 0.100, 10, 0.0005},
		{"the same with five servers", 5, 0.100, 10, 0.0005},
		{"timeout 100 to 190 ms", 3, 0.010, 10, 0.0005},
		{"timeout 5 to 9.5 s", 3, 0.500, 10, 0.0005},
		{"one way 45 ms, timeout 1 to 1.9 s", 3, 0.100, 10, 0.045},
		{"one way 45 ms, timeout 100 to 190 ms", 3, 0.010, 10, 0.045},
	} {
		var times sim.Sample
		elections := 0
		for run := range runs {
			if ms, n := crash(t, uint64(run)); ms >= 0 {
				times.Add(ms)
				elections += n
			}
		}
		fmt.Printf("   %-46s %5.0f ms %5.0f ms %5.0f ms %11.2f %22.1f\n", t.name, times.Q(0.5), times.Q(0.99), times.Q(1), float64(elections)/float64(times.Len()), float64(changes(t, hours*3600))/hours)
	}
}

func (t timing) config(c **cluster.Cluster) cluster.Config {
	return cluster.Config{
		Servers: t.servers, Tick: t.tick, HeartbeatTicks: 1, ElectionTicks: t.election, Inflight: 256, Fsync: sim.Const(0.001),
		Delay: func(int, int) float64 { return t.delay * (0.8 + 0.4*(*c).Rand.Float64()) },
	}
}

func crash(t timing, seed uint64) (ms float64, elections int) {
	var c *cluster.Cluster
	crashed, ready := false, -1.0
	terms := map[uint64]bool{}
	cfg := t.config(&c)
	cfg.Change = func(_ int, term uint64, role raft.StateType) {
		if crashed && role == raft.StateCandidate {
			terms[term] = true
		}
	}
	cfg.Apply = func(id int, _ *pb.Entry) {
		if crashed && ready < 0 && c.Server(id).IsLeader() {
			ready = c.Now()
		}
	}
	c = cluster.New(seed, cfg)
	step := t.tick * float64(t.election)
	at := 0.0
	for c.Leader() == nil && at < 1000*step {
		at += step
		c.Run(at)
	}
	at += step * (1 + c.Rand.Float64())
	c.Run(at)
	l := c.Leader()
	if l == nil {
		return -1, 0
	}
	l.Crash()
	crashed = true
	for end := at; ready < 0 && end < at+1000*step; end += step / 10 {
		c.Run(end)
	}
	return (ready - at) * 1000, len(terms)
}

func changes(t timing, seconds float64) (n int) {
	var c *cluster.Cluster
	leader := 0
	cfg := t.config(&c)
	cfg.Change = func(id int, _ uint64, role raft.StateType) {
		if role == raft.StateLeader && id != leader {
			leader = id
			n++
		}
	}
	c = cluster.New(1, cfg)
	for id := 1; id <= t.servers; id++ {
		c.Arrivals(func(float64) float64 { return 1.0 / 300 }, func() { c.Server(id).Pause(c.Rand.ExpFloat64() * 0.3) })
	}
	c.Run(seconds)
	return n - 1 // the first one was necessary
}

// writes: a number of clients, each of which sends its next write after the last one.
func writes() {
	fmt.Println("\n3. Latency and throughput of writes. One way 0.25 ms, disk 1 ms on average (exponential)")
	fmt.Printf("   %-44s %8s %10s %9s %9s %18s\n", "", "clients", "writes/s", "p50", "p99", "writes per fsync")
	for _, t := range []struct {
		name    string
		servers int
		far     int // followers that are 50 ms away
		oneway  float64
		clients int
	}{
		{"three servers", 3, 0, 0.00025, 1},
		{"three servers", 3, 0, 0.00025, 10},
		{"three servers", 3, 0, 0.00025, 100},
		{"three servers", 3, 0, 0.00025, 1000},
		{"five servers", 5, 0, 0.00025, 100},
		{"three servers, one follower is 50 ms away", 3, 1, 0.00025, 100},
		{"three servers, both followers 50 ms away", 3, 2, 0.00025, 1},
		{"three servers, both followers 50 ms away", 3, 2, 0.00025, 100},
	} {
		var c *cluster.Cluster
		var latency sim.Sample
		started := make([]float64, t.clients)
		const warm, end = 2.0, 5.0
		send := func(client int) {
			started[client] = c.Now()
			c.Leader().Propose([]byte{byte(client), byte(client >> 8), 1})
		}
		leader := 0
		c = cluster.New(1, cluster.Config{
			Servers: t.servers, Tick: 0.1, HeartbeatTicks: 1, ElectionTicks: 10, Inflight: 256, Fsync: sim.Exp(0.001),
			Delay: func(from, to int) float64 {
				follower := from + to - leader // the other end
				if from != leader && to != leader || t.far == 0 || t.far == 1 && follower != leader%t.servers+1 {
					return t.oneway
				}
				return 0.050
			},
			Apply: func(id int, e *pb.Entry) {
				if len(e.GetData()) != 3 || id != leader {
					return
				}
				client := int(e.GetData()[0]) | int(e.GetData()[1])<<8
				if c.Now() > warm {
					latency.Add((c.Now() - started[client]) * 1000)
				}
				c.After(0, func() { send(client) })
			},
		})
		for at := 0.5; c.Leader() == nil; at += 0.5 {
			c.Run(at)
		}
		leader = c.Leader().ID
		for i := range t.clients {
			send(i)
		}
		c.Run(warm)
		before := c.Fsyncs
		c.Run(end)
		perSecond := float64(latency.Len()) / (end - warm)
		fsyncs := float64(c.Fsyncs-before) / float64(t.servers) / (end - warm)
		fmt.Printf("   %-44s %8d %10.0f %6.1f ms %6.1f ms %18.1f\n", t.name, t.clients, perSecond, latency.Q(0.5), latency.Q(0.99), perSecond/fsyncs)
	}
}
