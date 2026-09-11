//go:build linux

// oom allocates and touches memory in steps, reporting what the cgroup
// memory controller sees, until the kernel kills it. Run inside a memory
// limit:
//
//	docker run --rm --memory=256m ... go run ./02-operating-systems/oom
//	docker run --rm --memory=256m ... go run ./02-operating-systems/oom -file /tmp/big
//
// With -file, it first reads a large file so the page cache fills the
// cgroup's accounted memory; note that this does NOT trigger the kill —
// cache is reclaimable — but anonymous memory does.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func main() {
	step := flag.Int("step-mb", 32, "MiB to allocate per step")
	file := flag.String("file", "", "optional file to read into the page cache first")
	flag.Parse()

	fmt.Printf("memory.max = %s\n", strings.TrimSpace(read("/sys/fs/cgroup/memory.max")))
	if *file != "" {
		f, err := os.Open(*file)
		if err != nil {
			panic(err)
		}
		n, _ := io.Copy(io.Discard, f)
		f.Close()
		fmt.Printf("read %d MiB of %s into the page cache\n", n>>20, *file)
		report("after reading the file")
	}

	var keep [][]byte
	for i := 1; ; i++ {
		b := make([]byte, *step<<20)
		for j := 0; j < len(b); j += 4096 {
			b[j] = 1
		}
		keep = append(keep, b)
		report(fmt.Sprintf("allocated %4d MiB anon", i**step))
		time.Sleep(100 * time.Millisecond)
	}
}

func report(label string) {
	cur := strings.TrimSpace(read("/sys/fs/cgroup/memory.current"))
	var anon, file string
	for _, l := range strings.Split(read("/sys/fs/cgroup/memory.stat"), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		switch f[0] {
		case "anon":
			anon = f[1]
		case "file":
			file = f[1]
		}
	}
	fmt.Printf("%-28s memory.current=%5s MiB  anon=%5s MiB  file=%5s MiB\n",
		label, mib(cur), mib(anon), mib(file))
}

func read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "?"
	}
	return string(b)
}

func mib(s string) string {
	var n int64
	fmt.Sscan(s, &n)
	return fmt.Sprint(n >> 20)
}
