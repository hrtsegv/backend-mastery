package main

import (
	"context"
	"errors"
	"time"
)

// Attempt calls op up to n times, each for at most `each`, and never beyond the deadline
// in ctx. It doesn't begin an attempt that has less than `least` left. The simulation has
// its own version in virtual time. This is the real one, from Chapter 6.
func Attempt(ctx context.Context, n int, each, least time.Duration,
	op func(context.Context) error) error {
	var err error
	for range n {
		if end, ok := ctx.Deadline(); ok && time.Until(end) < least {
			return errors.Join(context.DeadlineExceeded, err)
		}
		// The earlier of the two limits wins.
		attempt, cancel := context.WithTimeout(ctx, each)
		err = op(attempt)
		cancel()
		if err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}
