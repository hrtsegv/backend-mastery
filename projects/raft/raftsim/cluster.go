package raftsim

import (
	"container/heap"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"strings"
)

// Options describe a run. Times are in seconds.
type Options struct {
	Servers int
	Seed    uint64
	Time    float64 // how long there is trouble. Afterwards everything is repaired

	Loss   float64 // probability that a message gets lost
	Repeat float64 // ... that it arrives twice
	Delay  float64 // of a message, on average. Messages can overtake each other
	Disk   float64 // duration of a write, on average

	// How often this happens, in seconds on average. 0: never.
	Crashes, Partitions, Pauses float64

	Commands float64 // per second
	Reads    float64 // per second. 0: Read isn't called
	Compact  uint64  // entries after which a server is told to compact its log. 0: never
}

const (
	tick           = 0.010
	electionTicks  = 15
	heartbeatTicks = 3
	patience       = 20.0 // after the repair, within which the servers must agree again
)

// Report says what a run contained. Few elections or few crashes mean that it has proved little.
type Report struct {
	Leaders, Crashes, Partitions, Commands, Confirmed, Reads, Restored int
}

func (r Report) String() string {
	return fmt.Sprintf("%d leaders, %d crashes, %d partitions, %d of %d commands confirmed, %d reads, %d snapshots restored",
		r.Leaders, r.Crashes, r.Partitions, r.Confirmed, r.Commands, r.Reads, r.Restored)
}

type event struct {
	at  float64
	seq int
	f   func()
}

type queue []event

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	return q[i].at < q[j].at || q[i].at == q[j].at && q[i].seq < q[j].seq
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)   { *q = append(*q, x.(event)) }
func (q *queue) Pop() any {
	old := *q
	e := old[len(old)-1]
	*q = old[:len(old)-1]
	return e
}

type server struct {
	id   int
	node Node
	up   bool
	life int

	disk    [][]byte
	writing *Output // on its way to the disk
	paused  bool
	waiting []func() // calls that came while it was writing or paused

	applied  uint64
	state    uint64      // a hash of everything that was applied
	compact  uint64      // the index of the last Compact
	reads    []ReadIndex // allowed, but not applied that far yet
	promised promise
	clean    bool    // it crashed while nothing was on its way to the disk
	reign    uint64  // the term in which it leads, as far as we have seen
	commit   uint64  // its commit index when we looked last
	seen     promise // the end of its log when we looked last
}

// A promise is what others may have relied on since this server's last message.
type promise struct {
	term       uint64
	vote       int
	last, with uint64 // the last entry and its term
}

type chosen struct {
	term, state uint64
	command     string
	seenIn      uint64 // the term of the server that applied it first
}

type cluster struct {
	o       Options
	create  New
	rnd     *rand.Rand
	now     float64
	seq     int
	events  queue
	servers []*server
	cut     [][]bool
	calm    bool // no more trouble
	report  Report

	leaders   map[uint64]int // term → server
	log       []chosen       // what was applied at each index, by anybody
	open      map[string]int // commands without an answer → the server that has accepted it
	floor     uint64         // the highest index that a client knows about
	readFloor map[uint64]uint64
	lastRead  uint64

	trace   []string
	problem error

	early bool // for the tests of this package: send before the disk has finished
}

// Run simulates one cluster. The error contains the seed, the time and the last events.
func Run(o Options, create New) (Report, error) {
	c := newCluster(o, create)
	return c.run()
}

func newCluster(o Options, create New) *cluster {
	c := &cluster{o: o, create: create, rnd: rand.New(rand.NewPCG(o.Seed, 32)),
		leaders: map[uint64]int{}, open: map[string]int{}, readFloor: map[uint64]uint64{}}
	c.cut = make([][]bool, o.Servers+1)
	for i := range c.cut {
		c.cut[i] = make([]bool, o.Servers+1)
	}
	for i := range o.Servers {
		c.servers = append(c.servers, &server{id: i + 1})
	}
	return c
}

func (c *cluster) run() (Report, error) {
	for _, s := range c.servers {
		c.start(s)
	}
	c.clients()
	c.trouble()
	c.after(c.o.Time, c.repair)
	c.every(0.5, c.matching)
	c.until(c.o.Time + patience)
	if c.problem == nil {
		c.finalCheck()
	}
	if c.problem != nil {
		return c.report, fmt.Errorf("seed %d, after %.3f s: %w\n%s", c.o.Seed, c.now, c.problem, strings.Join(c.trace, "\n"))
	}
	return c.report, nil
}

