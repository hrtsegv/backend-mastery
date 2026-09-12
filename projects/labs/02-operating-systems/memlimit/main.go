//go:build linux

// memlimit prints the runtime's memory limit next to the cgroup's, to show
// whether the Go version in use derives GOMEMLIMIT from the container.
//
//	docker run --rm --memory=256m ... go run ./02-operating-systems/memlimit
package main

import (
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"strings"
)

func main() {
	l := debug.SetMemoryLimit(-1) // -1 queries without changing
	b, _ := os.ReadFile("/sys/fs/cgroup/memory.max")
	fmt.Printf("cgroup memory.max:        %s\n", strings.TrimSpace(string(b)))
	fmt.Printf("runtime memory limit:     %d\n", l)
	fmt.Printf("limit is unset (MaxInt64): %v\n", l == math.MaxInt64)
	fmt.Printf("GOMEMLIMIT env:           %q\n", os.Getenv("GOMEMLIMIT"))
}
