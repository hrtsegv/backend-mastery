// epochlab looks at every possible order of events in a very small cluster: three brokers, one
// partition, two or three records. Nothing is left to chance. If a rule of the replication
// protocol is missing, it prints the shortest story in which a confirmed record disappears.
package main

import (
	"flag"
	"fmt"
	"hash/maphash"
	"math/bits"
	"strings"
	"sync"
)

const (
	brokers  = 3
	maxLog   = 4
	versions = 7
)

// rules are the lines that can be missing.
type rules struct {
	sameEpoch     bool // a new leader doesn't get a new epoch
	neverCuts     bool // a follower keeps what the leader doesn't have
	cutsToHigh    bool // ... or cuts off everything that it doesn't know to be final
	majority      bool // two of three are enough for a confirmation
	shrinksToOne  bool // the list may consist of the leader alone
	unclean       bool // ... and if there's nobody else on it, anybody may lead
	addsUncounted bool // a copy that was proposed for the list doesn't count yet
	addsBehind    bool // it's proposed although it hasn't reached the current epoch
	oldProgress   bool // a leader still believes what it knew in an earlier epoch
	oldLife       bool // after a restart, it goes on leading in the same epoch
}

type record = uint8 // epoch<<4 | number

type broker struct {
	log   [maxLog]record // on its disk
	n     uint8
	high  uint8 // the high watermark, as far as it knows
	knows uint8 // the version of the metadata that it has heard of
	lead  bool
	fresh bool // has started again, and may not lead before the next epoch
	begin uint8
	at    [brokers]int8 // how far the others are. -1: they haven't said
	wish  uint8         // the list that it has asked for
}

// version is one decision of the controllers. They're assumed to work: that's what Raft is for.
type version struct {
	epoch, leader, list uint8
}

type proposal struct{ list, based uint8 } // based 0: none

type world struct {
	b                           [brokers]broker
	v                           [versions]version
	last                        uint8 // the newest version
	open                        proposal
	final                       [maxLog]record // what somebody was told
	in                          [maxLog]uint8  // ... and in which epoch
	writes, elections, restarts uint8
	proposals                   uint8
}

type step struct {
	from int32
	what string
}

func name(i int) string { return string(rune('A' + i)) }

func names(list uint8) string {
	var s []string
	for i := range brokers {
		if list>>i&1 == 1 {
			s = append(s, name(i))
		}
	}
	return "{" + strings.Join(s, ",") + "}"
}

func (b *broker) lastEpoch() uint8 {
	if b.n == 0 {
		return 0
	}
	return b.log[b.n-1] >> 4
}

// endOf returns the end of the last record with this epoch or an older one, and that epoch.
func (b *broker) endOf(epoch uint8) (end, known uint8) {
	for i := int(b.n); i > 0; i-- {
		if e := b.log[i-1] >> 4; e <= epoch {
			return uint8(i), e
		}
	}
	return 0, 0
}

func (b *broker) cut(n uint8) {
	for i := n; i < maxLog; i++ {
		b.log[i] = 0
	}
	b.n = min(b.n, n)
	b.high = min(b.high, n)
}

type limits struct{ writes, elections, restarts, proposals uint8 }

// explore visits all worlds that can be reached, the nearest ones first.
func explore(r rules, l limits, most int) (seen int, story []string, problem string) {
	start := world{}
	start.v[1] = version{epoch: 1, leader: 0, list: 0b011} // C has a copy, but it isn't on the list yet
	start.last = 1
	for i := range start.b {
		start.b[i].knows = 1
		start.b[i].at = [brokers]int8{-1, -1, -1}
	}
	start.b[0].lead = true
	seed := maphash.MakeSeed()
	index := map[uint64]struct{}{maphash.Comparable(seed, start): {}} // hashes need less memory
	queue := []world{start}
	steps := []step{{-1, ""}}
	for i := 0; i < len(queue); i++ {
		found := ""
		next := func(w world, bad string, format string, args ...any) {
			if found != "" {
				return
			}
			h := maphash.Comparable(seed, w)
			if _, ok := index[h]; ok && bad == "" {
				return
			}
			index[h] = struct{}{}
			queue = append(queue, w)
			steps = append(steps, step{int32(i), fmt.Sprintf(format, args...)})
			found = bad
		}
		moves(queue[i], r, l, next)
		if found != "" {
			for k := int32(len(steps) - 1); k > 0; k = steps[k].from {
				story = append([]string{steps[k].what}, story...)
			}
			return len(queue), story, found
		}
		if len(queue) > most {
			return len(queue), nil, "too many"
		}
	}
	return len(queue), nil, ""
}