func (c *cluster) after(d float64, f func()) {
	c.seq++
	heap.Push(&c.events, event{c.now + d, c.seq, f})
}

func (c *cluster) until(end float64) {
	for c.problem == nil && len(c.events) > 0 && c.events[0].at <= end {
		e := heap.Pop(&c.events).(event)
		c.now = e.at
		e.f()
	}
}

// every calls f at random times, on average every d seconds, as long as there is trouble.
func (c *cluster) every(d float64, f func()) {
	if d <= 0 {
		return
	}
	c.after(c.rnd.ExpFloat64()*d, func() {
		if !c.calm {
			f()
			c.every(d, f)
		}
	})
}

func (c *cluster) say(format string, args ...any) {
	if len(c.trace) >= 40 {
		c.trace = c.trace[1:]
	}
	c.trace = append(c.trace, fmt.Sprintf("  %8.3f s  ", c.now)+fmt.Sprintf(format, args...))
}

func (c *cluster) fail(format string, args ...any) {
	if c.problem == nil {
		c.problem = fmt.Errorf(format, args...)
	}
}

// The life of a server.

func (c *cluster) start(s *server) {
	s.up, s.writing, s.paused, s.waiting = true, nil, false, nil
	s.applied, s.state, s.compact, s.reign, s.commit = 0, 0, 0, 0, 0
	s.reads, s.seen = nil, promise{}
	s.life++
	all := make([]int, c.o.Servers)
	for i := range all {
		all[i] = i + 1
	}
	disk := make([][]byte, len(s.disk))
	for i, r := range s.disk {
		disk[i] = append([]byte(nil), r...)
	}
	s.node = c.create(Config{ID: s.id, Servers: all, ElectionTicks: electionTicks, HeartbeatTicks: heartbeatTicks,
		Rand: rand.New(rand.NewPCG(c.rnd.Uint64(), uint64(s.id))), Disk: disk})
	c.remembers(s)
	life := s.life
	var beat func()
	beat = func() {
		if s.life != life || !s.up {
			return
		}
		if !s.paused {
			c.call(s, func() { s.node.Tick() })
		}
		c.after(tick, beat)
	}
	c.after(tick*c.rnd.Float64(), beat)
	c.work(s)
}

// remembers checks a server that has just started. If it has forgotten a vote, it takes
// hundreds of runs until two leaders come out of it. The forgotten vote is visible now.
func (c *cluster) remembers(s *server) {
	st, p := s.node.Status(), s.promised
	switch {
	case st.Term < p.term:
		c.fail("S%d has been in term %d and has told others about it. After a restart, it is in term %d", s.id, p.term, st.Term)
	case st.Term == p.term && p.vote != 0 && st.Vote != p.vote:
		c.fail("S%d has voted for S%d in term %d. After a restart, it doesn't know that any more (vote: %d)", s.id, p.vote, p.term, st.Vote)
	case s.clean && p.last >= st.First && s.node.Term(p.last) != p.with:
		c.fail("S%d has had index %d of term %d on its disk. After a restart, this entry has term %d (0: it is missing)", s.id, p.last, p.with, s.node.Term(p.last))
	}
}

// call runs f in the server: now, or when it has finished writing or standing still.
func (c *cluster) call(s *server, f func()) {
	if !s.up {
		return
	}
	if s.writing != nil || s.paused {
		s.waiting = append(s.waiting, f)
		return
	}
	f()
	c.work(s)
}

func (c *cluster) work(s *server) {
	for c.problem == nil && s.up && s.writing == nil && !s.paused {
		out := s.node.Output()
		c.check(s)
		if c.early {
			c.send(s, out.Messages)
			out.Messages = nil
		}
		switch {
		case out.Checkpoint != nil || len(out.Records) > 0:
			s.writing = &out
			life := s.life
			c.after(c.rnd.ExpFloat64()*c.o.Disk, func() {
				if s.life == life && s.up {
					c.store(s, len(out.Records))
					c.finish(s, out)
				}
			})
			return
		case len(out.Messages) > 0 || out.Restore != nil || len(out.Committed) > 0 || len(out.Reads) > 0:
			c.finish(s, out)
			return
		case len(s.waiting) > 0:
			f := s.waiting[0]
			s.waiting = s.waiting[1:]
			f()
		default:
			return
		}
	}
}

