//go:build linux

package sluicereal

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backend-mastery/sluice/sluicesim"
)

// Load describes traffic. With a Rate, it comes whether the brokers keep up or not, and the time of
// a batch counts from the moment in which it should have been sent. Without one, every producer
// sends as fast as it's allowed to: that's for finding the limit, and says nothing about waiting.
type Load struct {
	Producers int           // each writes into one partition, and has up to InFlight batches on their way
	InFlight  int           // 0: five
	Rate      float64       // batches per second, all together. 0: as fast as possible
	Records   int           // per batch
	Bytes     int           // per record
	Readers   int           // per partition
	For       time.Duration // what's measured
	Warm      time.Duration // before that, nothing is measured
	Check     bool          // remembers everything. It costs memory and time
}

// Report is the result. All times in it are sorted.
type Report struct {
	Confirmed  int             // batches, while it was measured
	Seconds    float64         //
	Latency    []time.Duration // until a batch was confirmed
	Delivery   []time.Duration // until a reader had it. Only with a Rate
	Longest    time.Duration   // in which nothing at all was confirmed
	Retries    int             // how many batches were sent again
	Unfinished int             // batches that weren't confirmed in the end
	History    *History
}

func At(sorted []time.Duration, q float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[int(q*float64(len(sorted)-1))]
}

func (r Report) String() string {
	ms := func(l []time.Duration, q float64) string {
		return fmt.Sprintf("%.1f", float64(At(l, q).Microseconds())/1000)
	}
	s := fmt.Sprintf("%7.0f batches/s   confirmed after p50 %6s  p99 %6s  p99.9 %6s ms", float64(r.Confirmed)/r.Seconds, ms(r.Latency, 0.5), ms(r.Latency, 0.99), ms(r.Latency, 0.999))
	if len(r.Delivery) > 0 {
		s += fmt.Sprintf("   read after p50 %6s  p99 %6s ms", ms(r.Delivery, 0.5), ms(r.Delivery, 0.99))
	}
	return s + fmt.Sprintf("   longest gap %d ms   %d sent again", r.Longest.Milliseconds(), r.Retries)
}

// fetch reads from whoever leads. to is remembered between two calls.
func (c *Cluster) fetch(to *int, p int, at int64, most, wait int) (sluicesim.Fetched, int, error) {
	if *to < 1 || *to > c.Brokers {
		*to = 1 + rand.IntN(c.Brokers)
	}
	by := *to
	r, err := c.ask(by, sluicesim.Fetch{Partition: p, Offset: at, Max: most, Wait: wait}, time.Second+time.Duration(wait)*10*time.Millisecond)
	if err != nil {
		*to = 0
		var m sluicesim.Moved
		if errors.As(err, &m) {
			*to = m.To
		}
		return sluicesim.Fetched{}, by, err
	}
	f, ok := r.(sluicesim.Fetched)
	if !ok {
		return f, by, fmt.Errorf("the answer to Fetch is a %T", r)
	}
	return f, by, nil
}

// writer is one producer. It has up to InFlight batches on their way. When one of them fails, it
// waits for the others, and then sends everything again that isn't confirmed, from the oldest on.
type writer struct {
	c         *Cluster
	l         Load
	id        uint64
	p         int
	to        int
	flying    []*job
	results   chan result
	history   *History
	finished  func(j *job, at time.Time)
	retries   *atomic.Int64
	measuring *atomic.Bool
}

type job struct {
	first   uint64
	records [][]byte
	due     time.Time
	floor   int64
	done    bool
	out     bool // somebody will still say something about it
}

type result struct {
	j     *job
	by    int
	reply sluicesim.Reply
	err   error
}

func (w *writer) send(j *job) {
	if w.to < 1 || w.to > w.c.Brokers {
		w.to = 1 + rand.IntN(w.c.Brokers)
	}
	by := w.to
	j.out = true
	w.c.client.Send(by, sluicesim.Produce{Partition: w.p, Producer: w.id, First: j.first, Records: j.records}, 2*time.Second,
		func(r sluicesim.Reply, err error) { w.results <- result{j, by, r, err} })
}

// run ends when there are no more jobs and everything is confirmed, or with last.
func (w *writer) run(jobs <-chan *job, last <-chan struct{}) (lost int) {
	failed := false
	for {
		more := jobs
		if failed || len(w.flying) >= w.l.InFlight {
			more = nil
		}
		if jobs == nil && len(w.flying) == 0 {
			return 0
		}
		select {
		case j, ok := <-more:
			if !ok {
				jobs = nil
				continue
			}
			if w.l.Check {
				j.floor = w.history.floor(w.p)
			}
			w.flying = append(w.flying, j)
			w.send(j)
		case r := <-w.results:
			r.j.out = false
			if a, ok := r.reply.(sluicesim.Appended); ok && r.err == nil {
				r.j.done = true
				if w.l.Check {
					w.history.confirmed(w.p, w.id, r.j.first, r.j.records, a.Offset, r.j.floor, r.by)
				}
				w.finished(r.j, time.Now())
			} else {
				failed = true
				var m sluicesim.Moved
				switch {
				case errors.As(r.err, &m):
					w.to = m.To
				case !errors.Is(r.err, sluicesim.ErrGap): // this follows from another error
					w.to = 0
				}
			}
			for len(w.flying) > 0 && w.flying[0].done {
				w.flying = w.flying[1:]
			}
			if !failed || slices.ContainsFunc(w.flying, func(j *job) bool { return j.out }) {
				continue
			}
			failed = false
			select {
			case <-last:
				return len(w.flying)
			case <-time.After(time.Duration(5+rand.IntN(20)) * time.Millisecond):
			}
			for _, j := range w.flying {
				if !j.done {
					if w.measuring.Load() {
						w.retries.Add(1)
					}
					w.send(j)
				}
			}
		}
	}
}

