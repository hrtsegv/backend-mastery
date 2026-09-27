// Command scopelab measures what lock scope does to a read-through cache.
// Three designs share one interface: the lock held across the fetch on a
// miss, the lock released during the fetch, and the lock released plus
// singleflight. Two workloads: steady traffic with occasional misses, and a
// thundering herd on one expired hot key.
//
//	go run ./05-go-concurrency/scopelab
package main

import (
	"flag"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

var fetchTime = flag.Duration("fetch", 5*time.Millisecond, "backend fetch latency on a miss")

type cache interface{ Get(k string) string }

// backend counts how many fetches actually reach it.
type backend struct{ calls atomic.Int64 }

func (b *backend) fetch(k string) string {
	b.calls.Add(1)
	time.Sleep(*fetchTime)
	return "v:" + k
}

// ---- A: the lock is held across the fetch ----------------------------------

type heldCache struct {
	mu sync.Mutex
	m  map[string]string
	b  *backend
}

func (c *heldCache) Get(k string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.m[k]; ok {
		return v
	}
	v := c.b.fetch(k) // every other Get -- hits included -- waits for this
	c.m[k] = v
	return v
}

// ---- B: the lock is released during the fetch ------------------------------

type releasedCache struct {
	mu sync.Mutex
	m  map[string]string
	b  *backend
}

func (c *releasedCache) Get(k string) string {
	c.mu.Lock()
	v, ok := c.m[k]
	c.mu.Unlock()
	if ok {
		return v
	}
	v = c.b.fetch(k) // no lock held: hits proceed; concurrent misses on k all fetch
	c.mu.Lock()
	c.m[k] = v
	c.mu.Unlock()
	return v
}

// ---- C: released, plus singleflight -----------------------------------------

type flightCache struct {
	mu sync.Mutex
	m  map[string]string
	b  *backend
	g  singleflight.Group
}

func (c *flightCache) Get(k string) string {
	c.mu.Lock()
	v, ok := c.m[k]
	c.mu.Unlock()
	if ok {
		return v
	}
	r, _, _ := c.g.Do(k, func() (any, error) { // one fetch per key in flight
		v := c.b.fetch(k)
		c.mu.Lock()
		c.m[k] = v
		c.mu.Unlock()
		return v, nil
	})
	return r.(string)
}

func build(kind string, b *backend, warm int) cache {
	m := make(map[string]string, warm)
	for i := range warm {
		k := strconv.Itoa(i)
		m[k] = "v:" + k
	}
	switch kind {
	case "held":
		return &heldCache{m: m, b: b}
	case "released":
		return &releasedCache{m: m, b: b}
	default:
		return &flightCache{m: m, b: b}
	}
}

var kinds = []struct{ kind, name string }{
	{"held", "A: lock held across fetch"},
	{"released", "B: lock released for fetch"},
	{"flight", "C: released + singleflight"},
}

func main() {
	flag.Parse()
	steady()
	herd()
}

// steady: 16 goroutines for 1 s; 99% of Gets hit a warm key, 1% ask for a
// key never seen before. Reports hit latency, which should be ~nothing.
func steady() {
	fmt.Printf("== steady: 16 goroutines, 1 s, 1%% misses, fetch %v ==\n\n", *fetchTime)
	fmt.Printf("%-28s %12s %12s %12s %10s\n", "design", "gets/s", "hit p50", "hit p99", "fetches")
	const warm = 10_000
	for _, k := range kinds {
		b := &backend{}
		c := build(k.kind, b, warm)
		var (
			wg    sync.WaitGroup
			total atomic.Int64
			mu    sync.Mutex
			hits  []time.Duration
			fresh atomic.Int64
		)
		deadline := time.Now().Add(time.Second)
		for g := range 16 {
			wg.Go(func() {
				var local []time.Duration
				i := g * 7919
				for time.Now().Before(deadline) {
					i++
					if i%100 == 0 {
						c.Get("new-" + strconv.FormatInt(fresh.Add(1), 10))
					} else {
						t := time.Now()
						c.Get(strconv.Itoa(i % warm))
						local = append(local, time.Since(t))
					}
					total.Add(1)
				}
				mu.Lock()
				hits = append(hits, local...)
				mu.Unlock()
			})
		}
		wg.Wait()
		sort.Slice(hits, func(i, j int) bool { return hits[i] < hits[j] })
		fmt.Printf("%-28s %12d %12v %12v %10d\n", k.name, total.Load(),
			hits[len(hits)/2].Round(100*time.Nanosecond),
			hits[len(hits)*99/100].Round(time.Microsecond), b.calls.Load())
	}
	fmt.Println()
}

// herd: 1,000 goroutines ask for one key that is not in the cache (it just
// expired) at the same moment.
func herd() {
	fmt.Printf("== herd: 1,000 concurrent Gets for one missing hot key ==\n\n")
	fmt.Printf("%-28s %12s %14s\n", "design", "fetches", "all served in")
	for _, k := range kinds {
		b := &backend{}
		c := build(k.kind, b, 0)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 1000 {
			wg.Go(func() { <-start; c.Get("hot") })
		}
		t := time.Now()
		close(start)
		wg.Wait()
		fmt.Printf("%-28s %12d %14v\n", k.name, b.calls.Load(), time.Since(t).Round(time.Millisecond))
	}
	fmt.Println()
}
