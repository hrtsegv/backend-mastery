package gorilla

import (
	"math"
	"math/rand/v2"
	"testing"
)

// There and back, with everything that a float64 can be.
func TestRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	odd := []float64{0, math.Copysign(0, -1), math.NaN(), math.Inf(1), math.Inf(-1), 5e-324, -math.MaxFloat64, 0.1, -1}
	for range 5000 {
		var c Chunk
		var ts []int64
		var vs []float64
		at, v := r.Int64N(1<<41), 0.0
		for range 1 + r.IntN(200) {
			switch r.IntN(6) {
			case 0:
				v = odd[r.IntN(len(odd))]
			case 1:
				v = math.Float64frombits(r.Uint64())
			case 2, 3:
				v += float64(r.IntN(100))
			}
			at += []int64{15_000, 14_998 + r.Int64N(5), 1, r.Int64N(1 << 40), 15_000 + r.Int64N(8193)}[r.IntN(5)]
			c.Add(at, v)
			ts, vs = append(ts, at), append(vs, v)
		}
		rd := Read(c.Bytes(), c.N)
		for i := range ts {
			x, y, ok := rd.Next()
			if !ok || x != ts[i] || math.Float64bits(y) != math.Float64bits(vs[i]) {
				t.Fatalf("sample %d of %d: got %d %v %v (%v), want %d %v", i, len(ts), x, y, ok, rd.Err, ts[i], vs[i])
			}
		}
		if _, _, ok := rd.Next(); ok {
			t.Fatal("one sample too many")
		}
		short := Read(c.Bytes()[:len(c.Bytes())-1], c.N) // must end, and must not panic
		for ok := true; ok; {
			_, _, ok = short.Next()
		}
	}
}
