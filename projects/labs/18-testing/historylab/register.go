package main

import (
	"math"
	"math/rand/v2"

	"backend-mastery/labs/internal/sim"
)

// The system: three nodes, and every client talks to all of them (the algorithm of Attiya,
// Bar-Noy and Dolev, 1995). A write asks a majority for the highest version and stores the
// next one on a majority. A read asks a majority, and writes the newest value back to a
// majority before it returns it. That's linearizable, without any leader.

type bug int

const (
	none        bug = iota
	oneIsEnough     // a write is confirmed after the first node has stored it
	readOne         // a read believes the first answer
	noWriteBack     // a read returns the newest value without writing it back
	clock           // a write takes its version from the clock of the client
	forgets         // a node that restarts has lost its data
)

var bugNames = []string{"none", "oneIsEnough", "readOne", "noWriteBack", "clock", "forgets"}

// A plan contains everything that happens from the outside, as data. So parts of it can be
// left out later.
type plan struct {
	seed   uint64
	own    bool // every message has its own random numbers, and not the next of a common row
	events []event
}

// event is an operation of a client, or a fault.
type event struct {
	id    int
	at    float64 // ms
	kind  string  // write, read, cut, crash, slow
	node  int     // for faults
	until float64 // for faults
}

// op is one line of the history. A write without an answer has end = +Inf.
type op struct {
	id         int
	write      bool
	value      int // what was written or read. 0: nothing yet
	start, end float64
}

type stamp struct {
	n  float64
	id int
}

func (a stamp) less(b stamp) bool { return a.n < b.n || a.n == b.n && a.id < b.id }

type node struct {
	version     stamp
	value       int
	cut, down   int
	slow        int
	generations int
}

type cluster struct {
	*sim.Sim
	p       plan
	bug     bug
	nodes   [3]*node
	history []op
}

const patience = 400.0 // ms until a client gives up

func run(p plan, b bug) []op {
	c := &cluster{Sim: sim.New(p.seed), p: p, bug: b}
	for i := range c.nodes {
		c.nodes[i] = &node{}
	}
	for _, e := range p.events {
		c.After(e.at, func() { c.do(e) })
	}
	c.Run(1e6)
	return c.history
}

func (c *cluster) do(e event) {
	switch e.kind {
	case "write", "read":
		c.client(e)
		return
	}
	n := c.nodes[e.node]
	var state *int
	switch e.kind {
	case "cut":
		state = &n.cut
	case "crash":
		state = &n.down
		if c.bug == forgets {
			n.version, n.value = stamp{}, 0
		}
	case "slow":
		state = &n.slow
	}
	*state++
	c.After(e.until-e.at, func() { *state-- })
}

// send brings a request to a node and the answer back, if nothing gets in between.
func (c *cluster) send(id, phase, to int, serve func(*node) (stamp, int), answer func(stamp, int)) {
	rnd := c.Rand
	if c.p.own {
		rnd = rand.New(rand.NewPCG(c.p.seed, uint64(id*10+phase)*10+uint64(to)))
	}
	n := c.nodes[to]
	delay := func() float64 {
		d := 0.5 + rnd.ExpFloat64()*3
		if rnd.IntN(20) == 0 {
			d += rnd.Float64() * 60
		}
		if n.slow > 0 {
			d *= 15
		}
		return d
	}
	there, back := delay(), delay()
	c.After(there, func() {
		if n.cut+n.down > 0 {
			return
		}
		s, v := serve(n)
		c.After(back, func() {
			if n.cut == 0 {
				answer(s, v)
			}
		})
	})
}

func (c *cluster) client(e event) {
	o := op{id: e.id, write: e.kind == "write", value: e.id, start: c.Now(), end: math.Inf(1)}
	done := false
	finish := func(value int) {
		if !done {
			done = true
			o.value, o.end = value, c.Now()
			c.history = append(c.history, o)
		}
	}
	c.After(patience, func() {
		if !done {
			done = true
			if o.write { // it may have happened, or happen later
				c.history = append(c.history, o)
			}
		}
	})

	store := func(s stamp, v, need int) {
		acks := 0
		for i := range c.nodes {
			c.send(e.id, 2, i, func(n *node) (stamp, int) {
				if n.version.less(s) {
					n.version, n.value = s, v
				}
				return stamp{}, 0
			}, func(stamp, int) {
				if acks++; acks == need {
					finish(v)
				}
			})
		}
	}
	if o.write && c.bug == clock {
		skew := float64(e.id%5)*10 - 20 // ms, depending on the client
		store(stamp{c.Now() + skew, e.id}, e.id, 2)
		return
	}
	need := 2
	if !o.write && c.bug == readOne {
		need = 1
	}
	answers, newest, value := 0, stamp{}, 0
	for i := range c.nodes {
		c.send(e.id, 1, i, func(n *node) (stamp, int) { return n.version, n.value }, func(s stamp, v int) {
			if answers++; answers > need {
				return
			}
			if newest.less(s) {
				newest, value = s, v
			}
			if answers < need {
				return
			}
			switch {
			case o.write && c.bug == oneIsEnough:
				store(stamp{newest.n + 1, e.id}, e.id, 1)
			case o.write:
				store(stamp{newest.n + 1, e.id}, e.id, 2)
			case c.bug == noWriteBack || c.bug == readOne:
				finish(value)
			default:
				store(newest, value, 2)
			}
		})
	}
}
