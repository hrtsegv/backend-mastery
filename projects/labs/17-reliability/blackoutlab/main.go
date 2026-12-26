// SPOILER: this is the incident of the checkpoint. Solve it first.
//
// Blackoutlab simulates a service whose database is slow for 90 seconds, and which doesn't come
// back afterwards.
//
//	go run ./17-reliability/blackoutlab
package main

import (
	"flag"
	"fmt"
	"sync"

	"backend-mastery/labs/17-reliability/internal/fleet"
)

const (
	slowFrom = 120
	slowTo   = 210
	act      = 600 // somebody intervenes after eight minutes
	end      = 1500
)

func today() fleet.Config {
	return fleet.Config{
		Load: func(float64) float64 { return 1200 }, Start: 12, Workers: 20, Own: .02, Timeout: 1, Attempts: 3,
		DBSlots: 32, DBTime: .015, DBLimit: 400, Cold: 45, ColdAsk: 6,
		DBSlow: func(t float64) float64 {
			if t >= slowFrom && t < slowTo {
				return 6
			}
			return 1
		},
		Every: 5, Wait: 1, Fails: 2, Passes: 1, Kill: 3, Boot: 20, BootVary: 10,
		Scale: true, Target: .5, Max: 40,
	}
}

var seed = flag.Uint64("seed", 17, "another seed is another day with the same rules")

func main() {
	flag.Parse()
	type variant struct {
		name string
		with func(*fleet.Config)
	}
	admit := func(share float64, seconds float64) func(*fleet.Config) {
		return func(c *fleet.Config) {
			c.Admit = func(t float64) float64 {
				if t < act {
					return 1
				}
				if t < act+seconds {
					return share
				}
				return min(1, share+(t-act-seconds)/400) // then slowly more
			}
		}
	}
	variants := []variant{
		{"today", func(c *fleet.Config) {}},
		{"A: more instances (up to 80)", func(c *fleet.Config) { c.Max = 80 }},
		{"B: database accepts 1,000 connections", func(c *fleet.Config) { c.DBLimit = 1000 }},
		{"C: let in 20% for 3 min, then slowly more", admit(.2, 180)},
		{"D: let in 5% for 3 min, then slowly more", admit(.05, 180)},
		{"E: only half as many instances (6, no autoscaler)", func(c *fleet.Config) { c.Start, c.Scale = 6, false }},
		{"1: no retries", func(c *fleet.Config) { c.Attempts = 1 }},
		{"2: checks don't wait in the queue", func(c *fleet.Config) { c.OwnDoor = true }},
		{"3: at most 20 may wait per instance", func(c *fleet.Config) { c.Queue = 20 }},
		{"2 + 3", func(c *fleet.Config) { c.OwnDoor, c.Queue = true, 20 }},
		{"2, and at most 5 may wait", func(c *fleet.Config) { c.OwnDoor, c.Queue = true, 5 }},
		{"1 + 2, at most 5 may wait, no autoscaler", func(c *fleet.Config) { c.OwnDoor, c.Queue, c.Attempts, c.Scale = true, 5, 1, false }},
	}
	results := make([]*fleet.Fleet, len(variants))
	var wg sync.WaitGroup
	for i, v := range variants {
		wg.Go(func() {
			c := today()
			v.with(&c)
			results[i] = fleet.Run(c, end, *seed)
		})
	}
	wg.Wait()

	fmt.Printf("1. The database needs six times as long from second %d to %d\n", slowFrom, slowTo)
	fmt.Printf("   %6s %8s %9s %9s %8s %8s %8s %9s %11s %9s\n", "second", "users", "attempts", "answered", "wanted", "running", "in use", "db busy", "connections", "restarts")
	restarts := 0
	at := map[int]bool{100: true, 125: true, 135: true, 150: true, 180: true, 209: true, 230: true, 260: true, 300: true, 400: true, 599: true, 900: true, 1499: true}
	for s, v := range results[0].Log {
		restarts += v.Restarts
		if at[s] {
			fmt.Printf("   %6d %6d/s %7d/s %7d/s %8d %8d %8d %6d/32 %11d %9d\n", s, v.Users, v.Sent, v.OK, v.All, v.Up, v.In, v.DBBusy, v.Conn, restarts)
		}
	}
	fmt.Println("\n2. What helps?")
	fmt.Printf("   %-50s %17s %13s %12s\n", "", "during the fault", "5 min later", "at the end")
	for i, v := range variants {
		f := results[i]
		fmt.Printf("   %-50s %16.0f%% %12.0f%% %11.0f%%\n", v.name, f.Good(slowFrom+10, slowTo), f.Good(slowTo+280, slowTo+320), f.Good(end-60, end))
	}
}
