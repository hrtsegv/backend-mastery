// Command memlab is about what the Go memory model promises, what the
// compiler actually emits, and why you cannot test your way to confidence
// about races on x86.
//
//	go run ./04-go-runtime/memlab
//	go run ./04-go-runtime/memlab -case lost
//
// The -race cases live in memlab_test.go and need a C toolchain
// (the Linux lab container on this machine).
package main

import (
	"flag"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	which := flag.String("case", "all", "spin | lost | config | all")
	flag.Parse()

	switch *which {
	case "spin":
		spin()
	case "lost":
		lost()
	case "config":
		config()
	default:
		spin()
		lost()
		config()
	}
}

// --- 1. the racy spin loop: what the compiler is allowed to do vs what it does ---

// stop is written by one goroutine and read by another with no
// synchronisation. This is a data race. Go doesn't call it undefined
// behaviour, as C does, but the memory model gives no guarantee that the loop
// ever sees the write: the compiler may load `stop` once, before the loop,
// and spin forever on a register.
var stop bool

func spin() {
	fmt.Println("== case: spin (is the racy load hoisted out of the loop?) ==")

	stop = false
	done := make(chan struct{})
	go func() {
		for !stop { //nolint // deliberate data race: this is the experiment
		}
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	stop = true

	select {
	case <-done:
		fmt.Println("  plain bool:  the loop exited, so this build re-loaded `stop`")
		fmt.Println("               every iteration. Check for yourself:")
		fmt.Println("                 go build -gcflags=-S ./04-go-runtime/memlab 2>&1 | grep -A2 'main.stop'")
		fmt.Println("               Go 1.26/amd64 emits a two-instruction loop:")
		fmt.Println("                 CMPB main.stop(SB), $0")
		fmt.Println("                 JEQ  <back to the CMPB>")
		fmt.Println("               i.e. the load really is inside the loop.")
	case <-time.After(3 * time.Second):
		fmt.Println("  plain bool:  STILL SPINNING -- this build hoisted the load")
	}

	var astop atomic.Bool
	done2 := make(chan struct{})
	go func() {
		for !astop.Load() {
		}
		close(done2)
	}()
	time.Sleep(50 * time.Millisecond)
	astop.Store(true)
	select {
	case <-done2:
		fmt.Println("  atomic.Bool: exited -- and this one is GUARANTEED to, by the")
		fmt.Println("               memory model, on every compiler and every CPU.")
	case <-time.After(3 * time.Second):
		fmt.Println("  atomic.Bool: still spinning -- that would be a runtime bug")
	}
	fmt.Println()
	fmt.Println("  The point is not that the plain version worked. It is that it")
	fmt.Println("  worked for a reason you did not choose and cannot rely on.")
	fmt.Println()
}

// --- 2. lost updates: a race that DOES reproduce, every time ---

func lost() {
	fmt.Println("== case: lost updates ==")

	const (
		goroutines = 8
		perG       = 200_000
		want       = goroutines * perG
	)

	plain := 0
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			for range perG {
				plain++ //nolint // deliberate data race
			}
		})
	}
	wg.Wait()

	var atomicN atomic.Int64
	for range goroutines {
		wg.Go(func() {
			for range perG {
				atomicN.Add(1)
			}
		})
	}
	wg.Wait()

	fmt.Printf("  want            %d\n", want)
	fmt.Printf("  plain int       %d  (%.1f%% of the increments were lost)\n",
		plain, 100*float64(want-plain)/float64(want))
	fmt.Printf("  atomic.Int64    %d\n", atomicN.Load())
	fmt.Println("  `x++` is load, add, store -- three steps, interleavable.")
	fmt.Println()
}

// --- 3. the read-mostly config swap, the pattern worth memorising ---

type Config struct {
	Timeout time.Duration
	Retries int
}

type Server struct{ cfg atomic.Pointer[Config] }

func (s *Server) Config() *Config     { return s.cfg.Load() }
func (s *Server) SetConfig(c *Config) { s.cfg.Store(c) }

func config() {
	fmt.Println("== case: config (lock-free read-mostly state) ==")

	s := &Server{}
	s.SetConfig(&Config{Timeout: time.Second, Retries: 3})

	var wg sync.WaitGroup
	var reads atomic.Int64
	stopAt := time.Now().Add(200 * time.Millisecond)

	for range 8 {
		wg.Go(func() {
			for time.Now().Before(stopAt) {
				for range 1000 {
					_ = s.Config().Retries
					reads.Add(1)
				}
			}
		})
	}
	wg.Go(func() {
		for time.Now().Before(stopAt) {
			s.SetConfig(&Config{Timeout: 2 * time.Second, Retries: 5})
			time.Sleep(time.Millisecond)
		}
	})
	wg.Wait()

	fmt.Printf("  %d reads in 200ms across 8 goroutines while a writer swapped it\n",
		reads.Load())
	fmt.Println("  Readers never block and never see a half-updated Config: the")
	fmt.Println("  whole struct is REPLACED, never mutated in place. Mutating a")
	fmt.Println("  field of the pointed-to struct would put the race straight back.")
	fmt.Println()
}
