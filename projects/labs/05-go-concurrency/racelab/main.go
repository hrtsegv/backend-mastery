// Command racelab reproduces the racy patterns that recur in Go services and
// shows which ones the runtime, the race detector, and go vet each catch.
//
//	go run ./05-go-concurrency/racelab
//	go test -race ./05-go-concurrency/racelab     # in the Linux lab container
//
// testdata/ holds two tiny modules for the Go 1.22 loop-variable change and
// one for go vet; run them with GOWORK=off from inside each directory.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var child = flag.String("child", "", "internal: run one crashing scenario")

func main() {
	flag.Parse()
	if *child != "" {
		crashers[*child]()
		return
	}
	fmt.Println("== the runtime's own map check (no -race needed) ==")
	fmt.Println()
	for _, name := range []string{"map write/write", "map read/write"} {
		runChild(name)
	}
	fmt.Println()
	lostAppends()
	checkThenAct()
}

var crashers = map[string]func(){
	"map write/write": func() {
		m := map[int]int{}
		var wg sync.WaitGroup
		for g := range 8 {
			wg.Go(func() {
				for i := range 1_000_000 {
					m[i%1000] = g
				}
			})
		}
		wg.Wait()
	},
	"map read/write": func() {
		m := map[int]int{}
		var wg sync.WaitGroup
		wg.Go(func() {
			for i := range 10_000_000 {
				m[i%1000] = i
			}
		})
		wg.Go(func() {
			s := 0
			for i := range 10_000_000 {
				s += m[i%1000]
			}
			_ = s
		})
		wg.Wait()
	},
}

func runChild(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-child", name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	err := cmd.Run()
	first := strings.SplitN(strings.TrimSpace(stderr.String()), "\n", 2)[0]
	switch {
	case ctx.Err() != nil:
		fmt.Printf("  %-16s ran 10 s without the runtime noticing\n", name)
	case err != nil:
		fmt.Printf("  %-16s crashed after %v: %q (exit: %v)\n", name,
			time.Since(start).Round(time.Millisecond), first, err)
	default:
		fmt.Printf("  %-16s completed without the runtime noticing\n", name)
	}
}

// lostAppends: 8 goroutines append 100,000 items each to one slice, unguarded.
func lostAppends() {
	fmt.Println("== append to a shared slice, unguarded ==")
	fmt.Println()
	for trial := range 3 {
		var s []int
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for i := range 100_000 {
					s = append(s, i)
				}
			})
		}
		wg.Wait()
		fmt.Printf("  trial %d: want 800000, got %6d (%.1f%% lost)\n",
			trial+1, len(s), 100*float64(800_000-len(s))/800_000)
	}
	fmt.Println()
}

// checkThenAct: every operation on sync.Map is safe; the sequence Load, then
// Store, is not atomic. The race detector cannot see this: there is no data race.
func checkThenAct() {
	fmt.Println("== sync.Map: Load-then-Store vs CompareAndSwap, 8 x 100,000 increments ==")
	fmt.Println()
	var racy, cas sync.Map
	racy.Store("k", int64(0))
	cas.Store("k", int64(0))
	var retries atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100_000 {
				v, _ := racy.Load("k")
				racy.Store("k", v.(int64)+1) // another goroutine may have stored in between
			}
		})
		wg.Go(func() {
			for range 100_000 {
				for {
					v, _ := cas.Load("k")
					if cas.CompareAndSwap("k", v, v.(int64)+1) {
						break
					}
					retries.Add(1)
				}
			}
		})
	}
	wg.Wait()
	r, _ := racy.Load("k")
	c, _ := cas.Load("k")
	fmt.Printf("  Load then Store:     %7d of 800000 (%.1f%% of updates lost)\n",
		r.(int64), 100*float64(800_000-r.(int64))/800_000)
	fmt.Printf("  CompareAndSwap loop: %7d of 800000 (%d retries)\n\n", c.(int64), retries.Load())
}
