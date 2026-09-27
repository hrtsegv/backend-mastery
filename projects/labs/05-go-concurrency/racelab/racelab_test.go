// Run under the race detector in the Linux lab container:
//
//	go test -race ./05-go-concurrency/racelab
//
// Two of these tests contain data races and the detector reports them. The
// third contains a race *condition* with no data race, and the detector is
// silent while the test still loses updates.
package main

import (
	"sync"
	"testing"
)

type config struct{ name string }

var (
	cfg     *config
	cfgInit bool
	cfgMu   sync.Mutex
)

// Double-checked locking with a plain flag: the unlocked read of cfgInit is a
// data race with the locked write, and a reader can see cfgInit==true before
// cfg is visible.
func getConfig() *config {
	if !cfgInit { // racy fast path
		cfgMu.Lock()
		if !cfgInit {
			cfg = &config{name: "prod"}
			cfgInit = true
		}
		cfgMu.Unlock()
	}
	return cfg
}

func TestDoubleCheckedLocking(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _ = getConfig().name })
	}
	wg.Wait()
}

func TestSharedAppend(t *testing.T) {
	var s []int
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 1000 {
				s = append(s, i)
			}
		})
	}
	wg.Wait()
	t.Logf("len = %d (want 4000)", len(s))
}

func TestSyncMapCheckThenAct(t *testing.T) {
	var m sync.Map
	m.Store("k", 0)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10_000 {
				v, _ := m.Load("k")
				m.Store("k", v.(int)+1)
			}
		})
	}
	wg.Wait()
	v, _ := m.Load("k")
	// Logged rather than failed, so `go test ./labs/...` stays green: the
	// point is that the updates are lost and -race stays silent.
	t.Logf("got %d, want 80000 -- lost updates, and no data race to report", v)
}
