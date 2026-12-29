// prodlab: the same service, twice, under the same injected fault.
//
// Two variants of one HTTP service sit in front of one dependency with a fixed
// capacity. The naive variant is what code review usually passes: it works, it
// has no obvious bug, and it has none of the production defaults. The hardened
// variant does the same work with eight of them. Three seconds into a 12-second
// open-loop load test the dependency slows from 25 ms to 2 s per call, and the
// run reports what each variant does to its callers, to itself, and to the
// dependency it is already overloading.
//
// Run:
//
//	go run ./06-go-production/prodlab
//
// Flags let you move the three numbers that matter: -rate, -slow, -dur.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

var (
	rate    = flag.Int("rate", 250, "arrival rate, requests per second (open loop)")
	dur     = flag.Duration("dur", 12*time.Second, "load duration per variant")
	slowAt  = flag.Duration("slow", 3*time.Second, "when the dependency slows down")
	slowLat = flag.Duration("slowlat", 2*time.Second, "dependency latency after -slow")
	fastLat = flag.Duration("fastlat", 25*time.Millisecond, "dependency latency before -slow")
)

// ---------------------------------------------------------------- dependency

// dep is the downstream service: 8 concurrent slots, a bounded wait queue of
// 1024, and a 503 for anything beyond that. A saturated dependency sheds load;
// pretending it blocks forever would hide the retry amplification.
type dep struct {
	slots   chan struct{}
	waiting atomic.Int64
	latency atomic.Int64 // nanoseconds

	received atomic.Int64
	served   atomic.Int64
	shed     atomic.Int64
	accepts  atomic.Int64
	inflight atomic.Int64
	maxInfl  atomic.Int64
}

const depSlots, depQueue = 8, 1024

func newDep() *dep {
	d := &dep{slots: make(chan struct{}, depSlots)}
	d.latency.Store(int64(*fastLat))
	return d
}

func (d *dep) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Counted before anything else: a request the caller abandons mid-flight is
	// still load the dependency absorbed. Counting only completions makes a
	// variant that times out look like it sent nothing.
	d.received.Add(1)
	if d.waiting.Add(1) > depQueue {
		d.waiting.Add(-1)
		d.shed.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	select {
	case d.slots <- struct{}{}:
	case <-r.Context().Done():
		d.waiting.Add(-1)
		return
	}
	d.waiting.Add(-1)
	defer func() { <-d.slots }()

	n := d.inflight.Add(1)
	for {
		m := d.maxInfl.Load()
		if n <= m || d.maxInfl.CompareAndSwap(m, n) {
			break
		}
	}
	defer d.inflight.Add(-1)

	select {
	case <-time.After(time.Duration(d.latency.Load())):
	case <-r.Context().Done():
		return
	}
	d.served.Add(1)
	w.Write([]byte(`{"ok":true}`))
}

// countingListener counts accepted connections, so a variant's connection
// churn against the dependency is visible (Module 03: the default transport
// keeps two idle connections per host).
type countingListener struct {
	net.Listener
	n *atomic.Int64
}

func (l countingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.Add(1)
	}
	return c, err
}

// ------------------------------------------------------------------ variants

// naive is a plausible handler with none of the production defaults: it reads
// the body with no limit, ignores the request's context, calls the dependency
// with a client that has no timeout, and retries three times with no backoff,
// no jitter, and no budget.
type naive struct {
	depURL   string
	inflight atomic.Int64
	maxInfl  atomic.Int64
	orphaned atomic.Int64 // dependency calls still running after the caller gave up
}

func (s *naive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	trackInflight(&s.inflight, &s.maxInfl)
	defer s.inflight.Add(-1)

	body, err := io.ReadAll(r.Body) // no limit
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_ = len(body)

	for attempt := 0; attempt < 3; attempt++ {
		// No context: the dependency call outlives the caller.
		req, _ := http.NewRequest(http.MethodGet, s.depURL, nil)
		resp, err := http.DefaultClient.Do(req) // no timeout anywhere
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if r.Context().Err() != nil {
					s.orphaned.Add(1)
				}
				w.Write([]byte(`{"ok":true}`))
				return
			}
		}
	}
	if r.Context().Err() != nil {
		s.orphaned.Add(1)
	}
	w.WriteHeader(http.StatusBadGateway)
}

// hardened does the same work with eight defaults: a body limit, a request
// deadline, a per-attempt timeout, one retry instead of three, jittered
// backoff, a retry budget, bounded in-flight work with fast rejection, and a
// client whose connection pool is sized for the concurrency.
type hardened struct {
	depURL   string
	client   *http.Client
	sem      chan struct{}
	budget   *budget
	inflight atomic.Int64
	maxInfl  atomic.Int64
	shed     atomic.Int64
	retries  atomic.Int64
}

const (
	hardMaxInflight = 128
	hardDeadline    = 400 * time.Millisecond
	hardAttemptTO   = 150 * time.Millisecond
	hardBodyLimit   = 1 << 20
)

