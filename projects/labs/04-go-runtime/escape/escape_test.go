package escape

import "testing"

var sinkInt int
var sinkStr string
var sinkPtr *Point
var sinkFn func() int

func BenchmarkNewPoint(b *testing.B) {
	for b.Loop() {
		sinkPtr = NewPoint(1, 2)
	}
}

func BenchmarkLocal(b *testing.B) {
	for b.Loop() {
		sinkInt = Local()
	}
}

func BenchmarkViaInterface(b *testing.B) {
	for b.Loop() {
		sinkInt = ViaInterface()
	}
}

func BenchmarkToFmt(b *testing.B) {
	for b.Loop() {
		sinkStr = ToFmt(12345)
	}
}

func BenchmarkSmallSlice(b *testing.B) {
	for b.Loop() {
		sinkInt = SmallSlice()
	}
}

func BenchmarkDynamicSlice(b *testing.B) {
	for b.Loop() {
		sinkInt = DynamicSlice(64)
	}
}

func BenchmarkClosureLocal(b *testing.B) {
	for b.Loop() {
		sinkInt = ClosureLocal()
	}
}

func BenchmarkClosureEscapes(b *testing.B) {
	for b.Loop() {
		sinkFn = ClosureEscapes()
	}
}

// n is a package-level variable so the compiler cannot constant-fold it into
// DynamicSlice after inlining — which is what makes the constant-argument
// benchmark above misleading.
var n = 64
var bigN = 1 << 20

func BenchmarkDynamicSliceVar(b *testing.B) {
	for b.Loop() {
		sinkInt = DynamicSlice(n)
	}
}

func BenchmarkDynamicSliceBig(b *testing.B) {
	for b.Loop() {
		sinkInt = DynamicSlice(bigN)
	}
}
