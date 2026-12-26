// Chaoslab makes six experiments with a small shop: a real HTTP server behind which a cache, a
// database and a review service stand, each of them behind a proxy that can misbehave. Write
// down your prediction for each experiment before you look at the results.
//
//	go run ./17-reliability/chaoslab
package main

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/17-reliability/internal/fault"
)

const (
	rate     = 80  // pages per second
	products = 12  // on a page
	hits     = .95 // of the cache
	calm     = time.Second
	trouble  = 2 * time.Second
	after    = 2 * time.Second
)

func listen(h http.HandlerFunc) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go http.Serve(l, h)
	return l.Addr().String()
}

type shop struct {
	repaired            bool
	cache, db, reviews  *fault.Proxy
	trial               *fault.Proxy // a second way to the cache, for the users in the experiment
	client              *http.Client
	places              chan struct{} // the connections to the database
	extra               chan struct{} // of them, those that may be used when the cache is missing
	url                 string
	asked, fromDatabase atomic.Int64
}

func newShop(repaired bool) *shop {
	s := &shop{repaired: repaired, places: make(chan struct{}, 8), extra: make(chan struct{}, 4)}
	s.client = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 200}}
	cache := listen(func(w http.ResponseWriter, r *http.Request) {
		for range strings.Count(r.URL.Path, "p") { // one letter for each product
			if rand.Float64() > hits {
				http.NotFound(w, r) // at least one of them is missing
				return
			}
		}
		io.WriteString(w, "products")
	})
	s.cache, s.trial = fault.New(cache), fault.New(cache)
	s.db = fault.New(listen(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(10 * time.Millisecond)
		io.WriteString(w, "product")
	}))
	s.reviews = fault.New(listen(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		io.WriteString(w, "4 stars")
	}))
	s.url = "http://" + listen(s.page)
	return s
}

func (s *shop) get(ctx context.Context, p *fault.Proxy, path string, limit time.Duration) error {
	if limit > 0 {
		var stop func()
		ctx, stop = context.WithTimeout(ctx, limit)
		defer stop()
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+p.Addr+"/"+path, nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// query asks the database for some products. The time grows a little with their number.
func (s *shop) query(ctx context.Context, limit time.Duration) error {
	select {
	case s.places <- struct{}{}:
		defer func() { <-s.places }()
	case <-ctx.Done():
		return ctx.Err()
	}
	s.fromDatabase.Add(1)
	return s.get(ctx, s.db, "", limit)
}

func (s *shop) page(w http.ResponseWriter, r *http.Request) {
	s.asked.Add(1)
	reviews := make(chan struct{})
	go func() { // reviews are nice to have, and get 100 ms
		s.get(r.Context(), s.reviews, "", 100*time.Millisecond)
		close(reviews)
	}()
	var err error
	if s.repaired {
		err = s.together(r.Context())
	} else {
		cache := s.cache
		if r.URL.Query().Has("trial") {
			cache = s.trial
		}
		err = s.oneByOne(r.Context(), cache)
	}
	<-reviews
	if err != nil {
		http.Error(w, "sorry", 503)
		return
	}
	io.WriteString(w, "page")
}

// oneByOne is the first version: 12 products, 12 questions to the cache.
func (s *shop) oneByOne(ctx context.Context, cache *fault.Proxy) error {
	for range products {
		if s.get(ctx, cache, "p", 0) == nil {
			continue
		}
		if err := s.query(ctx, 0); err != nil {
			return err
		}
	}
	return nil
}

// together is the repaired version: one question for all products, with a timeout, and one query
// for everything that's missing. Without the cache, only some of the pages may use the database.
func (s *shop) together(ctx context.Context) error {
	ctx, stop := context.WithTimeout(ctx, 400*time.Millisecond)
	defer stop()
	if s.get(ctx, s.cache, strings.Repeat("p", products), 60*time.Millisecond) == nil {
		return nil
	}
	select {
	case s.extra <- struct{}{}:
		defer func() { <-s.extra }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.query(ctx, 200*time.Millisecond)
}

type experiment struct {
	name  string
	where func(*shop) *fault.Proxy
	fault fault.Fault
}

// limited lets the cache fall silent for a share of the users only. If stop isn't 0, the
// experiment ends by itself as soon as so many of their pages have taken more than 300 ms.
func limited(share float64, stop int64, planned time.Duration) (broken int64, took time.Duration) {
	s := newShop(false)
	user := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 400}}
	var wg sync.WaitGroup
	var bad atomic.Int64
	rng := rand.New(rand.NewPCG(17, 11))
	start := time.Now()
	s.trial.Set(fault.Fault{Silent: true})
	for at := time.Duration(0); at < planned+time.Second; at += time.Duration(rng.ExpFloat64() / rate * float64(time.Second)) {
		time.Sleep(time.Until(start.Add(at)))
		if took == 0 && (at >= planned || stop > 0 && bad.Load() >= stop) {
			took = at
			s.trial.Set(fault.Fault{})
		}
		url := s.url
		if rng.Float64() < share {
			url += "?trial"
		}
		wg.Go(func() {
			late := time.AfterFunc(300*time.Millisecond, func() { bad.Add(1) })
			resp, err := user.Get(url)
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			if late.Stop() && (err != nil || resp.StatusCode != 200) {
				bad.Add(1)
			}
		})
	}
	wg.Wait()
	return bad.Load(), took
}

type outcome struct {
	before, during, later float64 // share of the pages that were complete within 300 ms
	middle                time.Duration
}

func (e experiment) run(repaired bool) outcome {
	s := newShop(repaired)
	user := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 200}}
	type sample struct {
		at, took time.Duration
		ok       bool
	}
	var mu sync.Mutex
	var list []sample
	var wg sync.WaitGroup
	rng := rand.New(rand.NewPCG(17, 10))
	start := time.Now()
	time.AfterFunc(calm, func() { e.where(s).Set(e.fault) })
	time.AfterFunc(calm+trouble, func() { e.where(s).Set(fault.Fault{}) })
	for at := time.Duration(0); at < calm+trouble+after; at += time.Duration(rng.ExpFloat64() / rate * float64(time.Second)) {
		time.Sleep(time.Until(start.Add(at)))
		wg.Go(func() {
			resp, err := user.Get(s.url)
			ok := err == nil && resp.StatusCode == 200
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			took := time.Since(start) - at
			mu.Lock()
			defer mu.Unlock()
			list = append(list, sample{at, took, ok && took < 300*time.Millisecond})
		})
	}
	wg.Wait()
	var o outcome
	part := func(from, to time.Duration) (float64, time.Duration) {
		n, good := 0, 0
		var took []time.Duration
		for _, x := range list {
			if x.at >= from && x.at < to {
				n++
				took = append(took, x.took)
				if x.ok {
					good++
				}
			}
		}
		slices.Sort(took)
		return 100 * float64(good) / float64(n), took[len(took)/2]
	}
	o.before, _ = part(200*time.Millisecond, calm-300*time.Millisecond)
	o.during, o.middle = part(calm, calm+trouble)
	o.later, _ = part(calm+trouble+time.Second, calm+trouble+after)
	return o
}

