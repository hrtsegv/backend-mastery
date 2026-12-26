// Package raftmodel is Raft as a set of rules, not as a program: what may happen in which
// state. It has no network code and no timers. Each rule can be switched off, and a search
// through all orders of events then shows what the rule is good for.
//
// The model takes two shortcuts, which never add anything that a real cluster can't do:
// a won election is one step, and so is a message together with its effect. A message that
// gets lost or arrives late is a step that doesn't happen, or happens later.
package raftmodel

import (
	"bytes"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"strings"
	"unsafe"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
)

const (
	MaxServers = 5
	MaxTerm    = 5
	MaxLog     = 3
)

// Rules that are switched off, and the size of the world.
type Rules struct {
	Servers, Terms, Log int
	Members             uint8 // the members at the beginning, as bits. 0: all servers

	CommitOldTerms    bool // a leader commits any entry that a majority has
	ForgetVote        bool // the vote isn't on the disk when the answer is sent
	ForgetEntry       bool // the last entry isn't on the disk when it is confirmed
	NoLogCheck        bool // servers vote for anybody
	LongestLog        bool // they compare only the length of the logs
	NoPreviousCheck   bool // followers append without comparing the entry before
	AlwaysTruncate    bool // followers cut off everything after what a message contains
	CommitToEnd       bool // followers commit up to the end of their own log, if the leader is further
	AcceptOldLeaders  bool // followers accept messages with an old term
	Changes           bool // leaders may add or remove one server at a time
	ChangeImmediately bool // ... even before they have committed an entry of their own term
	AnyChange         bool // ... and may replace the list by any other
}

// An entry says who wrote it in which term. If it contains a list of members, it counts
// as soon as it is in the log.
type entry struct {
	term, leader int8
	members      uint8 // 0: an ordinary command
}

type server struct {
	term, voted int8 // voted: 0 nobody, else server+1
	leads       bool
	n           int8
	log         [MaxLog]entry
}

// reign is what has happened in one term: who led, what this leader's log looked like, up
// to where it has committed, and who has confirmed how much.
type reign struct {
	leader int8 // 0: nobody yet, else server+1
	n      int8
	commit int8
	log    [MaxLog]entry
	acked  [MaxServers]int8
}

type State struct {
	s      [MaxServers]server
	r      [MaxTerm]reign // by term-1
	chosen [MaxLog]entry  // what has been committed by anybody
	wrong  int8           // 1: two leaders in a term. 2: a leader lacks a committed entry. 3: different entries applied
	at     int8
}

const (
	elect = iota
	write
	change
	deliver
	commit
	restart
)

func (r Rules) members(log *[MaxLog]entry, n int8) uint8 {
	m := r.Members
	if m == 0 {
		m = 1<<r.Servers - 1
	}
	for _, e := range log[:n] {
		if e.members != 0 {
			m = e.members
		}
	}
	return m
}

func majority(set, members uint8) bool {
	return bits.OnesCount8(set&members) > bits.OnesCount8(members)/2
}

func (r Rules) wouldVote(voter, candidate *server) bool {
	last := func(s *server) int8 {
		if s.n == 0 {
			return 0
		}
		return s.log[s.n-1].term
	}
	switch a, b := last(candidate), last(voter); {
	case r.NoLogCheck:
		return true
	case r.LongestLog || a == b:
		return candidate.n >= voter.n
	default:
		return a > b
	}
}

func (r Rules) next(s State, emit func(explore.Label, State)) {
	if s.wrong != 0 {
		return
	}
	for i := range r.Servers {
		r.elections(s, i, emit)
		me := &s.s[i]
		if me.leads && int(me.n) < r.Log {
			t := s
			r.append(&t, i, entry{term: me.term, leader: int8(i + 1)})
			emit(explore.Label{Kind: write, A: int8(i), B: me.term}, t)
			r.changes(s, i, emit)
		}
		if r.ForgetVote && me.voted != 0 || r.ForgetEntry && me.n > 0 {
			t := s
			t.s[i].leads = false
			if r.ForgetVote {
				t.s[i].voted = 0
			}
			if r.ForgetEntry {
				t.s[i].n--
				t.s[i].log[t.s[i].n] = entry{}
			}
			what := int8(0)
			if r.ForgetEntry {
				what = 1
			}
			emit(explore.Label{Kind: restart, A: int8(i), B: what}, t)
		}
	}
	for term := int8(1); int(term) <= r.Terms; term++ {
		k := &s.r[term-1]
		if k.leader == 0 {
			continue
		}
		leader := int(k.leader - 1)
		for j := range r.Servers {
			if j != leader && (s.s[j].term <= term || r.AcceptOldLeaders) {
				r.deliveries(s, term, j, emit)
			}
		}
		if s.s[leader].leads && s.s[leader].term == term {
			r.commits(s, term, emit)
		}
	}
}

