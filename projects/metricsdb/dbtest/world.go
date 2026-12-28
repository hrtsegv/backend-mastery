package dbtest

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// Options say what happens in a run.
type Options struct {
	Seed      uint64
	Hours     float64 // virtual time
	Crashes   int     // about one power failure per so many calls that change the disk. 0: none
	Errors    int     // about one failed Sync per so many Syncs. 0: none
	Disorder  bool    // batches arrive late, twice, merged, in any order, and some contradict
	Blocks    bool    // Maintain is called
	Births    int     // a broken service brings so many new series with every scrape
	MaxSeries int
	Questions bool // Query is called
	Damage    bool // at the end, single bits on the disk are wrong
}

// Report says what has happened, so that you can see whether a run was worth anything.
type Report struct {
	Samples, Refused int // accepted, and refused with a reason
	Crashes, Errors  int
	Selects, Queries int
	Damaged, Noticed int     // changed bits, and how many of them led to an error
	Files            int     // at the end
	Written, OnDisk  float64 // bytes
}

func (r *Report) add(o Report) {
	r.Samples += o.Samples
	r.Refused += o.Refused
	r.Crashes += o.Crashes
	r.Errors += o.Errors
	r.Selects += o.Selects
	r.Queries += o.Queries
	r.Damaged += o.Damaged
	r.Noticed += o.Noticed
	r.Files += o.Files
	r.Written += o.Written
	r.OnDisk += o.OnDisk
}

const (
	second = int64(1000)
	minute = 60 * second
	hour   = 60 * minute
	begin  = int64(1_790_000_400_000) // some day in 2026
	scrape = 30 * second
)

func config(o Options) Config {
	return Config{
		Block:     20 * time.Minute,
		MaxBlock:  80 * time.Minute,
		Late:      10 * time.Minute,
		Ahead:     time.Minute,
		Retention: 3 * time.Hour,
		MaxSeries: o.MaxSeries,
	}
}

// world is one run.
type world struct {
	o     Options
	c     Config
	r     *rand.Rand
	open  Open
	db    DB
	disk  *Disk
	now   int64
	truth *truth
	rep   Report
	last  []Sample // the batch with something new that was confirmed most recently
	log   []string // the last events
	all   []*instance
	n     int   // instances and paths that ever existed
	due   int64 // when Maintain is called again
}

// instance is one running copy of a service. When it's replaced, the new one has another name.
type instance struct {
	service, name string
	counters      [2]float64
	offset        int64 // when it's scraped
	clock         int64 // how wrong its clock is
	silent        int64 // until then, its batches don't arrive
	queue         [][]Sample
}

// wrong is what the store did wrong. It ends the run.
type wrong struct{ text string }

func (w *world) fail(format string, args ...any) { panic(wrong{fmt.Sprintf(format, args...)}) }

func (w *world) event(format string, args ...any) {
	w.log = append(w.log, clock(w.now)+"  "+fmt.Sprintf(format, args...))
	if len(w.log) > 25 {
		w.log = w.log[1:]
	}
}

// clock prints a time as the time since the beginning of the run.
func clock(t int64) string {
	d := time.Duration(t-begin) * time.Millisecond
	return d.String()
}

// Run executes one run. The error contains the seed and the last events.
func Run(o Options, open Open) (rep Report, err error) {
	w := &world{o: o, c: config(o), r: rand.New(rand.NewPCG(o.Seed, 22)), open: open, disk: NewDisk(), now: begin, truth: newTruth()}
	w.c.Now = func() int64 { return w.now }
	defer func() {
		rep = w.rep
		if p := recover(); p != nil {
			bad, ok := p.(wrong)
			if !ok {
				panic(p)
			}
			err = fmt.Errorf("seed %d, at %s: %s\nThe last events:\n  %s", o.Seed, clock(w.now), bad.text, strings.Join(w.log, "\n  "))
		}
	}()
	w.run()
	return w.rep, nil
}

