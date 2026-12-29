package sluicesim

import (
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"io"
	"log"
	"slices"

	"go.etcd.io/raft/v3"
	pb "go.etcd.io/raft/v3/raftpb"
	"google.golang.org/protobuf/proto"
)

// SPOILER. What all brokers know about the cluster, and etcd's Raft library, which keeps it the same
// everywhere.

func init() { raft.SetLogger(&raft.DefaultLogger{Logger: log.New(io.Discard, "", 0)}) }

// command is one entry in the log of the controllers.
type command struct {
	Kind       string
	Broker     int    `json:",omitempty"`
	Life       uint64 `json:",omitempty"`
	P          int    `json:",omitempty"`
	Epoch, Rev int    `json:",omitempty"`
	InSync     []int  `json:",omitempty"`
	Group      string `json:",omitempty"`
	Member     string `json:",omitempty"`
	Gen        int    `json:",omitempty"`
	Offset     int64  `json:",omitempty"`
	By         int    `json:",omitempty"` // the broker whose client waits for the result
	ByLife     uint64 `json:",omitempty"`
	ID         uint64 `json:",omitempty"`
}

type partition struct {
	Partition
	rev int // changes with every change
}

type group struct {
	gen     int
	members []string
	offsets map[int]int64
}

type metadata struct {
	broken
	version uint64
	brokers []int
	min     int
	alive   map[int]bool
	lives   map[int]uint64
	parts   []*partition
	groups  map[string]*group
}

func newMetadata(cfg Config, x broken) *metadata {
	m := &metadata{broken: x, brokers: cfg.Brokers, min: cfg.MinInSync, alive: map[int]bool{}, lives: map[int]uint64{}, groups: map[string]*group{}}
	for p := range cfg.Partitions {
		var copies []int
		for i := range cfg.Copies {
			copies = append(copies, cfg.Brokers[(p+i)%len(cfg.Brokers)])
		}
		m.parts = append(m.parts, &partition{Partition: Partition{Copies: copies, InSync: slices.Clone(copies)}})
	}
	for _, b := range cfg.Brokers {
		m.alive[b] = true // until somebody notices that it isn't
	}
	return m
}

func (m *metadata) without(p *partition, b int) {
	least := m.min
	if m.shrinksToOne {
		least = 1
	}
	if slices.Contains(p.InSync, b) && len(p.InSync) > least {
		p.InSync = slices.DeleteFunc(slices.Clone(p.InSync), func(x int) bool { return x == b })
		p.rev++
	}
}

// elect chooses a leader among those who are in sync, and alive. Somebody who has just started again
// only leads if there's nobody else.
func (m *metadata) elect(p *partition, restarted int) {
	p.Leader = 0
	for _, b := range p.Copies {
		if m.alive[b] && slices.Contains(p.InSync, b) && (p.Leader == 0 || p.Leader == restarted) {
			p.Leader = b
		}
	}
	if p.Leader == 0 && m.unclean {
		for _, b := range p.Copies {
			if m.alive[b] && p.Leader == 0 {
				p.Leader, p.InSync = b, []int{b}
			}
		}
	}
	if !m.sameEpoch {
		p.Epoch++
	}
	p.rev++
}

func (m *metadata) apply(c command) (Reply, error) {
	switch c.Kind {
	case "alive":
		again := m.lives[c.Broker] != c.Life
		if m.alive[c.Broker] && !again {
			return nil, nil
		}
		m.alive[c.Broker], m.lives[c.Broker] = true, c.Life
		for _, p := range m.parts {
			if p.Leader == 0 || p.Leader == c.Broker && again && !m.oldLife {
				m.elect(p, c.Broker)
			}
		}
	case "dead":
		if m.lives[c.Broker] != c.Life {
			return nil, nil // it has started again in the meantime
		}
		m.alive[c.Broker] = false
		for _, p := range m.parts {
			m.without(p, c.Broker)
			if p.Leader == c.Broker && !m.keepsDead {
				m.elect(p, 0)
			}
		}
	case "home":
		if p := m.parts[c.P]; p.Epoch == c.Epoch && p.Leader != p.Copies[0] && m.alive[p.Copies[0]] && slices.Contains(p.InSync, p.Copies[0]) {
			m.elect(p, 0)
		}
	case "insync":
		p := m.parts[c.P]
		if p.Epoch != c.Epoch || p.rev != c.Rev {
			return nil, nil
		}
		p.rev++
		for _, b := range c.InSync {
			if !m.alive[b] && !slices.Contains(p.InSync, b) {
				return nil, nil
			}
		}
		p.InSync = c.InSync
	default:
		return m.applyGroup(c)
	}
	return nil, nil
}

