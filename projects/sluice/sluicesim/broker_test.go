package sluicesim

import (
	"encoding/json"
	"slices"
	"time"
)

// SPOILER. The broker that connects the log, the controllers and the clients.

// note is what brokers say to each other.
type note struct {
	Raft []byte `json:",omitempty"`
	Kind string `json:",omitempty"` // "life", "want", "data"
	Life uint64 `json:",omitempty"`

	P, Epoch int
	Ask      int `json:",omitempty"` // the number of the question, and of its answer
	// A follower wants everything from here on. Its last batch has this epoch.
	From int64 `json:",omitempty"`
	Last int   `json:",omitempty"`
	// The leader answers: with batches, or with a place up to which both logs are the same.
	Batches []([]byte) `json:",omitempty"`
	High    int64      `json:",omitempty"`
	Cut     bool       `json:",omitempty"`
	Reset   bool       `json:",omitempty"`
	Memory  []byte     `json:",omitempty"`
}

// replica is this broker's copy of one partition.
type replica struct {
	p     int
	log   *partitionLog
	meta  *partition
	epoch int   // the one that we've adapted to
	lead  bool  // in this epoch
	high  int64 // the high watermark, as far as we know

	// Only the leader.
	begin    int64         // where its epoch begins
	progress map[int]int64 // what others have on their disks
	caught   map[int]int   // the tick at which they had everything
	askedAt  map[int]int
	endThen  map[int]int64 // our end when they asked last
	want     map[int]*note // others who wait for more
	wish     []int         // the list that we've asked the controllers for
	wishRev  int
	wished   int
	produces []waiting
	fetches  []waiting

	// Only a follower.
	asked int // tick
	ask   int // the number of our latest question
}

// waiting is a client who hasn't got an answer yet.
type waiting struct {
	id        uint64
	base, end int64
	fetch     Fetch
	until     int
}

type broker struct {
	broken
	fast
	journal  *journal
	leaving  bool
	cfg      Config
	life     uint64
	now      int
	ctl      *controller
	meta     *metadata
	parts    []*replica
	heard    map[int]int
	members  map[[2]string]int
	since    int // which tick we lead the controllers
	wasLead  bool
	proposed map[string]int
	open     map[uint64]bool
	out      Output
	err      error
}

func reference(x broken, how ...fast) New {
	var f fast
	if len(how) > 0 {
		f = how[0]
	}
	return func(cfg Config) (Broker, error) {
		b := &broker{broken: x, fast: f, cfg: cfg, life: cfg.Rand.Uint64() | 1, meta: newMetadata(cfg, x),
			heard: map[int]int{}, members: map[[2]string]int{}, proposed: map[string]int{}, open: map[uint64]bool{}}
		var err error
		if b.ctl, err = openController(cfg); err != nil {
			return nil, err
		}
		var logs []*partitionLog
		for p := range cfg.Partitions {
			l, err := openLog(cfg.Disk, p, cfg, x)
			if err != nil {
				return nil, err
			}
			logs = append(logs, l)
			b.parts = append(b.parts, &replica{p: p, log: l, meta: b.meta.parts[p], high: l.start(), asked: -100})
		}
		if f.journal {
			b.journal, err = openJournal(cfg, f, logs)
		}
		if f.talks {
			for p, l := range logs {
				cfg.Log("partition %d: is here up to %d", p, l.end()-1)
			}
		}
		return b, err
	}
}

func (b *broker) say(to int, n note) {
	if b.binary {
		b.out.Messages = append(b.out.Messages, Message{to, n.marshal()})
		return
	}
	p, err := json.Marshal(n)
	must(err)
	b.out.Messages = append(b.out.Messages, Message{to, p})
}

func (b *broker) reply(id uint64, r Reply, err error) {
	if err != nil {
		r = nil
	}
	b.out.Answers = append(b.out.Answers, Answer{id, r, err})
}

func (b *broker) check(err error) {
	if err != nil && b.err == nil {
		b.err = err
	}
}

// propose doesn't say the same thing again and again.
func (b *broker) propose(key string, c command) {
	if last, ok := b.proposed[key]; ok && b.now-last < 20 {
		return
	}
	if b.ctl.propose(c) {
		b.proposed[key] = b.now
	}
}

