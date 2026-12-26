// Package cluster runs etcd's Raft library (go.etcd.io/raft/v3) in virtual time. The
// algorithm is the real one. The network, the disks and the clocks are simulated, so that
// they can fail on command and so that every run can be repeated.
package cluster

import (
	crand "crypto/rand"
	"io"
	"log"
	"math/rand/v2"
	"slices"

	"go.etcd.io/raft/v3"
	pb "go.etcd.io/raft/v3/raftpb"

	"backend-mastery/labs/internal/sim"
)

// Config describes a cluster. Times are in seconds.
type Config struct {
	Servers        int
	Tick           float64 // the unit of time of the library
	HeartbeatTicks int     // the leader reports after this many ticks
	ElectionTicks  int     // a follower waits for this many, up to twice as many, ticks
	NoPreVote      bool
	LeaseReads     bool // the leader answers reads without asking the others
	Delay          func(from, to int) float64
	Fsync          sim.Dist
	Inflight       int // append messages on their way to one follower
	MaxMessage     uint64
	Patience       float64 // of the clients, while a server stands still. 0: endless

	Apply  func(server int, e *pb.Entry)
	Read   func(server int, index uint64, id []byte) // a read may be answered when index is applied
	Sent   func(m *pb.Message)
	Change func(server int, term uint64, role raft.StateType)
}

// Server is one process. Only what is on its disk survives a crash.
type Server struct {
	ID      int // from 1
	Up      bool
	Applied uint64

	c       *Cluster
	node    *raft.RawNode
	disk    *raft.MemoryStorage
	life    int // increases with each restart
	writing bool
	paused  bool
	backlog [2][]waiting // while it is paused: from the other servers, from clients
	speed   float64      // of its clock. 1 is correct
	setAt   [2]float64   // the correct time and the time of this clock when the speed was set
	role    raft.StateType
	term    uint64
}

type waiting struct {
	since float64
	f     func()
}

type Cluster struct {
	*sim.Sim
	Cut     func(from, to int) bool // messages that get lost
	Fsyncs  int
	Msgs    int
	cfg     Config
	servers []*Server
}

func init() {
	raft.SetLogger(&raft.DefaultLogger{Logger: log.New(io.Discard, "", 0)})
}

type repeatable struct{ *rand.Rand }

func (r repeatable) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r.Uint32())
	}
	return len(p), nil
}

