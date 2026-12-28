package dbtest

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	seeds = flag.Int("seeds", 200, "runs for each level")
	find  = flag.Int("find", 400, "at most so many runs until a planted error has to be found")
)

func number(n int) int {
	if testing.Short() {
		return max(1, n/10)
	}
	return n
}

// A correct store passes. One false alarm costs more trust than ten finds create.
func TestLevels(t *testing.T) {
	for _, l := range Levels {
		t.Run(l.Name, func(t *testing.T) { Suite(t, l.Name, number(*seeds), opener("")) })
	}
}

func TestTogether(t *testing.T) {
	Together(t, opener(""))
	found := 0
	for range 5 {
		if len(together(opener("a gap in the moment of the cut"))) > 0 {
			found++
		}
	}
	if found == 0 {
		t.Error("nobody has noticed the gap")
	}
	t.Logf("the gap was noticed in %d of 5 runs", found)
}

// planted errors, and the level that has to find them.
var planted = [][2]string{
	{"append", "only at the end"},
	{"append", "a contradiction is no problem"},
	{"append", "compared with =="},
	{"append", "a sample from the future"},
	{"append", "key without quotes"},
	{"append", "a missing label never matches"},
	{"crashes", "no sync before the answer"},
	{"crashes", "no sync of the directory"},
	{"crashes", "the torn end stays"},
	{"crashes", "after an error, it goes on"},
	{"blocks", "a block without sync"},
	{"blocks", "first the log, then the block"},
	{"blocks", "log and block both count"},
	{"blocks", "a block is cut too early"},
	{"blocks", "both generations of blocks"},
	{"blocks", "merging loses the last point"},
	{"blocks", "deleted by its beginning"},
	{"questions", "an increase without its beginning"},
	{"questions", "a restart isn't noticed"},
	{"questions", "a query without a limit"},
	{"limits", "no limit"},
	{"limits", "the limit hits everybody"},
	{"damage", "a wrong length is the end"},
	{"damage", "no checksum for blocks"},
}

func TestPlantedErrors(t *testing.T) {
	var mu sync.Mutex
	found := map[string]string{}
	t.Run("all", func(t *testing.T) {
		for _, p := range planted {
			t.Run(p[1], func(t *testing.T) {
				t.Parallel()
				o := Levels[slices.IndexFunc(Levels, func(l Level) bool { return l.Name == p[0] })].Options
				for seed := range *find {
					o.Seed = uint64(seed + 1)
					if _, err := protect(o, opener(p[1])); err != nil {
						text, _, _ := strings.Cut(err.Error(), "\n")
						mu.Lock()
						found[p[1]] = fmt.Sprintf("%-10s %-34s %4d  %s", p[0], p[1], seed+1, text)
						mu.Unlock()
						return
					}
				}
				t.Errorf("not found in %d runs of level %q", *find, p[0])
			})
		}
	})
	for _, p := range planted {
		t.Log(found[p[1]])
	}
}

// Two stores that break no rule and are useless all the same.
func TestDoingNothingFails(t *testing.T) {
	for name, db := range map[string]DB{"it refuses everything": lazy{TooOld}, "it accepts everything and forgets it": lazy{}} {
		if _, err := Run(Levels[0].Options, func(Config) (DB, error) { return db, nil }); err == nil {
			t.Errorf("%s, and nobody has noticed", name)
		}
	}
}

type lazy struct{ refuse Reason }

func (l lazy) Append(batch []Sample) (r []Refusal, err error) {
	for i := range batch {
		if l.refuse != 0 {
			r = append(r, Refusal{i, l.refuse})
		}
	}
	return r, nil
}
func (lazy) Select([]Matcher, int64, int64) ([]Series, error) { return nil, nil }
func (lazy) Query(Query) ([]Series, error)                    { return nil, nil }
func (lazy) Maintain() error                                  { return nil }
func (lazy) Close() error                                     { return nil }

