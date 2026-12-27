// Command needlelab stores the same million log lines in three ways and asks each of them five
// questions. Then it calculates how often you'd have to search before an index is worth its price,
// and it plays an outage in which ten times as many lines arrive.
//
//	go run ./20-system-design/needlelab    # 22 s, 1.4 GB of memory
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	lines = 1_000_000
	hours = 4 // of which these lines are
)

// ---- the lines

type event struct {
	at               int64 // milliseconds since the start
	level, svc, path uint8
	pod              uint8
	status           uint16
	centi            uint32 // duration in 1/100 ms
	customer         uint32
	trace            [16]byte
	msg              string
}

var (
	levels   = []string{"info", "warn", "error"}
	services = []string{"checkout", "payments", "catalog", "search", "users", "stock", "mail", "reports",
		"gateway", "prices", "images", "reviews", "returns", "carts", "invoices", "fraud", "delivery", "coupons", "stores", "sync"}
	paths   = []string{"/orders", "/orders/{id}", "/products", "/products/{id}", "/login", "/cart", "/search", "/health", "/invoices/{id}", "/prices"}
	started = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
)

func generate() []event {
	r := rand.New(rand.NewPCG(20, 12))
	out := make([]event, lines)
	for i := range out {
		e := &out[i]
		e.at = int64(i) * hours * 3600 * 1000 / lines
		e.svc, e.path, e.pod = uint8(min(r.IntN(20), r.IntN(20))), uint8(r.IntN(10)), uint8(r.IntN(40))
		e.centi = uint32(800 * math.Exp(r.NormFloat64()))
		e.customer = uint32(r.IntN(200_000))
		binary.LittleEndian.PutUint64(e.trace[:], r.Uint64())
		binary.LittleEndian.PutUint64(e.trace[8:], r.Uint64())
		e.status, e.msg = 200, fmt.Sprintf("request done, %d items from cache, %d from database", r.IntN(50), r.IntN(20))
		switch x := r.Float64(); {
		case x < 0.002:
			e.level, e.status, e.msg = 2, 503, fmt.Sprintf("dial tcp 10.3.%d.%d:5432: connection refused", r.IntN(4), r.IntN(250))
		case x < 0.01:
			e.level, e.status, e.msg = 2, 500, fmt.Sprintf("query failed after %d ms: context deadline exceeded", 500+r.IntN(2000))
		case x < 0.05:
			e.level, e.status, e.msg = 1, 404, fmt.Sprintf("no product with number %d", r.IntN(1e6))
		case x < 0.4:
			e.msg = fmt.Sprintf("cache miss for key product:%d, loaded in %d ms", r.IntN(1e6), r.IntN(40))
		}
	}
	return out
}

func (e *event) line(b []byte) []byte {
	b = append(b, `{"time":"`...)
	b = started.Add(time.Duration(e.at)*time.Millisecond).AppendFormat(b, "2006-01-02T15:04:05.000Z")
	b = append(append(b, `","level":"`...), levels[e.level]...)
	b = append(append(b, `","service":"`...), services[e.svc]...)
	b = append(append(b, `","pod":"`...), e.podName()...)
	b = append(append(b, `","route":"`...), paths[e.path]...)
	b = strconv.AppendInt(append(b, `","status":`...), int64(e.status), 10)
	b = strconv.AppendFloat(append(b, `,"ms":`...), float64(e.centi)/100, 'f', 2, 64)
	b = strconv.AppendInt(append(b, `,"customer":"c`...), int64(e.customer), 10)
	b = hex.AppendEncode(append(b, `","trace":"`...), e.trace[:])
	b = append(append(b, `","msg":"`...), e.msg...)
	return append(b, "\"}\n"...)
}

func (e *event) podName() string { return fmt.Sprintf("%s-7d9f-%02d", services[e.svc], e.pod) }

// ---- tools

var (
	enc, _ = zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	dec, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
)

func pack(b []byte) []byte { return enc.EncodeAll(b, nil) }

// opened counts how many stored bytes a question had to read.
var opened int

func unpack(b, into []byte) []byte {
	opened += len(b)
	out, err := dec.DecodeAll(b, into[:0])
	if err != nil {
		log.Fatal(err)
	}
	return out
}

