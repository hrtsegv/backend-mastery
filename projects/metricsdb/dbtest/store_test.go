package dbtest

// A store that passes all levels, and errors that can be planted in it. It exists to test the
// test bench: it reads whole files, doesn't compress, has no index and holds one lock.
// Don't read it before your own version works. It shows how somebody else has divided the
// problem, and that's the part you should do yourself.

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

type store struct {
	c     Config
	plant string // the planted error

	mu     sync.Mutex
	bad    error // after an error of the disk, nobody writes any more
	head   map[string]*Series
	blocks []block // sorted by time
	wal    File
	gen    int
}

type block struct {
	from, to int64
	series   []Series
}

func (b block) name() string { return fmt.Sprintf("block-%d-%d", b.from, b.to) }

func opener(plant string) Open {
	return func(c Config) (DB, error) {
		s := &store{c: c, plant: plant, head: map[string]*Series{}}
		return s, s.recover()
	}
}

func (s *store) key(l Labels) string {
	if s.plant == "key without quotes" {
		var parts []string
		for _, x := range l {
			parts = append(parts, x.Name+"="+x.Value)
		}
		return strings.Join(parts, ",")
	}
	return l.String()
}

// ---- records: length, checksum of the length, checksum of the content, content

func record(p []byte) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(p)))
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE(b[:4])^0x5a5a5a5a) // zeros aren't a record
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE(p))
	return append(b, p...)
}

func next(b []byte) (p []byte, n int, ok bool) {
	if len(b) < 12 || crc32.ChecksumIEEE(b[:4])^0x5a5a5a5a != binary.LittleEndian.Uint32(b[4:]) {
		return nil, 0, false
	}
	n = 12 + int(binary.LittleEndian.Uint32(b))
	if n > len(b) || crc32.ChecksumIEEE(b[12:n]) != binary.LittleEndian.Uint32(b[8:]) {
		return nil, 0, false
	}
	return b[12:n], n, true
}

func text(b []byte, s string) []byte {
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

type reader struct{ b []byte }

func (r *reader) number() uint64 {
	v, n := binary.Uvarint(r.b)
	r.b = r.b[n:]
	return v
}

func (r *reader) text() string {
	n := r.number()
	s := string(r.b[:n])
	r.b = r.b[n:]
	return s
}

func encode(b []byte, s Series) []byte {
	b = binary.AppendUvarint(b, uint64(len(s.Labels)))
	for _, l := range s.Labels {
		b = text(text(b, l.Name), l.Value)
	}
	b = binary.AppendUvarint(b, uint64(len(s.Points)))
	for _, p := range s.Points {
		b = binary.AppendUvarint(b, uint64(p.T))
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(p.V))
	}
	return b
}

func (r *reader) series() (s Series) {
	for range r.number() {
		s.Labels = append(s.Labels, Label{r.text(), r.text()})
	}
	for range r.number() {
		t := int64(r.number())
		s.Points = append(s.Points, Point{t, math.Float64frombits(binary.LittleEndian.Uint64(r.b))})
		r.b = r.b[8:]
	}
	return s
}

func content(f File) ([]byte, error) {
	b := make([]byte, f.Size())
	if n, err := f.ReadAt(b, 0); err != nil && (err != io.EOF || n < len(b)) {
		return nil, err
	}
	return b, nil
}

// ---- start

