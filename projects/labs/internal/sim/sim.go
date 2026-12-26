// Package sim is a small discrete-event simulator, shared by the labs of Modules 10 to 14 and 17.
//
// Time is virtual: a clock that jumps from one event to the next. A simulated hour
// takes a second, the seed is fixed, and the results are the same on every machine.
// What it cannot show is everything that nobody modelled.
package sim

import (
	"math"
	"math/rand/v2"
	"slices"
)

type event struct {
	at  float64
	seq uint64 // events at the same time run in the order in which they were added
	f   func()
}

// Sim is a clock and the events that are still to come. Times are in seconds.
type Sim struct {
	Rand *rand.Rand
	now  float64
	seq  uint64
	heap []event
}

func New(seed uint64) *Sim { return &Sim{Rand: rand.New(rand.NewPCG(seed, 10))} }

func (s *Sim) Now() float64 { return s.now }

func (s *Sim) less(i, j int) bool {
	a, b := &s.heap[i], &s.heap[j]
	return a.at < b.at || a.at == b.at && a.seq < b.seq
}

// After calls f when d seconds have passed.
func (s *Sim) After(d float64, f func()) {
	s.seq++
	s.heap = append(s.heap, event{s.now + max(d, 0), s.seq, f})
	for i := len(s.heap) - 1; i > 0; {
		parent := (i - 1) / 2
		if !s.less(i, parent) {
			break
		}
		s.heap[i], s.heap[parent] = s.heap[parent], s.heap[i]
		i = parent
	}
}

func (s *Sim) pop() event {
	top, last := s.heap[0], len(s.heap)-1
	s.heap[0] = s.heap[last]
	s.heap[last] = event{}
	s.heap = s.heap[:last]
	for i := 0; ; {
		child := 2*i + 1
		if child >= last {
			return top
		}
		if child+1 < last && s.less(child+1, child) {
			child++
		}
		if !s.less(child, i) {
			return top
		}
		s.heap[i], s.heap[child] = s.heap[child], s.heap[i]
		i = child
	}
}

// Run handles events until the clock reaches end.
func (s *Sim) Run(end float64) {
	for len(s.heap) > 0 && s.heap[0].at <= end {
		e := s.pop()
		s.now = e.at
		e.f()
	}
	s.now = end
}

// Arrivals calls f for each arrival of a Poisson process, whose rate may change.
func (s *Sim) Arrivals(rate func(now float64) float64, f func()) {
	var next func()
	next = func() {
		r := rate(s.now)
		if r <= 0 {
			s.After(0.01, next)
			return
		}
		s.After(s.Rand.ExpFloat64()/r, func() { f(); next() })
	}
	next()
}

// Dist draws random durations.
type Dist func(*rand.Rand) float64

func Const(mean float64) Dist { return func(*rand.Rand) float64 { return mean } }
func Exp(mean float64) Dist   { return func(r *rand.Rand) float64 { return r.ExpFloat64() * mean } }

// Varied has the given mean and squared coefficient of variation (variance divided
// by mean squared). 0 is constant and 1 exponential. Between them, it is a sum of
// exponential parts. Above 1, it is a mixture: many short values and a few long ones.
func Varied(mean, cv2 float64) Dist {
	switch {
	case cv2 == 0:
		return Const(mean)
	case cv2 == 1:
		return Exp(mean)
	case cv2 < 1:
		k := int(math.Round(1 / cv2)) // Erlang-k has a cv² of 1/k
		return func(r *rand.Rand) float64 {
			sum := 0.0
			for range k {
				sum += r.ExpFloat64()
			}
			return sum * mean / float64(k)
		}
	}
	p := (1 + math.Sqrt((cv2-1)/(cv2+1))) / 2 // "balanced means"
	return func(r *rand.Rand) float64 {
		if r.Float64() < p {
			return r.ExpFloat64() * mean / (2 * p)
		}
		return r.ExpFloat64() * mean / (2 * (1 - p))
	}
}

// Sample collects values and answers questions about them.
type Sample struct {
	v      []float64
	sorted bool
}

func (s *Sample) Add(x float64) { s.v, s.sorted = append(s.v, x), false }
func (s *Sample) Len() int      { return len(s.v) }

func (s *Sample) Mean() float64 {
	sum := 0.0
	for _, x := range s.v {
		sum += x
	}
	return sum / float64(max(1, len(s.v)))
}

// Q returns the p-th quantile, 0 to 1.
func (s *Sample) Q(p float64) float64 {
	if len(s.v) == 0 {
		return 0
	}
	if !s.sorted {
		slices.Sort(s.v)
		s.sorted = true
	}
	return s.v[min(int(p*float64(len(s.v))), len(s.v)-1)]
}

// Queue is a first-in, first-out queue that can also be used from its new end.
type Queue[T any] struct {
	items []T
	head  int
}

func (q *Queue[T]) Len() int { return len(q.items) - q.head }
func (q *Queue[T]) Push(x T) { q.items = append(q.items, x) }

// Pop removes the oldest item.
func (q *Queue[T]) Pop() T {
	var zero T
	x := q.items[q.head]
	q.items[q.head] = zero
	q.head++
	if q.head > 1024 && q.head*2 > len(q.items) {
		q.items = slices.Delete(q.items, 0, q.head)
		q.head = 0
	}
	return x
}

// PopNewest removes the item that was added last.
func (q *Queue[T]) PopNewest() T {
	var zero T
	last := len(q.items) - 1
	x := q.items[last]
	q.items[last] = zero
	q.items = q.items[:last]
	return x
}

// Station is a number of equal servers behind one queue: CPU cores, workers, or the
// connections of a pool.
type Station struct {
	Servers int
	Busy    int
	Queue   Queue[Job]
	Used    float64 // busy server-seconds so far
	sim     *Sim
}

// Job is work for a Station. Done is called when the work is finished.
type Job struct {
	Work float64
	Done func()
}

func (s *Sim) Station(servers int) *Station { return &Station{Servers: servers, sim: s} }

// Do queues the job, or starts it if a server is free.
func (st *Station) Do(work float64, done func()) {
	if st.Busy >= st.Servers {
		st.Queue.Push(Job{work, done})
		return
	}
	st.Busy++
	st.start(Job{work, done})
}

func (st *Station) start(j Job) {
	st.Used += j.Work
	st.sim.After(j.Work, func() {
		if st.Queue.Len() > 0 {
			st.start(st.Queue.Pop())
		} else {
			st.Busy--
		}
		j.Done()
	})
}

// ErlangC is the probability that a job has to wait in front of c servers that get
// `offered` server-seconds of work per second (Poisson arrivals, exponential work).
func ErlangC(c int, offered float64) float64 {
	if offered >= float64(c) {
		return 1
	}
	b := 1.0 // Erlang B, by the usual recursion
	for k := 1; k <= c; k++ {
		b = offered * b / (float64(k) + offered*b)
	}
	rho := offered / float64(c)
	return b / (1 - rho + rho*b)
}