func (w *world) run() {
	for range 4 {
		w.all = append(w.all, w.instance())
	}
	w.plan()
	w.start()
	end := begin + int64(w.o.Hours*float64(hour))
	for tick := begin; tick < end; tick += scrape {
		w.now = tick + 5*second
		for i, in := range w.all {
			in.queue = append(in.queue, w.scrape(in, tick))
			if w.now >= in.silent {
				w.send(in)
			}
			switch {
			case w.r.IntN(150) == 0 && len(in.queue) == 0: // a deployment
				w.all[i] = w.instance()
				w.event("%s is replaced by %s", in.name, w.all[i].name)
			case w.o.Disorder && w.r.IntN(60) == 0:
				in.silent = w.now + w.r.Int64N(9*minute)
				if w.r.IntN(5) == 0 {
					in.silent += 6 * minute // some of it will be too old
				}
				w.event("%s is cut off until %s", in.name, clock(in.silent))
			}
		}
		if w.o.Births > 0 && w.now-begin > 20*minute {
			w.births(tick)
		}
		if w.o.Blocks && w.now >= w.due {
			w.maintain()
			w.due = w.now + w.r.Int64N(12*minute)
		}
		if w.r.IntN(25) == 0 {
			w.look()
		}
		if w.o.Questions && w.r.IntN(4) == 0 {
			w.ask()
		}
		w.truth.forget(w.now - (w.c.Retention + 2*w.c.MaxBlock).Milliseconds())
	}
	w.everything(false)
	w.rep.Files, _ = w.disk.size()
	_, bytes := w.disk.size()
	w.rep.OnDisk, w.rep.Written = float64(bytes), float64(w.disk.written)
	if w.o.Damage {
		w.damage()
	}
	if err := w.db.Close(); err != nil && !w.disk.off && !w.sick() {
		w.fail("Close reports: %v", err)
	}
	w.restart()
	w.everything(false)
	if w.rep.Samples == 0 {
		w.fail("not a single sample was accepted")
	}
}

// ---- the services and their samples

func (w *world) instance() *instance {
	w.n++
	service := []string{"orders", "stock", "mail"}[w.r.IntN(3)]
	in := &instance{service: service, name: fmt.Sprintf("%s-%d", service, w.n), offset: w.r.Int64N(4 * second)}
	in.counters = [2]float64{float64(w.r.IntN(3) * w.r.IntN(1e6)), 0}
	if w.o.Disorder && w.r.IntN(12) == 0 {
		in.clock = 3 * minute // too far ahead
	}
	return in
}

var (
	odd = []Labels{ // different series, all of them
		{{"__name__", "odd"}, {"a", "1"}, {"b", "2"}},
		{{"__name__", "odd"}, {"a", "1,b=2"}},
		{{"__name__", "odd"}, {"a", `1",b="2`}},
		{{"__name__", "odd"}, {"a", "1\xffb\xff2"}},
		{{"__name__", "odd"}, {"a", "1\x00b\x002"}},
		{{"__name__", "odd"}, {"b", "2"}},
	}
	strange = []float64{0, math.Copysign(0, -1), math.NaN(), math.Inf(1), math.Inf(-1), 5e-324, -math.MaxFloat64, 0.1, 1 << 53, -1}
)

