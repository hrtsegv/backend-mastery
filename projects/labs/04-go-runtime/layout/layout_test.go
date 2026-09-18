package layout

import (
	"fmt"
	"sync"
	"testing"
	"unsafe"
)

func TestSizes(t *testing.T) {
	fmt.Printf("Bad:    size=%d  align=%d  offsets A=%d B=%d C=%d D=%d E=%d\n",
		unsafe.Sizeof(Bad{}), unsafe.Alignof(Bad{}),
		unsafe.Offsetof(Bad{}.A), unsafe.Offsetof(Bad{}.B), unsafe.Offsetof(Bad{}.C),
		unsafe.Offsetof(Bad{}.D), unsafe.Offsetof(Bad{}.E))
	fmt.Printf("Good:   size=%d  align=%d  offsets B=%d D=%d A=%d C=%d E=%d\n",
		unsafe.Sizeof(Good{}), unsafe.Alignof(Good{}),
		unsafe.Offsetof(Good{}.B), unsafe.Offsetof(Good{}.D), unsafe.Offsetof(Good{}.A),
		unsafe.Offsetof(Good{}.C), unsafe.Offsetof(Good{}.E))
	fmt.Printf("Shared: size=%d   Padded: size=%d\n", unsafe.Sizeof(Shared{}), unsafe.Sizeof(Padded{}))
	fmt.Printf("slice header=%d  string header=%d  interface=%d  map(ptr)=%d\n",
		unsafe.Sizeof([]byte(nil)), unsafe.Sizeof(""), unsafe.Sizeof(any(nil)), unsafe.Sizeof(map[int]int(nil)))
}

// Two goroutines increment two counters that share a cache line.
func BenchmarkFalseSharing(b *testing.B) {
	var s Shared
	benchPair(b, func() { s.A.Add(1) }, func() { s.B.Add(1) })
}

// The same, with the counters on separate cache lines.
func BenchmarkPadded(b *testing.B) {
	var p Padded
	benchPair(b, func() { p.A.Add(1) }, func() { p.B.Add(1) })
}

// benchPair runs two functions concurrently, b.N iterations each, and reports
// the time per pair of increments.
func benchPair(b *testing.B, f, g func()) {
	b.ResetTimer()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < b.N; i++ {
			f()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < b.N; i++ {
			g()
		}
	}()
	wg.Wait()
}
