package main

import (
	"container/heap"
	"container/list"
	"math/rand/v2"

	"github.com/maypok86/otter/v2"
)

// A policy decides which keys stay in a cache with room for a fixed number of
// them. access reports whether the key was present, and admits it if it was not.
type policy interface{ access(key uint32) bool }

// ---- FIFO: evict the oldest arrival; a hit changes nothing ------------------

type fifo struct {
	size int
	in   map[uint32]bool
	ring []uint32
	next int
}

func newFIFO(size int) policy { return &fifo{size: size, in: map[uint32]bool{}} }

func (c *fifo) access(k uint32) bool {
	if c.in[k] {
		return true
	}
	if len(c.ring) < c.size {
		c.ring = append(c.ring, k)
	} else {
		delete(c.in, c.ring[c.next])
		c.ring[c.next] = k
		c.next = (c.next + 1) % c.size
	}
	c.in[k] = true
	return false
}

// ---- LRU: evict the key that has not been used for the longest time ---------

type lru struct {
	size int
	in   map[uint32]*list.Element
	l    *list.List // most recently used at the front
}

func newLRU(size int) policy { return &lru{size, map[uint32]*list.Element{}, list.New()} }

func (c *lru) access(k uint32) bool {
	if e := c.in[k]; e != nil {
		c.l.MoveToFront(e) // every hit changes the shared list: a write lock in a real cache
		return true
	}
	if c.l.Len() == c.size {
		delete(c.in, c.l.Remove(c.l.Back()).(uint32))
	}
	c.in[k] = c.l.PushFront(k)
	return false
}

// ---- Sampled LRU, as in Redis: look at a few random keys, evict the oldest --

type sampled struct {
	size, samples int
	at            map[uint32]int // position in keys
	keys          []uint32
	used          []int // time of last use
	now           int
	pool          []uint32 // candidates kept between evictions, at most 16
	r             *rand.Rand
}

func newSampled(samples int) func(int) policy {
	return func(size int) policy {
		return &sampled{size: size, samples: samples, at: map[uint32]int{}, r: rand.New(rand.NewPCG(1, 1))}
	}
}

func (c *sampled) access(k uint32) bool {
	c.now++
	if i, ok := c.at[k]; ok {
		c.used[i] = c.now
		return true
	}
	if len(c.keys) == c.size {
		c.evict()
	}
	c.at[k] = len(c.keys)
	c.keys, c.used = append(c.keys, k), append(c.used, c.now)
	return false
}

func (c *sampled) evict() {
	cand := map[uint32]bool{}
	for _, k := range c.pool {
		if _, ok := c.at[k]; ok {
			cand[k] = true
		}
	}
	for range c.samples {
		cand[c.keys[c.r.IntN(len(c.keys))]] = true
	}
	c.pool = c.pool[:0]
	for k := range cand { // insertion sort by age, oldest first
		c.pool = append(c.pool, k)
		for i := len(c.pool) - 1; i > 0 && c.used[c.at[c.pool[i]]] < c.used[c.at[c.pool[i-1]]]; i-- {
			c.pool[i], c.pool[i-1] = c.pool[i-1], c.pool[i]
		}
	}
	victim := c.pool[0]
	c.pool = c.pool[1:min(len(c.pool), 17)]
	i, last := c.at[victim], len(c.keys)-1
	c.keys[i], c.used[i] = c.keys[last], c.used[last]
	c.at[c.keys[i]] = i
	c.keys, c.used = c.keys[:last], c.used[:last]
	delete(c.at, victim)
}

// ---- LFU: evict the key with the fewest uses since it was admitted ----------

type lfuItem struct {
	key         uint32
	uses, since int
	index       int
}
type lfuHeap []*lfuItem

func (h lfuHeap) Len() int { return len(h) }
func (h lfuHeap) Less(i, j int) bool {
	return h[i].uses < h[j].uses || h[i].uses == h[j].uses && h[i].since < h[j].since
}
func (h lfuHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i]; h[i].index, h[j].index = i, j }
func (h *lfuHeap) Push(x any)   { it := x.(*lfuItem); it.index = len(*h); *h = append(*h, it) }
func (h *lfuHeap) Pop() any     { o := *h; it := o[len(o)-1]; *h = o[:len(o)-1]; return it }

type lfu struct {
	size, now int
	in        map[uint32]*lfuItem
	h         lfuHeap
}

func newLFU(size int) policy { return &lfu{size: size, in: map[uint32]*lfuItem{}} }

func (c *lfu) access(k uint32) bool {
	c.now++
	if it := c.in[k]; it != nil {
		it.uses, it.since = it.uses+1, c.now
		heap.Fix(&c.h, it.index)
		return true
	}
	if len(c.h) == c.size {
		delete(c.in, heap.Pop(&c.h).(*lfuItem).key)
	}
	it := &lfuItem{key: k, uses: 1, since: c.now}
	heap.Push(&c.h, it)
	c.in[k] = it
	return false
}

// ---- SIEVE: FIFO order, but a hand skips keys used since it last passed -----

type sieveItem struct {
	key     uint32
	visited bool
}
type sieve struct {
	size int
	in   map[uint32]*list.Element
	l    *list.List // newest at the front; a hit does not move anything
	hand *list.Element
}

