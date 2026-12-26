// Command shedlab overloads a service and compares ways to decide which requests it
// works on: the order of the queue, CoDel, priorities, limits that adapt, and fair
// queues. Virtual time.
//
//	go run ./10-scalability/shedlab      # about 10 s, no server needed
package main

import (
	"fmt"
	"math"
	"sync"

	"backend-mastery/labs/internal/sim"
)

func parallel[T any](n int, f func(i int) T) []T {
	out, wg := make([]T, n), sync.WaitGroup{}
	for i := range n {
		wg.Go(func() { out[i] = f(i) })
	}
	wg.Wait()
	return out
}

// ---- 1. and 2. One service, different queues ----

const (
	workers = 10
	work    = 0.010 // so 1,000 requests per second
	patient = 0.5   // seconds until the caller gives up
)

type request struct {
	at     float64
	class  int // 0 is the most important
	tenant int
}

// A queue decides who is next and who is refused.
type queue interface {
	push(now float64, r request) (accepted bool)
	pop(now float64) (request, bool)
}

type fifo struct {
	q       sim.Queue[request]
	size    int     // 0: no limit
	expired bool    // leave out requests whose caller has given up ...
	margin  float64 // ... or will do so within this time
}

func (f *fifo) push(_ float64, r request) bool {
	if f.size > 0 && f.q.Len() >= f.size {
		return false
	}
	f.q.Push(r)
	return true
}
func (f *fifo) pop(now float64) (request, bool) {
	for f.q.Len() > 0 {
		if r := f.q.Pop(); !f.expired || now-r.at < patient-f.margin {
			return r, true
		}
	}
	return request{}, false
}

// lifo serves the newest request first. It leaves out expired ones, all of which are
// at the other end, so it can stop at the first.
type lifo struct{ q sim.Queue[request] }

func (l *lifo) push(_ float64, r request) bool { l.q.Push(r); return true }
func (l *lifo) pop(now float64) (request, bool) {
	if l.q.Len() == 0 {
		return request{}, false
	}
	r := l.q.PopNewest()
	if now-r.at >= patient {
		l.q = sim.Queue[request]{}
		return request{}, false
	}
	return r, true
}

// codel is the server variant that Facebook described: if the queue has not been
// empty for a while, new requests may only wait for a very short time.
type codel struct {
	q         sim.Queue[request]
	lastEmpty float64
}

func (c *codel) push(now float64, r request) bool {
	if c.q.Len() == 0 {
		c.lastEmpty = now
	}
	c.q.Push(r)
	return true
}
func (c *codel) pop(now float64) (request, bool) {
	const target, interval = 0.005, 0.100
	for c.q.Len() > 0 {
		allowed := interval
		if c.lastEmpty < now-interval {
			allowed = target
		}
		if r := c.q.Pop(); now-r.at <= allowed {
			return r, true
		}
	}
	c.lastEmpty = now
	return request{}, false
}

// classes has one short queue for each class and always serves the most important.
type classes struct{ q [3]fifo }

func (c *classes) push(now float64, r request) bool { return c.q[r.class].push(now, r) }
func (c *classes) pop(now float64) (request, bool) {
	for i := range c.q {
		if r, ok := c.q[i].pop(now); ok {
			return r, true
		}
	}
	return request{}, false
}

// fair has one short queue per tenant and serves them in turns.
type fair struct {
	q    map[int]*fifo
	turn []int // tenants with waiting requests
}

func (f *fair) push(now float64, r request) bool {
	q := f.q[r.tenant]
	if q == nil {
		q = &fifo{size: 20, expired: true}
		f.q[r.tenant] = q
	}
	if q.q.Len() == 0 {
		f.turn = append(f.turn, r.tenant)
	}
	return q.push(now, r)
}
func (f *fair) pop(now float64) (request, bool) {
	for len(f.turn) > 0 {
		t := f.turn[0]
		f.turn = f.turn[1:]
		r, ok := f.q[t].pop(now)
		if f.q[t].q.Len() > 0 {
			f.turn = append(f.turn, t)
		}
		if ok {
			return r, true
		}
	}
	return request{}, false
}

