package raftsim

import (
	crand "crypto/rand"
	"encoding/binary"
	"io"
	"log"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"go.etcd.io/raft/v3"
	pb "go.etcd.io/raft/v3/raftpb"
	"google.golang.org/protobuf/proto"
)

// Who tests the test? etcd's Raft library must pass every level. The same library with an
// error must fail. The checks that no error in this adapter can trigger get a fake server.

// broken contains errors around the library. The library itself is untouched.
type broken struct {
	forgetVote    bool // the vote isn't written to the disk
	forgetEntries bool // some entries aren't written
	readAtOnce    bool // the leader answers reads without asking anybody
	leaseReads    bool // ... or with the lease of the library
}

// etcdNode connects the library to the interface of this package.
type etcdNode struct {
	broken
	id         uint64
	raw        *raft.RawNode
	disk       *raft.MemoryStorage
	hard       *pb.HardState
	checkpoint []byte
	reads      []ReadIndex
	written    int
	snapshots  map[uint64]int // sent to this server, and the ticks since then
}

const (
	recordHard = iota
	recordEntry
	recordSnapshot
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func record(kind byte, m proto.Message) []byte {
	b, err := proto.Marshal(m)
	must(err)
	return append([]byte{kind}, b...)
}

func init() { raft.SetLogger(&raft.DefaultLogger{Logger: log.New(io.Discard, "", 0)}) }

func newEtcd(b broken) New {
	return func(cfg Config) Node {
		n := &etcdNode{broken: b, id: uint64(cfg.ID), disk: raft.NewMemoryStorage(), hard: &pb.HardState{}, snapshots: map[uint64]int{}}
		// The library wants the list of members in a snapshot of index 0, or in its state.
		var voters []uint64
		for _, s := range cfg.Servers {
			voters = append(voters, uint64(s))
		}
		state := &members{MemoryStorage: n.disk, voters: &pb.ConfState{Voters: voters}}
		var applied uint64
		for _, r := range cfg.Disk {
			n.load(r, &applied)
		}
		must(n.disk.SetHardState(n.hard))
		option := raft.ReadOnlySafe
		if b.leaseReads {
			option = raft.ReadOnlyLeaseBased
		}
		raw, err := raft.NewRawNode(&raft.Config{ID: n.id, ElectionTick: cfg.ElectionTicks, HeartbeatTick: cfg.HeartbeatTicks,
			Storage: state, MaxSizePerMsg: 1 << 20, MaxInflightMsgs: 64, CheckQuorum: true, PreVote: true, ReadOnlyOption: option})
		must(err)
		n.raw = raw
		return n
	}
}

type members struct {
	*raft.MemoryStorage
	voters *pb.ConfState
}

func (m *members) InitialState() (*pb.HardState, *pb.ConfState, error) {
	h, _, err := m.MemoryStorage.InitialState()
	return h, m.voters, err
}

func (n *etcdNode) load(r []byte, applied *uint64) {
	switch r[0] {
	case recordHard:
		h := &pb.HardState{}
		must(proto.Unmarshal(r[1:], h))
		n.hard = h
	case recordEntry:
		e := &pb.Entry{}
		must(proto.Unmarshal(r[1:], e))
		if first, _ := n.disk.FirstIndex(); e.GetIndex() >= first {
			must(n.disk.Append([]*pb.Entry{e}))
		}
	case recordSnapshot:
		// A checkpoint is a list of records, each with its length.
		for r = r[1:]; len(r) > 0; {
			size := binary.BigEndian.Uint32(r)
			part := r[4 : 4+size]
			r = r[4+size:]
			if part[0] == recordSnapshot {
				s := &pb.Snapshot{}
				must(proto.Unmarshal(part[1:], s))
				must(n.disk.ApplySnapshot(s))
				*applied = s.GetMetadata().GetIndex()
				continue
			}
			n.load(part, applied)
		}
	}
}

// save writes everything that the disk has to contain into one record.
func (n *etcdNode) save() []byte {
	all := []byte{recordSnapshot}
	add := func(r []byte) {
		all = binary.BigEndian.AppendUint32(all, uint32(len(r)))
		all = append(all, r...)
	}
	s, err := n.disk.Snapshot()
	must(err)
	add(record(recordSnapshot, s))
	add(record(recordHard, n.hard))
	first, _ := n.disk.FirstIndex()
	last, _ := n.disk.LastIndex()
	if last >= first {
		es, err := n.disk.Entries(first, last+1, 1<<40)
		must(err)
		for _, e := range es {
			add(record(recordEntry, e))
		}
	}
	return all
}

func (n *etcdNode) leads() bool { return n.raw.BasicStatus().RaftState == raft.StateLeader }

func (n *etcdNode) Tick() {
	n.raw.Tick()
	// The library waits until somebody says what has become of a snapshot. Nobody knows
	// this here, so after a while it should simply try again.
	for id := range n.snapshots {
		if n.snapshots[id]++; n.snapshots[id] > 10 {
			delete(n.snapshots, id)
			n.raw.ReportSnapshot(id, raft.SnapshotFailure)
		}
	}
}

func (n *etcdNode) Step(_ int, data []byte) {
	m := &pb.Message{}
	must(proto.Unmarshal(data, m))
	_ = n.raw.Step(m) // it refuses messages from servers that it doesn't know
}

func (n *etcdNode) Propose(command []byte) bool {
	return n.leads() && n.raw.Propose(command) == nil
}

func (n *etcdNode) Read(id uint64) bool {
	if n.readAtOnce {
		if n.leads() {
			n.reads = append(n.reads, ReadIndex{id, n.raw.BasicStatus().GetCommit()})
		}
		return n.leads()
	}
	n.raw.ReadIndex(binary.BigEndian.AppendUint64(nil, id))
	return true
}

func (n *etcdNode) Compact(index uint64, state []byte) {
	_, err := n.disk.CreateSnapshot(index, &pb.ConfState{Voters: n.voters()}, state)
	must(err)
	must(n.disk.Compact(index))
	n.checkpoint = n.save()
}

func (n *etcdNode) voters() (v []uint64) {
	for id := range n.raw.Status().Config.Voters.IDs() {
		v = append(v, id)
	}
	slices.Sort(v)
	return v
}

func (n *etcdNode) Output() (o Output) {
	o.Checkpoint, n.checkpoint = n.checkpoint, nil
	o.Reads, n.reads = n.reads, nil
	// First the snapshot that it has started with, if there is one.
	if s, _ := n.disk.Snapshot(); s.GetMetadata().GetIndex() > 0 && n.written == 0 {
		o.Restore = &Snapshot{s.GetMetadata().GetIndex(), s.GetMetadata().GetTerm(), s.GetData()}
	}
	n.written++
	if !n.raw.HasReady() {
		return o
	}
	rd := n.raw.Ready()
	if !raft.IsEmptyHardState(rd.HardState) {
		n.hard = proto.Clone(rd.HardState).(*pb.HardState)
		must(n.disk.SetHardState(rd.HardState))
	}
	if s := rd.Snapshot; !raft.IsEmptySnap(s) {
		must(n.disk.ApplySnapshot(s))
		o.Restore = &Snapshot{s.GetMetadata().GetIndex(), s.GetMetadata().GetTerm(), s.GetData()}
		o.Checkpoint, o.Records = n.save(), nil
	}
	must(n.disk.Append(rd.Entries))
	for _, e := range rd.Entries {
		if !n.forgetEntries {
			o.Records = append(o.Records, record(recordEntry, e))
		}
	}
	// The state comes last. It contains the commit index, and after a crash in the middle,
	// this may not be larger than the log.
	if !raft.IsEmptyHardState(rd.HardState) && raft.IsEmptySnap(rd.Snapshot) {
		saved := proto.Clone(rd.HardState).(*pb.HardState)
		if n.forgetVote {
			saved.Vote = nil
		}
		o.Records = append(o.Records, record(recordHard, saved))
	}
	for _, m := range rd.Messages {
		if m.GetTo() == n.id {
			continue
		}
		if m.GetType() == pb.MessageType_MsgSnap {
			n.snapshots[m.GetTo()] = 0
		}
		b, err := proto.Marshal(m)
		must(err)
		o.Messages = append(o.Messages, Message{int(m.GetTo()), b})
	}
	for _, e := range rd.CommittedEntries {
		o.Committed = append(o.Committed, Entry{e.GetIndex(), e.GetTerm(), e.GetData()})
	}
	for _, r := range rd.ReadStates {
		o.Reads = append(o.Reads, ReadIndex{binary.BigEndian.Uint64(r.RequestCtx), r.Index})
	}
	n.raw.Advance(rd)
	return o
}

func (n *etcdNode) Status() Status {
	b := n.raw.BasicStatus()
	first, _ := n.disk.FirstIndex()
	last, _ := n.disk.LastIndex()
	return Status{Term: b.GetTerm(), Vote: int(b.GetVote()), Leader: n.leads(), Commit: b.GetCommit(), First: first, Last: last}
}

func (n *etcdNode) Term(index uint64) uint64 {
	t, err := n.disk.Term(index)
	if err != nil {
		return 0
	}
	return t
}

func seeds(t *testing.T, n int) int {
	if testing.Short() {
		return max(n/10, 1)
	}
	return n
}

func TestEtcdPassesAllLevels(t *testing.T) {
	for _, l := range Levels {
		t.Run(l.Name, func(t *testing.T) { Suite(t, l.Name, seeds(t, 100), newEtcd(broken{})) })
	}
}

func TestErrorsAreFound(t *testing.T) {
	for _, c := range []struct {
		name   string
		level  string
		broken broken
		early  bool
		want   []string // one of these
	}{
		{"the vote isn't stored", "crashes", broken{forgetVote: true}, false, []string{"has voted for"}},
		{"entries aren't stored", "crashes", broken{forgetEntries: true}, false, []string{"this entry has term 0", "panic"}},
		{"messages leave before the disk has finished", "crashes", broken{}, true, []string{"After a restart", "leader completeness", "election safety", "state machine safety", "panic"}},
		{"the leader answers reads at once", "reads", broken{readAtOnce: true}, false, []string{"isn't linearizable"}},
		{"the lease mode of the library", "reads", broken{leaseReads: true}, false, []string{"isn't linearizable"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var o Options
			for _, l := range Levels {
				if l.Name == c.level {
					o = l.Options
				}
			}
			_, err := many(o, 1000, func(o Options) (Report, error) {
				s := newCluster(o, newEtcd(c.broken))
				s.early = c.early
				return s.run()
			})
			if err == nil {
				t.Fatal("not found in 1,000 runs")
			}
			first, _, _ := strings.Cut(err.Error(), "\n")
			t.Log(first)
			if !slices.ContainsFunc(c.want, func(w string) bool { return strings.Contains(first, w) }) {
				t.Errorf("found something else, expected one of %q", c.want)
			}
		})
	}
}

// The library takes its random numbers from crypto/rand, so that has to be replaced here.
func TestARunCanBeRepeated(t *testing.T) {
	old := crand.Reader
	defer func() { crand.Reader = old }()
	run := func() string {
		crand.Reader = repeatable{rand.New(rand.NewPCG(1, 1))}
		o := Levels[len(Levels)-1].Options
		o.Seed = 7
		c := newCluster(o, newEtcd(broken{}))
		r, err := c.run()
		if err != nil {
			t.Fatal(err)
		}
		return r.String() + strings.Join(c.trace, "\n")
	}
	if a, b := run(), run(); a != b {
		t.Errorf("two runs with the same seed are different:\n%s\n\n%s", a, b)
	}
}

type repeatable struct{ *rand.Rand }

func (r repeatable) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r.Uint32())
	}
	return len(p), nil
}

