// Command chatlab plays 20,000 conversations on phones with a bad network, with four ways to put the
// messages in order. Then it counts what a chat with ten million people really sends.
//
//	go run ./20-system-design/chatlab    # 6 s
package main

import (
	"cmp"
	"container/heap"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"sync"
)

func main() {
	orders()
	packets()
}

// ---- 1. four ways to put messages in order

const (
	conversations = 20_000
	turns         = 40

	// Our assumptions, in seconds. A phone is connected for three minutes on average, and then it
	// isn't for fifteen seconds: a lift, a tunnel, a change from the wireless network at home.
	connected = 180.0
	away      = 15.0
	lost      = 0.003 // messages from the server that vanish although the phone is connected
)

type way int

const (
	asTheyCome way = iota
	phonesClock
	serversClock
	numbers
	ways
)

func (w way) String() string {
	return [...]string{"as they come in", "by the clock of the phone that sent it", "by the clock of the server", "by a number that the server gives"}[w]
}

type message struct {
	id, from   int
	written    float64 // by the clock of the sender's phone
	arrived    float64 // at the server
	number     int     // 1, 2, 3... in this conversation
	answers    int     // the message that the sender had just read, or -1
	sameSender int     // the one that this person had written directly before, or -1
}

type phone struct {
	clock  float64      // how wrong it is
	breaks [][2]float64 // when it's not connected
	shows  []int        // ids, in the order in which they came in
	has    map[int]bool
	newest float64 // the latest time (or number) of a message on this phone
}

func (p *phone) online(t float64) bool {
	for _, b := range p.breaks {
		if t >= b[0] && t < b[1] {
			return false
		}
	}
	return true
}

type event struct {
	at        float64
	kind      int // 0 somebody writes, 1 a message leaves a phone, 2 it's at the server, 3 at a phone, 4 a phone is back, 5 a phone asks for the newest number
	phone, id int
	try       int
}

type calendar []event

func (c calendar) Len() int           { return len(c) }
func (c calendar) Less(i, j int) bool { return c[i].at < c[j].at }
func (c calendar) Swap(i, j int)      { c[i], c[j] = c[j], c[i] }
func (c *calendar) Push(x any)        { *c = append(*c, x.(event)) }
func (c *calendar) Pop() any {
	old := *c
	x := old[len(old)-1]
	*c = old[:len(old)-1]
	return x
}

type faults struct{ missing, shown, differ, swapped, answerFirst int }

func (f *faults) add(g faults) {
	f.missing += g.missing
	f.shown += g.shown
	f.differ += g.differ
	f.swapped += g.swapped
	f.answerFirst += g.answerFirst
}

func orders() {
	fmt.Printf("1. %s conversations of 2 to 6 people with a bad network. What do the phones show in the end?\n", group(conversations))
	fmt.Printf("   %-40s %16s %18s %18s %18s\n", "messages are sorted", "messages that", "conversations in", "...two messages of", "...an answer above")
	fmt.Printf("   %-40s %16s %18s %18s %18s\n", "", "never appear", "which two phones", "one person in the", "its question")
	fmt.Printf("   %-40s %16s %18s %18s\n", "", "(per 10,000)", "differ", "wrong order")
	for w := range ways {
		// Each conversation has random numbers of its own, so the result doesn't depend on the number of processors.
		parts := make([]faults, runtime.NumCPU())
		var wg sync.WaitGroup
		for n := range parts {
			wg.Go(func() {
				for i := n; i < conversations; i += len(parts) {
					parts[n].add(play(rand.New(rand.NewPCG(18, uint64(i))), w))
				}
			})
		}
		wg.Wait()
		var f faults
		for _, p := range parts {
			f.add(p)
		}
		percent := func(n int) string { return fmt.Sprintf("%.1f%%", 100*float64(n)/conversations) }
		fmt.Printf("   %-40s %16.1f %18s %18s %18s\n", w, 1e4*float64(f.missing)/float64(f.shown+f.missing), percent(f.differ), percent(f.swapped), percent(f.answerFirst))
	}
}

