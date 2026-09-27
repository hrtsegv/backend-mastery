// Package vetme contains concurrency mistakes that go vet reports without
// running anything. It lives under testdata so it is not part of the build.
package vetme

import "sync"

type Counter struct {
	mu sync.Mutex
	n  int
}

// Value receiver: each call locks a COPY of the mutex.
func (c Counter) Inc() {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
}

func Spawn(n int) {
	var wg sync.WaitGroup
	for range n {
		go func() {
			wg.Add(1) // Add inside the goroutine: races with Wait
			defer wg.Done()
		}()
	}
	wg.Wait()
}
