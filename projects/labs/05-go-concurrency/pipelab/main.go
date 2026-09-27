// Command pipelab measures three properties of channel pipelines: the per-item
// cost of adding stages (and what batching does to it), what happens when a
// middle stage fails, and the price of preserving order under fan-out.
//
//	go run ./05-go-concurrency/pipelab -case stages
//	go run ./05-go-concurrency/pipelab -case error
//	go run ./05-go-concurrency/pipelab -case order
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

func main() {
	which := flag.String("case", "all", "stages | error | order | all")
	flag.Parse()
	switch *which {
	case "stages":
		stages()
	case "error":
		failing()
	case "order":
		order()
	default:
		stages()
		failing()
		order()
	}
}

// ---------------------------------------------------------------- stages

// work is deliberately tiny, so the pipeline's own overhead dominates.
func work(x int) int { return x*31 + 7 }

func stages() {
	const n = 2_000_000
	fmt.Printf("== stages: %d items, trivial work per stage, ns per item end to end ==\n\n", n)
	fmt.Printf("%7s %14s %14s %14s\n", "stages", "unbuffered", "buffer 64", "batch 128")
	for _, k := range []int{1, 2, 4, 8} {
		u := perItem(n, k, 0)
		b := perItem(n, k, 64)
		bt := batched(n, k, 128)
		fmt.Printf("%7d %12.0fns %12.0fns %12.1fns\n", k, u, b, bt)
	}
	fmt.Println()
}

func perItem(n, k, buf int) float64 {
	src := make(chan int, buf)
	var in <-chan int = src
	for range k {
		out := make(chan int, buf)
		go func(in <-chan int, out chan<- int) {
			defer close(out)
			for x := range in {
				out <- work(x)
			}
		}(in, out)
		in = out
	}
	t0 := time.Now()
	go func() {
		defer close(src)
		for i := range n {
			src <- i
		}
	}()
	s := 0
	for x := range in {
		s += x
	}
	sink = s
	return float64(time.Since(t0).Nanoseconds()) / float64(n)
}

func batched(n, k, size int) float64 {
	src := make(chan []int, 4)
	var in <-chan []int = src
	for range k {
		out := make(chan []int, 4)
		go func(in <-chan []int, out chan<- []int) {
			defer close(out)
			for b := range in {
				for i := range b {
					b[i] = work(b[i])
				}
				out <- b
			}
		}(in, out)
		in = out
	}
	t0 := time.Now()
	go func() {
		defer close(src)
		for i := 0; i < n; i += size {
			b := make([]int, size)
			for j := range b {
				b[j] = i + j
			}
			src <- b
		}
	}()
	s := 0
	for b := range in {
		for _, x := range b {
			s += x
		}
	}
	sink = s
	return float64(time.Since(t0).Nanoseconds()) / float64(n)
}

var sink int

// ---------------------------------------------------------------- error

var errBad = errors.New("bad record")

func failing() {
	fmt.Println("== error: stage 2 of 3 fails on item 1000 ==")
	fmt.Println()

	base := runtime.NumGoroutine()

	// Naive: each stage returns on error. Nobody tells stage 1, which blocks
	// forever sending into a stage that has stopped reading.
	errc := make(chan error, 1)
	func() {
		src := make(chan int)
		mid := make(chan int)
		go func() { // stage 1: producer
			defer close(src)
			for i := range 1_000_000 {
				src <- i
			}
		}()
		go func() { // stage 2: fails
			defer close(mid)
			for x := range src {
				if x == 1000 {
					errc <- errBad
					return
				}
				mid <- x
			}
		}()
		go func() { // stage 3: sink
			for range mid {
			}
		}()
	}()
	err := <-errc
	time.Sleep(200 * time.Millisecond)
	fmt.Printf("naive pipeline:    got %q, then %d goroutine(s) still blocked 200 ms later\n",
		err, runtime.NumGoroutine()-base)

	// errgroup: the first error cancels ctx; every stage selects on it.
	base = runtime.NumGoroutine()
	t0 := time.Now()
	g, ctx := errgroup.WithContext(context.Background())
	src := make(chan int)
	mid := make(chan int)
	g.Go(func() error {
		defer close(src)
		for i := range 1_000_000 {
			select {
			case src <- i:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	g.Go(func() error {
		defer close(mid)
		for x := range src {
			if x == 1000 {
				return errBad
			}
			select {
			case mid <- x:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	g.Go(func() error {
		for range mid {
		}
		return nil
	})
	err = g.Wait()
	fmt.Printf("errgroup pipeline: got %q after %v, %d goroutine(s) left\n\n",
		err, time.Since(t0).Round(time.Microsecond), runtime.NumGoroutine()-base)
}

// ---------------------------------------------------------------- order

// order fans 20,000 items out to 8 workers. Most items take 50 us; every
// 1,000th takes 20 ms (a straggler). Unordered output ships results as they
// finish; ordered output must hold everything behind the oldest unfinished item.
func order() {
	const n = 20_000
	const workers = 8
	cost := func(i int) time.Duration {
		if i%1000 == 999 {
			return 20 * time.Millisecond
		}
		return 50 * time.Microsecond
	}
	fmt.Printf("== order: %d items over %d workers, 50us each, every 1000th takes 20ms ==\n\n", n, workers)

	type res struct {
		seq  int
		done time.Time
	}
	// window > 0 bounds how far ahead of the oldest unemitted item the
	// dispatcher may run -- the memory bound every real ordered pipeline needs.
	run := func(ordered bool, window int) (time.Duration, int, time.Duration) {
		var slots chan struct{}
		if window > 0 {
			slots = make(chan struct{}, window)
		}
		jobs := make(chan int)
		results := make(chan res, workers)
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for i := range jobs {
					spin(cost(i))
					results <- res{i, time.Now()}
				}
			})
		}
		t0 := time.Now()
		go func() {
			for i := range n {
				if slots != nil {
					slots <- struct{}{} // released when item i is emitted in order
				}
				jobs <- i
			}
			close(jobs)
		}()
		go func() { wg.Wait(); close(results) }()

		// Emit results; for ordered output, keep a reorder buffer.
		var maxBuf int
		var maxDelay time.Duration // time a finished result waited in the buffer
		pending := map[int]time.Time{}
		next := 0
		for r := range results {
			if !ordered {
				continue
			}
			pending[r.seq] = r.done
			for {
				d, ok := pending[next]
				if !ok {
					break
				}
				maxDelay = max(maxDelay, time.Since(d))
				delete(pending, next)
				next++
				if slots != nil {
					<-slots
				}
			}
			maxBuf = max(maxBuf, len(pending))
		}
		return time.Since(t0), maxBuf, maxDelay
	}

	wu, _, _ := run(false, 0)
	wo, buf, delay := run(true, 0)
	ww, wbuf, wdelay := run(true, 64)
	fmt.Printf("unordered: %v\n", wu.Round(time.Millisecond))
	fmt.Printf("ordered:   %v, reorder buffer peaked at %d results, a finished result waited up to %v\n",
		wo.Round(time.Millisecond), buf, delay.Round(time.Millisecond))
	fmt.Printf("ordered, window 64: %v, reorder buffer peaked at %d results, a finished result waited up to %v\n\n",
		ww.Round(time.Millisecond), wbuf, wdelay.Round(time.Millisecond))
}

// spin burns CPU for d rather than sleeping, so timing does not depend on the
// platform's timer granularity.
func spin(d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
	}
}
