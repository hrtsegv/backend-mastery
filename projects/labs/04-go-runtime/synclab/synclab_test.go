// Package synclab compares the synchronisation primitives under contention:
// atomic, Mutex, RWMutex, sharded counters, and a channel used as a mutex.
//
//	go test ./04-go-runtime/synclab -run '^$' -bench . -count 6
//	go test ./04-go-runtime/synclab -run '^$' -bench Contended -cpu 1,2,4,8,16
package synclab

import (
	"sync"
	"sync/atomic"
	"testing"
)

const shards = 64

type sharded struct {
	// Each counter on its own cache line (Chapter 2's false sharing).
	cells [shards]struct {
		v atomic.Int64
		_ [56]byte
	}
}

func (s *sharded) add(id int) { s.cells[id%shards].v.Add(1) }
func (s *sharded) sum() int64 {
	var t int64
	for i := range s.cells {
		t += s.cells[i].v.Load()
	}
	return t
}

// --- uncontended: one goroutine, to isolate the primitive's own cost ---

func BenchmarkUncontendedAtomic(b *testing.B) {
	var v atomic.Int64
	for b.Loop() {
		v.Add(1)
	}
}

func BenchmarkUncontendedMutex(b *testing.B) {
	var mu sync.Mutex
	var v int64
	for b.Loop() {
		mu.Lock()
		v++
		mu.Unlock()
	}
	sink = v
}

func BenchmarkUncontendedRWMutexRead(b *testing.B) {
	var mu sync.RWMutex
	var v int64
	for b.Loop() {
		mu.RLock()
		sink = v
		mu.RUnlock()
	}
}

func BenchmarkUncontendedChannel(b *testing.B) {
	sem := make(chan struct{}, 1)
	var v int64
	for b.Loop() {
		sem <- struct{}{}
		v++
		<-sem
	}
	sink = v
}

// --- contended: all cores hammering the same thing ---

func BenchmarkContendedAtomic(b *testing.B) {
	var v atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			v.Add(1)
		}
	})
}

func BenchmarkContendedMutex(b *testing.B) {
	var mu sync.Mutex
	var v int64
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			mu.Lock()
			v++
			mu.Unlock()
		}
	})
	sink = v
}

func BenchmarkContendedRWMutexRead(b *testing.B) {
	var mu sync.RWMutex
	var v int64
	var total atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		var local int64 // not the shared sink: 16 writers to one line cost extra
		for pb.Next() {
			mu.RLock()
			local += v
			mu.RUnlock()
		}
		total.Add(local)
	})
	sink = total.Load()
}

func BenchmarkContendedSharded(b *testing.B) {
	var s sharded
	var id atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		me := int(id.Add(1))
		for pb.Next() {
			s.add(me)
		}
	})
	sink = s.sum()
}

func BenchmarkContendedChannel(b *testing.B) {
	sem := make(chan struct{}, 1)
	var v int64
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			sem <- struct{}{}
			v++
			<-sem
		}
	})
	sink = v
}

// --- sync.Pool, and its GC interaction ---

// A 4 KiB buffer that never escapes is allocated on the stack (Chapter 3), so
// this measures no allocation at all. It is here as the control: a sync.Pool
// benchmark that forgets to make the buffer escape is comparing against this.
func BenchmarkAllocBufferStack(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		buf := make([]byte, 4096)
		sink = int64(buf[0])
	}
}

// The same buffer, forced to the heap by escaping to a package-level variable.
// This is the allocation sync.Pool is meant to avoid.
func BenchmarkAllocBufferHeap(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		buf := make([]byte, 4096)
		sinkBuf = buf
		sink = int64(buf[0])
	}
}

func BenchmarkPoolBuffer(b *testing.B) {
	p := sync.Pool{New: func() any { s := make([]byte, 4096); return &s }}
	b.ReportAllocs()
	for b.Loop() {
		buf := p.Get().(*[]byte)
		sinkBuf = *buf
		sink = int64((*buf)[0])
		p.Put(buf)
	}
}

var (
	sink    int64
	sinkBuf []byte
)
