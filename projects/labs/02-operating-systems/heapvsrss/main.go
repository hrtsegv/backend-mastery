//go:build linux

// heapvsrss keeps ~100 MiB of live data while allocating garbage quickly,
// and prints what the Go runtime thinks it is using next to what the kernel
// sees (VmRSS). Compare:
//
//	go run ./02-operating-systems/heapvsrss
//	GOGC=400 go run ./02-operating-systems/heapvsrss
//	GOMEMLIMIT=150MiB go run ./02-operating-systems/heapvsrss
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

// sink is a package variable, so the compiler can't drop the garbage below.
var sink []byte

func main() {
	live := make([][]byte, 0, 100)
	for range 100 {
		b := make([]byte, 1<<20) // 100 MiB that stays reachable
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1 // touch every page so it is resident, not just reserved
		}
		live = append(live, b)
	}
	fmt.Printf("%8s %10s %10s %10s %10s %10s %6s\n", "t", "HeapAlloc", "HeapInuse", "HeapSys", "Sys", "VmRSS", "GCs")
	stop := time.After(5 * time.Second)
	tick := time.NewTicker(500 * time.Millisecond)
	start := time.Now()
	var checksum int
	for {
		select {
		case <-stop:
			fmt.Println("checksum", checksum) // the live data is genuinely used
			return
		case <-tick.C:
			for _, b := range live {
				checksum += int(b[0]) // keeps `live` live at every tick
			}
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			fmt.Printf("%7.1fs %8d MB %8d MB %8d MB %8d MB %8d MB %6d\n",
				time.Since(start).Seconds(), ms.HeapAlloc>>20, ms.HeapInuse>>20, ms.HeapSys>>20, ms.Sys>>20, rss()>>20, ms.NumGC)
		default:
			sink = make([]byte, 64<<10) // garbage: 64 KiB, dropped immediately
		}
	}
}

func rss() uint64 {
	b, _ := os.ReadFile("/proc/self/status")
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") {
			var kb uint64
			fmt.Sscan(strings.Fields(l)[1], &kb)
			return kb << 10
		}
	}
	return 0
}
