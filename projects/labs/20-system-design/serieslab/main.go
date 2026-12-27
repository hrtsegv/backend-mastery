//go:build linux

// Command serieslab writes the same measurements to a real disk in three ways and asks each of them
// the same questions. Then it looks for a few series among a million, and it plays a busy day of a
// metrics system.
//
//	go run ./20-system-design/serieslab    # 17 s, Linux, 1 GB of disk space for a moment
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	series  = 20_000
	scrapes = 960 // one every 15 s: four hours
	sample  = 16  // bytes: time and value, not compressed
	block   = 120 // scrapes that are collected in memory before they're turned
)

func main() {
	dir := flag.String("dir", "/var/tmp", "a directory on a real disk")
	flag.Parse()
	tmp, err := os.MkdirTemp(*dir, "serieslab")
	check(err)
	defer os.RemoveAll(tmp)
	turn(tmp)
	find()
	day()
}

// ---- 1. three ways to write the same thing

// value returns the sample of a series at a moment. Its content doesn't matter here.
func value(b []byte, s, t int) {
	binary.LittleEndian.PutUint64(b, uint64(t)*15_000)
	binary.LittleEndian.PutUint64(b[8:], math.Float64bits(float64(s+t)))
}

// used returns how many bytes this process has read from and written to the disk.
func used() (read, written int64) {
	text, err := os.ReadFile("/proc/self/io")
	check(err)
	for line := range strings.Lines(string(text)) {
		fmt.Sscanf(line, "read_bytes: %d", &read)
		fmt.Sscanf(line, "write_bytes: %d", &written)
	}
	return read, written
}

type layout struct {
	name           string
	written        int64 // to the disk, for how much data?
	data           int64
	perScrape      time.Duration
	one, some, all answer
}

type answer struct {
	read int64
	took time.Duration
}

func turn(dir string) {
	ways := []layout{asItComes(dir), byPlace(dir), collected(dir)}
	fmt.Printf("1. %s series, one sample every 15 s for four hours: %.0f MB. Each scrape is safe on the disk.\n",
		group(series), series*scrapes*sample/1e6)
	fmt.Printf("   %-34s %18s %11s | %-20s %-20s %-20s\n", "", "written per byte", "per scrape", "one series, 4 h", "100 series, 4 h", "all, one moment")
	for _, w := range ways {
		fmt.Printf("   %-34s %17.1fx %8.1f ms |", w.name, float64(w.written)/float64(w.data), ms(w.perScrape))
		for _, a := range []answer{w.one, w.some, w.all} {
			fmt.Printf(" %8s %7.1f ms  ", size(a.read), ms(a.took))
		}
		fmt.Println()
	}
}

// asItComes appends all samples of a scrape to the end of one file.
func asItComes(dir string) layout {
	f := create(dir, "arrival")
	defer f.Close()
	l := layout{name: "appended as it comes", data: series * scrapes * sample}
	buf := make([]byte, series*sample)
	_, before := used()
	start := time.Now()
	for t := range scrapes {
		for s := range series {
			value(buf[s*sample:], s, t)
		}
		_, err := f.Write(buf)
		check(err)
		check(unix.Fdatasync(int(f.Fd())))
	}
	l.perScrape = time.Since(start) / scrapes
	_, after := used()
	l.written = after - before

	small := make([]byte, sample)
	l.one = ask(f, func() {
		for t := range scrapes {
			read(f, small, int64(t*series+4711)*sample)
		}
	})
	l.some = ask(f, func() { // 100 out of 20,000 are in nearly every page of the file: read it all
		big := make([]byte, 1<<20)
		for at := int64(0); at < series*scrapes*sample; at += int64(len(big)) {
			f.ReadAt(big, at)
		}
	})
	l.all = ask(f, func() { read(f, buf, 500*series*sample) })
	return l
}

