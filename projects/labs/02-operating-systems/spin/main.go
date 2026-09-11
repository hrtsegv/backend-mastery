//go:build linux

// spin runs more CPU-bound goroutines than GOMAXPROCS and one goroutine
// that wants to print every 100 ms. The runtime preempts the spinning
// goroutines by sending SIGURG to their threads; trace it:
//
//	strace -f -e trace=tgkill,rt_sigreturn -o /tmp/spin.txt ./spin
//	grep -c SIGURG /tmp/spin.txt
package main

import (
	"fmt"
	"runtime"
	"time"
)

func main() {
	runtime.GOMAXPROCS(2)
	for range 4 { // 4 spinners on 2 Ps
		go func() {
			x := 0
			for {
				x++ // no function calls, no allocation: nothing cooperative to preempt at
			}
		}()
	}
	start := time.Now()
	for i := range 10 {
		time.Sleep(100 * time.Millisecond)
		fmt.Printf("tick %d at %v\n", i, time.Since(start).Round(time.Millisecond))
	}
}