func (b *broker) Tick() {
	if b.err != nil && !b.finishesFirst {
		return // the disk has lost something. The next Sync would say that everything is fine
	}
	b.now++
	b.ctl.tick()
	if b.now%10 == 1 && !b.leaving {
		for _, x := range b.cfg.Brokers {
			if x != b.cfg.ID {
				b.say(x, note{Kind: "life", Life: b.life})
			}
		}
		b.alive(b.cfg.ID, b.life)
	}
	b.control()
	for _, r := range b.parts {
		r.log.now = b.now
		if b.now%100 == 0 {
			r.log.forget()
		}
		if r.lead {
			b.others(r)
		}
		r.fetches = slices.DeleteFunc(r.fetches, func(w waiting) bool {
			if b.now < w.until || b.forgetsReader {
				return false
			}
			b.reply(w.id, Fetched{High: r.high}, nil)
			return true
		})
		r.produces = slices.DeleteFunc(r.produces, func(w waiting) bool {
			if b.now < w.until {
				return false
			}
			b.reply(w.id, nil, ErrMaybe)
			return true
		})
	}
}

// leave tells the controllers what they would otherwise notice after a second. It returns true when
// the broker isn't needed any more.
func (b *broker) leave() bool {
	b.leaving = true
	if b.meta.alive[b.cfg.ID] {
		b.propose("leaving", command{Kind: "dead", Broker: b.cfg.ID, Life: b.life})
		return false
	}
	return !slices.ContainsFunc(b.parts, func(r *replica) bool { return r.lead })
}

// alive handles a sign of life.
func (b *broker) alive(x int, life uint64) {
	b.heard[x] = b.now
	if b.ctl.leads() && (!b.meta.alive[x] || b.meta.lives[x] != life) {
		b.propose("alive"+string(rune(x)), command{Kind: "alive", Broker: x, Life: life})
	}
}

// control is the work of the controllers' leader: noticing who's silent.
func (b *broker) control() {
	lead := b.ctl.leads()
	if lead && !b.wasLead {
		b.since = b.now
	}
	b.wasLead = lead
	if b.ownOpinion {
		for _, x := range b.cfg.Brokers {
			if b.now-b.heard[x] > b.cfg.SessionTicks && b.meta.alive[x] && x != b.cfg.ID {
				b.meta.apply(command{Kind: "dead", Broker: x, Life: b.meta.lives[x]})
				b.meta.version++
			}
		}
		return
	}
	if !lead {
		return
	}
	for _, x := range b.cfg.Brokers {
		if x != b.cfg.ID && b.meta.alive[x] && b.now-max(b.heard[x], b.since) > b.cfg.SessionTicks {
			b.propose("dead"+string(rune(x)), command{Kind: "dead", Broker: x, Life: b.meta.lives[x]})
		}
	}
	if b.balance && b.now%100 == 0 && b.now-b.since > 200 {
		b.home()
	}
	for _, name := range slices.Sorted(mapKeys(b.meta.groups)) {
		for _, m := range b.meta.groups[name].members {
			if b.now-max(b.members[[2]string{name, m}], b.since) > b.cfg.SessionTicks && !b.noExpiry {
				b.propose("gone"+name+"/"+m, command{Kind: "leave", Group: name, Member: m})
			}
		}
	}
}

// home gives partitions back to the first broker on their list. Without it, whoever started last leads
// nothing for ever, because nobody else ever dies.
func (b *broker) home() {
	for p, x := range b.meta.parts {
		if first := x.Copies[0]; x.Leader != 0 && x.Leader != first && b.meta.alive[first] && slices.Contains(x.InSync, first) {
			b.ctl.propose(command{Kind: "home", P: p, Epoch: x.Epoch})
		}
	}
}

// others is the work of a partition's leader: who is in sync?
func (b *broker) others(r *replica) {
	if r.wish != nil {
		if b.now-r.wished > 20 {
			b.wants(r, r.wish)
		}
		return
	}
	list := slices.Clone(r.meta.InSync)
	for _, x := range r.meta.Copies {
		if x == b.cfg.ID {
			continue
		}
		behind := b.now - r.caught[x]
		at, known := r.progress[x]
		switch in := slices.Contains(list, x); {
		case in && behind > b.cfg.LagTicks && (len(list) > b.cfg.MinInSync || b.shrinksToOne):
			list = slices.DeleteFunc(list, func(y int) bool { return y == x })
		case !in && known && at >= r.high && (at >= r.begin || b.addsBehind) && b.now-r.askedAt[x] < 20 && b.meta.alive[x]:
			list = append(list, x)
		}
	}
	if !slices.Equal(list, r.meta.InSync) {
		if b.shrinksAlone && len(list) < len(r.meta.InSync) {
			r.meta.InSync = list // nobody else hears of it
			return
		}
		b.wants(r, list)
	}
}

func (b *broker) wants(r *replica, list []int) {
	r.wish, r.wishRev, r.wished = list, r.meta.rev, b.now
	b.ctl.propose(command{Kind: "insync", P: r.p, Epoch: r.epoch, Rev: r.meta.rev, InSync: list})
}

