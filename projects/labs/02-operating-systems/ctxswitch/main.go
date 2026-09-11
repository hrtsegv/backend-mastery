//go:build linux

// ctxswitch compares the cost of handing control between two OS threads
// (through the kernel, via a pipe) with the cost of handing control between
// two goroutines (through the Go scheduler, via a channel).
//
//	go run ./02-operating-systems/ctxswitch
package main

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
)

const rounds = 200_000

func main() {
	fmt.Printf("goroutine ping-pong via channels: %6.0f ns per switch\n", chanPingPong())
	fmt.Printf("thread ping-pong via pipes:       %6.0f ns per switch\n", threadPingPong())
}

func chanPingPong() float64 {
	ping, pong := make(chan struct{}), make(chan struct{})
	go func() {
		for range rounds {
			<-ping
			pong <- struct{}{}
		}
	}()
	start := time.Now()
	for range rounds {
		ping <- struct{}{}
		<-pong
	}
	return float64(time.Since(start).Nanoseconds()) / (2 * rounds)
}

// threadPingPong pins each side to its own OS thread and blocks in read(2)
// on a pipe. Every hand-off is a kernel context switch: the reader is
// descheduled, the writer runs, the kernel wakes the reader, and so on.
func threadPingPong() float64 {
	var p1, p2 [2]int
	if err := syscall.Pipe(p1[:]); err != nil {
		panic(err)
	}
	if err := syscall.Pipe(p2[:]); err != nil {
		panic(err)
	}
	b := []byte{1}
	go func() {
		runtime.LockOSThread()
		buf := make([]byte, 1)
		for range rounds {
			syscall.Read(p1[0], buf)
			syscall.Write(p2[1], b)
		}
	}()
	runtime.LockOSThread()
	buf := make([]byte, 1)
	start := time.Now()
	for range rounds {
		syscall.Write(p1[1], b)
		syscall.Read(p2[0], buf)
	}
	return float64(time.Since(start).Nanoseconds()) / (2 * rounds)
}
