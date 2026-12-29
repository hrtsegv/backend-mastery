// Package sluicesim runs a cluster of brokers in virtual time and tries to break it. Programs die
// and machines lose power in the middle of a write, brokers stand still, networks are cut in one
// direction, one machine never comes back. Meanwhile, producers write, groups read, and every
// answer is compared with everything that anybody has been told before.
//
// It doesn't contain a broker. You write one, and Suite tests it. A seed repeats a run exactly.
package sluicesim

import (
	"errors"
	"fmt"
	"math/rand/v2"
)

// Broker is one server: a state machine without goroutines, clocks or sockets. It's never called
// by two goroutines at the same time. The only thing that it touches is its disk. The same calls
// must always lead to the same output, so be careful with the order in which Go walks through a map.
type Broker interface {
	// Tick says that 10 ms have passed. If the broker was standing still, it isn't told.
	Tick()
	// Step delivers bytes from another broker. They may be late, repeated or overtaken by others,
	// and they may be meant for an earlier life of this broker.
	Step(from int, message []byte)
	// Ask is a question from a client. The answer comes in a later Output, or never.
	Ask(id uint64, q Question)
	// Output is called after one or more of the calls above. What it returns leaves the server:
	// whatever it promises has to be true already. This is the place for Sync, because all calls
	// that came while the disk was busy then share one.
	Output() Output
}

type Output struct {
	Messages []Message
	Answers  []Answer
	// Stop says that this broker can't go on, for example because of its disk. Everything else in
	// this Output is ignored, the machine is rebooted, and New is called again.
	Stop error
}

type Message struct {
	To   int
	Data []byte
}

// Answer belongs to the question with this ID. Reply is empty if there's an Err.
type Answer struct {
	ID    uint64
	Reply Reply
	Err   error // Moved, OutOfRange, or one of the errors below
}

// Question is one of Produce, Fetch, Join, Leave, Commit, Position and Describe.
type Question interface{ question() }

// Reply is one of Appended, Fetched, Joined, Done, Positioned and Described.
type Reply interface{ reply() }

// Produce appends records to a partition. The answer is Appended, when they're on the disks of
// all brokers that are in sync, and of at least Config.MinInSync.
type Produce struct {
	Partition int
	// Producer is a number that this producer has chosen for itself. 0: don't look for repetitions.
	Producer uint64
	// First is the number of the first record. A producer counts from 0, for each partition. It may
	// have five batches on their way, and it repeats a batch with exactly the same records.
	First   uint64
	Records [][]byte
}

type Appended struct{ Offset int64 } // of the first record

// Fetch reads. If nothing is there yet, the broker waits for this number of ticks before it says so.
type Fetch struct {
	Partition int
	Offset    int64
	Max       int // records
	Wait      int // ticks
}

type Fetched struct {
	Records [][]byte // with the offsets Fetch.Offset, Fetch.Offset+1, and so on
	High    int64    // the high watermark: everything before it is final
}

// Join makes somebody a member of a group. It's also the sign of life: a member repeats it all the
// time, and if it's silent for Config.SessionTicks, it's a member no more.
type Join struct{ Group, Member string }

type Joined struct {
	Generation int // rises with every change of the members
	Partitions []int
}

type Leave struct{ Group, Member string } // Done

// Commit moves the bookmark of a group: everything before Offset has been handled. The answer is
// Done, or ErrStale if there's a newer generation.
type Commit struct {
	Group, Member string
	Generation    int
	Partition     int
	Offset        int64
}

type Done struct{}

// Position asks for the bookmark.
type Position struct {
	Group     string
	Partition int
}

type Positioned struct{ Offset int64 } // -1: there is none

// Describe asks what this broker knows about the cluster. Every broker answers.
type Describe struct{}

type Described struct {
	Version    uint64 // the same version always means the same content
	Partitions []Partition
}

type Partition struct {
	Leader int // 0: nobody
	Epoch  int // rises whenever somebody else leads, or the same one again
	Copies []int
	InSync []int
}

func (Produce) question()  {}
func (Fetch) question()    {}
func (Join) question()     {}
func (Leave) question()    {}
func (Commit) question()   {}
func (Position) question() {}
func (Describe) question() {}

func (Appended) reply()   {}
func (Fetched) reply()    {}
func (Joined) reply()     {}
func (Done) reply()       {}
func (Positioned) reply() {}
func (Described) reply()  {}

// Moved says that another broker is responsible, and that nothing has been done.
type Moved struct{ To int } // 0: I don't know who

func (e Moved) Error() string { return fmt.Sprintf("ask broker %d", e.To) }

// OutOfRange says that this offset isn't in the log any more: it's before First. For an offset after
// the end there's no error, because the broker that you ask may be the one that's behind.
type OutOfRange struct{ First, High int64 }

func (e OutOfRange) Error() string {
	return fmt.Sprintf("the log begins at %d, and it's final up to %d", e.First, e.High)
}

var (
	// ErrMaybe says that nobody knows whether this was written.
	ErrMaybe = errors.New("it may have been written, or not")
	// ErrGap says that a batch before this one is missing. Nothing was written.
	ErrGap = errors.New("a batch before this one is missing")
	// ErrStale is for a member who doesn't know yet that the group has changed.
	ErrStale = errors.New("there is a newer generation")
)

// Config is what a broker gets when its server starts, for the first time or again.
type Config struct {
	ID      int   // from 1
	Brokers []int // all of them, this one included. They never change
	Disk    FS    // what has survived
	Rand    *rand.Rand

	Partitions int // of one topic. Its name doesn't matter here
	Copies     int // of each partition
	MinInSync  int // a confirmed record is on at least this number of disks

	SegmentBytes int64 // a file isn't much longer than this
	KeepBytes    int64 // so many bytes of records are kept at least, per partition. 0: all

	SessionTicks  int // who is silent for so long is considered dead: brokers and members
	LagTicks      int // a copy that's behind for so long isn't in sync any more
	KeepProducers int // ticks for which a producer is remembered after its last batch

	Log func(format string, args ...any) // writes into the trace of this run
}

// New creates the broker of a server that is starting.
type New func(Config) (Broker, error)