// play runs one conversation and looks at the phones at the end.
func play(r *rand.Rand, w way) (f faults) {
	phones := make([]*phone, 2+r.IntN(5))
	const end = turns*8 + 600
	for i := range phones {
		p := &phone{clock: r.NormFloat64(), has: map[int]bool{}, newest: math.Inf(-1)}
		if r.IntN(50) == 0 { // somebody has set the clock by hand
			p.clock = r.NormFloat64() * 120
		}
		if w == numbers {
			p.newest = 0
		}
		for t := r.ExpFloat64() * connected; t < end-120; {
			b := r.ExpFloat64() * away
			p.breaks = append(p.breaks, [2]float64{t, t + b})
			t += b + r.ExpFloat64()*connected
		}
		phones[i] = p
	}

	var c calendar
	add := func(e event) { heap.Push(&c, e) }
	var all []message
	last := 0 // the last number that the server has given
	order := func(m *message) float64 {
		switch w {
		case phonesClock:
			return m.written
		case numbers:
			return float64(m.number)
		}
		return m.arrived
	}
	for i, p := range phones {
		for _, b := range p.breaks {
			add(event{at: b[1], kind: 4, phone: i})
		}
		if w == numbers {
			for t := 30.0; t < end; t += 30 { // "the newest number is 40"
				add(event{at: t + r.Float64()*30, kind: 5, phone: i})
			}
		}
	}
	at := 1.0
	for range turns {
		who := r.IntN(len(phones))
		add(event{at: at, kind: 0, phone: who, id: -1})
		if r.IntN(3) == 0 { // many people write two short messages instead of one
			at += 1 + 2*r.Float64()
			add(event{at: at, kind: 0, phone: who, id: -2})
		}
		at += 1.5 + r.ExpFloat64()*5
	}

	waiting := map[int][]int{} // way "numbers": messages that wait for the one before, by phone
	previous := map[int]int{}  // the last message of each phone
	show := func(p *phone, id int) {
		if !p.has[id] {
			p.has[id] = true
			p.shows = append(p.shows, id)
		}
	}
	// ask gives a phone everything that's newer than what it has.
	ask := func(i int, now float64) {
		p := phones[i]
		for k := range all {
			m := &all[k]
			if m.arrived > 0 && m.arrived <= now && !p.has[m.id] && order(m) > p.newest {
				add(event{at: now + 0.2, kind: 3, phone: i, id: m.id})
			}
		}
	}
	for len(c) > 0 {
		e := heap.Pop(&c).(event)
		if e.at > end {
			break
		}
		p := phones[e.phone]
		switch e.kind {
		case 0:
			m := message{id: len(all), from: e.phone, written: e.at + p.clock, answers: -1, sameSender: -1}
			if e.id == -2 {
				m.sameSender = previous[e.phone]
			} else {
				for k := len(p.shows) - 1; k >= 0; k-- {
					if all[p.shows[k]].from != e.phone {
						m.answers = p.shows[k]
						break
					}
				}
			}
			previous[e.phone] = m.id
			all = append(all, m)
			show(p, m.id) // one's own message is there at once
			if w == numbers {
				waiting[e.phone] = append(waiting[e.phone], m.id)
				if len(waiting[e.phone]) > 1 {
					break // it leaves when the one before has arrived
				}
			}
			add(event{at: e.at, kind: 1, phone: e.phone, id: m.id})
		case 1:
			travel := 0.05 + r.ExpFloat64()*0.1
			if p.online(e.at) && p.online(e.at+travel) {
				add(event{at: e.at + travel, kind: 2, phone: e.phone, id: e.id})
			} else {
				add(event{at: e.at + min(8, math.Pow(2, float64(e.try))), kind: 1, phone: e.phone, id: e.id, try: e.try + 1})
			}
		case 2:
			m := &all[e.id]
			m.arrived = e.at
			last++
			m.number = last
			if q := waiting[e.phone]; len(q) > 0 {
				waiting[e.phone] = q[1:]
				if len(q) > 1 {
					add(event{at: e.at + 0.1, kind: 1, phone: e.phone, id: q[1]})
				}
			}
			for i := range phones {
				if i != e.phone && r.Float64() >= lost {
					add(event{at: e.at + 0.05 + r.ExpFloat64()*0.15, kind: 3, phone: i, id: e.id})
				}
			}
		case 3:
			if !p.online(e.at) {
				break // nobody notices
			}
			m := &all[e.id]
			if w == numbers {
				// Only what comes directly after the last number counts. A gap makes the phone ask.
				if float64(m.number) > p.newest+1 && !p.has[m.id] {
					gap := false
					for k := range all {
						if n := all[k].number; n > int(p.newest) && n < m.number && !p.has[all[k].id] {
							gap = true
						}
					}
					if gap {
						ask(e.phone, e.at)
						break
					}
				}
			}
			show(p, m.id)
			p.advance(all, w, order(m))
		case 4, 5:
			if p.online(e.at) {
				ask(e.phone, e.at)
			}
		}
	}
	return look(phones, all, order, w)
}