func (s *store) recover() error {
	names, err := s.c.FS.List()
	if err != nil {
		return err
	}
	changed := false
	for _, n := range names {
		switch {
		case strings.HasSuffix(n, ".tmp"):
			changed = true
			if err := s.c.FS.Remove(n); err != nil {
				return err
			}
		case strings.HasPrefix(n, "block-"):
			f, err := s.c.FS.Open(n)
			if err != nil {
				return err
			}
			b, err := content(f)
			if err != nil {
				return err
			}
			p, size, ok := next(b)
			if s.plant == "no checksum for blocks" && len(b) > 12 {
				p, size, ok = b[12:], len(b), true
			}
			if !ok || size != len(b) {
				return fmt.Errorf("%s is damaged", n)
			}
			var x block
			fmt.Sscanf(n, "block-%d-%d", &x.from, &x.to)
			for r := (reader{p}); len(r.b) > 0; {
				x.series = append(x.series, r.series())
			}
			s.blocks = append(s.blocks, x)
		case strings.HasPrefix(n, "wal-"):
			var g int
			fmt.Sscanf(n, "wal-%d", &g)
			s.gen = max(s.gen, g)
		}
	}
	// A merged block makes the ones that it was made of superfluous.
	if s.plant != "both generations of blocks" {
		var keep []block
		for i, b := range s.blocks {
			if slices.ContainsFunc(s.blocks, func(o block) bool { return o.from <= b.from && b.to <= o.to && o.to-o.from > b.to-b.from }) {
				changed = true
				if err := s.c.FS.Remove(s.blocks[i].name()); err != nil {
					return err
				}
				continue
			}
			keep = append(keep, b)
		}
		s.blocks = keep
	}
	slices.SortFunc(s.blocks, func(a, b block) int { return cmp.Compare(a.from, b.from) })
	for _, n := range names {
		if strings.HasPrefix(n, "wal-") && !strings.HasSuffix(n, ".tmp") && n != walName(s.gen) {
			changed = true
			if err := s.c.FS.Remove(n); err != nil {
				return err
			}
		}
	}
	if changed {
		if err := s.c.FS.SyncDir(); err != nil {
			return err
		}
	}
	if s.gen == 0 {
		return s.rotate()
	}
	return s.replay()
}

func walName(gen int) string { return fmt.Sprintf("wal-%06d", gen) }

func (s *store) replay() (err error) {
	if s.wal, err = s.c.FS.Open(walName(s.gen)); err != nil {
		return err
	}
	b, err := content(s.wal)
	if err != nil {
		return err
	}
	first, at, ok := next(b)
	if !ok {
		return errors.New("the beginning of the log is damaged")
	}
	promised, n := binary.LittleEndian.Uint32(first), 0
	for at < len(b) {
		p, size, ok := next(b[at:])
		if !ok {
			break
		}
		for r := (reader{p}); len(r.b) > 0; {
			x := r.series()
			for _, q := range x.Points {
				covered := slices.ContainsFunc(s.blocks, func(b block) bool { return b.from <= q.T && q.T < b.to })
				if !covered || s.plant == "log and block both count" {
					s.put(x.Labels, q)
				}
			}
		}
		at += size
		n++
	}
	if n < int(promised) {
		return errors.New("the log is damaged: a part of the checkpoint is missing")
	}
	if at == len(b) {
		return nil
	}
	if s.plant != "a wrong length is the end" {
		for i := at + 1; i < len(b); i++ {
			if _, _, ok := next(b[i:]); ok {
				return fmt.Errorf("the log is damaged at %d: there are good records behind it", at)
			}
		}
	}
	if s.plant == "the torn end stays" {
		return nil
	}
	if err := s.wal.Truncate(int64(at)); err != nil {
		return err
	}
	return s.wal.Sync()
}

// ---- writing

func (s *store) put(l Labels, p Point) {
	x := s.head[s.key(l)]
	if x == nil {
		x = &Series{Labels: slices.Clone(l)}
		s.head[s.key(l)] = x
	}
	i, found := at(x.Points, p.T)
	if !found {
		x.Points = slices.Insert(x.Points, i, p)
	}
}

func at(p []Point, t int64) (int, bool) {
	return slices.BinarySearchFunc(p, t, func(p Point, t int64) int { return cmp.Compare(p.T, t) })
}