func (w *world) scrape(in *instance, tick int64) []Sample {
	t := tick + in.offset + in.clock + w.r.Int64N(9) - 4
	var batch []Sample
	add := func(v float64, labels ...Label) { batch = append(batch, Sample{Labels(labels), Point{t, v}}) }
	if w.r.IntN(200) == 0 { // it has crashed and counts from 0 again
		in.counters = [2]float64{float64(w.r.IntN(20)), 0}
	}
	in.counters[0] += float64(w.r.IntN(2000))
	who := []Label{{"instance", in.name}, {"service", in.service}}
	with := func(name string, more ...Label) Labels {
		return append(append(Labels{{"__name__", name}}, who...), more...)
	}
	add(in.counters[0], with("requests_total", Label{"status", "200"})...)
	if in.counters[1] > 0 || w.r.IntN(20) == 0 { // the first error creates the series
		in.counters[1] += float64(w.r.IntN(5))
		add(in.counters[1], with("requests_total", Label{"status", "500"})...)
	}
	add(float64(100+w.r.IntN(50))*1024*1024, with("memory_bytes")...)
	add(1, with("up")...)
	if in == w.all[0] || w.r.IntN(10) == 0 {
		o := odd[w.r.IntN(len(odd))]
		v := strange[w.r.IntN(len(strange))]
		if w.r.IntN(3) == 0 {
			v = w.r.NormFloat64()
		}
		// Each instance has odd series of its own, or two of them would contradict each other.
		labels := append(slices.Clone(o), Label{"instance", in.name})
		slices.SortFunc(labels, func(a, b Label) int { return strings.Compare(a.Name, b.Name) })
		add(v, labels...)
	}
	return batch
}

// births sends what a service with the path of the request as a label sends.
func (w *world) births(tick int64) {
	var batch []Sample
	for range w.o.Births {
		w.n++
		batch = append(batch, Sample{Labels{{"__name__", "broken_total"}, {"path", fmt.Sprintf("/users/%d", w.n)}}, Point{tick, 1}})
	}
	w.append(batch)
}

// send delivers the queue of an instance, as an agent with a bad connection does.
func (w *world) send(in *instance) {
	if !w.o.Disorder {
		for _, b := range in.queue {
			w.append(b)
		}
		in.queue = nil
		return
	}
	switch w.r.IntN(4) {
	case 0:
		w.r.Shuffle(len(in.queue), func(i, j int) { in.queue[i], in.queue[j] = in.queue[j], in.queue[i] })
	case 1:
		in.queue = [][]Sample{slices.Concat(in.queue...)}
	}
	for _, b := range in.queue {
		w.append(b)
		if w.r.IntN(15) == 0 { // the answer got lost
			w.append(b)
		}
	}
	in.queue = nil
	if w.r.IntN(20) == 0 { // a sample that contradicts one that is already there
		if s, ok := w.known(); ok {
			if s.V == 0 {
				s.V = -s.V // 0 and -0 are equal in Go, and different on the disk
			} else {
				s.V++
			}
			if !same(s.V, w.value(s)) {
				w.append([]Sample{s})
			}
		}
	}
}

func (w *world) value(s Sample) float64 { f, at, _ := w.truth.find(s); return f.points[at].V }

// known returns a sample of the last minutes that was certainly accepted.
func (w *world) known() (Sample, bool) {
	all, _ := w.truth.matching(nil)
	if len(all) == 0 {
		return Sample{}, false
	}
	f := all[w.r.IntN(len(all))]
	p := f.points[max(0, len(f.points)-1-w.r.IntN(8))]
	return Sample{f.labels, p.Point}, p.sure && p.T >= w.now-w.c.Late.Milliseconds()
}

// ---- writing

func (w *world) append(batch []Sample) {
	for attempt := 1; ; attempt++ {
		if attempt > 50 {
			w.fail("Append of the same batch has failed 50 times, although the disk works again")
		}
		mine := make([]Sample, len(batch)) // the store may not keep it, so it's destroyed afterwards
		for i, s := range batch {
			mine[i] = Sample{slices.Clone(s.Labels), s.Point}
		}
		refused, err := w.db.Append(mine)
		for i := range mine {
			for j := range mine[i].Labels {
				mine[i].Labels[j] = Label{"destroyed", "by the caller"}
			}
			mine[i].T, mine[i].V = 0, 0
		}
		if err == nil {
			if w.judge(batch, refused) {
				w.last = batch
			}
			return
		}
		w.event("Append of %d samples reports: %v", len(batch), err)
		for _, s := range batch {
			if w.reason(s) == 0 {
				w.truth.add(s, false, w.now)
			}
		}
		w.trouble("Append", err, attempt)
	}
}

