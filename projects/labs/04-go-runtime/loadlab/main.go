// loadlab produces the evidence of the module's checkpoint: a small service
// under an open-loop load, once with a collector that has much to do and once
// with a background job that takes the processors away.
//
//	GOMAXPROCS=4 GODEBUG=gctrace=1 go run ./04-go-runtime/loadlab -case gc
//	GOMAXPROCS=4 go run ./04-go-runtime/loadlab -case hog -job 100ms
//
// The load generator lives in the same process and also needs CPU. Compare the
// rows of one machine with each other and not with a real service.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	which   = flag.String("case", "gc", "gc | hog")
	rate    = flag.Int("rate", 11000, "requests per second")
	seconds = flag.Int("seconds", 9, "how long to run")

	liveMB   = flag.Int("live", 600, "gc: MiB of live, linked objects")
	items    = flag.Int("items", 130, "gc: items in the JSON body of a request")
	useTyped = flag.Bool("typed", false, "gc: decode into structs instead of map[string]any")

	work  = flag.Duration("work", 200*time.Microsecond, "hog: CPU time of a request")
	job   = flag.Duration("job", 0, "hog: CPU time per goroutine of the background job")
	parts = flag.Int("parts", 0, "hog: goroutines of the background job (0 = GOMAXPROCS)")
	every = flag.Duration("every", 2*time.Second, "hog: pause between two runs of the job")
	yield = flag.Bool("yield", false, "hog: the job calls runtime.Gosched every 100 µs")
)

func main() {
	flag.Parse()
	switch *which {
	case "gc":
		gcCase()
	case "hog":
		hogCase()
	default:
		fmt.Println("unknown case")
	}
}

// --- gc: a large live heap and requests that allocate ---

type node struct {
	next *node
	name string
	vals [4]int64
}

type typed struct {
	Items []struct {
		ID    int64
		Name  string
		Price float64
	}
}

func gcCase() {
	keep := liveHeap(*liveMB)
	body := jsonBody(*items)
	runtime.GC()

	run(func() {
		if *useTyped {
			var v typed
			_ = json.Unmarshal(body, &v)
		} else {
			var v map[string]any
			_ = json.Unmarshal(body, &v)
		}
		time.Sleep(2 * time.Millisecond) // stands for the database
	})
	runtime.KeepAlive(keep)
}

func liveHeap(mib int) []*node {
	n := mib << 20 / 96
	var keep []*node
	var head *node
	for i := range n {
		head = &node{next: head, name: fmt.Sprint("n", i)}
		if i%1024 == 1023 {
			keep = append(keep, head)
			head = nil
		}
	}
	return append(keep, head)
}

