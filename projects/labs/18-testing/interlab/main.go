// Command interlab looks for errors that depend on the order of steps in two or three
// goroutines. It compares the Go scheduler, random choice, random priorities (PCT) and the
// search through all orders.
//
//	go run ./18-testing/interlab    # 5 s
package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"backend-mastery/labs/18-testing/internal/sched"
)

// A scene has a program for the controlled scheduler, with an error in it.
type scene struct {
	name    string
	threads int
	steps   int // roughly, for PCT
	depth   int // how many orders between two steps have to be right for the error
	build   func(*sched.Run) func() error
}

// staleCache: a reader misses the cache and loads the old value. Meanwhile, a writer changes
// the database and empties the cache. Then the reader puts the old value into the cache.
// The writer makes more steps between the two, and the reader has to stand still that long.
func staleCache(more int) func(*sched.Run) func() error {
	return func(r *sched.Run) func() error {
		db, cache := 1, 0
		r.Go("reader", func(t *sched.Thread) {
			t.Step("ask the cache")
			if cache == 0 {
				t.Step("read the database")
				v := db
				t.Step("fill the cache")
				cache = v
			}
		})
		r.Go("writer", func(t *sched.Thread) {
			t.Step("write the database")
			db = 2
			for range more {
				t.Step("tell others")
			}
			t.Step("empty the cache")
			cache = 0
		})
		return func() error {
			if cache == 1 {
				return errors.New("the cache holds the old value, forever")
			}
			return nil
		}
	}
}

// pool: Put returns a connection to an idle list, Close closes everything in this list. Both
// take the lock, but Put looks at `closed` before it does so.
func pool(r *sched.Run) func() error {
	var mu sched.Mutex
	closed := false
	idle, open := 1, 2
	r.Go("put", func(t *sched.Thread) {
		t.Step("is the pool closed?")
		if closed {
			open--
			return
		}
		mu.Lock(t)
		t.Step("append to the idle list")
		idle++
		mu.Unlock()
	})
	r.Go("close", func(t *sched.Thread) {
		t.Step("closed = true")
		closed = true
		mu.Lock(t)
		for idle > 0 {
			t.Step("close an idle one")
			idle--
			open--
		}
		mu.Unlock()
	})
	return func() error {
		if open != 0 {
			return fmt.Errorf("%d connection stays open", open)
		}
		return nil
	}
}

// lease: a worker holds a job, stands still, a second one takes over, and the first one comes
// back. The check of the owner and the write are two steps. Three orders have to be right.
func lease(r *sched.Run) func() error {
	owner := 0
	expired := false
	var results []string
	work := func(id int) func(*sched.Thread) {
		return func(t *sched.Thread) {
			t.Step("take the job")
			if owner != 0 && !expired {
				return
			}
			owner, expired = id, false
			t.Step("work")
			t.Step("work")
			t.Step("am I still the owner?")
			if owner != id {
				return
			}
			t.Step("write the result")
			results = append(results, fmt.Sprint("w", id))
			owner = 0
			expired = true
		}
	}
	finished := false
	first := work(1)
	r.Go("w1", func(t *sched.Thread) { first(t); finished = true })
	r.Go("w2", work(2))
	r.Go("clock", func(t *sched.Thread) {
		t.Step("the lease expires")
		if owner == 1 && !finished {
			expired = true
		}
	})
	return func() error {
		if len(results) == 2 && results[0] == "w2" {
			return errors.New("w1 overwrites the result of w2: " + strings.Join(results, ", "))
		}
		return nil
	}
}

// deadlock: two transfers in opposite directions take two locks.
func deadlock(r *sched.Run) func() error {
	var a, b sched.Mutex
	move := func(x, y *sched.Mutex) func(*sched.Thread) {
		return func(t *sched.Thread) {
			x.Lock(t)
			t.Step("take the money")
			y.Lock(t)
			t.Step("give the money")
			y.Unlock()
			x.Unlock()
		}
	}
	r.Go("a→b", move(&a, &b))
	r.Go("b→a", move(&b, &a))
	return func() error { return nil }
}

var scenes = []scene{
	{"old value in the cache", 2, 5, 2, staleCache(0)},
	{"... the writer has 5 steps more", 2, 10, 2, staleCache(5)},
	{"... the writer has 20 steps more", 2, 25, 2, staleCache(20)},
	{"connection survives Close", 2, 7, 2, pool},
	{"deadlock", 2, 8, 2, deadlock},
	{"two workers, one job", 3, 11, 3, lease},
}

