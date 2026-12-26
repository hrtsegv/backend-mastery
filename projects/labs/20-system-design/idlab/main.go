// Command idlab makes 1.2 million IDs in eight ways while something goes wrong, and counts how
// many of them exist twice. Everything runs in simulated time.
//
//	go run ./20-system-design/idlab    # 6 s
package main

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
)

const (
	machines = 40
	seconds  = 30
	perMs    = 1.0 // IDs per machine and millisecond, on average
	eventAt  = 15_000.0
)

type id struct{ hi, lo uint64 }

// request is somebody who wants an ID. Times are in milliseconds.
type request struct {
	at      float64
	machine int
}

// ---- what can go wrong

type event int

const (
	nothing event = iota
	clockBack
	sameNumber
	restart
	burst
	clone
	failover
	nEvents
)

var eventNames = [nEvents]string{"nothing", "clock", "same", "restart", "10,000", "machine", "database"}
var eventNames2 = [nEvents]string{"happens", "-2 s", "number", "+ clock", "at once", "copied", "fails over"}

// The machines whose turn it is. The copy of number 8 gets the index 40.
const (
	backMachine, twinOf5, restarted, bursting, copied, theCopy = 3, 5, 6, 7, 8, machines
)

// clock returns what machine m believes; all clocks differ by up to 3 ms.
func clock(e event, m int, at float64) float64 {
	if m == theCopy {
		m = copied
	}
	c := at + float64(m%7-3)
	if at >= eventAt && (e == clockBack && m == backMachine || e == restart && m == restarted) {
		c -= 2000
	}
	return c + 1.7e12 // some day
}

// ---- eight ways to make an ID

type source interface {
	// next returns the ID, and how long the caller had to wait for it (ms).
	next(r request, now float64, rng *rand.Rand) (id, float64)
	happens(e event, at float64) // the event, at its moment
}

// counter asks the database for each ID, or for a block of them.
type counter struct {
	block   uint64
	value   uint64
	recent  []struct{ at, value float64 } // to know what the replica had
	current [machines + 1]struct{ next, end uint64 }
}

func (c *counter) next(r request, _ float64, _ *rand.Rand) (id, float64) {
	b := &c.current[r.machine]
	if b.next == b.end {
		b.next, b.end = c.value, c.value+c.block
		c.value += c.block
		c.recent = append(c.recent, struct{ at, value float64 }{r.at, float64(c.value)})
	}
	b.next++
	return id{lo: b.next}, 0
}

func (c *counter) happens(e event, at float64) {
	switch e {
	case restart:
		c.current[restarted].next = c.current[restarted].end // the rest of the block is lost
	case clone:
		c.current[theCopy] = c.current[copied]
	case failover: // the replica is 100 ms behind
		for _, x := range slices.Backward(c.recent) {
			if x.at < at-100 {
				c.value = uint64(x.value)
				return
			}
		}
	}
}

// snowflake: 41 bits of time, 10 bits for the machine, 12 bits of counter.
type snowflake struct {
	careful, leased bool
	last            [machines + 1]float64
	seq             [machines + 1]uint64
	number          [machines + 1]uint64
	leases          uint64
}

func newSnowflake(careful, leased bool) *snowflake {
	s := &snowflake{careful: careful, leased: leased}
	for m := range machines {
		s.number[m] = uint64(m)
	}
	s.leases = machines
	return s
}

func (s *snowflake) next(r request, now float64, _ *rand.Rand) (id, float64) {
	m, ms, waited := r.machine, math.Floor(now), 0.0
	if s.careful && ms < s.last[m] {
		waited, ms = s.last[m]-now, s.last[m] // stand still until the clock has caught up
	}
	if ms == s.last[m] {
		s.seq[m]++
		if s.seq[m] == 4096 {
			s.seq[m] = 0
			if s.careful { // the next millisecond
				ms++
				waited = ms - now
			}
		}
	} else {
		s.seq[m] = 0
	}
	s.last[m] = ms
	return id{lo: uint64(ms)<<22 | s.number[m]<<12 | s.seq[m]}, waited
}

func (s *snowflake) happens(e event, _ float64) {
	switch e {
	case sameNumber: // somebody has copied a configuration file
		if !s.leased {
			s.number[twinOf5] = s.number[twinOf5-1]
		}
	case restart: // a new process remembers nothing
		s.last[restarted], s.seq[restarted] = 0, 0
		if s.leased {
			s.number[restarted] = s.leases
			s.leases++
		}
	case clone:
		s.last[theCopy], s.seq[theCopy], s.number[theCopy] = s.last[copied], s.seq[copied], s.number[copied]
	}
}

