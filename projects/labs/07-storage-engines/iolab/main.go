// Command iolab measures cached reads and explicit sync batching on a disposable
// file. It does not drop caches, measure raw NVMe latency, or simulate power loss.
// Run from projects/labs: go run ./07-storage-engines/iolab -dir /tmp
package main

import (
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"runtime"
	"time"
)

func main() {
	dir := flag.String("dir", "", "directory for disposable files (choose a real filesystem)")
	mib := flag.Int("mib", 64, "cached-read working set in MiB (1..1024)")
	records := flag.Int("records", 256, "4 KiB records per sync-batching trial (1..65536)")
	flag.Parse()
	if *mib < 1 || *mib > 1024 || *records < 1 || *records > 65536 {
		panic("invalid experiment size")
	}
	fmt.Printf("%s %s/%s; read set=%d MiB; records=%d\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, *mib, *records)
	f, err := os.CreateTemp(*dir, "bem-iolab-*")
	check(err)
	defer os.Remove(f.Name())
	defer f.Close()
	data := make([]byte, *mib<<20)
	rng := rand.New(rand.NewPCG(7, 11))
	for i := range data {
		data[i] = byte(rng.Uint32())
	}
	n, err := f.Write(data)
	check(err)
	if n != len(data) {
		panic(io.ErrShortWrite)
	}
	check(f.Sync())
	buf := make([]byte, 4096)
	pages := len(data) / len(buf)
	order := rng.Perm(pages)
	for _, random := range []bool{false, true} {
		start := time.Now()
		var sum uint64
		for i := 0; i < pages; i++ {
			page := i
			if random {
				page = order[i]
			}
			n, err := f.ReadAt(buf, int64(page*len(buf)))
			check(err)
			if n != len(buf) {
				panic(io.ErrUnexpectedEOF)
			}
			sum += uint64(buf[0])
		}
		d := time.Since(start)
		fmt.Printf("cached random=%-5t %7.1f MiB/s checksum=%d\n", random, float64(*mib)/d.Seconds(), sum)
	}
	for _, batch := range []int{1, 16, 256} {
		check(f.Truncate(0))
		_, err := f.Seek(0, io.SeekStart)
		check(err)
		check(f.Sync())
		start := time.Now()
		syncs := 0
		for i := 0; i < *records; i++ {
			n, err := f.Write(buf)
			check(err)
			if n != len(buf) {
				panic(io.ErrShortWrite)
			}
			if (i+1)%batch == 0 || i+1 == *records {
				check(f.Sync())
				syncs++
			}
		}
		d := time.Since(start)
		fmt.Printf("sync batch=%3d syncs=%3d elapsed=%8.2f ms records/s=%9.0f\n", batch, syncs, float64(d.Microseconds())/1000, float64(*records)/d.Seconds())
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