func (m *metadata) applyGroup(c command) (Reply, error) {
	g := m.groups[c.Group]
	if g == nil {
		g = &group{offsets: map[int]int64{}}
		m.groups[c.Group] = g
	}
	is := slices.Contains(g.members, c.Member)
	switch c.Kind {
	case "join":
		if !is {
			g.members = append(g.members, c.Member)
			if !m.twoOwners || g.gen == 0 {
				g.gen++
			}
		}
		return m.joined(g, c.Member), nil
	case "leave":
		if is {
			g.members = slices.DeleteFunc(g.members, func(x string) bool { return x == c.Member })
			g.gen++
		}
	case "commit":
		if !m.staleCommit && (!is || c.Gen != g.gen) {
			return nil, ErrStale
		}
		g.offsets[c.P] = c.Offset
	case "position":
		o, ok := g.offsets[c.P]
		if !ok {
			o = -1
		}
		return Positioned{o}, nil
	}
	return Done{}, nil
}

func (m *metadata) joined(g *group, member string) Joined {
	j := Joined{Generation: g.gen}
	i := slices.Index(g.members, member)
	for p := range m.parts {
		whose := p % len(g.members)
		if m.blocks { // another rule, and not a wrong one: the first ones get the first partitions
			whose = p * len(g.members) / len(m.parts)
		}
		if whose == i {
			j.Partitions = append(j.Partitions, p)
		}
	}
	return j
}

func (m *metadata) describe() Described {
	d := Described{Version: m.version}
	for _, p := range m.parts {
		d.Partitions = append(d.Partitions, Partition{p.Leader, p.Epoch, slices.Clone(p.Copies), slices.Clone(p.InSync)})
	}
	return d
}

