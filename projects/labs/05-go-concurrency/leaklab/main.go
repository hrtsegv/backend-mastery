// Command leaklab produces the common goroutine-leak shapes on purpose,
// measures what they retain, and shows which ones Go 1.26's experimental
// goroutine leak profile can find.
//
//	go run ./05-go-concurrency/leaklab
//	GOEXPERIMENT=goroutineleakprofile go run ./05-go-concurrency/leaklab -profile
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"time"
)

const n = 1000

// global keeps a channel reachable from a package variable, which is enough
// to hide a leak from reachability-based detection.
var global = make(chan int)

type shape struct {
	name string
	leak func()
}

var shapes = []shape{
	{"send, caller gave up", func() {
		// The "first response or timeout" shape. The caller stops listening
		// after the timeout; the worker blocks forever on an unbuffered send.
		res := make(chan int)
		go func() { time.Sleep(time.Millisecond); res <- 42 }()
		select {
		case <-res:
		case <-time.After(0):
		}
	}},
	{"receive, nobody sends", func() {
		ch := make(chan int)
		go func() { <-ch }()
	}},
	{"range, never closed", func() {
		ch := make(chan int, 1)
		go func() {
			for range ch {
			}
		}()
		ch <- 1 // producer returns without close(ch)
	}},
	{"select without done", func() {
		jobs := make(chan int)
		go func() {
			for {
				select {
				case <-jobs:
				}
			}
		}()
	}},
	{"mutex never unlocked", func() {
		var mu sync.Mutex
		mu.Lock()
		// an early `return err` that skipped mu.Unlock()
		go func() { mu.Lock() }()
	}},
	{"waitgroup never done", func() {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { wg.Done() }() // the second Done is on a path that errored out
		go func() { wg.Wait() }()
	}},
	{"blocked on a global", func() {
		go func() { <-global }()
	}},
	{"ticker, never stopped", func() {
		t := time.NewTicker(time.Hour)
		go func() {
			for range t.C {
			}
		}()
	}},
}

func main() {
	profile := flag.Bool("profile", false, "write the goroutineleak profile (needs GOEXPERIMENT=goroutineleakprofile)")
	flag.Parse()

	base := runtime.NumGoroutine()
	for _, s := range shapes {
		for range n {
			s.leak()
		}
	}
	time.Sleep(50 * time.Millisecond) // let the "send" shape's workers reach their send

	fmt.Printf("baseline %d goroutines; after %d x %d leak shapes: %d\n\n",
		base, len(shapes), n, runtime.NumGoroutine())

	cost()

	if *profile {
		leakProfile()
	}
}

// cost measures what 10,000 leaked goroutines retain when each one closes
// over a 64 KiB buffer -- the realistic case, since a leaked goroutine keeps
// everything it references alive.
func cost() {
	const leaks = 10_000
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	for range leaks {
		buf := make([]byte, 64<<10)
		ch := make(chan struct{})
		go func() {
			<-ch
			// KeepAlive, not `_ = buf[0]`: a blank read of a constant index is
			// dead code, the closure then never captures buf, and the
			// measurement silently reports ~0 retained heap.
			runtime.KeepAlive(buf)
		}()
	}
	runtime.GC()
	runtime.ReadMemStats(&after)

	fmt.Printf("cost of %d leaked goroutines, each holding a 64 KiB buffer:\n", leaks)
	fmt.Printf("  stacks in use  +%6.1f MiB  (%.1f KiB each)\n",
		mib(after.StackInuse-before.StackInuse),
		float64(after.StackInuse-before.StackInuse)/leaks/1024)
	fmt.Printf("  heap in use    +%6.1f MiB  (retained by the goroutines, not collectable)\n\n",
		mib(after.HeapInuse-before.HeapInuse))
}

func leakProfile() {
	p := pprof.Lookup("goroutineleak")
	if p == nil {
		fmt.Fprintln(os.Stderr, "no goroutineleak profile: rebuild with GOEXPERIMENT=goroutineleakprofile")
		os.Exit(1)
	}
	var buf bytes.Buffer
	if err := p.WriteTo(&buf, 1); err != nil {
		fmt.Fprintln(os.Stderr, "writing profile:", err)
		os.Exit(1)
	}

	// Attribute each leaked stack back to the leak shape that created it.
	counts := map[string]int{}
	re := regexp.MustCompile(`(?m)^(\d+) @`)
	for _, block := range strings.Split(buf.String(), "\n\n") {
		m := re.FindStringSubmatch(block)
		if m == nil {
			continue
		}
		var c int
		fmt.Sscan(m[1], &c)
		counts[attribute(block)] += c
	}

	fmt.Println("goroutineleak profile — leaked goroutines found, by shape:")
	names := make([]string, 0, len(shapes))
	for _, s := range shapes {
		names = append(names, s.name)
	}
	for _, name := range names {
		fmt.Printf("  %-24s %5d of %d\n", name, counts[name], n)
	}
	if c := counts["cost()"]; c > 0 {
		fmt.Printf("  %-24s %5d of %d\n", "cost() 64 KiB holders", c, 10_000)
	}
	var other []string
	for k := range counts {
		if !contains(names, k) && k != "cost()" {
			other = append(other, k)
		}
	}
	sort.Strings(other)
	for _, k := range other {
		fmt.Printf("  (unattributed: %s) %d\n", k, counts[k])
	}
}

// attribute maps a stack to a shape by the closure's index in the shapes
// slice (main.init.func<N>) or to cost().
func attribute(stack string) string {
	if strings.Contains(stack, "main.cost.func") {
		return "cost()"
	}
	m := regexp.MustCompile(`main\.init\.func(\d+)`).FindStringSubmatch(stack)
	if m == nil {
		return "unknown"
	}
	var i int
	fmt.Sscan(m[1], &i)
	// Each shape's leak func is main.init.func<k>; goroutines it starts are
	// main.init.func<k>.1. Order is declaration order, starting at 1.
	if i >= 1 && i <= len(shapes) {
		return shapes[i-1].name
	}
	return "unknown"
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func mib(b uint64) float64 { return float64(b) / (1 << 20) }