func (s *hardened) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		s.shed.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	trackInflight(&s.inflight, &s.maxInfl)
	defer s.inflight.Add(-1)

	ctx, cancel := context.WithTimeout(r.Context(), hardDeadline)
	defer cancel()

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hardBodyLimit))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_ = len(body)

	const maxAttempts = 2
	timedOut := false
	for attempt := 1; ; attempt++ {
		s.budget.attempt()
		code, err := s.call(ctx)
		if err == nil && code == http.StatusOK {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		timedOut = errors.Is(err, context.DeadlineExceeded)
		retryable := err != nil || code == http.StatusServiceUnavailable || code >= 500
		if attempt >= maxAttempts || !retryable || !s.budget.allowRetry() {
			break
		}
		// Jittered backoff, and only if the deadline leaves room for it.
		wait := time.Duration(rand.Int64N(int64(20 * time.Millisecond)))
		t := time.NewTimer(wait)
		select {
		case <-t.C:
			s.retries.Add(1)
		case <-ctx.Done():
			t.Stop()
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
	}
	if timedOut || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		w.WriteHeader(http.StatusGatewayTimeout)
		return
	}
	w.WriteHeader(http.StatusBadGateway)
}

func (s *hardened) call(ctx context.Context) (int, error) {
	actx, cancel := context.WithTimeout(ctx, hardAttemptTO)
	defer cancel()
	req, err := http.NewRequestWithContext(actx, http.MethodGet, s.depURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode, nil
}

// budget caps retries at a fraction of attempts over a sliding window. Without
// it, a dependency that fails everything receives maxAttempts times its normal
// load exactly when it can least afford it.
type budget struct {
	ratio    float64
	mu       sync.Mutex
	attempts int64
	retried  int64
}

func (b *budget) attempt() {
	b.mu.Lock()
	b.attempts++
	b.mu.Unlock()
}

func (b *budget) allowRetry() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if float64(b.retried+1) > b.ratio*float64(b.attempts) {
		return false
	}
	b.retried++
	return true
}

func trackInflight(cur, max *atomic.Int64) {
	n := cur.Add(1)
	for {
		m := max.Load()
		if n <= m || max.CompareAndSwap(m, n) {
			return
		}
	}
}

// --------------------------------------------------------------------- driver

type result struct {
	sent      int64
	byStatus  map[int]int64
	gaveUp    int64 // client timeout: no answer within the caller's own budget
	latencies []time.Duration
	// The same latencies, split at the moment the dependency slowed down. A
	// percentile over the whole run mixes the healthy phase with the outage
	// and describes neither.
	healthy, faulty []time.Duration
}

// drive sends requests at a fixed rate regardless of how fast they complete:
// an open-loop test (Module 01). A closed-loop test would hide the queue, as
// slow responses would throttle the load generator itself.
func drive(url string, rate int, d time.Duration) *result {
	const callerTimeout = 1 * time.Second
	client := &http.Client{
		Timeout: callerTimeout,
		Transport: &http.Transport{
			MaxIdleConns:        4096,
			MaxIdleConnsPerHost: 4096,
			MaxConnsPerHost:     4096,
		},
	}
	body := make([]byte, 4096)
	for i := range body {
		body[i] = byte('a' + rand.IntN(26))
	}

	var (
		mu  sync.Mutex
		res = &result{byStatus: map[int]int64{}}
		wg  sync.WaitGroup
	)
	tick := time.NewTicker(time.Second / time.Duration(rate))
	defer tick.Stop()
	began := time.Now()
	deadline := began.Add(d)
	for time.Now().Before(deadline) {
		<-tick.C
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			req, _ := http.NewRequest(http.MethodPost, url, newBody(body))
			resp, err := client.Do(req)
			lat := time.Since(start)
			mu.Lock()
			res.sent++
			res.latencies = append(res.latencies, lat)
			if start.Sub(began) < *slowAt {
				res.healthy = append(res.healthy, lat)
			} else {
				res.faulty = append(res.faulty, lat)
			}
			if err != nil {
				res.gaveUp++
			} else {
				res.byStatus[resp.StatusCode]++
			}
			mu.Unlock()
			if resp != nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	return res
}

func newBody(b []byte) io.Reader { return &reader{b: b} }

type reader struct {
	b []byte
	i int
}

func (r *reader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

func (r *result) pct(p float64) time.Duration { return pct(r.latencies, p) }

func pct(lat []time.Duration, p float64) time.Duration {
	if len(lat) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), lat...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(p * float64(len(s)-1))
	return s[i]
}

// ----------------------------------------------------------------------- main

// sampler polls process-level counters during a run; peak goroutines and peak
// heap say what the variant did to the process, not just to its callers.
type sampler struct {
	stop    chan struct{}
	done    chan struct{}
	maxGor  int
	maxHeap uint64
}

func startSampler() *sampler {
	s := &sampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		t := time.NewTicker(20 * time.Millisecond)
		defer t.Stop()
		var ms runtime.MemStats
		for {
			select {
			case <-t.C:
				if g := runtime.NumGoroutine(); g > s.maxGor {
					s.maxGor = g
				}
				runtime.ReadMemStats(&ms)
				if ms.HeapAlloc > s.maxHeap {
					s.maxHeap = ms.HeapAlloc
				}
			case <-s.stop:
				return
			}
		}
	}()
	return s
}

