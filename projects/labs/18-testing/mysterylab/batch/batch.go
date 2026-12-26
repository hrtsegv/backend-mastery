// Package batch collects items and sends them together. It belongs to the checkpoint of
// Module 18: read it only when you've done Part B.
package batch

import (
	"sync"
	"time"
)

// FLAWED: do not copy (Batcher). Fixed is the repaired version.

// Batcher sends when max items have come together, or after wait at the latest. When Close
// returns, everything has been sent.
type Batcher struct {
	max  int
	wait time.Duration
	send func([]int)

	mu    sync.Mutex
	items []int
	timer *time.Timer
}

func New(max int, wait time.Duration, send func([]int)) *Batcher {
	return &Batcher{max: max, wait: wait, send: send}
}

func (b *Batcher) Add(item int) {
	b.mu.Lock()
	b.items = append(b.items, item)
	if len(b.items) == 1 {
		b.timer = time.AfterFunc(b.wait, b.flush)
	}
	full := len(b.items) >= b.max
	b.mu.Unlock()
	if full {
		b.flush()
	}
}

func (b *Batcher) flush() {
	b.mu.Lock()
	items := b.items
	b.items = nil
	b.mu.Unlock()
	if len(items) > 0 {
		b.send(items)
	}
}

func (b *Batcher) Close() {
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	b.flush()
}

// Fixed takes the items and sends them under one lock of its own. So whoever comes second
// waits until the first has sent, and Close can't overtake anybody.
//
// The lock is a channel and not a sync.Mutex because of the test: in a synctest bubble, the
// clock moves only when everybody is durably blocked, and waiting for a mutex doesn't count.
// With a mutex, one goroutine sleeps in send, the other waits for it, and the test hangs.
type Fixed struct {
	Batcher
	sending chan struct{}
}

func NewFixed(max int, wait time.Duration, send func([]int)) *Fixed {
	return &Fixed{Batcher: Batcher{max: max, wait: wait, send: send}, sending: make(chan struct{}, 1)}
}

func (b *Fixed) Add(item int) {
	b.mu.Lock()
	b.items = append(b.items, item)
	if len(b.items) == 1 {
		b.timer = time.AfterFunc(b.wait, b.flush)
	}
	full := len(b.items) >= b.max
	b.mu.Unlock()
	if full {
		b.flush()
	}
}

func (b *Fixed) flush() {
	b.sending <- struct{}{}
	defer func() { <-b.sending }()
	b.Batcher.flush()
}

func (b *Fixed) Close() {
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	b.flush()
}