func (s *store) Append(batch []Sample) (refused []Refusal, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bad != nil && s.plant != "after an error, it goes on" {
		return nil, s.bad
	}
	now := s.c.Now()
	var rec []byte
	var undo []Sample
	for i, x := range batch {
		h := s.head[s.key(x.Labels)]
		no := func(r Reason) { refused = append(refused, Refusal{i, r}) }
		if x.T < now-s.c.Late.Milliseconds() {
			no(TooOld)
			continue
		}
		if x.T > now+s.c.Ahead.Milliseconds() && s.plant != "a sample from the future" {
			no(TooNew)
			continue
		}
		if h != nil {
			if j, found := at(h.Points, x.T); found {
				old := h.Points[j].V
				if !same(old, x.V) && s.plant != "a contradiction is no problem" && !(s.plant == "compared with ==" && old == x.V) {
					no(Conflict)
				}
				continue
			}
			if s.plant == "only at the end" && len(h.Points) > 0 && x.T < h.Points[len(h.Points)-1].T {
				no(TooOld)
				continue
			}
		}
		if s.c.MaxSeries > 0 && s.plant != "no limit" {
			if h == nil && len(s.head) >= s.c.MaxSeries || s.plant == "the limit hits everybody" && len(s.head) >= s.c.MaxSeries {
				no(OverLimit)
				continue
			}
		}
		s.put(x.Labels, x.Point)
		undo = append(undo, x)
		rec = encode(rec, Series{x.Labels, []Point{x.Point}})
	}
	if len(rec) == 0 {
		return refused, nil
	}
	if s.plant != "no sync before the answer" {
		err = errors.Join(s.wal.Append(record(rec)))
		if err == nil {
			err = s.wal.Sync()
		}
	} else {
		err = s.wal.Append(record(rec))
	}
	if err != nil {
		s.bad = err
		for _, x := range undo { // not confirmed, so nobody should read it
			h := s.head[s.key(x.Labels)]
			if h == nil {
				continue
			}
			if j, found := at(h.Points, x.T); found {
				h.Points = slices.Delete(h.Points, j, j+1)
			}
			if len(h.Points) == 0 {
				delete(s.head, s.key(x.Labels))
			}
		}
		return nil, err
	}
	return refused, nil
}

// file writes a complete file: first under another name, then safe, then renamed.
func (s *store) file(name string, b []byte) error {
	f, err := s.c.FS.Open(name + ".tmp")
	if err != nil {
		return err
	}
	if err := f.Append(b); err != nil {
		return err
	}
	if s.plant != "a block without sync" {
		if err := f.Sync(); err != nil {
			return err
		}
	}
	if err := s.c.FS.Rename(name+".tmp", name); err != nil {
		return err
	}
	if s.plant == "no sync of the directory" {
		return nil
	}
	return s.c.FS.SyncDir()
}

// rotate begins a new log with everything that's only in memory.
func (s *store) rotate() error {
	var recs []byte
	n := uint32(0)
	for _, k := range slices.Sorted(maps.Keys(s.head)) {
		recs = append(recs, record(encode(nil, *s.head[k]))...)
		n++
	}
	old := s.gen
	if err := s.file(walName(s.gen+1), append(record(binary.LittleEndian.AppendUint32(nil, n)), recs...)); err != nil {
		return err
	}
	s.gen++
	var err error
	if s.wal, err = s.c.FS.Open(walName(s.gen)); err != nil {
		return err
	}
	if old == 0 {
		return nil
	}
	if err := s.c.FS.Remove(walName(old)); err != nil {
		return err
	}
	return s.c.FS.SyncDir()
}

func (s *store) write(b block) error {
	var p []byte
	for _, x := range b.series {
		p = encode(p, x)
	}
	return s.file(b.name(), record(p))
}

func (s *store) Maintain() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bad != nil && s.plant != "after an error, it goes on" {
		return s.bad
	}
	err := s.maintain()
	if err != nil {
		s.bad = err
	}
	return err
}

func (s *store) maintain() error {
	now, size := s.c.Now(), s.c.Block.Milliseconds()
	late := s.c.Late.Milliseconds()
	if s.plant == "a block is cut too early" {
		late = 0
	}
	due := map[int64]bool{}
	for _, x := range s.head {
		for _, p := range x.Points {
			if from := p.T / size * size; from+size <= now-late {
				due[from] = true
			}
		}
	}
	var fresh []block
	for _, from := range slices.Sorted(maps.Keys(due)) {
		b := block{from: from, to: from + size}
		for _, k := range slices.Sorted(maps.Keys(s.head)) {
			x := s.head[k]
			i, _ := at(x.Points, b.from)
			j, _ := at(x.Points, b.to)
			if i < j {
				b.series = append(b.series, Series{x.Labels, slices.Clone(x.Points[i:j])})
			}
		}
		fresh = append(fresh, b)
	}
	drop := func() error {
		for k, x := range s.head {
			x.Points = slices.DeleteFunc(x.Points, func(p Point) bool { return due[p.T/size*size] })
			if len(x.Points) == 0 {
				delete(s.head, k)
			}
		}
		return s.rotate()
	}
	early := s.plant == "first the log, then the block" || s.plant == "a gap in the moment of the cut"
	if early && len(due) > 0 {
		if err := drop(); err != nil {
			return err
		}
	}
	if s.plant == "a gap in the moment of the cut" {
		s.mu.Unlock()
		time.Sleep(time.Microsecond)
		s.mu.Lock()
	}
	for _, b := range fresh {
		if err := s.write(b); err != nil {
			return err
		}
		s.blocks = slices.DeleteFunc(s.blocks, func(o block) bool { return o.name() == b.name() })
		s.blocks = append(s.blocks, b)
	}
	if !early && len(due) > 0 {
		if err := drop(); err != nil {
			return err
		}
	}
	slices.SortFunc(s.blocks, func(a, b block) int { return cmp.Compare(a.from, b.from) })
	return errors.Join(s.merge(now-s.c.Late.Milliseconds()), s.expire(now-s.c.Retention.Milliseconds()))
}