func main() {
	cache := func(s *shop) *fault.Proxy { return s.cache }
	db := func(s *shop) *fault.Proxy { return s.db }
	reviews := func(s *shop) *fault.Proxy { return s.reviews }
	list := []experiment{
		{"the review service refuses connections", reviews, fault.Fault{Refuse: true}},
		{"the review service is silent", reviews, fault.Fault{Silent: true}},
		{"the cache needs 30 ms more", cache, fault.Fault{Delay: 30 * time.Millisecond}},
		{"the cache refuses connections", cache, fault.Fault{Refuse: true}},
		{"the cache is silent", cache, fault.Fault{Silent: true}},
		{"the database is silent", db, fault.Fault{Silent: true}},
	}
	fmt.Printf("%d pages/s. Normal means: at least 99%% of the pages are complete within 300 ms.\nEach fault lasts for %v\n", rate, trouble)
	for _, repaired := range []bool{false, true} {
		results := make([]outcome, len(list))
		var wg sync.WaitGroup
		for i, e := range list { // hardly any CPU is needed, so they can run at the same time
			wg.Go(func() { results[i] = e.run(repaired) })
		}
		wg.Wait()
		name := "The shop as it was built"
		if repaired {
			name = "The repaired shop"
		}
		fmt.Printf("\n%-42s %10s %10s %12s %18s\n", name, "before", "during", "median", "1 s after the end")
		for i, e := range list {
			o := results[i]
			fmt.Printf("   %-39s %9.0f%% %9.0f%% %9.0f ms %17.0f%%\n", e.name, o.before, o.during, float64(o.middle)/1e6, o.later)
		}
	}
	fmt.Println("\nThe same question, asked with less risk: the cache is silent for 5 s, first version of the shop")
	for _, v := range []struct {
		name  string
		share float64
		stop  int64
	}{{"all users", 1, 0}, {"5% of the users", .05, 0}, {"5% of the users, stops after 3 broken pages", .05, 3}} {
		broken, took := limited(v.share, v.stop, 5*time.Second)
		fmt.Printf("   %-46s %4d broken pages, over after %.1f s\n", v.name, broken, took.Seconds())
	}
}