func (s *sampler) finish() (int, uint64) {
	close(s.stop)
	<-s.done
	return s.maxGor, s.maxHeap
}

func main() {
	flag.Parse()
	fmt.Printf("prodlab: rate=%d/s dur=%s dependency %s -> %s at t=%s (capacity %d concurrent, queue %d deep)\n\n",
		*rate, *dur, *fastLat, *slowLat, *slowAt, depSlots, depQueue)

	for _, variant := range []string{"naive", "hardened"} {
		d := newDep()
		var accepts atomic.Int64
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		depSrv := &http.Server{Handler: d}
		go depSrv.Serve(countingListener{Listener: ln, n: &accepts})
		depURL := "http://" + ln.Addr().String() + "/"

		var (
			handler http.Handler
			report  func()
			maxInfl *atomic.Int64
			curInfl *atomic.Int64
		)
		switch variant {
		case "naive":
			s := &naive{depURL: depURL}
			handler, maxInfl, curInfl = s, &s.maxInfl, &s.inflight
			report = func() {
				fmt.Printf("  dependency calls completed for a caller who had already gone: %d\n", s.orphaned.Load())
			}
		case "hardened":
			s := &hardened{
				depURL: depURL,
				sem:    make(chan struct{}, hardMaxInflight),
				budget: &budget{ratio: 0.1},
				client: &http.Client{Transport: &http.Transport{
					MaxIdleConns:        hardMaxInflight,
					MaxIdleConnsPerHost: hardMaxInflight,
					MaxConnsPerHost:     hardMaxInflight,
				}},
			}
			handler, maxInfl, curInfl = s, &s.maxInfl, &s.inflight
			report = func() {
				fmt.Printf("  shed early with 503: %d, retries spent: %d\n", s.shed.Load(), s.retries.Load())
			}
		}

		sln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		svc := &http.Server{Handler: handler}
		if variant == "hardened" {
			svc.ReadHeaderTimeout = 2 * time.Second
			svc.ReadTimeout = 5 * time.Second
			svc.WriteTimeout = 10 * time.Second
			svc.IdleTimeout = 60 * time.Second
		}
		go svc.Serve(sln)
		url := "http://" + sln.Addr().String() + "/api"

		time.AfterFunc(*slowAt, func() { d.latency.Store(int64(*slowLat)) })
		smp := startSampler()
		res := drive(url, *rate, *dur)
		leftover, depQueued := curInfl.Load(), d.waiting.Load()
		gor, heap := smp.finish()

		// The load generator has stopped and every caller has an answer (or has
		// given up). Whatever is still in-flight is work for nobody. Let the
		// dependency go fast again and time how long the service needs to
		// finish it.
		drainStart := time.Now()
		d.latency.Store(0)
		for curInfl.Load() > 0 && time.Since(drainStart) < 60*time.Second {
			time.Sleep(5 * time.Millisecond)
		}
		drain := time.Since(drainStart)

		fmt.Printf("%s:\n", variant)
		fmt.Printf("  sent %d; 200: %d, 503: %d, 502: %d, 504: %d, no answer in 1s: %d\n",
			res.sent, res.byStatus[200], res.byStatus[503], res.byStatus[502],
			res.byStatus[504], res.gaveUp)
		fmt.Printf("  caller latency p50 %s, p99 %s, max %s\n",
			res.pct(0.50).Round(time.Millisecond), res.pct(0.99).Round(time.Millisecond),
			res.pct(1).Round(time.Millisecond))
		fmt.Printf("  caller p50 before the fault %s, during the fault %s\n",
			pct(res.healthy, 0.50).Round(100*time.Microsecond),
			pct(res.faulty, 0.50).Round(100*time.Microsecond))
		fmt.Printf("  service in-flight peak: %d; process goroutines peak: %d; heap peak: %.0f MiB\n",
			maxInfl.Load(), gor, float64(heap)/(1<<20))
		fmt.Printf("  dependency: %d requests received (%.2fx the arrivals), %d completed, %d shed, %d abandoned mid-flight; %d connections accepted, max concurrent %d\n",
			d.received.Load(), float64(d.received.Load())/float64(res.sent),
			d.served.Load(), d.shed.Load(),
			d.received.Load()-d.served.Load()-d.shed.Load(),
			accepts.Load(), d.maxInfl.Load())
		fmt.Printf("  when the load stopped: %d handlers still running, %d of them queued at the dependency; drained in %s\n",
			leftover, depQueued, drain.Round(10*time.Millisecond))
		report()
		fmt.Println()

		svc.Close()
		depSrv.Close()
		runtime.GC()
	}
}