func moves(w world, r rules, l limits, next func(world, string, string, ...any)) {
	now := w.v[w.last]
	for i := range brokers {
		me := w.b[i]
		if me.lead && w.writes < l.writes && me.n < maxLog {
			x := w
			x.writes++
			b := &x.b[i]
			b.log[b.n] = w.v[me.knows].epoch<<4 | x.writes
			b.n++
			next(x, "", "%s appends record %d in epoch %d", name(i), x.writes, w.v[me.knows].epoch)
		}
		if me.knows < w.last { // news from the controllers
			x := w
			bad := learn(&x, i, r)
			v := x.v[x.b[i].knows]
			next(x, bad, "%s hears: epoch %d, leader %s, list %s", name(i), v.epoch, name(int(v.leader)), names(v.list))
		}
		if leader := int(w.v[me.knows].leader); !me.lead && leader != i {
			x := w
			if what, bad := fetch(&x, i, leader, r); what != "" {
				next(x, bad, "%s", what)
			}
			x = w
			if at := &x.b[leader].at[i]; asks(&x, i, leader, r) == follows && *at != int8(me.n) {
				*at = int8(me.n)
				bad := raise(&x, leader, r)
				next(x, bad, "%s asks %s for everything from offset %d, but the answer gets lost", name(i), name(leader), me.n)
			}
		}
		if me.lead && w.open.based == 0 && me.wish == 0 && w.proposals < l.proposals {
			propose(w, i, r, next)
		}
		if w.restarts < l.restarts {
			x := w
			x.restarts++
			b := &x.b[i]
			b.high, b.lead, b.at, b.wish, b.begin = 0, false, [brokers]int8{-1, -1, -1}, 0, 0
			b.fresh = true
			if r.oldLife && w.v[me.knows].leader == uint8(i) {
				b.fresh, b.lead = false, true
			}
			next(x, "", "%s starts again. It still has its %d records", name(i), b.n)
		}
	}
	if w.open.based != 0 {
		x := w
		x.open = proposal{}
		if w.open.based == w.last && w.last < versions-1 {
			x.last++
			x.v[x.last] = version{now.epoch, now.leader, w.open.list}
			next(x, "", "the controllers decide: list %s", names(w.open.list))
		} else if w.last < versions-1 {
			next(x, "", "the controllers refuse the list %s, because it's outdated", names(w.open.list))
		}
	}
	if w.elections < l.elections && w.last < versions-1 {
		for i := range uint8(brokers) {
			x := w
			x.elections++
			if elect(&x, i, r) {
				v := x.v[x.last]
				next(x, "", "the controllers take %s for dead: epoch %d, leader %s, list %s",
					name(int(now.leader)), v.epoch, name(int(v.leader)), names(v.list))
			}
		}
	}
}

// elect replaces the leader by another one from the list. The same one may only follow itself if it
// has started again.
func elect(w *world, to uint8, r rules) bool {
	v := w.v[w.last]
	old := v.leader
	if to == old && !w.b[old].fresh {
		return false
	}
	if v.list>>to&1 == 0 {
		if !r.unclean || v.list != 1<<old {
			return false
		}
		v.list = 1 << to
	}
	least := 2
	if r.shrinksToOne {
		least = 1
	}
	if to != old && bits.OnesCount8(v.list) > least {
		v.list &^= 1 << old
	}
	v.leader = to
	if !r.sameEpoch {
		v.epoch++
	}
	w.last++
	w.v[w.last] = v
	return true
}

// learn is what a broker does when it hears of the next version.
func learn(w *world, i int, r rules) string {
	b := &w.b[i]
	was := w.v[b.knows]
	b.knows++
	now := w.v[b.knows]
	b.wish = 0
	if now.epoch == was.epoch && now.leader == was.leader {
		return ""
	}
	wasLead := b.lead
	b.lead, b.fresh = now.leader == uint8(i), false
	if !b.lead {
		if r.cutsToHigh && !wasLead {
			b.cut(b.high)
		}
		return ""
	}
	if !r.oldProgress {
		b.at = [brokers]int8{-1, -1, -1}
	}
	b.begin = b.n
	// Old news may arrive late. Then this broker leads an epoch that nobody follows any more, and it
	// doesn't have to know what was confirmed in a later one.
	for o, x := range w.final {
		if x != 0 && w.in[o] <= now.epoch && (o >= int(b.n) || b.log[o] != x) {
			return fmt.Sprintf("%s leads now, and it doesn't have record %d at offset %d. This record was confirmed", name(i), x&15, o)
		}
	}
	return raise(w, i, r)
}

type relation int

const (
	refused relation = iota // different epochs
	differs                 // the follower has something that the leader doesn't have
	follows
)

// asks compares the end of a follower's log with that of the leader.
func asks(w *world, f, l int, r rules) relation {
	a, b := &w.b[f], &w.b[l]
	if !b.lead || w.v[a.knows].epoch != w.v[b.knows].epoch {
		return refused
	}
	end, known := b.endOf(a.lastEpoch())
	if !r.neverCuts && (a.n > end || known != a.lastEpoch()) {
		return differs
	}
	return follows
}

