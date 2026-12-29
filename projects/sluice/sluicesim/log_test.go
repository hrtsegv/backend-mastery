package sluicesim

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"slices"
	"strings"
)

// SPOILER. This is the log of the broker with which the bench is tested. Don't read it before your
// own has passed: it shows how somebody else has divided the problem.

// broken contains the errors that the bench has to find. Each one switches off one line.
type broken struct {
	// the log
	noSync, noDirSync, noCut, noChecksum, ignoreError, finishesFirst bool
	trustAfterStart, keepsLess, deletesNewestFirst                   bool
	// consumers
	staleCommit, commitEarly, twoOwners, noExpiry, answersEmpty, neverWakes, forgetsReader, blocks bool
	// the controller
	ownOpinion, sameEpoch, keepsDead, oldLife bool
	// replication
	ackAlone, ackMajority, shrinksAlone, shrinksToOne, addsUncounted, addsBehind, unclean               bool
	cutToHigh, noTruncate, followerNoSync, showsAll, refusesUnknown, oldAnswers, oldEpochs, oldProgress bool
	// producers
	noMemory, memoryNotRebuilt, memoryNotKept, repeatsAtOnce, takesGaps, memoryNotCut bool
}

// block is what a producer sends, and what's in the files. Without records, it's a memory: what is
// known about the producers at the beginning of a file.
type block struct {
	epoch    int
	base     int64
	producer uint64
	first    uint64
	records  [][]byte
	memory   []byte
	time     int64 // only in format 2
}

func (b *entry) end() int64 { return b.base + int64(b.n) }

// entry says where a batch is.
type entry struct {
	base  int64
	n     int
	epoch int
	at    int64 // in the file
	size  int
	bytes int64 // of records
}

type segment struct {
	base    int64
	name    string
	f       File
	entries []entry // a dense index in memory. Yours is sparse, and in a file
	bytes   int64
}

// producerState is what a broker remembers of one producer: its last five batches.
type producerState struct {
	last    []sentBatch
	touched int // tick
}

type sentBatch struct {
	first  uint64
	n      int
	offset int64
}

func (s *producerState) next() uint64 {
	b := s.last[len(s.last)-1]
	return b.first + uint64(b.n)
}

type partitionLog struct {
	broken
	fs       FS
	p        int
	max      int64 // bytes of a segment
	remember int   // ticks
	segs     []*segment
	memory   map[uint64]*producerState
	dirty    bool
	now      int
	journal  *journal // nil: every partition syncs its own file
}

// format2 is the highest bit of the length. A program that only knows format 1 sees a length that
// can't be true.
const format2 = 1 << 31

func encode(b block) []byte {
	p := make([]byte, 8, 256)
	if b.time != 0 {
		p = binary.BigEndian.AppendUint64(p, uint64(b.time))
	}
	p = binary.BigEndian.AppendUint32(p, uint32(b.epoch))
	p = binary.BigEndian.AppendUint64(p, uint64(b.base))
	p = binary.BigEndian.AppendUint64(p, b.producer)
	p = binary.BigEndian.AppendUint64(p, b.first)
	p = binary.BigEndian.AppendUint16(p, uint16(len(b.records)))
	for _, r := range b.records {
		p = binary.BigEndian.AppendUint16(p, uint16(len(r)))
		p = append(p, r...)
	}
	p = append(p, b.memory...)
	size := uint32(len(p))
	if b.time != 0 {
		size |= format2
	}
	binary.BigEndian.PutUint32(p, size)
	binary.BigEndian.PutUint32(p[4:], crc32.ChecksumIEEE(p[8:]))
	return p
}

var errDamaged = errors.New("damaged")

