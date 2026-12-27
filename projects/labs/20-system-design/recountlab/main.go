// Command recountlab counts the same clicks at four moments and in three ways. Then it measures how
// long one machine needs to count them all again from the beginning.
//
//	go run ./20-system-design/recountlab    # 20 s, 2 GB of memory
package main

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	clicks    = 10_000_000 // real ones, within three days
	customers = 1000
	days      = 3
	hour      = 3600
	day       = 24 * hour
)

type event struct {
	id       uint64 // made when the click happens. A repeated message has the same one
	person   uint32
	at, seen int32 // seconds: when it happened, and when it arrived here
	customer uint16
	bot      bool // nobody knows this before the next morning
}

// Kinds of customers. The last three are 10%, 10% and 1% of all.
const (
	ordinary = iota
	app      // its users are often offline, so a quarter of their clicks arrives hours later
	region   // was in the region where all messages were repeated on day 2, from 12:00 to 12:40
	attacked // half of its clicks come from programs
)

func kind(customer uint16) int {
	switch {
	case customer%100 == 17:
		return attacked
	case customer%10 == 3:
		return app
	case customer%10 == 5:
		return region
	}
	return ordinary
}

func generate() []event {
	r := rand.New(rand.NewPCG(20, 13))
	out := make([]event, 0, clicks*11/10)
	for range clicks {
		e := event{
			id: r.Uint64(), person: uint32(r.IntN(3_000_000)), at: int32(r.IntN(days * day)),
			customer: uint16(math.Pow(customers, r.Float64())) - 1,
		}
		e.seen = e.at + int32(r.ExpFloat64()*2)
		k := kind(e.customer)
		if k == app && r.IntN(4) == 0 {
			e.seen = e.at + int32(r.ExpFloat64()*10*hour)
		}
		if share := map[bool]float64{true: 0.5, false: 0.02}[k == attacked]; r.Float64() < share {
			e.bot = true
		}
		out = append(out, e)
		// A sender that gets no answer sends the same message again.
		repeated := 0.01
		if k == region && e.at >= day+12*hour && e.at < day+12*hour+40*60 {
			repeated = 0.8
		}
		if r.Float64() < repeated {
			again := e
			again.seen += 1 + int32(r.ExpFloat64()*30)
			out = append(out, again)
		}
		// Some people click twice, because the page is slow.
		if r.IntN(30) == 0 {
			twice := e
			twice.id, twice.at = r.Uint64(), e.at+1+int32(r.IntN(3))
			twice.seen += twice.at - e.at
			out = append(out, twice)
		}
	}
	return out
}

// ---- the rule: what is a click?

// rule is one definition. Every number in this program comes from this function, no matter whether
// it's counted right now or a year later.
type rule struct {
	until      int32 // use only what has arrived by then
	twiceIsOne bool  // the new definition: the same person within ten seconds counts once
}

type counts [customers][days * 24]int32 // by customer and hour of the click

// known says whether an event counts, as far as somebody can know at that moment. The list of
// programs for one day is ready at six o'clock on the next morning.
func (u rule) known(e *event) bool {
	if e.seen > u.until || e.at >= days*day {
		return false
	}
	return !(e.bot && u.until >= (e.at/day+1)*day+6*hour)
}

// count sorts the events of one part, so that everything that belongs together lies together.
func (u rule) count(part []event, into *counts) {
	slices.SortFunc(part, func(a, b event) int {
		return cmp.Or(cmp.Compare(a.person, b.person), cmp.Compare(a.customer, b.customer), cmp.Compare(a.at, b.at), cmp.Compare(a.id, b.id))
	})
	var last event
	for i := range part {
		e := &part[i]
		if !u.known(e) {
			continue
		}
		same := i > 0 && e.id == last.id
		if u.twiceIsOne && e.person == last.person && e.customer == last.customer && e.at-last.at < 10 {
			same = true
		}
		if !same {
			into[e.customer][e.at/hour]++
		}
		last = *e
	}
}

// recount divides the events by person, so that each processor can work alone.
func recount(events []event, u rule) *counts {
	n := runtime.NumCPU()
	parts := split(events, n)
	results := make([]counts, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { u.count(parts[i], &results[i]) })
	}
	wg.Wait()
	for _, r := range results[1:] {
		for c := range r {
			for h := range r[c] {
				results[0][c][h] += r[c][h]
			}
		}
	}
	return &results[0]
}

func split(events []event, n int) [][]event {
	pieces := make([][][]event, n) // by reader and part
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			mine := events[len(events)*i/n : len(events)*(i+1)/n]
			pieces[i] = make([][]event, n)
			for _, e := range mine {
				p := (e.person*2654435761>>8 + uint32(e.customer)) % uint32(n)
				pieces[i][p] = append(pieces[i][p], e)
			}
		})
	}
	wg.Wait()
	parts := make([][]event, n)
	for p := range n {
		wg.Go(func() {
			for i := range n {
				parts[p] = append(parts[p], pieces[i][p]...)
			}
		})
	}
	wg.Wait()
	return parts
}

