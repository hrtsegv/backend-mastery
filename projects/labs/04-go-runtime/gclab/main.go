// gclab holds a live heap and allocates garbage at a controlled rate, then
// reports what the GC did: cycles, CPU fraction, pause times, and the heap
// goal the pacer chose. Run it under gctrace to see the pacer's own view:
//
//	go run ./04-go-runtime/gclab
//	GOGC=400 go run ./04-go-runtime/gclab
//	GOMEMLIMIT=150MiB go run ./04-go-runtime/gclab
//	GODEBUG=gctrace=1 go run ./04-go-runtime/gclab
//
// -live sets the retained heap in MiB; -garbage sets the KiB allocated and
// dropped per iteration (the allocation *rate*, which is what drives GC
// frequency — not the live heap size).
package main

import (
	"flag"
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"time"
)

func main() {
	liveMB := flag.Int("live", 100, "MiB of live (retained) heap")
	garbageKB := flag.Int("garbage", 64, "KiB of garbage allocated per iteration")
	seconds := flag.Int("seconds", 5, "how long to run")
	flag.Parse()

	fmt.Printf("GOGC=%v GOMEMLIMIT=%v GOMAXPROCS=%d  live=%d MiB  garbage=%d KiB/iter\n",
		gogc(), memLimit(), runtime.GOMAXPROCS(0), *liveMB, *garbageKB)

	// Retain a live heap of the requested size, touched so it is real.
	live := make([][]byte, 0, *liveMB)
	for range *liveMB {
		b := make([]byte, 1<<20)
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1
		}
		live = append(live, b)
	}

	before := readMetrics()
	start := time.Now()
	deadline := start.Add(time.Duration(*seconds) * time.Second)
	var iters int64
	var sink []byte
	for time.Now().Before(deadline) {
		for range 100 { // batch so the clock read is not the bottleneck
			sink = make([]byte, *garbageKB<<10)
			iters++
		}
	}
	_ = sink
	el := time.Since(start)
	after := readMetrics()

	var checksum int
	for _, b := range live {
		checksum += int(b[0]) // keep `live` live to the end
	}

	fmt.Printf("\nallocated %d MiB of garbage in %v (%.0f MiB/s)\n",
		iters*int64(*garbageKB)/1024, el.Round(time.Millisecond),
		float64(iters*int64(*garbageKB))/1024/el.Seconds())
	fmt.Printf("GC cycles:        %d  (%.1f per second)\n",
		after.gcCycles-before.gcCycles, float64(after.gcCycles-before.gcCycles)/el.Seconds())
	fmt.Printf("GC CPU fraction:  %.1f%%  of total CPU time\n", after.gcCPUFrac*100)
	fmt.Printf("pause total:      %v  (mean %v per cycle)\n",
		time.Duration(after.pauseTotal-before.pauseTotal).Round(time.Microsecond),
		time.Duration((after.pauseTotal-before.pauseTotal)/max(after.gcCycles-before.gcCycles, 1)).Round(time.Microsecond))
	fmt.Printf("heap: live≈%d MiB  goal=%d MiB  peak RSS-ish (Sys)=%d MiB  checksum=%d\n",
		after.heapLive>>20, after.heapGoal>>20, after.sys>>20, checksum)
}

type snap struct {
	gcCycles           uint64
	gcCPUFrac          float64
	pauseTotal         uint64
	heapLive, heapGoal uint64
	sys                uint64
}

func readMetrics() snap {
	names := []string{
		"/gc/cycles/total:gc-cycles",
		"/cpu/classes/gc/total:cpu-seconds",
		"/cpu/classes/total:cpu-seconds",
		"/gc/pauses:seconds",
		"/memory/classes/heap/objects:bytes",
		"/gc/heap/goal:bytes",
		"/memory/classes/total:bytes",
	}
	s := make([]metrics.Sample, len(names))
	for i, n := range names {
		s[i].Name = n
	}
	metrics.Read(s)

	var pause uint64
	h := s[3].Value.Float64Histogram()
	for i, c := range h.Counts {
		// bucket midpoint × count, in nanoseconds
		if c > 0 && i+1 < len(h.Buckets) {
			pause += uint64(float64(c) * (h.Buckets[i] + h.Buckets[i+1]) / 2 * 1e9)
		}
	}
	gcCPU, totalCPU := s[1].Value.Float64(), s[2].Value.Float64()
	frac := 0.0
	if totalCPU > 0 {
		frac = gcCPU / totalCPU
	}
	return snap{
		gcCycles:   s[0].Value.Uint64(),
		gcCPUFrac:  frac,
		pauseTotal: pause,
		heapLive:   s[4].Value.Uint64(),
		heapGoal:   s[5].Value.Uint64(),
		sys:        s[6].Value.Uint64(),
	}
}

func gogc() string {
	v := debug.SetGCPercent(-1)
	debug.SetGCPercent(v)
	if v < 0 {
		return "off"
	}
	return fmt.Sprint(v)
}

func memLimit() string {
	v := debug.SetMemoryLimit(-1)
	if v == 1<<63-1 {
		return "unset"
	}
	return fmt.Sprintf("%d MiB", v>>20)
}
