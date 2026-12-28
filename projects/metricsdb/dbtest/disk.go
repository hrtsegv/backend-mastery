package dbtest

import (
	"errors"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// FS is the little that a store needs from a file system. There's only one directory.
type FS interface {
	Open(name string) (File, error) // creates it if it doesn't exist
	Rename(from, to string) error
	Remove(name string) error
	List() ([]string, error) // sorted
	SyncDir() error          // makes Open, Rename and Remove permanent
}

// File is a file that only grows. Its content is safe after Sync, its name after SyncDir.
type File interface {
	Append(p []byte) error
	ReadAt(p []byte, off int64) (int, error)
	Size() int64
	Truncate(size int64) error
	Sync() error
	Close() error
}

var (
	// ErrPower is what every call returns after the power has failed.
	ErrPower = errors.New("disk: no power")
	// ErrSync is a sync that didn't work, once.
	ErrSync = errors.New("disk: input/output error")
)

// Disk is a simulated disk. What wasn't synced can be lost when the power fails, completely or
// in part. It is a relative of the one in Module 18, and it may be used by many goroutines.
type Disk struct {
	mu        sync.Mutex
	now, safe map[string]*inode
	pending   []naming

	ops      int   // calls so far that change something
	powerOff int   // the power fails during this call. 0: never
	failSync int   // the n-th Sync of a file from now on reports an error. 0: never
	written  int64 // bytes, for the write amplification
	off      bool
}

type inode struct {
	now     []byte   // what the program sees
	safe    []byte   // what's on the disk
	pending []change // done, and not on the disk yet
}

type change struct {
	off  int64
	data []byte
	cut  bool // Truncate to off
}

type naming struct {
	name string
	to   *inode // nil: the name is gone
}

// NewDisk returns an empty disk.
func NewDisk() *Disk { return &Disk{now: map[string]*inode{}, safe: map[string]*inode{}} }

// step counts a call. If the power fails in it, its change may still reach the disk.
func (d *Disk) step() error {
	if d.off {
		return ErrPower
	}
	d.ops++
	if d.ops == d.powerOff {
		d.off = true
	}
	return nil
}

func (d *Disk) after() error {
	if d.off {
		return ErrPower
	}
	return nil
}

func (d *Disk) name(n string, i *inode) {
	if i == nil {
		delete(d.now, n)
	} else {
		d.now[n] = i
	}
	d.pending = append(d.pending, naming{n, i})
}

func (d *Disk) Open(name string) (File, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.off {
		return nil, ErrPower
	}
	if i, ok := d.now[name]; ok {
		return &file{d, i}, nil
	}
	if err := d.step(); err != nil {
		return nil, err
	}
	i := &inode{}
	d.name(name, i)
	return &file{d, i}, d.after()
}

func (d *Disk) Rename(from, to string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.step(); err != nil {
		return err
	}
	i, ok := d.now[from]
	if !ok {
		return errors.New("disk: no such file: " + from)
	}
	delete(d.now, from) // one change: both names are written together, or not at all
	d.now[to] = i
	d.pending = append(d.pending, naming{from, nil}, naming{to, i})
	return d.after()
}

func (d *Disk) Remove(name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.step(); err != nil {
		return err
	}
	if _, ok := d.now[name]; !ok {
		return errors.New("disk: no such file: " + name)
	}
	d.name(name, nil)
	return d.after()
}

func (d *Disk) List() ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.off {
		return nil, ErrPower
	}
	return slices.Sorted(maps.Keys(d.now)), nil
}

func (d *Disk) SyncDir() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.step(); err != nil {
		return err
	}
	if d.off {
		return ErrPower
	}
	d.safe, d.pending = d.names(len(d.pending)), nil
	return nil
}

// names returns the files on the disk if the first n changes of a name have reached it.
func (d *Disk) names(n int) map[string]*inode {
	safe := maps.Clone(d.safe)
	for _, p := range d.pending[:n] {
		if p.to == nil {
			delete(safe, p.name)
		} else {
			safe[p.name] = p.to
		}
	}
	return safe
}

type file struct {
	d *Disk
	i *inode
}

func (f *file) Append(p []byte) error {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if err := f.d.step(); err != nil {
		return err
	}
	f.d.written += int64(len(p))
	f.i.pending = append(f.i.pending, change{off: int64(len(f.i.now)), data: slices.Clone(p)})
	f.i.now = append(f.i.now, p...)
	return f.d.after()
}