// decode reads the first batch in p.
func decode(p []byte, check bool) (b block, size int, err error) {
	if len(p) < 38 {
		return b, 0, errDamaged
	}
	length := binary.BigEndian.Uint32(p)
	second := knowsFormat2 && length&format2 != 0
	if second {
		length &^= format2
	}
	size = int(length)
	if size < 38 || size > len(p) || second && size < 46 {
		return b, 0, errDamaged
	}
	p = p[:size]
	if check && crc32.ChecksumIEEE(p[8:]) != binary.BigEndian.Uint32(p[4:]) {
		return b, 0, errDamaged
	}
	if second {
		b.time = int64(binary.BigEndian.Uint64(p[8:]))
		p = p[8:]
	}
	b.epoch, b.base = int(binary.BigEndian.Uint32(p[8:])), int64(binary.BigEndian.Uint64(p[12:]))
	b.producer, b.first = binary.BigEndian.Uint64(p[20:]), binary.BigEndian.Uint64(p[28:])
	n := int(binary.BigEndian.Uint16(p[36:]))
	p = p[38:]
	for range n {
		if len(p) < 2 || len(p) < 2+int(binary.BigEndian.Uint16(p)) {
			return b, 0, errDamaged
		}
		k := 2 + int(binary.BigEndian.Uint16(p))
		b.records = append(b.records, slices.Clone(p[2:k]))
		p = p[k:]
	}
	if n == 0 {
		b.memory = slices.Clone(p)
	}
	return b, size, nil
}

func openLog(fs FS, p int, cfg Config, x broken) (*partitionLog, error) {
	l := &partitionLog{broken: x, fs: fs, p: p, max: cfg.SegmentBytes, remember: cfg.KeepProducers, memory: map[uint64]*producerState{}, dirty: !x.trustAfterStart}
	names, err := fs.List()
	if err != nil {
		return nil, err
	}
	prefix := fmt.Sprintf("p%d-", p)
	names = slices.DeleteFunc(names, func(n string) bool { return !strings.HasPrefix(n, prefix) })
	for i, name := range names {
		var base int64
		if _, err := fmt.Sscanf(name[len(prefix):], "%016x.log", &base); err != nil {
			return nil, err
		}
		f, err := fs.Open(name)
		if err != nil {
			return nil, err
		}
		s := &segment{base: base, name: name, f: f}
		if len(l.segs) > 0 && l.end() != base {
			return nil, fmt.Errorf("partition %d: a gap between %d and %d", p, l.end(), base)
		}
		l.segs = append(l.segs, s)
		if err := l.scan(s, i == 0); err != nil {
			return nil, err
		}
	}
	if len(l.segs) == 0 {
		return l, l.roll(0)
	}
	return l, nil
}

// scan reads a file from the beginning, cuts off what isn't complete, and fills the memory.
func (l *partitionLog) scan(s *segment, oldest bool) error {
	data := make([]byte, s.f.Size())
	if len(data) > 0 {
		if _, err := s.f.ReadAt(data, 0); err != nil {
			return err
		}
	}
	var at int64
	epoch, begun := 0, false
	for int(at) < len(data) {
		b, size, err := decode(data[at:], !l.noChecksum)
		if err != nil || b.epoch < epoch || begun && len(b.records) == 0 || !begun && len(b.records) > 0 {
			break
		}
		if want := s.end(); b.base != want && begun {
			break
		}
		if !begun {
			begun = true
			if oldest && !l.memoryNotKept {
				l.memory = l.decodeMemory(b.memory)
			}
		} else {
			epoch = b.epoch
			l.note(s, b, at, size)
		}
		at += int64(size)
	}
	if at < int64(len(data)) {
		if l.noCut {
			return nil
		}
		if err := s.f.Truncate(at); err != nil {
			return err
		}
		if err := s.f.Sync(); err != nil {
			return err
		}
	}
	if !begun { // it was created, and then the power failed
		return s.f.Append(encode(block{base: s.base, memory: l.encodeMemory()}))
	}
	return nil
}

func (s *segment) end() int64 {
	if len(s.entries) == 0 {
		return s.base
	}
	return s.entries[len(s.entries)-1].end()
}

func (l *partitionLog) start() int64 { return l.segs[0].base }
func (l *partitionLog) end() int64   { return l.segs[len(l.segs)-1].end() }

// lastEpoch is the epoch of the last batch before offset, and where it begins.
func (l *partitionLog) lastEpoch(offset int64) (epoch int) {
	for _, s := range slices.Backward(l.segs) {
		for _, e := range slices.Backward(s.entries) {
			if e.base < offset {
				return e.epoch
			}
		}
	}
	return 0
}