func (b *broker) Step(from int, message []byte) {
	if b.err != nil && !b.finishesFirst {
		return // the disk has lost something. The next Sync would say that everything is fine
	}
	n, err := unmarshalNote(message)
	must(err)
	switch {
	case n.Raft != nil:
		b.ctl.step(n.Raft)
	case n.Kind == "life":
		b.alive(from, n.Life)
	case n.Kind == "want":
		r := b.parts[n.P]
		if !r.lead || n.Epoch != r.epoch && !b.oldProgress {
			return // it will hear of the new epoch from the controllers
		}
		r.want[from] = &n
	case n.Kind == "data":
		r := b.parts[n.P]
		if r.lead || (n.Epoch != r.epoch || r.meta.Leader != from) && !b.oldEpochs {
			return
		}
		if n.Ask != r.ask && !b.oldAnswers {
			return // late or repeated. "Cut off everything from 222" was right once, and never again
		}
		b.check(b.follow(r, n))
	}
}

// follow handles what a leader has sent.
func (b *broker) follow(r *replica, n note) error {
	l := r.log
	r.asked = -100
	r.ask++
	switch {
	case n.Reset:
		r.high = n.From
		return l.reset(n.From, n.Memory)
	case n.Cut:
		to := min(n.From, l.endOf(n.Last))
		if to < l.end() {
			b.cfg.Log("partition %d: cuts off %d to %d", r.p, to, l.end()-1)
			r.high = min(r.high, to)
			return l.cut(to)
		}
		return nil
	}
	for _, p := range n.Batches {
		x, _, err := decode(p, true)
		must(err)
		if x.base != l.end() {
			continue
		}
		if b.memoryNotRebuilt {
			x.producer = 0 // only the leader remembers
		}
		if err := l.append(x); err != nil {
			return err
		}
	}
	r.high = max(r.high, min(n.High, l.end()))
	return nil
}

// serve answers a follower, if there's something to say.
func (b *broker) serve(r *replica, to int, force bool) error {
	n, l := r.want[to], r.log
	end := l.endOf(n.Last)
	known := l.lastEpoch(end) // the newest epoch of ours that isn't newer than the follower's
	switch {
	case b.noTruncate:
	case n.Last == 0 && n.From == l.start(): // its log is empty, and it begins like ours
	case n.From < l.start(), known == 0:
		m, err := l.startMemory()
		b.say(to, note{Kind: "data", Ask: n.Ask, P: r.p, Epoch: r.epoch, Reset: true, From: l.start(), Memory: m})
		delete(r.want, to)
		return err
	case n.From > end || known != n.Last:
		b.say(to, note{Kind: "data", Ask: n.Ask, P: r.p, Epoch: r.epoch, Cut: true, From: end, Last: known})
		delete(r.want, to)
		return nil
	}
	if n.From != r.progress[to] || r.askedAt[to] == 0 {
		force = true
	}
	r.progress[to] = n.From
	if n.From >= l.end() {
		r.caught[to] = b.now
	} else if n.From >= r.endThen[to] {
		r.caught[to] = max(r.caught[to], r.askedAt[to])
	}
	r.askedAt[to], r.endThen[to] = b.now, l.end()
	if n.From >= l.end() && !force {
		return nil // it waits
	}
	answer := note{Kind: "data", Ask: n.Ask, P: r.p, Epoch: r.epoch, High: r.high}
	switch {
	case b.raw:
		size := 1 << 20
		if !b.more {
			size = 20 << 10
		}
		p, err := l.chunk(n.From, l.end(), size)
		if err != nil {
			return err
		}
		answer.Batches = split(p)
	default:
		most := 20
		if b.more {
			most = 1000
		}
		batches, err := l.read(n.From, l.end(), most)
		if err != nil {
			return err
		}
		for _, x := range batches {
			answer.Batches = append(answer.Batches, encode(x))
		}
	}
	if len(answer.Batches) > 0 || n.High != r.high {
		b.say(to, answer)
		delete(r.want, to)
	}
	return nil
}