// The truth, calculated by hand. Times are in seconds.
func TestTruth(t *testing.T) {
	tr := newTruth()
	put := func(l Labels, points ...float64) {
		for i := 0; i < len(points); i += 2 {
			tr.add(Sample{l, Point{int64(points[i] * 1000), points[i+1]}}, true, 0)
		}
	}
	a := Labels{{"__name__", "n"}, {"i", "a"}, {"s", "x"}}
	b := Labels{{"__name__", "n"}, {"i", "b"}, {"s", "x"}}
	c := Labels{{"__name__", "n"}, {"i", "c"}}
	put(a, 10, 100, 25, 130, 40, 160, 55, 190, 70, 220)
	put(b, 10, 50, 25, 60, 40, 5, 55, 15, 70, 25) // starts again before 40
	put(c, 55, 5)                                 // born late
	for _, x := range []struct {
		expr             string
		start, end, step float64
		want             string
	}{
		{"n", 40, 40, 1, `{i="a",s="x"} 160 | {i="b",s="x"} 5`},
		{"n", 5, 5, 1, ``},
		{"n", 10, 10, 1, `{i="a",s="x"} 100 | {i="b",s="x"} 50`},               // a sample at the moment itself counts
		{"n", 369, 370, 1, `{i="a",s="x"} 220 | {i="b",s="x"} 25`},             // five minutes, and the end is excluded
		{"increase(n[30s])", 70, 70, 1, `{i="a",s="x"} 60 | {i="b",s="x"} 20`}, // 160 at the edge is the beginning
		{"increase(n[30s])", 40, 40, 1, `{i="a",s="x"} 60 | {i="b",s="x"} 15`}, // 50 -> 60 -> 5 is 10 + 5
		{"increase(n[1m])", 55, 55, 1, `{i="a",s="x"} 90 | {i="b",s="x"} 25`},  // nothing before it: the first one is the beginning
		{"rate(n[30s])", 70, 70, 1, `{i="a",s="x"} 2 | {i="b",s="x"} 0.6666666666666666`},
		{"sum(increase(n[30s]))", 40, 70, 30, `{} 75 80`},
		{"sum by (s) (n)", 70, 70, 1, `{} 5 | {s="x"} 245`},
		{"count by (s, i) (n)", 70, 70, 1, `{i="a",s="x"} 1 | {i="b",s="x"} 1 | {i="c"} 1`},
		{`avg(n{s!="x"})`, 70, 70, 1, `{} 5`}, // a label that isn't there is ""
		{`max(n{i=~"a|b"}) / sum(n)`, 55, 55, 1, `{} 0.9047619047619048`},
		{`sum by (i) (n{i="a"}) / sum by (i) (n{i="b"})`, 55, 55, 1, ``},
		{"count_over_time(n[30s])", 40, 40, 1, `{i="a",s="x"} 2 | {i="b",s="x"} 2`}, // 10 is excluded, 40 isn't
		{"avg_over_time(n[1m])", 55, 55, 1, `{i="a",s="x"} 145 | {i="b",s="x"} 32.5 | {i="c"} 5`},
	} {
		got, err := tr.query(Query{Expr: x.expr, Start: int64(x.start * 1000), End: int64(x.end * 1000), Step: int64(x.step * 1000)})
		if err != nil {
			t.Errorf("%s: %v", x.expr, err)
			continue
		}
		var parts []string
		for _, s := range got.series {
			p := noName(s.Labels).String()
			for _, v := range s.Points {
				p += fmt.Sprint(" ", v.V)
			}
			parts = append(parts, p)
		}
		if text := strings.Join(parts, " | "); text != x.want {
			t.Errorf("%s at %v:\n got %s\nwant %s", x.expr, x.start, text, x.want)
		}
	}
	for _, bad := range []string{"", "sum(", "rate(n)", "n[5m]", "sum by () (n)", "n{a}", `n{a="x"`, "n / ", "rate(n[0s])", "n n", "sum(sum(n))", "3"} {
		if _, err := parse(bad); err == nil {
			t.Errorf("%q isn't an expression, but nobody complains", bad)
		}
	}
}

func TestDisk(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	read := func(d *Disk, name string) string {
		if names, _ := d.List(); !slices.Contains(names, name) {
			return "(no file)"
		}
		f, _ := d.Open(name)
		b := make([]byte, f.Size())
		f.ReadAt(b, 0)
		return string(b)
	}
	d := NewDisk()
	f, _ := d.Open("a")
	f.Append([]byte("safe"))
	f.Sync()
	d.SyncDir()
	f.Append([]byte("+lost"))
	g, _ := d.Open("b") // never gets a permanent name
	g.Append([]byte("x"))
	g.Sync()
	if a, b := read(d.restart(nothing, r), "a"), read(d.restart(nothing, r), "b"); a != "safe" || b != "(no file)" {
		t.Errorf("after a power failure: %q, %q", a, b)
	}
	if a, b := read(d.restart(everything, r), "a"), read(d.restart(everything, r), "b"); a != "safe+lost" || b != "x" {
		t.Errorf("after a restart of the program: %q, %q", a, b)
	}
	seen := map[string]bool{}
	for range 300 {
		a := read(d.restart(something, r), "a")
		if !strings.HasPrefix(a, "safe") {
			t.Fatalf("something that was synced is gone: %q", a)
		}
		seen[a] = true
	}
	if len(seen) < 3 {
		t.Errorf("a part survives, but always the same: %v", seen)
	}
	d.failSync = 1
	if err := f.Sync(); !errors.Is(err, ErrSync) {
		t.Errorf("the planned error didn't come: %v", err)
	}
	if err := f.Sync(); err != nil || read(d.restart(nothing, r), "a") != "safe" {
		t.Errorf("after a failed sync, the next one reports success, and the bytes are gone all the same: %v", err)
	}
}

// The load generator has to be much cheaper than any store: this one only counts.
func TestPour(t *testing.T) {
	var n atomic.Int64
	count := func(b []Sample) error { n.Add(int64(len(b))); return nil }
	p := Pour(t.Context(), Load{Instances: 100, Series: 2000, Duration: time.Second, Senders: 4, Start: time.Now(), Step: 15 * time.Second}, count)
	t.Logf("as fast as possible: %v", p)
	if p.Samples != n.Load() || p.Samples < 5_000_000 {
		t.Errorf("%d samples confirmed, %d received", p.Samples, n.Load())
	}
	n.Store(0)
	// A store that stands still for 300 ms: whoever counts from the sending doesn't notice.
	var once sync.Once
	slow := func(b []Sample) error {
		once.Do(func() { time.Sleep(300 * time.Millisecond) })
		return count(b)
	}
	p = Pour(t.Context(), Load{Instances: 100, Series: 10, Interval: 500 * time.Millisecond, Duration: time.Second, Senders: 1, Start: time.Now()}, slow)
	t.Logf("200 batches per second, with a pause: %v", p)
	if p.Batches != 200 || p.P99 < 200*time.Millisecond {
		t.Errorf("%+v", p)
	}
}
