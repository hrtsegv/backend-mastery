// Command swimlab simulates the membership protocol SWIM with one server that is slow and
// not dead, and measures what each part of the protocol costs and saves. Virtual time.
//
//	go run ./11-distributed-foundations/swimlab      # about 20 s, no server needed
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	period  = 1.0 // each server checks one other server per period
	direct  = 0.5 // it waits this long for the answer before it asks others for help
	helpers = 3
	latency = 0.001
)

type status int8

const (
	alive status = iota
	suspect
	dead
)

// An update is a rumor: "server who is in this state, in its n-th life".
type update struct {
	who   int
	state status
	life  int
}

// newer says whether an update replaces what is known. Within one life, bad news wins.
// Only the server itself can begin a new life, and it does so to contradict a rumor.
func (u update) newer(old update) bool {
	return u.life > old.life || u.life == old.life && u.state > old.state
}

type options struct {
	name                    string
	indirect, doubt, modest bool
}

type member struct {
	id      int
	view    []update
	rumors  []rumor
	order   []int // whom to check next
	health  int   // 0: fine. Higher: I miss answers myself, so I should be careful
	blocked func(now float64) (until float64)
	crashed bool
}

// A rumor is the newest update about a server, which still has to be passed on.
type rumor struct{ who, left int }

type network struct {
	s       *sim.Sim
	o       options
	m       []*member
	copies  int // how often each server passes on a rumor
	started float64
	// results
	wrong    int // healthy servers declared dead, by anybody, each new life once
	slowDead int
	said     map[update]bool
	messages int
	first    float64 // when somebody declared the crashed server dead
	knows    int
	all      float64
	crashed  int
	slow     int
}

// timer runs f on server m after a delay. If the server stands still at that time, f runs
// as soon as it wakes up. Messages come after all timers: when a real process wakes up,
// its deadlines have passed, while the answers are still waiting in the socket.
func (n *network) timer(m *member, delay float64, f func()) { n.at(m, delay, 0, f) }

func (n *network) at(m *member, delay, backlog float64, f func()) {
	n.s.After(delay, func() {
		if m.crashed {
			return
		}
		if m.blocked != nil {
			if until := m.blocked(n.s.Now()); until > n.s.Now() {
				n.s.After(until-n.s.Now()+backlog, func() {
					if !m.crashed {
						f()
					}
				})
				return
			}
		}
		f()
	})
}

// send delivers a message together with a few rumors.
func (n *network) send(from, to *member, f func()) {
	n.messages++
	var batch []update
	for range min(6, len(from.rumors)) {
		next := from.rumors[0]
		from.rumors = from.rumors[1:]
		batch = append(batch, from.view[next.who])
		if next.left > 1 {
			from.rumors = append(from.rumors, rumor{next.who, next.left - 1})
		}
	}
	n.at(to, latency, 0.001, func() {
		for _, u := range batch {
			n.learn(to, u)
		}
		f()
	})
}

// spread puts an update at the end of the list of rumors, in place of an older one.
func (n *network) spread(m *member, who int) {
	m.rumors = append(slices.DeleteFunc(m.rumors, func(x rumor) bool { return x.who == who }), rumor{who, n.copies})
}

func (n *network) learn(m *member, u update) {
	if !u.newer(m.view[u.who]) {
		return
	}
	if u.who == m.id {
		if u.state != alive { // a rumor about myself: contradict it
			m.view[m.id] = update{m.id, alive, u.life + 1}
			n.spread(m, m.id)
			if n.o.modest {
				m.health = min(m.health+1, 8)
			}
		}
		return
	}
	m.view[u.who] = u
	n.spread(m, u.who)
	switch {
	case u.state == suspect:
		wait := 4 * math.Log10(float64(len(n.m))) * period
		if n.o.modest {
			wait *= float64(1 + m.health)
		}
		n.timer(m, wait, func() {
			if m.view[u.who] == u { // nobody has contradicted
				n.learn(m, update{u.who, dead, u.life})
			}
		})
	case u.state == dead && u.who == n.crashed && n.started > 0:
		if n.first == 0 {
			n.first = n.s.Now() - n.started
		}
		if n.knows++; n.knows == len(n.m)-1 {
			n.all = n.s.Now() - n.started
		}
	case u.state == dead && !n.said[u]:
		n.said[u] = true
		if u.who == n.slow {
			n.slowDead++
		} else {
			n.wrong++
		}
	}
}

