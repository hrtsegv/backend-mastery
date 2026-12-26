//go:build goexperiment.simd && amd64

package localitylab

import (
	"simd/archsimd"
	"testing"
)

// Eight numbers per instruction. The sums of a part stay below 2^31: 1<<20 amounts below 1,000.
func sumSIMD(list []int32) int64 {
	var a, b, c, d archsimd.Int32x8
	i := 0
	for ; i+32 <= len(list); i += 32 {
		a = a.Add(archsimd.LoadInt32x8Slice(list[i:]))
		b = b.Add(archsimd.LoadInt32x8Slice(list[i+8:]))
		c = c.Add(archsimd.LoadInt32x8Slice(list[i+16:]))
		d = d.Add(archsimd.LoadInt32x8Slice(list[i+24:]))
	}
	var parts [8]int32
	a.Add(b).Add(c.Add(d)).Store(&parts)
	sum := int64(0)
	for _, p := range parts {
		sum += int64(p)
	}
	for _, x := range list[i:] {
		sum += int64(x)
	}
	return sum
}

func BenchmarkSumColumnSIMD(b *testing.B) {
	if !archsimd.X86.AVX2() {
		b.Skip("needs AVX2")
	}
	for b.Loop() {
		sink = sumSIMD(amounts)
	}
}

func TestSumSIMD(t *testing.T) {
	want := int64(0)
	for _, a := range amounts[:n-5] {
		want += int64(a)
	}
	if got := sumSIMD(amounts[:n-5]); got != want {
		t.Fatalf("got %d, want %d", got, want)
	}
}