// chance uses random bits, with or without the time in front of them.
type chance struct {
	timeBits, randomBits int
	inProcess            bool                     // the random generator is a part of the program
	own                  [machines + 1]*rand.Rand // then this is its state
	state                [machines + 1]*rand.PCG
}

func (c *chance) next(r request, now float64, rng *rand.Rand) (id, float64) {
	if c.inProcess {
		if c.own[r.machine] == nil {
			c.state[r.machine] = rand.NewPCG(rng.Uint64(), rng.Uint64())
			c.own[r.machine] = rand.New(c.state[r.machine])
		}
		rng = c.own[r.machine]
	}
	if c.randomBits <= 32 {
		return id{lo: uint64(now)<<c.randomBits | rng.Uint64()>>(64-c.randomBits)}, 0
	}
	x := id{rng.Uint64(), rng.Uint64()}
	if c.timeBits > 0 { // UUID v7: 48 bits of time, 74 random ones
		x.hi = uint64(now)<<16 | x.hi>>52
		x.lo >>= 2
	}
	return x, 0
}

func (c *chance) happens(e event, _ float64) {
	if e == clone && c.inProcess && c.state[copied] != nil {
		b, _ := c.state[copied].MarshalBinary()
		c.state[theCopy] = &rand.PCG{}
		c.state[theCopy].UnmarshalBinary(b)
		c.own[theCopy] = rand.New(c.state[theCopy])
	}
}

var ways = []struct {
	name string
	make func() source
}{
	{"counter in the database", func() source { return &counter{block: 1} }},
	{"blocks of 1,000 from there", func() source { return &counter{block: 1000} }},
	{"time+machine+counter, simple", func() source { return newSnowflake(false, false) }},
	{"the same, looks at its clock", func() source { return newSnowflake(true, false) }},
	{"... number by lease", func() source { return newSnowflake(true, true) }},
	{"time + 22 random bits", func() source { return &chance{timeBits: 42, randomBits: 22} }},
	{"UUID v7", func() source { return &chance{timeBits: 48, randomBits: 74} }},
	{"UUID v4, own generator", func() source { return &chance{randomBits: 122, inProcess: true} }},
}

type outcome struct {
	twice  int
	waited float64 // the longest, ms
	mixed  float64 // the largest disorder, ms
}

func run(e event, s source, seed uint64) outcome {
	rng := rand.New(rand.NewPCG(20, seed))
	var rs []request
	for m := range machines {
		for at := rng.ExpFloat64() / perMs; at < seconds*1000; at += rng.ExpFloat64() / perMs {
			rs = append(rs, request{at, m})
			if e == clone && m == copied && at > eventAt {
				rs = append(rs, request{at + rng.Float64()*2, theCopy})
			}
		}
	}
	if e == burst {
		for range 10_000 {
			rs = append(rs, request{eventAt + 1, bursting})
		}
	}
	slices.SortStableFunc(rs, func(a, b request) int { return cmp.Compare(a.at, b.at) })
	type made struct {
		id
		at float64
	}
	all := make([]made, 0, len(rs))
	var o outcome
	fired := false
	for _, r := range rs {
		if !fired && r.at >= eventAt {
			fired = true
			s.happens(e, r.at)
		}
		x, waited := s.next(r, clock(e, r.machine, r.at), rng)
		o.waited = max(o.waited, waited)
		all = append(all, made{x, r.at})
	}
	slices.SortFunc(all, func(a, b made) int {
		return cmp.Or(cmp.Compare(a.hi, b.hi), cmp.Compare(a.lo, b.lo))
	})
	first := math.Inf(1) // the oldest one with a larger ID
	for i := len(all) - 1; i >= 0; i-- {
		if i > 0 && all[i].id == all[i-1].id {
			o.twice++
		}
		o.mixed = max(o.mixed, all[i].at-first)
		first = min(first, all[i].at)
	}
	return o
}