// trouble decides what happens after an error: a machine without power starts again. After an
// error of the disk, the program may go on for a while, if it wants to.
func (w *world) trouble(what string, err error, attempt int) {
	switch {
	case w.disk.off:
	case !w.sick():
		w.fail("%s reports an error although the disk works: %v", what, err)
	case attempt < 4 && w.r.IntN(2) == 0:
		return
	}
	w.restart()
}

// sick says whether a sync has failed since the last start.
func (w *world) sick() bool { return w.o.Errors > 0 && w.disk.failSync == 0 }

// reason is what a sample has to be refused for, apart from the limit.
func (w *world) reason(s Sample) Reason {
	if s.T < w.now-w.c.Late.Milliseconds() {
		return TooOld
	}
	if s.T > w.now+w.c.Ahead.Milliseconds() {
		return TooNew
	}
	if f, at, found := w.truth.find(s); found && f.points[at].sure && !same(f.points[at].V, s.V) {
		return Conflict
	}
	return 0
}

// live counts the series with a sample that isn't older than age.
func (w *world) live(age time.Duration, sure bool) int {
	n := 0
	for _, f := range w.truth.series {
		for _, p := range slices.Backward(f.points) {
			if p.T < w.now-age.Milliseconds() {
				break
			}
			if p.sure || !sure {
				n++
				break
			}
		}
	}
	return n
}

// judge compares the answer of Append with the truth, sample by sample. It returns whether the
// batch contained anything new.
func (w *world) judge(batch []Sample, refused []Refusal) (fresh bool) {
	got := make([]Reason, len(batch))
	for _, r := range refused {
		if r.Index < 0 || r.Index >= len(batch) || got[r.Index] != 0 || r.Reason < TooOld || r.Reason > OverLimit {
			w.fail("Append returns an impossible refusal: %+v for a batch of %d", r, len(batch))
		}
		got[r.Index] = r.Reason
	}
	least, most := 0, 0
	if w.o.MaxSeries > 0 {
		least, most = w.live(w.c.Late, true), w.live(w.c.Late+3*w.c.Block, false)
	}
	for i, s := range batch {
		want := w.reason(s)
		if got[i] == want && want != 0 {
			w.rep.Refused++
			continue
		}
		if got[i] == OverLimit && want == 0 && w.o.MaxSeries > 0 {
			f, _, _ := w.truth.find(s)
			if f != nil && slices.ContainsFunc(f.points, func(p fact) bool {
				return p.sure && p.arrived >= w.now-w.c.Late.Milliseconds() && p.T >= w.now-w.c.Late.Milliseconds()
			}) {
				w.fail("Append refuses %v at %s because of the limit, but this series isn't new", s.Labels, clock(s.T))
			}
			if most < w.o.MaxSeries {
				w.fail("Append refuses a new series because of the limit of %d, but in the last %v there were only %d", w.o.MaxSeries, w.c.Late+3*w.c.Block, most)
			}
			w.rep.Refused++
			continue
		}
		if got[i] != want {
			w.fail("Append says %q for %v at %s = %v, but it's %q", got[i], s.Labels, clock(s.T), s.V, want)
		}
		if w.o.MaxSeries > 0 {
			if f, _, _ := w.truth.find(s); f == nil {
				if least++; least > w.o.MaxSeries {
					w.fail("Append accepts the new series %v, but there are already %d with samples of the last %v", s.Labels, w.o.MaxSeries, w.c.Late)
				}
				most++
			}
		}
		if f, at, found := w.truth.find(s); !found || !f.points[at].sure {
			fresh = true
		}
		w.truth.add(s, true, w.now)
		w.rep.Samples++
	}
	return fresh
}