func (c *cluster) store(s *server, records int) {
	if s.writing.Checkpoint != nil {
		s.disk = [][]byte{append([]byte(nil), s.writing.Checkpoint...)}
	}
	for _, r := range s.writing.Records[:records] {
		s.disk = append(s.disk, append([]byte(nil), r...))
	}
}

func (c *cluster) finish(s *server, out Output) {
	s.writing = nil
	st := s.node.Status()
	s.promised = promise{st.Term, st.Vote, st.Last, s.node.Term(st.Last)}
	c.send(s, out.Messages)
	if out.Restore != nil {
		c.restore(s, *out.Restore)
	}
	for _, e := range out.Committed {
		c.apply(s, e)
	}
	for _, r := range out.Reads {
		if _, asked := c.readFloor[r.ID]; asked {
			s.reads = append(s.reads, r)
		}
	}
	c.answerReads(s)
	if c.o.Compact > 0 && s.applied >= s.compact+c.o.Compact {
		s.compact = s.applied
		s.node.Compact(s.applied, binary.BigEndian.AppendUint64(nil, s.state))
	}
	c.work(s)
}

func (c *cluster) crash(s *server) {
	if !s.up {
		return
	}
	lost := 0
	s.clean = s.writing == nil
	if s.writing != nil {
		// The write was interrupted. A part of the records may have arrived.
		done := c.rnd.IntN(len(s.writing.Records) + 1)
		lost = len(s.writing.Records) - done
		if done > 0 || c.rnd.IntN(2) == 0 {
			c.store(s, done)
		}
	}
	s.up = false
	c.report.Crashes++
	c.say("S%d crashes, and %d records don't reach its disk", s.id, lost)
}

// The network.

func (c *cluster) send(s *server, ms []Message) {
	if c.early {
		s.promised.term = max(s.promised.term, s.node.Status().Term)
	}
	for _, m := range ms {
		if m.To < 1 || m.To > len(c.servers) || m.To == s.id {
			c.fail("S%d sends a message to S%d", s.id, m.To)
			return
		}
		copies := 1
		if !c.calm && c.rnd.Float64() < c.o.Repeat {
			copies = 2
		}
		if c.cut[s.id][m.To] || !c.calm && c.rnd.Float64() < c.o.Loss {
			continue
		}
		to, from, data := c.servers[m.To-1], s.id, append([]byte(nil), m.Data...)
		for range copies {
			delay := c.rnd.ExpFloat64() * c.o.Delay
			if !c.calm && c.rnd.IntN(100) == 0 {
				delay = c.rnd.Float64() // so late that the world has changed in the meantime
			}
			c.after(delay, func() {
				c.call(to, func() { to.node.Step(from, append([]byte(nil), data...)) })
			})
		}
	}
}

// The state machine: a hash of all commands, in their order.

func (c *cluster) apply(s *server, e Entry) {
	if e.Index != s.applied+1 {
		c.fail("S%d applies index %d after index %d", s.id, e.Index, s.applied)
		return
	}
	h := fnv.New64a()
	h.Write(binary.BigEndian.AppendUint64(nil, s.state))
	h.Write(e.Command)
	s.applied, s.state = e.Index, h.Sum64()
	if e.Index > uint64(len(c.log)) {
		c.log = append(c.log, chosen{e.Term, s.state, string(e.Command), s.node.Status().Term})
	} else if was := c.log[e.Index-1]; was.term != e.Term || was.command != string(e.Command) {
		c.fail("state machine safety: S%d applies %q of term %d at index %d. Another server has applied %q of term %d there",
			s.id, e.Command, e.Term, e.Index, was.command, was.term)
		return
	}
	if by, ok := c.open[string(e.Command)]; ok && by == s.id {
		delete(c.open, string(e.Command))
		c.report.Confirmed++
		c.floor = max(c.floor, e.Index)
	}
}

func (c *cluster) restore(s *server, snap Snapshot) {
	if snap.Index <= s.applied {
		c.fail("S%d restores index %d, but has already applied %d", s.id, snap.Index, s.applied)
		return
	}
	if snap.Index > uint64(len(c.log)) || len(snap.State) != 8 || binary.BigEndian.Uint64(snap.State) != c.log[snap.Index-1].state {
		c.fail("S%d restores a state for index %d that no server had at this point", s.id, snap.Index)
		return
	}
	s.applied, s.state, s.compact = snap.Index, binary.BigEndian.Uint64(snap.State), snap.Index
	c.report.Restored++
	c.say("S%d restores a snapshot of index %d", s.id, snap.Index)
}

