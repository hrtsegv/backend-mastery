// reslab: retries, backoff, jitter, budgets, breakers and hedging against one
// dependency with a real capacity limit and an injected partial failure.
//
//	go run ./06-go-production/reslab
//
// Every strategy faces the identical fault at the identical arrival rate, and is
// judged on four numbers, not one: what the caller got, the tail latency, the
// load the strategy put on an already-failing dependency, and how long recovery
// took after the fault cleared.
package main

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// ------------------------------------------------------------- the dependency

const (
	depConcurrency = 8
	depServiceTime = 10 * time.Millisecond // capacity = 8/10ms = 800 rps
	depTailPct     = 5                     // percent of calls that take depTailTime
	depTailTime    = 100 * time.Millisecond
	depQueueDepth  = 2048 // ~2.5s of work: deep enough for a backlog to outlive the fault
)

type dep struct {
	slots   chan struct{}
	waiting atomic.Int64

	failing atomic.Bool // during the fault window
	failPct int

	received atomic.Int64
	ok       atomic.Int64
	failed   atomic.Int64 // injected failures
	shed     atomic.Int64 // capacity rejections
}

func newDep(failPct int) *dep {
	return &dep{slots: make(chan struct{}, depConcurrency), failPct: failPct}
}

type result int

const (
	resOK      result = iota
	resFail           // the dependency returned an error (retryable)
	resShed           // the dependency rejected for capacity (retryable)
	resTimeout        // we gave up waiting
)

func (d *dep) call(ctx context.Context) result {
	d.received.Add(1)

	if d.waiting.Add(1) > depQueueDepth {
		d.waiting.Add(-1)
		d.shed.Add(1)
		return resShed
	}
	select {
	case d.slots <- struct{}{}:
		d.waiting.Add(-1)
	case <-ctx.Done():
		d.waiting.Add(-1)
		return resTimeout
	}
	defer func() { <-d.slots }()

	// The failure is injected after the slot is taken: a failing dependency
	// still spends capacity on the requests it fails, which is what makes
	// retries dangerous.
	service := depServiceTime
	if rand.IntN(100) < depTailPct {
		service = depTailTime // the tail every real dependency has
	}
	select {
	case <-time.After(service):
	case <-ctx.Done():
		return resTimeout
	}
	if d.failing.Load() && rand.IntN(100) < d.failPct {
		d.failed.Add(1)
		return resFail
	}
	d.ok.Add(1)
	return resOK
}

// ---------------------------------------------------------------- strategies

type strategy struct {
	name     string
	attempts int
	backoff  func(attempt int) time.Duration
	budget   float64 // max retries as a fraction of attempts; 0 = unlimited
	breaker  bool
	hedgeAt  time.Duration // >0 sends a second attempt after this delay
}

func fixed(d time.Duration) func(int) time.Duration {
	return func(int) time.Duration { return d }
}

func exponential(base time.Duration) func(int) time.Duration {
	return func(a int) time.Duration { return base * time.Duration(math.Pow(2, float64(a-1))) }
}

func exponentialJitter(base time.Duration) func(int) time.Duration {
	return func(a int) time.Duration {
		max := float64(base) * math.Pow(2, float64(a-1))
		return time.Duration(rand.Float64() * max) // full jitter
	}
}

// budgetLimiter caps retries as a fraction of total attempts over the run.
type budgetLimiter struct {
	ratio    float64
	mu       sync.Mutex
	attempts int64
	retries  int64
	denied   atomic.Int64
}

func (b *budgetLimiter) attempt() {
	b.mu.Lock()
	b.attempts++
	b.mu.Unlock()
}

func (b *budgetLimiter) allow() bool {
	if b.ratio <= 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if float64(b.retries+1) > b.ratio*float64(b.attempts) {
		b.denied.Add(1)
		return false
	}
	b.retries++
	return true
}

// breaker is a three-state circuit breaker: closed, open, half-open.
// breaker trips on the failure RATE over a rolling window of outcomes, not on
// consecutive failures: a dependency failing 80% of calls rarely produces a long
// consecutive run, so a consecutive-failure breaker never opens.
type breaker struct {
	mu          sync.Mutex
	window      []bool // true = failure
	size        int
	rate        float64
	state       string // "closed", "open", "half-open"
	openedAt    time.Time
	cooldown    time.Duration
	rejected    atomic.Int64
	rejectedOK  atomic.Int64 // rejected while the dependency was healthy
	transitions atomic.Int64
}