type store interface {
	size() int
	// The five questions. Each returns a number that must be the same for all stores.
	trace(id [16]byte) int                      // lines of one request, at any time
	errors(svc uint8, from, to int64) int       // errors of one service, ten minutes
	text(words string, from, to int64) int      // lines with these words, one hour
	byStatus(from, to int64) map[uint16]int     // how many of each status, one hour
	slowest(result map[uint8]float64) (sum int) // the 99th percentile of each route, everything
}

func main() {
	events := generate()
	raw := 0
	var buf []byte
	for i := range events {
		buf = events[i].line(buf[:0])
		raw += len(buf)
	}
	fmt.Printf("%s lines, %.0f MB, for example:\n%s\n", group(lines), float64(raw)/1e6, events[7].line(nil))
	// A laptop on battery needs some seconds of work until its processor runs at full speed.
	for warm := time.Now(); time.Since(warm) < 9*time.Second; {
		newColumns(events[:100_000])
	}

	var stores []store
	names := []string{"every word in an index", "20 labels, packed pieces", "columns"}
	build := []func([]event) store{newIndexed, newPieces, newColumns}
	write := make([]float64, 3)
	fmt.Println("1. The same lines in three stores, on one core")
	fmt.Printf("   %-26s %10s %14s\n", "", "size", "writing")
	fmt.Printf("   %-26s %7.0f MB\n", "raw", float64(raw)/1e6)
	for i, f := range build {
		start := time.Now()
		s := f(events)
		took := time.Since(start).Seconds()
		stores = append(stores, s)
		write[i] = took / (float64(raw) / 1e9)
		fmt.Printf("   %-26s %7.0f MB %8.1f s per GB\n", names[i], float64(s.size())/1e6, write[i])
	}

	fmt.Print("   The columns in MB:")
	for i, name := range []string{"time", "level", "service", "route", "pod", "status", "ms", "customer", "trace", "msg"} {
		n := 0
		for _, g := range stores[2].(*columns).groups {
			n += len(g.cols[i])
		}
		fmt.Printf(" %s %.1f", name, float64(n)/1e6)
	}
	fmt.Println()

	hour := int64(3600 * 1000)
	needle := events[lines/3].trace
	questions := []struct {
		name string
		ask  func(store) string
	}{
		{"one request by its number, anywhere", func(s store) string { return group(s.trace(needle)) }},
		{"errors of one service, 10 minutes", func(s store) string { return group(s.errors(1, 2*hour, 2*hour+hour/6)) }},
		{`"connection refused", 1 hour`, func(s store) string { return group(s.text("connection refused", 2*hour, 3*hour)) }},
		{"how many of each status, 1 hour", func(s store) string { return fmt.Sprint(s.byStatus(2*hour, 3*hour)) }},
		{"slowest 1% of each route, 4 hours", func(s store) string {
			m := map[uint8]float64{}
			s.slowest(m)
			return fmt.Sprintf("%.1f ms", m[0])
		}},
	}
	fmt.Println("\n2. Five questions: how much is read, and how long one core needs")
	fmt.Printf("   %-36s", "")
	for _, n := range names {
		fmt.Printf(" %25s", n)
	}
	fmt.Println()
	for _, q := range questions {
		fmt.Printf("   %-36s", q.name)
		var first string
		for i, s := range stores {
			best := time.Hour
			var got string
			for range 3 {
				opened = 0
				start := time.Now()
				got = q.ask(s)
				best = min(best, time.Since(start))
			}
			if i == 0 {
				first = got
			} else if got != first {
				log.Fatalf("%s: %s says %s and not %s", q.name, names[i], got, first)
			}
			fmt.Printf(" %13s %8.1f ms", size(opened), float64(best.Microseconds())/1000)
		}
		fmt.Println("  ", first)
	}
	price(raw, names, stores, write)
	flood()
}

// ---- store 1: every word has a list of the lines in which it occurs

type indexed struct {
	segments []segment
}

type segment struct {
	lists  map[string][]byte
	blocks [][]byte // the lines, 64 in a block, so that a single one can be fetched
	at     []int64  // the time of each line, for the ranges
	words  int      // bytes of all words
}

