package sluicesim

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// simple is a broker as you'd write it in an afternoon: whoever has the lowest number and is alive
// leads, records are written into a file, sent to the others, and confirmed. It works as long as
// nothing happens. It isn't a spoiler: it's here because the bench must cope with a broker that has
// nothing in common with the reference.
type simple struct {
	cfg    Config
	now    int
	heard  map[int]int
	parts  []simplePart
	marks  map[int]int64
	joined []string
	gen    int
	out    Output
}

type simplePart struct {
	f       File
	records [][]byte
	waits   []waiting
}

type simpleNote struct {
	P       int
	At      int64
	Records [][]byte
}

func newSimple(cfg Config) (Broker, error) {
	s := &simple{cfg: cfg, heard: map[int]int{}, marks: map[int]int64{}}
	for p := range cfg.Partitions {
		f, err := cfg.Disk.Open(fmt.Sprintf("partition-%d", p))
		if err != nil {
			return nil, err
		}
		data := make([]byte, f.Size())
		if len(data) > 0 {
			if _, err := f.ReadAt(data, 0); err != nil {
				return nil, err
			}
		}
		x := simplePart{f: f}
		for line := range bytes.Lines(data) {
			var r []byte
			if json.Unmarshal(line, &r) == nil {
				x.records = append(x.records, r)
			}
		}
		s.parts = append(s.parts, x)
	}
	return s, nil
}

func (s *simple) copies(p int) (c []int) {
	for i := range s.cfg.Copies {
		c = append(c, s.cfg.Brokers[(p+i)%len(s.cfg.Brokers)])
	}
	return c
}

func (s *simple) leader(p int) int {
	c := s.copies(p)
	slices.Sort(c)
	for _, b := range c {
		if b == s.cfg.ID || s.now-s.heard[b] < s.cfg.SessionTicks {
			return b
		}
	}
	return 0
}

func (s *simple) write(p int, records [][]byte) {
	x := &s.parts[p]
	for _, r := range records {
		line, _ := json.Marshal(r)
		_ = x.f.Append(append(line, '\n'))
		x.records = append(x.records, slices.Clone(r))
	}
}

func (s *simple) Tick() {
	s.now++
	for _, b := range s.cfg.Brokers {
		if b != s.cfg.ID && s.now%10 == 0 {
			s.out.Messages = append(s.out.Messages, Message{b, []byte("{}")})
		}
	}
	for p := range s.parts {
		x := &s.parts[p]
		x.waits = slices.DeleteFunc(x.waits, func(w waiting) bool {
			if int(w.fetch.Offset) >= len(x.records) && s.now < w.until {
				return false
			}
			f := Fetched{High: int64(len(x.records))}
			for i := w.fetch.Offset; i < f.High && len(f.Records) < w.fetch.Max; i++ {
				f.Records = append(f.Records, x.records[i])
			}
			s.out.Answers = append(s.out.Answers, Answer{ID: w.id, Reply: f})
			return true
		})
	}
}

func (s *simple) Step(from int, message []byte) {
	s.heard[from] = s.now
	var n simpleNote
	if json.Unmarshal(message, &n) == nil && int(n.At) == len(s.parts[n.P].records) {
		s.write(n.P, n.Records)
	}
}

func (s *simple) Ask(id uint64, q Question) {
	answer := func(r Reply) { s.out.Answers = append(s.out.Answers, Answer{ID: id, Reply: r}) }
	switch q := q.(type) {
	case Produce:
		if l := s.leader(q.Partition); l != s.cfg.ID {
			s.out.Answers = append(s.out.Answers, Answer{ID: id, Err: Moved{l}})
			return
		}
		at := int64(len(s.parts[q.Partition].records))
		s.write(q.Partition, q.Records)
		m, _ := json.Marshal(simpleNote{q.Partition, at, q.Records})
		for _, b := range s.copies(q.Partition) {
			if b != s.cfg.ID {
				s.out.Messages = append(s.out.Messages, Message{b, m})
			}
		}
		answer(Appended{at})
	case Fetch:
		x := &s.parts[q.Partition]
		x.waits = append(x.waits, waiting{id: id, fetch: q, until: s.now + q.Wait})
	case Join:
		if !slices.Contains(s.joined, q.Member) {
			s.joined, s.gen = append(s.joined, q.Member), s.gen+1
		}
		j := Joined{Generation: s.gen}
		for p := range s.parts {
			if s.joined[p%len(s.joined)] == q.Member {
				j.Partitions = append(j.Partitions, p)
			}
		}
		answer(j)
	case Commit:
		s.marks[q.Partition] = q.Offset
		answer(Done{})
	case Position:
		at, ok := s.marks[q.Partition]
		if !ok {
			at = -1
		}
		answer(Positioned{at})
	case Leave:
		answer(Done{})
	case Describe:
		d := Described{Version: uint64(s.now)}
		for p := range s.parts {
			d.Partitions = append(d.Partitions, Partition{Leader: s.leader(p), Epoch: 1, Copies: s.copies(p), InSync: s.copies(p)})
		}
		answer(d)
	}
}

func (s *simple) Output() Output {
	out := s.out
	s.out = Output{}
	return out
}

func TestASimpleBrokerFailsEverywhere(t *testing.T) {
	for _, l := range Levels {
		_, err := many(l.Options, 5, newSimple)
		if err == nil {
			t.Errorf("level %q: the simple broker has passed", l.Name)
			continue
		}
		first, _, _ := strings.Cut(err.Error(), "\n")
		t.Logf("%s: %s", l.Name, first)
	}
}

// In a world without trouble, it works. Otherwise the bench would find errors where there are none.
func TestASimpleBrokerWorksOnAGoodDay(t *testing.T) {
	o := Options{Seed: 1, Brokers: 1, Copies: 1, Time: 5, Partitions: 2, Producers: 2, Readers: 1, Rate: 10}
	if _, err := Run(o, newSimple); err != nil {
		t.Error(err)
	}
}

func TestARunCanBeRepeated(t *testing.T) {
	o := Levels[len(Levels)-1].Options
	if err := repeatable(o, reference(broken{})); err != nil {
		t.Error(err)
	}
	n := 0
	chance := func(cfg Config) (Broker, error) { // something else in every run
		n++
		cfg.Rand.IntN(n)
		cfg.Rand.Uint64N(uint64(n))
		for range n {
			cfg.Rand.Uint64()
		}
		return reference(broken{})(cfg)
	}
	if err := repeatable(o, chance); err == nil {
		t.Error("nobody has noticed that two runs were different")
	}
}
