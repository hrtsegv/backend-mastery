// Package stratlab compares four designs for the same shared state -- a small
// registry of counters with Get and Add -- under read-heavy and write-heavy
// load: a mutex-guarded monitor, an owner goroutine (actor), a copy-on-write
// snapshot behind an atomic.Pointer, and per-goroutine confinement.
//
//	go test ./05-go-concurrency/stratlab -run '^$' -bench . -count 6
package stratlab

import (
	"maps"
	"sync"
	"sync/atomic"
	"testing"
)

const keys = 64

type store interface {
	Get(k int) int64
	Add(k int, d int64)
}

// ---- 1. monitor: the state and its mutex travel together -----------------

type monitor struct {
	mu sync.Mutex
	m  map[int]int64
}

func newMonitor() *monitor { return &monitor{m: make(map[int]int64, keys)} }

func (s *monitor) Get(k int) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[k]
}

func (s *monitor) Add(k int, d int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] += d
}

// ---- 2. actor: one goroutine owns the map; everyone else sends it messages -

type req struct {
	k     int
	d     int64
	get   bool
	reply chan int64
}

type actor struct{ reqs chan req }

func newActor() (*actor, func()) {
	a := &actor{reqs: make(chan req, 64)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		m := make(map[int]int64, keys) // confined to this goroutine: no lock
		for r := range a.reqs {
			if r.get {
				r.reply <- m[r.k]
			} else {
				m[r.k] += r.d
				if r.reply != nil {
					r.reply <- 0
				}
			}
		}
	}()
	return a, func() { close(a.reqs); <-done }
}

// Each caller goroutine owns one reply channel and reuses it, so the
// measurement is the hand-off, not a per-call allocation.
func (a *actor) Get(k int, reply chan int64) int64 {
	a.reqs <- req{k: k, get: true, reply: reply}
	return <-reply
}

// Add waits for acknowledgement, so it has the same semantics as the others
// (the write is visible to the caller's next Get).
func (a *actor) Add(k int, d int64, reply chan int64) {
	a.reqs <- req{k: k, d: d, reply: reply}
	<-reply
}

// ---- 3. copy-on-write: readers load a snapshot; writers copy and swap ------

type cow struct {
	wmu  sync.Mutex // serializes writers only
	snap atomic.Pointer[map[int]int64]
}

func newCOW() *cow {
	c := &cow{}
	m := make(map[int]int64, keys)
	c.snap.Store(&m)
	return c
}

func (c *cow) Get(k int) int64 { return (*c.snap.Load())[k] }

func (c *cow) Add(k int, d int64) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	next := maps.Clone(*c.snap.Load()) // replace, never mutate (Module 04, Chapter 8)
	next[k] += d
	c.snap.Store(&next)
}

// ---- benchmarks -----------------------------------------------------------

// readPct of operations are Gets; the rest are Adds.
func benchStore(b *testing.B, s store, readPct int) {
	var id atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		i := int(id.Add(1)) * 7919
		var acc int64 // local: a shared sink would add a contended atomic to every read
		defer func() { sink.Add(acc) }()
		for pb.Next() {
			i++
			k := i % keys
			if i%100 < readPct {
				acc += s.Get(k)
			} else {
				s.Add(k, 1)
			}
		}
	})
}

func benchActor(b *testing.B, readPct int) {
	a, stop := newActor()
	defer stop()
	var id atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		reply := make(chan int64, 1)
		i := int(id.Add(1)) * 7919
		var acc int64 // local: a shared sink would add a contended atomic to every read
		defer func() { sink.Add(acc) }()
		for pb.Next() {
			i++
			k := i % keys
			if i%100 < readPct {
				acc += a.Get(k, reply)
			} else {
				a.Add(k, 1, reply)
			}
		}
	})
}

// Confinement: every goroutine owns its own map and nothing is shared until
// the end. The ceiling -- and only possible when readers do not need other
// goroutines' writes until a merge point.
func benchConfined(b *testing.B, readPct int) {
	var mu sync.Mutex
	total := make(map[int]int64, keys)
	var id atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		m := make(map[int]int64, keys)
		i := int(id.Add(1)) * 7919
		var acc int64 // local: a shared sink would add a contended atomic to every read
		defer func() { sink.Add(acc) }()
		for pb.Next() {
			i++
			k := i % keys
			if i%100 < readPct {
				acc += m[k]
			} else {
				m[k]++
			}
		}
		mu.Lock()
		for k, v := range m {
			total[k] += v
		}
		mu.Unlock()
	})
}

var sink atomic.Int64

func BenchmarkMonitor_Read99(b *testing.B)  { benchStore(b, newMonitor(), 99) }
func BenchmarkActor_Read99(b *testing.B)    { benchActor(b, 99) }
func BenchmarkCOW_Read99(b *testing.B)      { benchStore(b, newCOW(), 99) }
func BenchmarkConfined_Read99(b *testing.B) { benchConfined(b, 99) }

func BenchmarkMonitor_Read50(b *testing.B)  { benchStore(b, newMonitor(), 50) }
func BenchmarkActor_Read50(b *testing.B)    { benchActor(b, 50) }
func BenchmarkCOW_Read50(b *testing.B)      { benchStore(b, newCOW(), 50) }
func BenchmarkConfined_Read50(b *testing.B) { benchConfined(b, 50) }