const (
	perSegment = 100_000
	perBlock   = 64
)

func newIndexed(events []event) store {
	s := &indexed{}
	var text []byte
	for first := 0; first < len(events); first += perSegment {
		seg := segment{lists: map[string][]byte{}}
		last := map[string]uint32{}
		add := func(word string, line uint32) { // lines are counted from 1 here
			before, known := last[word]
			if before == line {
				return // twice in the same line
			}
			if !known {
				seg.words += len(word)
			}
			seg.lists[word] = binary.AppendUvarint(seg.lists[word], uint64(line-before))
			last[word] = line
		}
		for i := range events[first:min(first+perSegment, len(events))] {
			e, line := &events[first+i], uint32(i)+1
			text = e.line(text)
			seg.at = append(seg.at, e.at)
			add("level="+levels[e.level], line)
			add("service="+services[e.svc], line)
			add("pod="+e.podName(), line)
			add("route="+paths[e.path], line)
			add("status="+strconv.Itoa(int(e.status)), line)
			add("customer=c"+strconv.Itoa(int(e.customer)), line)
			add("trace="+hex.EncodeToString(e.trace[:]), line)
			for w := range strings.FieldsFuncSeq(e.msg, func(r rune) bool { return r == ' ' || r == ',' || r == ':' }) {
				add(w, line)
			}
			if i%perBlock == perBlock-1 {
				seg.blocks = append(seg.blocks, pack(text))
				text = text[:0]
			}
		}
		if len(text) > 0 {
			seg.blocks = append(seg.blocks, pack(text))
			text = text[:0]
		}
		s.segments = append(s.segments, seg)
	}
	return s
}

func (s *indexed) size() (n int) {
	for _, seg := range s.segments {
		n += seg.words + len(seg.at)*2
		for _, l := range seg.lists {
			n += len(l) + 4 // and where it begins
		}
		for _, b := range seg.blocks {
			n += len(b)
		}
	}
	return n
}

// list returns the line numbers of a word.
func (seg *segment) list(word string) (out []uint32) {
	b := seg.lists[word]
	opened += len(b)
	at := uint32(0)
	for len(b) > 0 {
		d, n := binary.Uvarint(b)
		b = b[n:]
		at += uint32(d)
		out = append(out, at-1)
	}
	return out
}

// both keeps what's in both lists and between two times.
func (seg *segment) both(a, b []uint32, from, to int64) (out []uint32) {
	for len(a) > 0 && len(b) > 0 {
		switch {
		case a[0] < b[0]:
			a = a[1:]
		case a[0] > b[0]:
			b = b[1:]
		default:
			if t := seg.at[a[0]]; t >= from && t < to {
				out = append(out, a[0])
			}
			a, b = a[1:], b[1:]
		}
	}
	return out
}

// show fetches the lines, because somebody wants to read them.
func (seg *segment) show(ids []uint32) int {
	last := -1
	for _, id := range ids {
		if b := int(id) / perBlock; b != last {
			unpack(seg.blocks[b], nil)
			last = b
		}
	}
	return len(ids)
}

func (s *indexed) trace(id [16]byte) (n int) {
	for i := range s.segments {
		n += s.segments[i].show(s.segments[i].list("trace=" + hex.EncodeToString(id[:])))
	}
	return n
}

func (s *indexed) in(from, to int64) (out []*segment) {
	for i := range s.segments {
		if seg := &s.segments[i]; seg.at[0] < to && seg.at[len(seg.at)-1] >= from {
			out = append(out, seg)
		}
	}
	return out
}

func (s *indexed) errors(svc uint8, from, to int64) (n int) {
	for _, seg := range s.in(from, to) {
		n += seg.show(seg.both(seg.list("service="+services[svc]), seg.list("level=error"), from, to))
	}
	return n
}

func (s *indexed) text(words string, from, to int64) (n int) {
	a, b, _ := strings.Cut(words, " ")
	for _, seg := range s.in(from, to) {
		n += seg.show(seg.both(seg.list(a), seg.list(b), from, to))
	}
	return n
}

