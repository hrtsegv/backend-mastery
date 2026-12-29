package main

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// batcher flushes whatever it has every interval, or when it reaches max.
type batcher struct {
	mu      sync.Mutex
	pending []int
	flushed [][]int
}

// batches returns the batches flushed so far. The test needs the lock too:
// a later tick of the batcher takes it, and the race detector knows nothing
// about the fake clock that keeps the two apart.
func (b *batcher) batches() [][]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.flushed
}

func (b *batcher) run(in <-chan int, interval time.Duration, max int, done <-chan struct{}) {
	t := time.NewTicker(interval)
	defer t.Stop()
	flush := func() {
		b.mu.Lock()
		if len(b.pending) > 0 {
			b.flushed = append(b.flushed, b.pending)
			b.pending = nil
		}
		b.mu.Unlock()
	}
	for {
		select {
		case x := <-in:
			b.mu.Lock()
			b.pending = append(b.pending, x)
			full := len(b.pending) >= max
			b.mu.Unlock()
			if full {
				flush()
			}
		case <-t.C:
			flush()
		case <-done:
			flush()
			return
		}
	}
}

// Tests a time-dependent component over an hour of simulated time. Inside the
// bubble time.Now, Sleep, and tickers use a fake clock that advances only
// when every goroutine is durably blocked, so this runs in milliseconds.
func TestBatcherFlushesOnInterval(t *testing.T) {
	real := time.Now()
	synctest.Test(t, func(t *testing.T) {
		b := &batcher{}
		in := make(chan int)
		done := make(chan struct{})
		go b.run(in, 100*time.Millisecond, 1000, done)

		start := time.Now()
		for i := range 3 {
			in <- i
		}
		time.Sleep(99 * time.Millisecond)
		synctest.Wait()
		if got := b.batches(); len(got) != 0 {
			t.Fatalf("flushed before the interval: %v", got)
		}
		time.Sleep(time.Millisecond) // the 100 ms tick
		synctest.Wait()
		if got := b.batches(); len(got) != 1 || len(got[0]) != 3 {
			t.Fatalf("want one batch of 3 at 100 ms, got %v", got)
		}

		time.Sleep(time.Hour) // an hour of idle ticks: nothing to flush
		synctest.Wait()
		if got := b.batches(); len(got) != 1 {
			t.Fatalf("idle ticks produced empty batches: %d", len(got))
		}
		close(done)
		t.Logf("simulated %v", time.Since(start))
	})
	t.Logf("real time taken: %v", time.Since(real))
}
