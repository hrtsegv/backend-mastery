// Command alloclab writes the same JSON answer in five ways and measures each of them alone and
// inside a server. Then it shows what the collector costs with little and with much memory, how a
// pool can hold on to huge buffers, and how 36 bytes keep 64 KB alive.
//
//	go run ./16-performance/alloclab      # about 50 s, no server needed
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"backend-mastery/labs/16-performance/internal/load"
)

type order struct {
	id     int
	name   string
	cents  int
	placed time.Time
	paid   bool
}

type line struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Price  string `json:"price"`
	Placed string `json:"placed"`
	Status string `json:"status"`
}

func status(o *order) string {
	if o.paid {
		return "paid"
	}
	return "open"
}

// asFound is how it often grows: a map for each line, and fmt for each value.
func asFound(list []order) []byte {
	var out []map[string]any
	for _, o := range list {
		out = append(out, map[string]any{
			"id": o.id, "name": o.name, "price": fmt.Sprintf("%d.%02d", o.cents/100, o.cents%100),
			"placed": o.placed.Format(time.RFC3339), "status": status(&o),
		})
	}
	b, _ := json.Marshal(out)
	return b
}

func typed(list []order) []byte {
	var out []line
	for _, o := range list {
		out = append(out, line{o.id, o.name, fmt.Sprintf("%d.%02d", o.cents/100, o.cents%100), o.placed.Format(time.RFC3339), status(&o)})
	}
	b, _ := json.Marshal(out)
	return b
}

func price(b []byte, cents int) []byte {
	b = strconv.AppendInt(b, int64(cents/100), 10)
	return append(b, '.', byte('0'+cents%100/10), byte('0'+cents%10))
}

// sized knows how many lines there will be, and doesn't use fmt.
func sized(list []order) []byte {
	out := make([]line, len(list))
	var tmp [32]byte
	for i := range list {
		o := &list[i]
		out[i] = line{o.id, o.name, string(price(tmp[:0], o.cents)), string(o.placed.AppendFormat(tmp[:0], time.RFC3339)), status(o)}
	}
	b, _ := json.Marshal(out)
	return b
}

// appended writes the JSON by hand into one buffer. Names need to be escaped, so encoding/json
// keeps that part.
func appended(b []byte, list []order) []byte {
	b = append(b, '[')
	for i := range list {
		o := &list[i]
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, `{"id":`...)
		b = strconv.AppendInt(b, int64(o.id), 10)
		b = append(b, `,"name":`...)
		b = quoted(b, o.name)
		b = append(b, `,"price":"`...)
		b = price(b, o.cents)
		b = append(b, `","placed":"`...)
		b = o.placed.AppendFormat(b, time.RFC3339)
		b = append(b, `","status":"`...)
		b = append(b, status(o)...)
		b = append(b, `"}`...)
	}
	return append(b, ']')
}

func quoted(b []byte, s string) []byte {
	for i := range len(s) {
		if c := s[i]; c < ' ' || c > '~' || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			q, _ := json.Marshal(s)
			return append(b, q...)
		}
	}
	return append(append(append(b, '"'), s...), '"')
}

var buffers = sync.Pool{New: func() any { return new([]byte) }}

var variants = []struct {
	name  string
	write func(w http.ResponseWriter, list []order)
}{
	{"as found: maps and fmt", func(w http.ResponseWriter, l []order) { w.Write(asFound(l)) }},
	{"a struct per line", func(w http.ResponseWriter, l []order) { w.Write(typed(l)) }},
	{"known size, no fmt", func(w http.ResponseWriter, l []order) { w.Write(sized(l)) }},
	{"by hand, buffer grows", func(w http.ResponseWriter, l []order) { w.Write(appended(nil, l)) }},
	{"by hand, size estimated", func(w http.ResponseWriter, l []order) { w.Write(appended(make([]byte, 0, 110*len(l)), l)) }},
	{"by hand, buffer from a pool", func(w http.ResponseWriter, l []order) {
		b := buffers.Get().(*[]byte)
		*b = appended((*b)[:0], l)
		w.Write(*b)
		buffers.Put(b)
	}},
}

