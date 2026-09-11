//go:build linux

// threads shows that goroutines blocked in *blocking* system calls each pin
// an OS thread, while goroutines blocked on channels, network I/O, or
// time.Sleep do not.
//
//	go run ./02-operating-systems/threads
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

func main() {
	fmt.Printf("GOMAXPROCS=%d  NumCPU=%d\n", runtime.GOMAXPROCS(0), runtime.NumCPU())
	report("at start")

	// 1. 500 goroutines blocked in time.Sleep: runtime timers, no threads.
	var wg sync.WaitGroup
	for range 500 {
		wg.Go(func() { time.Sleep(2 * time.Second) })
	}
	time.Sleep(200 * time.Millisecond)
	report("500 goroutines in time.Sleep")
	wg.Wait()

	// 2. 500 goroutines blocked in a raw blocking syscall (nanosleep): each
	//    one holds an M (OS thread) for the duration, because the kernel,
	//    not the Go runtime, is doing the waiting.
	ts := syscall.NsecToTimespec(int64(2 * time.Second))
	for range 500 {
		wg.Go(func() { syscall.Nanosleep(&ts, nil) })
	}
	time.Sleep(200 * time.Millisecond)
	report("500 goroutines in syscall.Nanosleep")
	wg.Wait()
	report("after they return (idle threads are kept)")
}

// report prints the Threads: line from /proc/self/status.
func report(label string) {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		panic(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "Threads:") {
			fmt.Printf("%-48s %s\n", label, strings.Join(strings.Fields(line), " "))
		}
	}
}
