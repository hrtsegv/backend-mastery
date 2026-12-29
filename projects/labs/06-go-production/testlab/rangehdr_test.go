package testlab

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden file")

// TestParseRange is the table test a careful author writes: every documented
// form, every error, named cases. It passes, and it does not find the bug.
func TestParseRange(t *testing.T) {
	const size = 1000
	for _, tc := range []struct {
		name   string
		header string
		want   Range
		errIs  error
	}{
		{"explicit range", "bytes=0-499", Range{0, 499}, nil},
		{"single byte", "bytes=0-0", Range{0, 0}, nil},
		{"open ended", "bytes=500-", Range{500, 999}, nil},
		{"suffix", "bytes=-500", Range{500, 999}, nil},
		{"suffix longer than resource", "bytes=-5000", Range{0, 999}, nil},
		{"last clamped to size", "bytes=900-5000", Range{900, 999}, nil},
		{"whole resource", "bytes=0-999", Range{0, 999}, nil},
		{"wrong unit", "items=0-10", Range{}, ErrNotBytes},
		{"empty spec", "bytes=", Range{}, ErrMalformed},
		{"no dash", "bytes=500", Range{}, ErrMalformed},
		{"multiple ranges", "bytes=0-1,2-3", Range{}, ErrMalformed},
		{"not a number", "bytes=abc-def", Range{}, ErrMalformed},
		{"bare dash", "bytes=-", Range{}, ErrMalformed},
		{"suffix zero", "bytes=-0", Range{}, ErrMalformed},
		{"first past end", "bytes=1000-1200", Range{}, ErrUnsatisfia},
		{"reversed", "bytes=500-100", Range{}, ErrUnsatisfia},
		{"overflow", "bytes=99999999999999999999-", Range{}, ErrMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRange(tc.header, size)
			if tc.errIs != nil {
				if !errors.Is(err, tc.errIs) {
					t.Fatalf("err = %v, want %v", err, tc.errIs)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// invariants are the properties a Range must satisfy for a handler to use it
// safely: they are what the fuzz target checks, and what the table above never
// states.
func invariants(r Range, size int64) error {
	switch {
	case r.First < 0:
		return fmt.Errorf("First = %d, must not be negative", r.First)
	case r.Last < r.First:
		return fmt.Errorf("Last = %d < First = %d: a handler would slice backwards", r.Last, r.First)
	case r.Last >= size:
		return fmt.Errorf("Last = %d >= size %d: a handler would read past the end", r.Last, size)
	case r.Length() <= 0:
		return fmt.Errorf("Length = %d, must be positive", r.Length())
	}
	return nil
}

// FuzzParseRange states the invariants instead of the examples. Run it with
// -fuzz to search; without -fuzz it replays the seed corpus and testdata/.
//
//	go test -run XXX -fuzz FuzzParseRange -fuzztime 30s ./06-go-production/testlab
func FuzzParseRange(f *testing.F) {
	f.Add("bytes=0-499", int64(1000))
	f.Add("bytes=-500", int64(1000))
	f.Add("bytes=500-", int64(1000))
	f.Add("items=0-1", int64(1000))

	f.Fuzz(func(t *testing.T, header string, size int64) {
		if size < 0 {
			t.Skip() // a negative resource size is not a thing
		}
		r, err := ParseRange(header, size)
		if err != nil {
			return // any rejection is acceptable; we only constrain acceptance
		}
		if ierr := invariants(r, size); ierr != nil {
			t.Fatalf("ParseRange(%q, %d) returned %+v: %v\n  Content-Range: %s",
				header, size, r, ierr, r.ContentRange(size))
		}
	})
}

// TestContentRangeGolden is a golden-file test: cheap to extend, and the diff is
// the review. Regenerate with -update, and read the diff before committing it.
func TestContentRangeGolden(t *testing.T) {
	var b strings.Builder
	for _, size := range []int64{1, 10, 1000} {
		for _, h := range []string{"bytes=0-0", "bytes=0-499", "bytes=500-", "bytes=-500", "bytes=-5000", "bytes=900-5000"} {
			r, err := ParseRange(h, size)
			if err != nil {
				fmt.Fprintf(&b, "size=%-5d %-14s -> error: %v\n", size, h, err)
				continue
			}
			fmt.Fprintf(&b, "size=%-5d %-14s -> %-18s len=%d\n", size, h, r.ContentRange(size), r.Length())
		}
	}
	got := b.String()

	path := filepath.Join("testdata", "contentrange.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Log("golden file rewritten; read the diff before committing it")
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != string(want) {
		t.Errorf("output changed.\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// FuzzParseRangeConstrained is the same target with the search space narrowed:
// the size comes from a uint16, so it is one of 65,536 values instead of 2^64.
// It doesn't help. Go's fuzzer changes an integer by at most 100 per step, from a
// value that it already has, and it keeps a step only if it reaches new code. All
// seeds here are at 1000, so size 0 is ten steps away, and nothing marks the way.
//
//	go test -run XXX -fuzz FuzzParseRangeConstrained -fuzztime 30s ./06-go-production/testlab
func FuzzParseRangeConstrained(f *testing.F) {
	f.Add("bytes=0-499", uint16(1000))
	f.Add("bytes=-500", uint16(1000))
	f.Add("bytes=500-", uint16(1000))

	f.Fuzz(func(t *testing.T, header string, rawSize uint16) {
		size := int64(rawSize)
		r, err := ParseRange(header, size)
		if err != nil {
			return
		}
		if ierr := invariants(r, size); ierr != nil {
			t.Fatalf("ParseRange(%q, %d) returned %+v: %v\n  Content-Range: %s",
				header, size, r, ierr, r.ContentRange(size))
		}
	})
}

// FuzzParseRangeNear is FuzzParseRange with one seed near a boundary. Size 0 is
// now within one step, and the bug that 35 million executions missed takes less
// than a second. A failing input is saved under testdata/fuzz/FuzzParseRangeNear
// and replayed by every later run of go test: delete that directory afterwards.
//
//	go test -run XXX -fuzz FuzzParseRangeNear -fuzztime 30s ./06-go-production/testlab
func FuzzParseRangeNear(f *testing.F) {
	f.Add("bytes=-500", int64(90))

	f.Fuzz(func(t *testing.T, header string, size int64) {
		if size < 0 {
			t.Skip()
		}
		r, err := ParseRange(header, size)
		if err != nil {
			return
		}
		if ierr := invariants(r, size); ierr != nil {
			t.Fatalf("ParseRange(%q, %d) returned %+v: %v", header, size, r, ierr)
		}
	})
}