// fetch is a question of a follower and the answer, in one step.
func fetch(w *world, f, l int, r rules) (what, bad string) {
	a, b := &w.b[f], &w.b[l]
	switch asks(w, f, l, r) {
	case refused:
		return "", ""
	case differs:
		end, known := b.endOf(a.lastEpoch())
		mine, _ := a.endOf(known)
		to := min(end, mine)
		a.cut(to)
		return fmt.Sprintf("%s asks %s, and cuts off everything from offset %d", name(f), name(l), to), ""
	}
	b.at[f] = int8(a.n)
	bad = raise(w, l, r)
	had := a.n
	for o := a.n; o < b.n; o++ {
		a.log[o] = b.log[o]
	}
	a.n = max(a.n, b.n)
	a.high = max(a.high, min(b.high, a.n))
	return fmt.Sprintf("%s asks %s for everything from offset %d and gets %d records. Final for %s: %d",
		name(f), name(l), had, a.n-had, name(l), b.high), bad
}

// raise moves the high watermark, and remembers what is confirmed by that.
func raise(w *world, i int, r rules) string {
	b := &w.b[i]
	list := w.v[b.knows].list
	if !r.addsUncounted {
		list |= b.wish
	}
	if !r.shrinksToOne && bits.OnesCount8(list) < 2 {
		return ""
	}
	high := int(b.n)
	if r.majority {
		best := 0
		for x := range brokers {
			if x != i {
				best = max(best, int(b.at[x]))
			}
		}
		high = min(high, best)
	} else {
		for x := range brokers {
			if x != i && list>>x&1 == 1 {
				high = min(high, int(b.at[x]))
			}
		}
	}
	for ; int(b.high) < high; b.high++ {
		x := b.log[b.high]
		was := w.final[b.high]
		if was != 0 && was != x {
			return fmt.Sprintf("%s confirms record %d at offset %d. Record %d was confirmed there before", name(i), x&15, b.high, was&15)
		}
		if was == 0 {
			w.final[b.high], w.in[b.high] = x, w.v[b.knows].epoch
		}
	}
	return ""
}

// propose lets a leader ask for another list.
func propose(w world, i int, r rules, next func(world, string, string, ...any)) {
	me := w.b[i]
	list := w.v[me.knows].list
	for f := range brokers {
		if f == i {
			continue
		}
		x := w
		x.proposals++
		switch on := list>>f&1 == 1; {
		case !on && me.at[f] >= int8(me.high) && (me.at[f] >= int8(me.begin) || r.addsBehind) && me.at[f] >= 0:
			x.open = proposal{list | 1<<f, me.knows}
			x.b[i].wish = x.open.list
			next(x, "", "%s asks the controllers to add %s to the list", name(i), name(f))
		case on && (bits.OnesCount8(list) > 2 || r.shrinksToOne):
			x.open = proposal{list &^ (1 << f), me.knows}
			x.b[i].wish = x.open.list
			next(x, "", "%s asks the controllers to take %s off the list", name(i), name(f))
		}
	}
}

func main() {
	show := flag.String("show", "a leader believes what it knew in an old epoch", "print the story of this rule")
	flag.Parse()
	cases := []struct {
		name    string
		r       rules
		worlds  int
		story   []string
		problem string
	}{
		{name: "all rules"},
		{name: "a new leader without a new epoch", r: rules{sameEpoch: true}},
		{name: "a follower never cuts anything off", r: rules{neverCuts: true}},
		{name: "a follower cuts off what it doesn't know to be final", r: rules{cutsToHigh: true}},
		{name: "a majority confirms, and anybody on the list leads", r: rules{majority: true}},
		{name: "the list shrinks to one, and then anybody leads", r: rules{shrinksToOne: true, unclean: true}},
		{name: "a proposed copy doesn't count yet", r: rules{addsUncounted: true}},
		{name: "a copy is proposed before it reaches the epoch", r: rules{addsBehind: true}},
		{name: "a leader believes what it knew in an old epoch", r: rules{oldProgress: true}},
		{name: "a restart doesn't end the epoch", r: rules{oldLife: true}},
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4) // each one may need a gigabyte
	for i := range cases {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			c := &cases[i]
			c.worlds, c.story, c.problem = explore(c.r, limits{writes: 2, elections: 3, restarts: 1, proposals: 1}, 30_000_000)
		})
	}
	wg.Wait()
	fmt.Println("three brokers, one partition, two records, three new leaders, one restart: all orders")
	fmt.Printf("%-54s %10s  %s\n", "", "worlds", "shortest story")
	for _, c := range cases {
		steps := "none"
		if c.problem != "" {
			steps = fmt.Sprintf("%d steps", len(c.story))
		}
		fmt.Printf("%-54s %10d  %s\n", c.name, c.worlds, steps)
	}
	for _, c := range cases {
		if c.name == *show && c.problem != "" {
			fmt.Printf("\n%s:\n", c.name)
			for i, s := range c.story {
				fmt.Printf("%3d. %s\n", i+1, s)
			}
			fmt.Printf("  => %s\n", c.problem)
		}
	}
}