func (b *broker) Ask(id uint64, q Question) {
	if b.err != nil && !b.finishesFirst {
		return // the disk has lost something. The next Sync would say that everything is fine
	}
	switch q := q.(type) {
	case Produce:
		b.produce(id, q)
	case Fetch:
		b.fetch(id, q)
	case Describe:
		b.reply(id, b.meta.describe(), nil)
	case Join:
		b.members[[2]string{q.Group, q.Member}] = b.now
		if g := b.meta.groups[q.Group]; g != nil && slices.Contains(g.members, q.Member) && b.ctl.leads() {
			b.reply(id, b.meta.joined(g, q.Member), nil)
			return
		}
		b.throughLog(id, command{Kind: "join", Group: q.Group, Member: q.Member})
	case Leave:
		b.throughLog(id, command{Kind: "leave", Group: q.Group, Member: q.Member})
	case Commit:
		if b.commitEarly && b.ctl.leads() {
			b.reply(id, Done{}, nil)
			b.ctl.propose(command{Kind: "commit", Group: q.Group, Member: q.Member, Gen: q.Generation, P: q.Partition, Offset: q.Offset})
			return
		}
		b.throughLog(id, command{Kind: "commit", Group: q.Group, Member: q.Member, Gen: q.Generation, P: q.Partition, Offset: q.Offset})
	case Position:
		b.throughLog(id, command{Kind: "position", Group: q.Group, P: q.Partition})
	}
}

func (b *broker) throughLog(id uint64, c command) {
	if !b.ctl.leads() {
		b.reply(id, nil, Moved{int(b.ctl.raw.BasicStatus().Lead)})
		return
	}
	c.By, c.ByLife, c.ID = b.cfg.ID, b.life, id
	if !b.ctl.propose(c) {
		b.reply(id, nil, Moved{})
	}
}

func (b *broker) produce(id uint64, q Produce) {
	r := b.parts[q.Partition]
	if !r.lead {
		b.reply(id, nil, Moved{r.meta.Leader})
		return
	}
	l := r.log
	if q.Producer != 0 && !b.noMemory {
		m := l.memory[q.Producer]
		var next uint64
		if m != nil {
			next = m.next()
		}
		if m != nil && q.First < next {
			for _, s := range m.last {
				if s.first == q.First {
					if b.repeatsAtOnce {
						b.reply(id, Appended{s.offset}, nil)
						return
					}
					r.produces = append(r.produces, waiting{id: id, base: s.offset, end: s.offset + int64(s.n), until: b.now + 300})
					return
				}
			}
			b.reply(id, nil, ErrMaybe)
			return
		}
		if q.First != next && !b.takesGaps {
			b.reply(id, nil, ErrGap)
			return
		}
	}
	x := block{epoch: r.epoch, base: l.end(), producer: q.Producer, first: q.First, records: q.Records}
	if b.format2 {
		x.time = time.Now().UnixNano()
	}
	b.check(l.append(x))
	r.produces = append(r.produces, waiting{id: id, base: x.base, end: l.end(), until: b.now + 300})
}

func (b *broker) fetch(id uint64, q Fetch) {
	r := b.parts[q.Partition]
	switch {
	case !r.lead:
		b.reply(id, nil, Moved{r.meta.Leader})
	case q.Offset < r.log.start() || b.refusesUnknown && q.Offset > r.high:
		b.reply(id, nil, OutOfRange{r.log.start(), r.high})
	default: // also for an offset after our end: perhaps we're the one who's behind
		r.fetches = append(r.fetches, waiting{id: id, fetch: q, until: b.now + q.Wait})
	}
}

// adapt reacts to what the controllers have decided.
func (b *broker) adapt(r *replica) error {
	if r.wish != nil && r.meta.rev != r.wishRev {
		r.wish = nil
	}
	lead := r.meta.Leader == b.cfg.ID && (b.meta.lives[b.cfg.ID] == b.life || b.oldLife)
	if r.epoch == r.meta.Epoch && lead == r.lead {
		return nil
	}
	was := r.lead
	r.epoch, r.lead = r.meta.Epoch, lead
	for _, w := range r.produces {
		b.reply(w.id, nil, ErrMaybe)
	}
	for _, w := range r.fetches {
		b.reply(w.id, nil, Moved{r.meta.Leader})
	}
	r.produces, r.fetches, r.wish, r.asked = nil, nil, nil, -100
	if lead {
		if !b.oldProgress || r.progress == nil {
			r.progress = map[int]int64{}
		}
		r.caught, r.askedAt, r.endThen, r.want = map[int]int{}, map[int]int{}, map[int]int64{}, map[int]*note{}
		r.begin = r.log.end()
		for _, x := range r.meta.Copies {
			r.caught[x] = b.now
		}
		if b.talks {
			b.cfg.Log("partition %d: leads in epoch %d from %d on, final up to %d, in sync: %v", r.p, r.epoch, r.begin, r.high-1, r.meta.InSync)
		}
		return nil
	}
	if b.cutToHigh && !was && r.log.end() > r.high {
		return r.log.cut(r.high)
	}
	return nil
}