type result struct {
	inTime, wasted float64 // per second, during the overload
	p50, p99       float64 // of the answers in time, ms
	back           float64 // seconds after the overload until everybody is served again
	byClass        [3]float64
	byTenant       [2]float64
	tenantP99      [2]float64
}

func serve(seed uint64, q queue, rate func(now float64) float64, label func(s *sim.Sim, r *request), from, to, end float64) result {
	s, busy, times := sim.New(seed), 0, &sim.Sample{}
	var ok, all [3]int
	var okT, allT [2]int
	var timesT [2]sim.Sample
	done, wasted, missed := 0, 0, to
	r := result{}
	var next func()
	next = func() {
		x, found := q.pop(s.Now())
		if !found {
			busy--
			return
		}
		s.After(s.Rand.ExpFloat64()*work, func() {
			took := s.Now() - x.at
			good := took <= patient
			if x.at >= to && !good {
				missed = max(missed, x.at)
			}
			if s.Now() >= from && s.Now() < to {
				if good {
					done++
				} else {
					wasted++
				}
			}
			if x.at >= from && x.at < to && good {
				times.Add(took)
				ok[x.class]++
				if x.tenant == 0 {
					okT[0]++
					timesT[0].Add(took)
				} else {
					okT[1]++
					timesT[1].Add(took)
				}
			}
			next()
		})
	}
	s.Arrivals(rate, func() {
		x := request{at: s.Now()}
		if label != nil {
			label(s, &x)
		}
		if x.at >= from && x.at < to {
			all[x.class]++
			allT[min(x.tenant, 1)]++
		}
		if !q.push(s.Now(), x) {
			if x.at > to {
				missed = max(missed, x.at)
			}
			return
		}
		if busy < workers {
			busy++
			next()
		}
	})
	s.Run(end)
	r.inTime, r.wasted = float64(done)/(to-from), float64(wasted)/(to-from)
	r.p50, r.p99, r.back = 1000*times.Q(0.5), 1000*times.Q(0.99), missed-to
	for i := range all {
		r.byClass[i] = 100 * float64(ok[i]) / float64(max(1, all[i]))
	}
	for i := range allT {
		r.byTenant[i] = 100 * float64(okT[i]) / float64(max(1, allT[i]))
		r.tenantP99[i] = 1000 * timesT[i].Q(0.99)
	}
	return r
}

// ---- 3. Limits that adapt ----

// backend shares its capacity among all requests that are running, so its latency is
// (requests running) / (capacity), but never less than 20 ms.
type backend struct {
	s        *sim.Sim
	capacity float64
	running  []*job
	ticking  bool
}

type job struct {
	left float64 // the work that is still to do; each request needs 1
	done func(took float64)
	at   float64
	gone bool
}

func (b *backend) call(done func(took float64)) *job {
	j := &job{left: b.s.Rand.ExpFloat64()*0.5 + 0.5, done: done, at: b.s.Now()}
	b.running = append(b.running, j)
	if !b.ticking {
		b.ticking = true
		b.tick()
	}
	return j
}

func (b *backend) tick() {
	const dt, fastest = 0.001, 0.020
	if len(b.running) == 0 {
		b.ticking = false
		return
	}
	b.s.After(dt, func() {
		step := min(b.capacity*dt/float64(len(b.running)), dt/fastest)
		var finished []*job
		keep := b.running[:0]
		for _, j := range b.running {
			j.left -= step
			if j.gone {
				continue
			}
			if j.left <= 0 {
				finished = append(finished, j)
			} else {
				keep = append(keep, j)
			}
		}
		b.running = keep
		for _, j := range finished {
			j.done(b.s.Now() - j.at)
		}
		b.tick()
	})
}