func (c *cluster) answerReads(s *server) {
	var later []ReadIndex
	for _, r := range s.reads {
		if s.applied < r.Index {
			later = append(later, r)
			continue
		}
		if s.applied < c.readFloor[r.ID] {
			c.fail("read %d isn't linearizable: S%d answers it with the state of index %d, but index %d had been confirmed before it began",
				r.ID, s.id, s.applied, c.readFloor[r.ID])
			return
		}
		c.report.Reads++
		delete(c.readFloor, r.ID)
	}
	s.reads = later
}

// Clients and trouble.

func (c *cluster) pick() *server { return c.servers[c.rnd.IntN(len(c.servers))] }

func (c *cluster) clients() {
	var command func()
	command = func() {
		if c.calm {
			return
		}
		c.propose()
		c.after(c.rnd.ExpFloat64()/c.o.Commands, command)
	}
	if c.o.Commands > 0 {
		c.after(0, command)
	}
	if c.o.Reads > 0 {
		c.every(1/c.o.Reads, func() {
			s := c.pick()
			c.lastRead++
			id := c.lastRead
			c.readFloor[id] = c.floor
			c.call(s, func() {
				if !s.node.Read(id) {
					delete(c.readFloor, id)
				}
			})
		})
	}
}

// propose gives a new command to everybody who believes that they lead.
func (c *cluster) propose() {
	for _, s := range c.servers {
		if !s.up || !s.node.Status().Leader {
			continue
		}
		c.report.Commands++
		command := fmt.Sprintf("command %d", c.report.Commands)
		c.call(s, func() {
			if s.node.Propose([]byte(command)) {
				c.open[command] = s.id
			}
		})
	}
}

func (c *cluster) trouble() {
	crash := func(s *server, away float64) {
		if !s.up {
			return
		}
		c.crash(s)
		c.after(c.rnd.ExpFloat64()*away, func() {
			if !s.up {
				c.say("S%d starts again", s.id)
				c.start(s)
			}
		})
	}
	c.every(c.o.Crashes, func() {
		crash(c.pick(), 0.5)
		if c.rnd.IntN(4) > 0 {
			return
		}
		// Many errors only show when servers crash during an election and are back before
		// it is over. Chance alone hardly ever does this, so help it: everybody loses the
		// leader, and then several servers restart quickly.
		c.say("nobody hears from anybody for a moment, and then several servers restart")
		for i := range c.cut {
			for j := range c.cut {
				c.cut[i][j] = i != j
			}
		}
		away := (1 + c.rnd.Float64()) * electionTicks * tick
		c.after(away, c.heal)
		for range 3 * len(c.servers) {
			s := c.pick()
			c.after(away+c.rnd.Float64()*electionTicks*tick, func() { crash(s, 0.005) })
		}
	})
	c.every(c.o.Pauses, func() {
		if s := c.pick(); s.up && !s.paused {
			c.pause(s, c.rnd.ExpFloat64()*0.5)
		}
	})
	c.every(c.o.Partitions, func() {
		c.report.Partitions++
		// Either two groups, or one direction between two servers.
		if c.rnd.IntN(3) > 0 {
			group := c.rnd.IntN(1<<c.o.Servers-2) + 1
			for i := range c.servers {
				for j := range c.servers {
					c.cut[i+1][j+1] = group>>i&1 != group>>j&1
				}
			}
			c.say("the network is cut into two groups, one of them: %s", names(group))
		} else {
			a, b := c.pick().id, c.pick().id
			c.cut[a][b] = a != b
			c.say("messages from S%d to S%d don't arrive any more", a, b)
		}
		c.after(c.rnd.ExpFloat64()*1.5, c.heal)
	})
}

func names(group int) string {
	var s []string
	for i := 0; group>>i > 0; i++ {
		if group>>i&1 == 1 {
			s = append(s, fmt.Sprintf("S%d", i+1))
		}
	}
	return strings.Join(s, " ")
}

func (c *cluster) heal() {
	for i := range c.cut {
		clear(c.cut[i])
	}
	c.say("the network works again")
}