// merge makes one block of all those that lie in the same long window, once it's complete.
func (s *store) merge(until int64) error {
	long := s.c.MaxBlock.Milliseconds()
	windows := map[int64][]block{}
	for _, b := range s.blocks {
		windows[b.from/long*long] = append(windows[b.from/long*long], b)
	}
	for _, from := range slices.Sorted(maps.Keys(windows)) {
		in := windows[from]
		if from+long > until || len(in) < 2 {
			continue
		}
		out := block{from: from, to: from + long, series: s.join(in, math.MinInt64, math.MaxInt64, nil)}
		if s.plant == "merging loses the last point" {
			for i := range out.series {
				if n := len(out.series[i].Points); n > 100 {
					out.series[i].Points = out.series[i].Points[:n-1]
				}
			}
		}
		if err := s.write(out); err != nil {
			return err
		}
		for _, b := range in {
			if err := s.c.FS.Remove(b.name()); err != nil {
				return err
			}
		}
		if err := s.c.FS.SyncDir(); err != nil {
			return err
		}
		s.blocks = slices.DeleteFunc(s.blocks, func(b block) bool { return b.from/long*long == from })
		s.blocks = append(s.blocks, out)
		slices.SortFunc(s.blocks, func(a, b block) int { return cmp.Compare(a.from, b.from) })
	}
	return nil
}

func (s *store) expire(before int64) error {
	var keep []block
	for _, b := range s.blocks {
		if b.to > before && !(s.plant == "deleted by its beginning" && b.from <= before) {
			keep = append(keep, b)
			continue
		}
		if err := s.c.FS.Remove(b.name()); err != nil {
			return err
		}
	}
	if len(keep) < len(s.blocks) {
		s.blocks = keep
		return s.c.FS.SyncDir()
	}
	return nil
}

func (s *store) Close() error { return nil }

// ---- reading

// join puts the parts of each series together.
func (s *store) join(parts []block, from, to int64, ok func(Labels) bool) []Series {
	all := map[string]*Series{}
	for _, b := range parts {
		for _, x := range b.series {
			if ok != nil && !ok(x.Labels) {
				continue
			}
			i, _ := at(x.Points, from)
			j, found := at(x.Points, to)
			if found {
				j++
			}
			if i >= j {
				continue
			}
			k := s.key(x.Labels)
			if all[k] == nil {
				all[k] = &Series{Labels: x.Labels}
			}
			all[k].Points = append(all[k].Points, x.Points[i:j]...)
		}
	}
	out := make([]Series, 0, len(all))
	for _, x := range all {
		slices.SortStableFunc(x.Points, func(a, b Point) int { return cmp.Compare(a.T, b.T) })
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b Series) int { return Compare(a.Labels, b.Labels) })
	return out
}

