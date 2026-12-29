// Command redislab shows what "Redis executes one command at a time" means for
// everybody who is connected to it.
//
//	go run ./09-caching/redislab      # 20 seconds
package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

var (
	ctx   = context.Background()
	check = cachelab.Check
	rdb   = redis.NewClient(&redis.Options{Addr: cachelab.Redis, PoolSize: 20, ReadTimeout: time.Minute})
)

// readers runs 8 clients that each want to send a GET every millisecond, while
// another client repeats other, with a pause of 250 ms in between. The time of a GET is
// counted from the moment at which it should have been sent. Otherwise a client
// that is stuck would send nothing, and the stall would count as one slow request.
//
// The last column is a control: a goroutine that wakes up every millisecond and never
// talks to Redis. If it is late as well, the machine has paused, and not Redis.
func readers(name string, other func()) {
	var (
		mu       sync.Mutex
		took     []time.Duration
		cost     []time.Duration
		control  time.Duration
		wg, bg   sync.WaitGroup
		stop     = make(chan struct{})
		duration = 3 * time.Second
	)
	if other != nil {
		bg.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(250 * time.Millisecond):
					t := time.Now()
					other()
					cost = append(cost, time.Since(t))
				}
			}
		})
	}
	for range 8 {
		wg.Go(func() {
			var mine []time.Duration
			start := time.Now()
			for due := start; due.Sub(start) < duration; due = due.Add(time.Millisecond) {
				time.Sleep(time.Until(due))
				check(rdb.Get(ctx, "small").Err())
				mine = append(mine, time.Since(due))
			}
			mu.Lock()
			took = append(took, mine...)
			mu.Unlock()
		})
	}
	wg.Go(func() {
		start := time.Now()
		for due := start; due.Sub(start) < duration; due = due.Add(time.Millisecond) {
			time.Sleep(time.Until(due))
			control = max(control, time.Since(due))
		}
	})
	wg.Wait()
	close(stop)
	bg.Wait()
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	fmt.Printf("  %-44s %7.1f ms | %6.2f ms %6.2f ms %6.1f ms | %5.1f ms\n", name, ms(cachelab.Pct(cost, .5)), ms(cachelab.Pct(took, .5)), ms(cachelab.Pct(took, .99)), ms(cachelab.Pct(took, 1)), ms(control))
}

func main() {
	check(rdb.FlushAll(ctx).Err())
	check(rdb.Set(ctx, "small", "x", 0).Err())
	fill := func(n int, f func(p redis.Pipeliner, i int)) {
		for i := 0; i < n; i += 10_000 {
			_, err := rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
				for j := range 10_000 {
					f(p, i+j)
				}
				return nil
			})
			check(err)
		}
	}
	fill(1_000_000, func(p redis.Pipeliner, i int) { p.Set(ctx, fmt.Sprintf("key:%d", i), i, 0) })
	fill(300_000, func(p redis.Pipeliner, i int) { p.SAdd(ctx, "members", fmt.Sprintf("member:%d", i)) })
	refill := func(name string) {
		fill(200_000, func(p redis.Pipeliner, i int) { p.HSet(ctx, name, fmt.Sprintf("field:%d", i), i) })
	}

	fmt.Printf("  %-44s %10s | %-29s | %s\n", "", "it takes", "GETs of 8 other clients:", "control:")
	fmt.Printf("  %-44s %10s | %9s %9s %9s | %8s\n", "running at the same time, 250 ms apart", "", "p50", "p99", "slowest", "no Redis")
	readers("nothing", nil)
	readers("KEYS user:* (1 million keys, no match)", func() { check(rdb.Keys(ctx, "user:*").Err()) })
	readers("the same search with SCAN, 1,000 per step", func() {
		for cursor := uint64(0); ; {
			_, next, err := rdb.Scan(ctx, cursor, "user:*", 1000).Result()
			check(err)
			if cursor = next; cursor == 0 {
				return
			}
		}
	})
	readers("SMEMBERS of a set with 300,000 members", func() { check(rdb.SMembers(ctx, "members").Err()) })
	readers("a Lua script that counts to 5 million", func() {
		check(rdb.Eval(ctx, `local n = 0; for i = 1, 5000000 do n = n + 1 end; return n`, nil).Err())
	})
	refill("h")
	t := time.Now()
	check(rdb.Del(ctx, "h").Err())
	fmt.Printf("\n  DEL of a hash with 200,000 fields blocks for %.1f ms", float64(time.Since(t).Microseconds())/1000)
	refill("h")
	t = time.Now()
	check(rdb.Unlink(ctx, "h").Err())
	fmt.Printf(", UNLINK for %.1f ms\n", float64(time.Since(t).Microseconds())/1000)

	fmt.Println("\n  the slow log keeps the evidence (SLOWLOG GET 3):")
	for _, e := range cachelab.Must(rdb.SlowLogGet(ctx, 3).Result()) {
		fmt.Printf("    %-60.60s %6.1f ms\n", fmt.Sprint(e.Args), float64(e.Duration.Microseconds())/1000)
	}
	check(rdb.FlushAll(ctx).Err())
}
