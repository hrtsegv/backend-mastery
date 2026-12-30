package sluicesim

import (
	"fmt"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

// Level is one step of the build guide.
type Level struct {
	Name    string
	Options Options
}

// Levels in the order in which you should make them pass.
var Levels = []Level{
	{"log", Options{Brokers: 1, Copies: 1, Time: 20, Partitions: 2, Producers: 5, Readers: 2, Rate: 20, Keep: 4000, Crashes: 1.5, Pauses: 2, Failures: 3}},
	{"consumers", Options{Brokers: 1, Copies: 1, Time: 20, Partitions: 4, Producers: 1, Readers: 1, Rate: 8, Members: 3, Quits: 1, Crashes: 5}},
	{"controller", Options{Brokers: 3, Copies: 3, Time: 20, Partitions: 6, Crashes: 1.5, Cuts: 3, Pauses: 3}},
	{"replication", Options{Brokers: 3, Copies: 3, Time: 20, Partitions: 2, Producers: 3, Readers: 1, Rate: 15, Crashes: 1.5, Cuts: 3, Pauses: 3, Gone: true}},
	{"producers", Options{Brokers: 3, Copies: 3, Time: 20, Partitions: 2, Producers: 3, Readers: 1, Rate: 15, Repeat: true, Keep: 3000, Crashes: 1.5, Cuts: 3, Pauses: 4}},
	{"everything", Options{Brokers: 5, Copies: 3, Time: 30, Partitions: 4, Producers: 2, Readers: 1, Rate: 10, Repeat: true, Keep: 5000, Members: 3, Quits: 3, Crashes: 1, Cuts: 3, Pauses: 3, Failures: 5, Gone: true}},
}

// Suite runs one level with many seeds. A failure names the seed. Repeat it with Run.
func Suite(t testing.TB, level string, seeds int, create New) {
	t.Helper()
	i := slices.IndexFunc(Levels, func(l Level) bool { return l.Name == level })
	if i < 0 {
		t.Fatalf("there is no level %q", level)
	}
	if err := repeatable(Levels[i].Options, create); err != nil {
		t.Fatalf("level %q: %v", level, err)
	}
	total, err := many(Levels[i].Options, seeds, create)
	if err != nil {
		t.Fatalf("level %q: %v", level, err)
	}
	t.Logf("%d runs: %v", seeds, total)
}

// repeatable runs one seed twice. A failure that you can't repeat is worth nothing.
func repeatable(o Options, create New) error {
	o.Seed = 1
	var sums [2]uint64
	for i := range sums {
		w := newWorld(o, create)
		if err := protect(o, func() error { w.run(); return w.problem }); err != nil {
			return nil // the error itself is more interesting, and it's found again in a moment
		}
		sums[i] = w.hash.Sum64()
	}
	if sums[0] != sums[1] {
		return fmt.Errorf("two runs with the same seed are different. Does your broker range over a map, ask for the time, or use another source of chance than Config.Rand?")
	}
	return nil
}

// many runs seeds 1 to n on all CPUs and returns the error with the smallest seed.
func many(o Options, n int, create New) (total Report, err error) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	next, failed := 0, n+1
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for {
				mu.Lock()
				next++
				seed := next
				stop := seed > n || seed > failed
				mu.Unlock()
				if stop {
					return
				}
				o := o
				o.Seed = uint64(seed)
				var r Report
				e := protect(o, func() (err error) { r, err = Run(o, create); return err })
				mu.Lock()
				total.add(r)
				if e != nil && seed < failed {
					failed, err = seed, e
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return total, err
}

// protect turns a panic of the broker into an error with the seed, and ends a run that hangs.
func protect(o Options, run func() error) (err error) {
	stuck := time.AfterFunc(realLimit, func() {
		panic(fmt.Sprintf("seed %d has taken %v of real time. Look for a loop in the broker that never ends", o.Seed, realLimit))
	})
	defer stuck.Stop()
	defer func() {
		if p := recover(); p != nil {
			buf := make([]byte, 4096)
			err = fmt.Errorf("seed %d: panic: %v\n%s", o.Seed, p, buf[:runtime.Stack(buf, false)])
		}
	}()
	return run()
}
