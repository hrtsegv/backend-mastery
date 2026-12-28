package dbtest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Load describes the scrapes of many instances.
type Load struct {
	Instances int           // each of them is one batch per interval
	Series    int           // of each instance
	Interval  time.Duration // 0: as fast as possible, to find out what the store can do
	Duration  time.Duration
	Senders   int           // batches on their way at the same time
	Start     time.Time     // the time of the first samples. With Interval 0, they are Step apart
	Step      time.Duration // only for Interval 0
}

// Poured is what has happened. Latency counts from the moment at which a batch was due, and not
// from when a sender had time for it.
type Poured struct {
	Took          time.Duration
	Batches       int
	Samples       int64 // confirmed
	Failed        int64 // in batches with an error
	P50, P99, Max time.Duration
	FirstError    error
}

func (p Poured) String() string {
	s := fmt.Sprintf("%.0f samples/s confirmed, %d failed, batches: p50 %v, p99 %v, max %v", float64(p.Samples)/p.Took.Seconds(), p.Failed,
		p.P50.Round(10*time.Microsecond), p.P99.Round(10*time.Microsecond), p.Max.Round(10*time.Microsecond))
	if p.FirstError != nil {
		s += fmt.Sprintf(" (first error: %v)", p.FirstError)
	}
	return s
}

// Pour sends the load through send, which is your client. It is cheap: the labels are built
// before, and a batch only gets a new time and new values. send must not keep the batch.
func Pour(ctx context.Context, l Load, send func([]Sample) error) Poured {
	type job struct {
		instance, round int
		due             time.Time
	}
	batches := make([][]Sample, l.Instances)
	for i := range batches {
		batches[i] = make([]Sample, l.Series)
		for j := range batches[i] {
			batches[i][j].Labels = Labels{
				{"__name__", fmt.Sprintf("metric_%d_total", j/40)}, {"cluster", "eu-1"},
				{"instance", fmt.Sprintf("10.0.%d.%d:8080", i/250, i%250)}, {"job", fmt.Sprintf("service-%d", i%40)},
				{"route", fmt.Sprintf("/v1/resource-%d/{id}", j%10)}, {"status", []string{"200", "201", "404", "500"}[j%4]},
			}
			batches[i][j].V = float64(i * j)
		}
	}
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		out  Poured
		took []time.Duration
		jobs = make(chan job)
		busy = make([]sync.Mutex, l.Instances) // an instance sends its batches one after the other
	)
	start := time.Now()
	for range max(1, l.Senders) {
		wg.Go(func() {
			for j := range jobs {
				busy[j.instance].Lock()
				b := batches[j.instance]
				t := l.Start.Add(time.Duration(j.round) * l.Step)
				if l.Interval > 0 {
					t = l.Start.Add(j.due.Sub(start))
				}
				r := uint64(j.instance*7919+j.round)*0x9e3779b97f4a7c15 | 1
				for k := range b {
					b[k].T = t.UnixMilli()
					if k%2 == 0 { // half of the series don't change
						r ^= r << 13
						r ^= r >> 7
						r ^= r << 17
						b[k].V += float64(r % 100)
					}
				}
				err := send(b)
				busy[j.instance].Unlock()
				mu.Lock()
				took = append(took, time.Since(j.due))
				if out.Batches++; err != nil {
					out.Failed += int64(len(b))
					if out.FirstError == nil {
						out.FirstError = err
					}
				} else {
					out.Samples += int64(len(b))
				}
				mu.Unlock()
			}
		})
	}
feed:
	for n := 0; ; n++ {
		due := time.Now()
		if l.Interval > 0 {
			due = start.Add(time.Duration(n) * l.Interval / time.Duration(l.Instances))
			time.Sleep(time.Until(due)) // until an absolute time, or a slow store gets less load
		}
		if due.Sub(start) >= l.Duration {
			break
		}
		select {
		case jobs <- job{n % l.Instances, n / l.Instances, due}:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	out.Took = time.Since(start)
	if slices.Sort(took); len(took) > 0 {
		out.P50, out.P99, out.Max = took[len(took)/2], took[len(took)*99/100], took[len(took)-1]
	}
	return out
}