func (s *indexed) byStatus(from, to int64) map[uint16]int {
	out := map[uint16]int{}
	for _, seg := range s.in(from, to) {
		for _, status := range []uint16{200, 404, 500, 503} {
			for _, id := range seg.list("status=" + strconv.Itoa(int(status))) {
				if t := seg.at[id]; t >= from && t < to {
					out[status]++
				}
			}
		}
	}
	return out
}

func (s *indexed) slowest(result map[uint8]float64) int {
	var all [][]byte
	for _, seg := range s.segments {
		all = append(all, seg.blocks...)
	}
	return slowestOf(all, result)
}

// ---- store 2: only the service is a label. The lines are packed in pieces of 1 MB.

type pieces struct{ list []piece }

type piece struct {
	svc      uint8
	from, to int64
	data     []byte
}

func newPieces(events []event) store {
	s := &pieces{}
	open := make([][]byte, len(services))
	from := make([]int64, len(services))
	for i := range events {
		e := &events[i]
		if len(open[e.svc]) == 0 {
			from[e.svc] = e.at
		}
		open[e.svc] = e.line(open[e.svc])
		if len(open[e.svc]) > 1<<20 {
			s.list = append(s.list, piece{e.svc, from[e.svc], e.at, pack(open[e.svc])})
			open[e.svc] = open[e.svc][:0]
		}
	}
	for svc, b := range open {
		if len(b) > 0 {
			s.list = append(s.list, piece{uint8(svc), from[svc], events[len(events)-1].at, pack(b)})
		}
	}
	return s
}

func (s *pieces) size() (n int) {
	for _, p := range s.list {
		n += len(p.data) + 40
	}
	return n
}

func timeOf(line []byte) int64 {
	digits := func(i int) int64 { return int64(line[i]-'0')*10 + int64(line[i+1]-'0') }
	h, m, sec := digits(20), digits(23), digits(26)
	return ((h-12)*3600+m*60+sec)*1000 + int64(line[29]-'0')*100 + digits(30)
}

// each calls f for each line with these words between two times.
func (s *pieces) each(svc int, words string, from, to int64, f func(line []byte)) {
	var buf []byte
	w := []byte(words)
	for _, p := range s.list {
		if svc >= 0 && p.svc != uint8(svc) || p.from >= to || p.to < from {
			continue
		}
		buf = unpack(p.data, buf)
		for rest := buf; ; {
			i := bytes.Index(rest, w)
			if i < 0 {
				break
			}
			start := bytes.LastIndexByte(rest[:i], '\n') + 1
			end := i + bytes.IndexByte(rest[i:], '\n') + 1
			if t := timeOf(rest[start:end]); t >= from && t < to {
				f(rest[start:end])
			}
			rest = rest[end:]
		}
	}
}

func (s *pieces) trace(id [16]byte) (n int) {
	s.each(-1, hex.EncodeToString(id[:]), 0, math.MaxInt64, func([]byte) { n++ })
	return n
}

func (s *pieces) errors(svc uint8, from, to int64) (n int) {
	s.each(int(svc), `"level":"error"`, from, to, func([]byte) { n++ })
	return n
}

func (s *pieces) text(words string, from, to int64) (n int) {
	s.each(-1, words, from, to, func([]byte) { n++ })
	return n
}

func (s *pieces) byStatus(from, to int64) map[uint16]int {
	out := map[uint16]int{}
	s.each(-1, `"status":`, from, to, func(l []byte) {
		i := bytes.Index(l, []byte(`"status":`)) + 9
		out[uint16(l[i]-'0')*100+uint16(l[i+1]-'0')*10+uint16(l[i+2]-'0')]++
	})
	return out
}

func (s *pieces) slowest(result map[uint8]float64) int {
	var all [][]byte
	for _, p := range s.list {
		all = append(all, p.data)
	}
	return slowestOf(all, result)
}

