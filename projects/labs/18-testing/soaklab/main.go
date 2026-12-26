// Command soaklab has a small service with five leaks. It sends requests, looks at five
// numbers in between, and decides from their slope whether something grows. Then it asks how
// long each leak would need until somebody notices it in production.
//
//	go run ./18-testing/soaklab        # 30 s
//	go test ./18-testing/soaklab -v    # 30 days in a moment, with synctest
package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

type leak int

const (
	none     leak = iota
	labels        // a counter for each customer that ever came
	sessions      // sessions are removed when they're used again after their end. Otherwise never
	waiting       // after a timeout, a goroutine waits forever for somebody to take its answer
	bodies        // after a 500, the answer of the other service isn't closed
	slots         // an error between "take" and "give back" costs a place in the pool
)

var leakNames = []string{"none", "labels", "sessions", "waiting", "bodies", "slots"}

type service struct {
	leak     leak
	other    string
	client   *http.Client
	slots    chan struct{}
	mu       sync.Mutex
	byLabel  map[string]int
	sessions map[string]time.Time
	lastTidy time.Time
}

func newService(l leak, other string) *service {
	return &service{leak: l, other: other, slots: make(chan struct{}, 50), byLabel: map[string]int{}, sessions: map[string]time.Time{},
		client: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 20}}}
}

const sessionLength = 30 * time.Minute

var errNoPlace = errors.New("no place")

// request is one call by a customer. kind decides what goes wrong in it.
func (s *service) request(ctx context.Context, customer, kind string) error {
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return errNoPlace
	}
	if s.leak == slots && kind == "invalid" {
		return errors.New("invalid")
	}
	defer func() { <-s.slots }()

	s.mu.Lock()
	label := "shop"
	if s.leak == labels {
		label = customer
	}
	s.byLabel[label]++
	now := time.Now()
	s.sessions[customer] = now.Add(sessionLength)
	if s.leak != sessions && now.Sub(s.lastTidy) > time.Minute {
		s.lastTidy = now
		for c, end := range s.sessions {
			if now.After(end) {
				delete(s.sessions, c)
			}
		}
	}
	s.mu.Unlock()

	switch kind {
	case "slow":
		answer := make(chan int, 1)
		if s.leak == waiting {
			answer = make(chan int) // nobody is there any more to take it
		}
		go func() {
			time.Sleep(2 * time.Millisecond)
			answer <- 1
		}()
		select {
		case <-answer:
		case <-time.After(time.Millisecond):
			return errors.New("timeout")
		}
	case "500", "ok":
		if s.other == "" {
			return nil
		}
		res, err := s.client.Get(s.other + "/" + kind)
		if err != nil {
			return err
		}
		if res.StatusCode != 200 && s.leak == bodies {
			return errors.New("the other service failed")
		}
		res.Body.Close()
	}
	return nil
}

// numbers are what we look at. All of them can be read without knowing the service.
type numbers struct{ heap, goroutines, files, busy float64 }

var columns = []string{"memory", "goroutines", "files", "busy places"}

func (n numbers) list() []float64 { return []float64{n.heap, n.goroutines, n.files, n.busy} }

func (s *service) look() numbers {
	time.Sleep(20 * time.Millisecond)
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	files, _ := os.ReadDir("/proc/self/fd")
	return numbers{heap: float64(m.HeapAlloc), goroutines: float64(runtime.NumGoroutine()), files: float64(len(files)), busy: float64(len(s.slots))}
}

const (
	rounds  = 12
	each    = 1000 // requests per round
	healthy = 2    // rounds that don't count: caches and pools are being filled
)

// mix is what customers do: 1 of 100 requests ends in each kind of error.
func mix(r *rand.Rand, errorsToo bool) string {
	if errorsToo {
		switch r.IntN(100) {
		case 0:
			return "slow"
		case 1:
			return "500"
		case 2:
			return "invalid"
		}
	}
	return "ok"
}