// byPlace gives every series its own region, so each scrape changes a page in each of them.
func byPlace(dir string) layout {
	const measured = 20 // scrapes: a whole day of this would wear out the disk
	f := create(dir, "place")
	defer f.Close()
	l := layout{name: "each series has its place", data: series * measured * sample}
	region := make([]byte, scrapes*sample)
	for s := range series { // the file as it looks in the end
		for t := range scrapes {
			value(region[t*sample:], s, t)
		}
		_, err := f.Write(region)
		check(err)
	}
	check(f.Sync())
	_, before := used()
	start := time.Now()
	for t := range measured {
		for s := range series {
			value(region, s, t)
			_, err := f.WriteAt(region[:sample], int64(s*scrapes+t)*sample)
			check(err)
		}
		check(unix.Fdatasync(int(f.Fd())))
	}
	l.perScrape = time.Since(start) / measured
	_, after := used()
	l.written = after - before

	l.one = ask(f, func() { read(f, region, 4711*scrapes*sample) })
	l.some = ask(f, func() {
		for i := range 100 {
			read(f, region, int64(i*200+11)*scrapes*sample)
		}
	})
	l.all = ask(f, func() {
		for s := range series {
			read(f, region[:sample], int64(s*scrapes+500)*sample)
		}
	})
	return l
}

// collected keeps the last samples in memory and writes them twice: at once to a log, in case the
// machine fails, and after 120 scrapes to a block in which each series lies in one piece.
func collected(dir string) layout {
	blocks, wal := create(dir, "blocks"), create(dir, "wal")
	defer blocks.Close()
	defer wal.Close()
	l := layout{name: "collected in memory, then turned", data: series * scrapes * sample}
	buf, memory := make([]byte, series*sample), make([]byte, series*block*sample)
	_, before := used()
	start := time.Now()
	for t := range scrapes {
		for s := range series {
			value(buf[s*sample:], s, t)
			copy(memory[(s*block+t%block)*sample:], buf[s*sample:(s+1)*sample])
		}
		_, err := wal.Write(buf)
		check(err)
		check(unix.Fdatasync(int(wal.Fd())))
		if t%block == block-1 {
			_, err := blocks.Write(memory)
			check(err)
			check(unix.Fdatasync(int(blocks.Fd())))
			check(wal.Truncate(0))
			_, err = wal.Seek(0, 0)
			check(err)
		}
	}
	l.perScrape = time.Since(start) / scrapes
	_, after := used()
	l.written = after - before

	piece := make([]byte, block*sample)
	get := func(s int) {
		for b := range scrapes / block {
			read(blocks, piece, int64((b*series+s)*block)*sample)
		}
	}
	l.one = ask(blocks, func() { get(4711) })
	l.some = ask(blocks, func() {
		for i := range 100 {
			get(i*200 + 11)
		}
	})
	l.all = ask(blocks, func() { read(blocks, memory, 4*series*block*sample) })
	return l
}

// ask measures one question. It forgets the file in memory before each of three attempts, and the
// fastest one counts, because a laptop sometimes stops for 25 ms.
func ask(f *os.File, question func()) (best answer) {
	check(unix.Fdatasync(int(f.Fd())))
	check(unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_RANDOM)) // read only what's asked for
	for i := range 3 {
		check(unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED))
		before, _ := used()
		start := time.Now()
		question()
		took := time.Since(start)
		after, _ := used()
		if i == 0 || took < best.took {
			best = answer{after - before, took}
		}
	}
	return best
}

func create(dir, name string) *os.File {
	f, err := os.Create(filepath.Join(dir, name))
	check(err)
	return f
}

func read(f *os.File, b []byte, at int64) {
	_, err := f.ReadAt(b, at)
	check(err)
}

// ---- 2. which series?

// find looks for the series of one service with status 500 among a million: once by looking at all
// of them, once with a list for each label.
func find() {
	const n = 1_000_000
	var all []string
	lists := map[string][]uint32{}
	r := rand.New(rand.NewPCG(20, 11))
	bytes := 0
	for id := range uint32(n) {
		service := r.IntN(200)
		labels := []string{
			fmt.Sprintf(`service="s%d"`, service),
			fmt.Sprintf(`pod="s%d-%d"`, service, r.IntN(40)),
			fmt.Sprintf(`route="/r%d"`, r.IntN(30)),
			fmt.Sprintf(`status="%d"`, []int{200, 201, 400, 404, 500}[r.IntN(5)]),
		}
		for _, l := range labels {
			lists[l] = append(lists[l], id)
			bytes += 4
		}
		all = append(all, "{"+strings.Join(labels, ",")+"}")
	}
	fmt.Printf("\n2. One million series. Which ones have service=\"s17\" and status=\"500\"?\n")
	best := func(f func() int) (n int, took time.Duration) {
		took = time.Hour
		for range 20 {
			start := time.Now()
			n = f()
			took = min(took, time.Since(start))
		}
		return n, took
	}
	n1, scan := best(func() (found int) {
		for _, s := range all {
			if strings.Contains(s, `service="s17"`) && strings.Contains(s, `status="500"`) {
				found++
			}
		}
		return found
	})
	n2, cut := best(func() (found int) {
		short, long := lists[`service="s17"`], lists[`status="500"`]
		if len(short) > len(long) {
			short, long = long, short
		}
		for _, id := range short { // for each of the few, jump into the long list
			i := sort.Search(len(long), func(i int) bool { return long[i] >= id })
			if i < len(long) && long[i] == id {
				found++
			}
			long = long[i:]
		}
		return found
	})
	if n1 != n2 {
		log.Fatal("different answers: ", n1, n2)
	}
	fmt.Printf("   %-34s %9.2f ms, %s series\n", "look at every series", ms(scan), group(n1))
	fmt.Printf("   %-34s %9.2f ms. The lists need %d MB.\n", "one sorted list for each label", ms(cut), bytes/1e6)
}

