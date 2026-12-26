// Package logkv is a small key-value store: every change is appended to a log, an index in
// memory says where the newest value of each key is, and Merge throws away old values. The
// idea is that of Bitcask. It contains eleven errors that can be switched on, so that the
// labs of Module 18 can measure which test finds which one. Without them, it's correct as
// far as we know, and that's exactly the question of the module.
package logkv

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"backend-mastery/labs/18-testing/internal/disk"
)

// Bug is an error that can be switched on.
type Bug int

const (
	None Bug = iota
	// Visible without any crash (Chapter 5).
	WrongPlace   // after a change of segment, the index points into the old one
	EmptyIsGone  // an empty value looks like a deletion
	MergeStale   // Merge brings back an old value, although there's a newer one
	MergeRevives // Merge forgets a deletion while an older file still has the value
	TenBeforeTwo // the files are read in the order 1, 10, 11, 2
	// Visible only after a power failure (Chapter 8).
	NoSync       // a change is confirmed before it's on the disk
	NoDirSync    // a new file isn't made permanent
	RenameFirst  // Merge renames its file before the content is on the disk
	MergeForgets // Merge forgets deletions as soon as it has read all files
	TailStays    // half a record at the end isn't cut off
	SyncAgain    // after a sync that failed, it simply syncs again
)

var Names = map[Bug]string{
	WrongPlace: "WrongPlace", EmptyIsGone: "EmptyIsGone", MergeStale: "MergeStale",
	MergeRevives: "MergeRevives", TenBeforeTwo: "TenBeforeTwo", NoSync: "NoSync",
	NoDirSync: "NoDirSync", RenameFirst: "RenameFirst", MergeForgets: "MergeForgets",
	TailStays: "TailStays", SyncAgain: "SyncAgain", None: "none",
}

func (b Bug) String() string { return Names[b] }

var ErrCorrupt = errors.New("logkv: a record in the middle of the log is damaged")

type place struct {
	seg  *segment
	off  int64
	size int
}

type segment struct {
	n int
	f disk.File
}

type Store struct {
	fs     disk.FS
	max    int64
	bug    Bug
	segs   []*segment // in order. The last one is being written
	index  map[string]place
	failed error // after an error while writing, nobody knows what's on the disk
}

// Open reads the log. A segment is closed when it would become larger than max bytes.
func Open(fs disk.FS, max int64, bug Bug) (*Store, error) {
	s := &Store{fs: fs, max: max, bug: bug, index: map[string]place{}}
	names, err := fs.List()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		num, ok := strings.CutSuffix(name, ".log")
		if !ok { // left over from a Merge that wasn't finished
			if err := fs.Remove(name); err != nil {
				return nil, err
			}
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil {
			return nil, err
		}
		f, err := fs.Open(name)
		if err != nil {
			return nil, err
		}
		s.segs = append(s.segs, &segment{n, f})
	}
	if bug == TenBeforeTwo {
		slices.SortFunc(s.segs, func(a, b *segment) int { return cmp.Compare(strconv.Itoa(a.n), strconv.Itoa(b.n)) })
	} else {
		slices.SortFunc(s.segs, func(a, b *segment) int { return cmp.Compare(a.n, b.n) })
	}
	for i, g := range s.segs {
		if err := s.load(g, i == len(s.segs)-1); err != nil {
			return nil, err
		}
	}
	if len(s.segs) == 0 {
		return s, s.grow()
	}
	return s, nil
}

func (s *Store) load(g *segment, last bool) error {
	end, err := each(g, func(r record, p place) {
		if r.gone || s.bug == EmptyIsGone && len(r.value) == 0 {
			delete(s.index, r.key)
		} else {
			s.index[r.key] = p
		}
	})
	if err != nil {
		return err
	}
	if end == g.f.Size() {
		return nil
	}
	if !last {
		return fmt.Errorf("%w: %d.log at %d", ErrCorrupt, g.n, end)
	}
	if s.bug == TailStays {
		return nil
	}
	if err := g.f.Truncate(end); err != nil {
		return err
	}
	return g.f.Sync()
}

// grow starts a new segment.
func (s *Store) grow() error {
	n := 1
	for _, g := range s.segs {
		n = max(n, g.n+1)
	}
	f, err := s.fs.Open(strconv.Itoa(n) + ".log")
	if err != nil {
		return err
	}
	s.segs = append(s.segs, &segment{n, f})
	if s.bug == NoDirSync {
		return nil
	}
	return s.fs.SyncDir()
}

