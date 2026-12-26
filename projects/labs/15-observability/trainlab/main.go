// SPOILER for the checkpoint of Module 15 (Part B). Solve it first.
//
// Command trainlab runs the incident of the checkpoint with real HTTP: four instances of
// "booking" call "seats" through a limited pool of connections. Then a new version of an app
// begins to download passenger lists over slow connections. It runs the incident and three
// repairs at the same time, and prints what the metrics of both services would show.
//
//	go run ./15-observability/trainlab      # 45 s, no server needed
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	instances   = 4
	poolSize    = 20
	bookings    = 240.0                   // per second, all instances together
	listsBefore = 0.4                     // passenger lists per second
	listsAfter  = 9.0                     // with the new app
	listSize    = 3 << 20                 // bytes
	download    = 9600 * time.Millisecond // for one list, over a mobile connection
	seatsWork   = 15 * time.Millisecond
	payWork     = 40 * time.Millisecond
	callLimit   = 3 * time.Second
	calm        = 16 * time.Second // before the new app
	settle      = 12 * time.Second // until the pools are in their new state
	storm       = 16 * time.Second // what is measured
)

func main() {
	dumpTo := flag.String("dump", "", "write the stacks of all goroutines during the incident to this file")
	flag.Parse()
	fmt.Printf("%d instances of booking with %d connections each. %.0f bookings/s, and %.1f, then %.0f passenger lists/s\n\n", instances, poolSize, bookings, listsBefore, listsAfter)
	repairs := []string{"none", "bigger", "own", "buffer"}
	out := make([]*railway, len(repairs))
	var wg sync.WaitGroup
	for i, name := range repairs {
		out[i] = newRailway(name)
		wg.Go(out[i].run)
	}
	// Where does everybody stand? This stops the program for a moment, so do it before measuring.
	time.Sleep(calm + settle - 2*time.Second)
	var dump bytes.Buffer
	pprof.Lookup("goroutine").WriteTo(&dump, 2)
	if *dumpTo != "" {
		os.WriteFile(*dumpTo, dump.Bytes(), 0o600)
	}
	wg.Wait()

	r := out[0]
	fmt.Printf("%-34s %10s %10s %10s %10s\n", "The incident", "per second", "p50", "p99", "> 300 ms")
	r.booking.print("booking  POST /bookings", "before", "during")
	r.booking.print("booking  GET /lists/{train}", "before", "during")
	r.seats.print("seats    GET /seats/{train}", "before", "during")
	r.seats.print("seats    GET /lists/{train}", "before", "during")
	fmt.Printf("connections in use, average:       before %.1f, during %.1f of %d\n", r.use("before"), r.use("during"), instances*poolSize)
	fmt.Printf("failed bookings: %d\n", r.booking.of("booking  POST /bookings", "during").failed)
	fmt.Printf("the slowest booking: %s\n", r.example)
	fmt.Printf("goroutines that wait for a connection: %d (all four variants together)\n\n", strings.Count(dump.String(), "net/http.(*Transport).getConn("))

	fmt.Printf("%-34s %10s %10s %10s %14s\n", "Repairs, during the incident", "p50", "p99", "> 300 ms", "connections")
	for i, name := range []string{"none", "40 connections instead of 20", "a pool of its own for lists", "read the list into memory first"} {
		s := out[i].booking.of("booking  POST /bookings", "during")
		fmt.Printf("%-34s %7.0f ms %7.0f ms %9.1f%% %14.1f\n", name, s.p(.5), s.p(.99), s.over(300), out[i].use("during"))
	}
}

type railway struct {
	repair         string
	phase          atomic.Value // "before", "", "during"
	booking, seats *metrics
	urls           []string
	pools          []*http.Transport
	inUse          atomic.Int64
	useMu          sync.Mutex
	useSum         map[string]float64
	useN           map[string]float64
	exampleMu      sync.Mutex
	exampleMs      float64
	example        string
	inHandler      sync.Map // booking number → when seats began with it
}

