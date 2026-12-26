package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"testing"
	"testing/synctest"
	"time"
)

// The bubble notices goroutines that wait forever, without anybody asking. It panics, so this
// is only done on request: go test ./18-testing/soaklab -waiting
var withWaiting = flag.Bool("waiting", false, "also the leak that synctest finds by itself")

// Some leaks depend on requests, and some on time. In a bubble, 30 days pass as fast as the
// computer can handle the requests, and expiry works like in real life.
func TestAMonth(t *testing.T) {
	leaks := []leak{none, sessions}
	if *withWaiting {
		leaks = append(leaks, waiting)
	}
	for _, l := range leaks {
		begin := time.Now()
		synctest.Test(t, func(t *testing.T) {
			s := newService(l, "")
			r := rand.New(rand.NewPCG(1, 2))
			var at []string
			for day := 1; day <= 30; day++ {
				for range 24 * 60 { // one customer per minute
					s.request(t.Context(), fmt.Sprint("c", r.IntN(1e8)), mix(r, true))
					time.Sleep(time.Minute)
				}
				if day == 1 || day == 7 || day == 30 {
					at = append(at, fmt.Sprintf("day %d: %d", day, len(s.sessions)))
				}
			}
			t.Logf("%-10s sessions in memory: %v", leakNames[l], at)
		})
		t.Logf("%-10s 30 days in %v", leakNames[l], time.Since(begin).Round(time.Millisecond))
	}
}