func (c *cluster) pause(s *server, d float64) {
	c.say("S%d stands still for %.0f ms", s.id, d*1000)
	s.paused = true
	life := s.life
	c.after(d, func() {
		if s.life == life && s.up {
			s.paused = false
			c.work(s)
		}
	})
}

func (c *cluster) repair() {
	c.calm = true
	c.heal()
	c.say("the end of all trouble")
	for _, s := range c.servers {
		if !s.up {
			c.start(s)
		}
	}
	// New commands, one per second, so that the servers can show that they work again.
	for i := range int(patience) - 5 {
		c.after(float64(i), c.propose)
	}
}

// The checks.

func (c *cluster) check(s *server) {
	st := s.node.Status()
	if st.Leader {
		if other, ok := c.leaders[st.Term]; ok && other != s.id {
			c.fail("election safety: S%d and S%d both lead in term %d", other, s.id, st.Term)
			return
		}
		if s.reign != st.Term {
			if _, ok := c.leaders[st.Term]; !ok {
				c.report.Leaders++
				c.say("S%d leads in term %d", s.id, st.Term)
			}
			c.leaders[st.Term] = s.id
			for i, e := range c.log {
				index := uint64(i + 1)
				if index >= st.First && e.seenIn <= st.Term && s.node.Term(index) != e.term {
					c.fail("leader completeness: S%d leads in term %d, but index %d, which was committed with term %d, has term %d in its log",
						s.id, st.Term, index, e.term, s.node.Term(index))
					return
				}
			}
		} else if st.Commit > s.commit && s.node.Term(st.Commit) != st.Term {
			// The damage of Figure 8 needs many steps. The broken rule is visible long before.
			c.fail("S%d leads in term %d and commits up to index %d by counting copies. This entry is of term %d, and only entries of its own term may be counted",
				s.id, st.Term, st.Commit, s.node.Term(st.Commit))
			return
		}
		s.reign = st.Term
	} else {
		s.reign = 0
	}
	if st.Commit < s.commit {
		c.fail("the commit index of S%d goes back from %d to %d", s.id, s.commit, st.Commit)
	}
	if st.Commit > st.Last {
		c.fail("S%d has committed up to index %d, but its log ends at %d", s.id, st.Commit, st.Last)
	}
	s.commit = st.Commit
	c.keeps(s, st)
}

// keeps checks that a follower only cuts off what contradicts the leader. If it cuts off
// more, the next messages usually repair it, and nobody notices. But it has confirmed these
// entries, and somebody may be counting on them.
func (c *cluster) keeps(s *server, st Status) {
	was := s.seen
	s.seen = promise{term: st.Term, last: st.Last, with: s.node.Term(st.Last)}
	id := c.leaders[st.Term]
	if id == 0 || id == s.id || was.term != st.Term || was.last < st.First || s.node.Term(was.last) == was.with {
		return
	}
	if l := c.servers[id-1]; l.up && l.reign == st.Term && l.node.Term(was.last) == was.with {
		c.fail("S%d cuts off index %d of term %d, although this entry is the same as in the log of the leader S%d", s.id, was.last, was.with, id)
	}
}

// matching compares the logs in pairs: the same term at the same index means that
// everything before it is the same, too.
func (c *cluster) matching() {
	for i, a := range c.servers {
		for _, b := range c.servers[i+1:] {
			sa, sb := a.node.Status(), b.node.Status()
			same := false
			for index := min(sa.Last, sb.Last); index > 0 && index >= max(sa.First, sb.First); index-- {
				equal := a.node.Term(index) == b.node.Term(index)
				if same && !equal {
					c.fail("log matching: S%d and S%d have the same entry at index %d, but different ones at index %d", a.id, b.id, index+1, index)
					return
				}
				same = equal
			}
		}
	}
}

func (c *cluster) finalCheck() {
	c.matching()
	last := uint64(len(c.log))
	for _, s := range c.servers {
		if s.applied != last {
			c.fail("%.0f s after the end of all trouble, S%d has applied up to index %d, and others up to %d", patience, s.id, s.applied, last)
			return
		}
	}
	if len(c.open) > 0 && c.log == nil {
		c.fail("nothing was ever committed")
	}
	if c.report.Confirmed == 0 {
		c.problem = errors.New("no command was confirmed, not even after the end of all trouble")
	}
}
