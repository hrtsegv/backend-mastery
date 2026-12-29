//go:build linux

// cachelab shows what one reader who's hours behind does to everybody else. A writer appends to a
// log and syncs it, and a reader who's five seconds behind reads what was written. Then somebody
// starts to read an old file. The lab runs in a cgroup with little memory, so that the page cache is
// small, as it is on a broker whose data is much larger than its memory.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	block  = 64 << 10
	pause  = 2 * time.Millisecond // a round of the writer: 64 KB, about 30 MB/s
	behind = 5 * time.Second
	phase  = 6 * time.Second
	oldMB  = 3000
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	dir := flag.String("dir", "/var/tmp", "on a real disk, with 4 GB of space")
	memory := flag.String("memory", "600M", "for the program and the page cache of its files")
	inside := flag.Bool("inside", false, "is set by the lab itself")
	flag.Parse()
	if !*inside {
		self, err := os.Executable()
		check(err)
		cmd := exec.Command("systemd-run", "--user", "--scope", "--quiet", "-p", "MemoryMax="+*memory, "-p", "MemorySwapMax=0",
			self, "-inside", "-dir", *dir)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			log.Fatalf("%v (the lab needs systemd-run --user, and cgroups v2)", err)
		}
		return
	}
	work, err := os.MkdirTemp(*dir, "cachelab")
	check(err)
	defer os.RemoveAll(work)
	old := filepath.Join(work, "old")
	writeOld(old)

	var stop, limit, forget, reading atomic.Bool
	var oldBytes atomic.Int64
	go func() { // the one who's hours behind
		f, err := os.Open(old)
		check(err)
		p := make([]byte, 1<<20)
		at := int64(0)
		for !stop.Load() {
			if !reading.Load() {
				time.Sleep(time.Millisecond)
				continue
			}
			n, err := f.ReadAt(p, at)
			if err != nil {
				at = 0
				check(unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)) // the next round is from the disk, too
				continue
			}
			if forget.Load() {
				check(unix.Fadvise(int(f.Fd()), at, int64(n), unix.FADV_DONTNEED))
			}
			at += int64(n)
			oldBytes.Add(int64(n))
			if limit.Load() {
				time.Sleep(10 * time.Millisecond) // less than 100 MB/s
			}
		}
	}()

	f, err := os.Create(filepath.Join(work, "log"))
	check(err)
	var written atomic.Int64
	syncs := make(chan time.Duration, 1<<20)
	go func() {
		p := make([]byte, block)
		for !stop.Load() {
			began := time.Now()
			_, err := f.Write(p)
			check(err)
			check(f.Sync())
			syncs <- time.Since(began)
			written.Add(block)
			time.Sleep(time.Until(began.Add(pause)))
		}
	}()
	reads := make(chan time.Duration, 1<<20)
	go func() { // the one who's five seconds behind
		p := make([]byte, block)
		type mark struct {
			at  time.Time
			end int64
		}
		var marks []mark
		at := int64(0)
		for !stop.Load() {
			time.Sleep(pause)
			marks = append(marks, mark{time.Now(), written.Load()})
			for len(marks) > 0 && time.Since(marks[0].at) > behind {
				for ; at < marks[0].end; at += block {
					began := time.Now()
					_, err := f.ReadAt(p, at)
					check(err)
					reads <- time.Since(began)
				}
				marks = marks[1:]
			}
		}
	}()
	time.Sleep(behind + time.Second)

	fmt.Printf("memory for the page cache: %s. The writer syncs 64 KB at a time\n\n", *memory)
	fmt.Println("                                            write+sync        a read, 5 s behind    from disk   old reader")
	for _, c := range []struct {
		name                   string
		reading, forget, limit bool
	}{
		{"nobody reads old data", false, false, false},
		{"one reads old data as fast as it can", true, false, false},
		{"... and forgets what it has read", true, true, false},
		{"... and only gets 100 MB/s", true, true, true},
		{"nobody reads old data", false, false, false},
	} {
		reading.Store(c.reading)
		forget.Store(c.forget)
		limit.Store(c.limit)
		time.Sleep(time.Second)
		drain(syncs)
		drain(reads)
		oldBytes.Store(0)
		time.Sleep(phase)
		mb := float64(oldBytes.Load()) / 1e6 / phase.Seconds()
		s, r := drain(syncs), drain(reads)
		disk := 0
		for _, d := range r {
			if d > 60*time.Microsecond { // 64 KB from memory take about 10 µs
				disk++
			}
		}
		fmt.Printf("%-38s p50 %4.1f  p99 %5.1f ms   p50 %4.0f  p99 %6.0f µs   %5.1f%%   %6.0f MB/s\n", c.name, ms(s, 0.5), ms(s, 0.99),
			1000*ms(r, 0.5), 1000*ms(r, 0.99), 100*float64(disk)/float64(max(1, len(r))), mb)
	}
	stop.Store(true)
}

func ms(d []time.Duration, q float64) float64 {
	if len(d) == 0 {
		return 0
	}
	return float64(d[int(q*float64(len(d)-1))].Microseconds()) / 1000
}

func drain(c chan time.Duration) (all []time.Duration) {
	for {
		select {
		case d := <-c:
			all = append(all, d)
		default:
			slices.Sort(all)
			return all
		}
	}
}

// writeOld writes the old file, and lets the kernel forget it.
func writeOld(name string) {
	f, err := os.Create(name)
	check(err)
	defer f.Close()
	p := make([]byte, 1<<20)
	for i := range p {
		p[i] = byte(i * 7)
	}
	for i := range oldMB {
		_, err := f.Write(p)
		check(err)
		if i%100 == 99 {
			check(syscall.Fdatasync(int(f.Fd())))
			check(unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED))
		}
	}
	check(f.Sync())
	check(unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED))
}
