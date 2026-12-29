package sluicesim

import (
	"fmt"
	"slices"
)

// truth remembers everything that anybody was told, and compares.
type truth struct {
	w     *world
	parts []*part

	// Groups.
	booked map[int]int64          // confirmed bookmarks
	tried  map[int]int64          // the highest that anybody has tried to set
	newest int                    // generation that anybody has heard of
	owners map[int]map[int]string // generation → partition → member
	enough bool                   // no more new records
	skipOK []map[int64]bool       // handled by the group, or expired before

	// The cluster.
	versions map[uint64]string
	leaders  map[[2]int]int // partition, epoch → leader
	seen     map[int][2]uint64
	last     map[int]Described
}

type part struct {
	records   []string // by offset. "": nobody knows it yet
	offsets   map[string]int64
	writers   map[string]writer
	next      int64            // the highest offset that somebody knows, plus one
	order     map[uint64][]int // of a producer: which numbers are known, sorted
	first     int64            // of the log, as far as anybody was told
	lastWrite float64
}

type writer struct {
	producer uint64
	number   uint64
}

func newTruth(w *world) *truth {
	t := &truth{w: w, booked: map[int]int64{}, tried: map[int]int64{}, owners: map[int]map[int]string{},
		versions: map[uint64]string{}, leaders: map[[2]int]int{}, seen: map[int][2]uint64{}, last: map[int]Described{}}
	for p := range w.o.Partitions {
		t.parts = append(t.parts, &part{offsets: map[string]int64{}, writers: map[string]writer{}, order: map[uint64][]int{}})
		t.booked[p], t.tried[p] = -1, -1
		t.skipOK = append(t.skipOK, map[int64]bool{})
	}
	return t
}

func (t *truth) sure(p int) int64 { return t.parts[p].next }

func (t *truth) sent(c *producer, number uint64, record []byte) {
	t.parts[c.p].writers[string(record)] = writer{c.id, number}
}

func short(record string) string {
	for i := range record {
		if record[i] == '.' {
			return record[:i]
		}
	}
	return record
}

// know is the heart of it: from now on, this record is at this offset, for everybody and for ever.
func (t *truth) know(p int, offset int64, record, how string) {
	q := t.parts[p]
	who, sent := q.writers[record]
	if !sent {
		t.w.fail("%s: offset %d of partition %d contains %q, which nobody has written there", how, offset, p, record)
		return
	}
	if at, ok := q.offsets[record]; ok && at != offset {
		t.w.fail("%s: %s is at offset %d of partition %d. It's also at offset %d", how, short(record), offset, p, at)
		return
	}
	for int64(len(q.records)) <= offset {
		q.records = append(q.records, "")
	}
	if was := q.records[offset]; was == record {
		return
	} else if was != "" {
		t.w.fail("%s: offset %d of partition %d contains %s. Somebody was told before that it's %s", how, offset, p, short(record), short(was))
		return
	}
	q.records[offset], q.offsets[record] = record, offset
	q.next = max(q.next, offset+1)
	if t.w.o.Repeat {
		t.ordered(p, who, offset, how)
	}
}

// ordered checks that a producer's records are in the order in which it has numbered them.
func (t *truth) ordered(p int, who writer, offset int64, how string) {
	q := t.parts[p]
	numbers := q.order[who.producer]
	i, _ := slices.BinarySearch(numbers, int(who.number))
	at := func(number int) (int64, bool) {
		for r, w := range q.writers {
			if w.producer == who.producer && w.number == uint64(number) {
				o, ok := q.offsets[r]
				return o, ok
			}
		}
		return 0, false
	}
	if i > 0 {
		if o, ok := at(numbers[i-1]); ok && o > offset {
			t.w.fail("%s: P%d/%d is at offset %d of partition %d, before P%d/%d at %d", how, who.producer, who.number, offset, p, who.producer, numbers[i-1], o)
		}
	}
	if i < len(numbers) {
		if o, ok := at(numbers[i]); ok && o < offset {
			t.w.fail("%s: P%d/%d is at offset %d of partition %d, after P%d/%d at %d", how, who.producer, who.number, offset, p, who.producer, numbers[i], o)
		}
	}
	q.order[who.producer] = slices.Insert(numbers, i, int(who.number))
}

