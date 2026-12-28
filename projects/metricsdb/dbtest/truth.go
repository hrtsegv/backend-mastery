package dbtest

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// truth is the model that a store is compared with: everything in maps and slices, no disk, no
// index, no speed. It is the specification of the answers. Read it, but don't build a store
// like this.
type truth struct {
	series map[string]*facts
}

type facts struct {
	labels Labels
	points []fact // sorted by time
}

// fact is a sample that was accepted. If it isn't sure, nobody knows whether it was: the store
// has reported an error, or it has crashed before it could answer.
type fact struct {
	Point
	sure    bool
	arrived int64 // when it was accepted
}

func newTruth() *truth { return &truth{series: map[string]*facts{}} }

func (t *truth) find(s Sample) (f *facts, at int, found bool) {
	f = t.series[s.Labels.String()]
	if f == nil {
		return nil, 0, false
	}
	at, found = slices.BinarySearchFunc(f.points, s.T, func(p fact, t int64) int { return cmp.Compare(p.T, t) })
	return f, at, found
}

func (t *truth) add(s Sample, sure bool, now int64) {
	f, at, found := t.find(s)
	if found {
		if sure && !f.points[at].sure {
			f.points[at].sure, f.points[at].arrived = true, now
		}
		return
	}
	if f == nil {
		f = &facts{labels: slices.Clone(s.Labels)}
		t.series[s.Labels.String()] = f
	}
	f.points = slices.Insert(f.points, at, fact{Point: s.Point, sure: sure, arrived: now})
}

// forget throws away what's too old to be asked for.
func (t *truth) forget(before int64) {
	for k, f := range t.series {
		n := sort.Search(len(f.points), func(i int) bool { return f.points[i].T >= before })
		if f.points = slices.Delete(f.points, 0, n); len(f.points) == 0 {
			delete(t.series, k)
		}
	}
}

func same(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }

// ---- which series match?

func compile(m []Matcher) (func(Labels) bool, error) {
	var all []func(Labels) bool
	for _, m := range m {
		switch m.Op {
		case "=":
			all = append(all, func(l Labels) bool { return l.Get(m.Name) == m.Value })
		case "!=":
			all = append(all, func(l Labels) bool { return l.Get(m.Name) != m.Value })
		case "=~", "!~":
			re, err := regexp.Compile("^(?s:" + m.Value + ")$")
			if err != nil {
				return nil, err
			}
			all = append(all, func(l Labels) bool { return re.MatchString(l.Get(m.Name)) == (m.Op == "=~") })
		default:
			return nil, fmt.Errorf("unknown operator %q", m.Op)
		}
	}
	return func(l Labels) bool {
		for _, f := range all {
			if !f(l) {
				return false
			}
		}
		return true
	}, nil
}

func (t *truth) matching(m []Matcher) ([]*facts, error) {
	ok, err := compile(m)
	if err != nil {
		return nil, err
	}
	var found []*facts
	for _, f := range t.series {
		if ok(f.labels) {
			found = append(found, f)
		}
	}
	slices.SortFunc(found, func(a, b *facts) int { return Compare(a.labels, b.labels) })
	return found, nil
}

// ---- the language

// expr is a parsed expression. This is the whole grammar:
//
//	expr     = part [ "/" part ]
//	part     = agg [ "by" "(" name { "," name } ")" ] "(" series ")" | series
//	series   = fn "(" selector "[" duration "]" ")" | selector
//	selector = name [ "{" name op string { "," name op string } "}" ]
//	agg      = "sum" | "min" | "max" | "avg" | "count"
//	fn       = "increase" | "rate" | "min_over_time" | "max_over_time" | "avg_over_time" | "count_over_time"
//	op       = "=" | "!=" | "=~" | "!~"
type expr struct {
	left  part
	right *part // divided by
}

type part struct {
	agg    string // "" if there is none
	by     []string
	fn     string // "" if there is none
	match  []Matcher
	window int64 // milliseconds
}

var (
	aggs = []string{"sum", "min", "max", "avg", "count"}
	fns  = []string{"increase", "rate", "min_over_time", "max_over_time", "avg_over_time", "count_over_time"}
)

type parser struct{ rest string }