// A controller chooses how many requests may run at the same time.
type controller interface {
	limit() float64
	observe(took float64, running int, failed bool)
}

type fixed float64

func (f fixed) limit() float64             { return float64(f) }
func (f fixed) observe(float64, int, bool) {}

// aimd adds a little after each success and cuts after a timeout, like TCP.
type aimd struct{ l float64 }

func (a *aimd) limit() float64 { return a.l }
func (a *aimd) observe(_ float64, running int, failed bool) {
	switch {
	case failed:
		a.l = max(2, a.l*0.9)
	case float64(running) >= a.l/2: // only if the limit is really used
		a.l = min(200, a.l+1/a.l)
	}
}

// gradient compares the latency with the best that it has seen, and leaves room for a
// short queue: the idea of TCP Vegas and of Netflix's concurrency-limits.
type gradient struct{ l, best, smooth float64 }

func (g *gradient) limit() float64 { return g.l }
func (g *gradient) observe(took float64, running int, failed bool) {
	g.best = min(g.best*1.0002, took) // slowly forgets, so that a new normal can be learned
	if g.smooth == 0 {
		g.smooth = took
	}
	g.smooth += 0.05 * (took - g.smooth)
	if float64(running) < g.l/2 && !failed {
		return
	}
	ratio := min(1, max(0.5, 2*g.best/g.smooth))
	g.l = min(200, max(2, 0.95*g.l+0.05*(g.l*ratio+math.Sqrt(g.l))))
}

type phase struct{ ok, p99, limit float64 }

func adapt(seed uint64, c controller) [3]phase {
	const deadline, rate = 0.2, 800.0
	s := sim.New(seed)
	b := &backend{s: s, capacity: 1000}
	s.After(30, func() { b.capacity = 250 })
	s.After(60, func() { b.capacity = 1000 })
	var ok, all [3]int
	var times [3]sim.Sample
	var limits [3]sim.Sample
	running := 0
	s.Arrivals(func(float64) float64 { return rate }, func() {
		at := s.Now()
		p := min(int(at/30), 2)
		counts := math.Mod(at, 30) > 5 // leave out the first seconds of each phase
		if counts {
			all[p]++
			limits[p].Add(c.limit())
		}
		if float64(running) >= c.limit() {
			return // refused at once
		}
		running++
		over := false
		var j *job
		finish := func(took float64, failed bool) {
			if over {
				return
			}
			over = true
			c.observe(took, running, failed)
			running--
			if !failed && counts {
				ok[p]++
				times[p].Add(took)
			}
		}
		j = b.call(func(took float64) { finish(took, false) })
		s.After(deadline, func() {
			if !over {
				j.gone = true // cancelled: the work that was done is lost
				finish(deadline, true)
			}
		})
	})
	s.Run(90)
	var out [3]phase
	for p := range out {
		out[p] = phase{float64(ok[p]) / 25, 1000 * times[p].Q(0.99), limits[p].Q(0.5)}
	}
	return out
}

