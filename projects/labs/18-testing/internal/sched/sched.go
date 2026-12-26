// Package sched runs a few goroutines one step at a time and decides itself who goes next.
// So an interleaving is a list of numbers: it can be repeated, chosen at random, or taken
// from a systematic search through all of them.
package sched

import (
	"fmt"
	"math/rand/v2"
	"slices"
)

// Thread is a goroutine under control. It calls Step before each access to shared data.
type Thread struct {
	Name  string
	run   *Run
	turn  chan bool
	ready func() bool // nil: it can go on
	where string
	done  bool
}

type killed struct{}

// Step hands over control. The thread goes on when the scheduler chooses it.
func (t *Thread) Step(where string) { t.Wait(where, nil) }

// Wait is a step that can only be made when ready is true.
func (t *Thread) Wait(where string, ready func() bool) {
	t.where, t.ready = where, ready
	t.run.back <- struct{}{}
	if !<-t.turn {
		panic(killed{})
	}
}

// Mutex is a lock that the scheduler knows about.
type Mutex struct{ held bool }

func (m *Mutex) Lock(t *Thread) {
	t.Wait("lock", func() bool { return !m.held })
	m.held = true
}

func (m *Mutex) Unlock() { m.held = false }

// Run is one execution.
type Run struct {
	threads []*Thread
	start   []func(*Thread)
	back    chan struct{}
	Steps   []int    // who went, in order
	Options []int    // how many could have gone
	Trace   []string // and what they were about to do
	last    int
}

// Go adds a goroutine. It starts when Execute is called.
func (r *Run) Go(name string, f func(*Thread)) {
	r.threads = append(r.threads, &Thread{Name: name, run: r, turn: make(chan bool)})
	r.start = append(r.start, f)
}

// Pick chooses one of the threads that can go on. They are given by their numbers.
type Pick func(r *Run, can []int) int

// Execute runs everything to its end. It returns an error if nobody can go on.
func (r *Run) Execute(pick Pick) error {
	r.back = make(chan struct{})
	r.last = -1
	for i, t := range r.threads {
		go func() {
			defer func() {
				if p := recover(); p != nil && p != any(killed{}) {
					panic(p)
				}
				t.done = true
				r.back <- struct{}{}
			}()
			if !<-t.turn {
				panic(killed{})
			}
			r.start[i](t)
		}()
		// Up to its first step, a thread touches nothing that's shared. So this isn't a choice.
		t.turn <- true
		<-r.back
	}
	for {
		var can []int
		alive := false
		for i, t := range r.threads {
			if !t.done {
				alive = true
				if t.ready == nil || t.ready() {
					can = append(can, i)
				}
			}
		}
		if !alive {
			return nil
		}
		if len(can) == 0 {
			var where []string
			for _, t := range r.threads {
				if !t.done {
					where = append(where, t.Name+" at "+t.where)
					t.turn <- false
					<-r.back
				}
			}
			return fmt.Errorf("deadlock: %v", where)
		}
		i := pick(r, can)
		t := r.threads[i]
		r.Steps, r.Options = append(r.Steps, i), append(r.Options, len(can))
		r.Trace = append(r.Trace, t.Name+": "+t.where)
		r.last = i
		t.turn <- true
		<-r.back
	}
}

// Random chooses with equal probability at each step.
func Random(rnd *rand.Rand) Pick {
	return func(_ *Run, can []int) int { return can[rnd.IntN(len(can))] }
}

// Priorities is the PCT algorithm (Burckhardt et al., 2010): the thread with the highest
// priority always goes, and at depth-1 random steps the running one becomes the lowest.
func Priorities(rnd *rand.Rand, threads, steps, depth int) Pick {
	prio := rnd.Perm(threads)
	for i := range prio {
		prio[i] += depth
	}
	change := make([]int, depth-1)
	for i := range change {
		change[i] = 1 + rnd.IntN(steps)
	}
	return func(r *Run, can []int) int {
		best := can[0]
		for _, i := range can {
			if prio[i] > prio[best] {
				best = i
			}
		}
		if i := slices.Index(change, len(r.Steps)+1); i >= 0 {
			prio[best] = i
			best = can[0]
			for _, i := range can {
				if prio[i] > prio[best] {
					best = i
				}
			}
		}
		return best
	}
}

// Replay repeats a list of steps, and then always takes the first thread that can go on.
func Replay(steps []int) Pick {
	return func(r *Run, can []int) int {
		if n := len(r.Steps); n < len(steps) && slices.Contains(can, steps[n]) {
			return steps[n]
		}
		return can[0]
	}
}

// All goes through every interleaving with at most `switches` changes away from a thread
// that could have gone on (negative: no limit). f builds the threads, and the function it
// returns checks the result. All returns the number of runs, and of those with an error.
func All(switches int, f func(*Run) (check func() error), report func(*Run, error)) (runs, bad int) {
	// prefix holds, for each step, the position of the choice among the candidates.
	var prefix []int
	for {
		r := &Run{}
		check := f(r)
		var choice, width []int
		used := 0
		err := r.Execute(func(r *Run, can []int) int {
			// The running thread comes first, so that position 0 costs nothing.
			order := slices.Clone(can)
			free := false
			if i := slices.Index(order, r.last); i >= 0 {
				order = append([]int{r.last}, slices.Delete(order, i, i+1)...)
				free = true
			}
			n := len(choice)
			c := 0
			if n < len(prefix) {
				c = prefix[n]
			}
			w := len(order)
			if free && switches >= 0 && used >= switches {
				w = 1
			}
			if free && c > 0 {
				used++
			}
			choice, width = append(choice, c), append(width, w)
			return order[c]
		})
		if err == nil {
			err = check()
		}
		runs++
		if err != nil {
			bad++
		}
		if report != nil {
			report(r, err)
		}
		i := len(choice) - 1
		for i >= 0 && choice[i]+1 >= width[i] {
			i--
		}
		if i < 0 {
			return runs, bad
		}
		prefix = append(slices.Clone(choice[:i]), choice[i]+1)
	}
}
