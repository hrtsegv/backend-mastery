// Command cutlab tries every order in which a store can move samples from memory to a block, with
// a power failure after every step and a reader between all of them. Then it asks how many samples
// belong into one compressed piece.
//
//	go run ./22-advanced-projects/cutlab    # 15 s
package main

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"backend-mastery/labs/22-advanced-projects/internal/gorilla"
)

func main() {
	orders()
	pieces()
}

// ---- 1. every order

// The steps of moving two hours of samples from the memory and the log into a block.
const (
	write    = iota // the block's content, into a file with a temporary name
	syncFile        // now the content is safe
	rename          // the temporary name becomes the right one
	syncDir         // now the names are safe
	readable        // questions look into the block
	forget          // the samples leave the memory
	cutLog          // the old log file is deleted
	steps
)

var names = [steps]string{"write the block", "sync its content", "rename it", "sync the directory", "let readers see it", "forget the memory", "delete the log"}

// reader says what somebody who asks between two steps sees: a sample never, once, or twice.
func reader(done func(int) bool) int {
	n := 0
	if !done(forget) {
		n++
	}
	if done(readable) {
		n++
	}
	return n
}

// outcomes returns what can be found after a power failure: is the block there, complete, and is the
// log there? What wasn't synced may have survived, or not, each thing for itself.
func outcomes(order []int, after int) (lost, broken, twice bool) {
	at := func(step int) int { return slices.Index(order[:after], step) } // -1: not done
	possible := func(done, safe bool) []bool {
		switch {
		case !done:
			return []bool{false}
		case safe:
			return []bool{true}
		}
		return []bool{false, true}
	}
	// The content is safe if the sync came after the writing. A name is safe if the sync of the
	// directory came after the renaming, and the same holds for a deletion.
	content := possible(at(write) >= 0, at(write) >= 0 && at(syncFile) > at(write))
	name := possible(at(rename) >= 0 && at(write) >= 0, at(rename) >= 0 && at(syncDir) > at(rename))
	gone := possible(at(cutLog) >= 0, at(cutLog) >= 0 && at(syncDir) > at(cutLog))
	for _, c := range content {
		for _, n := range name {
			for _, g := range gone {
				switch {
				case n && !c:
					broken = true // there's a file with the right name and the wrong content
				case !n && g:
					lost = true
				case n && !g:
					twice = true // the log brings the samples back into the memory
				}
			}
		}
	}
	return lost, broken, twice
}

func orders() {
	var all [][]int
	var permute func(done []int)
	permute = func(done []int) {
		if len(done) == steps {
			all = append(all, slices.Clone(done))
			return
		}
		for s := range steps {
			if !slices.Contains(done, s) {
				permute(append(done, s))
			}
		}
	}
	permute(nil)

	// A step that needs something that doesn't exist yet isn't an order, but nonsense.
	possible := slices.DeleteFunc(all, func(o []int) bool {
		return slices.Index(o, write) > slices.Index(o, rename) || slices.Index(o, write) > slices.Index(o, readable) || slices.Index(o, write) > slices.Index(o, syncFile)
	})
	type verdict struct{ lost, broken, twice, gap, double bool }
	judge := func(o []int) (v verdict) {
		for after := range steps + 1 {
			lost, broken, twice := outcomes(o, after)
			v.lost, v.broken, v.twice = v.lost || lost, v.broken || broken, v.twice || twice
			n := reader(func(s int) bool { return slices.Contains(o[:after], s) })
			v.gap, v.double = v.gap || n == 0, v.double || n == 2
		}
		return v
	}
	count := func(ok func(verdict) bool) (n int, good [][]int) {
		for _, o := range possible {
			if ok(judge(o)) {
				good = append(good, o)
			}
		}
		return len(good), good
	}
	fmt.Printf("1. %d orders of %d steps, a power failure after each step, and a reader in between\n", len(possible), steps)
	line := func(name string, ok func(verdict) bool) [][]int {
		n, good := count(ok)
		fmt.Printf("   %-66s %5d\n", name, n)
		return good
	}
	line("samples can be lost after a power failure", func(v verdict) bool { return v.lost })
	line("there can be a block with the wrong content", func(v verdict) bool { return v.broken })
	line("a reader can find a gap", func(v verdict) bool { return v.gap })
	line("a reader can see samples twice", func(v verdict) bool { return v.double })
	line("a restart can bring samples back that are in the block too", func(v verdict) bool { return v.twice })
	line("none of these five", func(v verdict) bool { return v == verdict{} })
	good := line("no loss, no wrong block, no gap (so twice must be harmless)", func(v verdict) bool { return !v.lost && !v.broken && !v.gap })
	fmt.Println("   What all of the good ones have in common:")
	for a := range steps {
		for b := range steps {
			if a == b || a == write && (b == rename || b == syncFile || b == readable) {
				continue
			}
			always := !slices.ContainsFunc(good, func(o []int) bool { return slices.Index(o, a) > slices.Index(o, b) })
			direct := always && !slices.ContainsFunc([]int{0, 1, 2, 3, 4, 5, 6}, func(c int) bool { // not already implied
				return c != a && c != b &&
					!slices.ContainsFunc(good, func(o []int) bool {
						return slices.Index(o, a) > slices.Index(o, c) || slices.Index(o, c) > slices.Index(o, b)
					})
			})
			if direct {
				fmt.Printf("     %-20s before  %s\n", names[a], names[b])
			}
		}
	}
	// The most tempting mistakes: what does one exchange do?
	usual := []int{write, syncFile, rename, syncDir, readable, forget, cutLog}
	fmt.Println("   One good order, and what happens if two neighbours change places:")
	fmt.Printf("     %s\n", text(usual))
	for i := range steps - 1 {
		o := slices.Clone(usual)
		o[i], o[i+1] = o[i+1], o[i]
		if !slices.ContainsFunc(possible, func(p []int) bool { return slices.Equal(p, o) }) {
			continue
		}
		v := judge(o)
		var bad []string
		for _, x := range []struct {
			is   bool
			name string
		}{{v.lost, "LOSS"}, {v.broken, "wrong block"}, {v.gap, "gap for readers"}} {
			if x.is {
				bad = append(bad, x.name)
			}
		}
		if bad == nil {
			bad = []string{"nothing"}
		}
		fmt.Printf("     %-20s before  %-20s %s\n", names[o[i]], names[o[i+1]], strings.Join(bad, ", "))
	}
}