func (w *world) maintain() {
	for attempt := 1; ; attempt++ {
		err := w.db.Maintain()
		if err == nil {
			w.event("Maintain")
			w.rep.Selects++
			w.compare(nil, begin-hour, w.now-(w.c.Retention+w.c.MaxBlock).Milliseconds()-1, true)
			return
		}
		w.event("Maintain reports: %v", err)
		w.trouble("Maintain", err, attempt)
	}
}

// ---- crashes

// plan decides when the next accidents happen.
func (w *world) plan() {
	if w.o.Crashes > 0 {
		w.disk.powerOff = w.disk.ops + 1 + w.r.IntN(2*w.o.Crashes)
		if w.r.IntN(4) == 0 { // soon after a start, too: starting must be repeatable
			w.disk.powerOff = w.disk.ops + 1 + w.r.IntN(8)
		}
	}
	if w.o.Errors > 0 {
		w.disk.failSync = 1 + w.r.IntN(2*w.o.Errors)
	}
}

func (w *world) restart() {
	// If the machine still has power, only the program ends, except after an error of the
	// disk: then the kernel has pages that the disk doesn't have, and the machine starts again.
	how := everything
	if w.disk.off || w.sick() {
		how = nothing
		if w.r.IntN(3) > 0 {
			how = something
		}
		w.rep.Crashes++
	}
	w.event("the machine starts again. Of what wasn't synced, %s is left", [...]string{"everything", "nothing", "a part"}[how])
	if w.sick() {
		w.rep.Errors++
	}
	w.disk = w.disk.restart(how, w.r)
	w.plan()
	w.start()
}

func (w *world) start() {
	c := w.c
	c.FS = w.disk
	db, err := w.open(c)
	if err != nil {
		w.event("Open reports: %v", err)
		if w.disk.off || w.sick() {
			w.restart()
			return
		}
		w.fail("Open reports an error although the disk works: %v", err)
	}
	w.db = db
	w.everything(false)
}

func (w *world) damage() {
	for _, s := range w.last { // whoever sees a bad end of the log can't know whether it was confirmed
		if f, at, found := w.truth.find(s); found {
			f.points[at].sure = false
		}
	}
	good := w.disk
	defer func() {
		w.disk = good
		for _, s := range w.last {
			if f, at, found := w.truth.find(s); found && same(f.points[at].V, s.V) {
				f.points[at].sure = true
			}
		}
	}()
	for range 6 {
		w.rep.Damaged++
		w.disk = good.restart(everything, w.r)
		name, at := w.disk.damage(w.r)
		w.event("one bit is wrong: file %s, byte %d", name, at)
		c := w.c
		c.FS = w.disk
		db, err := w.open(c)
		if err != nil {
			w.rep.Noticed++
			continue
		}
		if _, err := db.Select(nil, begin-hour, w.now+hour); err != nil {
			w.rep.Noticed++
			continue
		}
		w.db, db = db, w.db
		w.everything(false)
		w.db = db
	}
}

// ---- reading

func (w *world) everything(gone bool) {
	w.rep.Selects++
	w.compare(nil, begin-hour, w.now+hour, gone)
}

// look asks for a part.
func (w *world) look() {
	w.rep.Selects++
	from := w.now - w.r.Int64N(w.c.Retention.Milliseconds())
	w.compare(w.matchers(), from, from+w.r.Int64N(w.now+minute-from), false)
}

func (w *world) matchers() []Matcher {
	var m []Matcher
	for range w.r.IntN(4) {
		m = append(m, w.matcher())
	}
	return m
}

func (w *world) matcher() Matcher {
	in := w.all[w.r.IntN(len(w.all))]
	op := []string{"=", "=", "!=", "=~", "!~"}[w.r.IntN(5)]
	name := []string{"instance", "service", "status", "__name__", "a", "nosuch"}[w.r.IntN(6)]
	values := map[string][]string{
		"instance": {in.name, in.service}, "service": {in.service, "stock"}, "status": {"500", "200", ""},
		"__name__": {"requests_total", "up", "odd"}, "a": {"1", "1,b=2", ""}, "nosuch": {"", "x"},
	}[name]
	if op == "=~" || op == "!~" {
		values = append([]string{in.service + ".*", "(orders|mail)", "5..|", ".+", "ock", "up|odd"}, values...)
	}
	return Matcher{name, op, values[w.r.IntN(len(values))]}
}

