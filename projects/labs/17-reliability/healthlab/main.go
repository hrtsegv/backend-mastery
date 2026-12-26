// Healthlab is a load balancer with eight instances and one database, ten times as fast as in
// real life: a check every 100 ms instead of every second. Two faults: the database is away for
// three seconds, and one instance loses its own connection to it. Which health check copes
// with both?
//
//	go run ./17-reliability/healthlab
package main

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const (
	instances = 8
	rate      = 400 // requests per second
	writes    = .3  // of them need the database. The others are answered from memory
	every     = 100 * time.Millisecond
	fails     = 3                      // in a row, and an instance is out
	passes    = 2                      // in a row, and it's back
	restart   = 300 * time.Millisecond // a start of the program
	backoff   = time.Second            // before the second start. Then twice as long each time
	breaks    = 2 * time.Second
	repaired  = 5 * time.Second
	end       = 11 * time.Second
)

type design struct {
	name      string
	ready     bool    // the readiness check asks the database
	live      bool    // the liveness check does
	allOrNone bool    // if no instance is ready, the balancer uses all of them
	most      float64 // the share of instances that may be out at the same time, 0 is all
}

type sample struct {
	at    time.Duration
	write bool
	ok    bool
}

type world struct {
	design
	start  time.Time
	shared bool // the fault hits the database, and not only instance 0
}

// broken says whether an instance reaches the database at the moment.
func (w *world) broken(i int) bool {
	t := time.Since(w.start)
	if w.shared {
		return t > breaks && t < repaired
	}
	return i == 0 && t > breaks
}

type instance struct {
	url      string
	up       atomic.Bool
	out      bool // the balancer doesn't use it. Protected by the lock of the balancer
	restarts int
}

func (w *world) launch(i int) *instance {
	x := &instance{}
	x.up.Store(true)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	answer := func(needs bool) http.HandlerFunc {
		return func(rw http.ResponseWriter, r *http.Request) {
			if !x.up.Load() || needs && w.broken(i) {
				http.Error(rw, "no", 503)
				return
			}
			io.WriteString(rw, "ok")
		}
	}
	mux.Handle("/read", answer(false))
	mux.Handle("/write", answer(true))
	mux.Handle("/ready", answer(w.ready))
	mux.Handle("/live", answer(w.live))
	go http.Serve(l, mux)
	x.url = "http://" + l.Addr().String()
	return x
}

func (w *world) run() (list []sample, restarts, least int) {
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 100}}
	ask := func(url string) bool {
		ctx, stop := context.WithTimeout(context.Background(), every)
		defer stop()
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode == 200
	}
	w.start = time.Now()
	var mu sync.Mutex // for out, restarts and the results
	fleet := make([]*instance, instances)
	for i := range fleet {
		fleet[i] = w.launch(i)
	}
	least = instances
	over, stop := context.WithTimeout(context.Background(), end)
	defer stop()
	for i, x := range fleet {
		// The balancer's check.
		go func() {
			time.Sleep(every * time.Duration(i) / instances)
			bad, good := 0, 0
			for over.Err() == nil {
				if ask(x.url + "/ready") {
					bad, good = 0, good+1
				} else {
					bad, good = bad+1, 0
				}
				mu.Lock()
				in := 0
				for _, y := range fleet {
					if !y.out {
						in++
					}
				}
				if bad >= fails && !x.out && (w.most == 0 || float64(instances-in+1) <= w.most*instances) {
					x.out = true
					in--
				} else if good >= passes {
					x.out = false
				}
				least = min(least, in)
				mu.Unlock()
				time.Sleep(every)
			}
		}()
		// The orchestrator's check. It restarts the instance, and a start needs the database.
		go func() {
			bad := 0
			for over.Err() == nil {
				if ask(x.url + "/live") {
					bad = 0
				} else {
					bad++
				}
				if bad >= fails {
					x.up.Store(false)
					mu.Lock()
					x.restarts++
					mu.Unlock()
					time.Sleep(restart + time.Duration(rand.Int64N(int64(restart))))
					for wait := backoff; w.broken(i) && over.Err() == nil; wait *= 2 {
						time.Sleep(wait + restart) // the program ended with an error, and is started again
					}
					x.up.Store(true)
					bad = 0
				}
				time.Sleep(every)
			}
		}()
	}

	rng := rand.New(rand.NewPCG(17, 7))
	var wg sync.WaitGroup
	for at := time.Duration(0); at < end; at += time.Duration(rng.ExpFloat64() / rate * float64(time.Second)) {
		time.Sleep(time.Until(w.start.Add(at)))
		s := sample{at: at, write: rng.Float64() < writes}
		mu.Lock()
		var use []*instance
		for _, x := range fleet {
			if !x.out {
				use = append(use, x)
			}
		}
		if len(use) == 0 && w.allOrNone {
			use = fleet
		}
		mu.Unlock()
		wg.Go(func() {
			if len(use) > 0 {
				path := "/read"
				if s.write {
					path = "/write"
				}
				s.ok = ask(use[rand.IntN(len(use))].url + path)
			}
			mu.Lock()
			defer mu.Unlock()
			list = append(list, s)
		})
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	for _, x := range fleet {
		restarts += x.restarts
	}
	return list, restarts, least
}

