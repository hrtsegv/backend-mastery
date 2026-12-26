// Package flight merges concurrent fetches of the same key, so that a popular
// key costs its backend one call and not one per request. It holds the three
// versions of the Stage 2 grand checkpoint: the one that caused the incident,
// the pull request that was meant to fix it, and the one that did.
//
// SPOILER: read it only after the parts of the checkpoint that show the code.
package flight

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// Fetch loads the value of one key.
type Fetch func(ctx context.Context) ([]byte, error)

// Group merges concurrent calls of Do that have the same key.
type Group interface {
	Do(ctx context.Context, key string, fetch Fetch) ([]byte, error)
}

type call struct {
	done chan struct{} // closed when val and err are final
	val  []byte
	err  error
}

// ---- 1. the incident ----

// Flawed is the version that caused the incident.
type Flawed struct {
	mu    sync.Mutex
	calls map[string]*call
}

func NewFlawed() *Flawed { return &Flawed{calls: map[string]*call{}} }

// FLAWED: do not copy
func (g *Flawed) Do(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	g.mu.Lock()
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		<-c.done // someone is already fetching this key
		return c.val, c.err
	}
	c := &call{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	c.val, c.err = fetch(ctx)

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()
	close(c.done)
	return c.val, c.err
}

// Forget drops a key by hand, as the operator tried during the incident.
func (g *Flawed) Forget(key string) {
	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()
}

// ---- 2. the pull request ----

// ErrBusy is returned to a caller that waited too long for someone else's fetch.
var ErrBusy = errors.New("flight: timed out waiting for another caller")

// PR is the version that the pull request proposed.
type PR struct {
	mu    sync.Mutex
	calls map[string]*call
	slots chan struct{} // one element per running fetch
}

func NewPR(maxFetches int) *PR {
	return &PR{calls: map[string]*call{}, slots: make(chan struct{}, maxFetches)}
}

// FLAWED: do not copy
func (g *PR) Do(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	g.mu.Lock()
	c, ok := g.calls[key]
	if !ok {
		c = &call{done: make(chan struct{})}
		g.calls[key] = c
		go g.run(ctx, key, c, fetch)
	}
	g.mu.Unlock()

	select {
	case <-c.done:
		return c.val, c.err
	case <-time.After(5 * time.Second):
		return nil, ErrBusy
	}
}

// FLAWED: do not copy
func (g *PR) run(ctx context.Context, key string, c *call, fetch Fetch) {
	defer func() {
		if p := recover(); p != nil {
			c.err = errors.New("flight: fetch failed")
		}
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()

	g.slots <- struct{}{} // at most cap(g.slots) fetches at once
	val, err := fetch(ctx)
	if err != nil {
		c.err = err
		return
	}
	<-g.slots
	c.val = val
}

// ---- 3. the fix ----

// Fixed is the version that replaced both.
type Fixed struct {
	mu      sync.Mutex
	calls   map[string]*call
	slots   chan struct{}
	timeout time.Duration // of one fetch, whoever is waiting for it
}

func NewFixed(maxFetches int, timeout time.Duration) *Fixed {
	return &Fixed{calls: map[string]*call{}, slots: make(chan struct{}, maxFetches), timeout: timeout}
}

func (g *Fixed) Do(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	g.mu.Lock()
	c, ok := g.calls[key]
	if !ok {
		c = &call{done: make(chan struct{})}
		g.calls[key] = c
		// The fetch belongs to every caller that waits for it, so no single
		// caller's cancellation may end it. Its own timeout does.
		go g.run(context.WithoutCancel(ctx), key, c, fetch)
	}
	g.mu.Unlock()

	select {
	case <-c.done:
		return c.val, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *Fixed) run(ctx context.Context, key string, c *call, fetch Fetch) {
	// First statement, so that it runs whatever happens below: every waiter is
	// released and the key is free again after a value, an error or a panic.
	defer func() {
		if p := recover(); p != nil {
			slog.Error("flight: fetch panicked", "key", key, "panic", p, "stack", string(debug.Stack()))
			c.val, c.err = nil, fmt.Errorf("flight: fetch of %q panicked: %v", key, p)
		}
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()

	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	case <-ctx.Done():
		c.err = ctx.Err()
		return
	}
	c.val, c.err = fetch(ctx)
}
