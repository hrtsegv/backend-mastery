//go:build linux

// vdso compares a clock read (served from the vDSO without entering the
// kernel) with a trivial real system call.
//
//	go run ./02-operating-systems/vdso
package main

import (
	"fmt"
	"syscall"
	"time"
)

var sink int64

func main() {
	const n = 2_000_000
	start := time.Now()
	for range n {
		sink += time.Now().UnixNano() & 1
	}
	fmt.Printf("time.Now()        %6.1f ns/op  (vDSO: no mode switch)\n", float64(time.Since(start).Nanoseconds())/n)

	start = time.Now()
	for range n {
		sink += int64(syscall.Getpid() & 1)
	}
	fmt.Printf("syscall.Getpid()  %6.1f ns/op  (real syscall: user->kernel->user)\n", float64(time.Since(start).Nanoseconds())/n)
}