func (s *store) Select(m []Matcher, from, to int64) ([]Series, error) {
	ok, err := compile(m)
	if err != nil {
		return nil, err
	}
	if s.plant == "a missing label never matches" {
		all := ok
		ok = func(l Labels) bool {
			for _, x := range m {
				if l.Get(x.Name) == "" {
					return false
				}
			}
			return all(l)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	head := block{}
	for _, x := range s.head {
		head.series = append(head.series, *x)
	}
	return s.join(append(slices.Clone(s.blocks), head), from, to, ok), nil
}

// Query calculates each series from left to right with two indexes, unlike the truth.
func (s *store) Query(q Query) ([]Series, error) {
	e, err := parse(q.Expr)
	if err != nil {
		return nil, err
	}
	budget := q.MaxSamples
	if budget == 0 || s.plant == "a query without a limit" {
		budget = math.MaxInt
	}
	left, err := s.side(e.left, q, &budget)
	if err != nil || e.right == nil {
		return left, err
	}
	right, err := s.side(*e.right, q, &budget)
	if err != nil {
		return nil, err
	}
	under := map[string]map[int64]float64{}
	for _, x := range right {
		under[noName(x.Labels).String()] = values(x.Points)
	}
	var out []Series
	for _, x := range left {
		l := noName(x.Labels)
		r := Series{Labels: l}
		for _, p := range x.Points {
			if v, ok := under[l.String()][p.T]; ok {
				r.Points = append(r.Points, Point{p.T, p.V / v})
			}
		}
		if len(r.Points) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

func values(p []Point) map[int64]float64 {
	m := map[int64]float64{}
	for _, x := range p {
		m[x.T] = x.V
	}
	return m
}

type sum struct{ n, total, least, most float64 }

func (s *store) side(p part, q Query, budget *int) ([]Series, error) {
	reach := p.window + Lookback.Milliseconds()
	in, err := s.Select(p.match, q.Start-reach+1, q.End)
	if err != nil {
		return nil, err
	}
	for _, x := range in {
		if *budget -= len(x.Points); *budget < 0 {
			return nil, ErrTooMuch
		}
	}
	groups := map[string]map[int64]*sum{}
	labels := map[string]Labels{}
	var out []Series
	for _, x := range in {
		l := x.Labels
		if p.fn != "" {
			l = noName(l)
		}
		r := Series{Labels: l, Points: s.steps(x.Points, p, q)}
		if len(r.Points) == 0 {
			continue
		}
		if p.agg == "" {
			out = append(out, r)
			continue
		}
		g := slices.DeleteFunc(slices.Clone(x.Labels), func(x Label) bool { return !slices.Contains(p.by, x.Name) })
		k := g.String()
		labels[k] = g
		if groups[k] == nil {
			groups[k] = map[int64]*sum{}
		}
		for _, v := range r.Points {
			a := groups[k][v.T]
			if a == nil {
				a = &sum{least: math.Inf(1), most: math.Inf(-1)}
				groups[k][v.T] = a
			}
			a.n++
			a.total += v.V
			a.least, a.most = min(a.least, v.V), max(a.most, v.V)
		}
	}
	for k, g := range groups {
		r := Series{Labels: labels[k]}
		for _, at := range slices.Sorted(maps.Keys(g)) {
			a := g[at]
			r.Points = append(r.Points, Point{at, map[string]float64{"sum": a.total, "count": a.n, "avg": a.total / a.n, "min": a.least, "max": a.most}[p.agg]})
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Series) int { return Compare(a.Labels, b.Labels) })
	return out, nil
}

func (s *store) steps(in []Point, p part, q Query) (out []Point) {
	lo, hi := 0, 0 // in[lo:hi] lies in the window
	for t := q.Start; t <= q.End; t += q.Step {
		window := p.window
		if p.fn == "" {
			window = Lookback.Milliseconds()
		}
		for hi < len(in) && in[hi].T <= t {
			hi++
		}
		for lo < hi && in[lo].T <= t-window {
			lo++
		}
		if lo == hi {
			continue
		}
		w := in[lo:hi]
		switch p.fn {
		case "":
			out = append(out, Point{t, w[len(w)-1].V})
		case "increase", "rate":
			if lo > 0 && in[lo-1].T > t-window-Lookback.Milliseconds() && s.plant != "an increase without its beginning" {
				w = in[lo-1 : hi]
			}
			if len(w) < 2 {
				continue
			}
			v := w[len(w)-1].V - w[0].V
			for i := 1; i < len(w); i++ {
				if w[i].V < w[i-1].V && s.plant != "a restart isn't noticed" {
					v += w[i-1].V
				}
			}
			if p.fn == "rate" {
				v = v * 1000 / float64(window)
			}
			out = append(out, Point{t, v})
		default:
			a := sum{least: math.Inf(1), most: math.Inf(-1)}
			for _, x := range w {
				a.n++
				a.total += x.V
				a.least, a.most = min(a.least, x.V), max(a.most, x.V)
			}
			out = append(out, Point{t, map[string]float64{"count_over_time": a.n, "avg_over_time": a.total / a.n, "min_over_time": a.least, "max_over_time": a.most}[p.fn]})
		}
	}
	return out
}
