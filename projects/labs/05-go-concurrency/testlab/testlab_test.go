package testlab

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// checkNoLeaks fails the test if it leaves goroutines behind. A standard-
// library stand-in for go.uber.org/goleak, which does this more carefully.
func checkNoLeaks(t *testing.T) {
	t.Helper()
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		if n := Leaked(before, time.Second); n > 0 {
			buf := make([]byte, 1<<20)
			t.Errorf("%d goroutine(s) leaked:\n%s", n, buf[:runtime.Stack(buf, true)])
		}
	})
}

// The sleep-free version of the flaky assertion: synctest.Wait returns when
// every goroutine in the bubble is durably blocked -- here, when the owner
// goroutine has applied the increment and is waiting for the next one.
func TestCounter_Synctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewCounter()
		defer c.Close()
		c.Inc()
		synctest.Wait()
		if got := c.Value(); got != 1 {
			t.Fatalf("Value() = %d, want 1", got)
		}
	})
}

func TestCounter_NoLeaks(t *testing.T) {
	checkNoLeaks(t)
	c := NewCounter()
	c.Inc()
	c.Close()
}

// The leak check must itself catch a leak -- test the test. The first version
// compared runtime.NumGoroutine before and after, and failed once in 1,500
// -race runs with "Leaked = 0": the baseline had counted a goroutine from the
// previous test that exited a moment later. Counting goroutines by what they
// are running is immune to that.
func TestLeakCheckCatchesALeak(t *testing.T) {
	const owner = "testlab.NewCounter.func1"
	base := Running(owner)
	c := NewCounter() // not closed yet: a leak, as far as a check can tell
	if n := Running(owner) - base; n != 1 {
		t.Fatalf("Running(%s) rose by %d, want 1", owner, n)
	}
	c.Close()
	// Close returns once the goroutine has signalled done; it may still be on
	// its way out. "Eventually zero" is the right assertion: it converges
	// unless there is a real leak, and then it fails after the deadline.
	deadline := time.Now().Add(time.Second)
	for Running(owner)-base != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("after Close, Running(%s) still %d above base", owner, Running(owner)-base)
		}
		time.Sleep(time.Millisecond)
	}
}

// Documents the bug deterministically: a barrier in the seam makes both
// withdrawals pass the balance check before either acts -- the interleaving
// the scheduler almost never produces. No timeout: the barrier waits for
// both, so the outcome does not depend on how fast anything is scheduled.
func TestWithdrawBuggy_ForcedInterleavingOverdraws(t *testing.T) {
	a := NewAccount(100)
	var arrived atomic.Int32
	release := make(chan struct{})
	a.afterCheck = func() {
		if arrived.Add(1) == 2 {
			close(release)
		}
		<-release
	}
	var wg sync.WaitGroup
	wg.Go(func() { a.WithdrawBuggy(80) })
	wg.Go(func() { a.WithdrawBuggy(80) })
	wg.Wait()
	if a.Balance() >= 0 {
		t.Fatalf("expected the forced interleaving to overdraw, balance = %d", a.Balance())
	}
}

// The regression test for the fix. The seam cannot force both goroutines
// between check and act -- that is the fix -- so it measures instead: it
// counts how many are inside that window at once, and holds the window open
// to give the other goroutine every chance to get in. The assertion does not
// depend on timing; the pause only makes a regression more likely to show.
func TestWithdraw_CheckAndActAreAtomic(t *testing.T) {
	a := NewAccount(100)
	var inside, maxInside atomic.Int32
	a.afterCheck = func() {
		n := inside.Add(1)
		for {
			m := maxInside.Load()
			if n <= m || maxInside.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		inside.Add(-1)
	}
	var wg sync.WaitGroup
	var ok atomic.Int32
	for range 2 {
		wg.Go(func() {
			if a.Withdraw(80) {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if maxInside.Load() != 1 || a.Balance() != 20 || ok.Load() != 1 {
		t.Fatalf("max %d inside check-to-act, balance %d, %d successes; want 1, 20, 1",
			maxInside.Load(), a.Balance(), ok.Load())
	}
}
