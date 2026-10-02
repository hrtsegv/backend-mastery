// Package testlab holds the code under test for chapter 12. The parser is a
// realistic size for a hand-written one -- an HTTP Range header -- and it has a
// bug that review and table tests both miss and fuzzing finds in under a second.
package testlab

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	ErrNotBytes   = errors.New("range: only bytes units are supported")
	ErrMalformed  = errors.New("range: malformed")
	ErrUnsatisfia = errors.New("range: unsatisfiable")
)

// Range is a resolved byte range: First and Last are inclusive offsets.
type Range struct {
	First, Last int64
}

// ParseRange parses a single-range "Range: bytes=..." header value against a
// known resource size, as RFC 9110 section 14.1.1 describes. It handles the
// three forms: "bytes=0-499", "bytes=500-" and "bytes=-500" (a suffix length).
func ParseRange(header string, size int64) (Range, error) {
	const prefix = "bytes="
	if !strings.HasPrefix(header, prefix) {
		return Range{}, ErrNotBytes
	}
	spec := strings.TrimSpace(header[len(prefix):])
	if spec == "" || strings.Contains(spec, ",") {
		return Range{}, ErrMalformed
	}

	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return Range{}, ErrMalformed
	}
	startStr, endStr := spec[:dash], spec[dash+1:]

	// Suffix form: "-500" means the last 500 bytes.
	if startStr == "" {
		if endStr == "" {
			return Range{}, ErrMalformed
		}
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n <= 0 {
			return Range{}, ErrMalformed
		}
		if n > size {
			n = size
		}
		return Range{First: size - n, Last: size - 1}, nil
	}

	first, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || first < 0 {
		return Range{}, ErrMalformed
	}
	if first >= size {
		return Range{}, ErrUnsatisfia
	}

	// Open-ended form: "500-" means from 500 to the end.
	if endStr == "" {
		return Range{First: first, Last: size - 1}, nil
	}

	last, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil {
		return Range{}, ErrMalformed
	}
	if last >= size {
		last = size - 1
	}
	// The bug: "last < first" is rejected, but the comparison is made after
	// clamping, and nothing rejects a negative Last. A spec like "0--1" parses
	// endStr as "-1"... and ParseInt accepts it.
	if last < first {
		return Range{}, ErrUnsatisfia
	}
	return Range{First: first, Last: last}, nil
}

// ContentRange renders the response header. A handler would then serve
// data[r.First : r.Last+1], so a Range that violates the invariants here is a
// slice panic or a wrong read in the caller.
func (r Range) ContentRange(size int64) string {
	return fmt.Sprintf("bytes %d-%d/%d", r.First, r.Last, size)
}

// Length is what a handler uses to size its read.
func (r Range) Length() int64 { return r.Last - r.First + 1 }

// ParseRangeFixed is ParseRange with the boundary bug corrected: a resource of
// zero length cannot satisfy any range, and the suffix form must not produce an
// empty range. The two added checks are the whole fix.
func ParseRangeFixed(header string, size int64) (Range, error) {
	if size <= 0 {
		return Range{}, ErrUnsatisfia // nothing can be satisfied from an empty resource
	}
	r, err := ParseRange(header, size)
	if err != nil {
		return Range{}, err
	}
	if r.Length() <= 0 {
		return Range{}, ErrUnsatisfia
	}
	return r, nil
}