// compare asks the store and the truth the same.
func (w *world) compare(m []Matcher, from, to int64, gone bool) {
	got, err := w.db.Select(m, from, to)
	if err != nil {
		w.fail("Select(%v, %s, %s) reports: %v", m, clock(from), clock(to), err)
	}
	where := fmt.Sprintf("Select(%v, %s, %s)", m, clock(from), clock(to))
	if gone {
		if len(got) > 0 {
			w.fail("%s: %v at %s should have been deleted by Maintain", where, got[0].Labels, clock(got[0].Points[0].T))
		}
		return
	}
	want, err := w.truth.matching(m)
	if err != nil {
		panic(err)
	}
	oldest := w.now - w.c.Retention.Milliseconds()  // from here on, everything has to be there
	ancient := oldest - w.c.MaxBlock.Milliseconds() // and before that, nobody cares
	index := make(map[*facts]int, len(want))
	for i, f := range want {
		index[f] = i
	}
	at := map[int]Series{}
	for i, s := range got {
		if len(s.Points) == 0 {
			w.fail("%s: %v has no points, so it shouldn't be in the answer", where, s.Labels)
		}
		if i > 0 && Compare(got[i-1].Labels, s.Labels) >= 0 {
			w.fail("%s: %v comes after %v", where, s.Labels, got[i-1].Labels)
		}
		k, ok := index[w.truth.series[s.Labels.String()]]
		if !ok {
			if s.Points[len(s.Points)-1].T < ancient {
				continue
			}
			w.fail("%s: %v doesn't belong here", where, s.Labels)
		}
		at[k] = s
	}
	for k, f := range want {
		have := at[k].Points
		for i, p := range have {
			if p.T < from || p.T > to {
				w.fail("%s: %v has a point at %s", where, f.labels, clock(p.T))
			}
			if i > 0 && have[i-1].T >= p.T {
				w.fail("%s: %v has a point at %s after the one at %s", where, f.labels, clock(p.T), clock(have[i-1].T))
			}
		}
		i := 0
		for _, p := range f.points {
			if p.T < from || p.T > to {
				continue
			}
			for i < len(have) && have[i].T < p.T {
				if have[i].T >= ancient {
					w.fail("%s: %v has a point at %s that nobody has sent, or that was refused", where, f.labels, clock(have[i].T))
				}
				i++
			}
			if i < len(have) && have[i].T == p.T {
				if !same(have[i].V, p.V) {
					w.fail("%s: %v at %s is %v, but it should be %v", where, f.labels, clock(p.T), have[i].V, p.V)
				}
				i++
			} else if p.sure && p.T >= oldest {
				w.fail("%s: %v at %s = %v is missing. It was confirmed at %s", where, f.labels, clock(p.T), p.V, clock(p.arrived))
			}
		}
		if i < len(have) && have[i].T >= ancient {
			w.fail("%s: %v has a point at %s that nobody has sent, or that was refused", where, f.labels, clock(have[i].T))
		}
	}
}

func (w *world) part() string {
	metric := []string{"requests_total", "requests_total", "memory_bytes", "up"}[w.r.IntN(4)]
	var m []string
	for range w.r.IntN(3) {
		x := w.matcher()
		if x.Name != "__name__" {
			m = append(m, fmt.Sprintf("%s%s%q", x.Name, x.Op, x.Value))
		}
	}
	s := metric
	if len(m) > 0 {
		s += "{" + strings.Join(m, ", ") + "}"
	}
	fn := ""
	switch metric {
	case "requests_total":
		fn = []string{"increase", "rate", "rate", "count_over_time"}[w.r.IntN(4)]
	default:
		fn = append(fns[2:], "")[w.r.IntN(5)]
	}
	if fn != "" {
		s = fmt.Sprintf("%s(%s[%s])", fn, s, []string{"1m", "90s", "5m", "20m", "47m", "31s"}[w.r.IntN(6)])
	}
	return s
}