func newRailway(repair string) *railway {
	r := &railway{repair: repair, booking: &metrics{}, seats: &metrics{}, useSum: map[string]float64{}, useN: map[string]float64{}}
	r.phase.Store("before")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /seats/{train}", func(w http.ResponseWriter, q *http.Request) {
		began := time.Now()
		r.inHandler.Store(q.Header.Get("X-Booking"), began)
		time.Sleep(seatsWork)
		io.WriteString(w, `{"free":17}`)
		r.seats.add("seats    GET /seats/{train}", r.phase.Load(), time.Since(began), true)
	})
	mux.HandleFunc("GET /lists/{train}", func(w http.ResponseWriter, q *http.Request) {
		began := time.Now()
		b := make([]byte, 32<<10)
		for range listSize / len(b) {
			if _, err := w.Write(b); err != nil {
				return
			}
		}
		r.seats.add("seats    GET /lists/{train}", r.phase.Load(), time.Since(began), true)
	})
	seatsURL := listen(mux)

	for range instances {
		pool := &http.Transport{MaxConnsPerHost: poolSize, MaxIdleConnsPerHost: poolSize}
		listPool := pool
		switch repair {
		case "bigger":
			pool.MaxConnsPerHost, pool.MaxIdleConnsPerHost = 2*poolSize, 2*poolSize
		case "own":
			listPool = &http.Transport{MaxConnsPerHost: poolSize, MaxIdleConnsPerHost: poolSize}
			r.pools = append(r.pools, listPool)
		}
		r.pools = append(r.pools, pool)
		r.urls = append(r.urls, listen(r.bookingService(seatsURL, &http.Client{Transport: pool}, &http.Client{Transport: listPool})))
	}
	return r
}

func (r *railway) bookingService(seatsURL string, c, lists *http.Client) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /bookings", func(w http.ResponseWriter, q *http.Request) {
		phase, began, id := r.phase.Load(), time.Now(), q.Header.Get("X-Booking")
		ctx, cancel := context.WithTimeout(q.Context(), callLimit)
		defer cancel()
		var got time.Time
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { got = time.Now() }})
		req, _ := http.NewRequestWithContext(ctx, "GET", seatsURL+"/seats/ic-71", nil)
		req.Header.Set("X-Booking", id)
		resp, err := c.Do(req)
		if err != nil {
			http.Error(w, "seats", http.StatusGatewayTimeout)
			r.booking.add("booking  POST /bookings", phase, time.Since(began), false)
			return
		}
		r.inUse.Add(1)
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		r.inUse.Add(-1)
		called := time.Now()
		time.Sleep(payWork)
		r.booking.add("booking  POST /bookings", phase, time.Since(began), true)
		if h, ok := r.inHandler.LoadAndDelete(id); ok && phase == "during" {
			ms := func(t time.Time) float64 { return float64(t.Sub(began)) / 1e6 }
			r.exampleMu.Lock()
			if total := ms(time.Now()); total > r.exampleMs {
				r.exampleMs = total
				r.example = fmt.Sprintf("%.0f ms. Call to seats 0 to %.0f, connection after %.0f, handler of seats began at %.0f", total, ms(called), ms(got), ms(h.(time.Time)))
			}
			r.exampleMu.Unlock()
		}
	})
	mux.HandleFunc("GET /lists/{train}", func(w http.ResponseWriter, q *http.Request) {
		began := time.Now()
		req, _ := http.NewRequestWithContext(q.Context(), "GET", seatsURL+"/lists/ic-71", nil)
		resp, err := lists.Do(req)
		if err != nil {
			http.Error(w, "seats", http.StatusBadGateway) // only when the experiment ends
			return
		}
		r.inUse.Add(1)
		var body io.Reader = resp.Body
		if r.repair == "buffer" { // holds 3 MB per download. A real one needs a limit for the number
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			r.inUse.Add(-1)
			body = bytes.NewReader(b)
		}
		// As fast as the tablet reads. Until then, the connection to seats is not free.
		_, err = io.Copy(w, body)
		if r.repair != "buffer" {
			resp.Body.Close()
			r.inUse.Add(-1)
		}
		if err == nil {
			r.booking.add("booking  GET /lists/{train}", r.phase.Load(), time.Since(began), true)
		}
	})
	return mux
}

