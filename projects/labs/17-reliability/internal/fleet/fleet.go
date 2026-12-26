// Package fleet simulates a service with several instances behind a load balancer, together with
// everything that wants to help it: health checks, restarts, retries and an autoscaler. Each part
// follows a simple and sensible rule. The interesting things happen between them.
package fleet

import (
	"math"

	"backend-mastery/labs/internal/sim"
)

type Config struct {
	Load     func(t float64) float64 // requests of users per second
	Admit    func(t float64) float64 // the share of them that is let in at the edge. nil is all
	Start    int                     // instances at the beginning
	Workers  int                     // requests that one instance handles at the same time
	Own      float64                 // seconds of work for a request, on average
	Queue    int                     // requests that may wait in an instance. 0 is no limit
	Timeout  float64                 // after which a client gives up
	Attempts int                     // of a client for one request

	DBSlots int                     // queries that the database handles at the same time. 0 is no database
	DBTime  float64                 // seconds for a query
	DBSlow  func(t float64) float64 // factor for DBTime
	DBLimit int                     // connections that the database accepts. Each instance opens one per worker
	Cold    float64                 // for so many seconds after its start, an instance asks ColdAsk times as often
	ColdAsk int

	Every    float64 // seconds between two health checks
	Wait     float64 // for the answer to a check
	OwnDoor  bool    // checks don't wait in the queue of the requests
	Fails    int     // in a row, and the instance gets no more requests
	Passes   int     // in a row, and it does again
	MostOut  float64 // the share of instances that may be out. 0 is all of them
	Kill     int     // failures in a row, and the instance is restarted. 0 is never
	Boot     float64 // seconds for a restart, or for a new instance
	BootVary float64 // up to this many more
	Together int     // after a restart, wait until so many are ready

	Scale  bool // an autoscaler: every 15 s, by the share of busy workers in the last minute
	Target float64
	Max    int

	Die     float64 // at this time, DieN instances are gone for good
	DieN    int
	AllDown bool // at the beginning, all of them are starting
}

type Second struct {
	Users, Sent, OK      int // OK: answered before the client gave up
	In, Up, All          int // instances: with traffic, running, wanted
	DBBusy, DBWait, Conn int
	Restarts             int
	Wait                 float64 // the longest queue of an instance in rotation, in seconds of work
}

type Fleet struct {
	c    Config
	s    *sim.Sim
	list []*instance
	Log  []Second
	cur  Second

	dbBusy int
	dbWait sim.Queue[func()]
	conn   int
	recent []float64 // share of busy workers, one value per second
	from   int
}

type instance struct {
	f            *Fleet
	up, out      bool
	gone         bool
	life         int // increases with each start, so that old work is forgotten
	since        float64
	busy         int
	queue        sim.Queue[func(done func())]
	bad, good    int
	badInARow    int
	conn         int
	hasBeenReady bool
}

func Run(c Config, seconds int, seed uint64) *Fleet {
	f := &Fleet{c: c, s: sim.New(seed)}
	for range c.Start {
		f.add(!c.AllDown)
	}
	f.s.Arrivals(c.Load, func() {
		f.cur.Users++
		if c.Admit != nil && f.s.Rand.Float64() >= c.Admit(f.s.Now()) {
			return
		}
		f.request(1)
	})
	if c.DieN > 0 {
		f.s.After(c.Die, func() {
			for _, x := range f.list[:c.DieN] {
				x.stop()
				x.gone = true
			}
		})
	}
	if c.Scale {
		f.s.After(15, f.scale)
	}
	for i := 1; i <= seconds; i++ {
		f.s.Run(float64(i))
		f.record()
	}
	return f
}

func (f *Fleet) record() {
	busy, places := 0, 0
	for _, x := range f.list {
		if x.gone {
			continue
		}
		f.cur.All++
		if x.up {
			f.cur.Up++
			busy += x.busy
			places += f.c.Workers
		}
		if x.up && !x.out {
			f.cur.In++
			f.cur.Wait = max(f.cur.Wait, float64(x.queue.Len())*f.c.Own/float64(f.c.Workers))
		}
	}
	f.cur.DBBusy, f.cur.DBWait, f.cur.Conn = f.dbBusy, f.dbWait.Len(), f.conn
	f.recent = append(f.recent, float64(busy)/float64(max(1, places)))
	f.Log = append(f.Log, f.cur)
	f.cur = Second{}
}

func (f *Fleet) scale() {
	sum, n := 0., 0
	for _, v := range f.recent[max(0, len(f.recent)-60):] {
		sum, n = sum+v, n+1
	}
	have := 0
	for _, x := range f.list {
		if !x.gone {
			have++
		}
	}
	want := min(int(math.Ceil(float64(have)*sum/float64(max(1, n))/f.c.Target)), f.c.Max)
	for range want - have { // it only ever adds here. Removing takes longer than these runs
		f.add(false)
	}
	f.s.After(15, f.scale)
}

func (f *Fleet) add(ready bool) {
	x := &instance{f: f}
	f.list = append(f.list, x)
	if ready {
		x.begin()
		x.out, x.since = false, -1e9
	} else {
		x.boot()
	}
	f.s.After(f.s.Rand.Float64()*f.c.Every, x.check)
}

