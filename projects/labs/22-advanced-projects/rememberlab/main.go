// rememberlab asks what it costs to recognize a repetition. The first part compares what a broker
// can remember, and lets answers get lost and leaders die. The second part measures the memory.
package main

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"time"
)

// How a broker recognizes a batch that it has already.
type memory struct {
	name    string
	last    int  // batches per producer
	inLog   bool // the next leader finds it in the log
	inFiles bool // it survives when old files are deleted
	keptFor int  // it's kept for this number of batches of others after the last one. 0: for ever
}

type batch struct{ producer, number int }

func main() {
	repetitions()
	fmt.Println()
	bytesPerProducer()
}

// repetitions plays one partition with 50 producers. Each has up to five batches on their way. An
// answer in 50 gets lost, and the leader changes every 2,000 batches. A repetition may be sent at
// once, or much later, because the client was offline.
func repetitions() {
	const producers, batches, keep = 50, 400_000, 1000
	fmt.Printf("%d batches of %d producers. 1 answer in 50 gets lost, a new leader every 2,000 batches,\n", batches, producers)
	fmt.Printf("and old files are deleted after %d batches:\n", keep)
	fmt.Printf("%-52s %8s %12s\n", "the broker remembers", "twice", "of 100,000")
	for _, m := range []memory{
		{name: "nothing"},
		{name: "the last batch of each producer, in its memory", last: 1},
		{name: "the last five, in its memory", last: 5},
		{name: "the last five, and the next leader reads the log", last: 5, inLog: true},
		{name: "... and a file begins with what was known before", last: 5, inLog: true, inFiles: true},
		{name: "... but only for as long as 500 batches of others", last: 5, inLog: true, inFiles: true, keptFor: 500},
	} {
		r := rand.New(rand.NewPCG(5, 5))
		known := map[int][]int{}    // producer → its last batches
		touched := map[int]int{}    // producer → position of its last batch
		written := map[batch]bool{} // the truth
		type later struct {
			at int
			b  batch
		}
		var open []later
		next := make([]int, producers)
		twice, end := 0, 0
		var log []batch
		write := func(b batch) {
			if slices.Contains(known[b.producer], b.number) && (m.keptFor == 0 || end-touched[b.producer] <= m.keptFor) {
				return // a repetition
			}
			if written[b] {
				twice++
			}
			written[b] = true
			log = append(log, b)
			end++
			touched[b.producer] = end
			if m.last > 0 {
				k := append(known[b.producer], b.number)
				known[b.producer] = k[max(0, len(k)-m.last):]
			}
		}
		for i := 1; i <= batches; i++ {
			if i%2000 == 0 { // a new leader
				if !m.inLog {
					clear(known)
				} else if !m.inFiles {
					clear(known)
					for _, b := range log[max(0, len(log)-keep):] {
						k := append(known[b.producer], b.number)
						known[b.producer] = k[max(0, len(k)-m.last):]
					}
				}
			}
			p := r.IntN(producers)
			if slices.ContainsFunc(open, func(l later) bool { return l.b.producer == p && next[p]-l.b.number >= 5 }) {
				continue // five are on their way, so this producer has to wait
			}
			b := batch{p, next[p]}
			next[p]++
			write(b)
			if r.IntN(50) == 0 { // the answer gets lost
				wait := 1 + r.IntN(200)
				if r.IntN(20) == 0 {
					wait = 1 + r.IntN(4000)
				}
				open = append(open, later{i + wait, b})
			}
			open = slices.DeleteFunc(open, func(l later) bool {
				if l.at > i {
					return false
				}
				write(l.b)
				return true
			})
		}
		fmt.Printf("%-52s %8d %12.1f\n", m.name, twice, 100_000*float64(twice)/float64(len(written)))
	}
}

// producerState is what a broker has to keep per producer and partition.
type producerState struct {
	last    [5]sent
	n       int
	epoch   int16
	touched int64
}

type sent struct {
	first  int64
	count  int32
	offset int64
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func bytesPerProducer() {
	const n = 1_000_000
	before := heap()
	known := map[int64]*producerState{}
	for i := range int64(n) {
		s := &producerState{n: 1, touched: i}
		s.last[0] = sent{0, 1, i}
		known[rand.Int64()] = s
	}
	each := float64(heap()-before) / n
	begin := time.Now()
	runtime.GC()
	gc := time.Since(begin)
	fmt.Printf("%d producers with one batch each: %.0f bytes per producer. One garbage collection: %.0f ms\n", len(known), each, float64(gc.Microseconds())/1000)
	runtime.KeepAlive(known)
	for _, x := range []struct {
		name    string
		perHour float64
		hours   float64
	}{
		{"50,000 new producers per hour, kept for a day", 50_000, 24},
		{"4.2 million more per hour, after one hour", 4_250_000, 1},
		{"4.2 million more per hour, after a day", 4_250_000, 24},
	} {
		fmt.Printf("%-48s %6.2f GB\n", x.name, x.perHour*x.hours*each/1e9)
	}
}
