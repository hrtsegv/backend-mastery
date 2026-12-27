// Command sharelab lets five teams share one cache of 4 GB. Who gets the memory, who loses it when
// one team changes something, how large should it be, and what happens if a machine goes away and
// comes back?
//
//	go run ./20-system-design/sharelab    # 14 s, 2 GB of memory
package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sync"
)

const (
	memory  = 4000   // MB
	largest = 12_000 // MB, for the question how large it should be
	seconds = 1500
	warmUp  = 600 // seconds that don't count

	// AWS list prices, us-east-1, December 2026, per month: cache.r7g.large (13 GB) and
	// db.r7g.2xlarge with a standby (8 processors, half busy).
	perGB   = 0.1752 * 730 / 13.07 * 2 // two copies
	perBusy = 1.913 * 730 / 8 * 2
)

// A team stores items of one size. A miss costs the database some time.
type team struct {
	name   string
	keys   int
	size   float64 // KB
	perSec float64 // reads (for "suggestions": prepared pages that are written)
	zipf   float64 // how strongly the popular ones are preferred
	cost   float64 // milliseconds of the database for one miss
}

var teams = []team{
	{"login", 400_000, 1, 4000, 0.4, 3},
	{"prices", 20_000, 0.5, 6000, 1.0, 1},
	{"products", 1_000_000, 4, 3000, 0.9, 5},
	{"search", 2_000_000, 10, 400, 0.8, 40},
	{"suggestions", 3_000_000, 30, 0, 0, 20}, // written for each visitor, and most are never read
}

const (
	suggestions = 4  // their position in the list
	opened      = 20 // one in so many is read, once
)

// ---- the traffic: one list of accesses for all teams, in order

type access struct {
	key   int32 // unique over all teams
	team  uint8
	write bool
	sec   int16
}

const n = 5 // teams

var first [n]int32 // number of the first key of each team

func init() {
	at := int32(0)
	for i, t := range teams {
		first[i] = at
		at += int32(t.keys)
	}
}

func traffic(written float64) []access {
	r := rand.New(rand.NewPCG(20, 9))
	out := make([]access, 0, int(13_600+1.1*written)*seconds)
	later := make([][]int32, seconds) // suggestions that will be read
	for s := range seconds {
		from := len(out)
		for i, t := range teams {
			for range poisson(r, t.perSec) {
				k := int32(math.Pow(r.Float64(), 1/(1.0001-t.zipf)) * float64(t.keys)) // good enough up to 0.9
				if t.zipf >= 1 {
					k = int32(math.Pow(float64(t.keys), r.Float64())) - 1
				}
				out = append(out, access{first[i] + min(k, int32(t.keys)-1), uint8(i), false, int16(s)})
			}
		}
		for range poisson(r, written) {
			k := first[suggestions] + int32(r.IntN(teams[suggestions].keys))
			out = append(out, access{k, suggestions, true, int16(s)})
			if r.IntN(opened) == 0 {
				if when := s + 1 + int(r.ExpFloat64()*60); when < seconds {
					later[when] = append(later[when], k)
				}
			}
		}
		for _, k := range later[s] {
			out = append(out, access{k, suggestions, false, int16(s)})
		}
		r.Shuffle(len(out)-from, func(i, j int) { out[from+i], out[from+j] = out[from+j], out[from+i] })
	}
	return out
}

func poisson(r *rand.Rand, mean float64) int {
	return max(0, int(mean+math.Sqrt(mean)*r.NormFloat64()+0.5))
}

// result counts reads and misses of each team after the warm-up.
type result struct{ reads, misses [n]float64 }

func (r result) hit(i int) float64 {
	if r.reads[i] == 0 {
		return 0
	}
	return 100 * (1 - r.misses[i]/r.reads[i])
}

// busy says how many processors of the database work only for misses.
func (r result) busy() (sum float64) {
	for i, t := range teams {
		sum += r.misses[i] * t.cost / 1000 / (seconds - warmUp)
	}
	return sum
}

// ---- one pot for everybody

// pot is one cache for everybody after a run. Age is how long the entries that had to go had been
// unused, on average.
type pot struct {
	result
	held [n]float64 // MB
	age  float64    // seconds
}

