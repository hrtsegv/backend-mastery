package sluicesim

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
)

// What a client learns when a broker doesn't answer.
var (
	errNothing = errors.New("no answer in time")
	errBroken  = errors.New("the connection broke")
	errRefused = errors.New("connection refused")
)

func mapKeys[K cmp.Ordered, V any](m map[K]V) iter.Seq[K] { return maps.Keys(m) }

// route is a client's idea of who is responsible.
type route struct{ to int }

func (r *route) pick(w *world) int {
	if r.to < 1 || r.to > len(w.servers) {
		r.to = w.any().id
	}
	return r.to
}

// learn remembers a hint, or tries somebody else next time.
func (r *route) learn(err error) {
	var m Moved
	switch {
	case err == nil:
	case errors.As(err, &m):
		r.to = m.To
	case errors.Is(err, errNothing), errors.Is(err, errBroken), errors.Is(err, errRefused):
		r.to = 0
	}
}

// certain says that nothing has been written.
func certain(err error) bool {
	var m Moved
	return errors.As(err, &m) || errors.Is(err, ErrGap) || errors.Is(err, errRefused)
}

// producer writes into one partition.
type producer struct {
	w      *world
	id     uint64
	p      int
	next   uint64
	flying []*batch // from the oldest that isn't confirmed yet
	route
}

type batch struct {
	first   uint64
	records [][]byte
	floor   int64 // everything before this offset was known when it was sent for the first time
	tries   int
	done    bool
}

func (w *world) startClients() {
	for p := range w.o.Partitions {
		for range w.o.Producers {
			c := &producer{w: w, id: uint64(len(w.clients) + 1), p: p}
			w.clients = append(w.clients, c)
			w.after(w.rnd.ExpFloat64()/w.o.Rate, c.write)
		}
		for range w.o.Readers {
			r := &reader{w: w, p: p}
			w.after(0.1*w.rnd.Float64(), r.read)
		}
	}
	for i := range w.o.Members {
		m := &member{w: w, n: i + 1}
		w.members = append(w.members, m)
		w.after(0.3*w.rnd.Float64(), m.begin)
	}
	w.every(w.o.Quits, w.quit)
	w.observe()
}

func (c *producer) write() {
	w := c.w
	w.after(w.rnd.ExpFloat64()/w.o.Rate, c.write)
	most := 1
	if w.o.Repeat {
		most = 5
	}
	if len(c.flying) >= most || w.truth.enough {
		return
	}
	b := &batch{first: c.next, floor: w.truth.sure(c.p)}
	for range 1 + w.rnd.IntN(3) {
		r := fmt.Sprintf("P%d/%d", c.id, c.next)
		b.records = append(b.records, []byte(r+strings.Repeat(".", w.rnd.IntN(60))))
		w.truth.sent(c, c.next, b.records[len(b.records)-1])
		c.next++
	}
	c.flying = append(c.flying, b)
	c.try(b)
}

func (c *producer) try(b *batch) {
	w := c.w
	q := Produce{Partition: c.p, Records: make([][]byte, len(b.records))}
	for i, r := range b.records {
		q.Records[i] = slices.Clone(r)
	}
	if w.o.Repeat {
		q.Producer, q.First = c.id, b.first
	}
	if b.tries++; b.tries == 2 {
		w.report.Repeated++
	}
	to := c.pick(w)
	w.ask(to, q, 1, func(reply Reply, err error) {
		c.learn(err)
		a, ok := reply.(Appended)
		switch {
		case ok:
			w.truth.confirmed(c, b, a.Offset, to)
			b.done = true
			for len(c.flying) > 0 && c.flying[0].done {
				c.flying = c.flying[1:]
			}
		case err == nil:
			w.fail("the answer to Produce is a %T", reply)
		case w.o.Repeat || certain(err):
			w.after(0.02+0.05*w.rnd.Float64(), func() { c.try(b) })
		default:
			w.report.Maybe += len(b.records) // nobody knows, and this producer doesn't ask again
			c.flying = c.flying[1:]
		}
	})
}

// reader reads a partition from the beginning.
type reader struct {
	w  *world
	p  int
	at int64
	route
}

func (r *reader) read() {
	w := r.w
	q := Fetch{Partition: r.p, Offset: r.at, Max: 1 + w.rnd.IntN(20), Wait: 10 + w.rnd.IntN(40)}
	to := r.pick(w)
	w.ask(to, q, 1+float64(q.Wait)*tick, func(reply Reply, err error) {
		r.learn(err)
		var out OutOfRange
		switch f, ok := reply.(Fetched); {
		case ok:
			w.truth.read(r.p, q, f, to)
			w.report.Read += len(f.Records)
			r.at += int64(len(f.Records))
			w.after(0.001, r.read)
		case errors.As(err, &out):
			w.truth.expired(r.p, r.at, out, to)
			r.at = max(r.at, out.First)
			w.after(0.001, r.read)
		case err == nil:
			w.fail("the answer to Fetch is a %T", reply)
		default:
			w.after(0.02+0.05*w.rnd.Float64(), r.read)
		}
	})
}

// member belongs to the group. It reads the partitions that it's given, and moves the bookmark
// after it has handled something.
type member struct {
	w     *world
	n     int
	life  int
	name  string
	gen   int
	owns  map[int]*own
	hung  bool
	later []func()
	route
}

type own struct {
	p       int
	at      int64
	where   route
	ready   bool
	started bool
}

