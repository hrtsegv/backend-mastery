// Package raftsim runs an implementation of Raft in virtual time and tries to break it:
// messages get lost, are repeated and overtake each other, servers crash in the middle of a
// write to the disk, stand still, or are cut off. After every step it checks what must
// always be true. A seed repeats a run exactly.
//
// It doesn't contain a Raft. You write a Node, and Suite tests it.
package raftsim

import "math/rand/v2"

// Node is one server: a state machine without goroutines, clocks, files or sockets. It is
// never called by two goroutines at the same time. It learns about the world through the
// methods below, and says in Output what should happen.
type Node interface {
	// Tick says that one unit of time has passed.
	Tick()
	// Step delivers a message from another server. It may be old, repeated, or meant for
	// an earlier life of this server.
	Step(from int, message []byte)
	// Propose asks the leader to append a command. It returns false if this server doesn't
	// believe that it leads. True isn't a promise: the command may still get lost.
	Propose(command []byte) bool
	// Read asks for an index. As soon as this server has applied it, a read with this ID is
	// linearizable. It returns false if this server can't do that. (Suite level "reads".)
	Read(id uint64) bool
	// Compact says that everything up to index is contained in this state, so the log may
	// be cut off there. (Suite level "snapshots". Before that, it may do nothing.)
	Compact(index uint64, state []byte)

	// Output is called after each of the calls above, and until it returns the zero value.
	Output() Output

	// Status is asked for directly after Output.
	Status() Status
	// Term returns the term of an entry in the log, on the disk or not, or 0 if there is
	// none. It is only used to check the rules.
	Term(index uint64) uint64
}

// Output is what the outside world has to do, in this order. A crash can happen at any
// point in between. The Node gets no other call until everything is done.
type Output struct {
	// 1. Disk. Checkpoint, if it isn't nil, atomically replaces everything that is on the
	// disk. Then Records are appended. After a crash, any number of them may be missing at
	// the end. What a record contains is up to you. This is the interface of P2.2's WAL.
	Checkpoint []byte
	Records    [][]byte
	// 2. Network, only when the disk has finished.
	Messages []Message
	// 3. The state machine. Restore replaces its state, then Committed is applied: every
	// index once per life of the server, without gaps, empty entries included.
	Restore   *Snapshot
	Committed []Entry
	// 4. Answers to Read.
	Reads []ReadIndex
}

type Message struct {
	To   int
	Data []byte
}

type Entry struct {
	Index, Term uint64
	Command     []byte // empty for the entries that Raft writes for itself
}

type Snapshot struct {
	Index, Term uint64
	State       []byte
}

type ReadIndex struct{ ID, Index uint64 }

type Status struct {
	Term   uint64
	Vote   int // for whom it has voted in this term. 0: nobody
	Leader bool
	Commit uint64
	First  uint64 // the first entry that is still in the log. 0 or 1: nothing was cut off
	Last   uint64
}

// Config is what a Node gets when its server starts, for the first time or again.
type Config struct {
	ID      int   // from 1
	Servers []int // all of them, this one included

	// Without a sign of life from a leader, wait for a random number of ticks between
	// ElectionTicks and twice as many.
	ElectionTicks  int
	HeartbeatTicks int

	// Rand is the only source of chance. With any other, a run can't be repeated.
	Rand *rand.Rand

	// Disk contains what has survived: the last checkpoint, if there is one, and the
	// records after it. It is empty at the first start.
	Disk [][]byte
}

// New creates the Node of a server that is starting.
type New func(Config) Node