// slowestOf has to read the lines themselves.
func slowestOf(packed [][]byte, result map[uint8]float64) (sum int) {
	number := map[string]uint8{}
	for i, p := range paths {
		number[p] = uint8(i)
	}
	values := make([][]uint32, len(paths))
	var buf []byte
	for _, b := range packed {
		buf = unpack(b, buf)
		for rest := buf; len(rest) > 0; {
			i := bytes.Index(rest, []byte(`"route":"`)) + 9
			rest = rest[i:]
			route := number[string(rest[:bytes.IndexByte(rest, '"')])]
			i = bytes.Index(rest, []byte(`"ms":`)) + 5
			rest = rest[i:]
			v := uint32(0)
			for _, c := range rest[:bytes.IndexByte(rest, ',')] {
				if c != '.' {
					v = v*10 + uint32(c-'0')
				}
			}
			values[route] = append(values[route], v)
			rest = rest[bytes.IndexByte(rest, '\n')+1:]
			sum++
		}
	}
	return percentile(values, result, sum)
}

func percentile(values [][]uint32, result map[uint8]float64, sum int) int {
	for i, v := range values {
		slices.Sort(v)
		result[uint8(i)] = float64(v[len(v)*99/100]) / 100
	}
	return sum
}

// ---- store 3: each field in its own column, in groups of 50,000 lines

type columns struct{ groups []lineGroup }

type lineGroup struct {
	from, to int64
	n        int
	cols     [10][]byte
	filter   []uint64 // a Bloom filter over the numbers of the requests
}

const (
	cTime = iota
	cLevel
	cService
	cPath
	cPod
	cStatus
	cMs
	cCustomer
	cTrace
	cMsg
)

const perGroup = 50_000

func newColumns(events []event) store {
	s := &columns{}
	for first := 0; first < len(events); first += perGroup {
		part := events[first:min(first+perGroup, len(events))]
		g := lineGroup{from: part[0].at, to: part[len(part)-1].at, n: len(part), filter: make([]uint64, perGroup*10/64)}
		var c [10][]byte
		last := int64(0)
		for i := range part {
			e := &part[i]
			c[cTime] = binary.AppendUvarint(c[cTime], uint64(e.at-last))
			last = e.at
			c[cLevel] = append(c[cLevel], e.level)
			c[cService] = append(c[cService], e.svc)
			c[cPath] = append(c[cPath], e.path)
			c[cPod] = append(c[cPod], e.pod)
			c[cStatus] = append(c[cStatus], uint8(e.status/100), uint8(e.status%100))
			c[cMs] = binary.LittleEndian.AppendUint32(c[cMs], e.centi)
			c[cCustomer] = binary.LittleEndian.AppendUint32(c[cCustomer], e.customer)
			c[cTrace] = append(c[cTrace], e.trace[:]...)
			c[cMsg] = append(append(c[cMsg], e.msg...), '\n')
			for _, bit := range bits(e.trace, len(g.filter)*64) {
				g.filter[bit/64] |= 1 << (bit % 64)
			}
		}
		for i := range c {
			g.cols[i] = pack(c[i])
		}
		s.groups = append(s.groups, g)
	}
	return s
}

// bits returns the places of a number in the filter. The numbers are random already, so their own
// bits are good enough as hashes.
func bits(id [16]byte, n int) (out [7]uint64) {
	h, step := binary.LittleEndian.Uint64(id[:]), binary.LittleEndian.Uint64(id[8:])|1
	for i := range out {
		out[i] = (h + uint64(i)*step) % uint64(n)
	}
	return out
}

func (s *columns) size() (n int) {
	for _, g := range s.groups {
		for _, c := range g.cols {
			n += len(c)
		}
		n += len(g.filter) * 8
	}
	return n
}

func (g *lineGroup) times() []int64 {
	b, at := unpack(g.cols[cTime], nil), int64(0)
	out := make([]int64, 0, g.n)
	for len(b) > 0 {
		d, n := binary.Uvarint(b)
		b = b[n:]
		at += int64(d)
		out = append(out, at)
	}
	return out
}

