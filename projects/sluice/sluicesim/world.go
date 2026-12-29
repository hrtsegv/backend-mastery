package sluicesim

import (
	"container/heap"
	"fmt"
	"hash"
	"hash/fnv"
	"math/rand/v2"
	"slices"
	"strings"
)

// Options describe a run. Times are in seconds, and 0 means: never.
type Options struct {
	Seed    uint64
	Brokers int
	Copies  int
	Time    float64 // how long there is trouble. Afterwards, everything is repaired

	Partitions int
	Producers  int     // per partition
	Repeat     bool    // they repeat a batch until it's confirmed
	Readers    int     // per partition. They only read
	Members    int     // of a group
	Keep       int64   // bytes per partition. 0: all
	Rate       float64 // batches per second and producer

	// How often this happens, in seconds on average.
	Crashes  float64 // a program dies, or its machine loses power
	Cuts     float64 // a part of the network stops working
	Pauses   float64 // a broker stands still, or its disk does
	Failures float64 // a Sync reports an error
	Quits    float64 // a member of the group dies, hangs or leaves
	Gone     bool    // in every second run, one broker disappears and never comes back
}

const (
	tick         = 0.010
	delay        = 0.001 // of a message, on average
	syncTime     = 0.002 // of a disk, on average
	segmentBytes = 1000
	session      = 100 // ticks
	lag          = 80  // ticks
	remember     = 2000
	patience     = 12.0 // after the repair, within which everything has to work again
)

// Report says what a run contained. Few crashes or few confirmations mean that it has proved little.
type Report struct {
	Crashes, Cuts, Leaders, Confirmed, Maybe, Repeated, Read, Handled, Generations, Expired int
}

func (r *Report) add(o Report) {
	r.Crashes += o.Crashes
	r.Cuts += o.Cuts
	r.Leaders += o.Leaders
	r.Confirmed += o.Confirmed
	r.Maybe += o.Maybe
	r.Repeated += o.Repeated
	r.Read += o.Read
	r.Handled += o.Handled
	r.Generations += o.Generations
	r.Expired += o.Expired
}

func (r Report) String() string {
	return fmt.Sprintf("%d crashes, %d cuts, %d leaders, %d records confirmed, %d maybe, %d batches repeated, %d records read, %d handled by the group in %d generations, %d expired",
		r.Crashes, r.Cuts, r.Leaders, r.Confirmed, r.Maybe, r.Repeated, r.Read, r.Handled, r.Generations, r.Expired)
}

type event struct {
	at  float64
	seq int
	f   func()
}

type queue []event

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	return q[i].at < q[j].at || q[i].at == q[j].at && q[i].seq < q[j].seq
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)   { *q = append(*q, x.(event)) }
func (q *queue) Pop() any {
	old := *q
	e := old[len(old)-1]
	*q = old[:len(old)-1]
	return e
}

// server is a machine with a disk, on which a Broker runs.
type server struct {
	id      int
	b       Broker
	disk    *Disk
	up      bool
	gone    bool // for good
	life    int
	busy    bool   // waits for its disk, or stands still
	halts   int    // how often it was paused or slow in this life
	waiting []call // what came while it was busy
	release func() // what leaves the server when it isn't busy any more
	slow    float64
	refused int // how often it didn't want to start, one after the other
	open    map[uint64]*asked
}

type call struct {
	tick bool
	f    func()
}

// asked is a question that hasn't been answered yet.
type asked struct {
	id   uint64
	q    Question
	to   int
	at   float64 // when the broker got it
	done func(Reply, error)
	over bool
}

type world struct {
	o       Options
	create  New
	rnd     *rand.Rand
	now     float64
	seq     int
	events  queue
	servers []*server
	cut     [][]bool // from, to. 0 is where the clients are
	calm    bool     // no more trouble
	one     bool     // of the machines is lost for ever, or will be
	lastID  uint64
	report  Report
	truth   *truth
	clients []*producer
	members []*member
	trace   []string
	hash    hash.Hash64
	problem error
}

// Run simulates one cluster. The error contains the seed, the time and the last events.
func Run(o Options, create New) (Report, error) {
	w := newWorld(o, create)
	w.run()
	if w.problem != nil {
		return w.report, fmt.Errorf("seed %d, after %.3f s: %w\n%s", o.Seed, w.now, w.problem, strings.Join(w.trace, "\n"))
	}
	return w.report, nil
}

