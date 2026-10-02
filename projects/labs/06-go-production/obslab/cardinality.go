package obslab

import (
	"fmt"
	"runtime"
	"sync"
	"time"
)

// metrics is a deliberately minimal RED implementation: one counter per label
// combination and a latency histogram per combination. Every metrics library has
// this shape underneath, which is why cardinality is a memory question.
type metrics struct {
	mu      sync.Mutex
	series  map[string]*series
	buckets []float64
}

type series struct {
	count   int64
	sum     float64
	bucket  []int64
	lastSet time.Time
}

func newMetrics() *metrics {
	return &metrics{
		series:  make(map[string]*series),
		buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
	}
}

// observe records one request. The label set is the cardinality decision.
func (m *metrics) observe(method, path string, status int, d time.Duration) {
	key := method + "|" + path + "|" + itoa(status)
	m.mu.Lock()
	s, ok := m.series[key]
	if !ok {
		s = &series{bucket: make([]int64, len(m.buckets)+1)}
		m.series[key] = s
	}
	s.count++
	s.sum += d.Seconds()
	i := 0
	for i < len(m.buckets) && d.Seconds() > m.buckets[i] {
		i++
	}
	s.bucket[i]++
	s.lastSet = time.Now()
	m.mu.Unlock()
}

// observeWithLabel is the same, plus one extra label -- the cardinality bomb.
func (m *metrics) observeWithLabel(method, path string, status int, extra string, d time.Duration) {
	m.observe(method, path+"|"+extra, status, d)
}

func (m *metrics) len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.series)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// CardinalityReport measures the memory a label's distinct values cost, which is
// the number that turns "add a label" into an incident.
func CardinalityReport() string {
	out := fmt.Sprintf("  %-34s %10s %14s %12s\n", "label set", "series", "heap growth", "bytes/series")
	for _, tc := range []struct {
		name     string
		distinct int
	}{
		{"method, path, status", 1},
		{"+ customer_id (100 values)", 100},
		{"+ customer_id (10,000)", 10_000},
		{"+ request_id (100,000)", 100_000},
	} {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)

		m := newMetrics()
		for i := 0; i < tc.distinct; i++ {
			for _, status := range []int{200, 404, 500} {
				m.observeWithLabel("GET", "/orders", status, "v"+itoa(i), 12*time.Millisecond)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)

		growth := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		if growth < 0 {
			growth = 0
		}
		per := 0.0
		if m.len() > 0 {
			per = float64(growth) / float64(m.len())
		}
		out += fmt.Sprintf("  %-34s %10d %11.1f MiB %12.0f\n",
			tc.name, m.len(), float64(growth)/(1<<20), per)
		runtime.KeepAlive(m)
	}
	return out
}