func (f *file) Truncate(size int64) error {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if err := f.d.step(); err != nil {
		return err
	}
	if size > int64(len(f.i.now)) {
		return errors.New("disk: Truncate must not make a file longer")
	}
	f.i.pending = append(f.i.pending, change{off: size, cut: true})
	f.i.now = f.i.now[:size]
	return f.d.after()
}

func (f *file) Sync() error {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if err := f.d.step(); err != nil {
		return err
	}
	if f.d.off {
		return ErrPower
	}
	if f.d.failSync > 0 {
		if f.d.failSync--; f.d.failSync == 0 {
			// Linux marks the pages as clean although they were never written. The program
			// still reads the data, the next sync reports success, and the disk has nothing.
			f.i.pending = nil
			return ErrSync
		}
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
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if f.d.off {
		return 0, ErrPower
	}
	if off >= int64(len(f.i.now)) {
		return 0, io.EOF
	}
	n := copy(p, f.i.now[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (f *file) Size() int64 {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	return int64(len(f.i.now))
}

func (f *file) Close() error { return nil }

// survives says what is left of the changes that weren't synced.
type survives int

const (
	everything survives = iota // only the program has died: the kernel still has it all
	nothing                    // the simplest model of a power failure
	something                  // the honest one: any part of it, in any order
)

// restart returns the disk as the next start of the program finds it.
func (d *Disk) restart(how survives, r *rand.Rand) *Disk {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	switch how {
	case everything:
		n = len(d.pending)
	case something:
		// Names are written in their order (a journal does that), and stop somewhere. A
		// rename consists of two changes, and it must not be cut in half.
		n = r.IntN(len(d.pending) + 1)
		if n > 0 && n < len(d.pending) && d.pending[n-1].to == nil && d.pending[n].to != nil &&
			d.pending[n-1].name != d.pending[n].name {
			n++
		}
	}
	files := d.names(n)
	next := NewDisk()
	next.written = d.written
	for _, name := range slices.Sorted(maps.Keys(files)) {
		i := files[name]
		if how == everything {
			// After a failed sync, the kernel still shows the program what the disk doesn't
			// have. The next power failure takes it away.
			copied := &inode{now: slices.Clone(i.now), safe: slices.Clone(i.safe), pending: slices.Clone(i.pending)}
			next.now[name], next.safe[name] = copied, copied
			continue
		}
		safe := slices.Clone(i.safe)
		for _, c := range i.pending {
			switch {
			case how == nothing || r.IntN(2) == 0:
				continue
			case !c.cut && r.IntN(2) == 0:
				c.data = c.data[:r.IntN(len(c.data)+1)] // torn
			}
			safe = c.apply(safe)
		}
		copied := &inode{now: slices.Clone(safe), safe: safe}
		next.now[name], next.safe[name] = copied, copied
	}
	return next
}

// size returns the number of files and their bytes.
func (d *Disk) size() (files int, bytes int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, i := range d.now {
		bytes += int64(len(i.now))
	}
	return len(d.now), bytes
}

// damage changes one bit somewhere, and says where.
func (d *Disk) damage(r *rand.Rand) (name string, at int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var total int64
	for _, i := range d.now {
		total += int64(len(i.now))
	}
	if total == 0 {
		return "", 0
	}
	at = r.Int64N(total)
	for _, name := range slices.Sorted(maps.Keys(d.now)) {
		i := d.now[name]
		if at < int64(len(i.now)) {
			i.now = slices.Clone(i.now)
			i.now[at] ^= 1 << r.IntN(8)
			i.safe, i.pending = slices.Clone(i.now), nil
			return name, at
		}
		at -= int64(len(i.now))
	}
	panic("unreachable")
}

// Dir returns a real directory as an FS, for the program that you start in the end.
func Dir(path string) (FS, error) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return nil, err
	}
	return dir(path), nil
}

type dir string

func (d dir) Open(name string) (File, error) {
	f, err := os.OpenFile(filepath.Join(string(d), name), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return osFile{f}, nil
}

func (d dir) Rename(from, to string) error {
	return os.Rename(filepath.Join(string(d), from), filepath.Join(string(d), to))
}

func (d dir) Remove(name string) error { return os.Remove(filepath.Join(string(d), name)) }

func (d dir) List() ([]string, error) {
	entries, err := os.ReadDir(string(d)) // sorted
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names, err
}

func (d dir) SyncDir() error {
	f, err := os.Open(string(d))
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

type osFile struct{ *os.File }

func (f osFile) Append(p []byte) error { _, err := f.Write(p); return err }

func (f osFile) Size() int64 {
	info, err := f.Stat()
	if err != nil {
		return 0
	}
	return info.Size()
}