func (w *world) question() string {
	by := ""
	if n := w.r.IntN(3); n > 0 {
		names := []string{"service", "status", "instance", "nosuch"}
		w.r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		by = " by (" + strings.Join(names[:n], ", ") + ")"
	}
	agg := func() string { return aggs[w.r.IntN(len(aggs))] + by + " (" + w.part() + ")" }
	switch w.r.IntN(5) {
	case 0:
		return w.part()
	case 1:
		return agg() + " / " + agg()
	}
	return agg()
}

func (w *world) ask() {
	q := Query{Expr: w.question(), Step: []int64{15 * second, minute, 5 * minute, 7*minute + 1}[w.r.IntN(4)]}
	// The longest window and the lookback have to lie in the time that's still there.
	room := w.c.Retention.Milliseconds() - 53*minute
	q.End = w.now - w.r.Int64N(room)
	q.Start = q.End - w.r.Int64N(min(60*q.Step, room-(w.now-q.End))+1)
	want, err := w.truth.query(q)
	if err != nil {
		panic(fmt.Sprintf("%s: %v", q.Expr, err))
	}
	if want.open {
		return // nobody knows the right answer
	}
	refuse := false
	switch w.r.IntN(5) {
	case 0:
		q.MaxSamples = want.read + 1
	case 1:
		if refuse = want.needed > 30; refuse {
			q.MaxSamples = want.needed / 3
		}
	}
	w.rep.Queries++
	where := fmt.Sprintf("Query(%s, from %s to %s, step %v, at most %d samples)", q.Expr, clock(q.Start), clock(q.End), time.Duration(q.Step)*time.Millisecond, q.MaxSamples)
	got, err := w.db.Query(q)
	switch {
	case refuse && !errors.Is(err, ErrTooMuch):
		w.fail("%s needs %d samples, so it has to end with ErrTooMuch. It returns %v", where, want.needed, err)
	case refuse:
		return
	case err != nil:
		w.fail("%s: %v", where, err)
	}
	if text := differ(got, want.series); text != "" {
		w.fail("%s: %s", where, text)
	}
}

// differ describes the first difference between two answers. Sums may differ a little, because
// the order of additions matters for floating-point numbers.
func differ(got, want []Series) string {
	for i := range max(len(got), len(want)) {
		switch {
		case i >= len(want) || i < len(got) && Compare(got[i].Labels, want[i].Labels) < 0:
			return fmt.Sprintf("%v doesn't belong here", got[i].Labels)
		case i >= len(got) || Compare(got[i].Labels, want[i].Labels) > 0:
			return fmt.Sprintf("%v is missing", want[i].Labels)
		}
		a, b := got[i].Points, want[i].Points
		for j := range max(len(a), len(b)) {
			switch {
			case j >= len(b) || j < len(a) && a[j].T < b[j].T:
				return fmt.Sprintf("%v has a value at %s, but there shouldn't be one", want[i].Labels, clock(a[j].T))
			case j >= len(a) || a[j].T > b[j].T:
				return fmt.Sprintf("%v has no value at %s. It should be %v", want[i].Labels, clock(b[j].T), b[j].V)
			}
			x, y := a[j].V, b[j].V
			if x != y && !(math.IsNaN(x) && math.IsNaN(y)) && !(math.Abs(x-y) <= 1e-9*max(math.Abs(x), math.Abs(y))) {
				return fmt.Sprintf("%v at %s is %v, but it should be %v", want[i].Labels, clock(b[j].T), x, y)
			}
		}
	}
	return ""
}