func (m *member) begin() {
	m.life++
	if m.name == "" || m.w.rnd.IntN(2) == 0 {
		m.name = fmt.Sprintf("m%d.%d", m.n, m.life)
	}
	m.gen, m.owns, m.hung, m.later = 0, map[int]*own{}, false, nil
	life := m.life
	var beat func()
	beat = func() {
		if m.life == life {
			m.w.after(0.2+0.1*m.w.rnd.Float64(), beat)
			m.do(life, m.join)
		}
	}
	beat()
}

// do runs f, unless this member has died in the meantime. If it stands still, it does so later.
func (m *member) do(life int, f func()) {
	switch {
	case m.life != life:
	case m.hung:
		m.later = append(m.later, f)
	default:
		f()
	}
}

func (m *member) join() {
	w, life, name := m.w, m.life, m.name
	w.ask(m.pick(w), Join{"g", name}, 1, func(reply Reply, err error) {
		if j, ok := reply.(Joined); ok {
			w.truth.joined(name, j) // it was said, whether the member hears it or not
		}
		m.do(life, func() {
			m.learn(err)
			j, ok := reply.(Joined)
			switch {
			case !ok && err == nil:
				w.fail("the answer to Join is a %T", reply)
			case !ok || j.Generation <= m.gen:
			default:
				old := m.owns
				if j.Generation > m.gen+1 {
					old = nil // in between, a partition may have belonged to somebody else
				}
				m.gen = j.Generation
				m.owns = map[int]*own{}
				for _, p := range j.Partitions {
					if o := old[p]; o != nil {
						m.owns[p] = o
						continue
					}
					o := &own{p: p}
					m.owns[p] = o
					m.position(o)
				}
			}
		})
	})
}

// with runs f if this member is still the same, and still owns the partition.
func (m *member) with(o *own, f func()) func() {
	life := m.life
	return func() {
		m.do(life, func() {
			if m.owns[o.p] == o {
				f()
			}
		})
	}
}

func (m *member) position(o *own) {
	w := m.w
	floor := w.truth.booked[o.p]
	w.ask(m.pick(w), Position{"g", o.p}, 1, func(reply Reply, err error) {
		p, ok := reply.(Positioned)
		if ok {
			w.truth.positioned(o.p, p.Offset, floor)
		}
		m.with(o, func() {
			m.learn(err)
			if !ok {
				w.after(0.05, m.with(o, func() { m.position(o) }))
				return
			}
			o.at = max(p.Offset, 0)
			m.read(o)
		})()
	})
}

func (m *member) read(o *own) {
	w := m.w
	q := Fetch{Partition: o.p, Offset: o.at, Max: 1 + w.rnd.IntN(20), Wait: 30}
	to := o.where.pick(w)
	w.ask(to, q, 1+float64(q.Wait)*tick, func(reply Reply, err error) {
		m.with(o, func() {
			o.where.learn(err)
			var out OutOfRange
			switch f, ok := reply.(Fetched); {
			case ok:
				w.truth.read(o.p, q, f, to)
				w.truth.handled(o.p, o.at, len(f.Records))
				o.at += int64(len(f.Records))
				if len(f.Records) > 0 && w.rnd.IntN(3) > 0 {
					m.commit(o)
					return
				}
				w.after(0.001, m.with(o, func() { m.read(o) }))
			case errors.As(err, &out):
				w.truth.expired(o.p, o.at, out, to)
				w.truth.skipped(o.p, o.at, out.First)
				o.at = max(o.at, out.First)
				w.after(0.001, m.with(o, func() { m.read(o) }))
			default:
				w.after(0.02+0.05*w.rnd.Float64(), m.with(o, func() { m.read(o) }))
			}
		})()
	})
}

func (m *member) commit(o *own) {
	w := m.w
	q := Commit{Group: "g", Member: m.name, Generation: m.gen, Partition: o.p, Offset: o.at}
	newest := w.truth.newest
	w.truth.tried[o.p] = max(w.truth.tried[o.p], q.Offset)
	w.ask(m.pick(w), q, 1, func(reply Reply, err error) {
		if _, ok := reply.(Done); ok {
			w.truth.committed(q, newest)
		}
		life := m.life
		m.do(life, func() {
			m.learn(err)
			if errors.Is(err, ErrStale) {
				m.gen, m.owns = 0, map[int]*own{} // whoever is responsible now starts at the bookmark
				m.join()
				return
			}
			w.after(0.001, m.with(o, func() { m.read(o) }))
		})
	})
}

// quit is trouble in the group.
func (w *world) quit() {
	m := w.members[w.rnd.IntN(len(w.members))]
	d := 0.3 + 2*w.rnd.Float64()
	switch life := m.life; {
	case m.hung || m.name == "" || m.owns == nil:
	case w.rnd.IntN(3) == 0:
		w.say("%s dies", m.name)
		m.life++
		w.after(d, m.begin)
	case w.rnd.IntN(2) == 0:
		w.say("%s leaves", m.name)
		m.life++
		w.ask(m.pick(w), Leave{"g", m.name}, 1, func(Reply, error) {})
		w.after(d, m.begin)
	default:
		w.say("%s stands still for %.1f s", m.name, d)
		m.hung = true
		w.after(d, func() {
			if m.life == life {
				m.hung = false
				later := m.later
				m.later = nil
				for _, f := range later {
					m.do(life, f)
				}
			}
		})
	}
}

// observe asks the brokers again and again what they know about the cluster.
func (w *world) observe() {
	w.after(0.03+0.05*w.rnd.Float64(), w.observe)
	s := w.any()
	life := s.life
	w.ask(s.id, Describe{}, 1, func(reply Reply, err error) {
		if d, ok := reply.(Described); ok {
			w.truth.described(s, life, d)
		} else if err == nil {
			w.fail("the answer to Describe is a %T", reply)
		}
	})
}
