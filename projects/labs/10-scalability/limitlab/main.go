// Command limitlab enforces one limit, 1,000 requests per second for a customer, with
// 50 instances of an API, in four ways. It counts what gets through and what the
// central store has to do. Virtual time.
//
//	go run ./10-scalability/limitlab                            # less than 1 s, no server needed
//	go run ./10-scalability/limitlab -redis 127.0.0.1:56379     # 10 s, the script in gcra.lua on a real Redis
package main

import (
	"flag"
	"fmt"
	"sync"

	"backend-mastery/labs/internal/sim"
)

const (
	instances = 50
	limit     = 1000.0
	burst     = 100.0 // tokens that may be saved up
	trip      = 0.001 // to the central store and back
	seconds   = 20
)

// bucket is a token bucket that is filled when somebody looks at it.
type bucket struct{ rate, size, tokens, at float64 }

func newBucket(rate, size float64) *bucket { return &bucket{rate: rate, size: size, tokens: size} }

func (b *bucket) fill(now float64) {
	b.tokens = min(b.size, b.tokens+(now-b.at)*b.rate)
	b.at = now
}

func (b *bucket) take(now, n float64) float64 {
	b.fill(now)
	got := min(n, b.tokens)
	if got < 1 {
		return 0
	}
	got = float64(int(got))
	b.tokens -= got
	return got
}

// A limiter decides about one request at one instance, now or later.
type limiter func(instance int, answer func(ok bool))

type design struct {
	name  string
	build func(s *sim.Sim, calls *int) limiter
}

var designs = []design{
	{"each instance allows 1/50", func(s *sim.Sim, _ *int) limiter {
		b := make([]*bucket, instances)
		for i := range b {
			b[i] = newBucket(limit/instances, max(1, burst/instances))
		}
		return func(i int, answer func(bool)) { answer(b[i].take(s.Now(), 1) == 1) }
	}},
	{"central bucket, asked for each request", func(s *sim.Sim, calls *int) limiter {
		b := newBucket(limit, burst)
		return func(_ int, answer func(bool)) {
			*calls++
			s.After(trip/2, func() {
				ok := b.take(s.Now(), 1) == 1
				s.After(trip/2, func() { answer(ok) })
			})
		}
	}},
	{"local count, added up every 100 ms", exchange(0.1)},
	{"local count, added up every second", exchange(1)},
	{"leases of up to 10 tokens", lease(10)},
	{"leases of up to 50 tokens", lease(50)},
}

// exchange lets every instance decide alone, with the total that it learned at the
// last exchange plus its own requests since then.
func exchange(every float64) func(*sim.Sim, *int) limiter {
	return func(s *sim.Sim, calls *int) limiter {
		type local struct {
			view *bucket // its opinion of the common bucket
			used float64 // not reported yet
			busy bool    // has seen the customer since the last exchange
		}
		center := newBucket(limit, burst)
		in := make([]*local, instances)
		for i := range in {
			in[i] = &local{view: newBucket(limit, burst)}
			var sync func()
			sync = func() {
				// An instance that has refused everything has nothing to report. It asks
				// nevertheless, or it would never learn that there are tokens again.
				if in[i].busy {
					*calls++
				}
				in[i].busy = false
				center.fill(s.Now())
				center.tokens -= in[i].used // may become negative: a debt
				in[i].used = 0
				v := *center
				in[i].view = &v
				s.After(every, sync)
			}
			s.After(every*float64(i+1)/instances, sync)
		}
		return func(i int, answer func(bool)) {
			in[i].busy = true
			ok := in[i].view.take(s.Now(), 1) == 1
			if ok {
				in[i].used++
			}
			answer(ok)
		}
	}
}

// lease lets an instance fetch several tokens at once and use them alone. Tokens that
// it doesn't use within a second are given up.
func lease(most float64) func(*sim.Sim, *int) limiter {
	return func(s *sim.Sim, calls *int) limiter {
		center := newBucket(limit, burst)
		type local struct {
			tokens, until, notBefore float64
			asking                   bool
			waiting                  []func(bool)
		}
		in := make([]*local, instances)
		for i := range in {
			in[i] = &local{}
		}
		return func(i int, answer func(bool)) {
			l := in[i]
			if l.tokens >= 1 && s.Now() < l.until {
				l.tokens--
				answer(true)
				return
			}
			if s.Now() < l.notBefore { // the store had nothing a moment ago
				answer(false)
				return
			}
			l.waiting = append(l.waiting, answer)
			if l.asking {
				return
			}
			l.asking = true
			*calls++
			s.After(trip/2, func() {
				got := center.take(s.Now(), most)
				s.After(trip/2, func() {
					l.asking, l.tokens, l.until = false, got, s.Now()+1
					if got == 0 {
						l.notBefore = s.Now() + 0.050
					}
					w := l.waiting
					l.waiting = nil
					for _, f := range w {
						if ok := l.tokens >= 1; ok {
							l.tokens--
							f(true)
						} else {
							f(false)
						}
					}
				})
			})
		}
	}
}

type outcome struct {
	first, later float64 // allowed in the first second, and per second afterwards
	calls        float64 // per second
}

// run offers `rate` requests per second, spread over the first `used` instances.
func run(d design, rate float64, used int) outcome {
	s, calls, perSecond := sim.New(7), 0, make([]int, seconds+2)
	l := d.build(s, &calls)
	begin := 5.0
	s.Arrivals(func(now float64) float64 {
		if now < begin || now > begin+seconds {
			return 0
		}
		return rate
	}, func() {
		at := s.Now()
		l(s.Rand.IntN(used), func(ok bool) {
			if ok && at >= begin {
				perSecond[int(at-begin)]++
			}
		})
	})
	s.Run(begin + seconds + 1)
	o := outcome{first: float64(perSecond[0]), calls: float64(calls) / seconds}
	for _, n := range perSecond[1:seconds] {
		o.later += float64(n) / (seconds - 1)
	}
	return o
}

func main() {
	addr := flag.String("redis", "", "address of a Redis on which to run the real limiter")
	flag.Parse()
	if *addr != "" {
		real(*addr)
		return
	}
	fmt.Printf("limit %.0f/s with a burst of %.0f, %d instances, %.0f ms to the central store\n\n", limit, burst, instances, 1000*trip)
	cases := []struct {
		name string
		rate float64
		used int
	}{{"900/s, all instances", 900, 50}, {"900/s, 4 instances", 900, 4}, {"10,000/s, all instances", 10_000, 50}}
	out, wg := make([][]outcome, len(designs)), sync.WaitGroup{}
	for i, d := range designs {
		out[i] = make([]outcome, len(cases))
		for j, c := range cases {
			wg.Go(func() { out[i][j] = run(d, c.rate, c.used) })
		}
	}
	wg.Wait()
	fmt.Printf("%-40s | %-22s | %-22s | %-46s\n", "", cases[0].name, cases[1].name, cases[2].name)
	fmt.Printf("%-40s | %10s %11s | %10s %11s | %14s %14s %14s\n", "", "allowed/s", "calls/s", "allowed/s", "calls/s", "first second", "allowed/s", "calls/s")
	for i, d := range designs {
		o := out[i]
		fmt.Printf("%-40s | %10.0f %11.0f | %10.0f %11.0f | %14.0f %14.0f %14.0f\n", d.name, o[0].later, o[0].calls, o[1].later, o[1].calls, o[2].first, o[2].later, o[2].calls)
	}
}
