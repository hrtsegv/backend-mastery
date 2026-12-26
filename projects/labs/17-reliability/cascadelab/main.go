// Cascadelab takes one of ten instances away and watches what the health checks, the retries and
// the restarts make of it. Everything is simulated, and the same on every computer.
//
//	go run ./17-reliability/cascadelab
package main

import (
	"flag"
	"fmt"
	"sync"

	"backend-mastery/labs/17-reliability/internal/fleet"
)

// Ten instances with 8 workers and 50 ms per request: 160 requests/s each, 1,600 together.
const capacity = 1600.

func base(load float64) fleet.Config {
	return fleet.Config{
		Load: func(float64) float64 { return load * capacity }, Start: 10, Workers: 8, Own: .05,
		Timeout: 1, Attempts: 1,
		Every: 5, Wait: 1, Fails: 2, Passes: 1, Kill: 6, Boot: 30, BootVary: 10,
		Die: 60, DieN: 1,
	}
}

type design struct {
	name string
	with func(*fleet.Config)
}

var seed = flag.Uint64("seed", 17, "another seed is another day with the same rules")

func main() {
	flag.Parse()
	designs := []design{
		{"as described", func(c *fleet.Config) {}},
		{"... clients try 3 times", func(c *fleet.Config) { c.Attempts = 3 }},
		{"3 attempts, at most 40 waiting per instance", func(c *fleet.Config) { c.Attempts, c.Queue = 3, 40 }},
		{"... and checks have a door of their own", func(c *fleet.Config) { c.Attempts, c.Queue, c.OwnDoor = 3, 40, true }},
		{"as described, but at most 20% may be out", func(c *fleet.Config) { c.MostOut, c.Kill = .2, 0 }},
	}
	loads := []float64{.6, .7, .8, .85, .9, .95}
	table := make([][]*fleet.Fleet, len(designs))
	var wg sync.WaitGroup
	for i, d := range designs {
		table[i] = make([]*fleet.Fleet, len(loads))
		for j, l := range loads {
			wg.Go(func() {
				c := base(l)
				d.with(&c)
				table[i][j] = fleet.Run(c, 900, *seed)
			})
		}
	}
	wg.Wait()

	fmt.Println("1. One of ten instances dies. How many users get an answer, 10 to 14 minutes later?")
	fmt.Printf("   %-46s", "normal load, in % of what ten can do")
	for _, l := range loads {
		fmt.Printf(" %6.0f%%", 100*l)
	}
	fmt.Println()
	for i, d := range designs {
		fmt.Printf("   %-46s", d.name)
		for j := range loads {
			fmt.Printf(" %6.0f%%", table[i][j].Good(660, 900))
		}
		fmt.Println()
	}

	show := func(f *fleet.Fleet, at []int) {
		fmt.Printf("   %6s %10s %10s %12s %12s %14s %9s\n", "second", "attempts", "answered", "in rotation", "running", "longest queue", "restarts")
		restarts := 0
		k := 0
		for s, v := range f.Log {
			restarts += v.Restarts
			if k < len(at) && s == at[k] {
				fmt.Printf("   %6d %8d/s %8d/s %12d %12d %12.1f s %9d\n", s, v.Sent, v.OK, v.In, v.Up, v.Wait, restarts)
				k++
			}
		}
	}
	fmt.Println("\n2. \"As described\", with a load of 95%, second by second")
	show(table[0][5], []int{50, 65, 80, 100, 120, 130, 140, 150, 160, 180, 240, 400, 899})

	fmt.Println("\n3. All ten are off, 70% load is waiting outside, and they start again (30 to 60 s each)")
	fmt.Printf("   %-58s %20s %10s\n", "", "answered after 15 min", "normal at")
	for _, d := range []design{
		{"each one gets requests as soon as it's ready", func(c *fleet.Config) {}},
		{"... with 3 attempts", func(c *fleet.Config) { c.Attempts = 3 }},
		{"wait until 8 are ready, then all together", func(c *fleet.Config) { c.Together = 8 }},
		{"at the edge: 10% for 2 min, then 10% more every 20 s", func(c *fleet.Config) {
			c.Admit = func(t float64) float64 { return min(1, max(.1, .1+(t-120)/200)) }
		}},
		{"short queues, checks with a door of their own", func(c *fleet.Config) { c.Queue, c.OwnDoor = 40, true }},
	} {
		c := base(.7)
		c.DieN, c.AllDown, c.BootVary = 0, true, 30
		d.with(&c)
		f := fleet.Run(c, 900, *seed+1)
		normal := "never"
		for s := len(f.Log) - 10; s >= 0; s -= 10 {
			if f.Good(s, s+10) < 98 {
				break
			}
			normal = fmt.Sprintf("%d s", s)
		}
		fmt.Printf("   %-58s %19.0f%% %10s\n", d.name, f.Good(840, 900), normal)
	}
}
