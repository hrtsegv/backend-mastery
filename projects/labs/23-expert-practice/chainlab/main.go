// chainlab replays an incident that crosses four systems: a rollout replaces
// cache servers, the hit rate falls, the database is overloaded, and clients
// repeat their requests. It then tries what an on-call engineer could do.
//
// It is a simulation with virtual time and a fixed seed, so it prints the same
// on every computer. The numbers are those of a small model and not of a real
// company. What it shows is the *form* of such an incident.
package main

import (
	"container/heap"
	"flag"
	"fmt"
	"math/rand/v2"
	"sync"
)

const (
	keys       = 20_000
	nodes      = 10
	serviceSec = 0.004 // one query: the database does 250 per second
	timeoutSec = 1.0   // the caller gives up, but the query still runs
	maxWaiting = 1_000 // more than this are refused
	retries    = 2
	replaceGap = 8.0 // seconds between two replaced cache servers
	startRoll  = 60.0
	actAt      = 240.0 // when somebody intervenes
	end        = 1200.0
)

type action struct {
	name       string
	peak       float64               // requests per second
	noRetries  bool                  // from actAt on
	dropQueue  bool                  // restart the database once, at actAt
	costFactor float64               // of a query, from actAt on
	admit      func(float64) float64 // share of requests let in, by time
}

type event struct {
	at   float64
	kind int // 0 arrival, 1 query done, 2 replace a server, 3 act
	key  int
	try  int
	born float64
	gen  int
}

type events []event

func (e events) Len() int           { return len(e) }
func (e events) Less(i, j int) bool { return e[i].at < e[j].at }
func (e events) Swap(i, j int)      { e[i], e[j] = e[j], e[i] }
func (e *events) Push(x any)        { *e = append(*e, x.(event)) }
func (e *events) Pop() any {
	old := *e
	x := old[len(old)-1]
	*e = old[:len(old)-1]
	return x
}

type window struct{ asked, hits, lookups, ok, failed, turned, queries, useless int }