// advance remembers how far the phone has got. With numbers, that's the last one without a gap.
func (p *phone) advance(all []message, w way, at float64) {
	if w != numbers {
		p.newest = max(p.newest, at)
		return
	}
	have := map[int]bool{}
	for id := range p.has {
		have[all[id].number] = true
	}
	for have[int(p.newest)+1] {
		p.newest++
	}
}

// look compares the phones at the end.
func look(phones []*phone, all []message, order func(*message) float64, w way) (f faults) {
	var first []int
	differ, swapped, answerFirst := false, false, false
	for i, p := range phones {
		shown := slices.Clone(p.shows)
		if w != asTheyCome {
			slices.SortStableFunc(shown, func(a, b int) int { return cmp.Compare(order(&all[a]), order(&all[b])) })
		}
		f.shown += len(shown)
		f.missing += len(all) - len(shown)
		place := map[int]int{}
		for k, id := range shown {
			place[id] = k
		}
		for k, id := range shown {
			m := &all[id]
			if q, ok := place[m.sameSender]; ok && q > k {
				swapped = true
			}
			if q, ok := place[m.answers]; ok && q > k {
				answerFirst = true
			}
		}
		// Compare only the order of what both phones have.
		if i == 0 {
			first = shown
			continue
		}
		before := -1
		for _, id := range first {
			if k, ok := place[id]; ok {
				if k < before {
					differ = true
				}
				before = k
			}
		}
	}
	for _, x := range []struct {
		is bool
		n  *int
	}{{differ, &f.differ}, {swapped, &f.swapped}, {answerFirst, &f.answerFirst}} {
		if x.is {
			*x.n = 1
		}
	}
	return f
}

// ---- 2. what's really sent

func packets() {
	const (
		online = 10e6 // people who have the app open at the same time

		// Our assumptions about them:
		messages = 0.5 / 60    // written per person and second
		others   = 5.0         // people in a conversation, besides the sender
		there    = 0.4         // of them, the share that's online too
		looking  = 0.4         // of those, the share that has this conversation open
		typing   = 9.0 / 3     // signals per message: every 3 seconds, for 9 seconds
		switches = 10.0 / 3600 // how often somebody comes and goes, per second
		contacts = 150.0
		visible  = 8.0  // contacts on the screen
		listOpen = 0.15 // share of the time in which one looks at the list
		beat     = 60.0 // seconds between two signs of life
	)
	get := others * there // phones that a message goes to at once
	type line struct {
		name          string
		simple, spare float64
	}
	lines := []line{
		{"messages to phones", online * messages * get, online * messages * get},
		{"\"has arrived\", \"has been read\"", 2 * online * messages * get, 2 * online * messages * get / 5}, // one for about five messages: "read up to 4,711"
		{"\"is typing\"", online * messages * typing * get, online * messages * typing * get * looking},
		{"\"is online\", \"is away\"", online * switches * contacts * there, online * switches * contacts * there * visible / contacts * listOpen},
		{"signs of life", online / beat, online / beat},
	}
	fmt.Printf("\n2. %s people have the app open. Thousand packets per second:\n", group(int(online)))
	fmt.Printf("   %-34s %18s %24s\n", "", "to everybody", "only what's on a screen")
	var a, b float64
	for _, l := range lines {
		fmt.Printf("   %-34s %18.0f %24.0f\n", l.name, l.simple/1000, l.spare/1000)
		a, b = a+l.simple, b+l.spare
	}
	fmt.Printf("   %-34s %18.0f %24.0f\n", "together", a/1000, b/1000)
	fmt.Printf("   %-34s %17.0f%% %23.0f%%\n", "of which messages", 100*lines[0].simple/a, 100*lines[0].spare/b)
}

func group(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