// settle does everything that's allowed now that the disk has finished.
func (b *broker) settle(r *replica) error {
	if !r.lead {
		if l := r.meta.Leader; l != 0 && l != b.cfg.ID && b.now-r.asked > 10 {
			r.asked = b.now
			r.ask++
			b.say(l, note{Kind: "want", Ask: r.ask, P: r.p, Epoch: r.epoch, From: r.log.end(), Last: r.log.lastEpoch(1 << 62), High: r.high})
		}
		return nil
	}
	for _, to := range slices.Sorted(mapKeys(r.want)) {
		if err := b.serve(r, to, false); err != nil {
			return err
		}
	}
	if b.raise(r) {
		for _, to := range slices.Sorted(mapKeys(r.want)) {
			if err := b.serve(r, to, true); err != nil {
				return err
			}
		}
	}
	r.produces = slices.DeleteFunc(r.produces, func(w waiting) bool {
		if w.end > r.high {
			return false
		}
		b.reply(w.id, Appended{w.base}, nil)
		return true
	})
	var err error
	r.fetches = slices.DeleteFunc(r.fetches, func(w waiting) bool {
		high := r.high
		if b.showsAll {
			high = r.log.end()
		}
		q := w.fetch
		if q.Offset >= high {
			if b.answersEmpty {
				b.reply(w.id, Fetched{High: high}, nil)
			}
			return b.answersEmpty
		}
		if b.neverWakes && w.until-b.now < q.Wait {
			return false
		}
		batches, e := r.log.read(q.Offset, high, q.Max+20)
		if e != nil {
			err = e
			return false
		}
		f := Fetched{High: high}
		for _, x := range batches {
			for i, rec := range x.records {
				if o := x.base + int64(i); o >= q.Offset && o < high && len(f.Records) < q.Max {
					f.Records = append(f.Records, rec)
				}
			}
		}
		b.reply(w.id, f, nil)
		return true
	})
	if err != nil {
		return err
	}
	return r.log.retain(b.cfg.KeepBytes, r.high)
}

// raise moves the high watermark: up to where everybody has it who may become the leader.
func (b *broker) raise(r *replica) bool {
	high := r.log.end()
	list := r.meta.InSync
	if !b.addsUncounted {
		for _, x := range r.wish { // the controllers may have agreed already, and we don't know it yet
			if !slices.Contains(list, x) {
				list = append(slices.Clone(list), x)
			}
		}
	}
	if len(list) < b.cfg.MinInSync && !b.shrinksToOne && !b.unclean && !b.shrinksAlone {
		return false
	}
	var ends []int64
	for _, x := range list {
		at := int64(-1)
		if x == b.cfg.ID {
			at = r.log.end()
		} else if p, ok := r.progress[x]; ok {
			at = p
		}
		ends = append(ends, at)
	}
	slices.Sort(ends)
	switch {
	case b.ackAlone:
	case b.ackMajority:
		high = ends[(len(ends)-1)/2]
	default:
		high = ends[0]
	}
	if high <= r.high {
		return false
	}
	r.high = high
	return true
}

func (b *broker) Output() Output {
	if b.err == nil {
		b.work()
	}
	if b.err != nil {
		return Output{Stop: b.err}
	}
	out := b.out
	b.out = Output{}
	return out
}

// work ends with the first error: whoever goes on writing after a failed Sync may be told by the next
// one that everything is fine.
func (b *broker) work() {
	stop := func(err error) bool { b.check(err); return b.err != nil && !b.finishesFirst }
	messages, committed, err := b.ctl.output()
	if stop(err) {
		return
	}
	for _, m := range messages {
		b.say(m.To, note{Raft: m.Data})
	}
	for _, c := range committed {
		b.meta.version++
		r, err := b.meta.apply(c)
		if c.By == b.cfg.ID && c.ByLife == b.life {
			b.reply(c.ID, r, err)
		}
	}
	for _, r := range b.parts {
		if stop(b.adapt(r)) {
			return
		}
		if b.early && r.lead { // the others can write while our own disk does. It counts later: see raise
			for _, to := range slices.Sorted(mapKeys(r.want)) {
				if stop(b.serve(r, to, false)) {
					return
				}
			}
		}
	}
	if b.early && b.send != nil {
		b.send(b.out.Messages)
		b.out.Messages = nil
	}
	if b.journal != nil {
		if stop(b.journal.sync()) {
			return
		}
	}
	for _, r := range b.parts {
		if r.lead || !b.followerNoSync {
			if stop(r.log.sync()) {
				return
			}
		}
	}
	for _, r := range b.parts {
		if stop(b.settle(r)) {
			return
		}
	}
}