func run(a action) []window {
	rng := rand.New(rand.NewPCG(23, 6))
	var (
		q       events
		cached  = make([]bool, keys)
		waiting []event
		busy    bool
		acted   bool
		gen     int
		next    int // cache server to be replaced next
		out     = make([]window, int(end/10))
	)
	for i := range cached {
		cached[i] = true
	}
	push := func(e event) { heap.Push(&q, e) }
	at := func(t float64) *window { return &out[min(int(t/10), len(out)-1)] }
	cost := func() float64 {
		if acted && a.costFactor > 0 {
			return serviceSec * a.costFactor
		}
		return serviceSec
	}
	startNext := func(now float64) {
		if busy || len(waiting) == 0 {
			return
		}
		e := waiting[0]
		waiting = waiting[1:]
		busy = true
		e.at, e.kind, e.gen = now+cost(), 1, gen
		push(e)
	}
	again := func(now float64, e event) {
		if e.try < retries && !(acted && a.noRetries) {
			push(event{at: now + 0.5 + rng.Float64(), key: e.key, try: e.try + 1})
			return
		}
		at(now).failed++
	}

	push(event{at: 0, key: rng.IntN(keys)})
	push(event{at: startRoll, kind: 2})
	push(event{at: actAt, kind: 3})
	for len(q) > 0 {
		e := heap.Pop(&q).(event)
		now := e.at
		if now >= end {
			break
		}
		switch e.kind {
		case 0:
			if e.try == 0 {
				push(event{at: now + rng.ExpFloat64()/a.peak, key: rng.IntN(keys)})
				at(now).asked++
				if acted && a.admit != nil && rng.Float64() > a.admit(now) {
					at(now).turned++
					continue
				}
			}
			at(now).lookups++
			if cached[e.key] {
				at(now).hits++
				at(now).ok++
				continue
			}
			if len(waiting) >= maxWaiting {
				again(now, e)
				continue
			}
			e.born = now
			waiting = append(waiting, e)
			startNext(now)
		case 1:
			if e.gen != gen {
				continue
			}
			busy = false
			at(now).queries++
			if now-e.born <= timeoutSec {
				cached[e.key] = true
				at(now).ok++
			} else {
				at(now).useless++ // the caller left, and nobody fills the cache
				again(now, e)
			}
			startNext(now)
		case 2:
			for k := range cached {
				if k%nodes == next {
					cached[k] = false
				}
			}
			next = (next + 1) % nodes
			if now+replaceGap <= startRoll+replaceGap*(nodes-1) {
				push(event{at: now + replaceGap, kind: 2})
			}
		case 3:
			acted = true
			if a.dropQueue {
				waiting = nil
				busy = false
				gen++
			}
		}
	}
	return out
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

func main() {
	normal := flag.Float64("normal", 1000, "requests per second on an ordinary day")
	peak := flag.Float64("peak", 2400, "requests per second at the peak")
	flag.Parse()

	fmt.Println("the same rollout, two amounts of traffic")
	fmt.Println("  traffic   lowest hit rate   worst 10 s   at the end")
	for _, r := range []float64{*normal, *peak} {
		w := run(action{peak: r})
		low, worst := 100.0, 100.0
		for _, x := range w[1:] {
			low = min(low, pct(x.hits, x.lookups))
			worst = min(worst, pct(x.ok, x.asked))
		}
		fmt.Printf("  %5.0f/s   %14.0f%%   %9.0f%%   %9.0f%%\n", r, low, worst, pct(w[len(w)-1].ok, w[len(w)-1].asked))
	}

	fmt.Printf("\nthe peak, second by second (rollout begins at %.0f s and is over at %.0f s)\n", startRoll, startRoll+replaceGap*(nodes-1))
	fmt.Println("  time    hit rate   answered   database: queries/s   for nobody")
	w := run(action{peak: *peak})
	for i, x := range w {
		if i >= 5 && i < 18 || i == 60 || i == 119 {
			fmt.Printf("  %3d s   %6.0f%%   %7.0f%%   %19.0f   %9.0f%%\n", i*10, pct(x.hits, x.lookups), pct(x.ok, x.asked), float64(x.queries)/10, pct(x.useless, x.queries))
		}
	}

	ramp := func(from, perMinute float64) func(float64) float64 {
		return func(t float64) float64 { return min(1, from+perMinute*(t-actAt)/60) }
	}
	fmt.Printf("\nwhat helps, if it's done at %.0f s\n", actAt)
	fmt.Println("  action                               well again after   turned away   at the end")
	actions := []action{
		{name: "nothing: the rollout is over"},
		{name: "clients stop repeating", noRetries: true},
		{name: "restart the database (empty queue)", dropQueue: true},
		{name: "twice the database", costFactor: 0.5},
		{name: "query 10 times cheaper", costFactor: 0.1},
		{name: "10% for 30 s, then everybody", admit: func(t float64) float64 {
			if t < actAt+30 {
				return 0.1
			}
			return 1
		}},
		{name: "5%, then +20% per minute", admit: ramp(0.05, 0.2)},
		{name: "the same, and nobody repeats", noRetries: true, admit: ramp(0.05, 0.2)},
		{name: "the same, and an empty queue", noRetries: true, dropQueue: true, admit: ramp(0.05, 0.2)},
	}
	results := make([][]window, len(actions))
	var wg sync.WaitGroup
	for i, a := range actions {
		a.peak = *peak
		wg.Go(func() { results[i] = run(a) })
	}
	wg.Wait()
	for n, a := range actions {
		w := results[n]
		turned, asked, well := 0, 0, -1
		for i := int(actAt / 10); i < len(w); i++ {
			turned += w[i].turned
			asked += w[i].asked
		}
		for i := len(w) - 1; i >= int(actAt/10) && pct(w[i].ok, w[i].asked) >= 99; i-- {
			well = i*10 - int(actAt)
		}
		s := "never"
		if well >= 0 {
			s = fmt.Sprintf("%d s", well)
		}
		fmt.Printf("  %-35s  %15s   %10.0f%%   %9.0f%%\n", a.name, s, pct(turned, asked), pct(w[len(w)-1].ok, w[len(w)-1].asked))
	}
}
