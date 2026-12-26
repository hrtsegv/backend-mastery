// Command stampedelab lets one popular key expire again and again, and compares
// five ways to load it. Ten "instances" share a real Redis. The database is
// simulated: a query takes 100 ms, and 20 can run at the same time.
//
//	go run ./09-caching/stampedelab   # 35 seconds
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

const (
	instances = 10
	rate      = 2_000 // requests per second for this one key
	ttl       = time.Second
	queryTime = 100 * time.Millisecond
	length    = 6 * time.Second
)

var (
	ctx   = context.Background()
	check = cachelab.Check
	rdb   = redis.NewClient(&redis.Options{Addr: cachelab.Redis, PoolSize: 100})
)

type database struct {
	slots   chan struct{}
	queries atomic.Int64
}

// entry is what the cache stores: the value (here, when it was read), how long
// loading it took, and when it should be considered old.
type entry struct {
	Read    time.Time
	Took    time.Duration
	Expires time.Time
}

func (d *database) query() entry {
	d.queries.Add(1)
	start := time.Now()
	d.slots <- struct{}{} // wait for a free connection
	defer func() { <-d.slots }()
	read := time.Now()
	time.Sleep(queryTime)
	return entry{Read: read, Took: time.Since(start), Expires: time.Now().Add(ttl)}
}

func get(key string) (e entry, found bool) {
	b, err := rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return e, false
	}
	check(err)
	check(json.Unmarshal(b, &e))
	return e, true
}

func put(key string, e entry, keep time.Duration) {
	check(rdb.Set(ctx, key, cachelab.Must(json.Marshal(e)), keep).Err())
}

type instance struct{ flight singleflight.Group }

type method struct {
	name string
	get  func(d *database, in *instance, key string) entry
}

var methods = []method{
	{"nothing", func(d *database, _ *instance, key string) entry {
		e, ok := get(key)
		if !ok {
			e = d.query()
			put(key, e, ttl)
		}
		return e
	}},
	{"single-flight in each instance", func(d *database, in *instance, key string) entry {
		if e, ok := get(key); ok {
			return e
		}
		v, _, _ := in.flight.Do(key, func() (any, error) {
			e := d.query()
			put(key, e, ttl)
			return e, nil
		})
		return v.(entry)
	}},
	{"one loader for all (lock in Redis)", func(d *database, _ *instance, key string) entry {
		for {
			if e, ok := get(key); ok {
				return e
			}
			if cachelab.Must(rdb.SetNX(ctx, key+":lock", 1, 2*time.Second).Result()) {
				// Look again: the previous holder may have stored the value after our
				// first look and before we got the lock.
				e, ok := get(key)
				if !ok {
					e = d.query()
					put(key, e, ttl)
				}
				check(rdb.Del(ctx, key+":lock").Err())
				return e
			}
			time.Sleep(10 * time.Millisecond)
		}
	}},
	{"early refresh by chance (XFetch)", func(d *database, _ *instance, key string) entry {
		e, ok := get(key)
		early := time.Duration(-float64(e.Took) * math.Log(1-rand.Float64()))
		if !ok || time.Now().Add(early).After(e.Expires) {
			e = d.query()
			put(key, e, ttl)
		}
		return e
	}},
	{"serve the old value while one refreshes", func(d *database, _ *instance, key string) entry {
		e, ok := get(key)
		if !ok { // only at the very beginning
			e = d.query()
			put(key, e, 10*ttl)
			return e
		}
		if time.Now().After(e.Expires) && cachelab.Must(rdb.SetNX(ctx, key+":lock", 1, 2*time.Second).Result()) {
			go func() {
				put(key, d.query(), 10*ttl) // kept longer than it counts as fresh
				check(rdb.Del(ctx, key+":lock").Err())
			}()
		}
		return e
	}},
}

func hotKey() {
	fmt.Printf("1. one key, %d requests/s, TTL %v, a query takes %v, %d instances, %v\n\n", rate, ttl, queryTime, instances, length)
	fmt.Printf("   %-42s %8s %10s %10s %10s %12s\n", "", "queries", "p50", "p99", "slowest", "oldest value")
	for i, m := range methods {
		key := fmt.Sprintf("hot:%d", i)
		check(rdb.Del(ctx, key, key+":lock").Err())
		d, ins := &database{slots: make(chan struct{}, 20)}, make([]instance, instances)
		keep := ttl
		if i == len(methods)-1 {
			keep = 10 * ttl // the last method needs the old value to stay
		}
		put(key, d.query(), keep)
		d.queries.Store(0)
		var (
			mu     sync.Mutex
			took   []time.Duration
			oldest time.Duration
			wg     sync.WaitGroup
		)
		begin := time.Now()
		for n := 0; ; n++ {
			at := begin.Add(time.Duration(n) * time.Second / rate)
			if at.Sub(begin) > length {
				break
			}
			time.Sleep(time.Until(at))
			wg.Go(func() {
				t := time.Now()
				e := m.get(d, &ins[n%instances], key)
				el, age := time.Since(t), time.Since(e.Read)
				mu.Lock()
				took, oldest = append(took, el), max(oldest, age)
				mu.Unlock()
			})
		}
		wg.Wait()
		fmt.Printf("   %-42s %8d %7.1f ms %7.1f ms %7.1f ms %9.2f s\n", m.name, d.queries.Load(), ms(cachelab.Pct(took, .5)), ms(cachelab.Pct(took, .99)), ms(cachelab.Pct(took, 1)), oldest.Seconds())
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// deploy calculates, in virtual time, the database load after a deployment that
// fills a cache with many keys at once.
func deploy() {
	const keys, perSecond, ttl = 20_000, 5_000.0, 60.0
	fmt.Printf("\n2. %d keys loaded at the same moment with a TTL of %.0f s, %.0f requests/s: database queries per second\n", keys, ttl, perSecond)
	at := []int{30, 58, 59, 60, 61, 62, 65, 70, 90, 119, 120, 121, 122, 180, 181, 240, 241}
	fmt.Printf("   %-18s", "second")
	for _, s := range at {
		fmt.Printf("%6d", s)
	}
	fmt.Print("   peak")
	z := cachelab.NewZipf(keys, 0.6)
	for _, jitter := range []float64{0, 0.1, 0.5} {
		r := cachelab.Rand(2)
		life := func() float64 { return ttl * (1 - jitter*r.Float64()) }
		expires, queries := make([]float64, keys), make([]int, 300)
		for k := range expires {
			expires[k] = life()
		}
		for now := 0.0; now < 299; now += r.ExpFloat64() / perSecond {
			if k := z.Next(r); expires[k] <= now {
				queries[int(now)]++
				expires[k] = now + life()
			}
		}
		fmt.Printf("\n   TTL shortened by up to %2.0f%%", 100*jitter)
		fmt.Printf("\n   %-18s", "")
		for _, s := range at {
			fmt.Printf("%6d", queries[s])
		}
		fmt.Printf("%7d", slices.Max(queries))
	}
	fmt.Println()
}

func main() {
	hotKey()
	deploy()
}
