// Package prices is pull request 1 of the chapter about code review, after the change.
//
// FLAWED: do not copy. The proofs are in prices_test.go. Review it first.
package prices

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

type Price struct {
	SKU   string
	Cents int64
}

// Load asks the pricing service.
type Load func(ctx context.Context, sku string) (Price, error)

type entry struct {
	price      *Price
	fetched    time.Time
	refreshing bool
}

// Cache answers at once with what it has, and refreshes it in the background when it's older than ttl.
type Cache struct {
	load  Load
	ttl   time.Duration
	now   func() time.Time
	group sync.WaitGroup

	mu      sync.RWMutex
	entries map[string]*entry
	hits    int64
}

func New(load Load, ttl time.Duration, now func() time.Time) *Cache {
	return &Cache{load: load, ttl: ttl, now: now, entries: map[string]*entry{}}
}

func (c *Cache) Get(ctx context.Context, sku string) (*Price, error) {
	c.mu.RLock()
	e, ok := c.entries[sku]
	if ok {
		c.hits++
		price, old := e.price, c.now().Sub(e.fetched) > c.ttl
		c.mu.RUnlock()
		if old {
			c.refresh(ctx, sku)
		}
		return price, nil
	}
	c.mu.RUnlock()

	p, err := c.load(ctx, sku)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[sku] = &entry{price: &p, fetched: c.now()}
	return &p, nil
}

// refresh loads the price again, at most once at a time per SKU.
func (c *Cache) refresh(ctx context.Context, sku string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[sku]
	if e.refreshing {
		return
	}
	e.refreshing = true
	c.group.Go(func() {
		// The request may be over before we are.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		p, err := c.load(ctx, sku)
		if err != nil {
			slog.Warn("refresh failed", "sku", sku, "error", err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.entries[sku] = &entry{price: &p, fetched: c.now()}
	})
}

// Hits is for the metrics.
func (c *Cache) Hits() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hits
}

// Wait is for tests and for the shutdown.
func (c *Cache) Wait() { c.group.Wait() }
