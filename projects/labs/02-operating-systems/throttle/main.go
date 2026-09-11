//go:build linux

// throttle runs CPU-bound workers alongside a "heartbeat" goroutine that
// wants to run every millisecond, and reports the worst and 99th-percentile
// gap between heartbeats plus the cgroup's throttling counters. Compare a
// runtime that knows its CPU quota with one that does not:
//
//	docker run --rm --cpus=2 ... /tmp/throttle                  # Go 1.25+ sets GOMAXPROCS=2 from the quota
//	docker run --rm --cpus=2 -e GOMAXPROCS=16 ... /tmp/throttle # 16 runnable threads on a 2-CPU quota
package main

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
)

func main() {
	fmt.Printf("GOMAXPROCS=%d  cpu.max=%s\n", runtime.GOMAXPROCS(0), strings.TrimSpace(read("/sys/fs/cgroup/cpu.max")))
	before := cpuStat()

	spinners := max(runtime.GOMAXPROCS(0)-1, 1) // leave one P free for the heartbeat
	fmt.Printf("%d CPU-bound goroutines + 1 heartbeat goroutine\n", spinners)
	for range spinners {
		go func() {
			x := 0
			for {
				x++
			}
		}()
	}

	var gaps []time.Duration
	last := time.Now()
	deadline := last.Add(5 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		now := time.Now()
		gaps = append(gaps, now.Sub(last))
		last = now
	}
	slices.Sort(gaps)
	after := cpuStat()
	fmt.Printf("heartbeat gaps over 5 s: p50 %v   p99 %v   max %v\n",
		gaps[len(gaps)/2].Round(100*time.Microsecond), gaps[len(gaps)*99/100].Round(100*time.Microsecond), gaps[len(gaps)-1].Round(100*time.Microsecond))
	fmt.Printf("cpu.stat delta: usage_usec=%d nr_periods=%d nr_throttled=%d throttled_usec=%d\n",
		after["usage_usec"]-before["usage_usec"], after["nr_periods"]-before["nr_periods"], after["nr_throttled"]-before["nr_throttled"], after["throttled_usec"]-before["throttled_usec"])
}

func cpuStat() map[string]int64 {
	m := map[string]int64{}
	for _, l := range strings.Split(read("/sys/fs/cgroup/cpu.stat"), "\n") {
		f := strings.Fields(l)
		if len(f) == 2 {
			var v int64
			fmt.Sscan(f[1], &v)
			m[f[0]] = v
		}
	}
	return m
}

func read(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}