func parse(s string) (e expr, err error) {
	p := &parser{s}
	defer func() {
		if r := recover(); r != nil {
			msg, ok := r.(syntax)
			if !ok {
				panic(r)
			}
			err = fmt.Errorf("%s, before %q", string(msg), p.rest)
		}
	}()
	e.left = p.part()
	if p.take("/") {
		r := p.part()
		e.right = &r
	}
	p.space()
	if p.rest != "" {
		panic(syntax("the end was expected"))
	}
	return e, nil
}

type syntax string

func (p *parser) space() { p.rest = strings.TrimLeft(p.rest, " \t\n") }

func (p *parser) take(token string) bool {
	p.space()
	if !strings.HasPrefix(p.rest, token) {
		return false
	}
	p.rest = p.rest[len(token):]
	return true
}

func (p *parser) must(token string) {
	if !p.take(token) {
		panic(syntax(fmt.Sprintf("%q was expected", token)))
	}
}

func (p *parser) word() string {
	p.space()
	n := 0
	for n < len(p.rest) && (p.rest[n] == '_' || p.rest[n] >= 'a' && p.rest[n] <= 'z' || p.rest[n] >= 'A' && p.rest[n] <= 'Z' || n > 0 && p.rest[n] >= '0' && p.rest[n] <= '9') {
		n++
	}
	if n == 0 {
		panic(syntax("a name was expected"))
	}
	w := p.rest[:n]
	p.rest = p.rest[n:]
	return w
}

func (p *parser) part() (out part) {
	w := p.word()
	if !slices.Contains(aggs, w) {
		p.series(&out, w)
		return out
	}
	out.agg = w
	if p.take("by") {
		p.must("(")
		for {
			out.by = append(out.by, p.word())
			if !p.take(",") {
				break
			}
		}
		p.must(")")
	}
	p.must("(")
	p.series(&out, p.word())
	p.must(")")
	return out
}

func (p *parser) series(out *part, w string) {
	if !slices.Contains(fns, w) {
		p.selector(out, w)
		return
	}
	out.fn = w
	p.must("(")
	p.selector(out, p.word())
	p.must("[")
	p.space()
	end := strings.IndexByte(p.rest, ']')
	if end < 0 {
		panic(syntax("a duration was expected"))
	}
	d, err := time.ParseDuration(p.rest[:end])
	if err != nil || d < time.Millisecond {
		panic(syntax("a duration was expected"))
	}
	out.window, p.rest = d.Milliseconds(), p.rest[end:]
	p.must("]")
	p.must(")")
}

func (p *parser) selector(out *part, metric string) {
	out.match = []Matcher{{"__name__", "=", metric}}
	if !p.take("{") || p.take("}") {
		return
	}
	for {
		m := Matcher{Name: p.word()}
		for _, op := range []string{"=~", "!~", "!=", "="} {
			if p.take(op) {
				m.Op = op
				break
			}
		}
		if m.Op == "" {
			panic(syntax("an operator was expected"))
		}
		p.space()
		quoted, err := strconv.QuotedPrefix(p.rest)
		if err != nil {
			panic(syntax("a string was expected"))
		}
		m.Value, _ = strconv.Unquote(quoted)
		p.rest = p.rest[len(quoted):]
		out.match = append(out.match, m)
		if !p.take(",") {
			break
		}
	}
	p.must("}")
}

// ---- the answers

// answer is what the truth says to a question.
type answer struct {
	series []Series
	open   bool // somewhere in it, nobody knows whether a sample exists
	needed int  // samples inside the windows, each counted once
	read   int  // samples between the first and the last one that could matter
}

func (t *truth) query(q Query) (answer, error) {
	e, err := parse(q.Expr)
	if err != nil {
		return answer{}, err
	}
	a, err := t.part(e.left, q)
	if err != nil || e.right == nil {
		return a, err
	}
	b, err := t.part(*e.right, q)
	if err != nil {
		return answer{}, err
	}
	out := answer{open: a.open || b.open, needed: a.needed + b.needed, read: a.read + b.read}
	for _, x := range a.series {
		i := slices.IndexFunc(b.series, func(s Series) bool { return Compare(noName(s.Labels), noName(x.Labels)) == 0 })
		if i < 0 {
			continue
		}
		under := map[int64]float64{}
		for _, p := range b.series[i].Points {
			under[p.T] = p.V
		}
		s := Series{Labels: noName(x.Labels)}
		for _, p := range x.Points {
			if v, ok := under[p.T]; ok {
				s.Points = append(s.Points, Point{p.T, p.V / v}) // x/0 is what Go says: ±Inf, or NaN
			}
		}
		if len(s.Points) > 0 {
			out.series = append(out.series, s)
		}
	}
	return out, nil
}