func jsonBody(items int) []byte {
	var sb strings.Builder
	sb.WriteString(`{"items":[`)
	for i := range items {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"id":%d,"name":"item number %d","price":%d.25}`, 1000+i, i, i)
	}
	sb.WriteString(`]}`)
	return []byte(sb.String())
}

// --- hog: a background job in tight loops next to short requests ---

func hogCase() {
	n := *parts
	if n == 0 {
		n = runtime.GOMAXPROCS(0)
	}
	if *job > 0 {
		go func() {
			for {
				time.Sleep(*every)
				var wg sync.WaitGroup
				for range n {
					wg.Go(func() { background(*job) })
				}
				wg.Wait()
			}
		}()
	}
	run(func() { spin(*work) })
}

func background(d time.Duration) {
	if !*yield {
		spin(d)
		return
	}
	const chunk = 100 * time.Microsecond
	for ; d > 0; d -= chunk {
		spin(chunk)
		runtime.Gosched()
	}
}

var perMilli = calibrate()

func calibrate() int {
	best := 0
	for range 5 {
		start, n := time.Now(), 0
		for time.Since(start) < 4*time.Millisecond {
			loop(10_000)
			n += 10_000
		}
		best = max(best, n/4)
	}
	return best
}

// spin does a fixed amount of work, so it takes longer when it has to wait
// for a processor. It is not a loop that looks at the clock.
func spin(d time.Duration) { loop(int(float64(perMilli) * d.Seconds() * 1000)) }

//go:noinline
func loop(n int) uint64 {
	x := uint64(1)
	for range n {
		x = x*6364136223846793005 + 1442695040888963407
	}
	return x
}

// --- the load and the measurement ---

func run(handle func()) {
	var (
		mu  sync.Mutex
		lat []time.Duration
		wg  sync.WaitGroup
	)
	before := read()
	start := time.Now()
	deadline := start.Add(time.Duration(*seconds) * time.Second)
	for at := start; at.Before(deadline); {
		at = at.Add(time.Duration(rand.ExpFloat64() * float64(time.Second) / float64(*rate)))
		if d := time.Until(at); d > 0 {
			time.Sleep(d)
		}
		due := at // latency counts from here, also when the generator is late
		wg.Go(func() {
			handle()
			d := time.Since(due)
			mu.Lock()
			lat = append(lat, d)
			mu.Unlock()
		})
	}
	wg.Wait()
	el := time.Since(start).Seconds()
	report(lat, before, read(), el)
}

func report(lat []time.Duration, a, b snapshot, el float64) {
	slices.Sort(lat)
	p := func(q float64) time.Duration {
		return lat[int(q*float64(len(lat)-1))].Round(100 * time.Microsecond)
	}
	cpu := b.total - a.total
	fmt.Printf("requests   %d per second   p50 %v   p99 %v   p99.9 %v   max %v\n",
		*rate, p(.5), p(.99), p(.999), p(1))
	fmt.Printf("processor  %.0f%% of GOMAXPROCS=%d in use\n",
		100-100*(b.idle-a.idle)/cpu, runtime.GOMAXPROCS(0))
	fmt.Printf("runnable   goroutines waited for a processor: p50 %v   p99 %v\n",
		quantile(a.sched, b.sched, .5), quantile(a.sched, b.sched, .99))
	fmt.Printf("collector  %.1f%% of the CPU (%.1f%% as assist)   %.2f cycles per second   %.0f MB/s allocated   %d MB from the OS\n",
		100*(b.gc-a.gc)/cpu, 100*(b.assist-a.assist)/cpu, (b.cycles-a.cycles)/el,
		(b.alloc-a.alloc)/1e6/el, int(b.mem/1e6))
}

type snapshot struct {
	total, idle, gc, assist, cycles, alloc, mem float64
	sched                                       *metrics.Float64Histogram
}

func read() snapshot {
	s := []metrics.Sample{
		{Name: "/cpu/classes/total:cpu-seconds"},
		{Name: "/cpu/classes/idle:cpu-seconds"},
		{Name: "/cpu/classes/gc/total:cpu-seconds"},
		{Name: "/cpu/classes/gc/mark/assist:cpu-seconds"},
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/gc/heap/allocs:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/sched/latencies:seconds"},
	}
	metrics.Read(s)
	return snapshot{
		total: s[0].Value.Float64(), idle: s[1].Value.Float64(),
		gc: s[2].Value.Float64(), assist: s[3].Value.Float64(),
		cycles: float64(s[4].Value.Uint64()), alloc: float64(s[5].Value.Uint64()),
		mem: float64(s[6].Value.Uint64()), sched: s[7].Value.Float64Histogram(),
	}
}

// quantile returns the upper bound of the bucket that contains the quantile.
func quantile(a, b *metrics.Float64Histogram, q float64) time.Duration {
	var total, seen uint64
	for i := range b.Counts {
		total += b.Counts[i] - a.Counts[i]
	}
	for i := range b.Counts {
		seen += b.Counts[i] - a.Counts[i]
		if float64(seen) >= q*float64(total) {
			return time.Duration(b.Buckets[i+1] * 1e9).Round(time.Microsecond)
		}
	}
	return 0
}
