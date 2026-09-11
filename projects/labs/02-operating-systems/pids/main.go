//go:build linux

// pids parks goroutines in a blocking system call so that each one needs an
// OS thread, and keeps going until thread creation fails. Under a cgroup
// pids limit the kernel refuses new threads, and the Go runtime, which
// cannot continue without them, aborts the whole process.
//
//	docker run --rm --pids-limit=64 ... /tmp/pids
package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

func main() {
	fmt.Printf("pids.max=%s pids.current=%s\n", strings.TrimSpace(read("/sys/fs/cgroup/pids.max")), strings.TrimSpace(read("/sys/fs/cgroup/pids.current")))
	ts := syscall.NsecToTimespec(int64(30 * time.Second))
	for i := 1; ; i++ {
		go func() { syscall.Nanosleep(&ts, nil) }()
		time.Sleep(5 * time.Millisecond)
		if i%20 == 0 {
			fmt.Printf("%3d goroutines in blocking syscalls; pids.current=%s\n", i, strings.TrimSpace(read("/sys/fs/cgroup/pids.current")))
		}
	}
}

func read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "?"
	}
	return string(b)
}