// slope returns the growth per 1,000 requests, and in how many of the steps it went up.
func slope(v []float64) (perRound float64, up int) {
	n := float64(len(v))
	var sx, sy, sxy, sxx float64
	for i, y := range v {
		x := float64(i)
		sx, sy, sxy, sxx = sx+x, sy+y, sxy+x*y, sxx+x*x
		if i > 0 && y > v[i-1] {
			up++
		}
	}
	return (n*sxy - sx*sy) / (n*sxx - sx*sx), up
}

// soak returns the growth of each number. stuck is the request after which nothing works any
// more, or 0.
func soak(l leak, other string, errorsToo bool) (cells []string, perRound []float64, stuck int) {
	s := newService(l, other)
	r := rand.New(rand.NewPCG(1, uint64(l)))
	rows := make([][]float64, len(columns))
	for round := range rounds {
		for i := range each {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			err := s.request(ctx, fmt.Sprintf("customer-%08d", r.IntN(1e8)), mix(r, errorsToo))
			cancel()
			if err == errNoPlace {
				stuck = round*each + i
				for range columns {
					cells = append(cells, "·")
				}
				cells[3] = fmt.Sprintf("full at %d", stuck)
				return cells, make([]float64, len(columns)), stuck
			}
		}
		n := s.look()
		if round >= healthy {
			for i, x := range n.list() {
				rows[i] = append(rows[i], x)
			}
		}
	}
	for i, v := range rows {
		m, up := slope(v)
		perRound = append(perRound, m)
		least := []float64{4096, 0.5, 0.5, 0.5}[i] // less than this per 1,000 requests is noise
		cell := "·"
		if m > least && up >= (len(v)-1)*2/3 {
			cell = fmt.Sprintf("+%.1f", m)
			if i == 0 {
				cell = fmt.Sprintf("+%.0f KB", m/1024)
			}
		}
		cells = append(cells, cell)
	}
	s.client.CloseIdleConnections()
	runtime.KeepAlive(s)
	return cells, perRound, 0
}

func main() {
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "500") {
			w.WriteHeader(500)
		}
		w.Write(make([]byte, 10_000)) // so large that the connection isn't free without Close
	}))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	other.Listener = l
	other.Start()
	defer other.Close()

	growth := map[leak][]float64{}
	for _, errorsToo := range []bool{false, true} {
		title := "1. Only requests that succeed"
		if errorsToo {
			title = "2. 3% of the requests end in an error"
		}
		fmt.Printf("%s: growth per 1,000 requests\n   %-12s", title, "")
		for _, c := range columns {
			fmt.Printf("%14s", c)
		}
		fmt.Println()
		for l := range leak(len(leakNames)) {
			cells, m, stuck := soak(l, other.URL, errorsToo)
			if stuck > 0 {
				m[3] = 50 / (float64(stuck) / each)
			}
			fmt.Printf("   %-12s", leakNames[l])
			for _, c := range cells {
				fmt.Printf("%*s", 14+len(c)-len([]rune(c)), c)
			}
			fmt.Println()
			if errorsToo {
				growth[l] = m
			}
		}
	}

	fmt.Println("\n3. With 20 requests per second, when does it hurt?")
	const perDay = 20 * 86400 / 1000 // rounds
	for _, q := range []struct {
		l     leak
		i     int
		limit float64
		what  string
	}{
		{labels, 0, 512 << 20, "512 MB of memory are full"},
		{sessions, 0, 512 << 20, "512 MB of memory are full"},
		{waiting, 1, 1e6, "a million goroutines"},
		{bodies, 2, 1024, "1,024 open files"},
		{slots, 3, 50, "all 50 places are taken"},
	} {
		m := growth[q.l][q.i]
		days := q.limit / m / perDay
		s := fmt.Sprintf("%.1f days", days)
		if days < 1 {
			s = fmt.Sprintf("%.0f minutes", math.Ceil(days*1440))
		}
		fmt.Printf("   %-10s %-28s after %s\n", leakNames[q.l], q.what, s)
	}
}