func orders(n int) []order {
	out := make([]order, n)
	t := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	for i := range out {
		out[i] = order{100_000 + i, "Customer " + strconv.Itoa(i*7919%10_000), 990 + i*137%90_000, t.Add(time.Duration(i) * time.Minute), i%3 > 0}
	}
	return out
}

type nothing struct{ h http.Header }

func (n nothing) Header() http.Header         { return n.h }
func (n nothing) Write(b []byte) (int, error) { return len(b), nil }
func (n nothing) WriteHeader(int)             {}

// ---------------------------------------------------------------- the server

type node struct {
	name *string
	tags []string
	pad  [4]int
}

// ballast is what a real service has in memory anyway: many small objects with pointers.
func ballast(mb int) []*node {
	out := make([]*node, mb<<20/104) // 64 bytes for a node, 16 for each string, 8 for the pointer
	for i := range out {
		s := "x"
		out[i] = &node{name: &s, tags: []string{"y"}}
	}
	return out
}

func gcSeconds() (gc float64, cycles uint64) {
	s := []metrics.Sample{{Name: "/cpu/classes/gc/total:cpu-seconds"}, {Name: "/gc/cycles/total:gc-cycles"}}
	metrics.Read(s)
	return s[0].Value.Float64(), s[1].Value.Uint64()
}

func serve(variant int) {
	list, keep := orders(100), ballast(100)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { variants[variant].write(w, list) })
	mux.HandleFunc("/gc", func(w http.ResponseWriter, r *http.Request) {
		runtime.GC() // brings the metrics up to date
		gc, n := gcSeconds()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		fmt.Fprint(w, gc, " ", n, " ", m.Sys>>20)
	})
	load.Serve(mux)
	runtime.KeepAlive(keep)
}

type served struct{ cpu, gc, cycles, p99, mb float64 }

func measure(variant, procs int, rate float64, d time.Duration, env ...string) served {
	s := load.StartEnv(procs, env, "-serve", strconv.Itoa(variant))
	defer s.Stop()
	_, get := load.Client(300)
	do := func(int) error { return get(s.URL) }
	state := func() (gc, n, mb float64) {
		resp, err := http.Get(s.URL + "/gc")
		if err == nil {
			fmt.Fscan(resp.Body, &gc, &n, &mb)
			resp.Body.Close()
		}
		return
	}
	load.Open(rate, time.Second, 1, do)
	gc0, n0, _ := state()
	cpu0 := s.CPU()
	r := load.Open(rate, d, 2, do)
	cpu := (s.CPU() - cpu0).Seconds()
	gc1, n1, mb := state()
	n := float64(len(r.Intended))
	return served{1e6 * cpu / n, 1e6 * (gc1 - gc0) / n, (n1 - n0 - 1) / r.Took.Seconds(), load.Q(r.Intended, .99), mb}
}

// ---------------------------------------------------------------- memory that stays

func inUse() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

// poolTrap answers small requests from a pool of buffers, and a few very large ones. It returns
// what is still alive after a collection, while the requests go on.
func poolTrap(limit int) (live float64) {
	pool := sync.Pool{New: func() any { return new(bytes.Buffer) }}
	small, large := bytes.Repeat([]byte("x"), 8<<10), bytes.Repeat([]byte("x"), 16<<20)
	var wg sync.WaitGroup
	var next atomic.Int64
	stop := time.Now().Add(3 * time.Second)
	inUse() // a pool needs two collections to be empty, here the one of the last run
	inUse()
	before := inUse()
	for range 64 { // requests at the same time
		wg.Go(func() {
			for time.Now().Before(stop) {
				b := pool.Get().(*bytes.Buffer)
				b.Reset()
				if next.Add(1)%1000 == 0 {
					b.Write(large)
				} else {
					b.Write(small)
				}
				time.Sleep(2 * time.Millisecond) // the client reads
				if limit == 0 || b.Cap() <= limit {
					pool.Put(b)
				}
			}
		})
	}
	for time.Now().Before(stop.Add(-300 * time.Millisecond)) {
		time.Sleep(100 * time.Millisecond)
		live = inUse() - before
	}
	wg.Wait()
	return live
}