func noName(l Labels) Labels {
	return slices.DeleteFunc(slices.Clone(l), func(x Label) bool { return x.Name == "__name__" })
}

func (t *truth) part(p part, q Query) (answer, error) {
	found, err := t.matching(p.match)
	if err != nil {
		return answer{}, err
	}
	reach := p.window + Lookback.Milliseconds()
	var out answer
	type group struct {
		labels Labels
		values map[int64][]float64
	}
	groups := map[string]*group{}
	for _, f := range found {
		used := map[int64]bool{}
		s := Series{Labels: f.labels}
		if p.fn != "" {
			s.Labels = noName(f.labels)
		}
		for _, x := range f.points {
			if x.T > q.Start-reach && x.T <= q.End {
				out.read++
				out.open = out.open || !x.sure
			}
		}
		for at := q.Start; at <= q.End; at += q.Step {
			if v, ok := value(f.points, p, at, used); ok {
				s.Points = append(s.Points, Point{at, v})
			}
		}
		out.needed += len(used)
		if len(s.Points) == 0 {
			continue
		}
		if p.agg == "" {
			out.series = append(out.series, s)
			continue
		}
		var labels Labels
		for _, x := range f.labels {
			if slices.Contains(p.by, x.Name) {
				labels = append(labels, x)
			}
		}
		g := groups[labels.String()]
		if g == nil {
			g = &group{labels, map[int64][]float64{}}
			groups[labels.String()] = g
		}
		for _, x := range s.Points {
			g.values[x.T] = append(g.values[x.T], x.V)
		}
	}
	for _, g := range groups {
		s := Series{Labels: g.labels}
		for at := q.Start; at <= q.End; at += q.Step {
			if v := g.values[at]; len(v) > 0 {
				s.Points = append(s.Points, Point{at, reduce(p.agg, v)})
			}
		}
		out.series = append(out.series, s)
	}
	slices.SortFunc(out.series, func(a, b Series) int { return Compare(a.Labels, b.Labels) })
	return out, nil
}

// value is one series at one moment.
func value(points []fact, p part, at int64, used map[int64]bool) (float64, bool) {
	// The samples up to this moment, and the ones in the window (at-window, at].
	upTo := func(t int64) int { return sort.Search(len(points), func(i int) bool { return points[i].T > t }) }
	end := upTo(at)
	if p.fn == "" {
		if end == 0 || points[end-1].T <= at-Lookback.Milliseconds() {
			return 0, false
		}
		used[points[end-1].T] = true
		return points[end-1].V, true
	}
	begin := upTo(at - p.window)
	in := points[begin:end]
	if len(in) == 0 {
		return 0, false
	}
	for _, x := range in {
		used[x.T] = true
	}
	switch p.fn {
	case "increase", "rate":
		// The last sample before the window is where counting begins, unless it's too old.
		// Without it, the first one in the window is.
		if begin > 0 && points[begin-1].T > at-p.window-Lookback.Milliseconds() {
			in = points[begin-1 : end]
			used[in[0].T] = true
		}
		if len(in) < 2 {
			return 0, false
		}
		sum := 0.0
		for i := 1; i < len(in); i++ {
			if in[i].V >= in[i-1].V {
				sum += in[i].V - in[i-1].V
			} else {
				sum += in[i].V // it has started again, from 0
			}
		}
		if p.fn == "rate" {
			sum /= float64(p.window) / 1000
		}
		return sum, true
	}
	v := make([]float64, len(in))
	for i, x := range in {
		v[i] = x.V
	}
	return reduce(strings.TrimSuffix(p.fn, "_over_time"), v), true
}

func reduce(how string, v []float64) float64 {
	switch how {
	case "min":
		return slices.Min(v)
	case "max":
		return slices.Max(v)
	case "count":
		return float64(len(v))
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	if how == "avg" {
		sum /= float64(len(v))
	}
	return sum
}
