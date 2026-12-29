package sluicesim

import (
	"fmt"
	"slices"
)

// finish waits until everything works again, takes one more machine away, and reads everything.
func (w *world) finish() {
	w.settle("the repair")
	if w.o.Copies > 1 && !w.one && w.problem == nil {
		// Whatever was confirmed has to survive one machine, also now.
		leads := make([]int, len(w.servers)+1)
		for _, x := range w.newest().Partitions {
			leads[x.Leader]++
		}
		w.lose(w.servers[slices.Index(leads, slices.Max(leads[1:]))-1])
		w.truth.enough = false
		w.settle("the loss of one broker")
	}
	w.audit()
}

// newest is the latest description of the cluster that anybody has.
func (w *world) newest() (d Described) {
	for _, s := range w.servers {
		if x, ok := w.truth.last[s.id]; ok && s.up && (d.Partitions == nil || x.Version > d.Version) {
			d = x
		}
	}
	if d.Partitions == nil {
		d.Partitions = make([]Partition, w.o.Partitions)
	}
	return d
}

func (w *world) settle(what string) {
	begin := w.now
	missing := ""
	for w.now < begin+patience && w.problem == nil {
		w.until(w.now + 0.1)
		if missing = w.missing(begin); missing == "" {
			if w.truth.enough {
				return
			}
			w.truth.enough = true // producers may finish what they've begun
		}
	}
	if w.problem == nil {
		w.fail("%.0f s after %s, %s", patience, what, missing)
	}
}

// missing says what doesn't work yet.
func (w *world) missing(begin float64) string {
	for p, x := range w.newest().Partitions {
		if x.Leader == 0 || !w.servers[x.Leader-1].up {
			return fmt.Sprintf("partition %d has no leader that's alive: %+v", p, x)
		}
		for _, b := range x.Copies {
			if w.o.Producers > 0 && !w.servers[b-1].gone && !slices.Contains(x.InSync, b) {
				return fmt.Sprintf("the copy of partition %d on B%d still isn't in sync: %+v", p, b, x)
			}
		}
	}
	for p, q := range w.truth.parts {
		if w.o.Producers > 0 && q.lastWrite <= begin {
			return fmt.Sprintf("nothing could be written into partition %d", p)
		}
	}
	for _, c := range w.clients {
		if w.o.Repeat && w.truth.enough && len(c.flying) > 0 {
			return fmt.Sprintf("P%d still can't write number %d into partition %d, after %d attempts", c.id, c.flying[0].first, c.p, c.flying[0].tries)
		}
	}
	if w.o.Members > 0 {
		for p, q := range w.truth.parts {
			for o := range q.next {
				if !w.truth.skipOK[p][o] {
					return fmt.Sprintf("the group has never handled offset %d of partition %d (its bookmark is at %d)", o, p, w.truth.booked[p])
				}
			}
		}
	}
	return ""
}

// audit reads all partitions from the beginning.
func (w *world) audit() {
	if w.o.Producers == 0 {
		return
	}
	w.after(1, func() {}) // whatever is on its way still arrives
	w.until(w.now + 1)
	var readers []*reader
	for p, q := range w.truth.parts {
		q.first = 0
		r := &reader{w: w, p: p}
		readers = append(readers, r)
		r.read()
	}
	for end := w.now + patience; w.now < end && w.problem == nil; w.until(w.now + 0.1) {
		if !slices.ContainsFunc(readers, func(r *reader) bool { return r.at < w.truth.sure(r.p) }) {
			break
		}
	}
	for _, r := range readers {
		q := w.truth.parts[r.p]
		if w.problem != nil {
			return
		}
		if r.at < q.next {
			w.fail("offset %d of partition %d can't be read any more. It was confirmed: %s", r.at, r.p, short(q.records[r.at]))
			return
		}
		var kept int64
		for _, x := range q.records[q.first:] {
			kept += int64(len(x))
		}
		if q.first > 0 && kept < w.o.Keep {
			w.fail("partition %d begins at offset %d. Only %d bytes of records are left, and %d should be", r.p, q.first, kept, w.o.Keep)
		}
		if most := w.o.Keep + 3*segmentBytes; w.o.Keep > 0 && kept > most {
			w.fail("partition %d still has %d bytes of records. %d should be kept, and a file has %d", r.p, kept, w.o.Keep, segmentBytes)
		}
	}
}
