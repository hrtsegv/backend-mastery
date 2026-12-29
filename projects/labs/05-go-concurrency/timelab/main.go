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
	refresher()
	afterInLoop()
	staleReset()
	drain()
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

// A refresher that wakes on a ticker but needs longer than one interval. The
// ticker keeps one missed tick, so the next run starts at once.
func refresher() {
	fmt.Println("== ticker: 30 ms interval, each run takes 45 ms: when do the runs start? ==")
	t := time.NewTicker(30 * time.Millisecond)
	defer t.Stop()
	start := time.Now()
	fmt.Print(" ")
	for range 7 {
		<-t.C
		fmt.Printf(" %d", time.Since(start).Milliseconds())
		time.Sleep(45 * time.Millisecond)
	}
	fmt.Print("  (ms)\n\n")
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

// The old idiom `if !t.Stop() { <-t.C }` on a timer that has fired: when does
// its receive block forever?
func drain() {
	fmt.Println("== if !t.Stop() { <-t.C } on a timer that has fired ==")
	for _, read := range []bool{false, true} {
		const trials = 200
		blocked := 0
		for range trials {
			t := time.NewTimer(time.Microsecond)
			time.Sleep(200 * time.Microsecond)
			if read {
				<-t.C
			}
			done := make(chan struct{})
			go func() { // leaks when it blocks; the program ends soon
				if !t.Stop() {
					<-t.C
				}
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Millisecond):
				blocked++
			}
		}
		fmt.Printf("  value received before: %-5v  blocked: %d of %d\n", read, blocked, trials)
	}
	fmt.Println()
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
