package batch

import (
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type batcher interface {
	Add(int)
	Close()
}

func create(max int, wait time.Duration, send func([]int)) batcher {
	if os.Getenv("BATCH") == "flawed" { // mysterylab sets it
		return New(max, wait, send)
	}
	return NewFixed(max, wait, send)
}

// The test from the checkpoint.
func TestCloseSendsEverything(t *testing.T) {
	var mu sync.Mutex
	var got []int
	b := create(100, 3*time.Millisecond, func(items []int) {
		time.Sleep(time.Millisecond) // like a call over the network
		mu.Lock()
		got = append(got, items...)
		mu.Unlock()
	})
	for i := range 250 {
		b.Add(i)
	}
	b.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 250 {
		t.Errorf("%d of 250 items were sent", len(got))
	}
}

// The same question without chance: Close comes at every moment around the timer.
func TestCloseAtEveryMoment(t *testing.T) {
	const step = 250 * time.Microsecond
	var lost []time.Duration
	for wait := time.Duration(0); wait <= 14*time.Millisecond; wait += step {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			sent := 0
			b := create(100, 10*time.Millisecond, func(items []int) {
				time.Sleep(time.Millisecond)
				mu.Lock()
				sent += len(items)
				mu.Unlock()
			})
			b.Add(1)
			time.Sleep(wait)
			b.Close()
			mu.Lock()
			if sent != 1 {
				lost = append(lost, wait)
			}
			mu.Unlock()
			time.Sleep(time.Second) // let the timer's goroutine end
		})
	}
	if lost != nil {
		t.Errorf("Close returns before everything is sent, if it's called after %v", lost)
	}
}
