// Command crdtlab lets three replicas accept changes independently and merges them in
// several ways: a counter, and a shopping cart.
//
//	go run ./12-replication-and-consistency/crdtlab      # 2 s, no server needed
package main

import (
	"fmt"
	"math/rand/v2"
)

func main() {
	counters()
	carts()
	size()
}

// counters counts 3,000 events in three places. Messages get lost or arrive twice.
func counters() {
	r := rand.New(rand.NewPCG(12, 8))
	var total [3]int     // each replica has a total, and the last one wins
	var sum [3]int       // each replica adds "+1" messages
	var grow [3]GCounter // each replica keeps one entry per replica
	for i := range grow {
		grow[i] = GCounter{}
	}
	for n := range 3000 {
		i := r.IntN(3)
		total[i]++
		sum[i]++
		grow[i].Add(i, 1)
		for j := range 3 {
			if j == i {
				continue
			}
			for range 1 + b2i(r.Float64() < 0.02) - b2i(r.Float64() < 0.01) { // 2% twice, 1% never
				sum[j]++
				if n%10 == 0 { // the state is sent less often
					total[j] = total[i]
					grow[j].Merge(grow[i])
				}
			}
		}
	}
	for range 2 { // in the end, everybody talks to everybody once more
		for i := range 3 {
			for j := range 3 {
				total[j] = total[i]
				grow[j].Merge(grow[i])
			}
		}
	}
	fmt.Println("1. 3,000 events, counted in three places")
	fmt.Printf("   the last total wins      %v\n", total)
	fmt.Printf("   \"+1\" messages            %v\n", sum)
	fmt.Printf("   one entry per replica    [%d %d %d]\n", grow[0].Value(), grow[1].Value(), grow[2].Value())
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cart is one run with 20 random changes on three replicas, merged at random times.
type cart struct {
	items   []string
	or      [3]*ORSet
	union   [3]map[string]bool // merging only ever adds
	lww     [3]LWWSet
	knows   [3]map[int]bool // which changes a replica has seen: the independent definition
	adds    map[int]string
	removed map[int]bool // additions that a removal had seen
}

func newCart(r *rand.Rand, clocks float64) *cart {
	c := &cart{items: []string{"book", "lamp", "tea"}, adds: map[int]string{}, removed: map[int]bool{}}
	var skew [3]float64
	for i := range 3 {
		c.or[i], c.union[i], c.lww[i], c.knows[i] = NewORSet(), map[string]bool{}, LWWSet{}, map[int]bool{}
		skew[i] = (r.Float64()*2 - 1) * clocks // the clocks are wrong by up to this many steps
	}
	merge := func(to, from int) {
		c.or[to].Merge(c.or[from].Clone())
		c.lww[to].Merge(c.lww[from])
		for item := range c.union[from] {
			c.union[to][item] = true
		}
		for n := range c.knows[from] {
			c.knows[to][n] = true
		}
	}
	for n := range 20 {
		i, item, at := r.IntN(3), c.items[r.IntN(3)], 10+float64(n)
		at += skew[i]
		if r.IntN(3) > 0 {
			c.or[i].Add(i, item)
			c.union[i][item] = true
			c.lww[i].Set(item, at, true)
			c.adds[n], c.knows[i][n] = item, true
		} else if c.or[i].Has(item) { // a user can only remove what is shown
			c.or[i].Remove(item)
			delete(c.union[i], item)
			c.lww[i].Set(item, at, false)
			for a := range c.knows[i] {
				if c.adds[a] == item {
					c.removed[a] = true
				}
			}
		}
		if r.IntN(3) == 0 {
			merge(r.IntN(3), r.IntN(3))
		}
	}
	for range 2 {
		for i := range 3 {
			for j := range 3 {
				merge(j, i)
			}
		}
	}
	return c
}

type difference struct{ vanished, cameBack int }

// compare checks a result against the definition: an item is in the cart if somebody
// added it and nobody who had seen this addition removed it.
func (c *cart) compare(has func(item string) bool) (d difference) {
	for _, item := range c.items {
		want := false
		for n, it := range c.adds {
			want = want || it == item && !c.removed[n]
		}
		switch got := has(item); {
		case want && !got:
			d.vanished++
		case !want && got:
			d.cameBack++
		}
	}
	return d
}

func carts() {
	const runs = 20_000
	r := rand.New(rand.NewPCG(12, 9))
	var union, lww, perfect, or difference
	add := func(d *difference, x difference) { d.vanished += x.vanished; d.cameBack += x.cameBack }
	for range runs {
		c := newCart(r, 0)
		add(&perfect, c.compare(func(item string) bool { return c.lww[0][item].present }))
		c = newCart(r, 2)
		add(&union, c.compare(func(item string) bool { return c.union[0][item] }))
		add(&lww, c.compare(func(item string) bool { return c.lww[0][item].present }))
		add(&or, c.compare(func(item string) bool { return c.or[0].Has(item) }))
	}
	fmt.Printf("\n2. %d carts, three devices, 20 changes each\n", runs)
	fmt.Printf("   %-42s %24s %24s\n", "", "added, and it vanished", "removed, and it came back")
	for _, x := range []struct {
		name string
		d    difference
	}{{"union of all versions", union}, {"last change of each item wins", perfect}, {"the same, clocks wrong by up to 2 steps", lww}, {"OR-Set", or}} {
		fmt.Printf("   %-42s %18.1f%% of carts %18.1f%% of carts\n", x.name, 100*float64(x.d.vanished)/runs, 100*float64(x.d.cameBack)/runs)
	}
}

// size adds and removes items for a long time and counts what has to be stored.
func size() {
	r := rand.New(rand.NewPCG(12, 10))
	s := NewORSet()
	var live []string
	markers := 0
	for n := range 100_000 {
		s.Add(r.IntN(3), fmt.Sprint(n))
		live = append(live, fmt.Sprint(n))
		if len(live) > 10 {
			s.Remove(live[0])
			live = live[1:]
			markers++
		}
	}
	dots := 0
	for _, d := range s.Dots {
		dots += len(d)
	}
	fmt.Printf("\n3. a set with 10 items after 100,000 additions\n   with a marker for each removed item: %d entries\n   with a version vector: %d entries\n", markers+dots, dots+len(s.Seen))
}
