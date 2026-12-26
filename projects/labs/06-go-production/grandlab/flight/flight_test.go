package flight

import (
	"context"
	"errors"
	"flag"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The same tests run against every version:
//
//	go test -race ./06-go-production/grandlab/flight              # the fix: passes
//	go test ./06-go-production/grandlab/flight -impl flawed       # fails, on purpose
//	go test ./06-go-production/grandlab/flight -impl pr           # fails, on purpose
var impl = flag.String("impl", "fixed", "version under test: flawed, pr or fixed")

const (
	slots   = 2
	timeout = 2 * time.Second
)

func newGroup() Group {
	switch *impl {
	case "flawed":
		return NewFlawed()
	case "pr":
		return NewPR(slots)
	}
	return NewFixed(slots, timeout)
}

// try calls Do as net/http calls a handler: a panic ends the request and not the
// process.
func try(g Group, ctx context.Context, key string, f Fetch) (v []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errors.New("handler panicked")
		}
	}()
	return g.Do(ctx, key, f)
}

func ok(context.Context) ([]byte, error) { return []byte("value"), nil }

// mustReturn fails the test if f has not returned after d of the bubble's time.
// The clock is fake: it only advances when every goroutine is blocked, so a
// long d costs nothing and a loaded machine cannot make the test fail.
func mustReturn(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Errorf("%s: still blocked after %v", what, d)
	}
}

// bubble runs f with a fake clock. A goroutine that is still blocked when f
// returns is a leak, and synctest reports it by panicking; the panic would hide
// the other tests, so it becomes a failure here.
func bubble(t *testing.T, f func(t *testing.T)) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("goroutines left behind: %v", p)
		}
	}()
	synctest.Test(t, f)
}

// TestMerges is the test that existed: one fetch for many callers.
func TestMerges(t *testing.T) {
	bubble(t, func(t *testing.T) {
		g := newGroup()
		var fetches atomic.Int32
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() {
				v, err := g.Do(t.Context(), "k", func(context.Context) ([]byte, error) {
					fetches.Add(1)
					time.Sleep(50 * time.Millisecond)
					return []byte("value"), nil
				})
				if string(v) != "value" || err != nil {
					t.Errorf("Do = %q, %v", v, err)
				}
			})
		}
		wg.Wait()
		if n := fetches.Load(); n != 1 {
			t.Errorf("%d fetches, want 1", n)
		}
	})
}

// TestKeySurvivesPanic is the incident: a fetch panics while others wait.
func TestKeySurvivesPanic(t *testing.T) {
	bubble(t, func(t *testing.T) {
		g := newGroup()
		go try(g, t.Context(), "k", func(context.Context) ([]byte, error) {
			time.Sleep(time.Millisecond)
			panic("index out of range")
		})
		synctest.Wait() // the fetch is running
		mustReturn(t, time.Minute, "a caller that was waiting", func() {
			if _, err := try(g, t.Context(), "k", ok); err == nil {
				t.Error("a waiter got no error from a fetch that panicked")
			}
		})
		mustReturn(t, time.Minute, "a caller that came later", func() {
			if v, err := try(g, t.Context(), "k", ok); string(v) != "value" || err != nil {
				t.Errorf("later call = %q, %v; want the value", v, err)
			}
		})
	})
}

// TestCallerStopsWaiting: a caller whose context ends returns at once, although
// the fetch goes on.
func TestCallerStopsWaiting(t *testing.T) {
	bubble(t, func(t *testing.T) {
		g := newGroup()
		slow := func(context.Context) ([]byte, error) { time.Sleep(time.Second); return []byte("value"), nil }
		go try(g, t.Context(), "k", slow)
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := try(g, ctx, "k", slow)
		if waited := time.Since(start); waited != 100*time.Millisecond || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("returned after %v with %v; want 100ms and the caller's deadline", waited, err)
		}
		time.Sleep(time.Second) // let the fetch end
	})
}

// TestLeaderLeaves: the caller that started the fetch gives up. The others must
// still get the value.
func TestLeaderLeaves(t *testing.T) {
	bubble(t, func(t *testing.T) {
		g := newGroup()
		fetch := func(ctx context.Context) ([]byte, error) {
			select {
			case <-time.After(time.Second):
				return []byte("value"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		leader, leave := context.WithCancel(t.Context())
		go try(g, leader, "k", fetch)
		synctest.Wait()
		go func() { time.Sleep(100 * time.Millisecond); leave() }()
		if v, err := try(g, t.Context(), "k", fetch); string(v) != "value" || err != nil {
			t.Errorf("a second caller got %q, %v after the first one left", v, err)
		}
	})
}

// TestSlotsComeBack: failed fetches must not use up the limit. It checks the
// resource and not the result, after more failures than there are slots.
func TestSlotsComeBack(t *testing.T) {
	for name, bad := range map[string]Fetch{
		"error": func(context.Context) ([]byte, error) { return nil, errors.New("backend: 503") },
		"panic": func(context.Context) ([]byte, error) { panic("index out of range") },
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T) {
				g := newGroup()
				for i := range slots {
					try(g, t.Context(), string(rune('a'+i)), bad)
				}
				mustReturn(t, time.Minute, "a healthy key after the failures", func() {
					if v, err := try(g, t.Context(), "healthy", ok); string(v) != "value" || err != nil {
						t.Errorf("healthy key = %q, %v", v, err)
					}
				})
			})
		})
	}
}
