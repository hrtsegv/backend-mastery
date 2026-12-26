// SPOILER for the checkpoint of Module 16 (Part B). Solve it first.
//
// Command rulelab runs the incident of the checkpoint: a service that calculates quotes. Nothing
// is deployed, but one customer imports 20,000 discount rules. Then it tries four repairs, and the
// load test that had found nothing.
//
//	go run ./16-performance/rulelab      # about 55 s, no server needed
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"runtime/metrics"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"time"

	"backend-mastery/labs/16-performance/internal/load"
)

const (
	others   = 150.0 // quotes per second for all the other customers
	big      = 2.5   // for the one with the many rules
	fewRules = 30
	cart     = 280 // lines in the cart of the large customer. The others have 5
	query    = 8 * time.Millisecond
)

type rule struct {
	prefix  string
	percent int
}

type service struct {
	rules   map[string][]rule
	index   map[string]map[string]int
	indexed bool
	lowered bool
	limit   chan struct{}

	mu   sync.Mutex
	db   []time.Duration
	base *metrics.Float64Histogram
}

// best is the code of the service: for each line of the cart, look at each rule.
func best(rules []rule, sku string) int {
	p := 0
	for _, r := range rules {
		if strings.HasPrefix(strings.ToLower(sku), strings.ToLower(r.prefix)) {
			p = max(p, r.percent)
		}
	}
	return p
}

// bestLowered is the same loop, but the letters were changed once, when the rules were loaded.
func bestLowered(rules []rule, sku string) int {
	p := 0
	sku = strings.ToLower(sku)
	for _, r := range rules {
		if strings.HasPrefix(sku, r.prefix) {
			p = max(p, r.percent)
		}
	}
	return p
}

// bestIndexed asks once for each prefix that the SKU can have.
func bestIndexed(index map[string]int, sku string) int {
	p, s := 0, strings.ToLower(sku)
	for n := range len(s) + 1 {
		p = max(p, index[s[:n]])
	}
	return p
}

func (s *service) quote(w http.ResponseWriter, r *http.Request) {
	customer := r.URL.Query().Get("customer")
	began := time.Now()
	time.Sleep(query) // the database needs 8 ms, always
	took := time.Since(began)
	s.mu.Lock()
	s.db = append(s.db, took)
	s.mu.Unlock()

	load.Burn(1500 * time.Microsecond) // everything else: JSON, prices, taxes
	lines := 5
	if customer == "nordwind" {
		lines = cart
	}
	if s.limit != nil && len(s.rules[customer]) > 500 {
		s.limit <- struct{}{}
		defer func() { <-s.limit }()
	}
	total := 0
	pprof.Do(r.Context(), pprof.Labels("customer", customer), func(context.Context) {
		for i := range lines {
			sku := "SKU-" + strconv.Itoa(100_000+i*37)
			switch {
			case s.indexed:
				total += bestIndexed(s.index[customer], sku)
			case s.lowered:
				total += bestLowered(s.rules[customer], sku)
			default:
				total += best(s.rules[customer], sku)
			}
		}
	})
	fmt.Fprintln(w, total)
}

func (s *service) state(w http.ResponseWriter, r *http.Request) {
	m := []metrics.Sample{{Name: "/sched/latencies:seconds"}, {Name: "/cpu/classes/gc/total:cpu-seconds"}, {Name: "/cpu/classes/user:cpu-seconds"}}
	metrics.Read(m)
	now := m[0].Value.Float64Histogram()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base == nil || r.URL.Query().Has("reset") {
		s.base, s.db = now, nil
		return
	}
	var total, sum uint64
	for i := range now.Counts {
		total += now.Counts[i] - s.base.Counts[i]
	}
	wait := 0.0
	for i := range now.Counts {
		if sum += now.Counts[i] - s.base.Counts[i]; float64(sum) >= .99*float64(total) {
			wait = 1000 * min(now.Buckets[i+1], math.MaxFloat64)
			break
		}
	}
	fmt.Fprint(w, load.Q(s.db, .5), " ", load.Q(s.db, .99), " ", wait, " ", 100*m[1].Value.Float64()/(m[1].Value.Float64()+m[2].Value.Float64()))
}

func serve(rules int, indexed, lowered bool, limit int) {
	load.Calibrate()
	s := &service{rules: map[string][]rule{}, index: map[string]map[string]int{}, indexed: indexed, lowered: lowered}
	if limit > 0 {
		s.limit = make(chan struct{}, limit)
	}
	rng := rand.New(rand.NewPCG(4, 4))
	add := func(customer string, n int) {
		s.index[customer] = map[string]int{}
		for range n {
			r := rule{"Sku-" + strconv.Itoa(rng.IntN(1_000_000)), 1 + rng.IntN(30)}
			k := strings.ToLower(r.prefix)
			if lowered {
				r.prefix = k
			}
			s.rules[customer] = append(s.rules[customer], r)
			s.index[customer][k] = max(s.index[customer][k], r.percent)
		}
	}
	for c := range 300 {
		add("c"+strconv.Itoa(c), fewRules)
	}
	add("nordwind", rules)
	mux := http.NewServeMux()
	mux.HandleFunc("/quote", s.quote)
	mux.HandleFunc("/state", s.state)
	mux.HandleFunc("/profile", func(w http.ResponseWriter, r *http.Request) {
		if err := pprof.StartCPUProfile(w); err != nil {
			log.Print(err)
			return
		}
		time.Sleep(5 * time.Second)
		pprof.StopCPUProfile()
	})
	load.Serve(mux)
}