func (t *truth) confirmed(c *producer, b *batch, offset int64, by int) {
	q := t.parts[c.p]
	if offset < b.floor {
		t.w.fail("B%d confirms P%d/%d at offset %d of partition %d. When it was sent, somebody knew offset %d already",
			by, c.id, b.first, offset, c.p, b.floor-1)
		return
	}
	for i, r := range b.records {
		t.know(c.p, offset+int64(i), string(r), fmt.Sprintf("B%d confirms", by))
	}
	t.w.report.Confirmed += len(b.records)
	q.lastWrite = t.w.now
	t.w.say("B%d confirms P%d/%d to %d at offset %d of partition %d", by, c.id, b.first, b.first+uint64(len(b.records))-1, offset, c.p)
	t.wakes(t.w.servers[by-1], c.p, offset)
}

// wakes checks that a reader who is waiting for this offset hears of it soon.
func (t *truth) wakes(s *server, p int, offset int64) {
	life, halts := s.life, s.halts
	for _, id := range slices.Sorted(mapKeys(s.open)) {
		a := s.open[id]
		f, ok := a.q.(Fetch)
		if !ok || f.Partition != p || f.Offset > offset {
			continue
		}
		t.w.after(0.1, func() {
			if s.life == life && s.halts == halts && !s.busy && s.open[a.id] == a {
				t.w.fail("somebody waits at B%d for offset %d of partition %d. It was confirmed 100 ms ago, and B%d hasn't said anything", s.id, f.Offset, p, s.id)
			}
		})
	}
}

// patience checks that a reader for whom nothing comes hears that, too.
func (t *truth) patience(s *server, a *asked) {
	f, ok := a.q.(Fetch)
	if !ok {
		return
	}
	life, halts, slack := s.life, s.halts, 0.3
	t.w.after(float64(f.Wait)*tick+slack, func() {
		if s.life == life && s.halts == halts && !s.busy && s.open[a.id] == a {
			t.w.fail("a reader has asked B%d for offset %d of partition %d, and wanted to wait for %d ms. After %d ms, it still hasn't heard anything",
				s.id, f.Offset, f.Partition, f.Wait*10, f.Wait*10+int(slack*1000))
		}
	})
}

// early checks a broker's patience at the moment in which it answers.
func (t *truth) early(q *asked, a Answer) {
	f, ok := q.q.(Fetch)
	if r, is := a.Reply.(Fetched); !ok || !is || len(r.Records) > 0 {
		return
	}
	if waited := t.w.now - q.at; waited < float64(f.Wait-2)*tick {
		t.w.fail("B%d says after %.0f ms that there's nothing at offset %d of partition %d. The reader was willing to wait for %d ms",
			q.to, waited*1000, f.Offset, f.Partition, f.Wait*10)
	}
}

func (t *truth) read(p int, q Fetch, f Fetched, by int) {
	if len(f.Records) > q.Max {
		t.w.fail("B%d returns %d records, and the reader wanted %d at most", by, len(f.Records), q.Max)
	}
	if end := q.Offset + int64(len(f.Records)); f.High < end && len(f.Records) > 0 {
		t.w.fail("B%d shows records up to offset %d of partition %d, and says that they're final up to %d", by, end-1, p, f.High-1)
	}
	for i, r := range f.Records {
		t.know(p, q.Offset+int64(i), string(r), fmt.Sprintf("B%d shows", by))
	}
}

// expired checks the answer "there's no such offset".
func (t *truth) expired(p int, at int64, e OutOfRange, by int) {
	q := t.parts[p]
	switch {
	case at >= e.First:
		t.w.fail("B%d says that offset %d of partition %d doesn't exist (its log goes from %d to %d). It was next, because everything before it was known", by, at, p, e.First, e.High)
	case t.w.o.Keep == 0:
		t.w.fail("B%d has deleted partition %d up to offset %d, although everything should be kept", by, p, e.First-1)
	case e.First > q.next && e.First > int64(len(q.records)):
		t.w.fail("B%d says that partition %d begins at offset %d. Nobody has ever heard of an offset after %d", by, p, e.First, q.next-1)
	}
	q.first = max(q.first, e.First)
}

