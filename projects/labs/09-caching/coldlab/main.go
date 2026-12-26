// Command coldlab simulates what happens when a cache that carries most of the
// load is emptied. It works in virtual time, so it is fast and gives the same
// result on every run.
//
// The model: a database that completes at most `capacity` queries per second.
// It divides its capacity among all queries that are running, so that each one
// becomes slower as more of them run, and it never takes less than 5 ms for one.
//
//	go run ./09-caching/coldlab       # no server needed
package main

import (
	"fmt"
	"math"
	"sync"

	"backend-mastery/labs/09-caching/internal/cachelab"
)

const (
	keys     = 50_000
	capacity = 1_000.0 // database queries per second
	fastest  = 0.005   // seconds for a query that has the database to itself
	timeout  = 1.0     // seconds that a caller waits
	tick     = 0.002
	flushAt  = 5.0 // seconds
	length   = 65.0
	ttl      = 600.0
)

type query struct {
	key     int
	started float64
	left    float64 // work: a query needs 1 unit, the database does `capacity` units per second
	waiting int     // callers that wait for this query
	retries int     // attempts that its caller has left
}

type design struct {
	name     string
	rate     float64 // requests per second
	share    bool    // one query per key, which continues even if its callers have given up
	limit    int     // running queries; more are refused at once (0: no limit)
	retries  int     // attempts after a timeout or refusal
	loadStep func(t float64) float64
}

type second struct{ asked, hits, ok, done int }

func run(d design) []second {
	z, r := cachelab.NewZipf(keys, 0.9), cachelab.Rand(4)
	expires := make([]float64, keys)
	for k := range expires { // a warm cache; entries expire at different times
		expires[k] = r.Float64() * ttl
	}
	running, byKey := []*query{}, map[int]*query{}
	out := make([]second, int(length))
	type retry struct {
		at   float64
		key  int
		left int
	}
	var retries []retry
	request := func(now float64, key, left int, s *second) {
		s.asked++
		if expires[key] > now {
			s.hits++
			s.ok++
			return
		}
		if q := byKey[key]; d.share && q != nil {
			q.waiting++
			return
		}
		if d.limit > 0 && len(running) >= d.limit {
			if left > 0 {
				retries = append(retries, retry{now + 0.1 + 0.4*r.Float64(), key, left - 1})
			}
			return
		}
		q := &query{key: key, started: now, left: 1, waiting: 1, retries: left}
		running = append(running, q)
		byKey[key] = q
	}
	owed := 0.0
	for i := range int(length / tick) {
		now := float64(i) * tick
		s := &out[int(now)]
		if math.Abs(now-flushAt) < tick/2 {
			clear(expires)
		}
		load := d.rate
		if d.loadStep != nil {
			load *= d.loadStep(now)
		}
		for owed += load * tick; owed >= 1; owed-- {
			request(now, z.Next(r), d.retries, s)
		}
		due := retries
		retries = nil
		for _, x := range due {
			if x.at <= now {
				request(now, x.key, x.left, s)
			} else {
				retries = append(retries, x)
			}
		}
		work := min(capacity*tick/float64(max(1, len(running))), tick/fastest)
		keep := running[:0]
		for _, q := range running {
			q.left -= work
			switch {
			case q.left <= 0:
				s.done++
				expires[q.key] = now + ttl*(0.8+0.4*r.Float64())
				if now-q.started <= timeout {
					s.ok += q.waiting
				}
				delete(byKey, q.key)
			case !d.share && now-q.started > timeout:
				// The caller gives up and cancels the query. The work already done
				// is lost, and nothing is written to the cache.
				if q.retries > 0 {
					retries = append(retries, retry{now, q.key, q.retries - 1})
				}
			default:
				keep = append(keep, q)
			}
		}
		running = keep
	}
	return out
}

func main() {
	const rate = 5_000.0
	fmt.Printf("%.0f requests/s for %d keys, database capacity %.0f/s, callers wait %.0f s; the cache is emptied after %.0f s\n\n", rate, keys, capacity, timeout, flushAt)
	designs := []design{
		{name: "A: each miss queries the database; cancelled after 1 s", rate: rate, retries: 1},
		{name: "B: one query per key, which always finishes", rate: rate, share: true},
		{name: "C: at most 50 queries at a time, others refused", rate: rate, limit: 50, retries: 1},
		{name: "D: B and C together", rate: rate, share: true, limit: 50, retries: 1},
		{name: "E: like A, but traffic returns in steps of 10% per 3 s", rate: rate, retries: 1, loadStep: func(t float64) float64 {
			if t < flushAt {
				return 1
			}
			return min(1, 0.1*(1+math.Floor((t-flushAt)/3)))
		}},
	}
	shown := len(designs)
	for _, r := range []float64{800, 1_100, 1_500, 2_500} {
		designs = append(designs, design{name: "A", rate: r, retries: 1})
	}
	results, wg := make([][]second, len(designs)), sync.WaitGroup{}
	for i, d := range designs {
		wg.Go(func() { results[i] = run(d) })
	}
	wg.Wait()
	at := []int{3, 5, 6, 8, 10, 15, 20, 30, 45, 60}
	for i, d := range designs[:shown] {
		fmt.Println(d.name)
		for _, row := range []struct {
			name string
			of   func(second) float64
		}{
			{"hit ratio %", func(s second) float64 { return 100 * float64(s.hits) / float64(max(1, s.asked)) }},
			{"queries completed/s", func(s second) float64 { return float64(s.done) }},
			{"answered/s", func(s second) float64 { return float64(s.ok) }},
		} {
			fmt.Printf("  %-20s", row.name)
			for _, t := range at {
				fmt.Printf("%7.0f", row.of(results[i][t]))
			}
			fmt.Println()
		}
	}
	fmt.Print("  second              ")
	for _, t := range at {
		fmt.Printf("%7d", t)
	}
	fmt.Println("\n\ndesign A at other request rates: before the cache is lost, and one minute after")
	for i, d := range designs {
		if d.name[0] == 'A' {
			before, after := results[i][3], results[i][int(length)-1]
			fmt.Printf("  %5.0f/s: hit ratio %3.0f%% -> %3.0f%%, answered %3.0f%% -> %3.0f%%\n", d.rate, 100*float64(before.hits)/float64(before.asked),
				100*float64(after.hits)/float64(after.asked), 100*float64(before.ok)/d.rate, 100*float64(after.ok)/d.rate)
		}
	}
}
