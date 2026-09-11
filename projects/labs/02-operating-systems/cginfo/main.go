//go:build linux

// cginfo prints what the cgroup v2 controllers say about this container
// next to what the Go runtime concluded from them.
//
//	docker run --rm --cpus=2 --memory=512m --pids-limit=64 ... go run ./02-operating-systems/cginfo
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

func main() {
	fmt.Printf("/proc/self/cgroup:    %s\n", strings.TrimSpace(read("/proc/self/cgroup")))
	for _, f := range []string{"cpu.max", "cpu.weight", "cpu.stat", "memory.max", "memory.high", "memory.current", "pids.max", "pids.current"} {
		v := strings.TrimSpace(read("/sys/fs/cgroup/" + f))
		if strings.Contains(v, "\n") {
			v = "\n    " + strings.ReplaceAll(v, "\n", "\n    ")
		}
		fmt.Printf("%-22s %s\n", f+":", v)
	}
	fmt.Printf("%-22s %d\n", "runtime.NumCPU():", runtime.NumCPU())
	fmt.Printf("%-22s %d\n", "runtime.GOMAXPROCS(0):", runtime.GOMAXPROCS(0))
	fmt.Printf("%-22s %q\n", "GOMAXPROCS env:", os.Getenv("GOMAXPROCS"))
}

func read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "(" + err.Error() + ")"
	}
	return string(b)
}