func (s *columns) trace(id [16]byte) (n int) {
	for i := range s.groups {
		g := &s.groups[i]
		opened += len(g.filter) * 8
		maybe := true
		for _, bit := range bits(id, len(g.filter)*64) {
			maybe = maybe && g.filter[bit/64]&(1<<(bit%64)) != 0
		}
		if !maybe {
			continue
		}
		ids := unpack(g.cols[cTrace], nil)
		found := 0
		for at := 0; at < len(ids); at += 16 {
			if [16]byte(ids[at:]) == id {
				found++
			}
		}
		if found > 0 { // show the whole line: all other columns
			for c := range g.cols {
				if c != cTrace {
					unpack(g.cols[c], nil)
				}
			}
		}
		n += found
	}
	return n
}

func (s *columns) errors(svc uint8, from, to int64) (n int) {
	for i := range s.groups {
		g := &s.groups[i]
		if g.from >= to || g.to < from {
			continue
		}
		at, level, service := g.times(), unpack(g.cols[cLevel], nil), unpack(g.cols[cService], nil)
		found := 0
		for j, t := range at {
			if t >= from && t < to && level[j] == 2 && service[j] == svc {
				found++
			}
		}
		if found > 0 {
			for c := cPath; c <= cMsg; c++ {
				unpack(g.cols[c], nil)
			}
		}
		n += found
	}
	return n
}

func (s *columns) text(words string, from, to int64) (n int) {
	for i := range s.groups {
		g := &s.groups[i]
		if g.from >= to || g.to < from {
			continue
		}
		at, text := g.times(), unpack(g.cols[cMsg], nil)
		w := []byte(words)
		for line, rest := 0, text; ; {
			p := bytes.Index(rest, w)
			if p < 0 {
				break
			}
			line += bytes.Count(rest[:p], []byte{'\n'})
			if at[line] >= from && at[line] < to {
				n++
			}
			p += bytes.IndexByte(rest[p:], '\n') + 1
			rest = rest[p:]
			line++
		}
	}
	return n
}

func (s *columns) byStatus(from, to int64) map[uint16]int {
	out := map[uint16]int{}
	for i := range s.groups {
		g := &s.groups[i]
		if g.from >= to || g.to < from {
			continue
		}
		at, status := g.times(), unpack(g.cols[cStatus], nil)
		for j, t := range at {
			if t >= from && t < to {
				out[uint16(status[2*j])*100+uint16(status[2*j+1])]++
			}
		}
	}
	return out
}

func (s *columns) slowest(result map[uint8]float64) (sum int) {
	values := make([][]uint32, len(paths))
	for i := range s.groups {
		g := &s.groups[i]
		path, took := unpack(g.cols[cPath], nil), unpack(g.cols[cMs], nil)
		for j, p := range path {
			values[p] = append(values[p], binary.LittleEndian.Uint32(took[4*j:]))
			sum++
		}
	}
	return percentile(values, result, sum)
}

// ---- 3. what does it cost?

// price takes the measured sizes and times to 10 TB of lines per day, kept for 30 days. The index
// has to be on SSDs, in two copies, because each question jumps to many places. The others are in
// object storage, from where one core gets 100 MB per second. AWS list prices, December 2026.
func price(raw int, names []string, stores []store, write []float64) {
	const (
		perDay, days  = 10e3, 30.0 // GB
		disk, objects = 0.08, 0.022
		core          = 0.0725 / 2 // per hour
		perCore       = 100e6      // bytes per second from object storage
	)
	fmt.Printf("\n3. 10 TB per day, kept for 30 days\n   %-26s %7s %10s %12s %12s | %-25s | %-24s\n", "", "TB", "$/month", "cores to", "for 10 times",
		"a number that isn't there", "a text, one hour")
	fmt.Printf("   %-26s %7s %10s %12s %12s | %12s %12s | %12s %11s\n", "", "stored", "", "write", "as much", "core-s", "$", "core-s", "$")
	gb := float64(raw) / 1e9
	hour := int64(3600 * 1000)
	for i, s := range stores {
		tb := float64(s.size()) / float64(raw) * perDay * days / 1e3
		cores := perDay / 86400 * write[i]
		dollars := cores * core * 730
		if i == 0 {
			dollars += tb * 1e3 * disk * 2
		} else {
			dollars += tb * 1e3 * objects
		}
		fmt.Printf("   %-26s %7.0f %10s %12.1f %12.1f |", names[i], tb, group(int(dollars)), cores, cores*10)
		for q, over := range []float64{perDay * days / gb, perDay / 24 / (gb / hours)} {
			// The average of several numbers, because the filters are wrong once in a while.
			r, asked := rand.New(rand.NewPCG(1, 1)), 0
			opened = 0
			start := time.Now()
			for ; asked < 3 || time.Since(start) < 300*time.Millisecond; asked++ {
				if q == 0 {
					var id [16]byte
					binary.LittleEndian.PutUint64(id[:], r.Uint64())
					binary.LittleEndian.PutUint64(id[8:], r.Uint64())
					s.trace(id)
				} else {
					s.text("connection refused", 2*hour, 3*hour)
				}
			}
			n := float64(asked)
			seconds := max(time.Since(start).Seconds()/n, float64(opened)/n/perCore) * over
			if i == 0 {
				fmt.Printf(" %12s %12s |", "few", "~0") // it only reads its lists
				continue
			}
			fmt.Printf(" %12s %12.4f |", group(int(seconds)), seconds/3600*core)
		}
		fmt.Println()
	}
}

