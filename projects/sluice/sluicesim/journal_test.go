package sluicesim

import (
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"slices"
	"strings"
	"testing"
)

// SPOILER. What makes the reference quicker. Each switch is one step of phase 6, so that it can be
// measured alone. All of them together have to pass the bench like everything else.
type fast struct {
	more    bool            // a follower gets up to 1 MB per question, and not 20 records
	journal bool            // one file that everything is written to first, and only this one is synced
	spread  bool            // the partitions' files are synced a few at a time, and not all at once
	raw     bool            // batches are passed on as they're in the file
	binary  bool            // messages between brokers aren't JSON
	early   bool            // followers get a batch before it's on the leader's own disk
	balance bool            // whoever comes back gets its partitions back
	leaves  bool            // on SIGTERM, a broker says goodbye, and goes when it leads nothing any more
	format2 bool            // batches get a time. Programs without this switch can't read them
	talks   bool            // one line in the log for every new role, for whoever looks for an error later
	send    func([]Message) // for early, only in the real server: the bench takes messages from Output

	// Errors that a journal makes possible.
	journalForgetsCut, journalEarly bool
}

// knowsFormat2 belongs to the whole process, as it does in a real program.
var knowsFormat2 bool

func fastBy(list string) (f fast) {
	if list == "" {
		return f
	}
	for _, name := range strings.Split(list, ",") {
		switch name {
		case "more":
			f.more = true
		case "journal":
			f.journal = true
		case "spread":
			f.spread = true
		case "raw":
			f.raw = true
		case "binary":
			f.binary = true
		case "early":
			f.early = true
		case "leaves":
			f.leaves = true
		case "format2":
			f.format2 = true
		case "balance":
			f.balance = true
		case "all":
			f = fast{more: true, journal: true, spread: true, raw: true, binary: true, early: true, balance: true, leaves: true}
		default:
			panic("the reference has no switch with the name " + name)
		}
	}
	return f
}

// journal holds what isn't safe in the partitions' files yet. There are two files. While one is
// written, the partitions' files are synced that have something from the other one. Then the other
// one is empty again.
type journal struct {
	fast
	fs    FS
	files [2]File
	now   int
	round uint64
	max   int64
	wait  []byte // for the next sync
	logs  []*partitionLog
	todo  []*partitionLog // these have to be synced before the other file can be emptied
}