func main() {
	events := generate()
	fmt.Printf("%s messages about %s clicks of %s customers in three days\n", group(len(events)), group(clicks), group(customers))

	oneHour(events)
	final := recount(events, rule{until: math.MaxInt32})
	ways(events, final)
	memoryOfNumbers()
	again(events)
}

// ---- 1. one hour, seen at four moments

func oneHour(events []event) {
	const h = 24 + 12 // day 2, 12:00 to 13:00
	end := int32((h + 1) * hour)
	fmt.Println("\n1. The clicks between 12:00 and 13:00 on day 2, counted correctly at four moments")
	fmt.Printf("   %-34s %10s %10s %10s %10s\n", "", "13:01", "14:00", "next day", "3 days")
	var at []*counts
	for _, later := range []int32{60, hour, day, 3 * day} {
		at = append(at, recount(events, rule{until: end + later}))
	}
	row := func(name string, pick func(c uint16) bool) {
		fmt.Printf("   %-34s", name)
		for _, a := range at {
			n := int32(0)
			for c := range a {
				if pick(uint16(c)) {
					n += a[c][h]
				}
			}
			fmt.Printf(" %10s", group(int(n)))
		}
		fmt.Println()
	}
	row("all customers together", func(uint16) bool { return true })
	row("an ordinary one (number 8)", func(c uint16) bool { return c == 8 })
	row("one with an app (number 3)", func(c uint16) bool { return c == 3 })
	row("one that programs visit (number 17)", func(c uint16) bool { return c == 17 })
}

// ---- 2. three ways to count

func ways(events []event, final *counts) {
	const closed = 2     // hours after its beginning, an hour is finished for the stream
	arrived := &counts{} // plus one for each message, in the hour in which it arrives
	for i := range events {
		if h := events[i].seen / hour; h < days*24 {
			arrived[events[i].customer][h]++
		}
	}
	// A stream: it recognizes repeated messages, and an hour is closed one hour after its end.
	stream := &counts{}
	seen := make(map[uint64]struct{}, len(events))
	for i := range events {
		e := &events[i]
		if e.at >= days*day || e.seen >= (e.at/hour+closed)*hour {
			continue
		}
		if _, ok := seen[e.id]; !ok {
			seen[e.id] = struct{}{}
			stream[e.customer][e.at/hour]++
		}
	}
	fmt.Println("\n2. All three days, compared with the final number")
	fmt.Printf("   %-40s %10s %16s %18s %22s\n", "", "together", "worst customer", "worst hour of one", "more than 5% wrong")
	for _, w := range []struct {
		name string
		n    *counts
	}{{"plus one for each message", arrived}, {"a careful stream, closed after an hour", stream}, {"counted again after 3 days", final}} {
		sum, right, worst, worstHour, bad := 0.0, 0.0, 0.0, 0.0, 0
		for c := range w.n {
			mine, correct := 0.0, 0.0
			for h := range w.n[c] {
				a, b := float64(w.n[c][h]), float64(final[c][h])
				mine += a
				correct += b
				if b >= 100 && math.Abs(a-b)/b > math.Abs(worstHour) {
					worstHour = (a - b) / b
				}
			}
			sum += mine
			right += correct
			off := (mine - correct) / correct
			if math.Abs(off) > math.Abs(worst) {
				worst = off
			}
			if math.Abs(off) > 0.05 {
				bad++
			}
		}
		fmt.Printf("   %-40s %+9.1f%% %+15.1f%% %+17.1f%% %12d customers\n", w.name, 100*(sum-right)/right, 100*worst, 100*worstHour, bad)
	}
	newer := recount(events, rule{until: math.MaxInt32, twiceIsOne: true})
	a, b := 0, 0
	for c := range final {
		for h := range final[c] {
			a += int(final[c][h])
			b += int(newer[c][h])
		}
	}
	fmt.Printf("   With another definition (a double click counts once), the final number is %.1f%%.\n", 100*float64(b-a)/float64(a))
}

// ---- 3. how to recognize a repeated message