// New starts the servers. The library draws its election timeouts from crypto/rand, which
// is replaced here. So only one cluster can run at a time.
func New(seed uint64, cfg Config) *Cluster {
	s := sim.New(seed)
	crand.Reader = repeatable{rand.New(rand.NewPCG(seed, 13))}
	if cfg.Fsync == nil {
		cfg.Fsync = sim.Const(0)
	}
	cfg.Inflight = max(cfg.Inflight, 1)
	if cfg.MaxMessage == 0 {
		cfg.MaxMessage = 1 << 20
	}
	c := &Cluster{Sim: s, cfg: cfg, Cut: func(int, int) bool { return false }}
	var voters []uint64
	for i := range cfg.Servers {
		voters = append(voters, uint64(i+1))
	}
	for i := range cfg.Servers {
		srv := &Server{ID: i + 1, c: c, speed: 1, disk: raft.NewMemoryStorage()}
		// All begin with the same snapshot, which contains the list of members.
		one := uint64(1)
		must(srv.disk.ApplySnapshot(&pb.Snapshot{Metadata: &pb.SnapshotMetadata{ConfState: &pb.ConfState{Voters: voters}, Index: &one, Term: &one}}))
		must(srv.disk.SetHardState(&pb.HardState{Term: &one, Commit: &one}))
		c.servers = append(c.servers, srv)
		srv.start()
	}
	return c
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func (c *Cluster) Server(id int) *Server { return c.servers[id-1] }

// Leader returns the leader with the highest term that is up and awake, or nil.
func (c *Cluster) Leader() *Server {
	var l *Server
	for _, s := range c.servers {
		if s.Up && !s.paused && s.role == raft.StateLeader && (l == nil || s.term > l.term) {
			l = s
		}
	}
	return l
}

func (s *Server) start() {
	s.Up, s.writing, s.paused, s.backlog = true, false, false, [2][]waiting{}
	s.role, s.Applied = raft.StateFollower, 1
	s.life++
	node, err := raft.NewRawNode(&raft.Config{
		ID: uint64(s.ID), ElectionTick: s.c.cfg.ElectionTicks, HeartbeatTick: s.c.cfg.HeartbeatTicks,
		Storage: s.disk, Applied: 1,
		MaxSizePerMsg: s.c.cfg.MaxMessage, MaxInflightMsgs: s.c.cfg.Inflight,
		CheckQuorum: true, PreVote: !s.c.cfg.NoPreVote,
		ReadOnlyOption: map[bool]raft.ReadOnlyOption{true: raft.ReadOnlyLeaseBased}[s.c.cfg.LeaseReads],
	})
	must(err)
	s.node = node
	life := s.life
	var tick func()
	tick = func() {
		if s.life != life || !s.Up {
			return
		}
		if !s.paused { // a process that stands still misses its ticks
			s.node.Tick()
			s.work()
		}
		s.c.After(s.c.cfg.Tick/s.speed, tick)
	}
	s.c.After(s.c.cfg.Tick*s.c.Rand.Float64(), tick)
}

const (
	peers = iota
	clients
)

// do runs f in the process: now, after a pause, or never, if it has crashed.
func (s *Server) do(life, from int, f func()) {
	switch {
	case !s.Up || s.life != life:
	case s.paused:
		s.backlog[from] = append(s.backlog[from], waiting{s.c.Now(), f})
	default:
		f()
	}
}

// Clock is the time as this server sees it. SetSpeed lets it run faster or slower from now on.
func (s *Server) Clock() float64 { return s.setAt[1] + (s.c.Now()-s.setAt[0])*s.speed }
func (s *Server) SetSpeed(v float64) {
	s.setAt = [2]float64{s.c.Now(), s.Clock()}
	s.speed = v
}

func (s *Server) Crash()   { s.Up = false }
func (s *Server) Restart() { s.start() }

// Pause stops the process for d seconds. Messages and disk operations wait for it.
func (s *Server) Pause(d float64) {
	s.paused = true
	life := s.life
	s.c.After(d, func() {
		if s.life != life || !s.Up {
			return
		}
		s.paused = false
		if p := s.c.cfg.Patience; p > 0 {
			s.backlog[clients] = slices.DeleteFunc(s.backlog[clients], func(w waiting) bool { return s.c.Now()-w.since > p })
		}
		// Which connection it looks at first after waking up is a matter of luck.
		for !s.paused && len(s.backlog[peers])+len(s.backlog[clients]) > 0 {
			from := s.c.Rand.IntN(2)
			if len(s.backlog[from]) == 0 {
				from = 1 - from
			}
			w := s.backlog[from][0]
			s.backlog[from] = s.backlog[from][1:]
			w.f()
		}
	})
}

// Propose gives a command to the server, which refuses it if it doesn't know a leader.
func (s *Server) Propose(data []byte) {
	s.do(s.life, clients, func() {
		if s.node.Propose(data) == nil {
			s.work()
		}
	})
}

// ReadIndex asks for an index at which a read with this ID is linearizable.
func (s *Server) ReadIndex(id []byte) {
	s.do(s.life, clients, func() { s.node.ReadIndex(id); s.work() })
}

// Do runs f in the process, as soon as it isn't paused.
func (s *Server) Do(f func()) { s.do(s.life, clients, f) }

func (s *Server) IsLeader() bool { return s.Up && s.role == raft.StateLeader }
func (s *Server) Term() uint64   { return s.term }

// work does what the library asks for, in the order that its documentation demands: write
// to the disk, then send, then apply. Only a leader sends before its own write is finished.
func (s *Server) work() {
	for !s.writing && s.node.HasReady() {
		rd := s.node.Ready()
		if rd.SoftState != nil {
			s.role = rd.SoftState.RaftState
		}
		if t := s.node.BasicStatus().GetTerm(); rd.SoftState != nil || t != s.term {
			s.term = t
			if s.c.cfg.Change != nil {
				s.c.cfg.Change(s.ID, t, s.role)
			}
		}
		early := s.role == raft.StateLeader
		if early {
			s.send(rd.Messages)
		}
		finish := func() {
			if !raft.IsEmptyHardState(rd.HardState) {
				must(s.disk.SetHardState(rd.HardState))
			}
			must(s.disk.Append(rd.Entries))
			if !early {
				s.send(rd.Messages)
			}
			for _, r := range rd.ReadStates {
				if s.c.cfg.Read != nil {
					s.c.cfg.Read(s.ID, r.Index, r.RequestCtx)
				}
			}
			for _, e := range rd.CommittedEntries {
				s.Applied = e.GetIndex()
				if s.c.cfg.Apply != nil {
					s.c.cfg.Apply(s.ID, e)
				}
			}
			s.node.Advance(rd)
		}
		if d := s.c.cfg.Fsync(s.c.Rand); rd.MustSync && d > 0 {
			s.c.Fsyncs++
			s.writing = true
			life := s.life
			s.c.After(d, func() {
				s.do(life, peers, func() { s.writing = false; finish(); s.work() })
			})
			return
		}
		finish()
	}
}

func (s *Server) send(ms []*pb.Message) {
	for _, m := range ms {
		from, to := int(m.GetFrom()), int(m.GetTo())
		s.c.Msgs++
		if s.c.cfg.Sent != nil {
			s.c.cfg.Sent(m)
		}
		if to == from || s.c.Cut(from, to) {
			continue
		}
		dst := s.c.servers[to-1]
		s.c.After(s.c.cfg.Delay(from, to), func() {
			dst.do(dst.life, peers, func() { _ = dst.node.Step(m); dst.work() }) // refused messages are normal
		})
	}
}
