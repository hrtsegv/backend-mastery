// Package dbtest runs a store for metrics in virtual time on a disk that forgets, and tries to
// break it: the power fails in the middle of a write, a sync reports an error, samples arrive
// late, twice, or with another value, series are born by the hundred, and single bytes on the
// disk are wrong. A slow and simple model of the truth says what every answer should have been.
// A seed repeats a run exactly.
//
// It doesn't contain a store that you could use. You write a DB, and Suite tests it.
package dbtest

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Label is one name with its value.
type Label struct{ Name, Value string }

// Labels identify a series. They are sorted by name, every name occurs once, and no value is
// empty. The name of the metric is the label "__name__". Values may contain any character.
type Labels []Label

// Get returns the value of a label, or "" if there is none.
func (l Labels) Get(name string) string {
	for _, x := range l {
		if x.Name == name {
			return x.Value
		}
	}
	return ""
}

// String returns a text that no other series has.
func (l Labels) String() string {
	b := make([]byte, 0, 128)
	b = append(b, '{')
	for i, x := range l {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, x.Name...)
		b = append(b, '=')
		b = strconv.AppendQuote(b, x.Value)
	}
	return string(append(b, '}'))
}

// Point is one value at one time, in milliseconds since 1970.
type Point struct {
	T int64
	V float64
}

// Sample is a point of a series. (Labels, T) is its identity.
type Sample struct {
	Labels Labels
	Point
}

// Series is a part of an answer. The points are sorted by time, and each time occurs once.
type Series struct {
	Labels Labels
	Points []Point
}

// DB is one store on one machine.
type DB interface {
	// Append stores a batch. If the error is nil, everything that isn't refused is on the disk
	// and will be there after a power failure. If there is an error, the sender doesn't know
	// what has happened, and sends the same batch again.
	//
	// A sample that's already there with the same value is a success. The store must not
	// change batch or keep parts of it after it has returned.
	Append(batch []Sample) ([]Refusal, error)

	// Select returns all points with from <= T <= to of the series that match, sorted by
	// labels in the order of Compare. Series without a point are left out.
	Select(m []Matcher, from, to int64) ([]Series, error)

	// Query answers a question in the small language of the specification. (From level
	// "questions" on. Before that, it may do nothing.)
	Query(q Query) ([]Series, error)

	// Maintain does the work that's due: write a block, merge blocks, delete old ones. In
	// production, a goroutine calls it in a loop. The test decides when that happens.
	Maintain() error

	// Close ends the store. Afterwards, Open must work on the same disk.
	Close() error
}

// Reason says why a sample was refused. The first one that applies counts.
type Reason int

const (
	TooOld    Reason = iota + 1 // T < now - Late
	TooNew                      // T > now + Ahead
	Conflict                    // there is another value at this time. The first one stays
	OverLimit                   // a new series, and there are already MaxSeries of them
)

func (r Reason) String() string {
	return [...]string{"accepted", "too old", "too new", "conflict", "over the limit"}[r]
}

// Refusal names a sample by its position in the batch.
type Refusal struct {
	Index  int
	Reason Reason
}

// Matcher is a condition for a label. A label that a series doesn't have counts as "".
type Matcher struct {
	Name  string
	Op    string // = != =~ !~ (a regular expression has to match the whole value)
	Value string
}

// Query asks for the values of an expression at Start, Start+Step, ... up to End.
type Query struct {
	Expr       string
	Start, End int64
	Step       int64 // milliseconds
	MaxSamples int   // if more samples have to be read, return ErrTooMuch. 0: no limit
}

// ErrTooMuch says that a question would need more than MaxSamples.
var ErrTooMuch = errors.New("the query needs too many samples")

// Lookback says how old the last sample may be if somebody asks for the value at a moment.
const Lookback = 5 * time.Minute

// Config is what a store gets when it starts. Nothing in it is a constant: the test uses much
// smaller values than you do.
type Config struct {
	FS  FS
	Now func() int64 // the only clock, in milliseconds

	Block     time.Duration // what's written to one block: [n*Block, (n+1)*Block)
	MaxBlock  time.Duration // merged blocks aren't longer than this. A multiple of Block
	Late      time.Duration // samples may arrive this much too late
	Ahead     time.Duration // and be this much ahead of our clock
	Retention time.Duration // younger samples have to be there. After Maintain, those that
	// are older than Retention + MaxBlock have to be gone
	MaxSeries int // in memory. 0: no limit
}

// Open starts a store on a disk, for the first time or again.
type Open func(Config) (DB, error)

// Compare sorts labels: by the first name or value that differs. The shorter one comes first.
func Compare(a, b Labels) int {
	for i := range min(len(a), len(b)) {
		if c := strings.Compare(a[i].Name, b[i].Name); c != 0 {
			return c
		}
		if c := strings.Compare(a[i].Value, b[i].Value); c != 0 {
			return c
		}
	}
	return len(a) - len(b)
}