// lru throws out what hasn't been used for the longest time, no matter whose it is.
func lru(list []access, size float64) (p pot) {
	all := int(first[n-1]) + teams[n-1].keys
	next, prev, in := make([]int32, all+1), make([]int32, all+1), make([]bool, all)
	end := int32(all) // next[end] is the newest, prev[end] the oldest
	next[end], prev[end] = end, end
	used := make([]int16, all)   // second of the last use
	free, gone := size*1000, 0.0 // KB
	unlink := func(k int32) { next[prev[k]], prev[next[k]] = next[k], prev[k] }
	for _, a := range list {
		if !a.write && a.sec >= warmUp {
			p.reads[a.team]++
			if !in[a.key] {
				p.misses[a.team]++
			}
		}
		if in[a.key] {
			unlink(a.key)
		} else {
			in[a.key] = true
			free -= teams[a.team].size
			p.held[a.team] += teams[a.team].size / 1000
		}
		used[a.key] = a.sec
		next[a.key], prev[a.key] = next[end], end
		prev[next[end]], next[end] = a.key, a.key
		for free < 0 {
			old := prev[end]
			unlink(old)
			in[old] = false
			o := ownerOf(old)
			free += teams[o].size
			p.held[o] -= teams[o].size / 1000
			if a.sec >= warmUp {
				p.age += float64(a.sec - used[old])
				gone++
			}
		}
	}
	p.age /= gone
	return p
}

func ownerOf(k int32) int {
	for i := n - 1; ; i-- {
		if k >= first[i] {
			return i
		}
	}
}

// lfu follows Redis' allkeys-lfu: every key has a small counter that grows more and more slowly
// and loses 1 per minute without use. To make room, look at 10 random keys (Redis looks at 5 and
// remembers good candidates) and throw out the one with the smallest counter.
func lfu(list []access) (p pot) {
	all := int(first[n-1]) + teams[n-1].keys
	where := make([]int32, all) // position in cached, plus 1
	count, minute := make([]uint8, all), make([]uint8, all)
	var cached []int32
	r := rand.New(rand.NewPCG(1, 1))
	free := float64(memory) * 1000
	now := func(k int32, m uint8) uint8 { // the counter after its decay
		if d := m - minute[k]; count[k] > d {
			return count[k] - d
		}
		return 0
	}
	for _, a := range list {
		m := uint8(a.sec / 60)
		if !a.write && a.sec >= warmUp {
			p.reads[a.team]++
			if where[a.key] == 0 {
				p.misses[a.team]++
			}
		}
		if where[a.key] != 0 {
			c := now(a.key, m)
			if base := max(0, float64(c)-5); r.Float64() < 1/(base*10+1) && c < 255 {
				c++
			}
			count[a.key], minute[a.key] = c, m
			continue
		}
		size := teams[a.team].size
		for free < size {
			best := cached[r.IntN(len(cached))]
			for range 9 {
				if c := cached[r.IntN(len(cached))]; now(c, m) < now(best, m) {
					best = c
				}
			}
			o, hole, last := ownerOf(best), where[best]-1, cached[len(cached)-1]
			cached[hole], where[last] = last, hole+1
			cached, where[best] = cached[:len(cached)-1], 0
			free += teams[o].size
			p.held[o] -= teams[o].size / 1000
		}
		cached = append(cached, a.key)
		where[a.key], count[a.key], minute[a.key] = int32(len(cached)), 5, m
		free -= size
		p.held[a.team] += size / 1000
	}
	return p
}

// ---- a pot for each team

const step = 10 // MB

// curve says how many reads of a team would miss for each size of its own pot, in steps of 10 MB.
// One pass is enough: an access is a hit if the pot is larger than everything that was used since
// the last access to the same key (Mattson, 1970).
func curve(list []access, i int) (reads float64, misses []float64) {
	misses = make([]float64, largest/step+1)
	tree := make([]int32, len(list)+2) // counts keys by the moment of their last use
	add := func(p int, v int32) {
		for p++; p < len(tree); p += p & -p {
			tree[p] += v
		}
	}
	upTo := func(p int) (s int32) {
		for p++; p > 0; p -= p & -p {
			s += tree[p]
		}
		return s
	}
	last := make([]int32, teams[i].keys)
	hits := make([]float64, largest/step+2)
	total := int32(0)
	for at, a := range list {
		if int(a.team) != i {
			continue
		}
		k := a.key - first[i]
		if last[k] == 0 {
			total++
		}
		if !a.write && a.sec >= warmUp {
			reads++
			if last[k] != 0 {
				newer := total - upTo(int(last[k])-1) // keys used since then
				needs := (float64(newer) + 1) * teams[i].size / 1000
				hits[min(int(math.Ceil(needs/step)), len(hits)-1)]++
			}
		}
		if last[k] != 0 {
			add(int(last[k])-1, -1)
		}
		add(at, 1)
		last[k] = int32(at) + 1
	}
	sum := 0.0
	for s := range misses {
		sum += hits[s]
		misses[s] = reads - sum
	}
	return reads, misses
}

