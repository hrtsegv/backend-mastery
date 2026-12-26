// Command disclab asks two questions about service discovery. How many bytes does a deployment
// cost? And what should a client believe if the list it gets looks strange?
//
//	go run ./20-system-design/disclab    # 2 s
package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
)

// ---- 1. bytes

func bytes() {
	const (
		instances = 5000
		record    = 300 // bytes per instance: address, port, zone, version, state
		watchers  = 3000
		seconds   = 1800 // the deployment replaces everything in half an hour
	)
	fmt.Printf("1. All %s instances of a service are replaced in %d minutes. %s machines have the list.\n",
		group(instances), seconds/60, group(watchers))
	fmt.Printf("   %-34s %12s %12s %14s\n", "what's sent", "per change", "in total", "on average")
	for _, w := range []struct {
		name     string
		messages float64 // per watcher
		size     float64 // bytes
	}{
		{"the whole list, for each change", instances, instances * record},
		{"the whole list, once per second", seconds, instances * record},
		{"its slice of 100, for each change", instances, 100 * record},
		{"only the difference", instances, record},
		{"only what this machine needs: 50", instances * 50.0 / instances, record},
	} {
		total := w.messages * w.size * watchers
		fmt.Printf("   %-34s %12s %12s %11s/s\n", w.name, size(w.size*watchers), size(total), bits(total*8/seconds))
	}
}

func size(b float64) string {
	for _, u := range []struct {
		n    string
		unit float64
	}{{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"KB", 1e3}} {
		if b >= u.unit {
			return fmt.Sprintf("%.3g %s", b/u.unit, u.n)
		}
	}
	return fmt.Sprintf("%.0f B", b)
}

func bits(b float64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.3g Gbit", b/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.3g Mbit", b/1e6)
	}
	return fmt.Sprintf("%.3g Kbit", b/1e3)
}

// ---- 2. what to believe?

const (
	size0     = 100 // instances
	clients   = 200
	perClient = 5  // requests per second and client
	capacity  = 20 // requests per second that an instance can answer; on average it gets 10
	span      = 600
	beat      = 10 // seconds between two heartbeats
	ttl       = 30 // the registry forgets an instance after this time
)

type address int

type instance struct {
	at      address
	started int
	alive   bool
	answers bool
	cut     bool // its heartbeats don't reach the registry
}

type world struct {
	r          *rand.Rand
	instances  []*instance
	at         map[address]*instance
	freed      map[address]int  // when an address was given back
	taken      map[address]bool // it belongs to another service now
	nextAddr   address
	registryUp bool
	registry   map[address]int // address -> last heartbeat
}

func (w *world) add(now int) {
	i := &instance{at: w.nextAddr, started: now, alive: true, answers: true}
	w.nextAddr++
	w.instances = append(w.instances, i)
	w.at[i.at] = i
	if w.registryUp {
		w.registry[i.at] = now
	}
}

// stop ends an instance. With a goodbye, the registry knows at once.
func (w *world) stop(i *instance, now int, goodbye bool) {
	i.alive, i.answers = false, false
	w.freed[i.at] = now
	if goodbye && w.registryUp {
		delete(w.registry, i.at)
	}
}

func (w *world) replace(k, now int) {
	w.add(now)
	w.stop(w.instances[k], now, true)
}

type event struct {
	name string
	do   func(w *world, now int) // called every second
}

var events = []event{
	{"nothing happens", func(*world, int) {}},
	{"one instance dies", func(w *world, now int) {
		if now == 60 {
			w.stop(w.instances[7], now, false)
		}
	}},
	{"one hangs, its heartbeat goes on", func(w *world, now int) {
		if now == 60 {
			w.instances[7].answers = false
		}
	}},
	{"registry away for 5 min", func(w *world, now int) {
		w.registryUp = now < 60 || now >= 360
	}},
	{"... and 30 instances replaced", func(w *world, now int) {
		w.registryUp = now < 60 || now >= 360
		if now >= 90 && now < 240 && now%5 == 0 {
			w.replace((now-90)/5, now)
		}
	}},
	{"registry comes back empty", func(w *world, now int) {
		if now == 60 {
			clear(w.registry)
		}
	}},
	{"2/3 of heartbeats lost, 5 min", func(w *world, now int) {
		for k, i := range w.instances {
			i.cut = k%3 != 0 && now >= 60 && now < 360
		}
	}},
	{"a third really dies", func(w *world, now int) {
		if now == 60 {
			for k, i := range w.instances {
				if k%3 == 0 {
					w.stop(i, now, false)
				}
			}
		}
	}},
	{"all replaced within 200 s", func(w *world, now int) {
		if now >= 60 && now < 260 && now%2 == 0 {
			w.replace((now-60)/2, now)
		}
	}},
}

// ---- the clients

type policy struct {
	name   string
	keep   bool // use the last list if there's no answer, or an empty one
	doubt  bool // don't believe a list that's 30% shorter than it was within the last 5 minutes
	look   bool // leave out what has failed twice, try once more elsewhere
	forget int  // without the registry, the list is worth nothing after so many seconds
}

