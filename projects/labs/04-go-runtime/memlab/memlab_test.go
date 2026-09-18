// The race-detector half of the lab. On a machine without a C toolchain
// (`go env CGO_ENABLED` = 0) `-race` is unavailable; run these in the Linux
// lab container:
//
//	docker run --rm -v "$PWD":/w -w /w bem-lab go test -race ./04-go-runtime/memlab/
package main

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestRacyCounter contains a deliberate data race. Without -race it passes or
// fails depending on scheduling; with -race it reports the race and fails.
// It exists to be run under the detector, which is the only reliable way to
// find this class of bug -- on amd64 the hardware hides most of them.
func TestRacyCounter(t *testing.T) {
	if testing.Short() {
		t.Skip("deliberate data race; run with -race")
	}
	n := 0
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 1000 {
				n++ //nolint // deliberate
			}
		})
	}
	wg.Wait()
	t.Logf("counter = %d (want 4000; the gap is lost updates)", n)
}

// TestRacyFlagRead races a plain bool between a writer and a reader. This one
// almost never produces a visibly wrong result on amd64 -- which is the point.
func TestRacyFlagRead(t *testing.T) {
	if testing.Short() {
		t.Skip("deliberate data race; run with -race")
	}
	var flag bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100000 {
			_ = flag //nolint // deliberate
		}
	}()
	flag = true //nolint // deliberate
	<-done
}

// --- what the correct read-mostly patterns cost ---

type cfg struct {
	Timeout time.Duration
	Retries int
}

var sinkCfg int

func BenchmarkConfigAtomicPointer(b *testing.B) {
	var p atomic.Pointer[cfg]
	p.Store(&cfg{Retries: 3})
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			sinkCfg = p.Load().Retries
		}
	})
}

func BenchmarkConfigRWMutex(b *testing.B) {
	var mu sync.RWMutex
	c := &cfg{Retries: 3}
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			mu.RLock()
			sinkCfg = c.Retries
			mu.RUnlock()
		}
	})
}

func BenchmarkConfigMutex(b *testing.B) {
	var mu sync.Mutex
	c := &cfg{Retries: 3}
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			mu.Lock()
			sinkCfg = c.Retries
			mu.Unlock()
		}
	})
}

// A per-goroutine copy: no sharing at all, for the ceiling.
func BenchmarkConfigLocalCopy(b *testing.B) {
	b.RunParallel(func(pb *testing.PB) {
		c := cfg{Retries: 3}
		for pb.Next() {
			sinkCfg = c.Retries
		}
	})
}