func (n *network) check(m *member) {
	scale := 1.0
	if n.o.modest {
		scale = float64(1 + m.health)
	}
	n.timer(m, period*scale, func() { n.check(m) })
	var target *member
	for range 2 * len(n.m) {
		if len(m.order) == 0 {
			m.order = n.s.Rand.Perm(len(n.m))
		}
		who := m.order[0]
		m.order = m.order[1:]
		if who != m.id && m.view[who].state != dead {
			target = n.m[who]
			break
		}
	}
	if target == nil {
		return
	}
	answered := false
	yes := func() {
		if !answered {
			answered = true
			m.health = max(0, m.health-1)
		}
	}
	n.send(m, target, func() { n.send(target, m, yes) })
	n.timer(m, direct*scale, func() {
		if answered || !n.o.indirect {
			return
		}
		asked := 0
		for _, i := range n.s.Rand.Perm(len(n.m)) {
			h := n.m[i]
			if h == m || h == target || m.view[i].state == dead {
				continue
			}
			n.send(m, h, func() {
				n.send(h, target, func() { n.send(target, h, func() { n.send(h, m, yes) }) })
			})
			if asked++; asked == helpers {
				break
			}
		}
	})
	n.timer(m, 0.95*period*scale, func() {
		if answered {
			return
		}
		if n.o.modest {
			m.health = min(m.health+1, 8)
		}
		next := update{target.id, dead, m.view[target.id].life}
		if n.o.doubt {
			next.state = suspect
		}
		n.learn(m, next)
	})
}

type result struct {
	wrong, slowDead, perServer, first, all float64
}

// starving returns the state of a server that gets the CPU only for moments: it stands
// still for 1 to 3 s, works for up to 20 ms, stands still again, and so on.
func starving(r *rand.Rand, end float64) func(now float64) float64 {
	var from, to []float64
	for t := 10.0; t < end; {
		from = append(from, t)
		t += 1 + 2*r.Float64()
		to = append(to, t)
		t += 0.020 * r.Float64()
	}
	return func(now float64) float64 {
		i := sort.SearchFloat64s(from, now) // the first pause that begins at now or later
		if i > 0 && now < to[i-1] {
			return to[i-1]
		}
		return now
	}
}

// run simulates one cluster, in which server 1 may be starving and server 0 may crash.
func run(size int, o options, slow, crash bool, seed uint64, seconds float64) result {
	n := &network{s: sim.New(seed), o: o, crashed: -1, slow: -1, said: map[update]bool{}}
	n.copies = int(math.Ceil(4 * math.Log10(float64(size)+1)))
	for i := range size {
		m := &member{id: i, view: make([]update, size)}
		for k := range m.view {
			m.view[k].who = k
		}
		n.m = append(n.m, m)
	}
	if slow {
		n.slow = 1
		n.m[1].blocked = starving(rand.New(rand.NewPCG(seed, 77)), seconds)
	}
	for _, m := range n.m {
		n.s.After(n.s.Rand.Float64()*period, func() { n.check(m) })
	}
	if crash {
		n.s.After(20+n.s.Rand.Float64(), func() {
			n.crashed, n.started = 0, n.s.Now()
			n.m[0].crashed = true
		})
	}
	n.s.Run(seconds)
	return result{float64(n.wrong), float64(n.slowDead), float64(n.messages) / float64(size) / seconds, n.first, n.all}
}

// average runs several clusters at the same time.
func average(runs int, f func(seed uint64) result) result {
	out, wg := make([]result, runs), sync.WaitGroup{}
	for i := range runs {
		wg.Go(func() { out[i] = f(uint64(i + 1)) })
	}
	wg.Wait()
	sum := result{}
	for _, r := range out {
		sum.wrong += r.wrong
		sum.slowDead += r.slowDead
		sum.perServer += r.perServer
		sum.first += r.first
		sum.all += r.all
	}
	k := float64(runs)
	return result{sum.wrong / k, sum.slowDead / k, sum.perServer / k, sum.first / k, sum.all / k}
}

func main() {
	full := options{"", true, true, false}
	fmt.Println("1. One server crashes (average of 16 runs)")
	fmt.Printf("   %-10s %28s %26s %20s %18s\n", "servers", "messages/s, all with all", "messages/s per server,", "first \"it is dead\"", "everybody knows")
	fmt.Printf("   %-10s %28s %26s %20s %18s\n", "", "(whole cluster)", "SWIM", "after", "after")
	for _, size := range []int{10, 100, 500} {
		r := average(16, func(seed uint64) result { return run(size, full, false, true, seed, 60) })
		fmt.Printf("   %-10d %28d %26.1f %18.1f s %16.1f s\n", size, size*(size-1), r.perServer, r.first, r.all)
	}

	fmt.Println("\n2. 100 servers, nobody is dead, but one gets the CPU only for moments. Ten minutes, average of 8 runs")
	fmt.Printf("   %-52s %22s %18s %20s\n", "", "healthy servers that", "the slow one was", "a real crash is")
	fmt.Printf("   %-52s %22s %18s %20s\n", "", "were declared dead", "declared dead", "known after")
	for _, o := range []options{
		{"no answer: dead", false, false, false},
		{"ask three others first", true, false, false},
		{"... then suspect, and wait for a contradiction", true, true, false},
		{"... and be careful if I miss answers myself", true, true, true},
	} {
		r := average(8, func(seed uint64) result { return run(100, o, true, false, seed, 600) })
		c := average(16, func(seed uint64) result { return run(100, o, false, true, seed, 60) })
		fmt.Printf("   %-52s %22.1f %18.1f %18.1f s\n", o.name, r.wrong, r.slowDead, c.first)
	}
}
