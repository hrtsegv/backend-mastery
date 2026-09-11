//go:build linux

// unlinkopen shows that deleting a file does not free its space while a
// process still holds it open — the classic "disk is full but du finds
// nothing" situation.
//
//	go run ./02-operating-systems/unlinkopen
package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func main() {
	path := "/tmp/unlinkopen.bin"
	free := func(label string) {
		var st unix.Statfs_t
		unix.Statfs("/tmp", &st)
		fmt.Printf("%-40s free on /tmp: %6d MiB\n", label, st.Bavail*uint64(st.Bsize)>>20)
	}
	free("before")

	f, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	f.Truncate(512 << 20)
	unix.Fallocate(int(f.Fd()), 0, 0, 512<<20) // actually reserve the blocks
	f.Sync()
	free("after creating a 512 MiB file")

	os.Remove(path)
	free("after unlink, file still open")
	target, _ := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	fmt.Printf("%-40s %s\n", "readlink /proc/self/fd/N:", target)

	f.Close()
	free("after close")
}