// endOf returns the end of the last batch with this epoch or an older one.
func (l *partitionLog) endOf(epoch int) int64 {
	for _, s := range slices.Backward(l.segs) {
		for _, e := range slices.Backward(s.entries) {
			if e.epoch <= epoch {
				return e.end()
			}
		}
	}
	return l.start()
}

// startMemory is the memory at the beginning of the oldest file.
func (l *partitionLog) startMemory() ([]byte, error) {
	p := make([]byte, l.segs[0].f.Size())
	if _, err := l.segs[0].f.ReadAt(p, 0); err != nil {
		return nil, err
	}
	b, _, err := decode(p, true)
	return b.memory, err
}

func (l *partitionLog) roll(base int64) error {
	if len(l.segs) > 0 {
		if err := l.segs[len(l.segs)-1].f.Sync(); err != nil && !l.ignoreError {
			return err
		}
	}
	name := fmt.Sprintf("p%d-%016x.log", l.p, base)
	f, err := l.fs.Open(name)
	if err != nil {
		return err
	}
	if err := f.Append(encode(block{base: base, memory: l.encodeMemory()})); err != nil {
		return err
	}
	if err := f.Sync(); err != nil && !l.ignoreError {
		return err
	}
	if !l.noDirSync {
		if err := l.fs.SyncDir(); err != nil {
			return err
		}
	}
	l.segs = append(l.segs, &segment{base: base, name: name, f: f})
	return nil
}

func (l *partitionLog) append(b block) error {
	s := l.segs[len(l.segs)-1]
	if s.f.Size() >= l.max && len(s.entries) > 0 {
		if err := l.roll(l.end()); err != nil {
			return err
		}
		s = l.segs[len(l.segs)-1]
	}
	p := encode(b)
	at := s.f.Size()
	if err := s.f.Append(p); err != nil {
		return err
	}
	if l.dirty = true; l.journal != nil {
		l.journal.add(l.p, p)
	}
	l.note(s, b, at, len(p))
	return nil
}

// note fills the index and the memory.
func (l *partitionLog) note(s *segment, b block, at int64, size int) {
	e := entry{base: b.base, n: len(b.records), epoch: b.epoch, at: at, size: size}
	for _, r := range b.records {
		e.bytes += int64(len(r))
	}
	s.entries = append(s.entries, e)
	s.bytes += e.bytes
	if b.producer == 0 {
		return
	}
	m := l.memory[b.producer]
	if m == nil {
		m = &producerState{}
		l.memory[b.producer] = m
	}
	m.touched = l.now
	m.last = append(m.last, sentBatch{b.first, len(b.records), b.base})
	if len(m.last) > 5 {
		m.last = m.last[1:]
	}
}

func (l *partitionLog) encodeMemory() (p []byte) {
	for _, id := range slices.Sorted(mapKeys(l.memory)) {
		m := l.memory[id]
		p = binary.BigEndian.AppendUint64(p, id)
		p = append(p, byte(len(m.last)))
		for _, b := range m.last {
			p = binary.BigEndian.AppendUint64(p, b.first)
			p = binary.BigEndian.AppendUint16(p, uint16(b.n))
			p = binary.BigEndian.AppendUint64(p, uint64(b.offset))
		}
	}
	return p
}

func (l *partitionLog) decodeMemory(p []byte) map[uint64]*producerState {
	memory := map[uint64]*producerState{}
	for len(p) > 0 {
		m := &producerState{touched: l.now}
		memory[binary.BigEndian.Uint64(p)] = m
		n := int(p[8])
		p = p[9:]
		for range n {
			m.last = append(m.last, sentBatch{binary.BigEndian.Uint64(p), int(binary.BigEndian.Uint16(p[8:])), int64(binary.BigEndian.Uint64(p[10:]))})
			p = p[18:]
		}
	}
	return memory
}