// ---- 4. the outage

// flood plays an outage from 14:03 to 14:50. Five of 1,000 services write 90 times as much as
// usual, so that ten times the usual amount arrives. The system can take in twice the usual amount.
func flood() {
	const (
		start, look, end = 14*60 + 3, 14*60 + 30, 14*60 + 50
		capacity         = 2.0
		calm             = 0.9 // of the usual amount comes from the other 995 services
		usual, loud      = 0.1, 9.1
		same             = 0.95 // of the additional lines come from the same few places in the code
	)
	fmt.Println("\n4. An outage from 14:03 to 14:50: ten times the usual amount arrives, twice is possible.")
	fmt.Printf("   %-46s | %-32s | %9s |\n", "At 14:30, you search in everything since 14:03", "found of the lines of", "")
	fmt.Printf("   %-46s | %15s %16s | %9s | %9s %7s\n", "", "healthy services", "the broken ones", "newest", "complete", "lost")
	total := (calm + loud) * (end - start)

	for _, newestFirst := range []bool{false, true} {
		var waiting []float64
		here, newest, complete := 0.0, start, 0
		for m := start; complete == 0; m++ {
			if m < end {
				waiting = append(waiting, calm+loud)
			} else {
				waiting = append(waiting, calm+usual)
			}
			room := capacity
			for i := range waiting {
				if newestFirst {
					i = len(waiting) - 1 - i
				}
				take := min(room, waiting[i])
				waiting[i] -= take
				room -= take
				if m <= look {
					here += take
					if take > 0 {
						newest = max(newest, start+i)
					}
				}
			}
			if sum(waiting) < 1e-9 {
				complete = m
			}
		}
		share := 100 * here / ((calm + loud) * (look - start + 1))
		name := "one queue, in order"
		if newestFirst {
			name = "newest first"
		}
		fmt.Printf("   %-46s | %14.0f%% %15.0f%% | %9s | %9s %6d%%\n", name, share, share, clock(newest), clock(complete), 0)
	}
	fmt.Printf("   %-46s | %14.0f%% %15.0f%% | %9s | %9s %6.0f%%\n", "a share for each service, the rest sampled",
		100.0, 100*(capacity-calm)/loud, clock(look), clock(end), 100*(calm+loud-capacity)*(end-start)/total)
	fmt.Printf("   %-46s | %14.0f%% %15.0f%% | %9s | %9s %6d%%\n", "the same place in the code: count, don't send",
		100.0, 100.0, clock(look), clock(end), 0)
	fmt.Printf("   (With the last one, %.1f times the usual amount arrives.)\n", calm+usual+(loud-usual)*(1-same))
}

func sum(v []float64) (s float64) {
	for _, x := range v {
		s += x
	}
	return s
}

func clock(m int) string { return fmt.Sprintf("%d:%02d", m/60, m%60) }

func size(b int) string {
	if b < 1e6 {
		return fmt.Sprintf("%.0f KB", float64(b)/1e3)
	}
	return fmt.Sprintf("%.1f MB", float64(b)/1e6)
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