func (x *instance) boot() {
	c := &x.f.c
	x.f.s.After(c.Boot+x.f.s.Rand.Float64()*c.BootVary, func() {
		if x.gone {
			return
		}
		if c.DBLimit > 0 && x.f.conn+c.Workers > c.DBLimit { // "too many clients already"
			x.f.cur.Restarts++
			x.boot()
			return
		}
		x.begin()
	})
}

func (x *instance) begin() {
	x.up, x.out, x.since = true, true, x.f.s.Now()
	x.bad, x.good, x.badInARow = 0, 0, 0
	if x.f.c.DBLimit > 0 {
		x.conn = x.f.c.Workers
		x.f.conn += x.conn
	}
}

func (x *instance) stop() {
	x.up, x.out = false, true
	x.life++
	x.busy = 0
	x.queue = sim.Queue[func(func())]{}
	x.f.conn -= x.conn
	x.conn = 0
}

// request is one attempt of a client. It knows nothing about the instances.
func (f *Fleet) request(attempt int) {
	f.cur.Sent++
	over := false
	fail := func() {
		if over {
			return
		}
		over = true
		if attempt < f.c.Attempts {
			f.s.After(.05+f.s.Rand.Float64()*.1, func() { f.request(attempt + 1) })
		}
	}
	f.s.After(f.c.Timeout, fail)
	var in []*instance
	for _, x := range f.list {
		if x.up && !x.out {
			in = append(in, x)
		}
	}
	if len(in) == 0 {
		f.s.After(.001, fail)
		return
	}
	x := in[f.s.Rand.IntN(len(in))]
	if f.c.Queue > 0 && x.queue.Len() >= f.c.Queue {
		f.s.After(.001, fail)
		return
	}
	x.take(func(done func()) {
		f.s.After(f.s.Rand.ExpFloat64()*f.c.Own, func() {
			asks := 1
			if f.c.DBSlots == 0 {
				asks = 0
			} else if f.s.Now()-x.since < f.c.Cold {
				asks = f.c.ColdAsk
			}
			f.query(asks, func() {
				if !over {
					over = true
					f.cur.OK++
				}
				done()
			})
		})
	})
}

// query asks the database n times, one after the other.
func (f *Fleet) query(n int, then func()) {
	if n == 0 {
		then()
		return
	}
	work := func() {
		slow := 1.
		if f.c.DBSlow != nil {
			slow = f.c.DBSlow(f.s.Now())
		}
		f.s.After(f.s.Rand.ExpFloat64()*f.c.DBTime*slow, func() {
			f.dbBusy--
			if f.dbWait.Len() > 0 {
				f.dbBusy++
				f.dbWait.Pop()()
			}
			f.query(n-1, then)
		})
	}
	if f.dbBusy < f.c.DBSlots {
		f.dbBusy++
		work()
	} else {
		f.dbWait.Push(work)
	}
}

// take puts work into the queue of an instance. Whoever is stopped forgets everything.
func (x *instance) take(work func(done func())) {
	x.queue.Push(work)
	x.next()
}

func (x *instance) next() {
	for x.busy < x.f.c.Workers && x.queue.Len() > 0 {
		x.busy++
		life := x.life
		x.queue.Pop()(func() {
			if life == x.life {
				x.busy--
				x.next()
			}
		})
	}
}

func (x *instance) check() {
	if x.gone {
		return
	}
	c, s := &x.f.c, x.f.s
	s.After(c.Every, x.check)
	if !x.up {
		return
	}
	life, answered := x.life, false
	switch {
	case c.OwnDoor:
		answered = true
	case c.Queue > 0 && x.queue.Len() >= c.Queue: // refused, like everybody else
	default:
		x.take(func(done func()) { answered = true; done() })
	}
	s.After(c.Wait, func() {
		if life != x.life {
			return
		}
		if answered {
			x.bad, x.badInARow, x.good = 0, 0, x.good+1
			if x.out && x.good >= c.Passes && x.f.mayJoin() {
				x.out = false
			}
			return
		}
		x.bad, x.badInARow, x.good = x.bad+1, x.badInARow+1, 0
		if c.Kill > 0 && x.badInARow >= c.Kill {
			x.f.cur.Restarts++
			x.stop()
			x.boot()
			return
		}
		if x.bad >= c.Fails && !x.out && x.f.mayLeave() {
			x.out = true
		}
	})
}

func (f *Fleet) mayLeave() bool {
	if f.c.MostOut == 0 {
		return true
	}
	out, all := 1, 0
	for _, x := range f.list {
		if !x.gone {
			all++
			if x.out {
				out++
			}
		}
	}
	return float64(out) <= f.c.MostOut*float64(all)
}

func (f *Fleet) mayJoin() bool {
	if f.c.Together == 0 {
		return true
	}
	up, in := 0, 0
	for _, x := range f.list {
		if x.up {
			up++
			if !x.out {
				in++
			}
		}
	}
	return in > 0 || up >= f.c.Together
}

// Good is the share of the users' requests that were answered in time, between two seconds.
func (f *Fleet) Good(from, to int) float64 {
	users, ok := 0, 0
	for _, s := range f.Log[from:to] {
		users, ok = users+s.Users, ok+s.OK
	}
	return 100 * float64(ok) / float64(max(1, users))
}