func openJournal(cfg Config, f fast, logs []*partitionLog) (*journal, error) {
	j := &journal{fast: f, fs: cfg.Disk, max: cfg.SegmentBytes, logs: logs}
	var data [2][]byte
	for i, name := range []string{"journal-0", "journal-1"} {
		file, err := cfg.Disk.Open(name)
		if err != nil {
			return nil, err
		}
		j.files[i], data[i] = file, make([]byte, file.Size())
		if len(data[i]) > 0 {
			if _, err := file.ReadAt(data[i], 0); err != nil {
				return nil, err
			}
		}
	}
	number := func(p []byte) uint64 { // of the first record. The files take turns
		if kind, _, body := record(p); kind == 0xffff && len(body) == 8 {
			return binary.BigEndian.Uint64(body)
		}
		return 0
	}
	if number(data[0]) > number(data[1]) {
		data[0], data[1] = data[1], data[0]
	}
	j.round = number(data[1])
	for _, p := range data {
		for {
			kind, size, body := record(p)
			if size == 0 {
				break
			}
			p = p[size:]
			if kind == 0xffff {
				continue
			}
			b, _, err := decode(body, true)
			must(err)
			if l := logs[kind]; b.base == l.end() && b.epoch >= l.lastEpoch(1<<62) {
				if err := l.append(b); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, l := range logs {
		l.dirty = true
		if err := l.sync(); err != nil {
			return nil, err
		}
		l.journal = j
	}
	for _, f := range j.files {
		if err := f.Truncate(0); err != nil {
			return nil, err
		}
		if err := f.Sync(); err != nil {
			return nil, err
		}
	}
	j.begin()
	return j, cfg.Disk.SyncDir()
}

func (j *journal) begin() {
	j.round++
	j.add(0xffff, binary.BigEndian.AppendUint64(nil, j.round))
}

// record splits off the first one. size is 0 if there's none.
func record(p []byte) (kind, size int, body []byte) {
	if len(p) < 10 {
		return 0, 0, nil
	}
	size = int(binary.BigEndian.Uint32(p))
	if size < 10 || size > len(p) || crc32.ChecksumIEEE(p[8:size]) != binary.BigEndian.Uint32(p[4:]) {
		return 0, 0, nil
	}
	return int(binary.BigEndian.Uint16(p[8:])), size, p[10:size]
}

func (j *journal) add(kind int, body []byte) {
	at := len(j.wait)
	j.wait = binary.BigEndian.AppendUint32(j.wait, uint32(10+len(body)))
	j.wait = append(j.wait, 0, 0, 0, 0)
	j.wait = binary.BigEndian.AppendUint16(j.wait, uint16(kind))
	j.wait = append(j.wait, body...)
	binary.BigEndian.PutUint32(j.wait[at+4:], crc32.ChecksumIEEE(j.wait[at+8:]))
}

// sync makes everything safe that was appended to any partition.
func (j *journal) sync() error {
	if len(j.wait) > 0 {
		f := j.files[j.now]
		if err := f.Append(j.wait); err != nil {
			return err
		}
		if err := f.Sync(); err != nil {
			return err
		}
		j.wait = j.wait[:0]
		if f.Size() > j.max {
			if err := j.turn(); err != nil {
				return err
			}
		}
	}
	if len(j.todo) == 0 {
		return nil
	}
	return j.clean(1)
}

// turn goes on with the other file.
func (j *journal) turn() error {
	if err := j.clean(len(j.todo)); err != nil {
		return err
	}
	j.now = 1 - j.now
	j.begin()
	for _, l := range j.logs {
		if l.dirty {
			j.todo = append(j.todo, l)
		}
	}
	if j.spread && !j.journalEarly {
		return nil
	}
	if j.journalEarly { // the data is in the files, isn't it?
		j.todo = j.todo[:0]
		return j.files[1-j.now].Truncate(0)
	}
	return j.clean(len(j.todo))
}

// clean syncs n partitions. After the last one, the older journal isn't needed any more.
func (j *journal) clean(n int) error {
	if len(j.todo) == 0 {
		return nil
	}
	for _, l := range j.todo[:n] {
		if err := l.syncFile(); err != nil {
			return err
		}
	}
	if j.todo = j.todo[n:]; len(j.todo) > 0 {
		return nil
	}
	return j.empty(1 - j.now)
}

func (j *journal) empty(i int) error {
	if err := j.files[i].Truncate(0); err != nil {
		return err
	}
	return j.files[i].Sync()
}

// forget makes every file safe and empties both journals. It's for a partition whose end was cut off:
// otherwise the journal would bring it back.
func (j *journal) forget() error {
	if j.journalForgetsCut {
		return nil
	}
	for _, l := range j.logs {
		if err := l.syncFile(); err != nil {
			return err
		}
	}
	j.todo, j.wait = nil, j.wait[:0]
	for i := range j.files {
		if j.files[i].Size() > 0 {
			if err := j.empty(i); err != nil {
				return err
			}
		}
	}
	j.begin()
	return nil
}

// chunk returns whole batches from offset on, as they're in the file, up to end.
func (l *partitionLog) chunk(offset, end int64, bytes int) (p []byte, err error) {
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
		to := i
		size := 0
		for to < len(s.entries) && s.entries[to].base < end && (size == 0 || size+s.entries[to].size <= bytes) {
			size += s.entries[to].size
			to++
		}
		if to == i {
			return nil, nil
		}
		p = make([]byte, size)
		_, err = s.f.ReadAt(p, s.entries[i].at)
		return p, err
	}
	return nil, nil
}

// split divides a chunk into batches again.
func split(p []byte) (out [][]byte) {
	for len(p) > 0 {
		n := binary.BigEndian.Uint32(p) &^ format2
		out = append(out, p[:n])
		p = p[n:]
	}
	return out
}

// marshal writes a note without JSON. The first byte says which of the two it is: JSON begins with {.
func (n *note) marshal() []byte {
	size := 80 + len(n.Raft) + len(n.Memory)
	for _, b := range n.Batches {
		size += 4 + len(b)
	}
	p := make([]byte, 0, size)
	flags := byte(0)
	if n.Cut {
		flags |= 1
	}
	if n.Reset {
		flags |= 2
	}
	p = append(p, 1, flags, byte(len(n.Kind)))
	p = append(p, n.Kind...)
	p = binary.AppendUvarint(p, n.Life)
	for _, v := range []int64{int64(n.P), int64(n.Epoch), int64(n.Ask), n.From, int64(n.Last), n.High} {
		p = binary.AppendVarint(p, v)
	}
	for _, b := range append([][]byte{n.Raft, n.Memory}, n.Batches...) {
		p = binary.AppendUvarint(p, uint64(len(b)))
		p = append(p, b...)
	}
	return p
}

func unmarshalNote(p []byte) (n note, err error) {
	if p[0] == '{' {
		return n, json.Unmarshal(p, &n)
	}
	n.Cut, n.Reset = p[1]&1 != 0, p[1]&2 != 0
	k := int(p[2])
	n.Kind, p = string(p[3:3+k]), p[3+k:]
	u := func() uint64 { v, k := binary.Uvarint(p); p = p[k:]; return v }
	i := func() int64 { v, k := binary.Varint(p); p = p[k:]; return v }
	n.Life = u()
	n.P, n.Epoch, n.Ask, n.From, n.Last, n.High = int(i()), int(i()), int(i()), i(), int(i()), i()
	var parts [][]byte
	for len(p) > 0 {
		size := int(u())
		parts = append(parts, p[:size:size])
		p = p[size:]
	}
	if len(parts[0]) > 0 {
		n.Raft = parts[0]
	}
	if len(parts[1]) > 0 {
		n.Memory = parts[1]
	}
	n.Batches = parts[2:]
	return n, nil
}

// Every switch has to pass alone, and all of them together.
func TestQuickReferencePassesAllLevels(t *testing.T) {
	for _, list := range []string{"journal", "journal,spread", "raw,more", "binary", "balance", "all"} {
		t.Run(list, func(t *testing.T) {
			t.Parallel()
			for _, l := range Levels {
				Suite(t, l.Name, max(1, *seeds/2), reference(broken{}, fastBy(list)))
			}
		})
	}
}

func TestJournalErrorIsFound(t *testing.T) {
	_, err := many(Levels[0].Options, *most, reference(broken{}, fast{journal: true, journalEarly: true}))
	if err == nil {
		t.Fatalf("emptying the journal before the files are synced: not found in %d runs", *most)
	}
	first, _, _ := strings.Cut(err.Error(), "\n")
	t.Log(first)
}
