//go:build linux

package sluicereal

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
)

// Trouble is one kind of accident. It returns a function that ends it.
type Trouble struct {
	Name string
	do   func(c *Cluster, id int, r *rand.Rand) (end func())
}

// Troubles are all kinds that Chaos knows.
var Troubles = []Trouble{
	{"kill", func(c *Cluster, id int, r *rand.Rand) func() { c.Kill(id); return func() { c.Start(id) } }},
	{"power", func(c *Cluster, id int, r *rand.Rand) func() { c.Power(id); return func() { c.Start(id) } }},
	{"blackout", func(c *Cluster, id int, r *rand.Rand) func() { // all at once
		c.Power(c.all()...)
		return func() {
			for _, i := range r.Perm(c.Brokers) {
				c.Start(i + 1)
				time.Sleep(time.Duration(r.IntN(300)) * time.Millisecond)
			}
		}
	}},
	{"stop", func(c *Cluster, id int, r *rand.Rand) func() { c.Stop(id); return func() { c.Continue(id) } }},
	{"cut", func(c *Cluster, id int, r *rand.Rand) func() {
		if r.IntN(2) == 0 {
			c.Isolate(id)
			return c.Heal
		}
		for _, other := range c.all() { // it hears the others, but they don't hear it
			if other != id {
				c.Cut(id, other)
			}
		}
		return c.Heal
	}},
	{"slow disk", func(c *Cluster, id int, r *rand.Rand) func() {
		c.Disk(id, "slow 300ms")
		return func() { c.Disk(id, "") }
	}},
	{"kill, power", func(c *Cluster, id int, r *rand.Rand) func() { // what it read from the page cache wasn't on the disk
		c.Kill(id)
		c.Start(id)
		time.Sleep(time.Duration(100+r.IntN(300)) * time.Millisecond)
		c.Power(id)
		return func() { c.Start(id) }
	}},
	{"bad disk, power", func(c *Cluster, id int, r *rand.Rand) func() {
		c.Disk(id, "fail")
		time.Sleep(time.Duration(100+r.IntN(300)) * time.Millisecond)
		c.Power(id)
		c.Disk(id, "")
		return func() { c.Start(id) }
	}},
	{"bad disk", func(c *Cluster, id int, r *rand.Rand) func() { c.Disk(id, "fail"); return func() {} }},
}

func (c *Cluster) all() (ids []int) {
	for i := 1; i <= c.Brokers; i++ {
		ids = append(ids, i)
	}
	return ids
}

// Chaos makes trouble for so long, one accident after the other. Mostly, it hits a broker that leads
// something. A broker that has ended by itself is started again, as a supervisor would. Then
// everything is repaired, and the history is compared with what the brokers still have.
type Chaos struct {
	Troubles []string // names. Empty: all
	For      time.Duration
	Seed     uint64
	Lie      bool                             // all disks say that everything is safe, and do nothing
	Print    func(format string, args ...any) // may be nil
}

// Make runs the load with trouble and returns what was wrong in the end.
func (ch Chaos) Make(c *Cluster, l Load) (Report, error) {
	r := rand.New(rand.NewPCG(ch.Seed, 9))
	begin := time.Now()
	say := func(format string, args ...any) {
		if ch.Print != nil {
			ch.Print("%7.3f s  %s", time.Since(begin).Seconds(), fmt.Sprintf(format, args...))
		}
	}
	var kinds []Trouble
	for _, t := range Troubles {
		if len(ch.Troubles) == 0 || slices.Contains(ch.Troubles, t.Name) {
			kinds = append(kinds, t)
		}
	}
	if len(kinds) == 0 {
		return Report{}, fmt.Errorf("there's no trouble called %s", strings.Join(ch.Troubles, " or "))
	}
	if ch.Lie {
		for _, id := range c.all() {
			c.Disk(id, "lie")
		}
	}
	var mu sync.Mutex // the supervisor doesn't start a broker that's down on purpose
	quiet := make(chan struct{})
	var ready error
	l.Check = true
	rep := c.Run(l, func() {
		go func() {
			for {
				select {
				case <-quiet:
					return
				case <-time.After(200 * time.Millisecond):
				}
				if mu.TryLock() {
					for _, id := range c.all() {
						if !c.Running(id) {
							say("B%d has ended by itself, and starts again: %s", id, lastLine(c.Log(id, 400)))
							c.Start(id)
						}
					}
					mu.Unlock()
				}
			}
		}()
		for end := time.Now().Add(ch.For); time.Now().Before(end); {
			id := 1 + r.IntN(c.Brokers)
			if d, err := c.Describe(id); err == nil && r.IntN(4) > 0 {
				if p := d.Partitions[r.IntN(len(d.Partitions))]; p.Leader != 0 {
					id = p.Leader
				}
			}
			t := kinds[r.IntN(len(kinds))]
			mu.Lock()
			say("%s: B%d", t.Name, id)
			stop := t.do(c, id, r)
			if r.IntN(3) == 0 { // so short that nobody notices it
				time.Sleep(time.Duration(r.IntN(200)) * time.Millisecond)
			} else {
				time.Sleep(time.Duration(300+r.IntN(2500)) * time.Millisecond)
			}
			stop()
			mu.Unlock()
			time.Sleep(time.Duration(r.IntN(1500)) * time.Millisecond)
		}
		say("everything is repaired")
		c.Heal()
		for _, id := range c.all() {
			c.Continue(id)
			c.Disk(id, "")
			c.Start(id)
		}
		ready = c.Ready(20 * time.Second)
	})
	close(quiet)
	if ready != nil {
		return rep, ready
	}
	records, err := rep.History.Audit(c, 60*time.Second)
	say("%d records are there", records)
	return rep, err
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
