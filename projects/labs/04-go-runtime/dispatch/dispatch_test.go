// Package dispatch compares concrete calls, interface dispatch, generics, and
// reflection — the four ways to write "the same" code in Go, and what each costs.
//
//	go test ./04-go-runtime/dispatch -run '^$' -bench . -benchmem -count 6
//	go build -gcflags='-m' ./04-go-runtime/dispatch   # what got inlined/devirtualized
package dispatch

import (
	"reflect"
	"testing"
)

type Adder interface{ Add(int) int }

type Counter struct{ n int }

func (c *Counter) Add(d int) int { c.n += d; return c.n }

type Doubler struct{ n int }

func (d *Doubler) Add(x int) int { d.n += 2 * x; return d.n }

// Concrete: the compiler knows the type and can inline the call.
func BenchmarkConcrete(b *testing.B) {
	c := &Counter{}
	for b.Loop() {
		sink = c.Add(1)
	}
}

// Interface with one implementation visible: the compiler may devirtualize.
func BenchmarkInterfaceMonomorphic(b *testing.B) {
	var a Adder = &Counter{}
	for b.Loop() {
		sink = a.Add(1)
	}
}

// Interface whose dynamic type genuinely varies: a real indirect call.
func BenchmarkInterfacePolymorphic(b *testing.B) {
	adders := []Adder{&Counter{}, &Doubler{}}
	i := 0
	for b.Loop() {
		sink = adders[i&1].Add(1)
		i++
	}
}

// Generics: one function, instantiated per GC shape (pointer types share an
// instantiation and pass a dictionary — the "GC shape stenciling" model).
func AddAll[T Adder](a T, n int) int {
	var last int
	for range n {
		last = a.Add(1)
	}
	return last
}

func BenchmarkGenericConcrete(b *testing.B) {
	c := &Counter{}
	for b.Loop() {
		sink = AddAll(c, 1)
	}
}

// Reflection: the general, slow path.
func BenchmarkReflectCall(b *testing.B) {
	c := &Counter{}
	m := reflect.ValueOf(c).MethodByName("Add")
	args := []reflect.Value{reflect.ValueOf(1)}
	b.ResetTimer()
	for b.Loop() {
		sink = int(m.Call(args)[0].Int())
	}
}

// --- boxing: what it costs to put a value into an interface ---
//
// Note: the value boxed MUST vary per iteration. With a loop-invariant value
// the compiler hoists the conversion out of the loop and the benchmark
// measures nothing (it reports 0 allocs/op — a benchmark that lies).

func BenchmarkBoxSmallInt(b *testing.B) {
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		sinkAny = any(i & 0xFF) // 0..255: served from the runtime's static table
		i++
	}
}

func BenchmarkBoxLargeInt(b *testing.B) {
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		sinkAny = any(i + 1<<20) // outside the static table
		i++
	}
}

func BenchmarkBoxStruct(b *testing.B) {
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		sinkAny = any(Counter{n: i})
		i++
	}
}

func BenchmarkBoxPointer(b *testing.B) {
	b.ReportAllocs()
	cs := []*Counter{{n: 1}, {n: 2}}
	i := 0
	for b.Loop() {
		sinkAny = any(cs[i&1]) // a pointer fits in the interface's data word
		i++
	}
}

var (
	sink    int
	sinkAny any
)

// A larger struct, so the per-box allocation is unambiguous (the 8-byte case
// sits right on testing's integer-truncation boundary for B/op and allocs/op).
type Big struct{ A, B, C, D int }

func BenchmarkBoxBigStruct(b *testing.B) {
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		sinkAny = any(Big{A: i})
		i++
	}
}