func text(o []int) string {
	var s []string
	for _, x := range o {
		s = append(s, names[x])
	}
	return strings.Join(s, ", ")
}

// ---- 2. how large is a piece?

func pieces() {
	const (
		series  = 1000
		samples = 5760 // a day, every 15 seconds
	)
	r := rand.New(rand.NewPCG(22, 4))
	type point struct {
		t int64
		v float64
	}
	data := make([][]point, series)
	for i := range data {
		t, v := int64(1_790_000_000_000), float64(r.IntN(1_000_000))
		for range samples {
			switch {
			case i < 500: // half of them stand still nearly all the time
				if r.IntN(500) == 0 {
					v++
				}
			case i < 850: // counters
				v += float64(r.IntN(100))
			default: // measurements with one digit after the point
				v = float64(400+r.IntN(200)) / 10
			}
			data[i] = append(data[i], point{t + r.Int64N(5) - 2, v})
			t += 15_000
		}
	}
	fmt.Printf("\n2. A day of %d series: half of them stand still, a third are counters, the rest are measurements\n", series)
	fmt.Printf("   %9s %12s %16s %18s %18s\n", "samples", "bytes per", "with the entry", "one value: read", "a day: read")
	fmt.Printf("   %9s %12s %16s %18s %18s\n", "per piece", "sample", "in the index", "and unpack", "and unpack")
	type piece struct {
		first, last int64
		n           int
		b           []byte
	}
	type way struct {
		size, bytes, count int
		all                [][]piece
		one, day           time.Duration
	}
	var ways []*way
	for _, size := range []int{15, 60, 120, 240, 960, 5760} {
		w := &way{size: size, all: make([][]piece, series), one: time.Hour, day: time.Hour}
		for i, d := range data {
			for part := range slices.Chunk(d, size) {
				var c gorilla.Chunk
				for _, p := range part {
					c.Add(p.t, p.v)
				}
				w.all[i] = append(w.all[i], piece{part[0].t, part[len(part)-1].t, len(part), c.Bytes()})
				w.bytes += len(c.Bytes())
				w.count++
			}
		}
		ways = append(ways, w)
	}
	at := make([]int64, series)
	for i := range at {
		at[i] = data[i][r.IntN(samples)].t
	}
	found := 0
	one := func(w *way) {
		for i, pieces := range w.all {
			k, _ := slices.BinarySearchFunc(pieces, at[i], func(p piece, t int64) int { return int(p.last - t) })
			rd := gorilla.Read(pieces[k].b, pieces[k].n)
			for t, _, ok := rd.Next(); ok && t <= at[i]; t, _, ok = rd.Next() {
				if t == at[i] {
					found++
				}
			}
		}
	}
	day := func(w *way) {
		for _, pieces := range w.all {
			for _, p := range pieces {
				rd := gorilla.Read(p.b, p.n)
				for _, _, ok := rd.Next(); ok; _, _, ok = rd.Next() {
					found++
				}
			}
		}
	}
	warm()
	const rounds = 5
	for range rounds { // all sizes take turns, so that a slow second hits all of them
		for _, w := range ways {
			start := time.Now()
			one(w)
			w.one = min(w.one, time.Since(start))
			start = time.Now()
			day(w)
			w.day = min(w.day, time.Since(start))
		}
	}
	if found != rounds*len(ways)*(series+series*samples) {
		panic(fmt.Sprint("not every sample was found: ", found))
	}
	const entry = 16 // from, until, position, length: 4 bytes each
	for _, w := range ways {
		fmt.Printf("   %9d %12.2f %16.2f %15.1f µs %15.0f µs\n", w.size, float64(w.bytes)/series/samples,
			float64(w.bytes+entry*w.count)/series/samples, float64(w.one.Nanoseconds())/1000/series, float64(w.day.Nanoseconds())/1000/series)
	}
}

// warm runs all processors until the clock has settled: on battery, a laptop may need seconds
// before it's as fast as it will be.
func warm() {
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			x := uint32(1)
			for start := time.Now(); time.Since(start) < 8*time.Second; {
				for range 1_000_000 {
					x ^= x << 13
					x ^= x >> 17
				}
			}
			runtime.KeepAlive(x)
		})
	}
	wg.Wait()
}