func (r Rules) append(s *State, leader int, e entry) {
	me := &s.s[leader]
	me.log[me.n] = e
	me.n++
	k := &s.r[me.term-1]
	k.log, k.n = me.log, me.n
	k.acked[leader] = me.n
}

// elections: server i gets the votes of a smallest sufficient group in some new term. How
// often it has tried before doesn't matter.
func (r Rules) elections(s State, i int, emit func(explore.Label, State)) {
	me := &s.s[i]
	members := r.members(&me.log, me.n)
	if members>>i&1 == 0 {
		return
	}
	need := bits.OnesCount8(members)/2 + 1
	for term := me.term + 1; int(term) <= r.Terms; term++ {
		can := uint8(1 << i)
		for j := range r.Servers {
			v := &s.s[j]
			if j != i && members>>j&1 == 1 && (v.term < term || v.term == term && v.voted == 0) && r.wouldVote(v, me) {
				can |= 1 << j
			}
		}
		for set := can; set > 0; set = (set - 1) & can {
			if set>>i&1 == 0 || bits.OnesCount8(set) != need {
				continue
			}
			t := s
			for j := range r.Servers {
				if set>>j&1 == 1 {
					t.s[j].term, t.s[j].voted, t.s[j].leads = term, int8(i+1), false
				}
			}
			k := &t.r[term-1]
			if k.leader != 0 {
				t.wrong, t.at = 1, term
			} else {
				t.s[i].leads = true
				*k = reign{leader: int8(i + 1), n: me.n, log: me.log}
				k.acked[i] = me.n
				for n := range int8(MaxLog) {
					if c := s.chosen[n]; c.term != 0 && c.term < term && (n >= me.n || me.log[n] != c) {
						t.wrong, t.at = 2, n+1
						break
					}
				}
			}
			emit(explore.Label{Kind: elect, A: int8(i), B: term, C: int8(set)}, t)
		}
	}
}

func (r Rules) changes(s State, i int, emit func(explore.Label, State)) {
	if !r.Changes {
		return
	}
	me := &s.s[i]
	k := &s.r[me.term-1]
	for n := k.commit; n < me.n; n++ {
		if me.log[n].members != 0 {
			return // one change after the other
		}
	}
	if !r.ChangeImmediately && (k.commit == 0 || me.log[k.commit-1].term != me.term) {
		return
	}
	now := r.members(&me.log, me.n)
	for to := uint8(1); to < 1<<r.Servers; to++ {
		if d := bits.OnesCount8(now ^ to); d == 1 || d > 1 && r.AnyChange {
			t := s
			r.append(&t, i, entry{term: me.term, leader: int8(i + 1), members: to})
			emit(explore.Label{Kind: change, A: int8(i), B: me.term, C: int8(to)}, t)
		}
	}
}

// deliveries: server j gets a message that the leader of this term has sent at some time.
// It contains the entries from+1 to upTo of the leader's log.
func (r Rules) deliveries(s State, term int8, j int, emit func(explore.Label, State)) {
	k := &s.r[term-1]
	for from := int8(0); from <= k.n; from++ {
		for upTo := from; upTo <= k.n; upTo++ {
			t := s
			me := &t.s[j]
			if from > me.n || from > 0 && me.log[from-1] != k.log[from-1] && !r.NoPreviousCheck {
				continue // refused. The leader will try again with earlier entries
			}
			if term > me.term {
				me.term, me.voted = term, 0
			}
			if term == me.term {
				me.leads = false
			}
			cut := r.AlwaysTruncate
			for n := from; n < upTo; n++ {
				if n >= me.n || me.log[n] != k.log[n] {
					cut = true
				}
			}
			if cut {
				for n := from; n < MaxLog; n++ {
					me.log[n] = entry{}
					if n < upTo {
						me.log[n] = k.log[n]
					}
				}
				me.n = upTo
			}
			t.r[term-1].acked[j] = max(k.acked[j], upTo)
			known := min(k.commit, upTo)
			if r.CommitToEnd {
				known = min(k.commit, me.n)
			}
			for n := range known {
				if t.chosen[n].term != 0 && me.log[n] != t.chosen[n] {
					t.wrong, t.at = 3, n+1
				}
			}
			if t != s {
				emit(explore.Label{Kind: deliver, A: int8(j), B: term, C: from<<4 | upTo}, t)
			}
		}
	}
}

func (r Rules) commits(s State, term int8, emit func(explore.Label, State)) {
	k := &s.r[term-1]
	for n := k.commit + 1; n <= k.n; n++ {
		have := uint8(0)
		for j := range r.Servers {
			if k.acked[j] >= n {
				have |= 1 << j
			}
		}
		if !majority(have, r.members(&k.log, k.n)) || k.log[n-1].term != term && !r.CommitOldTerms {
			continue
		}
		t := s
		t.r[term-1].commit = n
		for i := range n {
			if c := t.chosen[i]; c.term != 0 && c != k.log[i] {
				t.wrong, t.at = 3, i+1
			}
			t.chosen[i] = k.log[i]
		}
		emit(explore.Label{Kind: commit, A: k.leader - 1, B: term, C: n}, t)
	}
}