type curves struct {
	reads  [n]float64
	misses [n][]float64
}

func measure(list []access) (c curves) {
	var wg sync.WaitGroup
	for i := range teams {
		wg.Go(func() { c.reads[i], c.misses[i] = curve(list, i) })
	}
	wg.Wait()
	return c
}

func (c curves) with(mb [n]float64) (res result) {
	for i := range teams {
		res.reads[i] = c.reads[i]
		res.misses[i] = c.misses[i][min(int(mb[i]/step), largest/step)]
	}
	return res
}

// bySaving gives the memory to whoever saves the most database time with it. It looks ahead,
// because the first megabytes may bring little and the next ones a lot.
func (c curves) bySaving(size float64, mb [n]float64) [n]float64 {
	left := size
	for _, m := range mb {
		left -= m
	}
	for left >= step {
		best, who, much := 0.0, 0, 1.0
		for i, t := range teams {
			at := int(mb[i] / step)
			for k := 1.0; k*step <= left; k++ {
				if s := (c.misses[i][at] - c.misses[i][at+int(k)]) * t.cost / k; s > best {
					best, who, much = s, i, k
				}
			}
		}
		if best == 0 {
			break
		}
		mb[who] += much * step
		left -= much * step
	}
	return mb
}

// see is everything that's measured for one kind of traffic.
type see struct {
	pot, rarest pot
	sizes       [len(sizes)]pot // one pot of each size
	curves
}

var sizes = [...]float64{1, 2, 4, 6, 8, 12} // GB

func look(written float64) *see {
	list, s := traffic(written), &see{}
	var wg sync.WaitGroup
	wg.Go(func() { s.pot = lru(list, memory) })
	if written > 100 {
		wg.Go(func() { s.rarest = lfu(list) })
		wg.Go(func() { s.curves = measure(list) })
	}
	if written == 600 {
		for i, gb := range sizes {
			wg.Go(func() { s.sizes[i] = lru(list, gb*1000) })
		}
	}
	wg.Wait()
	return s
}

func main() {
	var before, after, more *see
	var wg sync.WaitGroup
	wg.Go(func() { before = look(50) })
	wg.Go(func() { after = look(600) })
	wg.Go(func() { more = look(1800) })
	wg.Wait()

	none := 600 / opened * teams[suggestions].cost / 1000 // processors, if there were no cache
	for _, t := range teams {
		none += t.perSec * t.cost / 1000
	}
	row := func(name string, r result, mb [n]float64, age float64) {
		fmt.Printf("   %-34s", name)
		for i := range teams {
			fmt.Printf(" %6.1f", r.hit(i))
		}
		fmt.Printf(" |%7.1f  |", r.busy())
		for i := range teams {
			fmt.Printf(" %6.0f", mb[i])
		}
		if age > 0 {
			fmt.Printf(" | %5.0f s", age)
		}
		fmt.Println()
	}
	head := func(title, last string) {
		fmt.Printf("%s\n   %-34s %-34s |  data-  | %-34s%s\n   %-34s", title, "", "found in the cache, %", "memory in MB", last, "")
		for _, end := range []string{" |  base   |", "\n"} {
			for _, t := range teams {
				fmt.Printf(" %6s", t.name[:min(6, len(t.name))])
			}
			fmt.Print(end)
		}
	}
	head(fmt.Sprintf("1. One pot of %d MB: what has been unused for the longest time goes. \"Database\" is the number\n   of processors that work for misses. Without a cache, it would be %.1f.", memory, none), " | goes after")
	row("50 suggestions per second", before.pot.result, before.pot.held, before.pot.age)
	row("600 per second", after.pot.result, after.pot.held, after.pot.age)
	row("1,800 per second", more.pot.result, more.pot.held, more.pot.age)

	share := func(weight func(team) float64) (mb [n]float64) {
		sum := 0.0
		for _, t := range teams {
			sum += weight(t)
		}
		for i, t := range teams {
			mb[i] = math.Floor(memory*weight(t)/sum/step) * step
		}
		return mb
	}
	ways := []struct {
		name string
		mb   [n]float64
	}{
		{"everybody gets the same", share(func(team) float64 { return 1 })},
		{"by the number of requests", share(func(t team) float64 { return max(t.perSec, 600) })},
		{"by what a megabyte saves", after.bySaving(memory, [n]float64{})},
		{"200 MB for each, the rest like that", after.bySaving(memory, [n]float64{200, 200, 200, 200, 200})},
	}
	for i, s := range []*see{after, more} {
		head([]string{"\n2. Six ways to share it, with 600 suggestions per second", "\n3. The same six, and nobody adjusts anything. But now it's 1,800 per second"}[i], "")
		row("one pot, the longest unused goes", s.pot.result, s.pot.held, 0)
		row("one pot, the rarest goes (LFU)", s.rarest.result, s.rarest.held, 0)
		for _, w := range ways {
			row(w.name, s.with(w.mb), w.mb, 0)
		}
	}

	fmt.Println("\n4. How large should it be? With 600 suggestions per second; dollars per month")
	fmt.Printf("   %4s | %-30s | %s\n", "", "one pot, the longest unused goes", "shared by what a megabyte saves")
	fmt.Printf("   %4s | %8s %10s %12s | %8s %10s %12s\n", "GB", "database", "cache", "together", "database", "cache", "together")
	for i, gb := range sizes {
		fmt.Printf("   %4.0f", gb)
		for _, r := range []result{after.sizes[i].result, after.with(after.bySaving(gb*1000, [n]float64{}))} {
			fmt.Printf(" | %8.1f %10s %12s", r.busy(), group(int(gb*perGB)), group(int(gb*perGB+r.busy()*perBusy)))
		}
		fmt.Println()
	}

	loss()
	comeBack()
}

