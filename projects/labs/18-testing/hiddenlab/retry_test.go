package main

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

// The first design can be tested as well, without a change and without waiting. Compare the
// time that the test takes with the time that it claims.
func TestDeliver(t *testing.T) {
	begin := time.Now()
	for _, course := range append(examples, []outcome{busy, silent, busy, delivered}) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			i := 0
			var last time.Duration
			err := deliver(t.Context(), func(ctx context.Context) (outcome, time.Duration) {
				last = time.Since(start)
				result := failed
				if i < len(course) {
					result = course[i]
				}
				i++
				switch result {
				case silent:
					<-ctx.Done()
				case busy:
					return result, comeBack
				}
				return result, 0
			})
			t.Logf("%-42s %d attempts, the last one after %4.1f s, %v", fmt.Sprint(course), i, last.Seconds(), err)
			if last > deadline {
				t.Logf("%42s ^ after the deadline", "")
			}
		})
	}
	t.Logf("real time: %v", time.Since(begin).Round(100*time.Microsecond))
}
