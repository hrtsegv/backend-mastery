//go:build linux

// coldwarm reads a file with a cold page cache and then with a warm one, and
// uses mincore(2) to show how much of the file is resident at each point.
// It evicts the file's pages with posix_fadvise(DONTNEED), which needs no
// privileges, instead of drop_caches, which does.
//
//	go run ./02-operating-systems/coldwarm -size-mb 1024 -path /tmp/cold.bin
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func main() {
	sizeMB := flag.Int("size-mb", 1024, "file size in MiB")
	path := flag.String("path", "/tmp/coldwarm.bin", "where to create the file")
	flag.Parse()
	size := int64(*sizeMB) << 20

	f, err := os.Create(*path)
	if err != nil {
		panic(err)
	}
	defer os.Remove(*path)
	chunk := make([]byte, 1<<20)
	for i := range chunk {
		chunk[i] = byte(i)
	}
	for written := int64(0); written < size; written += int64(len(chunk)) {
		f.Write(chunk)
	}
	f.Sync()
	fmt.Printf("wrote and fsynced %d MiB; resident: %s\n", *sizeMB, resident(f, size))

	unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
	fmt.Printf("after fadvise(DONTNEED);  resident: %s\n", resident(f, size))

	for _, label := range []string{"cold read", "warm read", "warm read again"} {
		f.Seek(0, io.SeekStart)
		start := time.Now()
		n, _ := io.Copy(io.Discard, f)
		el := time.Since(start)
		fmt.Printf("%-16s %6.0f MB/s  (%v)   resident: %s\n", label, float64(n)/el.Seconds()/1e6, el.Round(time.Millisecond), resident(f, size))
	}
}

// resident maps the file and asks the kernel which pages are in the cache.
func resident(f *os.File, size int64) string {
	m, err := unix.Mmap(int(f.Fd()), 0, int(size), unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		return "mmap failed: " + err.Error()
	}
	defer unix.Munmap(m)
	vec := make([]byte, (size+4095)/4096)
	// x/sys/unix has no Linux wrapper for mincore(2); call it directly.
	if _, _, errno := unix.Syscall(unix.SYS_MINCORE, uintptr(unsafe.Pointer(&m[0])), uintptr(len(m)), uintptr(unsafe.Pointer(&vec[0]))); errno != 0 {
		return "mincore failed: " + errno.Error()
	}
	in := 0
	for _, v := range vec {
		if v&1 == 1 {
			in++
		}
	}
	return fmt.Sprintf("%3d%% (%d of %d pages)", in*100/len(vec), in, len(vec))
}
