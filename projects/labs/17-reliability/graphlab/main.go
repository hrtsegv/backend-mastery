// Graphlab reads the timeouts and retries of a chain of services, says what can go wrong with
// them, and then lets it go wrong: the same chain with real HTTP servers, 20 times as fast.
//
//	go run ./17-reliability/graphlab
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const scale = 20 // one second of the configuration takes 50 ms

// Five teams, and each of them has chosen reasonable numbers.
var today = []Hop{
	{"app", 30 * time.Second, 2, time.Second},
	{"gateway", 15 * time.Second, 2, 0},
	{"orders", 10 * time.Second, 3, time.Second},
	{"payments", 5 * time.Second, 3, time.Second},
	{"database driver", 5 * time.Second, 2, 0},
}

// One budget for all, and only one layer that retries.
var repaired = []Hop{
	{"app", 4 * time.Second, 1, 0},
	{"gateway", 3800 * time.Millisecond, 1, 0},
	{"orders", 3600 * time.Millisecond, 1, 0},
	{"payments", 1100 * time.Millisecond, 3, 100 * time.Millisecond},
	{"database driver", time.Second, 1, 0},
}

type way struct {
	cancel bool // a service stops when its caller has hung up
	budget bool // the remaining time is passed on, and nobody begins what can't be finished
}

const header = "Time-Left-Ms"

// call does what a hop does: several attempts, each with its timeout.
func call(ctx context.Context, h Hop, url string, w way) error {
	err := errors.New("no time left")
	for i := range h.Attempts {
		if i > 0 {
			time.Sleep(h.Pause / scale)
		}
		if w.cancel && ctx.Err() != nil {
			return ctx.Err()
		}
		limit := h.Timeout / scale
		if end, ok := ctx.Deadline(); ok && w.budget {
			if left := time.Until(end); left < limit/2 {
				return err
			} else {
				limit = min(limit, left)
			}
		}
		attempt, stop := context.WithTimeout(ctx, limit)
		req, _ := http.NewRequestWithContext(attempt, "GET", url, nil)
		if w.budget {
			req.Header.Set(header, strconv.FormatInt(limit.Milliseconds(), 10))
		}
		var resp *http.Response
		if resp, err = client.Do(req); err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode >= 500 {
				err = errors.New(resp.Status)
			}
		}
		stop()
		if err == nil {
			return nil
		}
	}
	return err
}

var client = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 200}}

func serve(h http.HandlerFunc) (string, func()) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	s := &http.Server{Handler: h}
	go s.Serve(l)
	return "http://" + l.Addr().String(), func() { s.Close() }
}

type seen struct {
	user, last time.Duration // until the user has a result, and until the last call began
	calls      int
	late       int // calls that began after the user had gone
}

// click builds the chain, sends one request through it, and watches the database.
func click(chain []Hop, w way, hangs bool) seen {
	var mu sync.Mutex
	var calls []time.Duration
	var working atomic.Int64
	start := time.Now()
	url, stop := serve(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, time.Since(start))
		mu.Unlock()
		if hangs {
			<-r.Context().Done()
			return
		}
		http.Error(rw, "no", 503)
	})
	stops := []func(){stop}
	for i := len(chain) - 1; i >= 1; i-- {
		h, next := chain[i], url
		url, stop = serve(func(rw http.ResponseWriter, r *http.Request) {
			working.Add(1)
			defer working.Add(-1)
			ctx := r.Context()
			if !w.cancel {
				ctx = context.WithoutCancel(ctx)
			}
			if ms, err := strconv.Atoi(r.Header.Get(header)); err == nil && w.budget {
				var done func()
				ctx, done = context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
				defer done()
			}
			if call(ctx, h, next, w) != nil {
				http.Error(rw, "failed", 502)
			}
		})
		stops = append(stops, stop)
	}
	start = time.Now()
	call(context.Background(), chain[0], url, w)
	s := seen{user: time.Since(start)}
	for quiet := 0; quiet < 5; { // until nobody is working any more
		time.Sleep(10 * time.Millisecond)
		if quiet++; working.Load() > 0 {
			quiet = 0
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, at := range calls {
		s.calls++
		s.last = at
		if at > s.user {
			s.late++
		}
	}
	for _, stop := range stops {
		stop()
	}
	return s
}

func main() {
	for _, c := range []struct {
		name  string
		chain []Hop
	}{{"Today", today}, {"Repaired", repaired}} {
		r := Check(c.chain)
		fmt.Printf("%s\n", c.name)
		for _, h := range c.chain {
			fmt.Printf("   %-16s %d x %-6v pause %v\n", h.Name, h.Attempts, h.Timeout, h.Pause)
		}
		fmt.Printf("   The user waits for up to %v. One click: up to %d calls. Load above %.1f%% of the capacity doesn't recover by itself\n", r.User, r.Calls, 100*r.Hidden)
		for _, f := range r.Findings {
			fmt.Println("   -", f)
		}
		fmt.Println()
	}

	type row struct {
		name  string
		chain []Hop
		w     way
		hangs bool
		s     seen
	}
	rows := []*row{
		{name: "today, database refuses", chain: today},
		{name: "today, database hangs", chain: today, hangs: true},
		{name: "... and services stop when the caller has gone", chain: today, w: way{cancel: true}, hangs: true},
		{name: "repaired, database refuses", chain: repaired, w: way{true, true}},
		{name: "repaired, database hangs", chain: repaired, w: way{true, true}, hangs: true},
	}
	var wg sync.WaitGroup
	for _, r := range rows {
		wg.Go(func() { r.s = click(r.chain, r.w, r.hangs) })
	}
	wg.Wait()
	fmt.Println("One click, with real servers (times converted back to those of the configuration)")
	fmt.Printf("   %-50s %12s %12s %18s %14s\n", "", "user waits", "calls to db", "after user has gone", "last call at")
	for _, r := range rows {
		sec := func(d time.Duration) string { return fmt.Sprintf("%.1f s", (d * scale).Seconds()) }
		fmt.Printf("   %-50s %12s %12d %18d %14s\n", r.name, sec(r.s.user), r.s.calls, r.s.late, sec(r.s.last))
	}
}
