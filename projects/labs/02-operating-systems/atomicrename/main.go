//go:build linux

// atomicrename compares two ways of replacing a file's contents while a
// reader keeps reading it: truncate-and-overwrite in place, and write a
// temp file, fsync, rename over the original. The reader counts how many
// times it observed an empty or partial file.
//
//	go run ./02-operating-systems/atomicrename
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

const (
	content  = 256 << 10 // 256 KiB payload
	duration = 2 * time.Second
)

func main() {
	dir, _ := os.MkdirTemp("", "atomic-*")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "config.json")
	payload := bytes.Repeat([]byte("x"), content)
	os.WriteFile(path, payload, 0o644)

	for _, mode := range []string{"overwrite in place", "temp + fsync + rename"} {
		var writes, reads, bad int64
		stop := make(chan struct{})
		go func() { // reader: read the file as fast as possible
			for {
				select {
				case <-stop:
					return
				default:
				}
				b, err := os.ReadFile(path)
				atomic.AddInt64(&reads, 1)
				if err != nil || len(b) != content {
					atomic.AddInt64(&bad, 1)
				}
			}
		}()
		deadline := time.Now().Add(duration)
		for time.Now().Before(deadline) {
			if mode == "overwrite in place" {
				f, _ := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o644) // FLAWED: do not copy
				f.Write(payload)
				f.Close()
			} else {
				tmp := path + ".tmp"
				f, _ := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
				f.Write(payload)
				f.Sync()
				f.Close()
				os.Rename(tmp, path) // atomic: readers see the old file or the new one, never a mix
			}
			writes++
		}
		close(stop)
		time.Sleep(50 * time.Millisecond)
		fmt.Printf("%-24s writes=%-6d reads=%-7d empty-or-partial reads=%d\n", mode, writes, atomic.LoadInt64(&reads), atomic.LoadInt64(&bad))
	}
}
