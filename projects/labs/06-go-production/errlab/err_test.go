// errlab: what error wrapping and inspection cost, and what each shape gives
// the code that has to decide something.
//
//	go test -bench . -benchmem ./06-go-production/errlab
package errlab

import (
	"errors"
	"fmt"
	"runtime"
	"testing"
)

var ErrNotFound = errors.New("not found")

// typed carries the data a caller needs to decide, instead of a string a caller
// has to parse.
type typed struct {
	Op     string
	Key    string
	Status int
	err    error
}

func (e *typed) Error() string { return fmt.Sprintf("%s %s: %v", e.Op, e.Key, e.err) }
func (e *typed) Unwrap() error { return e.err }

var sinkErr error
var sinkBool bool
var sinkStr string

func wrap(depth int, base error) error {
	err := base
	for i := 0; i < depth; i++ {
		err = fmt.Errorf("layer %d: %w", i, err)
	}
	return err
}

func BenchmarkSentinelReturn(b *testing.B) {
	for b.Loop() {
		sinkErr = ErrNotFound // returning a sentinel allocates nothing
	}
}

func BenchmarkErrorsNew(b *testing.B) {
	for b.Loop() {
		sinkErr = errors.New("not found")
	}
}

func BenchmarkTypedError(b *testing.B) {
	for b.Loop() {
		sinkErr = &typed{Op: "get", Key: "order-1", Status: 404, err: ErrNotFound}
	}
}

func BenchmarkWrapDepth1(b *testing.B) {
	for b.Loop() {
		sinkErr = wrap(1, ErrNotFound)
	}
}

func BenchmarkWrapDepth5(b *testing.B) {
	for b.Loop() {
		sinkErr = wrap(5, ErrNotFound)
	}
}

func BenchmarkWrapDepth10(b *testing.B) {
	for b.Loop() {
		sinkErr = wrap(10, ErrNotFound)
	}
}

// BenchmarkStackCapture is what an error library that records a stack trace
// pays on every error it creates, whether or not anyone ever prints it.
func BenchmarkStackCapture(b *testing.B) {
	for b.Loop() {
		var pcs [32]uintptr
		n := runtime.Callers(2, pcs[:])
		sinkErr = fmt.Errorf("failed with %d frames: %w", n, ErrNotFound)
	}
}

func BenchmarkStackCaptureFormatted(b *testing.B) {
	for b.Loop() {
		var pcs [32]uintptr
		n := runtime.Callers(2, pcs[:])
		frames := runtime.CallersFrames(pcs[:n])
		s := ""
		for {
			f, more := frames.Next()
			s += f.Function + "\n"
			if !more {
				break
			}
		}
		sinkStr = s
	}
}

var deep1 = wrap(1, ErrNotFound)
var deep5 = wrap(5, ErrNotFound)
var deep10 = wrap(10, ErrNotFound)
var deepMiss = wrap(10, errors.New("some other failure"))

func BenchmarkIsDepth1(b *testing.B) {
	for b.Loop() {
		sinkBool = errors.Is(deep1, ErrNotFound)
	}
}

func BenchmarkIsDepth5(b *testing.B) {
	for b.Loop() {
		sinkBool = errors.Is(deep5, ErrNotFound)
	}
}

func BenchmarkIsDepth10(b *testing.B) {
	for b.Loop() {
		sinkBool = errors.Is(deep10, ErrNotFound)
	}
}

// BenchmarkIsMiss walks the whole chain and finds nothing, which is the common
// case in a handler: every check that does not match pays full depth.
func BenchmarkIsMiss(b *testing.B) {
	for b.Loop() {
		sinkBool = errors.Is(deepMiss, ErrNotFound)
	}
}

var deepTyped = wrap(5, &typed{Op: "get", Key: "k", Status: 404, err: ErrNotFound})

func BenchmarkAsDepth5(b *testing.B) {
	for b.Loop() {
		var t *typed
		sinkBool = errors.As(deepTyped, &t)
	}
}

// BenchmarkAsTypeDepth5 is the same question asked with errors.AsType (Go 1.26):
// no target pointer, no reflection, and a wrong type doesn't compile.
func BenchmarkAsTypeDepth5(b *testing.B) {
	for b.Loop() {
		_, sinkBool = errors.AsType[*typed](deepTyped)
	}
}

func BenchmarkJoin3(b *testing.B) {
	e1, e2, e3 := errors.New("a"), errors.New("b"), errors.New("c")
	for b.Loop() {
		sinkErr = errors.Join(e1, e2, e3)
	}
}

// BenchmarkMessageFormat is what logging the error costs, as distinct from
// creating it: the string is built only when someone asks for it.
func BenchmarkMessageFormat(b *testing.B) {
	for b.Loop() {
		sinkStr = deep10.Error()
	}
}