const tries = 20_000

func share(s scene, pick func(*rand.Rand) sched.Pick) float64 {
	bad := make([]int, 8)
	var wg sync.WaitGroup
	for i := range bad {
		wg.Go(func() {
			rnd := rand.New(rand.NewPCG(uint64(i), 7))
			for range tries / len(bad) {
				r := &sched.Run{}
				check := s.build(r)
				if r.Execute(pick(rnd)) != nil || check() != nil {
					bad[i]++
				}
			}
		})
	}
	wg.Wait()
	sum := 0
	for _, b := range bad {
		sum += b
	}
	return float64(sum) / tries
}

// real runs the first scene with ordinary goroutines and the Go scheduler.
func real(n int) (bad int) {
	for range n {
		var mu sync.Mutex // for the race detector: every access is protected, and it's still wrong
		db, cache := 1, 0
		var wg sync.WaitGroup
		wg.Go(func() {
			mu.Lock()
			hit := cache != 0
			mu.Unlock()
			if !hit {
				mu.Lock()
				v := db
				mu.Unlock()
				mu.Lock()
				cache = v
				mu.Unlock()
			}
		})
		wg.Go(func() {
			mu.Lock()
			db = 2
			mu.Unlock()
			mu.Lock()
			cache = 0
			mu.Unlock()
		})
		wg.Wait()
		if cache == 1 {
			bad++
		}
	}
	return bad
}

func percent(p float64) string {
	if p == 0 {
		return "0"
	}
	if p < 0.001 {
		return fmt.Sprintf("%.3f%%", 100*p)
	}
	return fmt.Sprintf("%.1f%%", 100*p)
}

func main() {
	start := time.Now()
	const n = 1_000_000
	fmt.Printf("0. The Go scheduler, first scene: %d of %d runs show the error (%.1f s)\n", real(n), n, time.Since(start).Seconds())

	fmt.Printf("\n1. How often does one run show the error? (%d runs)\n", tries)
	fmt.Printf("%-34s%12s%14s%16s\n", "", "random", "priorities", "PCT promises")
	for _, s := range scenes {
		promise := 1 / float64(s.threads)
		for range s.depth - 1 {
			promise /= float64(s.steps)
		}
		fmt.Printf("%-34s%12s%14s%16s\n", s.name,
			percent(share(s, func(r *rand.Rand) sched.Pick { return sched.Random(r) })),
			percent(share(s, func(r *rand.Rand) sched.Pick { return sched.Priorities(r, s.threads, s.steps, s.depth) })),
			"≥ "+percent(promise))
	}

	fmt.Println("\n2. All orders")
	fmt.Printf("%-34s%14s%14s%16s%18s\n", "", "1 switch", "2 switches", "3 switches", "all")
	for _, s := range scenes {
		fmt.Printf("%-34s", s.name)
		for _, sw := range []int{1, 2, 3, -1} {
			runs, bad := sched.All(sw, s.build, nil)
			fmt.Printf("%*s", map[int]int{1: 14, 2: 14, 3: 16, -1: 18}[sw], fmt.Sprintf("%d of %d", bad, runs))
		}
		fmt.Println()
	}

	fmt.Println("\n3. How many orders are there? Two goroutines with n steps each")
	for _, n := range []int{3, 5, 10, 20, 40} {
		c := 1.0
		for i := 1; i <= n; i++ {
			c = c * float64(n+i) / float64(i)
		}
		fmt.Printf("   %2d steps: %.3g\n", n, c)
	}

	fmt.Println("\n4. The first order that shows it, with as few switches as possible")
	for _, s := range []scene{scenes[0], scenes[3], scenes[5]} {
		for sw := 1; ; sw++ {
			var trace []string
			var why error
			sched.All(sw, s.build, func(r *sched.Run, err error) {
				if err != nil && trace == nil {
					trace, why = r.Trace, err
				}
			})
			if trace != nil {
				fmt.Printf("%s, switches: %d: %v\n", s.name, sw, why)
				for _, l := range trace {
					fmt.Println("    ", l)
				}
				break
			}
		}
	}
}
