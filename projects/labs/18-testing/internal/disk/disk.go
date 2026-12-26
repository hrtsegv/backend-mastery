// Package disk contains a disk that forgets: what wasn't synced can be lost when the power
// fails, completely or in part, and a sync can report an error. It's what the tests of
// Module 18 use in place of a real file system.
package disk

import (
	"errors"
	"io"
	"maps"
	"math/rand/v2"
	"slices"
)

// FS is the little that a store needs from a file system. There's only one directory.
type FS interface {
	Open(name string) (File, error) // creates it if it doesn't exist
	Rename(from, to string) error
	Remove(name string) error
	List() ([]string, error)
	SyncDir() error // makes Open, Rename and Remove permanent
}

type File interface {
	Append(p []byte) error
	ReadAt(p []byte, off int64) (int, error)
	Size() int64
	Truncate(size int64) error
	Sync() error
}

var (
	// ErrPower is what every call returns after the power has failed.
	ErrPower = errors.New("disk: no power")
	// ErrSync is a sync that didn't work, once.
	ErrSync = errors.New("disk: input/output error")
)

// change is something that the program has done and that isn't on the disk yet.
type change struct {
	off  int64
	data []byte
	cut  bool // Truncate to off
}

type inode struct {
	now     []byte // what the program sees
	safe    []byte // what's on the disk
	pending []change
}

type naming struct {
	name string
	to   *inode // nil: the name is gone
}

// Sim is the simulated disk.
type Sim struct {
	now, safe map[string]*inode
	pending   []naming

	Ops      int // calls so far that change something
	PowerOff int // the power fails during this call. 0: never
	FailSync int // the n-th Sync of a file reports an error. 0: never
	syncs    int
	off      bool
}

func New() *Sim { return &Sim{now: map[string]*inode{}, safe: map[string]*inode{}} }

// step counts a call. If the power fails in it, its change may still reach the disk.
func (s *Sim) step() error {
	if s.off {
		return ErrPower
	}
	s.Ops++
	if s.Ops == s.PowerOff {
		s.off = true
	}
	return nil
}

func (s *Sim) after() error {
	if s.off {
		return ErrPower
	}
	return nil
}

func (s *Sim) name(n string, i *inode) {
	if i == nil {
		delete(s.now, n)
	} else {
		s.now[n] = i
	}
	s.pending = append(s.pending, naming{n, i})
}

func (s *Sim) Open(name string) (File, error) {
	if s.off {
		return nil, ErrPower
	}
	if i, ok := s.now[name]; ok {
		return &file{s, i}, nil
	}
	if err := s.step(); err != nil {
		return nil, err
	}
	i := &inode{}
	s.name(name, i)
	return &file{s, i}, s.after()
}

func (s *Sim) Rename(from, to string) error {
	if err := s.step(); err != nil {
		return err
	}
	i, ok := s.now[from]
	if !ok {
		return errors.New("disk: no such file: " + from)
	}
	// One change, so both names are written together or not at all.
	delete(s.now, from)
	s.now[to] = i
	s.pending = append(s.pending, naming{from, nil}, naming{to, i})
	return s.after()
}

func (s *Sim) Remove(name string) error {
	if err := s.step(); err != nil {
		return err
	}
	s.name(name, nil)
	return s.after()
}

func (s *Sim) List() ([]string, error) {
	if s.off {
		return nil, ErrPower
	}
	names := make([]string, 0, len(s.now))
	for n := range s.now {
		names = append(names, n)
	}
	slices.Sort(names) // so that a run can be repeated
	return names, nil
}

func (s *Sim) SyncDir() error {
	if err := s.step(); err != nil {
		return err
	}
	if s.off {
		return ErrPower
	}
	s.safe, s.pending = s.names(len(s.pending)), nil
	return nil
}

// names returns the files on the disk if the first n changes of a name have reached it.
func (s *Sim) names(n int) map[string]*inode {
	safe := maps.Clone(s.safe)
	for _, p := range s.pending[:n] {
		if p.to == nil {
			delete(safe, p.name)
		} else {
			safe[p.name] = p.to
		}
	}
	return safe
}

type file struct {
	s *Sim
	i *inode
}

func (f *file) Append(p []byte) error {
	if err := f.s.step(); err != nil {
		return err
	}
	f.i.pending = append(f.i.pending, change{off: int64(len(f.i.now)), data: slices.Clone(p)})
	f.i.now = append(f.i.now, p...)
	return f.s.after()
}

func (f *file) Truncate(size int64) error {
	if err := f.s.step(); err != nil {
		return err
	}
	f.i.pending = append(f.i.pending, change{off: size, cut: true})
	f.i.now = f.i.now[:size]
	return f.s.after()
}

func (f *file) Sync() error {
	if err := f.s.step(); err != nil {
		return err
	}
	if f.s.off {
		return ErrPower
	}
	f.s.syncs++
	if f.s.syncs == f.s.FailSync {
		// Linux marks the pages as clean although they were never written. The program
		// still reads the data, the next sync reports success, and the disk has nothing.
		f.i.pending = nil
		return ErrSync
	}
	for _, c := range f.i.pending {
		f.i.safe = c.apply(f.i.safe)
	}
	f.i.pending = nil
	return nil
}

func (c change) apply(to []byte) []byte {
	if c.cut {
		return to[:min(c.off, int64(len(to)))]
	}
	if need := c.off + int64(len(c.data)); int64(len(to)) < need {
		to = append(to, make([]byte, need-int64(len(to)))...) // a gap contains zeros
	}
	copy(to[c.off:], c.data)
	return to
}

func (f *file) ReadAt(p []byte, off int64) (int, error) {
	if f.s.off {
		return 0, ErrPower
	}
	if off >= int64(len(f.i.now)) {
		return 0, io.EOF
	}
	n := copy(p, f.i.now[off:])
	if n < len(p) {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

func (f *file) Size() int64 { return int64(len(f.i.now)) }

// Survives says what is left of the changes that weren't synced.
type Survives int

const (
	Everything Survives = iota // only the program has died: the kernel still has it all
	Nothing                    // the simplest model of a power failure
	Something                  // the honest one: any part of it, in any order
)

// Restart returns the disk as the next start of the program finds it. The old one stays as it
// is, so one crash can be tried with several outcomes.
func (s *Sim) Restart(how Survives, rnd *rand.Rand) *Sim {
	n := 0
	switch how {
	case Everything:
		n = len(s.pending)
	case Something:
		// Names are written in their order (a journal does that), and stop somewhere. A
		// rename consists of two changes, and it must not be cut in half.
		n = rnd.IntN(len(s.pending) + 1)
		if n > 0 && n < len(s.pending) && s.pending[n-1].to == nil && s.pending[n].to != nil {
			n++
		}
	}
	files := s.names(n)
	next := New()
	for _, name := range sorted(files) {
		i := files[name]
		safe := slices.Clone(i.safe)
		for _, c := range i.pending {
			switch {
			case how == Everything:
			case how == Nothing || rnd.IntN(2) == 0:
				continue
			case !c.cut && rnd.IntN(2) == 0:
				c.data = c.data[:rnd.IntN(len(c.data)+1)] // torn
			}
			safe = c.apply(safe)
		}
		copied := &inode{now: slices.Clone(safe), safe: safe}
		next.now[name], next.safe[name] = copied, copied
	}
	return next
}

func sorted(m map[string]*inode) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