// ---- 3. a busy day

const (
	services = 1000
	pods     = 40     // of each service
	perPod   = 500    // series
	alone    = 30     // of these, how many make sense for a single pod (memory, processor, ...)
	kb       = 8.3    // of memory for each series: Mimir's documentation plans 2.5 GB for 300,000
	keep     = 60     // minutes that a dead series stays at least
	cut      = 120    // every two hours, the memory is written to a block and cleaned
	surge    = 12_000 // additional pods at 8:55
)

// day follows the number of series in memory, minute by minute. A pod that's replaced leaves its
// series behind, because the new one has another name.
func day() {
	r := rand.New(rand.NewPCG(20, 11))
	replaced := make([]int, 24*60) // pods per minute
	for range services {           // each service is deployed once, between 9 and 18 o'clock
		at := 9*60 + r.IntN(9*60)
		for i := range pods {
			replaced[at+i/8]++ // eight per minute
		}
	}
	type way struct {
		name            string
		pod, service    float64
		inMemory, worst float64
		at              int
		line            []float64
	}
	ways := []*way{
		{name: "everything, for each pod", pod: perPod},
		{name: "30 for each pod, the rest summed up", pod: alone, service: perPod - alone},
		{name: "only sums for each service", service: perPod - alone},
	}
	show := []int{8 * 60, 9*60 + 10, 12*60 + 59, 13*60 + 5, 14*60 + 59, 15*60 + 35, 17*60 + 30, 23 * 60}
	alive := services * pods
	died := make([]int, 24*60) // still in memory
	for m := range 24 * 60 {
		if m >= 8*60+55 && m < 9*60+5 {
			alive += surge / 10
		}
		if m == 20*60 {
			alive -= surge
			died[m] += surge
		}
		died[m] += replaced[m]
		if m >= 14*60 && m < 15*60+30 { // all machines get an update, so every pod moves
			died[m] += alive / 90
		}
		if m%cut == cut/2 { // 1:00, 3:00, 5:00, ...
			for i := range max(0, m-keep) {
				died[i] = 0
			}
		}
		dead := 0
		for _, d := range died {
			dead += d
		}
		for _, w := range ways {
			w.inMemory = float64(alive+dead)*w.pod + services*w.service
			if w.inMemory > w.worst {
				w.worst, w.at = w.inMemory, m
			}
			if slices.Contains(show, m) {
				w.line = append(w.line, w.inMemory/1e6)
			}
		}
	}
	fmt.Printf("\n3. A day with %s services, %s pods and %d series each: %d million series are alive.\n",
		group(services), group(services*pods), perPod, services*pods*perPod/1_000_000)
	fmt.Println("   8:55 12,000 more pods. 9:00-18:00 each service is deployed once. 14:00-15:30 all machines are updated.")
	fmt.Printf("   %-36s", "million series in memory")
	for _, m := range show {
		fmt.Printf(" %5s", clock(m))
	}
	fmt.Printf(" | %-26s\n", "at worst")
	for _, w := range ways {
		fmt.Printf("   %-36s", w.name)
		for _, v := range w.line {
			fmt.Printf(" %5.1f", v)
		}
		fmt.Printf(" | %5.1f at %s, %4.0f GB in 3 copies\n", w.worst/1e6, clock(w.at), w.worst*kb*3/1e6)
	}
}

func clock(m int) string { return fmt.Sprintf("%d:%02d", m/60, m%60) }

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func size(b int64) string {
	if b < 1e6 {
		return fmt.Sprintf("%.0f KB", float64(b)/1e3)
	}
	return fmt.Sprintf("%.1f MB", float64(b)/1e6)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
