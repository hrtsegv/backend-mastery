package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func hang(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }

func TestAttempt(t *testing.T) {
	broken := errors.New("broken")
	for _, c := range []struct {
		name     string
		deadline time.Duration
		op       func(call int, ctx context.Context) error
		calls    int
		took     time.Duration
		want     error
	}{
		{"succeeds at once", 4 * time.Second, func(int, context.Context) error { return nil }, 1, 0, nil},
		{"second call succeeds", 4 * time.Second, func(n int, ctx context.Context) error {
			if n == 1 {
				return hang(ctx)
			}
			return nil
		}, 2, time.Second, nil},
		{"all fail", 4 * time.Second, func(int, context.Context) error { return broken }, 3, 0, broken},
		{"deadline cuts the last attempt", 2500 * time.Millisecond, func(_ int, ctx context.Context) error { return hang(ctx) }, 3, 2500 * time.Millisecond, context.DeadlineExceeded},
		{"not begun without enough time", 2050 * time.Millisecond, func(_ int, ctx context.Context) error { return hang(ctx) }, 2, 2 * time.Second, context.DeadlineExceeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), c.deadline)
				defer cancel()
				calls, start := 0, time.Now()
				err := Attempt(ctx, 3, time.Second, 100*time.Millisecond, func(ctx context.Context) error {
					calls++
					return c.op(calls, ctx)
				})
				if calls != c.calls || time.Since(start) != c.took || !errors.Is(err, c.want) {
					t.Errorf("%d calls in %v, error %v; want %d calls in %v, error %v", calls, time.Since(start), err, c.calls, c.took, c.want)
				}
			})
		})
	}
}
