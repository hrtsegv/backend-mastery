// Bulklab is a service that answers two kinds of requests. For one of them it asks a review
// service, and that one stops answering. What happens to the other kind?
//
//	go run ./17-reliability/bulklab
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sony/gobreaker/v2"
)

const (
	products = 240 // requests per second that need no reviews
	reviews  = 60  // and those that do
	slots    = 100 // requests that the service handles at the same time. It refuses more
	breaks   = 3 * time.Second
	repaired = 9 * time.Second
	end      = 12 * time.Second
)

type design struct {
	name    string
	timeout time.Duration // for a call to the review service, 0 is none
	limit   int           // calls to it at the same time, 0 is no limit
	breaker bool
}

type sample struct {
	at, took time.Duration
	page     bool // with reviews
	status   int  // 200, 206 (without the reviews) or 503
}

func listen(h http.Handler) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go http.Serve(l, h)
	return "http://" + l.Addr().String()
}

func run(d design) []sample {
	start := time.Now()
	// The review service. A request that arrives during the fault is never answered, not even later.
	dep := listen(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if t := time.Since(start); t > breaks && t < repaired {
			<-r.Context().Done()
			return
		}
		time.Sleep(20 * time.Millisecond)
		io.WriteString(w, "4 stars")
	}))
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 200}}
	ask := func() ([]byte, error) {
		ctx := context.Background()
		if d.timeout > 0 {
			var stop func()
			ctx, stop = context.WithTimeout(ctx, d.timeout)
			defer stop()
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", dep, nil)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		return io.ReadAll(resp.Body)
	}
	if d.breaker {
		cb := gobreaker.NewCircuitBreaker[[]byte](gobreaker.Settings{
			Timeout: time.Second, Interval: 2 * time.Second, BucketPeriod: 200 * time.Millisecond,
			ReadyToTrip: func(c gobreaker.Counts) bool { return c.Requests >= 10 && c.TotalFailures*2 >= c.Requests },
		})
		plain := ask
		ask = func() ([]byte, error) { return cb.Execute(plain) }
	}
	if d.limit > 0 {
		places, inner := make(chan struct{}, d.limit), ask
		ask = func() ([]byte, error) {
			select {
			case places <- struct{}{}:
				defer func() { <-places }()
				return inner()
			default:
				return nil, errors.New("too many calls to the reviews")
			}
		}
	}

	var busy atomic.Int64
	service := listen(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if busy.Add(1) > slots {
			busy.Add(-1)
			http.Error(w, "too busy", 503)
			return
		}
		defer busy.Add(-1)
		time.Sleep(5 * time.Millisecond) // the product itself
		if r.URL.Path == "/page" {
			if _, err := ask(); err != nil {
				w.WriteHeader(http.StatusPartialContent) // the page without its reviews
				return
			}
		}
		io.WriteString(w, "ok")
	}))

	var mu sync.Mutex
	var list []sample
	user := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 400}}
	rng := rand.New(rand.NewPCG(17, 5))
	var wg sync.WaitGroup
	for at := time.Duration(0); at < end; at += time.Duration(rng.ExpFloat64() / (products + reviews) * float64(time.Second)) {
		time.Sleep(time.Until(start.Add(at)))
		s := sample{at: at, page: rng.Float64() < float64(reviews)/(products+reviews), status: 504}
		wg.Go(func() {
			path := "/product"
			if s.page {
				path = "/page"
			}
			if resp, err := user.Get(service + path); err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				s.status = resp.StatusCode
			}
			s.took = time.Since(start) - s.at
			mu.Lock()
			defer mu.Unlock()
			list = append(list, s)
		})
	}
	wg.Wait()
	return list
}

func main() {
	designs := []design{
		{name: "no protection"},
		{name: "timeout 2 s", timeout: 2 * time.Second},
		{name: "timeout 1 s", timeout: time.Second},
		{name: "timeout 0.2 s", timeout: 200 * time.Millisecond},
		{name: "at most 10 calls, no timeout", limit: 10},
		{name: "at most 10 calls, timeout 0.2 s", limit: 10, timeout: 200 * time.Millisecond},
		{name: "... and a breaker", limit: 10, timeout: 200 * time.Millisecond, breaker: true},
	}
	results := make([][]sample, len(designs))
	var wg sync.WaitGroup
	for i, d := range designs { // they only wait, so they can run at the same time
		wg.Go(func() { results[i] = run(d) })
	}
	wg.Wait()

	share := func(list []sample, from, to time.Duration, page bool, status int) (percent, middle float64) {
		var took []time.Duration
		n, hit := 0, 0
		for _, s := range list {
			if s.at >= from && s.at < to && s.page == page {
				n++
				took = append(took, s.took)
				if s.status == status {
					hit++
				}
			}
		}
		slices.Sort(took)
		return 100 * float64(hit) / float64(n), float64(took[len(took)/2]) / 1e6
	}
	fmt.Printf("%d requests/s without reviews, %d/s with. The review service is silent for %v\n\n", products, reviews, repaired-breaks)
	fmt.Printf("%-34s | %-39s | %-20s\n", "", "during the fault", "afterwards")
	fmt.Printf("%-34s | %9s %9s %9s %9s | %9s %10s\n", "", "products", "pages:", "without", "median", "products", "complete")
	fmt.Printf("%-34s | %9s %9s %9s %9s | %9s %10s\n", "", "answered", "failed", "reviews", "of a page", "answered", "pages")
	for i, d := range designs {
		from, to := breaks+2*time.Second, repaired
		ok, _ := share(results[i], from, to, false, 200)
		without, middle := share(results[i], from, to, true, 206)
		complete, _ := share(results[i], from, to, true, 200)
		later, _ := share(results[i], repaired+1500*time.Millisecond, end, false, 200)
		after, _ := share(results[i], repaired+1500*time.Millisecond, end, true, 200)
		fmt.Printf("%-34s | %8.0f%% %8.0f%% %8.0f%% %6.0f ms | %8.0f%% %9.0f%%\n", d.name, ok, 100-without-complete, without, middle, later, after)
	}
}
