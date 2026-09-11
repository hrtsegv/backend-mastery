//go:build linux

// bufwrite writes 200,000 short lines to a file, once with one write(2) per
// line and once through bufio. Time it, then count the system calls:
//
//	strace -c -f -o /tmp/unbuf.txt ./bufwrite -mode unbuffered
//	strace -c -f -o /tmp/buf.txt   ./bufwrite -mode buffered
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	mode := flag.String("mode", "both", "unbuffered | buffered | both")
	lines := flag.Int("lines", 200_000, "lines to write")
	flag.Parse()

	f, err := os.CreateTemp("", "bufwrite-*")
	if err != nil {
		panic(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	line := []byte("2026-09-12T10:00:00Z INFO request handled id=123456 status=200 dur=3ms\n")

	if *mode == "unbuffered" || *mode == "both" {
		start := time.Now()
		for range *lines {
			f.Write(line) // one write(2) per line
		}
		fmt.Printf("unbuffered: %d lines in %v\n", *lines, time.Since(start))
	}
	if *mode == "buffered" || *mode == "both" {
		start := time.Now()
		w := bufio.NewWriterSize(f, 64<<10)
		for range *lines {
			w.Write(line) // copied into a 64 KiB buffer; write(2) when it fills
		}
		w.Flush()
		fmt.Printf("buffered:   %d lines in %v\n", *lines, time.Since(start))
	}
}
