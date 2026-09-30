// Package testlab holds two small components with concurrency behaviour
// worth testing, and a leak check built from the standard library.
package testlab

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Counter applies increments asynchronously in an owner goroutine; Value is
// eventually consistent with Inc. Tests that "wait a bit" before asserting
// on Value are the classic flaky test.
type Counter struct {
	incs chan int64
	v    atomic.Int64
	done chan struct{}
}

func NewCounter() *Counter {
	c := &Counter{incs: make(chan int64, 64), done: make(chan struct{})}
	go func() {
		defer close(c.done)
		for d := range c.incs {
			c.v.Add(d)
		}
	}()
	return c
}

func (c *Counter) Inc()         { c.incs <- 1 }
func (c *Counter) Value() int64 { return c.v.Load() }
func (c *Counter) Close()       { close(c.incs); <-c.done }

// Account has a check-then-act bug in WithdrawBuggy (Chapter 8). afterCheck
// is a test seam: nil in production, a barrier in a test that forces the rare
// interleaving on every run.
type Account struct {
	mu         sync.Mutex
	balance    int
	afterCheck func()
}

func NewAccount(balance int) *Account { return &Account{balance: balance} }

func (a *Account) Balance() int { a.mu.Lock(); defer a.mu.Unlock(); return a.balance }

// SetAfterCheckForTest installs the test seam. Exported only so the lab's
// command can use it; in real code the seam is set from a _test.go file in
// the same package.
func (a *Account) SetAfterCheckForTest(f func()) { a.afterCheck = f }

func (a *Account) WithdrawBuggy(n int) bool {
	a.mu.Lock()
	ok := a.balance >= n
	a.mu.Unlock()
	if a.afterCheck != nil {
		a.afterCheck()
	}
	if !ok {
		return false
	}
	a.mu.Lock()
	a.balance -= n
	a.mu.Unlock()
	return true
}

func (a *Account) Withdraw(n int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.afterCheck != nil {
		a.afterCheck() // the seam exists, but nothing can run between check and act
	}
	if a.balance < n {
		return false
	}
	a.balance -= n
	return true
}

// Running counts goroutines whose stack contains fn (a function name such as
// "testlab.NewCounter.func1"). Unlike comparing runtime.NumGoroutine before
// and after, it is not fooled by unrelated goroutines that happen to be
// starting or exiting at the same moment -- the flaw that made this lab's
// own first leak test fail once in 1,500 runs.
func Running(fn string) int {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	count := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, fn) {
			count++
		}
	}
	return count
}

// Leaked waits up to wait for the goroutine count to fall back to before, and
// returns how many goroutines are still above it. A coarse check: good for a
// test's cleanup, too coarse to assert exact counts (see Running).
func Leaked(before int, wait time.Duration) int {
	deadline := time.Now().Add(wait)
	for {
		n := runtime.NumGoroutine() - before
		if n <= 0 || time.Now().After(deadline) {
			return max(n, 0)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
