//go:build linux

// writepath measures the latency of a 4 KiB write under different
// durability regimes: buffered write only; write + fdatasync; write + fsync;
// O_DIRECT (bypassing the page cache, no flush); O_DIRECT + fsync; O_SYNC.
//
//	go run ./02-operating-systems/writepath -dir /tmp
//
// Try -dir on a tmpfs, the container's overlay filesystem, and a bind
// mount; the numbers say what each one promises.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func main() {
	dir := flag.String("dir", os.TempDir(), "directory to write in")
	n := flag.Int("n", 200, "writes per regime")
	flag.Parse()

	// O_DIRECT needs a buffer aligned to the logical block size (4 KiB is safe).
	raw := make([]byte, 8192)
	off := 4096 - int(uintptr(unsafe.Pointer(&raw[0]))%4096)
	buf := raw[off : off+4096]
	for i := range buf {
		buf[i] = byte(i)
	}

	type regime struct {
		name  string
		flags int
		sync  func(*os.File) error
	}
	regimes := []regime{
		{"write only (page cache)", os.O_RDWR | os.O_CREATE, func(*os.File) error { return nil }},
		{"write + fdatasync", os.O_RDWR | os.O_CREATE, func(f *os.File) error { return unix.Fdatasync(int(f.Fd())) }},
		{"write + fsync", os.O_RDWR | os.O_CREATE, func(f *os.File) error { return f.Sync() }},
		{"O_DIRECT write", os.O_RDWR | os.O_CREATE | unix.O_DIRECT, func(*os.File) error { return nil }},
		{"O_DIRECT write + fsync", os.O_RDWR | os.O_CREATE | unix.O_DIRECT, func(f *os.File) error { return f.Sync() }},
		{"O_SYNC write", os.O_RDWR | os.O_CREATE | unix.O_SYNC, func(*os.File) error { return nil }},
	}
	fmt.Printf("dir=%s  (%d × 4 KiB writes per regime)\n", *dir, *n)
	for _, r := range regimes {
		path := filepath.Join(*dir, "writepath.bin")
		f, err := os.OpenFile(path, r.flags, 0o644)
		if err != nil {
			fmt.Printf("%-26s unsupported here: %v\n", r.name, err)
			continue
		}
		var worst time.Duration
		start := time.Now()
		ok := true
		for i := range *n {
			t := time.Now()
			if _, err := f.WriteAt(buf, int64(i)*4096); err != nil {
				fmt.Printf("%-26s write failed: %v\n", r.name, err)
				ok = false
				break
			}
			if err := r.sync(f); err != nil {
				fmt.Printf("%-26s sync failed: %v\n", r.name, err)
				ok = false
				break
			}
			if d := time.Since(t); d > worst {
				worst = d
			}
		}
		el := time.Since(start)
		f.Close()
		os.Remove(path)
		if ok {
			fmt.Printf("%-26s %9.1f µs/op   worst %v\n", r.name, float64(el.Microseconds())/float64(*n), worst.Round(time.Microsecond))
		}
	}
}