type outcome struct {
	all, rest, nordwind           *load.Result
	dbP50, dbP99, wait, gc, busy  float64
	cores                         int
	allP50, allP99, restP99, nP50 float64
}

func incident(cores, rules int, d time.Duration, args ...string) outcome {
	s := load.Start(cores, append([]string{"-serve", "-rules", strconv.Itoa(rules)}, args...)...)
	defer s.Stop()
	_, get := load.Client(500)
	run := func(d time.Duration, seed uint64) (rest, nord *load.Result) {
		var wg sync.WaitGroup
		wg.Go(func() {
			rest = load.Open(others, d, seed, func(i int) error { return get(s.URL + "/quote?customer=c" + strconv.Itoa(i%300)) })
		})
		wg.Go(func() {
			nord = load.Open(big, d, seed+50, func(int) error { return get(s.URL + "/quote?customer=nordwind") })
		})
		wg.Wait()
		return
	}
	run(2*time.Second, 1)
	get(s.URL + "/state?reset")
	cpu, began := s.CPU(), time.Now()
	o := outcome{cores: cores}
	o.rest, o.nordwind = run(d, 21)
	o.busy = 100 * (s.CPU() - cpu).Seconds() / time.Since(began).Seconds() / float64(cores)
	resp, err := http.Get(s.URL + "/state")
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()
	fmt.Fscan(resp.Body, &o.dbP50, &o.dbP99, &o.wait, &o.gc)
	all := append(append([]time.Duration{}, o.rest.Intended...), o.nordwind.Intended...)
	o.allP50, o.allP99, o.restP99, o.nP50 = load.Q(all, .5), load.Q(all, .99), load.Q(o.rest.Intended, .99), load.Q(o.nordwind.Intended, .5)
	return o
}

func main() {
	server := flag.Bool("serve", false, "internal, or for a look with other tools")
	rules := flag.Int("rules", 20_000, "rules of the large customer")
	indexed := flag.Bool("indexed", false, "use the index")
	lowered := flag.Bool("lowered", false, "prepare the letters once")
	limit := flag.Int("limit", 0, "large calculations at the same time")
	flag.Parse()
	load.CheckPower()
	if *server {
		serve(*rules, *indexed, *lowered, *limit)
		return
	}

	const d = 12 * time.Second
	cases := []struct {
		name  string
		cores int
		rules int
		args  []string
	}{
		{"before the import", 4, fewRules, nil},
		{"the incident", 4, 20_000, nil},
		{"one large calculation at a time", 4, 20_000, []string{"-limit", "1"}},
		{"small letters prepared once", 4, 20_000, []string{"-lowered"}},
		{"an index instead of a loop", 4, 20_000, []string{"-indexed"}},
		{"8 cores instead of 4", 8, 20_000, nil},
	}
	out := make([]outcome, len(cases))
	for i := 0; i < len(cases); i += 2 {
		var wg sync.WaitGroup
		for j := i; j < min(i+2, len(cases)); j++ {
			wg.Go(func() { out[j] = incident(cases[j].cores, cases[j].rules, d, cases[j].args...) })
		}
		wg.Wait()
	}
	fmt.Printf("%.0f quotes/s, and %.1f/s for the customer with the many rules (%.1f%% of the requests)\n\n", others, big, 100*big/(big+others))
	fmt.Printf("%-34s | %9s %9s | %11s %11s | %6s | %-19s | %10s | %5s\n", "", "p50", "p99", "others p99", "Nordwind p50", "CPU", "database p50, p99", "p99 wait", "GC")
	for i, c := range cases {
		o := out[i]
		fmt.Printf("%-34s | %6.0f ms %6.0f ms | %8.0f ms %9.0f ms | %5.0f%% | %6.1f ms %6.1f ms | %7.1f ms | %4.1f%%\n", c.name, o.allP50, o.allP99, o.restP99, o.nP50, o.busy, o.dbP50, o.dbP99, o.wait, o.gc)
	}

	// The load test of the team: 20 users in a loop, and always the same small customer.
	s := load.Start(4, "-serve")
	defer s.Stop()
	_, get := load.Client(100)
	r := load.Closed(20, 0, 5*time.Second, func(int) error { return get(s.URL + "/quote?customer=c7") })
	fmt.Printf("\nThe load test, during the incident's configuration: 20 users in a loop, customer c7:\n   %.0f requests/s, p50 %.0f ms, p99 %.0f ms\n", float64(len(r.Sent))/r.Took.Seconds(), load.Q(r.Sent, .5), load.Q(r.Sent, .99))
}
