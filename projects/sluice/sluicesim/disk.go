package sluicesim

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// FS is the little that a log needs from a file system: the same interface as in P4.1. There's only
// one directory.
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

// Disk is a simulated disk, the one from P4.1 without its mutex. What wasn't synced can be lost when
// the power fails, completely or in part.
type Disk struct {
	now, safe map[string]*inode
	pending   []naming

	ops      int // calls so far that change something
	powerOff int // the power fails during this call. 0: never
	failSync int // the n-th Sync of a file from now on reports an error. 0: never
	syncs    int // finished, since somebody looked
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
	if d.off {
		return nil, ErrPower
	}
	return slices.Sorted(maps.Keys(d.now)), nil
}

func (d *Disk) SyncDir() error {
	if err := d.step(); err != nil {
		return err
	}
	if d.off {
		return ErrPower
	}
	d.safe, d.pending = d.names(len(d.pending)), nil
	d.syncs++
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
	if err := f.d.step(); err != nil {
		return err
	}
	f.i.pending = append(f.i.pending, change{off: int64(len(f.i.now)), data: slices.Clone(p)})
	f.i.now = append(f.i.now, p...)
	return f.d.after()
}

func (f *file) Truncate(size int64) error {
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
	f.d.syncs++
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
	if how == everything { // including what the kernel hasn't written yet
		return &Disk{now: d.now, safe: d.safe, pending: d.pending}
	}
	n := 0
	if how == something {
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
	for _, name := range slices.Sorted(maps.Keys(files)) {
		i := files[name]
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

// RecordSyncs is the name of an environment variable with a path. If it's set, Dir writes into this
// file what's safe after each Sync and SyncDir, and looks for trouble in a file next to it. This is
// how sluicereal can take the power away from a process that's only been killed.
const RecordSyncs = "SLUICE_RECORD_SYNCS"

// Dir returns a real directory as an FS, for the program that you start in the end.
func Dir(path string) (FS, error) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return nil, err
	}
	d := dir{path: path}
	if r := os.Getenv(RecordSyncs); r != "" {
		f, err := os.OpenFile(r, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		d.record = f
	}
	return d, nil
}

type dir struct {
	path   string
	record *os.File // nil: nobody wants to know
}

// Trouble is what can be written into the file next to the record: "slow 300ms" lets every Sync
// last longer while the file is there, "lie" lets it do nothing and say that it's done, "fail" lets
// the next one fail, and "full" every Append.
func (d dir) trouble() (what string, arg time.Duration) {
	if d.record == nil {
		return "", 0
	}
	path := d.record.Name() + ".trouble"
	p, err := os.ReadFile(path)
	if err != nil {
		return "", 0
	}
	what, rest, _ := strings.Cut(strings.TrimSpace(string(p)), " ")
	if what == "fail" {
		os.Remove(path)
	}
	arg, _ = time.ParseDuration(rest)
	return what, arg
}

func (d dir) Open(name string) (File, error) {
	f, err := os.OpenFile(filepath.Join(d.path, name), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if d.record != nil && info.Size() == 0 { // there may have been another one with this name
		fmt.Fprintf(d.record, "file 0 %s\n", name)
	}
	return &osFile{File: f, d: d, name: name, size: info.Size(), safe: info.Size()}, nil
}

func (d dir) Rename(from, to string) error {
	return os.Rename(filepath.Join(d.path, from), filepath.Join(d.path, to))
}

func (d dir) Remove(name string) error { return os.Remove(filepath.Join(d.path, name)) }

func (d dir) List() ([]string, error) {
	entries, err := os.ReadDir(d.path) // sorted
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names, err
}

func (d dir) SyncDir() error {
	var names []string
	if d.record != nil {
		names, _ = d.List()
	}
	f, err := os.Open(d.path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return err
	}
	if d.record != nil {
		_, err = fmt.Fprintf(d.record, "dir %s\n", strings.Join(names, " "))
	}
	return err
}

// osFile remembers its size, because asking for it is a system call.
type osFile struct {
	*os.File
	d    dir
	name string
	size int64
	safe int64 // after the last Sync that worked
}

func (f *osFile) Append(p []byte) error {
	if f.d.record != nil {
		if what, _ := f.d.trouble(); what == "full" {
			return syscall.ENOSPC
		}
	}
	n, err := f.Write(p)
	f.size += int64(n)
	return err
}

func (f *osFile) Truncate(size int64) error {
	err := f.File.Truncate(size)
	if err == nil {
		f.size = size
	}
	return err
}

func (f *osFile) Sync() error {
	if f.d.record == nil {
		return f.File.Sync()
	}
	size := f.size
	switch what, d := f.d.trouble(); what {
	case "slow":
		time.Sleep(d)
	case "lie":
		return nil
	case "fail": // the kernel forgets what it couldn't write. The next Sync will say that everything is fine
		fmt.Fprintf(f.d.record, "hole %d %s\n", f.safe, f.name)
		return ErrSync
	}
	if err := f.File.Sync(); err != nil {
		return err
	}
	f.safe = size
	_, err := fmt.Fprintf(f.d.record, "file %d %s\n", size, f.name)
	return err
}

func (f *osFile) Size() int64 { return f.size }
