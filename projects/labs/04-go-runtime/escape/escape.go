// Package escape holds functions whose escape behaviour you should predict
// before checking. Verify with:
//
//	go build -gcflags='-m' ./04-go-runtime/escape
//	go build -gcflags='-m -m' ./04-go-runtime/escape   # with reasons
package escape

import "fmt"

type Point struct{ X, Y int }

type Shape interface{ Area() int }

func (p Point) Area() int { return p.X * p.Y }

// 1. Returns a pointer to a local. Predict: ?
func NewPoint(x, y int) *Point {
	p := Point{x, y}
	return &p
}

// 2. Takes a pointer, does not keep it. Predict: ?
func Sum(p *Point) int {
	return p.X + p.Y
}

// 3. Local pointer, used only locally. Predict: ?
func Local() int {
	p := &Point{1, 2}
	return p.X + p.Y
}

// 4. Stored into a slice that itself does not escape. Predict: ?
func IntoLocalSlice() int {
	s := make([]*Point, 0, 4)
	s = append(s, &Point{1, 2})
	return s[0].X
}

// 5. Passed to an interface method. Predict: ?
func ViaInterface() int {
	var s Shape = Point{3, 4} // boxing a value into an interface
	return s.Area()
}

// 6. Passed to fmt (interface{} + reflection). Predict: ?
func ToFmt(n int) string {
	return fmt.Sprintf("%d", n)
}

// 7. Slice with a constant size. Predict: ?
func SmallSlice() int {
	b := make([]byte, 64)
	return len(b)
}

// 8. Slice whose size is not known at compile time. Predict: ?
func DynamicSlice(n int) int {
	b := make([]byte, n)
	return len(b)
}

// 9. Closure that does not outlive the call. Predict: ?
func ClosureLocal() int {
	x := 1
	f := func() int { return x + 1 }
	return f()
}

// 10. Closure returned to the caller. Predict: ?
func ClosureEscapes() func() int {
	x := 1
	return func() int { x++; return x }
}

// 11. Sent on a channel. Predict: ?
func ToChannel(ch chan *Point) {
	ch <- &Point{5, 6}
}

// 12. Assigned through a pointer argument (leaking to the caller's memory).
func Leak(dst **Point) {
	p := &Point{7, 8}
	*dst = p
}