// read returns batches from the one that contains offset, up to end.
func (l *partitionLog) read(offset, end int64, most int) (out []block, err error) {
	for _, s := range l.segs {
		if s.end() <= offset {
			continue
		}
		i, _ := slices.BinarySearchFunc(s.entries, offset, func(e entry, o int64) int {
			switch {
			case e.end() <= o:
				return -1
			case e.base > o:
				return 1
			}
			return 0
		})
		for _, e := range s.entries[i:] {
			if e.base >= end || most <= 0 {
				return out, nil
			}
			p := make([]byte, e.size)
			if _, err := s.f.ReadAt(p, e.at); err != nil {
				return nil, err
			}
			b, _, err := decode(p, !l.noChecksum)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
			most -= len(b.records)
		}
	}
	return out, nil
}

// cut removes everything from offset to the end. It's the end of a batch.
func (l *partitionLog) cut(offset int64) error {
	if err := l.cutFiles(offset); err != nil || l.journal == nil {
		return err
	}
	return l.journal.forget()
}

func (l *partitionLog) cutFiles(offset int64) error {
	for len(l.segs) > 1 && l.segs[len(l.segs)-1].base >= offset {
		if err := l.fs.Remove(l.segs[len(l.segs)-1].name); err != nil {
			return err
		}
		if err := l.fs.SyncDir(); err != nil {
			return err
		}
		l.segs = l.segs[:len(l.segs)-1]
	}
	s := l.segs[len(l.segs)-1]
	i := slices.IndexFunc(s.entries, func(e entry) bool { return e.base >= offset })
	if i >= 0 {
		if err := s.f.Truncate(s.entries[i].at); err != nil {
			return err
		}
		if err := s.f.Sync(); err != nil {
			return err
		}
	}
	if l.memoryNotCut {
		if i >= 0 {
			s.entries = s.entries[:i]
		}
		return nil
	}
	// The memory may contain what has just been cut off. It's filled again from the files.
	l.memory = map[uint64]*producerState{}
	for i, s := range l.segs {
		s.entries, s.bytes = nil, 0
		if err := l.scan(s, i == 0); err != nil {
			return err
		}
	}
	return nil
}

// reset starts again at an offset that lies after the end.
func (l *partitionLog) reset(offset int64, memory []byte) error {
	for i := range l.segs { // the oldest first: what's left has no gap
		if err := l.fs.Remove(l.segs[i].name); err != nil {
			return err
		}
	}
	l.segs, l.memory = nil, l.decodeMemory(memory)
	if err := l.roll(offset); err != nil || l.journal == nil {
		return err
	}
	return l.journal.forget()
}

// retain deletes old files. Only what's final counts.
func (l *partitionLog) retain(keep, high int64) error {
	for keep > 0 && len(l.segs) > 1 {
		var rest int64
		for _, s := range l.segs[1:] {
			for _, e := range s.entries {
				if e.end() <= high {
					rest += e.bytes
				}
			}
		}
		if l.keepsLess {
			rest += l.segs[0].bytes
		}
		if rest < keep || l.segs[1].base > high {
			return nil
		}
		if l.deletesNewestFirst && len(l.segs) > 2 && l.segs[2].base <= high && rest-l.segs[1].bytes >= keep {
			if err := l.fs.Remove(l.segs[1].name); err != nil { // the wrong one first
				return err
			}
			l.segs = slices.Delete(l.segs, 1, 2)
			continue
		}
		if err := l.fs.Remove(l.segs[0].name); err != nil {
			return err
		}
		l.segs = l.segs[1:]
	}
	return nil
}

func (l *partitionLog) sync() error {
	if l.journal != nil {
		return nil // the journal is synced, once for all
	}
	return l.syncFile()
}

func (l *partitionLog) syncFile() error {
	if !l.dirty || l.noSync {
		return nil
	}
	l.dirty = false
	if err := l.segs[len(l.segs)-1].f.Sync(); err != nil && !l.ignoreError {
		return err
	}
	return nil
}

func (l *partitionLog) forget() {
	for _, id := range slices.Sorted(mapKeys(l.memory)) {
		if l.now-l.memory[id].touched > l.remember {
			delete(l.memory, id)
		}
	}
}
