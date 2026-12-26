// Command caplab replicates 100 keys in three regions, cuts one region off for a minute,
// and compares two answers to the same question: refuse, or answer with what is there?
// It also shows what the choice costs while nothing is broken. Virtual time.
//
//	go run ./11-distributed-foundations/caplab      # about 1 s, no server needed
package main

import (
	"fmt"
	"slices"

	"backend-mastery/labs/internal/sim"
)

const (
	keys     = 100
	rate     = 20.0 // operations per second in each region, half of them writes
	from, to = 60.0, 120.0
	end      = 180.0
	patience = 1.0
)

var (
	regions  = []string{"Frankfurt", "Virginia", "Singapore"}
	replicas = []int{0, 0, 1, 1, 2} // the region of each replica
	// Round trips in seconds. Assumed values of a realistic size.
	rtt = [3][3]float64{{0.001, 0.090, 0.160}, {0.090, 0.001, 0.220}, {0.160, 0.220, 0.001}}
)

type version struct {
	n    int // order of the writes, as an all-knowing observer sees it
	at   float64
	base int // the version that the writer had read before
}

type stats struct {
	ops, failed, reads, stale [3]int
	times                     [3]sim.Sample
	writes, lost              int
}

type cluster struct {
	s     *sim.Sim
	data  [5][keys]version
	done  [keys]int // newest confirmed write per key
	phase [3]*stats // before, during and after the fault
	log   []version // all writes, by n
}

func (c *cluster) cut(a, b int) bool {
	now := c.s.Now()
	return now >= from && now < to && (a == 2) != (b == 2)
}

// ask sends f to every replica and calls got for each answer.
func (c *cluster) ask(region int, f func(r int), got func(r int)) {
	for r, there := range replicas {
		half := rtt[region][there] / 2
		c.s.After(half, func() {
			if c.cut(region, there) {
				return
			}
			f(r)
			c.s.After(half, func() {
				if !c.cut(region, there) {
					got(r)
				}
			})
		})
	}
}

func (c *cluster) store(r, key int, v version) {
	if v.at > c.data[r][key].at { // the last write wins
		c.data[r][key] = v
	}
}

// create makes a new version that replaces base.
func (c *cluster) create(base int, after float64) version {
	v := version{len(c.log), max(c.s.Now(), after+1e-9), base}
	c.log = append(c.log, v)
	return v
}

// countLost follows each final value back through the versions that its writers had
// read. A write that is not on this way was replaced by someone who never saw it.
func (c *cluster) countLost() {
	seen := make([]bool, len(c.log))
	for key := range keys {
		final := version{}
		for r := range replicas {
			if c.data[r][key].at > final.at {
				final = c.data[r][key]
			}
		}
		for n := final.n; n > 0; n = c.log[n].base {
			seen[n] = true
		}
	}
	for n, v := range c.log[1:] {
		st := c.phase[0]
		if v.at >= from {
			st = c.phase[1]
		}
		if v.at >= to {
			st = c.phase[2]
		}
		st.writes++
		if !seen[n+1] {
			st.lost++
		}
	}
}

func (c *cluster) now() *stats {
	switch now := c.s.Now(); {
	case now < from:
		return c.phase[0]
	case now < to:
		return c.phase[1]
	}
	return c.phase[2]
}

// majority does what a register with atomic reads and writes needs: read the newest
// version from three of five replicas, then write (the new value, or the one just read)
// to three of five.
func (c *cluster) majority(region, key int, write bool) {
	st, start, should := c.now(), c.s.Now(), c.done[key]
	st.ops[region]++
	phase, answers, newest := 1, 0, version{}
	over := false
	c.s.After(patience, func() {
		if !over {
			over = true
			st.failed[region]++
		}
	})
	c.ask(region, func(int) {}, func(r int) {
		if over || phase != 1 {
			return
		}
		if v := c.data[r][key]; v.at > newest.at {
			newest = v
		}
		if answers++; answers < 3 {
			return
		}
		phase, answers = 2, 0
		v := newest
		if write {
			v = c.create(newest.n, newest.at)
		}
		c.ask(region, func(r int) { c.store(r, key, v) }, func(int) {
			if answers++; answers != 3 || over {
				return
			}
			over = true
			st.times[region].Add(c.s.Now() - start)
			if write {
				c.done[key] = max(c.done[key], v.n)
				return
			}
			st.reads[region]++
			if v.n < should {
				st.stale[region]++
			}
		})
	})
}

// local reads and writes in its own region and tells the others afterwards.
func (c *cluster) local(region, key int, write bool) {
	st := c.now()
	st.ops[region]++
	near := slices.Index(replicas, region)
	st.times[region].Add(rtt[region][region])
	current := c.data[near][key]
	if !write {
		st.reads[region]++
		if current.n < c.done[key] {
			st.stale[region]++
		}
		return
	}
	v := c.create(current.n, 0)
	c.store(near, key, v)
	c.done[key] = v.n
	for r, there := range replicas {
		if r != near {
			c.send(region, there, r, key, v)
		}
	}
}

// send repeats until the other region can be reached again.
func (c *cluster) send(region, there, r, key int, v version) {
	c.s.After(rtt[region][there]/2, func() {
		if c.cut(region, there) {
			c.s.After(0.5, func() { c.send(region, there, r, key, v) })
			return
		}
		c.store(r, key, v)
	})
}

func run(op func(c *cluster, region, key int, write bool)) *cluster {
	c := &cluster{s: sim.New(9), phase: [3]*stats{{}, {}, {}}, log: make([]version, 1)}
	for region := range regions {
		c.s.Arrivals(func(now float64) float64 {
			if now > end {
				return 0
			}
			return rate
		}, func() {
			op(c, region, c.s.Rand.IntN(keys), c.s.Rand.Float64() < 0.5)
		})
	}
	c.s.Run(end + 10)
	c.countLost()
	return c
}

func main() {
	fmt.Println("Two replicas in Frankfurt, two in Virginia, one in Singapore. Singapore is cut off from second 60 to 120")
	for _, m := range []struct {
		name string
		op   func(c *cluster, region, key int, write bool)
	}{{"Ask a majority (3 of 5), twice", (*cluster).majority}, {"Answer from the own region, tell the others later", (*cluster).local}} {
		c := run(m.op)
		fmt.Printf("\n%s\n", m.name)
		fmt.Printf("   %-12s %12s %12s %14s %14s %14s\n", "users in", "p50 before", "p99 before", "stale before", "failed during", "stale during")
		for i, name := range regions {
			b, d := c.phase[0], c.phase[1]
			stale := func(s *stats) string {
				if s.reads[i] < 20 {
					return "no reads"
				}
				return fmt.Sprintf("%.1f%%", 100*float64(s.stale[i])/float64(s.reads[i]))
			}
			fmt.Printf("   %-12s %9.0f ms %9.0f ms %14s %13.1f%% %14s\n", name, 1000*b.times[i].Q(0.5), 1000*b.times[i].Q(0.99),
				stale(b), 100*float64(d.failed[i])/float64(d.ops[i]), stale(d))
		}
		for i, when := range []string{"before", "during"} {
			p := c.phase[i]
			fmt.Printf("   writes %s the fault that were replaced by someone who had not seen them: %.1f%%\n", when, 100*float64(p.lost)/float64(p.writes))
		}
	}
}