// Run puts the cluster under load. If during isn't nil, it runs at the same time, from the end of the
// warm-up on, and the load goes on until it returns.
func (c *Cluster) Run(l Load, during func()) Report {
	if l.InFlight == 0 {
		l.InFlight = 5
	}
	var (
		wg, readers       sync.WaitGroup
		mu                sync.Mutex
		rep               Report
		measuring         atomic.Bool
		quit, last        = make(chan struct{}), make(chan struct{})
		retries, lost     atomic.Int64
		confirmedAt       []time.Time
		filler            = strings.Repeat("x", l.Bytes)
		started           = time.Now()
		history           = c.remember()
		begin, end        time.Time
		latency, delivery []time.Duration
	)
	for i := range l.Producers {
		id := uint64(i)*1000 + 1 + uint64(rand.IntN(999)) // another one in each run
		p := i % c.Partitions
		jobs := make(chan *job, 100_000)
		if l.Rate == 0 {
			jobs = make(chan *job) // the next batch exists when it can be sent
		}
		wg.Go(func() {
			defer close(jobs)
			r := rand.New(rand.NewPCG(id, 2))
			due := started
			for next := uint64(0); ; {
				if l.Rate > 0 {
					due = due.Add(time.Duration(r.ExpFloat64() * float64(l.Producers) / l.Rate * float64(time.Second)))
					select {
					case <-time.After(time.Until(due)):
					case <-quit:
						return
					}
				} else {
					due = time.Now()
				}
				j := &job{first: next, due: due}
				for range l.Records {
					rec := fmt.Sprintf("P%d/%d %d ", id, next, due.UnixNano())
					j.records = append(j.records, []byte(rec+filler[:max(0, l.Bytes-len(rec))]))
					next++
				}
				if l.Check {
					history.sending(p, j.records)
				}
				select {
				case jobs <- j:
				case <-quit:
					return
				}
			}
		})
		w := &writer{c: c, l: l, id: id, p: p, results: make(chan result, l.InFlight), history: history, retries: &retries, measuring: &measuring}
		w.finished = func(j *job, at time.Time) {
			if measuring.Load() {
				mu.Lock()
				latency = append(latency, at.Sub(j.due))
				confirmedAt = append(confirmedAt, at)
				mu.Unlock()
			}
		}
		wg.Go(func() { lost.Add(int64(w.run(jobs, last))) })
	}
	for p := range c.Partitions {
		for range l.Readers {
			readers.Go(func() {
				to, at := 0, int64(0)
				var mine []time.Duration
				for {
					select {
					case <-quit:
						mu.Lock()
						delivery = append(delivery, mine...)
						mu.Unlock()
						return
					default:
					}
					f, by, err := c.fetch(&to, p, at, 1000, 50)
					if err != nil {
						time.Sleep(10 * time.Millisecond)
						continue
					}
					now := time.Now()
					if l.Check {
						history.read(p, at, f, by)
					}
					at += int64(len(f.Records))
					if measuring.Load() && l.Rate > 0 {
						for _, r := range f.Records {
							parts := strings.SplitN(string(r[:min(len(r), 60)]), " ", 3)
							var due int64
							if len(parts) > 1 {
								fmt.Sscan(parts[1], &due)
							}
							if d := now.Sub(time.Unix(0, due)); due >= begin.UnixNano() {
								mine = append(mine, d)
							}
						}
					}
				}
			})
		}
	}
	time.Sleep(l.Warm)
	begin = time.Now()
	measuring.Store(true)
	if during != nil {
		during()
	}
	time.Sleep(time.Until(begin.Add(l.For)))
	measuring.Store(false)
	end = time.Now()
	close(quit)
	readers.Wait()
	time.AfterFunc(15*time.Second, func() { close(last) })
	wg.Wait()

	slices.Sort(latency)
	slices.Sort(delivery)
	slices.SortFunc(confirmedAt, time.Time.Compare)
	was := begin
	for _, t := range append(confirmedAt, end) {
		rep.Longest = max(rep.Longest, t.Sub(was))
		was = t
	}
	rep.Confirmed, rep.Seconds, rep.Latency, rep.Delivery = len(latency), end.Sub(begin).Seconds(), latency, delivery
	rep.Retries, rep.Unfinished, rep.History = int(retries.Load()), int(lost.Load()), history
	return rep
}