func matrix() {
	fmt.Printf("1. %d machines, %d seconds, about 1.2 million IDs. How many exist twice?\n", machines, seconds)
	results := make([][nEvents]outcome, len(ways))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 8) // 8 at a time need about 700 MB
	for w := range ways {
		for e := range nEvents {
			wg.Go(func() {
				limit <- struct{}{}
				results[w][e] = run(e, ways[w].make(), uint64(e)+1)
				<-limit
			})
		}
	}
	wg.Wait()
	for _, names := range [][nEvents]string{eventNames, eventNames2} {
		fmt.Printf("   %-29s", "")
		for _, n := range names {
			fmt.Printf("%11s", n)
		}
		fmt.Println()
	}
	for w := range ways {
		fmt.Printf("   %-29s", ways[w].name)
		for e := range nEvents {
			fmt.Printf("%11d", results[w][e].twice)
		}
		fmt.Println()
	}
	fmt.Println("\n   How long did somebody have to wait, and how far is the order of the IDs")
	fmt.Println("   from the order of time?")
	for w := range ways {
		wait := 0.0
		at := nothing
		for e := range nEvents {
			if results[w][e].waited > wait {
				wait, at = results[w][e].waited, e
			}
		}
		note := "never"
		if wait >= 1 {
			note = fmt.Sprintf("%.0f ms (%s %s)", wait, eventNames[at], eventNames2[at])
		}
		mixed := fmt.Sprintf("%.0f ms", results[w][nothing].mixed)
		if results[w][nothing].mixed > 0.9*seconds*1000 {
			mixed = "no order at all"
		}
		fmt.Printf("   %-29s waits: %-24s disorder: %s\n", ways[w].name, note, mixed)
	}
}

// ---- machine numbers by chance

func numbers() {
	fmt.Println("\n2. The machine number is a hash of the name, 10 bits. Do two machines share one?")
	rng := rand.New(rand.NewPCG(20, 9))
	fmt.Printf("   %-10s %12s %12s\n", "machines", "calculated", "tried")
	for _, n := range []int{5, 10, 20, 38, 60, 100} {
		p := 1.0
		for i := range n {
			p *= 1 - float64(i)/1024
		}
		hit := 0
		const rounds = 100_000
		for range rounds {
			var seen [1024]bool
			for range n {
				k := rng.IntN(1024)
				if seen[k] {
					hit++
					break
				}
				seen[k] = true
			}
		}
		fmt.Printf("   %-10d %11.0f%% %11.0f%%\n", n, 100*(1-p), 100*float64(hit)/rounds)
	}
}

// ---- what a number tells

func leaks() {
	const orders = 48_213
	fmt.Printf("\n3. A shop has had %d orders this month and numbers them 1, 2, 3, ...\n", orders)
	fmt.Println("   Somebody sees a few of the numbers and estimates: largest x (1 + 1/k) - 1")
	rng := rand.New(rand.NewPCG(20, 10))
	for _, k := range []int{2, 5, 10, 30} {
		const rounds = 20_000
		errs := make([]float64, rounds)
		for i := range errs {
			largest := 0
			for range k {
				largest = max(largest, 1+rng.IntN(orders))
			}
			guess := float64(largest)*(1+1/float64(k)) - 1
			errs[i] = math.Abs(guess-orders) / orders
		}
		slices.Sort(errs)
		fmt.Printf("   with %2d numbers: half of the estimates are off by less than %.0f%%\n", k, 100*errs[rounds/2])
	}

	const example = uint64(1_766_793_600_123-1_288_834_974_657)<<22 | 517<<12 | 3
	fmt.Printf("\n   And this ID with a time in it: %d\n", example)
	fmt.Printf("   made at %d ms since the epoch of the format, on machine %d, as number %d in its millisecond\n",
		example>>22, example>>12&1023, example&4095+1)
}

// ---- 64 bits are a budget

func budget() {
	fmt.Println("\n4. 63 bits, divided in different ways")
	fmt.Printf("   %-30s %8s %10s %16s\n", "", "years", "machines", "per machine, s")
	year := 365.25 * 86400 * 1000.0
	for _, b := range []struct {
		name          string
		unit          float64 // ms
		time, mac, sq int
	}{
		{"41 time, 10 machine, 12 count", 1, 41, 10, 12},
		{"41 time, 13 shard, 9 count", 1, 41, 13, 9},
		{"39 time (10 ms), 16, 8", 10, 39, 16, 8},
		{"32 time (1 s), 11, 20", 1000, 32, 11, 20},
	} {
		fmt.Printf("   %-30s %8.0f %10d %16.0f\n", b.name, math.Pow(2, float64(b.time))*b.unit/year,
			1<<b.mac, math.Pow(2, float64(b.sq))*1000/b.unit)
	}
}

func main() {
	matrix()
	numbers()
	leaks()
	budget()
}