func newWorld(o Options, create New) *world {
	w := &world{o: o, create: create, rnd: rand.New(rand.NewPCG(o.Seed, 22)), hash: fnv.New64a()}
	w.truth = newTruth(w)
	w.cut = make([][]bool, o.Brokers+1)
	for i := range w.cut {
		w.cut[i] = make([]bool, o.Brokers+1)
	}
	for i := range o.Brokers {
		w.servers = append(w.servers, &server{id: i + 1, disk: NewDisk()})
	}
	return w
}

func (w *world) run() {
	for _, s := range w.servers {
		w.start(s)
	}
	w.startClients()
	w.trouble()
	w.after(w.o.Time, w.repair)
	w.until(w.o.Time)
	w.finish()
}

func (w *world) after(d float64, f func()) {
	w.seq++
	heap.Push(&w.events, event{w.now + d, w.seq, f})
}

func (w *world) until(end float64) {
	for w.problem == nil && len(w.events) > 0 && w.events[0].at <= end {
		e := heap.Pop(&w.events).(event)
		w.now = e.at
		e.f()
	}
	if w.problem == nil {
		w.now = end
	}
}

// every calls f at random times, on average every d seconds, as long as there is trouble.
func (w *world) every(d float64, f func()) {
	if d <= 0 {
		return
	}
	w.after(w.rnd.ExpFloat64()*d, func() {
		if !w.calm {
			f()
			w.every(d, f)
		}
	})
}

func (w *world) say(format string, args ...any) {
	if len(w.trace) >= 60 {
		w.trace = w.trace[1:]
	}
	w.trace = append(w.trace, fmt.Sprintf("  %8.3f s  ", w.now)+fmt.Sprintf(format, args...))
}

func (w *world) fail(format string, args ...any) {
	if w.problem == nil {
		w.problem = fmt.Errorf(format, args...)
	}
}

// The life of a server.

func (w *world) start(s *server) {
	s.up, s.busy, s.waiting, s.release, s.halts, s.slow = true, false, nil, nil, 0, 0
	s.open = map[uint64]*asked{}
	s.life++
	life := s.life
	all := make([]int, w.o.Brokers)
	for i := range all {
		all[i] = i + 1
	}
	s.disk.syncs = 0
	b, err := w.create(Config{ID: s.id, Brokers: all, Disk: s.disk, Rand: rand.New(rand.NewPCG(w.rnd.Uint64(), uint64(s.id))),
		Partitions: w.o.Partitions, Copies: w.o.Copies, MinInSync: min(2, w.o.Copies),
		SegmentBytes: segmentBytes, KeepBytes: w.o.Keep,
		SessionTicks: session, LagTicks: lag, KeepProducers: remember,
		Log: func(format string, args ...any) {
			if s.life == life {
				w.say("B%d: %s", s.id, fmt.Sprintf(format, args...))
			}
		}})
	if s.disk.off {
		w.crash(s) // it lost its power while it was starting
		return
	}
	if err != nil {
		// An error of its disk is a reason for not starting. After a reboot, it has to work.
		w.say("B%d doesn't start: %v", s.id, err)
		if s.refused++; s.refused > 3 {
			w.fail("B%d hasn't started four times in a row: %w", s.id, err)
			return
		}
		w.reboot(s)
		return
	}
	s.b, s.refused = b, 0
	var beat func()
	beat = func() {
		if s.life != life || !s.up {
			return
		}
		// A real ticker drops ticks too, if nobody is there to receive them.
		if !slices.ContainsFunc(s.waiting, func(c call) bool { return c.tick }) {
			w.call(s, call{true, func() { s.b.Tick() }})
		}
		w.after(tick, beat)
	}
	w.after(tick*w.rnd.Float64(), beat)
	w.work(s)
}

// call runs f in the broker: now, or when it isn't busy any more.
func (w *world) call(s *server, c call) {
	switch {
	case !s.up:
	case s.busy:
		s.waiting = append(s.waiting, c)
	default:
		c.f()
		w.work(s)
	}
}

// work takes what the broker wants to send, and releases it when the disk has finished.
func (w *world) work(s *server) {
	if w.problem != nil {
		return
	}
	var out Output
	if !s.disk.off {
		out = s.b.Output()
	}
	if s.disk.off {
		w.crash(s)
		return
	}
	if out.Stop != nil {
		w.say("B%d stops: %v", s.id, out.Stop)
		w.reboot(s)
		return
	}
	w.remember(s, out)
	n := s.disk.syncs
	s.disk.syncs = 0
	wait := s.slow
	s.slow = 0
	for range n {
		wait += w.rnd.ExpFloat64() * syncTime
	}
	if wait == 0 {
		w.leave(s, out)
		return
	}
	s.release = func() { w.leave(s, out) }
	w.hold(s, wait)
}

