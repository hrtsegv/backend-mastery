//go:build linux

// vmem shows the difference between reserving address space and using
// physical memory: allocate 1 GiB, touch it, release it, and watch VmSize,
// VmRSS, and the minor page-fault counter at each step.
//
//	go run ./02-operating-systems/vmem
package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
)

const size = 1 << 30 // 1 GiB

func main() {
	report("start")

	buf := make([]byte, size) // address space reserved; pages not yet present
	report("after make([]byte, 1 GiB)")

	start := time.Now()
	for i := 0; i < len(buf); i += 4096 {
		buf[i] = 1 // first touch of each page: a minor fault, a zero page mapped
	}
	fmt.Printf("    (touching every page took %v)\n", time.Since(start))
	report("after touching every page")

	start = time.Now()
	for i := 0; i < len(buf); i += 4096 {
		buf[i] = 2 // pages already present: no faults this time
	}
	fmt.Printf("    (touching every page again took %v)\n", time.Since(start))
	report("after touching every page again")

	buf = nil
	runtime.GC()
	debug.FreeOSMemory() // ask the runtime to return freed spans to the OS now
	report("after release + GC + FreeOSMemory")
}

func report(label string) {
	var ru syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	st, _ := os.ReadFile("/proc/self/status")
	var vmSize, vmRSS string
	for _, l := range strings.Split(string(st), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "VmSize:":
			vmSize = f[1] + " kB"
		case "VmRSS:":
			vmRSS = f[1] + " kB"
		}
	}
	fmt.Printf("%-36s VmSize %12s   VmRSS %12s   minor faults %8d\n", label, vmSize, vmRSS, ru.Minflt)
}
