// Command deadlab produces deadlocks, a livelock, and a starvation test on
// purpose, and shows when the runtime's deadlock detector notices.
//
// Each deadlock scenario runs as a child process with a timeout, because a
// real deadlock either kills the process (if detected) or hangs it forever.
//
// This binary imports net, so on Linux with a C compiler present it is a cgo
// binary by default -- and the deadlock detector never fires in cgo binaries.
// Build it both ways to see the difference:
//
//	CGO_ENABLED=0 go build -o /tmp/deadlab ./05-go-concurrency/deadlab
//	CGO_ENABLED=1 go build -o /tmp/deadlab-cgo ./05-go-concurrency/deadlab
//	/tmp/deadlab -cgo-binary /tmp/deadlab-cgo
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	child  = flag.String("child", "", "internal: run one scenario in this process")
	cgoBin = flag.String("cgo-binary", "", "path to this lab built with CGO_ENABLED=1, to compare")
)

func main() {
	flag.Parse()
	if *child != "" {
		scenarios[*child]()
		return
	}

	fmt.Println("== deadlocks: does the runtime notice? ==")
	fmt.Println()
	for _, name := range []string{"abba", "abba+unwatched ticker", "abba+sleeping goroutine", "abba+listener", "rlock-recursive"} {
		runChild(os.Args[0], name, name)
	}
	if *cgoBin != "" {
		runChild(*cgoBin, "abba", "abba, cgo build")
	}
	fmt.Println()
	livelock()
	starvation()
}

var scenarios = map[string]func(){
	// Two goroutines take two mutexes in opposite orders.
	"abba": func() {
		abba()
		select {} // main waits forever too
	},
	// The same deadlock plus a ticker nobody receives from. Since Go 1.23 a
	// channel timer is only in the timer heap while a goroutine is blocked on
	// its channel, so this does NOT count as pending work.
	"abba+unwatched ticker": func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		abba()
		select {}
	},
	// The same deadlock plus one goroutine sleeping: a real pending timer.
	"abba+sleeping goroutine": func() {
		go time.Sleep(time.Hour)
		abba()
		select {}
	},
	// The same deadlock, in a process that also listens on a socket --
	// i.e. every server.
	"abba+listener": func() {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		go func() { ln.Accept() }()
		abba()
		select {}
	},
	// A goroutine takes RLock twice; a writer arrives in between.
	"rlock-recursive": func() {
		var mu sync.RWMutex
		mu.RLock()
		go func() { mu.Lock(); mu.Unlock() }() // a writer arrives and waits
		time.Sleep(50 * time.Millisecond)
		mu.RLock() // blocks behind the waiting writer, which waits for us
		select {}
	},
}

func abba() {
	var a, b sync.Mutex
	var ready sync.WaitGroup
	ready.Add(2)
	go func() { a.Lock(); ready.Done(); ready.Wait(); b.Lock() }()
	go func() { b.Lock(); ready.Done(); ready.Wait(); a.Lock() }()
}

func runChild(bin, name, label string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-child", name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	err := cmd.Run()
	took := time.Since(start).Round(10 * time.Millisecond)
	first := strings.SplitN(strings.TrimSpace(stderr.String()), "\n", 2)[0]
	switch {
	case ctx.Err() != nil:
		fmt.Printf("  %-24s HUNG — killed after %v, runtime said nothing\n", label, took)
	case err != nil:
		fmt.Printf("  %-24s detected in %v: %q\n", label, took, first)
	default:
		fmt.Printf("  %-24s exited cleanly (unexpected)\n", label)
	}
}

// ---------------------------------------------------------------- livelock

// Livelock in practice: everyone fails at the same moment (a shared
// dependency blipped), then everyone retries on the same fixed schedule. A
// server that can admit one request per 1 ms slot rejects all but one of them
// every round, forever in step. Jitter breaks the synchronization.
func livelock() {
	fmt.Println("== livelock: 50 clients fail together, then retry; server admits 1 per 1 ms slot ==")
	fmt.Println()
	for _, jitter := range []bool{false, true} {
		var lastSlot atomic.Int64
		lastSlot.Store(-1)
		epoch := time.Now()
		admit := func() bool { // at most one admission per 1 ms slot
			slot := int64(time.Since(epoch) / time.Millisecond)
			old := lastSlot.Load()
			return old != slot && lastSlot.CompareAndSwap(old, slot)
		}
		var attempts atomic.Int64
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 50 {
			wg.Go(func() {
				<-start
				for {
					attempts.Add(1)
					if admit() {
						return
					}
					backoff := 20 * time.Millisecond
					if jitter {
						backoff = time.Duration(rand.Int64N(int64(40 * time.Millisecond)))
					}
					time.Sleep(backoff)
				}
			})
		}
		t0 := time.Now()
		close(start)
		wg.Wait()
		label := "fixed 20 ms retry"
		if jitter {
			label = "jittered 0-40 ms"
		}
		fmt.Printf("  %-18s all 50 admitted after %8v, %5d attempts (%.1f per client)\n",
			label, time.Since(t0).Round(time.Millisecond), attempts.Load(), float64(attempts.Load())/50)
	}
	fmt.Println()
}

// ------------------------------------------------------------- starvation

// Does a steady flood of readers starve a writer on sync.RWMutex?
func starvation() {
	fmt.Println("== starvation: 15 readers flooding an RWMutex, 1 writer, 1 s ==")
	fmt.Println()
	var mu sync.RWMutex
	var reads atomic.Int64
	stop := time.Now().Add(time.Second)
	var wg sync.WaitGroup
	for range 15 {
		wg.Go(func() {
			for time.Now().Before(stop) {
				mu.RLock()
				time.Sleep(50 * time.Microsecond) // readers overlap continuously
				mu.RUnlock()
				reads.Add(1)
			}
		})
	}
	var waits []time.Duration
	wg.Go(func() {
		for time.Now().Before(stop) {
			t := time.Now()
			mu.Lock()
			waits = append(waits, time.Since(t))
			mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	})
	wg.Wait()
	sort.Slice(waits, func(i, j int) bool { return waits[i] < waits[j] })
	fmt.Printf("  reads %d; writer acquired %d times; writer wait p50 %v  p99 %v  max %v\n\n",
		reads.Load(), len(waits), waits[len(waits)/2].Round(time.Microsecond),
		waits[len(waits)*99/100].Round(time.Microsecond), waits[len(waits)-1].Round(time.Microsecond))
}
