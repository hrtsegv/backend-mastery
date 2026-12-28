//go:build linux

// Command headlab measures what one sample costs on its way in: finding its series, compressing
// it, writing it to the log. Then it puts the parts together and looks for the highest rate, once
// in the obvious way and once in the way that Chapter 3 describes.
//
//	go run ./22-advanced-projects/headlab    # 45 s, Linux, 4 GB of memory, 3 GB of disk for a moment
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"hash/crc32"
	"hash/maphash"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"backend-mastery/labs/22-advanced-projects/internal/gorilla"
)

const (
	instances = 500
	each      = 2_000 // series of one instance: one batch
	total     = instances * each
)

type label struct{ name, value string }

type series struct {
	labels []label
	mu     sync.Mutex
	chunk  gorilla.Chunk
}

func labelsOf(i, j int) []label {
	return []label{
		{"__name__", "http_server_" + strconv.Itoa(j/40) + "_total"}, {"cluster", "eu-1"},
		{"instance", fmt.Sprintf("10.0.%d.%d:8080", i/250, i%250)}, {"job", "service-" + strconv.Itoa(i%40)},
		{"method", []string{"GET", "POST"}[j%2]}, {"route", "/v1/resource-" + strconv.Itoa(j/2%10) + "/{id}"},
		{"status", []string{"200", "500"}[j/20%2]},
	}
}

func text(l []label) string {
	var b strings.Builder
	b.WriteString(l[0].value)
	b.WriteByte('{')
	for i, x := range l[1:] {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(x.name)
		b.WriteString(`="`)
		b.WriteString(x.value)
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

func main() {
	dir := flag.String("dir", "/var/tmp", "a directory on a real disk")
	flag.Parse()
	tmp, err := os.MkdirTemp(*dir, "headlab")
	check(err)
	defer os.RemoveAll(tmp)
	warm()
	one(tmp)
	memory()
	together(tmp)
}

// warm runs all processors until the clock has settled.
func warm() {
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			x := uint32(1)
			for start := time.Now(); time.Since(start) < 8*time.Second; {
				for range 1_000_000 {
					x ^= x << 13
					x ^= x >> 17
				}
			}
			runtime.KeepAlive(x)
		})
	}
	wg.Wait()
}

// ---- 1. one processor, step by step

type sample struct {
	labels []label
	ref    uint32
	t      int64
	v      float64
}

func value(i, j, round int) float64 {
	if j%2 == 0 {
		return float64(j * 100)
	}
	return float64(j*100 + round*(37+(i+j)%50))
}

var seed = maphash.MakeSeed()

func hash(l []label) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	for _, x := range l {
		h.WriteString(x.name)
		h.WriteByte(0xff)
		h.WriteString(x.value)
		h.WriteByte(0xff)
	}
	return h.Sum64()
}

// parse reads one line of the text format: the name with its labels up to the last space, and the value.
func parse(line []byte, l []label) ([]label, float64) {
	l = l[:0]
	open := bytes.IndexByte(line, '{')
	l = append(l, label{"__name__", string(line[:open])})
	rest := line[open+1:]
	for {
		eq := bytes.IndexByte(rest, '=')
		name := string(rest[:eq])
		rest = rest[eq+2:]
		end := bytes.IndexByte(rest, '"')
		l = append(l, label{name, string(rest[:end])})
		rest = rest[end+1:]
		if rest[0] == '}' {
			break
		}
		rest = rest[1:]
	}
	v, err := strconv.ParseFloat(string(rest[2:]), 64)
	check(err)
	return l, v
}