var policies = []policy{
	{name: "believes", forget: 30},
	{name: "keeps", keep: true},
	{name: "doubts", keep: true, doubt: true},
	{name: "and looks", keep: true, doubt: true, look: true},
}

type client struct {
	list    []address
	fetched int
	sizes   [300]int        // how long the list was in the last 300 seconds
	bad     map[address]int // failures in a row
	out     map[address]int // left out until
}

func (c *client) learn(p policy, w *world, fresh []address, now int) {
	if !w.registryUp {
		if !p.keep && now-c.fetched > p.forget {
			c.list = nil
		}
		return
	}
	c.fetched = now
	if p.keep && len(fresh) == 0 {
		return
	}
	c.sizes[now%len(c.sizes)] = len(fresh)
	if p.doubt && len(fresh)*10 < slices.Max(c.sizes[:])*7 {
		// Take what's new, and keep what we had.
		both := slices.Clone(c.list)
		for _, a := range fresh {
			if !slices.Contains(both, a) {
				both = append(both, a)
			}
		}
		c.list = both
		return
	}
	c.list = fresh
}

func (c *client) choose(p policy, r *rand.Rand, now int, not address) (address, bool) {
	if len(c.list) == 0 {
		return 0, false
	}
	usable := c.list
	if p.look && len(c.out) > 0 {
		usable = usable[:0:0]
		for _, a := range c.list {
			if c.out[a] <= now {
				usable = append(usable, a)
			}
		}
		if len(usable)*2 < len(c.list) { // more than half: then it's probably me
			usable = c.list
		}
	}
	for range 5 {
		if a := usable[r.IntN(len(usable))]; a != not {
			return a, true
		}
	}
	return usable[0], true
}

type result struct{ failed, wrong int }

func run(e event, p policy) result {
	w := &world{r: rand.New(rand.NewPCG(20, 7)), at: map[address]*instance{}, freed: map[address]int{},
		taken: map[address]bool{}, registryUp: true, registry: map[address]int{}}
	for range size0 {
		w.add(0)
	}
	cs := make([]*client, clients)
	for i := range cs {
		cs[i] = &client{bad: map[address]int{}, out: map[address]int{}}
	}
	var res result
	for now := range span {
		e.do(w, now)
		// Every fifth free address goes to another service after a minute.
		for a, since := range w.freed {
			if now-since == 60 && a%5 == 0 {
				w.taken[a] = true
			}
		}
		if w.registryUp {
			for k, i := range w.instances {
				if i.alive && !i.cut && (now+k)%beat == 0 {
					w.registry[i.at] = now
				}
			}
			for a, last := range w.registry {
				if now-last > ttl {
					delete(w.registry, a)
				}
			}
		}
		var fresh []address
		for a := range w.registry {
			fresh = append(fresh, a)
		}
		slices.Sort(fresh)
		load := map[address]int{}
		for _, c := range cs {
			c.learn(p, w, fresh, now)
		}
		for n := range clients * perClient {
			c := cs[n%clients]
			ok := false
			last := address(-1)
			for try := 0; try < 2 && !ok; try++ {
				if try == 1 && !p.look {
					break
				}
				a, any := c.choose(p, w.r, now, last)
				if !any {
					break
				}
				last = a
				load[a]++
				i := w.at[a]
				ok = i.answers && load[a] <= capacity
				if w.taken[a] {
					res.wrong++ // it answers, but it's somebody else
				}
				if ok {
					c.bad[a] = 0
				} else if c.bad[a]++; c.bad[a] >= 2 {
					c.out[a], c.bad[a] = now+30, 0
				}
			}
			if !ok {
				res.failed++
			}
		}
	}
	return res
}

func believe() {
	results := make([][]result, len(events))
	var wg sync.WaitGroup
	for i := range events {
		results[i] = make([]result, len(policies))
		for k := range policies {
			wg.Go(func() { results[i][k] = run(events[i], policies[k]) })
		}
	}
	wg.Wait()
	fmt.Printf("\n2. %d instances, %d clients, 10 minutes, %s requests. How many fail?\n", size0, clients, group(clients*perClient*span))
	fmt.Printf("   %-34s", "the client ...")
	for _, p := range policies {
		fmt.Printf("%11s", p.name)
	}
	fmt.Println("\n   " + strings.Repeat("-", 78))
	for i, e := range events {
		fmt.Printf("   %-34s", e.name)
		for k := range policies {
			fmt.Printf("%11s", group(results[i][k].failed))
		}
		fmt.Println()
	}
	fmt.Println("\n   Requests that reached a machine of another service, because an address was used again:")
	for i, e := range events {
		sum := 0
		for k := range policies {
			sum += results[i][k].wrong
		}
		if sum == 0 {
			continue
		}
		fmt.Printf("   %-34s", e.name)
		for k := range policies {
			fmt.Printf("%11s", group(results[i][k].wrong))
		}
		fmt.Println()
	}
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func main() {
	bytes()
	believe()
}