// ---- 5. one machine less

func loss() {
	fmt.Println("\n5. One machine of the cache dies. How many times the normal load does the database get?")
	fmt.Printf("   %-20s", "found in the cache")
	nodes := []float64{5, 10, 50, 200}
	for _, n := range nodes {
		fmt.Printf(" %8.0f", n)
	}
	fmt.Println(" machines")
	for _, h := range []float64{.8, .9, .95, .99, .999} {
		fmt.Printf("   %-20s", fmt.Sprintf("%.1f%%", h*100))
		for _, n := range nodes {
			fmt.Printf(" %8.1f", 1+h/(1-h)/n)
		}
		fmt.Println()
	}
}

// ---- 6. it comes back, and it remembers

// comeBack takes one machine away for five minutes. Its keys move to the others, and so do the
// messages "this has changed". Then it returns with everything that it had before.
func comeBack() {
	const (
		keys, away, ttl, hour = 40_000, 300, 3600.0, 3600
		reads, writes         = 2000, 20 // per second, for the keys of this machine
	)
	fmt.Println("\n6. A machine is cut off for 5 minutes and comes back with its old memory. The next hour:")
	fmt.Printf("   %-46s %14s %20s\n", "", "wrong answers", "additional queries")
	for way, name := range []string{"it just comes back", "it comes back empty", "it reads what has changed since then"} {
		r := rand.New(rand.NewPCG(5, 9))
		pick := func() int { return int(math.Pow(r.Float64(), 1/(1-0.8)) * keys) }
		old, empty, ends := make([]bool, keys), make([]bool, keys), make([]float64, keys)
		for k := range ends {
			ends[k] = r.Float64() * ttl // when this entry disappears by itself
		}
		for range writes * away {
			old[pick()] = true
		}
		for k := range keys {
			if way == 1 || way == 2 && old[k] {
				empty[k], old[k] = true, false
			}
		}
		wrong, extra := 0, 0
		for i := range (reads + writes) * hour {
			k, now := pick(), float64(i)/(reads+writes)
			if i%(reads+writes) < writes {
				old[k] = false // a write deletes the entry, and this time the message arrives
				continue
			}
			if empty[k] && now < ends[k] {
				extra++ // without the accident, it would still have been there
			}
			if old[k] && now < ends[k] {
				wrong++
			}
			empty[k] = false
		}
		fmt.Printf("   %-46s %14s %20s\n", name, group(wrong), group(extra))
	}
}

func group(v int) string {
	s := fmt.Sprint(v)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
