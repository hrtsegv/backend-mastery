package raftsim

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
)

// Level is one step of the build guide.
type Level struct {
	Name    string
	Options Options
}

// Levels in the order in which you should make them pass.
var Levels = []Level{
	{"elections", Options{Servers: 3, Time: 20, Delay: 0.002, Disk: 0.001, Pauses: 4, Commands: 0.5}},
	{"replication", Options{Servers: 3, Time: 20, Delay: 0.005, Disk: 0.001, Loss: 0.1, Repeat: 0.1, Partitions: 4, Pauses: 4, Commands: 20}},
	{"crashes", Options{Servers: 3, Time: 20, Delay: 0.005, Disk: 0.005, Loss: 0.05, Repeat: 0.05, Crashes: 1, Partitions: 5, Commands: 20}},
	{"reads", Options{Servers: 3, Time: 20, Delay: 0.005, Disk: 0.002, Loss: 0.05, Repeat: 0.05, Crashes: 4, Partitions: 3, Pauses: 3, Commands: 20, Reads: 100}},
	{"snapshots", Options{Servers: 3, Time: 20, Delay: 0.005, Disk: 0.002, Loss: 0.05, Repeat: 0.05, Crashes: 2, Partitions: 4, Commands: 50, Compact: 20}},
	{"everything", Options{Servers: 5, Time: 30, Delay: 0.010, Disk: 0.005, Loss: 0.1, Repeat: 0.1, Crashes: 1, Partitions: 3, Pauses: 3, Commands: 50, Reads: 100, Compact: 30}},
}

// Suite runs one level with many seeds. A failure names the seed. Repeat it with Run.
func Suite(t testing.TB, level string, seeds int, create New) {
	t.Helper()
	for _, l := range Levels {
		if l.Name == level {
			total, err := many(l.Options, seeds, func(o Options) (Report, error) { return Run(o, create) })
			if err != nil {
				t.Fatalf("level %q: %v", level, err)
			}
			t.Logf("%d runs: %v", seeds, total)
			return
		}
	}
	t.Fatalf("there is no level %q", level)
}

// many runs seeds 1 to n on all CPUs and returns the error with the smallest seed.
func many(o Options, n int, run func(Options) (Report, error)) (total Report, err error) {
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
				r, e := protect(o, run)
				mu.Lock()
				total.Leaders += r.Leaders
				total.Crashes += r.Crashes
				total.Partitions += r.Partitions
				total.Commands += r.Commands
				total.Confirmed += r.Confirmed
				total.Reads += r.Reads
				total.Restored += r.Restored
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

// protect turns a panic of the Node into an error with the seed.
func protect(o Options, run func(Options) (Report, error)) (r Report, err error) {
	defer func() {
		if p := recover(); p != nil {
			buf := make([]byte, 4096)
			err = fmt.Errorf("seed %d: panic: %v\n%s", o.Seed, p, buf[:runtime.Stack(buf, false)])
		}
	}()
	return run(o)
}
