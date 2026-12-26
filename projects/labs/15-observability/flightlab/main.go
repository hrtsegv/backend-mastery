// Command flightlab looks into a process from the inside. A few requests are slow, and
// nobody knows why. A flight recorder keeps the last seconds of the execution trace, and when
// a slow request ends, the program saves them. Then a CPU profile with labels says who uses
// the processor.
//
//	go run ./15-observability/flightlab      # 15 s, no server needed. Writes to a new temporary directory
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/pprof"
	"runtime/trace"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type store struct {
	mu    sync.Mutex
	price map[int]int
}

func (s *store) get(k int) int { s.mu.Lock(); defer s.mu.Unlock(); return s.price[k] }

// rebuild runs from time to time, and holds the lock for longer than anybody thought.
func (s *store) rebuild() {
	s.mu.Lock()
	defer s.mu.Unlock()
	work(120 * time.Millisecond)
}

func work(d time.Duration) {
	b := sha256.Sum256([]byte("x"))
	for end := time.Now().Add(d); time.Now().Before(end); {
		for range 200 {
			b = sha256.Sum256(b[:])
		}
	}
}

func handle(ctx context.Context, s *store, i int) {
	ctx, task := trace.NewTask(ctx, "request")
	defer task.End()
	trace.Log(ctx, "request_id", fmt.Sprint("r-", i))
	trace.WithRegion(ctx, "prices", func() { s.get(i % 100) })
	trace.WithRegion(ctx, "render", func() { work(200 * time.Microsecond) })
}

func main() {
	dir, err := os.MkdirTemp("", "flightlab")
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("1. What the flight recorder costs: 100,000 small requests on 4 goroutines, 15 rounds with and 15 without")
	burst := func() time.Duration {
		s := &store{price: map[int]int{}}
		began := time.Now()
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				b := sha256.Sum256([]byte("x"))
				for i := range 25_000 {
					ctx, task := trace.NewTask(context.Background(), "request")
					s.get(i % 100)
					trace.WithRegion(ctx, "render", func() {
						for range 200 { // a fixed amount of work, about 15 µs
							b = sha256.Sum256(b[:])
						}
					})
					task.End()
				}
			})
		}
		wg.Wait()
		return time.Since(began)
	}
	newRecorder := func() *trace.FlightRecorder {
		return trace.NewFlightRecorder(trace.FlightRecorderConfig{MinAge: 2 * time.Second, MaxBytes: 16 << 20})
	}
	var off, on []time.Duration
	for range 15 {
		off = append(off, burst())
		fr := newRecorder()
		if err := fr.Start(); err != nil {
			log.Fatal(err)
		}
		on = append(on, burst())
		fr.Stop()
	}
	slices.Sort(off)
	slices.Sort(on)
	us := func(d time.Duration) float64 { return float64(d) / 1e3 / 25_000 } // per request
	fmt.Printf("   per request (median): %.2f µs without, %.2f µs with, so %+.2f µs or %+.1f%%\n", us(off[7]), us(on[7]), us(on[7]-off[7]), 100*(float64(on[7])/float64(off[7])-1))
	fmt.Printf("   the noise: half of the rounds without are between %.2f and %.2f µs\n\n", us(off[3]), us(off[11]))

	fmt.Println("2. 400 requests per second for 5 seconds. What is slower than 50 ms triggers a snapshot, once")
	fr := newRecorder()
	if err := fr.Start(); err != nil {
		log.Fatal(err)
	}
	s := &store{price: map[int]int{}}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-time.After(1700 * time.Millisecond):
				s.rebuild()
			case <-stop:
				return
			}
		}
	}()
	var slow atomic.Int64
	var once sync.Once
	file := filepath.Join(dir, "slow.trace")
	var wg sync.WaitGroup
	tick := time.NewTicker(2500 * time.Microsecond)
	for i := range 2000 {
		<-tick.C
		wg.Go(func() {
			began := time.Now()
			handle(context.Background(), s, i)
			if d := time.Since(began); d > 50*time.Millisecond {
				slow.Add(1)
				once.Do(func() {
					var b bytes.Buffer
					n, err := fr.WriteTo(&b)
					if err != nil {
						log.Fatal(err)
					}
					os.WriteFile(file, b.Bytes(), 0o600)
					fmt.Printf("   request r-%d took %d ms. Snapshot: %.1f MB\n", i, d.Milliseconds(), float64(n)/1e6)
				})
			}
		})
	}
	wg.Wait()
	close(stop)
	fr.Stop()
	fmt.Printf("   %d of 2,000 requests were slower than 50 ms\n   open it with:  go tool trace %s\n", slow.Load(), file)
	whoAndWhom(file)

	fmt.Println("\n3. A CPU profile with labels: three customers send the same number of requests")
	cpu := filepath.Join(dir, "cpu.pprof")
	f, err := os.Create(cpu)
	if err != nil {
		log.Fatal(err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		log.Fatal(err)
	}
	cost := map[string]time.Duration{"c-104": 100 * time.Microsecond, "c-233": 100 * time.Microsecond, "c-871": 1800 * time.Microsecond}
	for range 1000 {
		for _, c := range []string{"c-104", "c-233", "c-871"} {
			pprof.Do(context.Background(), pprof.Labels("customer", c, "route", "/report"), func(context.Context) { work(cost[c]) })
		}
	}
	pprof.StopCPUProfile()
	f.Close()
	top(cpu, "-tags")
}

// whoAndWhom reads the snapshot as text. "go tool trace" shows the same as a picture.
func whoAndWhom(file string) {
	out, err := exec.Command("go", "tool", "trace", "-d=parsed", file).Output()
	if err != nil {
		log.Fatalf("go tool trace: %v", err)
	}
	waited, woke := map[string]int{}, ""
	for event := range strings.SplitSeq(string(out), "\nM=") {
		head, _, _ := strings.Cut(event, "\n")
		of, by, _ := strings.Cut(event, "\nStack=") // the goroutine that it is about, and the one that did it
		switch {
		case strings.Contains(head, "Running->Waiting") && strings.Contains(of, "sync.(*Mutex).Lock"):
			waited[mine(of)]++
		case woke == "" && strings.Contains(head, "Waiting->Runnable") && strings.Contains(by, "sync.(*Mutex).Unlock"):
			woke = mine(by)
		}
	}
	fmt.Printf("   from the snapshot:\n      waited for a mutex, most often:    %s\n      whose Unlock ended the waiting:    %s\n", most(waited), woke)
}

func most(m map[string]int) (best string) {
	for k, n := range m {
		if n > m[best] {
			best = k
		}
	}
	return fmt.Sprintf("%s (%d times)", best, m[best])
}

// mine is the first function of this program in a stack.
func mine(stack string) string {
	for l := range strings.Lines(stack) {
		if name, _, ok := strings.Cut(strings.TrimSpace(l), " @ "); ok && strings.HasPrefix(name, "main.") && name != "main.work" {
			return name
		}
	}
	return "?"
}

func top(file, flag string) {
	out, err := exec.Command("go", "tool", "pprof", flag, file).Output()
	if err != nil {
		log.Fatalf("go tool pprof: %v", err)
	}
	for l := range strings.Lines(string(out)) {
		if strings.TrimSpace(l) != "" {
			fmt.Print("      ", l)
		}
	}
}