func one(dir string) {
	fmt.Printf("1. %d series from %d instances. What one sample costs on one processor:\n", total, instances)
	byText := make(map[string]*series, total)
	byHash := make(map[uint64]*series, total)
	byRef := make([]*series, total)
	batches := make([][]sample, instances)
	lines := make([][]byte, instances)
	wire := make([][]byte, instances)
	for i := range instances {
		var b, w []byte
		for j := range each {
			l := labelsOf(i, j)
			s := &series{labels: l}
			byText[text(l)], byHash[hash(l)], byRef[i*each+j] = s, s, s
			batches[i] = append(batches[i], sample{l, uint32(i*each + j), 0, 0})
			b = append(b, text(l)...)
			b = append(b, ' ')
			b = strconv.AppendFloat(b, value(i, j, 1), 'g', -1, 64)
			b = append(b, '\n')
			w = binary.LittleEndian.AppendUint32(w, uint32(i*each+j))
			w = binary.LittleEndian.AppendUint64(w, uint64(value(i, j, 1)))
		}
		lines[i], wire[i] = b, w
	}
	order := make([]int, instances) // the instances arrive in any order
	for i := range order {
		order[i] = i * 197 % instances
	}
	line := func(name string, bytes float64, f func()) float64 {
		best := time.Hour
		for range 3 {
			start := time.Now()
			f()
			best = min(best, time.Since(start))
		}
		ns := float64(best.Nanoseconds()) / total
		size := ""
		if bytes > 0 {
			size = fmt.Sprintf("%6.1f bytes", bytes)
		}
		fmt.Printf("   %-58s %7.0f ns  %s\n", name, ns, size)
		return ns
	}
	found := 0
	size := func(b [][]byte) float64 {
		n := 0
		for _, x := range b {
			n += len(x)
		}
		return float64(n) / total
	}
	fmt.Println("   Finding the series")
	line("text: take the line apart, sort nothing, build the key", size(lines), func() {
		var l []label
		for _, i := range order {
			b := lines[i]
			for len(b) > 0 {
				end := bytes.IndexByte(b, '\n')
				l, _ = parse(b[:end], l)
				if byText[text(l)] != nil {
					found++
				}
				b = b[end+1:]
			}
		}
	})
	line("text: everything before the value is the key, as it is", 0, func() {
		for _, i := range order {
			for b := lines[i]; len(b) > 0; {
				end := bytes.IndexByte(b, '\n')
				at := bytes.LastIndexByte(b[:end], ' ')
				_, err := strconv.ParseFloat(string(b[at+1:end]), 64)
				check(err)
				if byText[string(b[:at])] != nil { // Go doesn't copy the key for this
					found++
				}
				b = b[end+1:]
			}
		}
	})
	line("labels are already apart: hash, look up, compare", 0, func() {
		for _, i := range order {
			for _, s := range batches[i] {
				if x := byHash[hash(s.labels)]; x != nil && slices.Equal(x.labels, s.labels) {
					found++
				}
			}
		}
	})
	line("a number that both sides have agreed on before", size(wire), func() {
		for _, i := range order {
			for b := wire[i]; len(b) > 0; b = b[12:] {
				if byRef[binary.LittleEndian.Uint32(b)] != nil {
					found++
				}
			}
		}
	})
	if found != 12*total {
		log.Fatal("not every series was found: ", found)
	}
	fmt.Println("   Compressing it into memory")
	round := 0
	compress := line("append to the piece of its series", 0, func() {
		round++
		for _, i := range order {
			for j := range each {
				byRef[i*each+j].chunk.Add(int64(round)*15_000, value(i, j, round))
			}
		}
	})
	f, err := os.Create(filepath.Join(dir, "one"))
	check(err)
	defer f.Close()
	fmt.Println("   The log: writing it (without sync), and reading it at the next start")
	logged := func(name string, rec func(b []byte, i int) []byte, load func(b []byte)) {
		var buf []byte
		write := line(name+", writing", float64(len(rec(nil, 7)))/each, func() {
			check(f.Truncate(0))
			_, err := f.Seek(0, 0)
			check(err)
			for _, i := range order {
				buf = rec(append(buf[:0], 0, 0, 0, 0, 0, 0, 0, 0), i)
				binary.LittleEndian.PutUint32(buf, uint32(len(buf)))
				binary.LittleEndian.PutUint32(buf[4:], crc32.Checksum(buf[8:], castagnoli))
				_, err := f.Write(buf)
				check(err)
			}
		})
		read := line(name+", reading", 0, func() {
			all, err := os.ReadFile(f.Name())
			check(err)
			for len(all) > 0 {
				n := binary.LittleEndian.Uint32(all)
				if crc32.Checksum(all[8:n], castagnoli) != binary.LittleEndian.Uint32(all[4:]) {
					log.Fatal("a record is damaged")
				}
				load(all[8:n])
				all = all[n:]
			}
		})
		const hours = 3
		samples := float64(total * hours * 240)
		fmt.Printf("     three hours are %.0f GB, and a start takes %.0f s with compressing (%.0f samples/s come in on a normal day)\n",
			samples*float64(len(rec(nil, 7)))/each/1e9, samples*(read+compress)/1e9, float64(total)/15)
		_ = write
	}
	hits := 0
	logged("with the text", func(b []byte, i int) []byte { return append(b, lines[i]...) }, func(b []byte) {
		for len(b) > 0 {
			end := bytes.IndexByte(b, '\n')
			at := bytes.LastIndexByte(b[:end], ' ')
			_, err := strconv.ParseFloat(string(b[at+1:end]), 64)
			check(err)
			if byText[string(b[:at])] != nil {
				hits++
			}
			b = b[end+1:]
		}
	})
	logged("with the number", func(b []byte, i int) []byte { return refs(b, batches[i], 15_000, i) }, func(b []byte) {
		_, n := binary.Varint(b)
		b = b[n:]
		ref := int64(0)
		for len(b) > 0 {
			d, n := binary.Varint(b)
			ref += d
			if byRef[ref] != nil && binary.LittleEndian.Uint64(b[n:]) < 1<<62 {
				hits++
			}
			b = b[n+8:]
		}
	})
	if hits != 6*total {
		log.Fatal("not every sample was found again: ", hits)
	}
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// refs writes one time for the whole batch, and then the distance to the number before, and the value.
func refs(b []byte, batch []sample, t int64, i int) []byte {
	b = binary.AppendVarint(b, t)
	last := int64(0)
	for j, s := range batch {
		b = binary.AppendVarint(b, int64(s.ref)-last)
		last = int64(s.ref)
		b = binary.LittleEndian.AppendUint64(b, uint64(value(i, j, int(t/15_000))))
	}
	return b
}

// ---- 2. what a series costs in memory

func memory() {
	fmt.Printf("\n2. What %d series cost in memory, before their first sample\n", total)
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	line := func(name string, build func() any) {
		before := heap()
		x := build()
		fmt.Printf("   %-58s %7.0f bytes per series\n", name, float64(heap()-before)/total)
		runtime.KeepAlive(x)
	}
	line("every series with its own texts, found by a text", func() any {
		m := map[string]*series{}
		for i := range instances {
			for j := range each {
				l := labelsOf(i, j)
				for k := range l {
					l[k] = label{strings.Clone(l[k].name), strings.Clone(l[k].value)} // as they come from the network
				}
				m[text(l)] = &series{labels: l}
			}
		}
		return m
	})
	line("each text only once, found by a hash", func() any {
		m, texts := map[uint64]*series{}, map[string]string{}
		once := func(s string) string {
			if x, ok := texts[s]; ok {
				return x
			}
			s = strings.Clone(s)
			texts[s] = s
			return s
		}
		for i := range instances {
			for j := range each {
				l := labelsOf(i, j)
				for k := range l {
					l[k] = label{once(l[k].name), once(l[k].value)}
				}
				m[hash(l)] = &series{labels: l}
			}
		}
		return []any{m, texts}
	})
	line("the lists for finding them: one number per label", func() any {
		lists := map[string][]uint32{}
		for i := range instances {
			for j := range each {
				for _, l := range labelsOf(i, j) {
					k := l.name + "\xff" + l.value
					lists[k] = append(lists[k], uint32(i*each+j))
				}
			}
		}
		for k, l := range lists {
			lists[k] = slices.Clip(slices.Clone(l))
		}
		return lists
	})
	line("240 samples (an hour), compressed in pieces of 120", func() any {
		all := make([][]byte, 0, 2*total/10)
		for i := range instances / 10 { // a tenth is enough
			for j := range each {
				var c gorilla.Chunk
				for r := range 240 {
					if r%120 == 0 && r > 0 {
						all = append(all, slices.Clone(c.Bytes()))
						c = gorilla.Chunk{}
					}
					c.Add(1_790_000_000_000+int64(r)*15_000, value(i, j, r))
				}
				all = append(all, slices.Clone(c.Bytes()))
			}
		}
		for i := range all { // times ten, so that the number is per series
			for range 9 {
				all = append(all, slices.Clone(all[i]))
			}
		}
		return all
	})
}

// ---- 3. everything together

// store is the way in, and nothing else.
type store struct {
	f       *os.File
	mu      sync.Mutex // of the map
	byText  map[string]*series
	byRef   []*series
	pending chan request
}

type request struct {
	record []byte
	done   chan error
}

func together(dir string) {
	fmt.Println("\n3. The whole way in, every batch safe on the disk before the answer")
	fmt.Printf("   %-46s %8s %14s %8s %10s %10s\n", "", "senders", "samples/s", "syncs/s", "p50", "p99")
	ways := []struct {
		name  string
		send  func(*store, sample, int, []byte) []byte
		obvio bool
	}{{name: "the obvious one", obvio: true}, {name: "numbers, and one sync for many batches"}}
	for _, w := range ways {
		for _, senders := range []int{1, 16, 128} {
			if w.obvio && senders == 128 {
				continue
			}
			run(dir, w.name, w.obvio, senders)
		}
	}
}

func run(dir, name string, obvious bool, senders int) {
	f, err := os.Create(filepath.Join(dir, "log"))
	check(err)
	defer f.Close()
	s := &store{f: f, byText: map[string]*series{}, byRef: make([]*series, total), pending: make(chan request, 1024)}
	batches, lines := make([][]sample, instances), make([][]byte, instances)
	for i := range instances {
		for j := range each {
			l := labelsOf(i, j)
			x := &series{labels: l}
			s.byRef[i*each+j] = x
			batches[i] = append(batches[i], sample{labels: l, ref: uint32(i*each + j)})
			if obvious {
				s.byText[text(l)] = x
				lines[i] = append(append(append(lines[i], text(l)...), " 4711"...), '\n')
			}
		}
	}
	runtime.GC()
	syncs := 0
	writer := make(chan struct{})
	go func() { // one goroutine writes. Whatever has arrived meanwhile shares the next sync
		defer close(writer)
		for r := range s.pending {
			all := []request{r}
			buf := append([]byte(nil), r.record...)
			for more := true; more; {
				select {
				case r, ok := <-s.pending:
					if ok {
						all, buf = append(all, r), append(buf, r.record...)
					}
					more = ok
				default:
					more = false
				}
			}
			_, err := f.Write(buf)
			if err == nil {
				err = unix.Fdatasync(int(f.Fd()))
			}
			syncs++
			for _, r := range all {
				r.done <- err
			}
		}
	}()
	const long = 3 * time.Second
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		took []time.Duration
		next int
	)
	start := time.Now()
	for range senders {
		wg.Go(func() {
			var l []label
			var buf []byte
			done := make(chan error, 1)
			for time.Since(start) < long {
				mu.Lock()
				i, round := next%instances, next/instances+1
				next++
				mu.Unlock()
				begin := time.Now()
				t := int64(round) * 15_000
				if obvious {
					buf = buf[:0]
					s.mu.Lock() // one lock around everything, also around the sync
					for b := lines[i]; len(b) > 0; {
						end := bytes.IndexByte(b, '\n')
						var v float64
						l, v = parse(b[:end], l)
						s.byText[text(l)].chunk.Add(t, v)
						b = b[end+1:]
					}
					buf = append(buf, lines[i]...)
					_, err := f.Write(buf)
					check(err)
					check(unix.Fdatasync(int(f.Fd())))
					syncs++
					s.mu.Unlock()
				} else {
					buf = refs(buf[:0], batches[i], t, i)
					s.pending <- request{buf, done}
					check(<-done)
					for j, x := range batches[i] {
						h := s.byRef[x.ref]
						h.mu.Lock()
						h.chunk.Add(t, value(i, j, round))
						if h.chunk.N == 120 {
							h.chunk = gorilla.Chunk{}
						}
						h.mu.Unlock()
					}
				}
				mu.Lock()
				took = append(took, time.Since(begin))
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	el := time.Since(start).Seconds()
	close(s.pending)
	<-writer
	slices.Sort(took)
	fmt.Printf("   %-46s %8d %14s %8.0f %7.1f ms %7.1f ms\n", name, senders, group(float64(len(took)*each)/el), float64(syncs)/el,
		ms(took[len(took)/2]), ms(took[len(took)*99/100]))
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func group(v float64) string {
	s := strconv.Itoa(int(v))
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