func newSieve(size int) policy {
	return &sieve{size: size, in: map[uint32]*list.Element{}, l: list.New()}
}

func (c *sieve) access(k uint32) bool {
	if e := c.in[k]; e != nil {
		e.Value.(*sieveItem).visited = true // one bit, no lock needed
		return true
	}
	if c.l.Len() == c.size {
		h := c.hand
		if h == nil {
			h = c.l.Back()
		}
		for h.Value.(*sieveItem).visited {
			h.Value.(*sieveItem).visited = false
			if h = h.Prev(); h == nil {
				h = c.l.Back()
			}
		}
		c.hand = h.Prev()
		delete(c.in, c.l.Remove(h).(*sieveItem).key)
	}
	c.in[k] = c.l.PushFront(&sieveItem{key: k})
	return false
}

// ---- ARC (Megiddo and Modha, 2003): two LRU lists, one for keys seen once and
// one for keys seen again. Two more lists remember recently evicted keys, and a
// request for one of those shows which list should have been larger. ----------

type arc struct {
	size, target   int // target size of t1
	t1, t2, b1, b2 *list.List
	in             map[uint32]*arcEntry
}
type arcEntry struct {
	l *list.List
	e *list.Element
}

func newARC(size int) policy {
	return &arc{size: size, t1: list.New(), t2: list.New(), b1: list.New(), b2: list.New(), in: map[uint32]*arcEntry{}}
}

func (c *arc) move(k uint32, to *list.List) {
	if x := c.in[k]; x != nil {
		x.l.Remove(x.e)
	}
	c.in[k] = &arcEntry{to, to.PushFront(k)}
}
func (c *arc) drop(l *list.List) { delete(c.in, l.Remove(l.Back()).(uint32)) }

// replace moves one key out of the cache, into the matching list of ghosts.
func (c *arc) replace(inB2 bool) {
	if n := c.t1.Len(); n > 0 && (n > c.target || inB2 && n == c.target) {
		c.move(c.t1.Back().Value.(uint32), c.b1)
	} else {
		c.move(c.t2.Back().Value.(uint32), c.b2)
	}
}

func (c *arc) access(k uint32) bool {
	x := c.in[k]
	switch {
	case x != nil && (x.l == c.t1 || x.l == c.t2):
		c.move(k, c.t2)
		return true
	case x != nil && x.l == c.b1: // t1 was too small
		c.target = min(c.size, c.target+max(1, c.b2.Len()/c.b1.Len()))
		c.replace(false)
		c.move(k, c.t2)
	case x != nil: // in b2: t2 was too small
		c.target = max(0, c.target-max(1, c.b1.Len()/c.b2.Len()))
		c.replace(true)
		c.move(k, c.t2)
	default:
		if l1 := c.t1.Len() + c.b1.Len(); l1 == c.size {
			if c.t1.Len() < c.size {
				c.drop(c.b1)
				c.replace(false)
			} else {
				c.drop(c.t1)
			}
		} else if total := l1 + c.t2.Len() + c.b2.Len(); total >= c.size {
			if total == 2*c.size {
				c.drop(c.b2)
			}
			c.replace(false)
		}
		c.move(k, c.t1)
	}
	return false
}

// ---- W-TinyLFU, as implemented by the otter library -------------------------

type tinyLFU struct {
	c *otter.Cache[uint32, struct{}]
}

func newTinyLFU(size int) policy {
	return &tinyLFU{otter.Must(&otter.Options[uint32, struct{}]{
		MaximumSize: size,
		Executor:    func(fn func()) { fn() }, // maintenance in the caller, so that runs are comparable
	})}
}

func (c *tinyLFU) access(k uint32) bool {
	if _, ok := c.c.GetIfPresent(k); ok {
		return true
	}
	c.c.Set(k, struct{}{})
	return false
}

// ---- The optimum (Belady, 1966): evict the key that is needed furthest in the
// future. It needs to know the future, so it only serves as an upper limit. ---

type optItem struct{ key, next uint32 }
type optHeap []optItem

func (h optHeap) Len() int           { return len(h) }
func (h optHeap) Less(i, j int) bool { return h[i].next > h[j].next }
func (h optHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *optHeap) Push(x any)        { *h = append(*h, x.(optItem)) }
func (h *optHeap) Pop() any          { o := *h; it := o[len(o)-1]; *h = o[:len(o)-1]; return it }

func optimum(reqs []uint32, size int) (hits int) {
	const never = ^uint32(0)
	next, seen := make([]uint32, len(reqs)), map[uint32]uint32{}
	for i := len(reqs) - 1; i >= 0; i-- {
		next[i] = never
		if n, ok := seen[reqs[i]]; ok {
			next[i] = n
		}
		seen[reqs[i]] = uint32(i)
	}
	in, h := map[uint32]uint32{}, optHeap{} // key -> its next use; the heap may hold outdated entries
	for i, k := range reqs {
		if _, ok := in[k]; ok {
			hits++
		} else {
			if len(in) == size {
				for {
					v := heap.Pop(&h).(optItem)
					if n, ok := in[v.key]; ok && n == v.next {
						delete(in, v.key)
						break
					}
				}
			}
		}
		in[k] = next[i]
		heap.Push(&h, optItem{k, next[i]})
	}
	return hits
}
