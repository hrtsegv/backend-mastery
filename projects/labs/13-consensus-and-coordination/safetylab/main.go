// Command safetylab removes one rule after the other from Raft and looks for the shortest
// sequence of events that then goes wrong. It also counts how often random tests would
// have found it, and tries everything with all rules in place.
//
//	go run ./13-consensus-and-coordination/safetylab      # 20 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
	"sync"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
	"backend-mastery/labs/13-consensus-and-coordination/internal/raftmodel"
)

func main() {
	variants := []struct {
		name string
		off  func(r *raftmodel.Rules)
	}{
		{"the vote isn't on the disk when the answer is sent", func(r *raftmodel.Rules) { r.ForgetVote = true }},
		{"an entry isn't on the disk when it is confirmed", func(r *raftmodel.Rules) { r.ForgetEntry = true }},
		{"servers vote for anybody", func(r *raftmodel.Rules) { r.NoLogCheck = true }},
		{"servers vote for the longer log", func(r *raftmodel.Rules) { r.LongestLog = true }},
		{"followers obey a leader of an older term", func(r *raftmodel.Rules) { r.AcceptOldLeaders = true }},
		{"followers don't compare the entry before", func(r *raftmodel.Rules) { r.NoPreviousCheck = true }},
		{"followers cut off what a message doesn't contain", func(r *raftmodel.Rules) { r.AlwaysTruncate = true }},
		{"followers commit up to the end of their own log", func(r *raftmodel.Rules) { r.CommitToEnd = true }},
		{"leaders commit entries of older terms by counting", func(r *raftmodel.Rules) { r.CommitOldTerms = true }},
	}
	const runs, steps = 100_000, 40
	fmt.Println("1. Three servers. One rule is missing: the shortest way into trouble, and how many of")
	fmt.Printf("   %d random runs with up to %d steps found it\n", runs, steps)
	fmt.Printf("   %-54s %14s %14s\n", "", "shortest way", "random runs")
	type found struct {
		r      raftmodel.Rules
		result explore.Result[raftmodel.State]
		hits   int
	}
	all := make([]found, len(variants))
	limit := make(chan struct{}, 4) // at most four searches at a time
	var wg sync.WaitGroup
	for i, v := range variants {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			f := &all[i]
			f.r = raftmodel.Rules{Servers: 3, Terms: 4, Log: 2}
			v.off(&f.r)
			f.result = explore.Search(f.r.Protocol(), 2_000_000)
			big := f.r
			big.Terms, big.Log = raftmodel.MaxTerm, raftmodel.MaxLog
			rnd := rand.New(rand.NewPCG(13, uint64(i)))
			for range runs {
				if big.Random(rnd, steps) {
					f.hits++
				}
			}
		})
	}
	wg.Wait()
	for i, f := range all {
		fmt.Printf("   %-54s %8d steps %14d\n", variants[i].name, len(f.result.Trace), f.hits)
	}
	for i, f := range all {
		fmt.Printf("\n   %s:\n", variants[i].name)
		f.result.Print("   ")
		fmt.Printf("       terms in the logs: %s\n", f.result.Last.Logs(f.r.Servers))
	}

	fmt.Println("\n2. All rules in place, all orders of events. Situations that differ only in the names of the servers count once")
	for _, r := range []raftmodel.Rules{{Servers: 3, Terms: 3, Log: 3}, {Servers: 3, Terms: 4, Log: 2}} {
		n, problem, full := explore.Check(r.Protocol(), r.Same, 4_000_000)
		if problem == "" {
			problem = "nothing goes wrong"
		}
		fmt.Printf("   up to %d terms, logs of up to %d entries: %8d situations, all visited: %v, %s\n", r.Terms, r.Log, n, full, problem)
	}
}