// ids reads n bodies of 64 KB and remembers 36 bytes of each.
func ids(n int, keep func(string) string) float64 {
	before := inUse()
	var list []string
	for i := range n {
		body := strings.Repeat("x", 64<<10-36) + fmt.Sprintf("%036d", i)
		list = append(list, keep(body[len(body)-36:]))
	}
	after := inUse()
	runtime.KeepAlive(list)
	return after - before
}

func main() {
	server := flag.Int("serve", -1, "internal")
	flag.Parse()
	load.CheckPower()
	if *server >= 0 {
		serve(*server)
		return
	}

	list := orders(100)
	alone := make([]testing.BenchmarkResult, len(variants))
	w := nothing{http.Header{}}
	for i, v := range variants {
		alone[i] = testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				v.write(w, list)
			}
		})
	}
	const rate = 1500.0
	inside := make([]served, len(variants))
	for i := 0; i < len(variants); i += 3 {
		var wg sync.WaitGroup
		for j := i; j < min(i+3, len(variants)); j++ {
			wg.Go(func() { inside[j] = measure(j, 2, rate, 6*time.Second) })
		}
		wg.Wait()
	}
	fmt.Printf("1. The same answer: 100 orders, %d bytes of JSON\n", len(asFound(list)))
	fmt.Printf("   %-30s %35s | %s\n", "", "alone (benchmark)", fmt.Sprintf("in a server: 2 cores, 100 MB of other objects, %.0f/s", rate))
	fmt.Printf("   %-30s %10s %11s %12s | %14s %12s %14s %9s\n", "", "time", "memory", "allocations", "CPU/request", "of it GC", "collections", "p99")
	for i, v := range variants {
		a, s := alone[i], inside[i]
		fmt.Printf("   %-30s %7.1f µs %8.1f KB %12d | %11.0f µs %9.0f µs %12.1f/s %6.1f ms\n", v.name, float64(a.NsPerOp())/1000, float64(a.AllocedBytesPerOp())/1024, a.AllocsPerOp(), s.cpu, s.gc, s.cycles, s.p99)
	}

	fmt.Println("\n2. The first variant again, with more or less room for garbage")
	fmt.Printf("   %-34s %12s %14s %12s %9s\n", "", "from the OS", "collections", "GC/request", "p99")
	settings := [][]string{{"GOGC=50"}, {"GOGC=100"}, {"GOGC=200"}, {"GOGC=400"}, {"GOGC=off", "GOMEMLIMIT=400MiB"}, {"GOGC=100", "GOMEMLIMIT=130MiB"}}
	tuned := make([]served, len(settings))
	for i := 0; i < len(settings); i += 3 {
		var wg sync.WaitGroup
		for j := i; j < i+3; j++ {
			wg.Go(func() { tuned[j] = measure(0, 2, rate, 8*time.Second, settings[j]...) })
		}
		wg.Wait()
	}
	for i, s := range settings {
		t := tuned[i]
		fmt.Printf("   %-34s %9.0f MB %12.1f/s %9.0f µs %6.1f ms\n", strings.Join(s, " "), t.mb, t.cycles, t.gc, t.p99)
	}

	fmt.Println("\n3. A pool of buffers. 999 of 1,000 answers have 8 KB, one has 16 MB. 64 requests at a time")
	fmt.Printf("   every buffer goes back:            %5.0f MB are still in use after a collection\n", poolTrap(0))
	fmt.Printf("   only those up to 64 KB go back:    %5.0f MB\n", poolTrap(64<<10))

	fmt.Println("\n4. Remember 36 bytes from each of 5,000 bodies of 64 KB")
	fmt.Printf("   list = append(list, body[a:b]):                 %6.1f MB stay in memory\n", ids(5000, func(s string) string { return s }))
	fmt.Printf("   list = append(list, strings.Clone(body[a:b])):  %6.1f MB\n", ids(5000, strings.Clone))
}
