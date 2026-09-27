// Command timelab measures the behaviours of Go's timers that surprise
// people: tickers dropping ticks, time.After in a loop before and after Go
// 1.23, stale values after Reset, and the monotonic clock reading.
//
//	go run ./05-go-concurrency/timelab
//	GODEBUG=asynctimerchan=1 go run ./05-go-concurrency/timelab   # pre-1.23 timers
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"time"
)

func main() {
	mode := "Go 1.23+ timers (synchronous channels, GC-able)"
	if v := os.Getenv("GODEBUG"); v != "" {
		mode = "GODEBUG=" + v
	}
	fmt.Println("mode:", mode)
	fmt.Println()
	tickerDrops()
	afterInLoop()
	staleReset()
	monotonic()
}

// A 10 ms ticker read by a receiver that takes 25 ms per tick.
func tickerDrops() {
	fmt.Println("== ticker: 10 ms interval, receiver takes 25 ms, 1 s ==")
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	start := time.Now()
	n := 0
	var maxGap time.Duration
	last := start
	for time.Since(start) < time.Second {
		<-t.C
		maxGap = max(maxGap, time.Since(last))
		last = time.Now()
		n++
		time.Sleep(25 * time.Millisecond) // slow work
	}
	fmt.Printf("  ticks received: %d (a fixed-rate clock would have sent 100); max gap %v\n\n",
		n, maxGap.Round(time.Millisecond))
}

// The classic pre-1.23 leak: a select loop that creates a timer per
// iteration which almost never fires.
func afterInLoop() {
	fmt.Println("== time.After(1 min) in a select loop, 1,000,000 iterations ==")
	ch := make(chan int, 1)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range 1_000_000 {
		ch <- i
		select {
		case <-ch:
		case <-time.After(time.Minute):
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	fmt.Printf("  heap in use after GC: +%.1f MiB\n\n",
		float64(int64(after.HeapInuse)-int64(before.HeapInuse))/(1<<20))
}

// Stop a timer that has already fired but whose value nobody received,
// Reset it, and see whether a value is waiting immediately.
func staleReset() {
	fmt.Println("== Reset a fired-but-unreceived timer: is a stale value waiting? ==")
	stale := 0
	const trials = 1000
	for range trials {
		t := time.NewTimer(time.Microsecond)
		time.Sleep(200 * time.Microsecond) // it fires; nobody receives
		t.Stop()
		t.Reset(time.Hour)
		select {
		case <-t.C:
			stale++ // a value from the old expiry, delivered after Reset
		default:
		}
	}
	fmt.Printf("  stale values received after Stop+Reset: %d of %d\n\n", stale, trials)
}

func monotonic() {
	fmt.Println("== the monotonic clock reading ==")
	t := time.Now()
	fmt.Printf("  time.Now():                %v\n", t)
	fmt.Printf("  t.Round(0) (reading gone): %v\n", t.Round(0))
	b, _ := json.Marshal(t)
	var back time.Time
	json.Unmarshal(b, &back)
	fmt.Printf("  after JSON round trip:     %v\n", back)
	fmt.Printf("  t.Equal(back): %v   t == back: %v\n\n", t.Equal(back), t == back)
}
