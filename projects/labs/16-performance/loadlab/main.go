// Command loadlab tests the same server in different ways. The server answers in 2 ms, and every
// ten seconds it stands still for one second. What do the load tests say about it? Then it tests
// a service with a cache: with one product, with realistic products, and before the cache is warm.
//
//	go run ./16-performance/loadlab                       # about 55 s, no server needed
//	go run ./16-performance/loadlab -serve-stall :18080   # only the server, for other tools
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/labs/16-performance/internal/load"
)

// stall answers in 2 ms, but from second 4 to 5, 14 to 15 and so on, everybody waits.
func stall() http.Handler {
	start := time.Now()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if in := time.Since(start) % (10 * time.Second); in > 4*time.Second && in < 5*time.Second {
			time.Sleep(5*time.Second - in)
		}
		time.Sleep(2 * time.Millisecond)
		fmt.Fprintln(w, "ok")
	})
}

// shop answers from a cache of 10,000 products, or asks a database with 10 connections that needs
// 5 ms for each query: 2,000 queries per second.
func shop() http.Handler {
	const size = 10_000
	var mu sync.Mutex
	cache, ring, next := map[int]bool{}, make([]int, size), 0
	db := make(chan struct{}, 10)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.URL.Query().Get("id"))
		mu.Lock()
		hit := cache[id]
		mu.Unlock()
		if !hit {
			db <- struct{}{}
			time.Sleep(5 * time.Millisecond)
			<-db
			mu.Lock()
			if !cache[id] {
				delete(cache, ring[next])
				cache[id], ring[next] = true, id
				next = (next + 1) % size
			}
			mu.Unlock()
			w.Header().Set("X-Cache", "miss")
		}
		fmt.Fprintln(w, "product", id)
	})
}

func line(name string, v []time.Duration, took time.Duration) {
	fmt.Printf("   %-52s %8.0f/s %9.1f %9.1f %9.1f %9.1f\n", name, float64(len(v))/took.Seconds(), load.Q(v, .5), load.Q(v, .99), load.Q(v, .999), load.Q(v, 1))
}

func head() {
	fmt.Printf("   %-52s %10s %9s %9s %9s %9s\n", "", "requests", "p50 ms", "p99 ms", "p99.9", "max")
}

// corrected adds the requests that a paced client should have sent while it was waiting:
// one after pace, one after twice pace, and so on. This is what HdrHistogram does.
func corrected(v []time.Duration, pace time.Duration) []time.Duration {
	out := slices.Clone(v)
	for _, d := range v {
		for d -= pace; d > 0; d -= pace {
			out = append(out, d)
		}
	}
	return out
}

func main() {
	role := flag.String("serve", "", "internal")
	addr := flag.String("serve-stall", "", "run only the server that stands still, on this address")
	flag.Parse()
	load.CheckPower()
	switch {
	case *addr != "":
		log.Fatal(http.ListenAndServe(*addr, stall()))
	case *role == "stall":
		load.Serve(stall())
		return
	case *role == "shop":
		load.Serve(shop())
		return
	}

	const d = 20 * time.Second
	var wg sync.WaitGroup
	var closed, paced, open *load.Result
	run := func(out **load.Result, f func(do func(int) error) *load.Result) {
		wg.Go(func() {
			s := load.Start(4, "-serve", "stall")
			defer s.Stop()
			_, get := load.Client(2000)
			*out = f(func(int) error { return get(s.URL) })
		})
	}
	const pace = 20 * time.Millisecond // 10 clients × 50 per second
	run(&closed, func(do func(int) error) *load.Result { return load.Closed(10, 0, d, do) })
	run(&paced, func(do func(int) error) *load.Result { return load.Closed(10, pace, d, do) })
	run(&open, func(do func(int) error) *load.Result { return load.Open(500, d, 3, do) })
	wg.Wait()

	fmt.Println("1. A server that answers in 2 ms and stands still for 1 s out of 10. 20 s of load")
	head()
	line("10 clients, as fast as they can", closed.Sent, closed.Took)
	line("10 clients, 50/s each, measured from sending", paced.Sent, paced.Took)
	line("  the same requests, measured from the plan", paced.Intended, paced.Took)
	line("  the first list, corrected afterwards", corrected(paced.Sent, pace), paced.Took)
	line("open, 500/s, new requests don't wait", open.Intended, open.Took)

	// ---- 2. Test data

	fmt.Println("\n2. A cache of 10,000 products in front of a database that manages 2,000 queries/s")
	head()
	type pick func(*rand.Rand, *rand.Zipf) int
	one := func(*rand.Rand, *rand.Zipf) int { return 1 }
	uniform := func(r *rand.Rand, _ *rand.Zipf) int { return r.IntN(1_000_000) }
	// A few products are asked for all the time, and most of them rarely.
	customers := func(_ *rand.Rand, z *rand.Zipf) int { return int(z.Uint64()) }
	plans := []struct {
		name               string
		rate               float64
		id                 pick
		showCold, hopeless bool
	}{
		{"always the same product, 4,000/s", 4000, one, true, false},
		{"like customers, 4,000/s", 4000, customers, true, false},
		{"like customers, 8,000/s", 8000, customers, false, true},
		{"any of a million products, 4,000/s", 4000, uniform, false, true},
	}
	const cold, warm, measured = 2 * time.Second, 5 * time.Second, 8 * time.Second
	out := make([][]func(), len(plans)) // what to print, in order
	for pair := 0; pair < len(plans); pair += 2 {
		for i := pair; i < pair+2; i++ {
			wg.Go(func() {
				p := plans[i]
				s := load.Start(4, "-serve", "shop")
				defer s.Stop()
				client, _ := load.Client(3000)
				rng := rand.New(rand.NewPCG(uint64(i), 5))
				ids := make([]int, int(p.rate*25))
				zipf := rand.NewZipf(rng, 1.15, 5, 999_999)
				for i := range ids {
					ids[i] = p.id(rng, zipf)
				}
				var misses, all atomic.Int64
				get := func(offset int) func(int) error {
					misses.Store(0)
					all.Store(0)
					return func(i int) error {
						resp, err := client.Get(s.URL + "/?id=" + strconv.Itoa(ids[(offset+i)%len(ids)]))
						if err != nil {
							return err
						}
						resp.Body.Close()
						all.Add(1)
						if resp.Header.Get("X-Cache") == "miss" {
							misses.Add(1)
						}
						return nil
					}
				}
				show := func(name string, r *load.Result) {
					hits, took := 100*(1-float64(misses.Load())/float64(all.Load())), r.Took
					out[i] = append(out[i], func() { line(name, r.Intended, took); fmt.Printf("   %52s %9.0f%%\n", "from the cache:", hits) })
				}
				if p.hopeless { // the queue only grows, so there is nothing to wait for
					show(p.name+", 3 s of load", load.Open(p.rate, 3*time.Second, 9, get(0)))
					return
				}
				r := load.Open(p.rate, cold, 8, get(0))
				if p.showCold {
					show(p.name+", the first 2 s", r)
				}
				load.Open(p.rate/2, warm, 8, get(len(ids)/3))
				show(p.name, load.Open(p.rate, measured, 9, get(len(ids)/2)))
			})
		}
		wg.Wait()
	}
	for _, o := range out {
		for _, print := range o {
			print()
		}
	}
}