func newBreaker() *breaker {
	return &breaker{state: "closed", size: 50, rate: 0.5, cooldown: 300 * time.Millisecond}
}

func (b *breaker) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == "open" {
		if time.Since(b.openedAt) > b.cooldown {
			b.state = "half-open"
			b.transitions.Add(1)
			return true // one probe
		}
		b.rejected.Add(1)
		return false
	}
	return true
}

func (b *breaker) record(ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.state == "half-open" {
		// The probe decides: success closes, failure re-opens immediately.
		if ok {
			b.state = "closed"
			b.window = b.window[:0]
		} else {
			b.state = "open"
			b.openedAt = time.Now()
		}
		b.transitions.Add(1)
		return
	}

	b.window = append(b.window, !ok)
	if len(b.window) > b.size {
		b.window = b.window[len(b.window)-b.size:]
	}
	if len(b.window) < b.size {
		return
	}
	failures := 0
	for _, f := range b.window {
		if f {
			failures++
		}
	}
	if float64(failures)/float64(len(b.window)) >= b.rate {
		b.state = "open"
		b.openedAt = time.Now()
		b.window = b.window[:0]
		b.transitions.Add(1)
	}
}

// ------------------------------------------------------------------ the client

type run struct {
	sent      atomic.Int64
	succeeded atomic.Int64
	failed    atomic.Int64
	retries   atomic.Int64

	mu        sync.Mutex
	latencies []time.Duration
	perSecond map[int]*[2]int64 // second -> {ok, total}
}

func (r *run) record(sec int, lat time.Duration, ok bool) {
	r.mu.Lock()
	r.latencies = append(r.latencies, lat)
	b, found := r.perSecond[sec]
	if !found {
		b = &[2]int64{}
		r.perSecond[sec] = b
	}
	b[1]++
	if ok {
		b[0]++
	}
	r.mu.Unlock()
}

func (r *run) pct(p float64) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.latencies) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), r.latencies...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[int(p*float64(len(s)-1))]
}

const callerBudget = 400 * time.Millisecond

// doCall applies one strategy to one logical request.
func doCall(ctx context.Context, d *dep, s strategy, bud *budgetLimiter, br *breaker, r *run) bool {
	attempts := s.attempts
	if attempts < 1 {
		attempts = 1
	}
	for attempt := 1; ; attempt++ {
		if br != nil && !br.allow() {
			if !d.failing.Load() {
				br.rejectedOK.Add(1)
			}
			return false // the breaker rejects without calling
		}
		bud.attempt()

		var res result
		if s.hedgeAt > 0 {
			res = hedged(ctx, d, s.hedgeAt, r)
		} else {
			res = d.call(ctx)
		}
		if br != nil {
			br.record(res == resOK)
		}
		if res == resOK {
			return true
		}
		retryable := res == resFail || res == resShed
		if attempt >= attempts || !retryable || ctx.Err() != nil || !bud.allow() {
			return false
		}
		wait := s.backoff(attempt)
		t := time.NewTimer(wait)
		select {
		case <-t.C:
			r.retries.Add(1)
		case <-ctx.Done():
			t.Stop()
			return false
		}
	}
}

// hedged sends a second attempt if the first has not answered within delay, and
// takes whichever answers first.
func hedged(ctx context.Context, d *dep, delay time.Duration, r *run) result {
	hctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make(chan result, 2)
	go func() { out <- d.call(hctx) }()

	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case res := <-out:
		return res
	case <-t.C:
		r.retries.Add(1) // a hedge is extra load, counted as such
		go func() { out <- d.call(hctx) }()
	case <-ctx.Done():
		return resTimeout
	}
	select {
	case res := <-out:
		return res
	case <-ctx.Done():
		return resTimeout
	}
}