func (w *world) hold(s *server, d float64) {
	s.busy = true
	if d > 0.05 {
		s.halts++
	}
	life := s.life
	w.after(d, func() {
		if s.life != life || !s.up {
			return
		}
		s.busy = false
		if f := s.release; f != nil {
			s.release = nil
			f()
		}
		if len(s.waiting) == 0 || !s.up || s.busy {
			return
		}
		calls := s.waiting
		s.waiting = nil
		for _, c := range calls {
			c.f()
			if s.disk.off {
				break
			}
		}
		w.work(s)
	})
}

// remember puts everything that the broker says into a hash. Two runs must have the same.
func (w *world) remember(s *server, out Output) {
	if len(out.Messages)+len(out.Answers) == 0 {
		return
	}
	fmt.Fprint(w.hash, w.now, s.id)
	for _, m := range out.Messages {
		fmt.Fprint(w.hash, m.To)
		w.hash.Write(m.Data)
	}
	for _, a := range out.Answers {
		fmt.Fprint(w.hash, a)
	}
}

func (w *world) leave(s *server, out Output) {
	for _, m := range out.Messages {
		if m.To < 1 || m.To > len(w.servers) || m.To == s.id {
			w.fail("B%d sends a message to B%d", s.id, m.To)
			return
		}
		w.send(s, m)
	}
	for _, a := range out.Answers {
		q := s.open[a.ID]
		if q == nil {
			w.fail("B%d answers question %d, which nobody has asked, or which it has answered before", s.id, a.ID)
			return
		}
		if a.Err == nil && a.Reply == nil {
			w.fail("B%d answers question %d (%T) with neither a reply nor an error", s.id, a.ID, q.q)
			return
		}
		delete(s.open, a.ID)
		w.truth.early(q, a)
		if _, ok := a.Reply.(Appended); ok && !w.calm && w.o.Crashes > 0 && w.rnd.IntN(400) == 0 {
			// The worst moment: it has just given its word, and perhaps nobody else knows.
			w.after(0, func() { w.crash(s) })
		}
		if w.cut[s.id][0] {
			continue // the client will run out of patience
		}
		w.after(w.rnd.ExpFloat64()*delay, func() { w.answer(q, a.Reply, a.Err) })
	}
}

func (w *world) send(s *server, m Message) {
	loss, repeat := 0.01, 0.01
	if w.calm {
		loss, repeat = 0, 0
	}
	if w.cut[s.id][m.To] || w.rnd.Float64() < loss {
		return
	}
	n := 1
	if w.rnd.Float64() < repeat {
		n = 2
	}
	to, from := w.servers[m.To-1], s.id
	for range n {
		d := w.rnd.ExpFloat64() * delay
		if !w.calm && w.rnd.IntN(100) == 0 {
			d = w.rnd.Float64() // so late that the world has changed in the meantime
		}
		w.after(d, func() {
			w.call(to, call{f: func() { to.b.Step(from, slices.Clone(m.Data)) }})
		})
	}
}

// ask sends a question to a broker. done is called exactly once: with the answer, or with
// errNothing after the time is over.
func (w *world) ask(to int, q Question, patience float64, done func(Reply, error)) *asked {
	w.lastID++
	a := &asked{id: w.lastID, q: q, to: to, done: done}
	s := w.servers[to-1]
	w.after(patience, func() { w.answer(a, nil, errNothing) })
	if w.cut[0][to] {
		return a
	}
	w.after(w.rnd.ExpFloat64()*delay, func() {
		if !s.up {
			w.after(delay, func() { w.answer(a, nil, errRefused) })
			return
		}
		w.call(s, call{f: func() {
			a.at = w.now
			s.open[a.id] = a
			w.truth.patience(s, a)
			s.b.Ask(a.id, a.q)
		}})
	})
	return a
}

func (w *world) answer(a *asked, r Reply, err error) {
	if !a.over {
		a.over = true
		a.done(r, err)
	}
}

// crash is the end of a program.
func (w *world) crash(s *server) {
	if !s.up {
		return
	}
	how := everything
	switch w.rnd.IntN(4) {
	case 0:
		how = nothing
	case 1:
		how = something
	}
	w.down(s, how, [...]string{"dies", "loses its power, and what wasn't synced is gone", "loses its power in the middle of writing"}[how])
	d := 0.05 + w.rnd.ExpFloat64()*0.3
	if w.rnd.IntN(3) == 0 {
		d += w.rnd.Float64() * 3 // long enough for others to notice
	}
	w.after(d, func() { w.back(s) })
}

