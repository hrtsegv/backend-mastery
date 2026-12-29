// Package stacks measures what a goroutine costs: stack memory at rest,
// creation time, and the cost of the stack growth a deep call chain forces.
//
//	go test ./04-go-runtime/stacks -run TestGoroutineCost -v
//	go test ./04-go-runtime/stacks -run '^$' -bench . -benchmem -count 6
package stacks

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestGoroutineCost reports stack memory per parked goroutine. Goroutine
// stacks live in StackInuse, not HeapAlloc — a distinction worth making,
// because a service with many goroutines shows the cost there and nowhere
// else in the runtime's heap numbers.
func TestGoroutineCost(t *testing.T) {
	line := func(label string) (stack, heap float64) {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		stack = float64(ms.StackInuse) / (1 << 20)
		heap = float64(ms.HeapAlloc) / (1 << 20)
		fmt.Printf("%-40s goroutines=%7d  StackInuse=%7.1f MB  HeapAlloc=%6.1f MB\n",
			label, runtime.NumGoroutine(), stack, heap)
		return
	}
	runtime.GC()
	s0, _ := line("at start")

	const n = 100_000
	stop := make(chan struct{})
	var wg sync.WaitGroup
	start := time.Now()
	for range n {
		wg.Add(1)
		go func() { defer wg.Done(); <-stop }()
	}
	elapsed := time.Since(start)
	time.Sleep(300 * time.Millisecond) // let them all park
	s1, _ := line(fmt.Sprintf("%d goroutines parked on a channel", n))

	fmt.Printf("    %.2f KB of stack per goroutine; %v to create each (under contention)\n",
		(s1-s0)*1024/n, elapsed/n)

	close(stop)
	wg.Wait()
	runtime.GC()
	line("after they exit + GC")
}

// BenchmarkGoroutineCreate measures an isolated create-and-finish cycle,
// without the scheduler contention of creating 100k at once.
func BenchmarkGoroutineCreate(b *testing.B) {
	for b.Loop() {
		done := make(chan struct{})
		go func() { close(done) }()
		<-done
	}
}

var sink int

// recurse builds a deep stack; each frame is non-trivial, so the runtime must
// grow (and copy) the stack several times on the way down.
func recurse(n int) int {
	var pad [64]byte
	if n <= 0 {
		return int(pad[0])
	}
	sink = int(pad[0])
	return recurse(n-1) + 1
}

func BenchmarkStackDepth1(b *testing.B)      { benchDepth(b, 1) }
func BenchmarkStackDepth100(b *testing.B)    { benchDepth(b, 100) }
func BenchmarkStackDepth1000(b *testing.B)   { benchDepth(b, 1000) }
func BenchmarkStackDepth10000(b *testing.B)  { benchDepth(b, 10000) }
func BenchmarkStackDepth100000(b *testing.B) { benchDepth(b, 100000) }

func benchDepth(b *testing.B, depth int) {
	for b.Loop() {
		sink = recurse(depth)
	}
	b.ReportMetric(float64(depth), "frames/op")
}

// BenchmarkStackGrowthRepeated runs the deep call in a fresh goroutine every
// time, so each iteration pays the growth from the starting stack: 2 KiB on
// Linux and macOS, 8 KiB on Windows.
// Compare with BenchmarkStackDepth10000, where the goroutine's stack has
// already grown and stays grown.
func BenchmarkStackGrowthRepeated(b *testing.B) {
	for b.Loop() {
		done := make(chan struct{})
		go func() { sink = recurse(10000); close(done) }()
		<-done
	}
}
