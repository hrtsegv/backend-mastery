// Command structlab compares unstructured goroutines with structured ones
// (errgroup) on the four things structure is supposed to buy: nothing
// outlives the call, errors reach the caller, siblings stop on failure, and
// panics are not lost.
//
//	go run ./05-go-concurrency/structlab
//	go run ./05-go-concurrency/structlab -runs 1000   # panics only, counted
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

var (
	child = flag.String("child", "", "internal")
	runs  = flag.Int("runs", 0, "count what happens in so many runs of a panicking subtask")
)

// task simulates one of N subtasks: fails fast if fail is set, otherwise works
// for 1 s while honouring ctx.
func task(ctx context.Context, i int, failAt int) error {
	if i == failAt {
		time.Sleep(10 * time.Millisecond)
		return fmt.Errorf("task %d: backend refused", i)
	}
	select {
	case <-time.After(time.Second):
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// unstructured: fire and forget, errors logged at best.
func unstructured(ctx context.Context) error {
	for i := range 8 {
		go func() { _ = task(ctx, i, 3) }()
	}
	return nil // returns immediately; the work, and its error, go nowhere
}

// waitgroup: waits, but has no error path and no way to stop siblings.
func waitgroup(ctx context.Context) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	for i := range 8 {
		wg.Go(func() {
			if err := task(ctx, i, 3); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return first
}

// structured: errgroup.WithContext.
func structured(ctx context.Context) error {
	g, ctx := errgroup.WithContext(ctx)
	for i := range 8 {
		g.Go(func() error { return task(ctx, i, 3) })
	}
	return g.Wait()
}

func main() {
	flag.Parse()
	if *child != "" {
		panicChild(*child)
		return
	}
	if *runs > 0 {
		countPanics(*runs)
		return
	}

	fmt.Println("== 8 subtasks; task 3 fails after 10 ms; the rest take 1 s but honour ctx ==")
	fmt.Println()
	for _, c := range []struct {
		name string
		f    func(context.Context) error
	}{
		{"go statement, fire and forget", unstructured},
		{"sync.WaitGroup", waitgroup},
		{"errgroup.WithContext", structured},
	} {
		before := runtime.NumGoroutine()
		t := time.Now()
		err := c.f(context.Background())
		took := time.Since(t)
		left := runtime.NumGoroutine() - before
		fmt.Printf("  %-30s returned after %8v  err=%-28v goroutines still running: %d\n",
			c.name, took.Round(time.Millisecond), errStr(err), left)
		time.Sleep(1100 * time.Millisecond) // let stragglers finish before the next case
	}
	fmt.Println()

	multiErr()
	panics()
}

// multiErr: three subtasks fail; what does the caller learn?
func multiErr() {
	fmt.Println("== three subtasks fail: what reaches the caller? ==")
	fmt.Println()
	var g errgroup.Group
	for i := range 3 {
		g.Go(func() error {
			time.Sleep(time.Duration(i) * time.Millisecond)
			return fmt.Errorf("shard %d unavailable", i)
		})
	}
	fmt.Printf("  errgroup.Wait:  %v\n", g.Wait())

	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range 3 {
		wg.Go(func() { errs[i] = fmt.Errorf("shard %d unavailable", i) })
	}
	wg.Wait()
	fmt.Printf("  errors.Join:    %q\n\n", errors.Join(errs...).Error())
}

// panics: does a panic in a subtask reach the caller's recover?
func panics() {
	fmt.Println("== a subtask panics; the caller has a deferred recover ==")
	fmt.Println()
	for _, name := range []string{"errgroup", "recovering-group"} {
		cmd := exec.Command(os.Args[0], "-child", name)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		first := strings.SplitN(strings.TrimSpace(out.String()), "\n", 2)[0]
		fmt.Printf("  %-17s exit=%-15v first line: %q\n", name, errStr(err), first)
	}
	fmt.Println()
}

// countPanics starts the program again and again. A subtask panics; what does
// the caller of Wait do before the process is gone, and with which status does
// it end?
func countPanics(n int) {
	fmt.Printf("%-34s %-24s %s\n", "a subtask panics under", "Wait returned nil first", "exit status 0")
	for _, name := range []string{"errgroup", "errgroup, main returns at once",
		"wg.Add + defer wg.Done", "WaitGroup.Go"} {
		returned, zero := 0, 0
		for range n {
			var out bytes.Buffer
			cmd := exec.Command(os.Args[0], "-child", name)
			cmd.Stdout = &out
			if cmd.Run() == nil {
				zero++
			}
			if strings.Contains(out.String(), "Wait returned") {
				returned++
			}
		}
		shown := fmt.Sprintf("%d of %d", returned, n)
		if name == "errgroup, main returns at once" {
			shown = "(not printed)"
		}
		fmt.Printf("%-34s %-24s %d of %d\n", name, shown, zero, n)
	}
}

func panicChild(name string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Println("caller recovered:", r)
		}
	}()
	switch name {
	case "errgroup":
		var g errgroup.Group
		g.Go(func() error { panic("nil map in shard 2") })
		fmt.Println("Wait returned:", g.Wait())
	case "errgroup, main returns at once":
		var g errgroup.Group
		g.Go(func() error { panic("nil map in shard 2") })
		if g.Wait() == nil {
			os.Exit(0) // the end of a program that believes in its success
		}
	case "wg.Add + defer wg.Done":
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			panic("nil map in shard 2")
		}()
		wg.Wait()
		fmt.Println("Wait returned: <nil>")
	case "WaitGroup.Go":
		var wg sync.WaitGroup
		wg.Go(func() { panic("nil map in shard 2") })
		wg.Wait()
		fmt.Println("Wait returned: <nil>")
	case "recovering-group":
		var g errgroup.Group
		g.Go(safe(func() error { panic("nil map in shard 2") }))
		fmt.Println("Wait returned:", g.Wait())
	}
}

// safe converts a panic in f into an error carrying the stack, so the group's
// caller decides what to do with it. A deliberate policy choice, not a default.
func safe(f func() error) func() error {
	return func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				buf := make([]byte, 4<<10)
				buf = buf[:runtime.Stack(buf, false)]
				err = fmt.Errorf("panic: %v\n%s", r, buf)
			}
		}()
		return f()
	}
}

func errStr(err error) string {
	if err == nil {
		return "<nil>"
	}
	return strings.SplitN(err.Error(), "\n", 2)[0]
}
