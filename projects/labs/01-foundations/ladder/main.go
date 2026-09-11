// ladder measures a handful of "numbers you should know" on this machine.
//
// Every number is a rough measurement, not a benchmark: single run, fixed
// iteration counts, no statistical treatment. The point is to see the orders
// of magnitude with your own eyes, on your own hardware.
//
//	go run .
package main

import (
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	fmt.Printf("%-48s %12s\n", "operation", "per op")
	fmt.Printf("%-48s %12s\n", "---------", "------")

	report("time.Now()", benchTimeNow())
	report("atomic.Int64.Add (uncontended)", benchAtomicAdd())
	report("sync.Mutex Lock+Unlock (uncontended)", benchMutex())
	report("goroutine switch (unbuffered chan ping-pong)", benchChanPingPong())
	report("syscall: write(1 byte) to the null device", benchSyscallWrite())

	report("memory: dependent loads, 16 KiB (L1)", benchPointerChase(16<<10))
	report("memory: dependent loads, 1 MiB (L2/L3)", benchPointerChase(1<<20))
	report("memory: dependent loads, 32 MiB (DRAM)", benchPointerChase(32<<20))
	report("memory: dependent loads, 256 MiB (DRAM + TLB misses)", benchPointerChase(256<<20))
	bw, per := benchSequentialSum(256 << 20)
	report(fmt.Sprintf("memory: sequential sum, 256 MiB (%.1f GB/s)", bw), per)

	report("TCP round trip on loopback (1 byte each way)", benchTCPLoopback())
	report("disk: 4 KiB write + fsync (temp file)", benchFsync())
}

func report(name string, ns float64) {
	fmt.Printf("%-48s %12s\n", name, fmtNs(ns))
}

func fmtNs(ns float64) string {
	switch {
	case ns < 1e3:
		return fmt.Sprintf("%.1f ns", ns)
	case ns < 1e6:
		return fmt.Sprintf("%.2f µs", ns/1e3)
	default:
		return fmt.Sprintf("%.3f ms", ns/1e6)
	}
}

// perOp converts an elapsed duration over n operations to nanoseconds per op.
func perOp(el time.Duration, n int) float64 { return float64(el.Nanoseconds()) / float64(n) }

var sink int64 // keeps results alive so the compiler cannot discard the work

func benchTimeNow() float64 {
	const n = 5_000_000
	start := time.Now()
	var acc int64
	for range n {
		acc += time.Now().UnixNano() & 1
	}
	sink += acc
	return perOp(time.Since(start), n)
}

func benchAtomicAdd() float64 {
	const n = 50_000_000
	var x atomic.Int64
	start := time.Now()
	for range n {
		x.Add(1)
	}
	sink += x.Load()
	return perOp(time.Since(start), n)
}

func benchMutex() float64 {
	const n = 50_000_000
	var mu sync.Mutex
	var x int64
	start := time.Now()
	for range n {
		mu.Lock()
		x++
		mu.Unlock()
	}
	sink += x
	return perOp(time.Since(start), n)
}

// Two goroutines alternate over unbuffered channels. Each round trip is two
// goroutine switches (and two channel operations); we report per switch.
func benchChanPingPong() float64 {
	const n = 1_000_000
	ping, pong := make(chan struct{}), make(chan struct{})
	go func() {
		for range n {
			<-ping
			pong <- struct{}{}
		}
	}()
	start := time.Now()
	for range n {
		ping <- struct{}{}
		<-pong
	}
	return perOp(time.Since(start), 2*n)
}

func benchSyscallWrite() float64 {
	f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	const n = 200_000
	buf := []byte{0}
	start := time.Now()
	for range n {
		if _, err := f.Write(buf); err != nil {
			panic(err)
		}
	}
	return perOp(time.Since(start), n)
}

// benchPointerChase walks a random cyclic permutation of a slice: each load
// depends on the previous one, so the CPU cannot overlap them. The time per
// step is the latency of wherever the working set lives.
func benchPointerChase(bytes int) float64 {
	n := bytes / 8
	next := make([]int64, n)
	perm := rand.Perm(n) // random cycle: perm[i] -> perm[i+1] -> ... -> perm[0]
	for i := range n {
		next[perm[i]] = int64(perm[(i+1)%n])
	}
	runtime.GC()
	const steps = 20_000_000
	idx := int64(0)
	start := time.Now()
	for range steps {
		idx = next[idx]
	}
	sink += idx
	return perOp(time.Since(start), steps)
}

// benchSequentialSum reads the slice front to back. Loads are independent, so
// hardware prefetching and out-of-order execution hide most of the latency:
// this measures bandwidth, not latency.
func benchSequentialSum(bytes int) (gbPerSec float64, perElem float64) {
	n := bytes / 8
	data := make([]int64, n)
	for i := range data {
		data[i] = int64(i)
	}
	runtime.GC()
	const passes = 4
	var acc int64
	start := time.Now()
	for range passes {
		for _, v := range data {
			acc += v
		}
	}
	el := time.Since(start)
	sink += acc
	total := float64(bytes) * passes
	return total / el.Seconds() / 1e9, perOp(el, passes*n)
}

func benchTCPLoopback() float64 {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 1)
		for {
			if _, err := c.Read(b); err != nil {
				return
			}
			if _, err := c.Write(b); err != nil {
				return
			}
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		panic(err)
	}
	defer c.Close()
	b := make([]byte, 1)
	const n = 20_000
	start := time.Now()
	for range n {
		if _, err := c.Write(b); err != nil {
			panic(err)
		}
		if _, err := c.Read(b); err != nil {
			panic(err)
		}
	}
	return perOp(time.Since(start), n)
}

func benchFsync() float64 {
	f, err := os.CreateTemp("", "ladder-*.bin")
	if err != nil {
		panic(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	buf := make([]byte, 4096)
	const n = 50
	start := time.Now()
	for i := range n {
		if _, err := f.WriteAt(buf, int64(i)*4096); err != nil {
			panic(err)
		}
		if err := f.Sync(); err != nil {
			panic(err)
		}
	}
	return perOp(time.Since(start), n)
}