func (r *railway) run() {
	ctx, cancel := context.WithTimeout(context.Background(), calm+settle+storm)
	defer cancel()
	var lists atomic.Value
	lists.Store(listsBefore)
	time.AfterFunc(calm, func() { r.phase.Store(""); lists.Store(listsAfter) })
	time.AfterFunc(calm+settle, func() { r.phase.Store("during") })

	var wg sync.WaitGroup
	c := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 200}}
	wg.Go(func() {
		next, random := time.Now(), rand.New(rand.NewPCG(1, 23)) // the same customers in all four variants
		for n := 0; pause(ctx, &next, bookings, random); n++ {
			wg.Go(func() {
				req, _ := http.NewRequest("POST", r.urls[n%instances]+"/bookings", nil)
				req.Header.Set("X-Booking", fmt.Sprint("b-", n))
				if resp, err := c.Do(req); err == nil {
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			})
		}
	})
	wg.Go(func() {
		next, random := time.Now(), rand.New(rand.NewPCG(1, 24))
		for n := 0; pause(ctx, &next, lists.Load().(float64), random); n++ {
			wg.Go(func() { slowDownload(ctx, r.urls[n%instances]) })
		}
	})
	wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
				p := r.phase.Load().(string)
				r.useMu.Lock()
				r.useSum[p] += float64(r.inUse.Load())
				r.useN[p]++
				r.useMu.Unlock()
			}
		}
	})
	wg.Wait()
}

func (r *railway) use(phase string) float64 {
	r.useMu.Lock()
	defer r.useMu.Unlock()
	return r.useSum[phase] / r.useN[phase]
}

// slowDownload reads at a fixed speed, through a small buffer, as a phone in a train would.
func slowDownload(ctx context.Context, url string) {
	conn, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
	if err != nil {
		return
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	conn.(*net.TCPConn).SetReadBuffer(128 << 10) // smaller than a packet on loopback would stall it
	fmt.Fprintf(conn, "GET /lists/ic-71 HTTP/1.1\r\nHost: booking\r\nConnection: close\r\n\r\n")
	const steps = 96
	b := make([]byte, listSize/steps)
	t := time.NewTicker(download / steps)
	defer t.Stop()
	for {
		if _, err := io.ReadFull(conn, b); err != nil {
			return
		}
		<-t.C
	}
}

// pause waits until the next random arrival. It doesn't wait longer if the answers are slow.
func pause(ctx context.Context, next *time.Time, perSecond float64, random *rand.Rand) bool {
	*next = next.Add(time.Duration(random.ExpFloat64() / perSecond * float64(time.Second)))
	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Until(*next)):
		return true
	}
}

// listen starts a server whose connections have small send buffers. Otherwise the kernel of
// this computer would hold most of a list, and the slow reader would slow down nobody.
func listen(h http.Handler) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go http.Serve(smallBuffers{l}, h)
	return "http://" + l.Addr().String()
}

type smallBuffers struct{ net.Listener }

func (l smallBuffers) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		c.(*net.TCPConn).SetWriteBuffer(128 << 10)
	}
	return c, err
}

type metrics struct {
	mu sync.Mutex
	m  map[string]*series
}

type series struct {
	ms     []float64
	failed int
}

func (m *metrics) add(route string, phase any, d time.Duration, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]*series{}
	}
	key := route + phase.(string)
	s := m.m[key]
	if s == nil {
		s = &series{}
		m.m[key] = s
	}
	s.ms = append(s.ms, float64(d)/1e6)
	if !ok {
		s.failed++
	}
}

func (m *metrics) of(route, phase string) *series {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.m[route+phase]; s != nil {
		slices.Sort(s.ms)
		return s
	}
	return &series{}
}

func (m *metrics) print(route string, phases ...string) {
	for _, p := range phases {
		s, length := m.of(route, p), calm
		if p == "during" {
			length = storm
		}
		fmt.Printf("%-27s %6s %10.1f %7.0f ms %7.0f ms %9.1f%%\n", route, p, float64(len(s.ms))/length.Seconds(), s.p(.5), s.p(.99), s.over(300))
	}
}

func (s *series) p(q float64) float64 {
	if len(s.ms) == 0 {
		return 0
	}
	return s.ms[int(q*float64(len(s.ms)-1))]
}

// over returns the share of requests above a limit, in percent. The slices are sorted by of.
func (s *series) over(ms float64) float64 {
	i, _ := slices.BinarySearch(s.ms, ms)
	return 100 * float64(len(s.ms)-i) / float64(max(1, len(s.ms)))
}