// Groups.

func (t *truth) joined(name string, j Joined) {
	if j.Generation < 1 {
		t.w.fail("%s is in generation %d. The first one is 1", name, j.Generation)
	}
	owners := t.owners[j.Generation]
	if owners == nil {
		owners = map[int]string{}
		t.owners[j.Generation] = owners
		t.w.report.Generations++
	}
	for _, p := range j.Partitions {
		if p < 0 || p >= t.w.o.Partitions {
			t.w.fail("%s gets partition %d, which doesn't exist", name, p)
		}
		if was := owners[p]; was != "" && was != name {
			t.w.fail("in generation %d, partition %d belongs to %s and to %s", j.Generation, p, was, name)
		}
		owners[p] = name
	}
	if t.newest < j.Generation {
		t.newest = j.Generation
		t.w.say("%s hears of generation %d and gets %v", name, j.Generation, j.Partitions)
	}
}

func (t *truth) committed(q Commit, newest int) {
	if q.Generation < newest {
		t.w.fail("%s of generation %d has moved the bookmark of partition %d to %d. Before it asked, somebody was in generation %d already",
			q.Member, q.Generation, q.Partition, q.Offset, newest)
	}
	t.w.say("%s moves the bookmark of partition %d to %d", q.Member, q.Partition, q.Offset)
	t.booked[q.Partition] = max(t.booked[q.Partition], q.Offset)
}

func (t *truth) positioned(p int, at, floor int64) {
	if at < floor {
		t.w.fail("the bookmark of partition %d is at %d. Before somebody asked, it was confirmed at %d", p, at, floor)
	}
	if at > t.tried[p] {
		t.w.fail("the bookmark of partition %d is at %d. Nobody has ever set it further than %d", p, at, t.tried[p])
	}
}

func (t *truth) handled(p int, at int64, n int) {
	for i := range int64(n) {
		if !t.skipOK[p][at+i] {
			t.skipOK[p][at+i] = true
			t.w.report.Handled++
		}
	}
}

func (t *truth) skipped(p int, at, to int64) {
	for ; at < to; at++ {
		if !t.skipOK[p][at] {
			t.skipOK[p][at] = true
			t.w.report.Expired++
		}
	}
}

// The cluster.

func (t *truth) described(s *server, life int, d Described) {
	w := t.w
	if len(d.Partitions) != w.o.Partitions {
		w.fail("B%d describes %d partitions. There are %d", s.id, len(d.Partitions), w.o.Partitions)
		return
	}
	text := fmt.Sprintf("%+v", d.Partitions)
	if was, ok := t.versions[d.Version]; ok && was != text {
		w.fail("B%d describes version %d as\n    %s\n  and somebody else said\n    %s", s.id, d.Version, text, was)
		return
	}
	if was := t.seen[s.id]; was[0] == uint64(life) && d.Version < was[1] {
		return // two answers have overtaken each other
	}
	t.versions[d.Version] = text
	t.seen[s.id], t.last[s.id] = [2]uint64{uint64(life), d.Version}, d
	for p, x := range d.Partitions {
		if len(x.Copies) != w.o.Copies || len(slices.Compact(slices.Sorted(slices.Values(x.Copies)))) != w.o.Copies {
			w.fail("partition %d has its copies on %v. There should be %d", p, x.Copies, w.o.Copies)
		}
		for _, b := range x.InSync {
			if !slices.Contains(x.Copies, b) {
				w.fail("partition %d: B%d is in sync, but has no copy (%+v)", p, b, x)
			}
		}
		if x.Leader == 0 {
			continue
		}
		if !slices.Contains(x.InSync, x.Leader) {
			w.fail("partition %d: B%d leads, and isn't in sync (%+v)", p, x.Leader, x)
		}
		key := [2]int{p, x.Epoch}
		was, ok := t.leaders[key]
		if ok && was != x.Leader {
			w.fail("epoch %d of partition %d has two leaders, B%d and B%d", x.Epoch, p, was, x.Leader)
		}
		if !ok {
			w.report.Leaders++
			w.say("B%d leads partition %d in epoch %d, in sync: %v", x.Leader, p, x.Epoch, x.InSync)
		}
		t.leaders[key] = x.Leader
	}
}
