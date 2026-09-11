//go:build linux

// fds lists the file descriptors a Go program holds at startup, shows that
// dup'd descriptors share one file offset, then lowers its own descriptor
// limit and opens files until the kernel refuses.
//
//	go run ./02-operating-systems/fds
package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"syscall"
)

func main() {
	fmt.Println("== descriptors at startup ==")
	listFDs()

	fmt.Println("\n== dup shares the open file description (and its offset) ==")
	f, _ := os.CreateTemp("", "dup-*")
	defer os.Remove(f.Name())
	f.WriteString("0123456789")
	fd1 := int(f.Fd())
	fd2, _ := syscall.Dup(fd1)
	syscall.Seek(fd1, 0, 0)
	buf := make([]byte, 4)
	n, _ := syscall.Read(fd1, buf)
	fmt.Printf("read 4 bytes via fd %d: %q\n", fd1, buf[:n])
	n, _ = syscall.Read(fd2, buf)
	fmt.Printf("read 4 bytes via fd %d: %q   <- continues from the shared offset\n", fd2, buf[:n])
	syscall.Close(fd2)

	fmt.Println("\n== lowering RLIMIT_NOFILE and opening until EMFILE ==")
	var lim syscall.Rlimit
	syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim)
	fmt.Printf("limit before: soft=%d hard=%d (Go raises soft to hard at startup)\n", lim.Cur, lim.Max)
	lim.Cur = 32
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		panic(err)
	}
	baseline := countFDs() - 1 // count now (minus the handle used to list): at the limit, even reading /proc/self/fd needs a descriptor
	var opened []*os.File
	for i := 0; ; i++ {
		g, err := os.Open("/dev/null")
		if err != nil {
			fmt.Printf("open #%d failed: %v\n", i+1, err)
			break
		}
		opened = append(opened, g)
	}
	fmt.Printf("held %d new files before failing, on top of %d already open = %d of %d\n", len(opened), baseline, len(opened)+baseline, lim.Cur)
	for _, g := range opened {
		g.Close()
	}
}

func listFDs() {
	entries, _ := os.ReadDir("/proc/self/fd")
	nums := make([]int, 0, len(entries))
	for _, e := range entries {
		n, _ := strconv.Atoi(e.Name())
		nums = append(nums, n)
	}
	sort.Ints(nums)
	for _, n := range nums {
		target, _ := os.Readlink("/proc/self/fd/" + strconv.Itoa(n))
		fmt.Printf("  fd %2d -> %s\n", n, target)
	}
}

func countFDs() int {
	entries, _ := os.ReadDir("/proc/self/fd")
	return len(entries)
}
