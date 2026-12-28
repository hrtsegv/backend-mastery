package dbtest

import (
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Level is one step of the build guide.
type Level struct {
	Name    string
	Options Options
}

// Levels in the order in which you should make them pass.
var Levels = []Level{
	{"append", Options{Hours: 1, Disorder: true}},
	{"crashes", Options{Hours: 1, Disorder: true, Crashes: 60, Errors: 80}},
	{"blocks", Options{Hours: 7, Disorder: true, Crashes: 300, Errors: 400, Blocks: true}},
	{"questions", Options{Hours: 5, Disorder: true, Blocks: true, Questions: true}},
	{"limits", Options{Hours: 4, Disorder: true, Blocks: true, Births: 20, MaxSeries: 200}},
	{"damage", Options{Hours: 4, Disorder: true, Crashes: 400, Blocks: true, Damage: true}},
	{"everything", Options{Hours: 6, Disorder: true, Crashes: 400, Errors: 500, Blocks: true, Questions: true, Births: 5, MaxSeries: 150, Damage: true}},
}

// Suite runs one level with many seeds. A failure names the seed. Repeat it with Run.
func Suite(t testing.TB, level string, seeds int, open Open) {
	t.Helper()
	i := slices.IndexFunc(Levels, func(l Level) bool { return l.Name == level })
	if i < 0 {
		t.Fatalf("there is no level %q", level)
	}
	total, err := many(Levels[i].Options, seeds, open)
	if err != nil {
		t.Fatalf("level %q: %v", level, err)
	}
	t.Logf("%d runs: %+v", seeds, total)
}

// many runs seeds 1 to n on all CPUs and returns the error with the smallest seed.
func many(o Options, n int, open Open) (total Report, err error) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	next, failed := 0, n+1
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for {
				mu.Lock()
				next++
				seed := next
				stop := seed > n || seed > failed
				mu.Unlock()
				if stop {
					return
				}
				o := o
				o.Seed = uint64(seed)
				r, e := protect(o, open)
				mu.Lock()
				total.add(r)
				if e != nil && seed < failed {
					failed, err = seed, e
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return total, err
}

// protect turns a panic of the store into an error with the seed.
func protect(o Options, open Open) (r Report, err error) {
	defer func() {
		if p := recover(); p != nil {
			buf := make([]byte, 4096)
			err = fmt.Errorf("seed %d: panic: %v\n%s", o.Seed, p, buf[:runtime.Stack(buf, false)])
		}
	}()
	return Run(o, open)
}

// Together uses a store with many goroutines at the same time: four write, two read, and one
// maintains. A reader must see everything that was confirmed before it asked, each sample once,
// and no gap, also in the moment in which a block is written. Run it with -race.
func Together(t testing.TB, open Open) {
	t.Helper()
	for _, problem := range together(open) {
		t.Error(problem)
	}
}

func together(open Open) (problems []string) {
	var mu sync.Mutex
	report := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if len(problems) < 5 {
			problems = append(problems, fmt.Sprintf(format, args...))
		}
	}
	failed := func() bool { mu.Lock(); defer mu.Unlock(); return len(problems) > 0 }
	const writers, ticks = 4, 900
	var now, done atomic.Int64
	now.Store(begin)
	c := config(Options{})
	c.Now, c.FS = now.Load, NewDisk()
	db, err := open(c)
	if err != nil {
		return []string{err.Error()}
	}
	labels := func(w int) Labels { return Labels{{"__name__", "requests_total"}, {"instance", fmt.Sprint(w)}} }
	check := func() {
		sure, at := done.Load(), now.Load() // both were true before the question
		got, err := db.Select([]Matcher{{"__name__", "=", "requests_total"}}, at-c.Retention.Milliseconds()/2, begin*2)
		if err != nil {
			report("%v", err)
			return
		}
		if sure > 0 && len(got) != writers {
			report("%d series, want %d", len(got), writers)
			return
		}
		first := max(0, (at-c.Retention.Milliseconds()/2-begin+scrape-1)/scrape)
		for _, s := range got {
			for i, p := range s.Points {
				if want := begin + (first+int64(i))*scrape; p.T != want || p.V != float64(first+int64(i)) {
					report("%v: point %d is %s = %v, want %s. A gap, or a sample twice", s.Labels, i, clock(p.T), p.V, clock(want))
					return
				}
			}
			if n := first + int64(len(s.Points)); n < sure {
				report("%v: %d ticks were confirmed before the question, and only %d are in the answer", s.Labels, sure, n)
				return
			}
		}
	}
	stop := make(chan struct{})
	var readers sync.WaitGroup
	loop := func(f func()) {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					f()
					time.Sleep(100 * time.Microsecond)
				}
			}
		})
	}
	loop(check)
	loop(check)
	loop(func() {
		if err := db.Maintain(); err != nil {
			report("%v", err)
		}
	})
	for tick := range int64(ticks) {
		if failed() {
			break
		}
		now.Store(begin + tick*scrape)
		var wg sync.WaitGroup
		for w := range writers {
			wg.Go(func() {
				s := Sample{labels(w), Point{begin + tick*scrape, float64(tick)}}
				if refused, err := db.Append([]Sample{s}); err != nil || len(refused) > 0 {
					report("Append: %v, %v", refused, err)
				}
			})
		}
		wg.Wait()
		done.Store(tick + 1)
	}
	close(stop)
	readers.Wait()
	check()
	if err := db.Close(); err != nil {
		report("%v", err)
	}
	return problems
}