func (r Rules) Protocol() explore.Protocol[State] {
	return explore.Protocol[State]{Start: []State{{}}, Next: r.next, Broken: broken, Text: text}
}

func broken(s State) string {
	switch s.wrong {
	case 1:
		return fmt.Sprintf("term %d has two leaders", s.at)
	case 2:
		return fmt.Sprintf("the new leader doesn't have the committed entry %d", s.at)
	case 3:
		return fmt.Sprintf("two servers have applied different entries at index %d", s.at)
	}
	return ""
}

func group(set int8) string {
	var names []string
	for i := range MaxServers {
		if set>>i&1 == 1 {
			names = append(names, fmt.Sprintf("S%d", i+1))
		}
	}
	return strings.Join(names, " ")
}

func text(l explore.Label) string {
	switch l.Kind {
	case elect:
		return fmt.Sprintf("S%d becomes the leader of term %d, with the votes of %s", l.A+1, l.B, group(l.C))
	case write:
		return fmt.Sprintf("S%d appends a new entry of term %d to its own log", l.A+1, l.B)
	case change:
		return fmt.Sprintf("S%d appends a new list of members: %s", l.A+1, group(l.C))
	case deliver:
		if from, upTo := l.C>>4+1, l.C&15; from > upTo {
			return fmt.Sprintf("S%d gets a heartbeat from the leader of term %d, after index %d", l.A+1, l.B, upTo)
		} else if from == upTo {
			return fmt.Sprintf("S%d gets entry %d from the leader of term %d", l.A+1, upTo, l.B)
		} else {
			return fmt.Sprintf("S%d gets entries %d to %d from the leader of term %d", l.A+1, from, upTo, l.B)
		}
	case commit:
		return fmt.Sprintf("S%d commits up to index %d", l.A+1, l.C)
	}
	return fmt.Sprintf("S%d restarts, without its last %s", l.A+1, [2]string{"vote", "entry"}[l.B])
}

// Same returns the same state for all states that differ only in the names of the servers.
// Only for clusters in which all servers have equal roles.
func (r Rules) Same(s State) State {
	best := s
	order := make([]int, r.Servers)
	for i := range order {
		order[i] = i
	}
	var permute func(k int)
	permute = func(k int) {
		if k == len(order) {
			if t := s.rename(order); less(&t, &best) {
				best = t
			}
			return
		}
		for i := k; i < len(order); i++ {
			order[k], order[i] = order[i], order[k]
			permute(k + 1)
			order[k], order[i] = order[i], order[k]
		}
	}
	permute(0)
	return best
}

func (s State) rename(order []int) State {
	t := s
	name := func(id int8) int8 { // server+1, or 0
		if id == 0 {
			return 0
		}
		return int8(order[id-1] + 1)
	}
	entries := func(log [MaxLog]entry) [MaxLog]entry {
		for i := range log {
			log[i].leader = name(log[i].leader)
			list := uint8(0)
			for j, to := range order {
				list |= log[i].members >> j & 1 << to
			}
			log[i].members = list
		}
		return log
	}
	for i, to := range order {
		t.s[to] = s.s[i]
		t.s[to].voted = name(s.s[i].voted)
		t.s[to].log = entries(s.s[i].log)
	}
	for k := range t.r {
		t.r[k].leader = name(s.r[k].leader)
		t.r[k].log = entries(s.r[k].log)
		for i, to := range order {
			t.r[k].acked[to] = s.r[k].acked[i]
		}
	}
	t.chosen = entries(s.chosen)
	return t
}

func less(a, b *State) bool {
	x := unsafe.Slice((*byte)(unsafe.Pointer(a)), unsafe.Sizeof(*a))
	y := unsafe.Slice((*byte)(unsafe.Pointer(b)), unsafe.Sizeof(*b))
	return bytes.Compare(x, y) < 0
}

// Logs draws the logs of all servers, as the terms of their entries.
func (s State) Logs(servers int) string {
	var b strings.Builder
	for i := range servers {
		fmt.Fprintf(&b, "S%d [", i+1)
		for n, e := range s.s[i].log[:s.s[i].n] {
			if n > 0 {
				b.WriteByte(' ')
			}
			fmt.Fprint(&b, e.term)
		}
		b.WriteString("]  ")
	}
	return strings.TrimSpace(b.String())
}

// Random takes up to steps random steps and says whether something went wrong.
func (r Rules) Random(rnd *rand.Rand, steps int) bool {
	var s State
	var options []State
	for range steps {
		options = options[:0]
		r.next(s, func(_ explore.Label, to State) { options = append(options, to) })
		if len(options) == 0 {
			return false
		}
		s = options[rnd.IntN(len(options))]
		if s.wrong != 0 {
			return true
		}
	}
	return false
}
