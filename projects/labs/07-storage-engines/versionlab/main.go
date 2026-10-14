// Command versionlab models immutable read views and reference-pinned file
// generations. It models lifetime, not persistence or an on-disk MVCC engine.
package main

import (
	"fmt"
	"sync"
)

type version struct {
	id      int
	value   string // immutable after publication
	refs    int
	retired bool
}

type engine struct {
	mu       sync.Mutex
	current  *version
	versions []*version
}

func newEngine() *engine {
	v := &version{id: 1, value: "old"}
	return &engine{current: v, versions: []*version{v}}
}

func (e *engine) acquire() *version {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.current.refs++
	return e.current
}

func (e *engine) publish(value string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.current.retired = true
	v := &version{id: e.current.id + 1, value: value}
	e.current = v
	e.versions = append(e.versions, v)
}

func (e *engine) release(v *version) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if v.refs <= 0 {
		panic("unbalanced release")
	}
	v.refs--
}

func (e *engine) reclaim() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	live := e.versions[:0]
	for _, v := range e.versions {
		if v.retired && v.refs == 0 {
			n++
		} else {
			live = append(live, v)
		}
	}
	clear(e.versions[len(live):]) // do not retain retired objects in the backing array
	e.versions = live
	return n
}

func main() {
	e := newEngine()
	reader := e.acquire()
	e.publish("new")
	current := e.acquire()
	fmt.Printf("held view=%d:%s current=%d:%s reclaimed-while-pinned=%d\n", reader.id, reader.value, current.id, current.value, e.reclaim())
	e.release(reader)
	e.release(current)
	fmt.Printf("reclaimed-after-release=%d\n", e.reclaim())
}