func (s *Store) Put(key, value string) error {
	p, err := s.write(record{key: key, value: value})
	if err == nil {
		s.index[key] = p
	}
	return err
}

func (s *Store) Delete(key string) error {
	if _, ok := s.index[key]; !ok {
		return s.failed
	}
	if _, err := s.write(record{key: key, gone: true}); err != nil {
		return err
	}
	delete(s.index, key)
	return nil
}

func (s *Store) write(r record) (place, error) {
	if s.failed != nil {
		return place{}, s.failed
	}
	b := r.encode()
	g := s.segs[len(s.segs)-1]
	p := place{g, g.f.Size(), len(b)}
	if p.off > 0 && p.off+int64(len(b)) > s.max {
		if s.failed = s.grow(); s.failed != nil {
			return place{}, s.failed
		}
		g = s.segs[len(s.segs)-1]
		if s.bug == WrongPlace {
			p.off = 0
		} else {
			p = place{g, 0, len(b)}
		}
	}
	s.failed = g.f.Append(b)
	if s.failed == nil && s.bug != NoSync {
		s.failed = g.f.Sync()
		if s.bug == SyncAgain && errors.Is(s.failed, disk.ErrSync) {
			s.failed = g.f.Sync()
		}
	}
	return p, s.failed
}

func (s *Store) Get(key string) (value string, ok bool, err error) {
	p, ok := s.index[key]
	if !ok {
		return "", false, nil
	}
	b := make([]byte, p.size)
	if _, err := p.seg.f.ReadAt(b, p.off); err != nil {
		return "", false, err
	}
	r, _, err := decode(b)
	if err == nil && r.key != key {
		err = fmt.Errorf("logkv: found %q instead of %q", r.key, key)
	}
	return r.value, err == nil, err
}

// Keys returns the number of keys.
func (s *Store) Keys() int { return len(s.index) }

// Segments returns the number of files.
func (s *Store) Segments() int { return len(s.segs) }

// Merge combines the n newest closed segments into one and leaves out what's outdated.
func (s *Store) Merge(n int) error {
	if s.failed != nil {
		return s.failed
	}
	closed := s.segs[:len(s.segs)-1]
	n = min(n, len(closed))
	if n == 0 {
		return nil
	}
	first := len(closed) - n
	in := closed[first:]

	type found struct {
		r record
		p place
	}
	newest := map[string]found{}
	var order []string
	for _, g := range in {
		if _, err := each(g, func(r record, p place) {
			if _, ok := newest[r.key]; !ok {
				order = append(order, r.key)
			}
			newest[r.key] = found{r, p}
		}); err != nil {
			return err
		}
	}

	// A deletion may only be forgotten if no older file can contain the value. After a
	// crash, the files of this Merge can still be there. So only if there's just one.
	forget := first == 0 && n == 1
	switch s.bug {
	case MergeRevives:
		forget = true
	case MergeForgets:
		forget = first == 0
	}
	tmp, err := s.fs.Open("merge.tmp")
	if err != nil {
		s.failed = err
		return err
	}
	out := &segment{in[n-1].n, tmp}
	moved := map[string]place{}
	for _, key := range order {
		f := newest[key]
		live := !f.r.gone && s.index[key] == f.p
		if s.bug == MergeStale {
			live = !f.r.gone
		}
		if !live && (!f.r.gone || forget) {
			continue
		}
		b := f.r.encode()
		if live {
			moved[key] = place{out, tmp.Size(), len(b)}
		}
		if s.failed = tmp.Append(b); s.failed != nil {
			return s.failed
		}
	}
	name := strconv.Itoa(out.n) + ".log"
	steps := []func() error{tmp.Sync, func() error { return s.fs.Rename("merge.tmp", name) }, s.fs.SyncDir}
	if s.bug == RenameFirst {
		steps = []func() error{steps[1], steps[2], steps[0]}
	}
	for _, g := range in[:n-1] {
		steps = append(steps, func() error { return s.fs.Remove(strconv.Itoa(g.n) + ".log") })
	}
	for _, step := range steps {
		if s.failed = step(); s.failed != nil {
			return s.failed
		}
	}
	for key, p := range moved {
		s.index[key] = p
	}
	s.segs = slices.Replace(s.segs, first, first+n, out)
	return nil
}