func main() {
	designs := []design{
		{name: "asks nobody"},
		{name: "readiness asks the database", ready: true},
		{name: "... if none is ready, use all", ready: true, allOrNone: true},
		{name: "... at most a quarter may be out", ready: true, most: .25},
		{name: "liveness asks the database", live: true},
	}
	type result struct {
		list            []sample
		restarts, least int
	}
	results := make([][2]result, len(designs))
	var wg sync.WaitGroup
	for i, d := range designs {
		for j, shared := range []bool{true, false} {
			wg.Go(func() {
				w := &world{design: d, shared: shared}
				r := &results[i][j]
				r.list, r.restarts, r.least = w.run()
			})
		}
	}
	wg.Wait()
	ok := func(list []sample, from, to time.Duration, write bool) float64 {
		n, good := 0, 0
		for _, s := range list {
			if s.at >= from && s.at < to && s.write == write {
				n++
				if s.ok {
					good++
				}
			}
		}
		return 100 * float64(good) / float64(n)
	}
	// The end of the outage: the last tenth of a second in which more than 5% fail.
	back := func(list []sample) time.Duration {
		bad, n := map[int]int{}, map[int]int{}
		for _, s := range list {
			k := int(s.at / (100 * time.Millisecond))
			n[k]++
			if !s.ok {
				bad[k]++
			}
		}
		last := 0
		for k := range n {
			if float64(bad[k]) > .05*float64(n[k]) {
				last = max(last, k+1)
			}
		}
		return max(0, time.Duration(last)*100*time.Millisecond-repaired)
	}

	fmt.Printf("%d instances, %d requests/s. 70%% are reads from memory, 30%% need the database\n\n", instances, rate)
	fmt.Println("1. The database is away for 3 s, for everybody")
	fmt.Printf("   %-34s %10s %10s %14s %10s %18s\n", "the health check ...", "reads ok", "writes ok", "instances left", "restarts", "normal again after")
	for i, d := range designs {
		r := results[i][0]
		fmt.Printf("   %-34s %9.0f%% %9.0f%% %14d %10d %16.1f s\n", d.name, ok(r.list, breaks+500*time.Millisecond, repaired, false), ok(r.list, breaks+500*time.Millisecond, repaired, true), r.least, r.restarts, back(r.list).Seconds())
	}
	fmt.Println("\n2. One of the eight instances loses its connection to the database, and it doesn't come back")
	fmt.Printf("   %-34s %10s %10s %14s %10s\n", "the health check ...", "reads ok", "writes ok", "instances left", "restarts")
	for i, d := range designs {
		r := results[i][1]
		fmt.Printf("   %-34s %9.1f%% %9.1f%% %14d %10d\n", d.name, ok(r.list, breaks+time.Second, end, false), ok(r.list, breaks+time.Second, end, true), r.least, r.restarts)
	}
}
