package main

import (
	"context"
	_ "embed"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

//go:embed gcra.lua
var gcra string

// real runs the central bucket on a real Redis: 32 clients ask as fast as they can,
// first with the script and then with a plain GET, to see what the script costs.
func real(addr string) {
	ctx := context.Background()
	c := redis.NewClient(&redis.Options{Addr: addr, PoolSize: 32})
	defer c.Close()
	script, key := redis.NewScript(gcra), "limitlab:customer-17"
	if err := c.Del(ctx, key).Err(); err != nil {
		fmt.Println("no Redis:", err)
		return
	}
	ask := func() bool {
		n, err := script.Run(ctx, c, []string{key}, 1_000_000/limit, burst, 1).Int()
		if err != nil {
			panic(err)
		}
		return n == 0
	}
	get := func() bool { return c.Get(ctx, key).Err() == nil }
	for _, v := range []struct {
		name string
		call func() bool
	}{{"script", ask}, {"plain GET", get}} {
		const clients, length = 32, 5 * time.Second
		var allowed, all atomic.Int64
		times, wg, start := make([][]time.Duration, clients), sync.WaitGroup{}, time.Now()
		for i := range clients {
			wg.Go(func() {
				for time.Since(start) < length {
					t := time.Now()
					if v.call() {
						allowed.Add(1)
					}
					all.Add(1)
					times[i] = append(times[i], time.Since(t))
				}
			})
		}
		wg.Wait()
		d := slices.Concat(times...)
		slices.Sort(d)
		fmt.Printf("%-10s %8.0f calls/s, p50 %v, p99 %v", v.name, float64(all.Load())/length.Seconds(), d[len(d)/2].Round(time.Microsecond), d[len(d)*99/100].Round(time.Microsecond))
		if v.name == "script" {
			fmt.Printf("; allowed in %v: %d (limit %.0f/s, burst %.0f)", length, allowed.Load(), limit, burst)
		}
		fmt.Println()
	}
	time.Sleep(200 * time.Millisecond)
	n, err := c.Exists(ctx, key).Result()
	fmt.Printf("keys left 200 ms after the last request: %d %v\n", n, err)
}