// hedgingTradeoff measures hedging where it belongs: no fault, plenty of
// headroom, and a dependency with a latency tail. The question is what each
// hedge delay buys at the tail and what it costs in load.
//
// p99.9 needs a large sample: one 3s trial at 150 rps has 450 requests, so its
// p99.9 is the second-slowest request and moves by chance. Independent
// dependencies run side by side and their latencies are pooled.
func hedgingTradeoff() {
	fmt.Println()
	const rate, dur, replicas = 150, 25 * time.Second, 10
	fmt.Printf("hedging against a healthy dependency with a 5%% tail at 100ms, %d rps;\n", rate)
	fmt.Printf("%d independent %s runs pooled per row:\n", replicas, dur)
	fmt.Printf("  %-18s %8s %8s %9s %9s\n", "hedge delay", "p50", "p99", "p99.9", "dep load")

	delays := []time.Duration{0, 80 * time.Millisecond, 25 * time.Millisecond, 11 * time.Millisecond}
	runs := make([]*run, len(delays))
	received := make([]atomic.Int64, len(delays))
	var wg sync.WaitGroup
	for i, delay := range delays {
		runs[i] = &run{perSecond: map[int]*[2]int64{}}
		for range replicas {
			wg.Go(func() {
				received[i].Add(hedgeRun(runs[i], delay, rate, dur))
			})
		}
	}
	wg.Wait()

	for i, delay := range delays {
		r, label := runs[i], "none"
		if delay > 0 {
			label = delay.String()
		}
		fmt.Printf("  %-18s %8s %8s %9s %8.2fx\n", label,
			r.pct(0.5).Round(time.Millisecond), r.pct(0.99).Round(time.Millisecond),
			r.pct(0.999).Round(time.Millisecond), float64(received[i].Load())/float64(r.sent.Load()))
	}
	fmt.Println("  A hedge just above the tail costs ~5% extra load and removes most of the tail.")
	fmt.Println("  Hedging closer to the median triggers on more requests and improves p99 further.")
	fmt.Println("  p99.9 does not move: both copies are slow for 5% x 5% = 0.25% of requests,")
	fmt.Println("  which is more than 0.1%, so a single hedge cannot reach that percentile.")
}

// hedgeRun drives one dependency at a fixed rate, records into r, and returns
// how many calls the dependency received.
func hedgeRun(r *run, delay time.Duration, rate int, dur time.Duration) int64 {
	d, bud := newDep(0), &budgetLimiter{}
	tick := time.NewTicker(time.Second / time.Duration(rate))
	defer tick.Stop()
	var wg sync.WaitGroup
	for start := time.Now(); time.Since(start) < dur; {
		<-tick.C
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), callerBudget)
			defer cancel()
			t0 := time.Now()
			ok := doCall(ctx, d, strategy{attempts: 1, backoff: fixed(0), hedgeAt: delay}, bud, nil, r)
			r.sent.Add(1)
			r.record(0, time.Since(t0), ok)
		})
	}
	wg.Wait()
	return d.received.Load()
}

// ------------------------------------------------------------------- the trial

const (
	// Mean service time is 0.95*10ms + 0.05*100ms = 14.5ms, so real capacity is
	// 8/14.5ms = 552 rps. 400 rps is 72% utilization: healthy, with enough
	// headroom that retries are what pushes it over.
	arrivalRate = 400
	duration    = 8 * time.Second
	faultStart  = 2 * time.Second
	faultEnd    = 4 * time.Second
	faultPct    = 80
)

func trial(s strategy) (*run, *dep, *budgetLimiter, *breaker) {
	d := newDep(faultPct)
	r := &run{perSecond: map[int]*[2]int64{}}
	bud := &budgetLimiter{ratio: s.budget}
	var br *breaker
	if s.breaker {
		br = newBreaker()
	}

	time.AfterFunc(faultStart, func() { d.failing.Store(true) })
	time.AfterFunc(faultEnd, func() { d.failing.Store(false) })

	start := time.Now()
	tick := time.NewTicker(time.Second / arrivalRate)
	defer tick.Stop()
	var wg sync.WaitGroup
	for time.Since(start) < duration {
		<-tick.C
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), callerBudget)
			defer cancel()
			t0 := time.Now()
			sec := int(time.Since(start).Seconds())
			ok := doCall(ctx, d, s, bud, br, r)
			r.sent.Add(1)
			if ok {
				r.succeeded.Add(1)
			} else {
				r.failed.Add(1)
			}
			r.record(sec, time.Since(t0), ok)
		}()
	}
	wg.Wait()
	return r, d, bud, br
}

