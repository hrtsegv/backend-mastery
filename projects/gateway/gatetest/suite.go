package gatetest

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Suite runs one level with seeds 1, 2, 3 ... and stops at the first error. A gateway is a
// concurrent program, so a seed fixes what customers and services do and when, but not the order
// of two things that happen at the same moment. If an error doesn't come back, run it again
// with -count 20.
func Suite(t *testing.T, level string, seeds int, open New) Report {
	t.Helper()
	if !slices.Contains(Levels, level) {
		t.Fatalf("there's no level %q. There are %q", level, Levels)
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		total Report
		next  int
		first = seeds + 1
		text  string
	)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for {
				mu.Lock()
				next++
				seed := next
				stop := seed > seeds || seed > first || t.Failed()
				mu.Unlock()
				if stop {
					return
				}
				rep, err := one(t, Options{Seed: uint64(seed), Level: level}, open)
				mu.Lock()
				total.add(rep)
				if err != nil && seed < first {
					first, text = seed, err.Error()
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if text != "" {
		t.Fatalf("level %s, seed %d:\n%s", level, first, text)
	}
	return total
}

func one(t *testing.T, o Options, open New) (rep Report, err error) {
	// Virtual time stands still while a goroutine waits for a mutex. If nobody ever unlocks it, for
	// example because of a panic in between that net/http has caught, a run would never end.
	stuck := time.AfterFunc(30*time.Second, func() {
		debug.SetTraceback("all")
		panic(fmt.Sprintf("level %s, seed %d: this run has taken 30 real seconds. Look for a goroutine below that waits in sync.Mutex.Lock, "+
			"or for one that's running without ever waiting", o.Level, o.Seed))
	})
	defer stuck.Stop()
	defer func() {
		if p := recover(); p != nil && err == nil {
			err = fmt.Errorf("the gateway has stopped, and some of its goroutines wait for ever (%v). Which one waits without a time limit?", p)
		}
	}()
	synctest.Test(t, func(t *testing.T) {
		defer func() {
			if p := recover(); p != nil {
				buf := make([]byte, 4000)
				err = fmt.Errorf("a panic: %v\n%s", p, buf[:runtime.Stack(buf, false)])
			}
		}()
		rep, err = Run(o, open)
	})
	return rep, err
}