func memoryOfNumbers() {
	const n = 10_000_000
	r := rand.New(rand.NewPCG(3, 3))
	used := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	fmt.Println("\n3. Remember the numbers of 100 million messages, one day")
	before := used()
	exact := make(map[uint64]struct{})
	for range n {
		exact[r.Uint64()] = struct{}{}
	}
	each := float64(used()-before) / n
	runtime.KeepAlive(exact)
	exact = nil
	fmt.Printf("   %-44s %6.0f MB, no mistakes\n", "all of them in a map", each*100e6/1e6)
	fmt.Printf("   %-44s %6.0f MB, no mistakes, but blind for older ones\n", "only the last 10 minutes in a map", each*100e6/144/1e6)

	// A Bloom filter with 10 bits per number: "certainly new" or "perhaps known".
	const size = n * 10
	bits := make([]uint64, size/64+1)
	wrong := 0
	for range n {
		h, step := r.Uint64(), r.Uint64()|1
		known := true
		for i := range uint64(7) {
			b := (h + i*step) % size
			known = known && bits[b/64]&(1<<(b%64)) != 0
			bits[b/64] |= 1 << (b % 64)
		}
		if known {
			wrong++
		}
	}
	fmt.Printf("   %-44s %6.0f MB, and %.2f%% of the real clicks are thrown away\n", "a Bloom filter with 10 bits for each", 100e6*10/8/1e6, 100*float64(wrong)/n)
}

// ---- 4. everything again

func again(events []event) {
	// The archive: columns, compressed, in files of 500,000 messages, as they arrived.
	slices.SortFunc(events, func(a, b event) int { return cmp.Compare(a.seen, b.seen) })
	const per = 500_000
	var files [][]byte
	enc, err := zstd.NewWriter(nil)
	check(err)
	total := 0
	for from := 0; from < len(events); from += per {
		var ids, persons, times, rest []byte
		last := int32(0)
		for _, e := range events[from:min(from+per, len(events))] {
			ids = binary.LittleEndian.AppendUint64(ids, e.id)
			persons = binary.LittleEndian.AppendUint32(persons, e.person)
			times = binary.AppendUvarint(times, uint64(e.seen-last))
			times = binary.AppendUvarint(times, uint64(e.seen-e.at))
			last = e.seen
			c := e.customer << 1
			if e.bot {
				c |= 1
			}
			rest = binary.LittleEndian.AppendUint16(rest, c)
		}
		var f []byte
		for _, col := range [][]byte{ids, persons, times, rest} {
			packed := enc.EncodeAll(col, nil)
			f = binary.LittleEndian.AppendUint32(f, uint32(len(packed)))
			f = append(f, packed...)
		}
		files = append(files, f)
		total += len(f)
	}
	bytesEach := float64(total) / float64(len(events))

	best := time.Hour
	var result *counts
	for range 3 {
		start := time.Now()
		all := make([][]event, len(files))
		var wg sync.WaitGroup
		next := make(chan int, len(files))
		for i := range files {
			next <- i
		}
		close(next)
		for range runtime.NumCPU() {
			wg.Go(func() {
				dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
				check(err)
				defer dec.Close()
				for i := range next {
					all[i] = open(files[i], dec)
				}
			})
		}
		wg.Wait()
		result = recount(slices.Concat(all...), rule{until: math.MaxInt32, twiceIsOne: true})
		best = min(best, time.Since(start))
	}
	runtime.KeepAlive(result)
	perSec := float64(len(events)) / best.Seconds()
	const month = 3e9
	read := month * bytesEach / 1e9
	fmt.Printf("\n4. The archive needs %.1f bytes per message. This machine counts %.0f million messages per second again, with the new rule.\n", bytesEach, perSec/1e6)
	fmt.Printf("   %-26s %10s %14s %14s %18s\n", "", "archive", "$ per month", "counting", "reading at 1 GB/s")
	for _, p := range []struct {
		name   string
		months float64
	}{{"a month, 3 billion", 1}, {"a year, 36 billion", 12}, {"a year, 100 times as many", 1200}} {
		fmt.Printf("   %-26s %7.0f GB %14s %14s %18s\n", p.name, read*p.months, group(int(read*p.months*0.023+0.5)),
			long(month*p.months/perSec), long(read*p.months))
	}
}

func open(f []byte, dec *zstd.Decoder) []event {
	var cols [4][]byte
	for i := range cols {
		n := binary.LittleEndian.Uint32(f)
		col, err := dec.DecodeAll(f[4:4+n], nil)
		check(err)
		cols[i], f = col, f[4+n:]
	}
	out := make([]event, len(cols[0])/8)
	last, times := int32(0), cols[2]
	for i := range out {
		e := &out[i]
		e.id = binary.LittleEndian.Uint64(cols[0][8*i:])
		e.person = binary.LittleEndian.Uint32(cols[1][4*i:])
		d, n := binary.Uvarint(times)
		late, m := binary.Uvarint(times[n:])
		times = times[n+m:]
		last += int32(d)
		e.seen, e.at = last, last-int32(late)
		c := binary.LittleEndian.Uint16(cols[3][2*i:])
		e.customer, e.bot = c>>1, c&1 == 1
	}
	return out
}

func long(seconds float64) string {
	switch {
	case seconds < 120:
		return fmt.Sprintf("%.0f s", seconds)
	case seconds < 2*hour:
		return fmt.Sprintf("%.0f min", seconds/60)
	}
	return fmt.Sprintf("%.0f h", seconds/hour)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