func main() {
	meanService := time.Duration((100-depTailPct)*int(depServiceTime)+depTailPct*int(depTailTime)) / 100
	capacity := int(float64(depConcurrency) / meanService.Seconds())
	fmt.Printf("reslab: %d rps for %s against a dependency whose mean service time is %s,\n",
		arrivalRate, duration, meanService)
	fmt.Printf("  so capacity is %d concurrent / %s = %d rps (%.0f%% utilization);\n",
		depConcurrency, meanService, capacity, 100*float64(arrivalRate)/float64(capacity))
	fmt.Printf("  %d%% of calls fail between t=%s and t=%s; caller budget %s\n\n",
		faultPct, faultStart, faultEnd, callerBudget)

	strategies := []strategy{
		{name: "no retry", attempts: 1, backoff: fixed(0)},
		{name: "retry x3, no backoff", attempts: 3, backoff: fixed(0)},
		{name: "retry x3, fixed 20ms", attempts: 3, backoff: fixed(20 * time.Millisecond)},
		{name: "retry x3, exponential", attempts: 3, backoff: exponential(20 * time.Millisecond)},
		{name: "retry x3, exp + jitter", attempts: 3, backoff: exponentialJitter(20 * time.Millisecond)},
		{name: "retry x3, jitter + 10% budget", attempts: 3, backoff: exponentialJitter(20 * time.Millisecond), budget: 0.1},
		{name: "breaker + retry x3 jitter", attempts: 3, backoff: exponentialJitter(20 * time.Millisecond), breaker: true},
		{name: "hedge at 25ms, no retry", attempts: 1, backoff: fixed(0), hedgeAt: 25 * time.Millisecond},
	}

	fmt.Printf("%-30s %7s %7s %8s %8s %9s %s\n",
		"strategy", "success", "p50", "p99", "dep load", "dep shed", "recovery")
	for _, s := range strategies {
		r, d, bud, br := trial(s)
		sent := r.sent.Load()
		succ := float64(r.succeeded.Load()) / float64(sent) * 100
		depLoad := float64(d.received.Load()) / float64(sent)

		// Recovery: the first whole second after the fault ends with >= 95% success.
		recovery := "never"
		r.mu.Lock()
		for sec := int(faultEnd.Seconds()); sec < int(duration.Seconds()); sec++ {
			if b, ok := r.perSecond[sec]; ok && b[1] > 0 && float64(b[0])/float64(b[1]) >= 0.95 {
				recovery = fmt.Sprintf("%ds", sec-int(faultEnd.Seconds()))
				break
			}
		}
		r.mu.Unlock()

		extra := ""
		if bud.denied.Load() > 0 {
			extra += fmt.Sprintf(" budget denied %d", bud.denied.Load())
		}
		if br != nil {
			extra += fmt.Sprintf(" breaker rejected %d (%d while healthy), %d transitions",
				br.rejected.Load(), br.rejectedOK.Load(), br.transitions.Load())
		}
		fmt.Printf("%-30s %6.1f%% %7s %8s %7.2fx %8d %9s%s\n",
			s.name, succ, r.pct(0.5).Round(time.Millisecond), r.pct(0.99).Round(time.Millisecond),
			depLoad, d.shed.Load(), recovery, extra)
	}

	hedgingTradeoff()

	fmt.Println()
	fmt.Println("dep load is requests the dependency received per request the caller made:")
	fmt.Println("the multiplier a strategy applies to a dependency that is already failing.")
	fmt.Println("recovery is how long after the fault cleared before a whole second succeeded at 95%.")
	fmt.Println("dep shed is 0 throughout: at this utilization a 1.2x multiplier over a 2s fault")
	fmt.Println("queues rather than overflows (the queue is 2048 deep). The queue is what turns a")
	fmt.Println("101ms p99 into 401ms -- amplification shows up as latency here, and as shedding")
	fmt.Println("once the multiplier times the arrival rate exceeds capacity for long enough.")
}
