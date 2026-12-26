// Command cardlab shows Prometheus one more label. A service exports 100,000 series, and then
// it is deployed four times: each time, the name of the pod changes. The lab reads from
// Prometheus itself what that costs, and then tries a limit.
//
//	go run ./15-observability/cardlab      # 60 s, needs compose.yaml, uses about 2 GB
package main

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"backend-mastery/labs/15-observability/internal/lab"
)

const customers = 100_000

func main() {
	lab.NeedServers()
	var pod atomic.Int64
	var bytes, scrapes atomic.Int64
	defer lab.Serve("127.0.0.1:52120", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		p := pod.Load()
		if p == 0 {
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		out := bufio.NewWriterSize(w, 1<<16)
		n := 0
		fmt.Fprintln(out, "# TYPE lab_orders_total counter")
		for c := range customers {
			k, _ := fmt.Fprintf(out, "lab_orders_total{pod=\"shop-7d9f-%d\",customer=\"c-%06d\"} %d\n", p, c, c%97)
			n += k
		}
		out.Flush()
		bytes.Store(int64(n))
		scrapes.Add(1)
	}))()

	fmt.Printf("%-34s %10s %12s %14s\n", "", "in memory", "still sent", "heap of")
	fmt.Printf("%-34s %10s %12s %14s\n", "", "(series)", "(series)", "Prometheus")
	show := func(name string) (series, heap float64) {
		series, _ = lab.Value("prometheus_tsdb_head_series")
		for range 2 { // let Prometheus collect its garbage, and then read how much is left
			if resp, err := http.Get(lab.Prometheus + "/debug/pprof/heap?gc=1"); err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}
		time.Sleep(1200 * time.Millisecond)
		heap, _ = lab.Value(`min_over_time(go_memstats_heap_alloc_bytes{job="prometheus"}[2s])`)
		active, _ := lab.Value(`scrape_samples_scraped{job="cardinality"}`)
		fmt.Printf("%-34s %10.0f %12.0f %11.0f MB\n", name, series, active, heap/1e6)
		return
	}
	s0, h0 := show("before")
	var s1, h1 float64
	for p := range 5 {
		pod.Store(int64(p + 1))
		for want := scrapes.Load() + 2; scrapes.Load() < want; {
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(1500 * time.Millisecond)
		name := "label customer: 100,000 values"
		if p > 0 {
			name = fmt.Sprintf("  after deployment %d", p)
		}
		s1, h1 = show(name)
	}
	d, _ := lab.Value(`max_over_time(scrape_duration_seconds{job="cardinality"}[20s])`)
	fmt.Printf("\n%.1f KB of memory per series. Each scrape transfers %.1f MB and takes up to %.0f ms\n", (h1-h0)/(s1-s0)/1000, float64(bytes.Load())/1e6, d*1000)

	fmt.Println("\nA second service with 990 useful series gets a new label, and now it has 5,000. Its job has sample_limit: 1000")
	n := atomic.Int64{}
	n.Store(990)
	defer lab.Serve("127.0.0.1:52121", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintln(w, "# TYPE lab_limited gauge")
		for i := range n.Load() {
			fmt.Fprintf(w, "lab_limited{x=\"%d\"} 1\n", i)
		}
	}))()
	time.Sleep(3 * time.Second)
	for _, step := range []int64{990, 5000} {
		n.Store(step)
		time.Sleep(3 * time.Second)
		up, _ := lab.Value(`up{job="limited"}`)
		have, _ := lab.Value(`count(lab_limited)`)
		fmt.Printf("   it sends %4d series   up = %.0f   Prometheus has %4.0f\n", step, up, have)
	}
	fmt.Println("   the 990 are old values: a refused scrape stops the updates, but does not remove the series")
}