// fake is a server that claims whatever a test wants.
type fake struct {
	status Status
	terms  []uint64 // of the entries 1, 2, ...
}

func (f *fake) Tick()                  {}
func (f *fake) Step(int, []byte)       {}
func (f *fake) Propose([]byte) bool    { return false }
func (f *fake) Read(uint64) bool       { return false }
func (f *fake) Compact(uint64, []byte) {}
func (f *fake) Output() Output         { return Output{} }
func (f *fake) Status() Status         { return f.status }
func (f *fake) Term(i uint64) uint64 {
	if i == 0 || i > uint64(len(f.terms)) {
		return 0
	}
	return f.terms[i-1]
}

func TestChecks(t *testing.T) {
	entry := func(i, term uint64, command string) Entry { return Entry{i, term, []byte(command)} }
	for _, c := range []struct {
		name string
		do   func(c *cluster, a, b *server, fa, fb *fake)
		want string
	}{
		{"two leaders in one term", func(c *cluster, a, b *server, fa, fb *fake) {
			fa.status, fb.status = Status{Term: 3, Leader: true}, Status{Term: 3, Leader: true}
			c.check(a)
			c.check(b)
		}, "election safety"},
		{"two leaders in different terms", func(c *cluster, a, b *server, fa, fb *fake) {
			fa.status, fb.status = Status{Term: 3, Leader: true}, Status{Term: 4, Leader: true}
			c.check(a)
			c.check(b)
		}, ""},
		{"an old entry is committed by counting", func(c *cluster, a, _ *server, fa, _ *fake) {
			fa.terms, fa.status = []uint64{1}, Status{Term: 3, Leader: true, Last: 1}
			c.check(a)
			fa.status.Commit = 1
			c.check(a)
		}, "only entries of its own term may be counted"},
		{"an old entry is committed together with a new one", func(c *cluster, a, _ *server, fa, _ *fake) {
			fa.terms, fa.status = []uint64{1, 3}, Status{Term: 3, Leader: true, Last: 2}
			c.check(a)
			fa.status.Commit = 2
			c.check(a)
		}, ""},
		{"a leader without a committed entry", func(c *cluster, a, b *server, fa, fb *fake) {
			fa.status = Status{Term: 1}
			c.apply(a, entry(1, 1, "x"))
			fb.status = Status{Term: 2, Leader: true}
			c.check(b)
		}, "leader completeness"},
		{"an old leader without it", func(c *cluster, a, b *server, fa, fb *fake) {
			fa.status = Status{Term: 3}
			c.apply(a, entry(1, 3, "x"))
			fb.status = Status{Term: 2, Leader: true}
			c.check(b)
		}, ""},
		{"different commands at one index", func(c *cluster, a, b *server, _, _ *fake) {
			c.apply(a, entry(1, 1, "x"))
			c.apply(b, entry(1, 1, "y"))
		}, "state machine safety"},
		{"an entry of the leader is cut off", func(c *cluster, a, b *server, fa, fb *fake) {
			fa.status, fa.terms = Status{Term: 3, Leader: true, Last: 3}, []uint64{1, 3, 3}
			fb.status, fb.terms = Status{Term: 3, Last: 3}, []uint64{1, 3, 3}
			c.check(a)
			c.check(b)
			fb.status.Last, fb.terms = 2, []uint64{1, 3}
			c.check(b)
		}, "cuts off index 3 of term 3"},
		{"an entry that contradicts the leader is cut off", func(c *cluster, a, b *server, fa, fb *fake) {
			fa.status, fa.terms = Status{Term: 3, Leader: true, Last: 2}, []uint64{1, 3}
			fb.status, fb.terms = Status{Term: 3, Last: 3}, []uint64{1, 2, 2}
			c.check(a)
			c.check(b)
			fb.status.Last, fb.terms = 2, []uint64{1, 3}
			c.check(b)
		}, ""},
		{"a gap", func(c *cluster, a, _ *server, _, _ *fake) {
			c.apply(a, entry(1, 1, "x"))
			c.apply(a, entry(3, 1, "z"))
		}, "applies index 3 after index 1"},
		{"logs that differ before an equal entry", func(c *cluster, _, _ *server, fa, fb *fake) {
			fa.terms, fa.status = []uint64{1, 1, 3}, Status{Last: 3}
			fb.terms, fb.status = []uint64{1, 2, 3}, Status{Last: 3}
			c.matching()
		}, "log matching"},
		{"logs with different ends", func(c *cluster, _, _ *server, fa, fb *fake) {
			fa.terms, fa.status = []uint64{1, 1, 3}, Status{Last: 3}
			fb.terms, fb.status = []uint64{1, 1, 2, 2}, Status{Last: 4}
			c.matching()
		}, ""},
		{"the commit index goes back", func(c *cluster, a, _ *server, fa, _ *fake) {
			fa.status = Status{Term: 1, Commit: 5, Last: 5}
			c.check(a)
			fa.status.Commit = 4
			c.check(a)
		}, "goes back"},
		{"a term is forgotten", func(c *cluster, a, _ *server, _, _ *fake) {
			a.promised.term = 5
			c.start(a)
		}, "After a restart, it is in term 0"},
		{"a vote is forgotten", func(c *cluster, a, _ *server, fa, _ *fake) {
			fa.status = Status{Term: 5, Vote: 2}
			c.finish(a, Output{})
			fa.status.Vote = 0
			c.remembers(a)
		}, "has voted for S2 in term 5"},
		{"a vote in a new term", func(c *cluster, a, _ *server, fa, _ *fake) {
			fa.status = Status{Term: 5, Vote: 2}
			c.finish(a, Output{})
			fa.status = Status{Term: 6}
			c.remembers(a)
		}, ""},
		{"an entry is forgotten", func(c *cluster, a, _ *server, fa, _ *fake) {
			fa.status, fa.terms = Status{Term: 5, Last: 2}, []uint64{1, 5}
			c.finish(a, Output{})
			c.crash(a)
			fa.status.Last, fa.terms = 1, []uint64{1}
			c.remembers(a)
		}, "this entry has term 0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var nodes []*fake
			cl := newCluster(Options{Servers: 2, Seed: 1}, func(Config) Node { return &fake{} })
			for _, s := range cl.servers {
				f := &fake{}
				s.node, s.up = f, true
				nodes = append(nodes, f)
			}
			c.do(cl, cl.servers[0], cl.servers[1], nodes[0], nodes[1])
			switch {
			case c.want == "" && cl.problem != nil:
				t.Errorf("a false alarm: %v", cl.problem)
			case c.want != "" && (cl.problem == nil || !strings.Contains(cl.problem.Error(), c.want)):
				t.Errorf("got %v, want %q", cl.problem, c.want)
			}
		})
	}
}

// A server that never does anything breaks no rule. The suite must fail all the same.
func TestDoingNothingFails(t *testing.T) {
	o := Levels[0].Options
	if _, err := Run(o, func(Config) Node { return &fake{} }); err == nil || !strings.Contains(err.Error(), "no command was confirmed") {
		t.Errorf("got %v", err)
	}
}