// controller connects the library to a file.
type controller struct {
	cfg     Config
	raw     *raft.RawNode
	storage *raft.MemoryStorage
	hard    *pb.HardState
	f       File
	dirty   bool
	quiet   int // ticks without a sign of life from the leader
	timeout int
	lead    bool
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func openController(cfg Config) (*controller, error) {
	c := &controller{cfg: cfg, storage: raft.NewMemoryStorage(), hard: &pb.HardState{}, dirty: true}
	var voters []uint64
	for _, b := range cfg.Brokers {
		voters = append(voters, uint64(b))
	}
	f, err := cfg.Disk.Open("cluster.log")
	if err != nil {
		return nil, err
	}
	c.f = f
	if err := c.load(); err != nil {
		return nil, err
	}
	must(c.storage.SetHardState(c.hard))
	// The library takes the time until an election from crypto/rand, and then no run could be repeated.
	// So its own clock never strikes, and Tick below calls for elections.
	c.raw, err = raft.NewRawNode(&raft.Config{ID: uint64(cfg.ID), ElectionTick: 1 << 30, HeartbeatTick: 3,
		Storage: &voting{c.storage, &pb.ConfState{Voters: voters}}, MaxSizePerMsg: 1 << 20, MaxInflightMsgs: 64, PreVote: true})
	must(err)
	c.again()
	return c, cfg.Disk.SyncDir()
}

type voting struct {
	*raft.MemoryStorage
	voters *pb.ConfState
}

func (v *voting) InitialState() (*pb.HardState, *pb.ConfState, error) {
	h, _, err := v.MemoryStorage.InitialState()
	return h, v.voters, err
}

func (c *controller) again() {
	c.quiet, c.timeout = 0, 15+c.cfg.Rand.IntN(15)
	if len(c.cfg.Brokers) == 1 {
		c.timeout = 0
	}
}

func (c *controller) load() error {
	data := make([]byte, c.f.Size())
	if len(data) > 0 {
		if _, err := c.f.ReadAt(data, 0); err != nil {
			return err
		}
	}
	at := 0
	for len(data)-at >= 9 {
		size := int(binary.BigEndian.Uint32(data[at:]))
		if size < 9 || size > len(data)-at || crc32.ChecksumIEEE(data[at+8:at+size]) != binary.BigEndian.Uint32(data[at+4:]) {
			break
		}
		p := data[at+9 : at+size]
		if data[at+8] == 'e' {
			e := &pb.Entry{}
			must(proto.Unmarshal(p, e))
			must(c.storage.Append([]*pb.Entry{e}))
		} else {
			c.hard = &pb.HardState{}
			must(proto.Unmarshal(p, c.hard))
		}
		at += size
	}
	if at < len(data) {
		if err := c.f.Truncate(int64(at)); err != nil {
			return err
		}
	}
	return c.f.Sync() // what's in the file may only be in the memory of the kernel
}

func (c *controller) write(kind byte, m proto.Message) error {
	b, err := proto.Marshal(m)
	must(err)
	p := append(make([]byte, 8), kind)
	p = append(p, b...)
	binary.BigEndian.PutUint32(p, uint32(len(p)))
	binary.BigEndian.PutUint32(p[4:], crc32.ChecksumIEEE(p[8:]))
	return c.f.Append(p)
}

func (c *controller) leads() bool { return c.raw.BasicStatus().RaftState == raft.StateLeader }

func (c *controller) tick() {
	c.raw.Tick()
	if c.leads() {
		return
	}
	if c.quiet++; c.quiet > c.timeout {
		c.again()
		_ = c.raw.Campaign()
	}
}

func (c *controller) step(data []byte) {
	m := &pb.Message{}
	must(proto.Unmarshal(data, m))
	switch m.GetType() {
	case pb.MessageType_MsgPreVote:
		if c.leads() || c.quiet < 15 {
			return // there is a leader. Nobody has to ask for votes
		}
	case pb.MessageType_MsgApp, pb.MessageType_MsgHeartbeat, pb.MessageType_MsgVote:
		if m.GetTerm() >= c.raw.BasicStatus().GetTerm() {
			c.quiet = 0
		}
	}
	_ = c.raw.Step(m)
}

func (c *controller) propose(x command) bool {
	b, err := json.Marshal(x)
	must(err)
	return c.raw.Propose(b) == nil // on another server, the library passes it on to the leader
}

// output writes what has to be on the disk before the messages leave.
func (c *controller) output() (messages []Message, committed []command, err error) {
	for c.raw.HasReady() {
		rd := c.raw.Ready()
		must(c.storage.Append(rd.Entries))
		for _, e := range rd.Entries {
			if err := c.write('e', e); err != nil {
				return nil, nil, err
			}
		}
		if !raft.IsEmptyHardState(rd.HardState) {
			must(c.storage.SetHardState(rd.HardState))
			if err := c.write('h', rd.HardState); err != nil {
				return nil, nil, err
			}
		}
		if len(rd.Entries) > 0 || !raft.IsEmptyHardState(rd.HardState) {
			if err := c.f.Sync(); err != nil {
				return nil, nil, err
			}
		}
		for _, m := range rd.Messages {
			if m.GetTo() != uint64(c.cfg.ID) {
				b, err := proto.Marshal(m)
				must(err)
				messages = append(messages, Message{int(m.GetTo()), b})
			}
		}
		for _, e := range rd.CommittedEntries {
			var x command
			if len(e.GetData()) > 0 {
				must(json.Unmarshal(e.GetData(), &x))
			}
			committed = append(committed, x)
		}
		c.raw.Advance(rd)
	}
	return messages, committed, nil
}
