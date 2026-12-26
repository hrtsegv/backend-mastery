// Command memlab measures what a cached entry really costs: in the Go heap, for
// the garbage collector, in Redis and in Memcached.
//
//	go run ./09-caching/memlab        # 15 seconds, needs 1 GB of memory
package main

import (
	"bufio"
	"container/list"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/maypok86/otter/v2"
	"github.com/redis/go-redis/v9"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

const (
	entries   = 1_000_000
	valueSize = 100
)

var check = cachelab.Check

func key(i int) string { return fmt.Sprintf("user:%08d", i) } // 13 bytes

func value(i int) []byte {
	b := make([]byte, valueSize)
	binary.LittleEndian.PutUint64(b, uint64(i))
	return b
}

type item struct {
	key     string
	value   []byte
	expires time.Time
}

// inGo builds a cache, and reports heap bytes per entry and the CPU time of one
// garbage collection that has to look at it.
func inGo(name string, build func() any) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	c := build()
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&after)
	best := time.Hour
	for range 5 {
		t := time.Now()
		runtime.GC()
		best = min(best, time.Since(t))
	}
	runtime.KeepAlive(c)
	fmt.Printf("  %-46s %6d B   %8.1f ms\n", name, (after.HeapAlloc-before.HeapAlloc)/entries, float64(best.Microseconds())/1000)
}

func main() {
	data := 13 + valueSize
	fmt.Printf("%d entries, keys of 13 bytes, values of %d bytes: %d bytes of data each\n\n", entries, valueSize, data)
	fmt.Printf("  %-46s %8s   %11s\n", "in the Go heap", "per entry", "one GC cycle")
	inGo("map[string][]byte", func() any {
		m := map[string][]byte{}
		for i := range entries {
			m[key(i)] = value(i)
		}
		return m
	})
	inGo("LRU: map, list, expiry time", func() any {
		m, l := map[string]*list.Element{}, list.New()
		for i := range entries {
			k := key(i)
			m[k] = l.PushFront(&item{k, value(i), time.Now()})
		}
		return []any{m, l}
	})
	inGo("otter (W-TinyLFU, with expiry)", func() any {
		c := otter.Must(&otter.Options[string, []byte]{MaximumSize: 2 * entries, ExpiryCalculator: otter.ExpiryWriting[string, []byte](time.Hour)})
		for i := range entries {
			c.Set(key(i), value(i))
		}
		c.CleanUp()
		return c
	})
	inGo("one []byte and a map[uint64]uint32 of offsets", func() any {
		// No pointers inside, so the collector has nothing to follow. The price:
		// values are copied in and out, and space is freed only in large pieces.
		buf, at := make([]byte, 0, entries*(data+4)), make(map[uint64]uint32, entries)
		for i := range entries {
			at[uint64(i)*0x9E3779B97F4A7C15] = uint32(len(buf) / 4) // stands for a hash of the key
			buf = append(append(buf, key(i)...), value(i)...)
			buf = append(buf, 0, 0, 0) // to a multiple of 4
		}
		return []any{buf, at}
	})

	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: cachelab.Redis})
	used := func() int {
		for line := range strings.Lines(cachelab.Must(rdb.Info(ctx, "memory").Result())) {
			if v, ok := strings.CutPrefix(line, "used_memory:"); ok {
				return cachelab.Must(strconv.Atoi(strings.TrimSpace(v)))
			}
		}
		panic("no used_memory")
	}
	inRedis := func(name string, store func(p redis.Pipeliner, i int)) {
		check(rdb.FlushAll(ctx).Err())
		before := used()
		for i := 0; i < entries; i += 10_000 {
			_, err := rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
				for j := range 10_000 {
					store(p, i+j)
				}
				return nil
			})
			check(err)
		}
		fmt.Printf("  %-46s %6d B\n", name, (used()-before)/entries)
		check(rdb.FlushAll(ctx).Err())
	}
	fmt.Printf("\n  in Redis\n")
	inRedis("one string per entry", func(p redis.Pipeliner, i int) { p.Set(ctx, key(i), value(i), 0) })
	inRedis("one string per entry, with a TTL", func(p redis.Pipeliner, i int) { p.Set(ctx, key(i), value(i), time.Hour) })
	inRedis("hashes with 100 fields each", func(p redis.Pipeliner, i int) {
		p.HSet(ctx, fmt.Sprintf("users:%06d", i/100), strconv.Itoa(i%100), value(i))
	})

	mc := cachelab.Must(net.Dial("tcp", cachelab.Memcached))
	r, w := bufio.NewReader(mc), bufio.NewWriter(mc)
	fmt.Fprint(w, "flush_all\r\n")
	for i := range entries {
		fmt.Fprintf(w, "set %s 0 0 %d noreply\r\n%s\r\n", key(i), valueSize, value(i))
	}
	fmt.Fprint(w, "stats slabs\r\n")
	check(w.Flush())
	fmt.Printf("\n  in Memcached: which chunk sizes are used\n")
	stats := map[string]int{}
	for {
		line := strings.Fields(cachelab.Must(r.ReadString('\n')))
		if line[0] == "END" {
			break
		}
		if len(line) == 3 {
			stats[line[1]], _ = strconv.Atoi(line[2])
		}
	}
	for class := 1; class < 64; class++ {
		if n := stats[fmt.Sprintf("%d:used_chunks", class)]; n > 1000 {
			fmt.Printf("  class %d: %d entries in chunks of %d bytes\n", class, n, stats[fmt.Sprintf("%d:chunk_size", class)])
		}
	}
	fmt.Fprint(mc, "flush_all\r\n")
}