func main() {
	fmt.Println("1. 1,000 requests/s are possible; 1,500/s arrive for 30 s, before and after 700/s; callers wait for 0.5 s")
	queues := []struct {
		name string
		q    func() queue
	}{
		{"first come, first served, no limit", func() queue { return &fifo{} }},
		{"same, but expired requests are left out", func() queue { return &fifo{expired: true} }},
		{"same, with less than 50 ms left", func() queue { return &fifo{expired: true, margin: 0.050} }},
		{"at most 50 waiting", func() queue { return &fifo{size: 50} }},
		{"newest first", func() queue { return &lifo{} }},
		{"CoDel: 5 ms, or 100 ms if it was empty lately", func() queue { return &codel{} }},
	}
	overload := func(high float64) func(float64) float64 {
		return func(now float64) float64 {
			if now >= 10 && now < 40 {
				return high
			}
			return 700
		}
	}
	fmt.Printf("   %-48s %10s %18s %9s %9s %14s\n", "", "in time/s", "done for nobody/s", "p50", "p99", "normal after")
	for i, r := range parallel(len(queues), func(i int) result {
		return serve(uint64(i), queues[i].q(), overload(1500), nil, 10, 40, 160)
	}) {
		fmt.Printf("   %-48s %10.0f %18.0f %6.0f ms %6.0f ms %12.1f s\n", queues[i].name, r.inTime, r.wasted, r.p50, r.p99, r.back)
	}

	fmt.Println("\n2. The same service at 1,500/s: 20% checkout, 50% pages, 30% background jobs; share answered in time")
	label := func(s *sim.Sim, r *request) {
		switch x := s.Rand.Float64(); {
		case x < 0.2:
			r.class = 0
		case x < 0.7:
			r.class = 1
		default:
			r.class = 2
		}
	}
	fmt.Printf("   %-48s %10s %10s %12s\n", "", "checkout", "pages", "background")
	for i, r := range parallel(2, func(i int) result {
		if i == 0 {
			return serve(20, &fifo{size: 50}, overload(1500), label, 10, 40, 60)
		}
		c := &classes{}
		for k := range c.q {
			c.q[k] = fifo{size: 50, expired: true}
		}
		return serve(21, c, overload(1500), label, 10, 40, 60)
	}) {
		fmt.Printf("   %-48s %9.0f%% %9.0f%% %11.0f%%\n", []string{"one queue, at most 50 waiting", "one queue for each class, important ones first"}[i], r.byClass[0], r.byClass[1], r.byClass[2])
	}

	fmt.Println("\n3. A backend slows down from 1,000 to 250 requests/s for 30 s; 800/s arrive; the deadline is 200 ms")
	controllers := []struct {
		name string
		c    controller
	}{{"no limit", fixed(1e9)}, {"at most 100", fixed(100)}, {"at most 40", fixed(40)}, {"adapts to timeouts (AIMD)", &aimd{l: 40}}, {"adapts to latency (gradient)", &gradient{l: 40, best: 1}}}
	fmt.Printf("   %-32s %27s %27s %27s\n", "", "healthy", "slow", "healthy again")
	fmt.Printf("   %-32s", "limit on running requests")
	for range 3 {
		fmt.Printf(" %8s %8s %9s", "ok/s", "p99", "limit")
	}
	fmt.Println()
	for i, r := range parallel(len(controllers), func(i int) [3]phase { return adapt(uint64(40+i), controllers[i].c) }) {
		fmt.Printf("   %-32s", controllers[i].name)
		for _, p := range r {
			limit := "-"
			if p.limit < 1e6 {
				limit = fmt.Sprintf("%.0f", p.limit)
			}
			fmt.Printf(" %8.0f %5.0f ms %9s", p.ok, p.p99, limit)
		}
		fmt.Println()
	}

	fmt.Println("\n4. 21 tenants: one sends 1,400 requests/s, the others 20/s each")
	tenants := func(s *sim.Sim, r *request) {
		if r.tenant = 0; s.Rand.Float64() >= 1400.0/1800 {
			r.tenant = 1 + s.Rand.IntN(20)
		}
	}
	fmt.Printf("   %-48s %22s %22s\n", "", "the large one", "the twenty small ones")
	for i, r := range parallel(2, func(i int) result {
		var q queue = &fifo{size: 50}
		if i == 1 {
			q = &fair{q: map[int]*fifo{}}
		}
		return serve(uint64(60+i), q, overload(1800), tenants, 10, 40, 60)
	}) {
		fmt.Printf("   %-48s %22s %22s\n", []string{"one queue, at most 50 waiting", "one queue per tenant, served in turns"}[i],
			fmt.Sprintf("%.0f%%, p99 %.0f ms", r.byTenant[0], r.tenantP99[0]), fmt.Sprintf("%.0f%%, p99 %.0f ms", r.byTenant[1], r.tenantP99[1]))
	}
}
