//go:build linux

// Command devlab reads a disposable file with O_DIRECT, so every read reaches
// the device instead of the page cache. It shows what queue depth and request
// size do to the same drive. It is a teaching measurement, not a fio
// replacement: short runs, one file, goroutines blocked in pread.
// Run from projects/labs: go run ./07-storage-engines/devlab -dir /tmp
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const align = 4096 // satisfies the buffer, offset and length rules of common devices

// alignedBuf returns n bytes whose address is a multiple of align.
func alignedBuf(n int) []byte {
	b := make([]byte, n+align)
	off := int(-uintptr(unsafe.Pointer(&b[0])) & (align - 1))
	return b[off : off+n : off+n]
}

func main() {
	dir := flag.String("dir", "", "directory for the disposable file (choose a real filesystem)")
	mib := flag.Int("mib", 1024, "file size in MiB (64..8192)")
	dur := flag.Duration("dur", 3*time.Second, "time per row")
	flag.Parse()
	if *mib < 64 || *mib > 8192 || *dur <= 0 {
		panic("invalid experiment size")
	}
	name := create(*dir, *mib)
	defer os.Remove(name)

	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_DIRECT, 0)
	check(err)
	defer f.Close()
	size := int64(*mib) << 20

	fmt.Printf("%s; O_DIRECT reads of a %d MiB file; %s per row\n", runtime.Version(), *mib, *dur)
	fmt.Printf("%-12s %6s %6s %10s %9s %9s %9s\n", "pattern", "size", "queue", "reads/s", "MB/s", "p50", "p99")
	for _, r := range []struct {
		random bool
		block  int
		queue  int
	}{
		{true, 4 << 10, 1}, {true, 4 << 10, 4}, {true, 4 << 10, 16}, {true, 4 << 10, 64},
		{false, 4 << 10, 1}, {false, 1 << 20, 1}, {false, 1 << 20, 4},
	} {
		measure(f, size, r.random, r.block, r.queue, *dur)
	}
}

// create writes incompressible data so the drive cannot shortcut the reads.
func create(dir string, mib int) string {
	f, err := os.CreateTemp(dir, "bem-devlab-*")
	check(err)
	defer f.Close()
	rng := rand.NewChaCha8([32]byte{7, 11})
	chunk := make([]byte, 1<<20)
	for range mib {
		rng.Read(chunk)
		if _, err := f.Write(chunk); err != nil {
			os.Remove(f.Name())
			panic(err)
		}
	}
	check(f.Sync())
	return f.Name()
}

func measure(f *os.File, size int64, random bool, block, queue int, dur time.Duration) {
	var mu sync.Mutex
	var all []time.Duration
	var wg sync.WaitGroup
	blocks := size / int64(block)
	start := time.Now()
	for w := range queue {
		wg.Go(func() {
			buf := alignedBuf(block)
			rng := rand.New(rand.NewPCG(uint64(w), 11))
			next := blocks * int64(w) / int64(queue) // each worker streams its own region
			var lat []time.Duration
			for time.Since(start) < dur {
				i := next % blocks
				if random {
					i = rng.Int64N(blocks)
				}
				next++
				t := time.Now()
				_, err := f.ReadAt(buf, i*int64(block))
				lat = append(lat, time.Since(t))
				check(err)
			}
			mu.Lock()
			all = append(all, lat...)
			mu.Unlock()
		})
	}
	wg.Wait()
	secs := time.Since(start).Seconds()
	slices.Sort(all)
	pattern := "sequential"
	if random {
		pattern = "random"
	}
	fmt.Printf("%-12s %5dK %6d %10.0f %9.1f %9s %9s\n", pattern, block>>10, queue,
		float64(len(all))/secs, float64(len(all)*block)/secs/1e6,
		all[len(all)/2].Round(time.Microsecond), all[len(all)*99/100].Round(time.Microsecond))
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