func (w *world) reboot(s *server) {
	w.down(s, nothing, "is rebooted")
	w.after(0.5, func() { w.back(s) })
}

func (w *world) down(s *server, how survives, what string) {
	s.up = false
	s.life++
	w.report.Crashes++
	w.say("B%d %s", s.id, what)
	s.disk.off = true
	s.disk = s.disk.restart(how, w.rnd)
	for _, id := range slices.Sorted(mapKeys(s.open)) {
		a := s.open[id]
		w.after(w.rnd.ExpFloat64()*delay, func() { w.answer(a, nil, errBroken) })
	}
	s.open = nil
}

func (w *world) back(s *server) {
	if !s.up && !s.gone {
		w.say("B%d starts", s.id)
		w.start(s)
	}
}

// Trouble.

func (w *world) any() *server { return w.servers[w.rnd.IntN(len(w.servers))] }

func (w *world) trouble() {
	w.every(w.o.Crashes, func() {
		s := w.any()
		if !s.up {
			return
		}
		if w.rnd.IntN(2) == 0 {
			w.crash(s)
			return
		}
		// Not now, but in the middle of one of its next writes.
		s.disk.powerOff = s.disk.ops + 1 + w.rnd.IntN(8)
	})
	w.every(w.o.Failures, func() {
		s := w.any()
		s.disk.failSync = 1 + w.rnd.IntN(4)
	})
	w.every(w.o.Pauses, func() {
		s := w.any()
		d := 0.2 + w.rnd.Float64()*2
		switch {
		case !s.up:
		case s.busy || w.rnd.IntN(2) == 0:
			w.say("the next write of B%d takes %.1f s", s.id, d)
			s.slow = d
		default:
			w.say("B%d stands still for %.1f s", s.id, d)
			w.hold(s, d)
		}
	})
	w.every(w.o.Cuts, w.disconnect)
	if w.o.Gone && w.rnd.IntN(2) == 0 {
		w.one = true
		w.after(w.o.Time*(0.2+0.6*w.rnd.Float64()), func() { w.lose(w.any()) })
	}
}

// lose takes a machine away for ever.
func (w *world) lose(s *server) {
	w.say("B%d is gone, and it won't come back", s.id)
	if s.up {
		w.down(s, nothing, "burns")
	}
	s.gone = true
}

func (w *world) disconnect() {
	w.report.Cuts++
	n := len(w.servers)
	var cut [][2]int
	switch w.rnd.IntN(4) {
	case 0: // one broker can't talk to the others, but clients can still reach it
		b := 1 + w.rnd.IntN(n)
		w.say("B%d is cut off from the other brokers", b)
		for i := 1; i <= n; i++ {
			cut = append(cut, [2]int{b, i}, [2]int{i, b})
		}
	case 1: // ... or from everybody
		b := 1 + w.rnd.IntN(n)
		w.say("B%d is cut off from everybody", b)
		for i := range n + 1 {
			cut = append(cut, [2]int{b, i}, [2]int{i, b})
		}
	case 2: // one direction
		a, b := w.rnd.IntN(n+1), w.rnd.IntN(n+1)
		w.say("nothing arrives from %s at %s", who(a), who(b))
		cut = append(cut, [2]int{a, b})
	case 3: // two groups
		var in [16]bool
		for i := range n + 1 {
			in[i] = w.rnd.IntN(2) == 0
		}
		w.say("the network is in two parts: %v", in[:n+1])
		for a := range n + 1 {
			for b := range n + 1 {
				if in[a] != in[b] {
					cut = append(cut, [2]int{a, b})
				}
			}
		}
	}
	for _, c := range cut {
		w.cut[c[0]][c[1]] = true
	}
	w.after(0.2+w.rnd.ExpFloat64()*1.5, func() {
		for _, c := range cut {
			w.cut[c[0]][c[1]] = false
		}
		w.say("the network works again")
	})
}

func who(i int) string {
	if i == 0 {
		return "the clients"
	}
	return fmt.Sprintf("B%d", i)
}

// repair ends all trouble.
func (w *world) repair() {
	w.calm = true
	w.say("everything is repaired")
	for i := range w.cut {
		clear(w.cut[i])
	}
	for _, s := range w.servers {
		s.disk.powerOff, s.disk.failSync, s.slow = 0, 0, 0
		if !s.up && !s.gone {
			w.after(0.1*w.rnd.Float64(), func() { w.back(s) })
		}
	}
}
