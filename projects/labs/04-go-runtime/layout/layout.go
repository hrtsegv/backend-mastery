// Package layout demonstrates struct field alignment and padding, and the
// cost of false sharing between cores.
package layout

import "sync/atomic"

// Bad field order: bool, int64, bool, int64, bool → padding between each.
type Bad struct {
	A bool
	B int64
	C bool
	D int64
	E bool
}

// Same fields, ordered largest-first: the padding collapses.
type Good struct {
	B int64
	D int64
	A bool
	C bool
	E bool
}

// Two counters in one cache line: separate variables, same 64-byte line.
type Shared struct {
	A atomic.Int64
	B atomic.Int64
}

// The same two counters, padded onto separate cache lines.
type Padded struct {
	A atomic.Int64
	_ [56]byte // 64-byte line minus the 8-byte counter
	B atomic.Int64
	_ [56]byte
}
