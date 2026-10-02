//go:build findbug

// The test that finds what 35 million fuzz executions did not. Run it with:
//
//	go test -tags findbug -run TestBoundarySizes ./06-go-production/testlab
//
// It is excluded from the default build so `go test ./...` stays green; the bug
// it finds is still present in ParseRange on purpose, and ParseRangeFixed is the
// corrected version.
package testlab

import (
	"fmt"
	"testing"
)

// TestBoundarySizes enumerates the documented header forms against every small
// resource size. Coverage-guided fuzzing has no gradient toward one specific
// scalar; an exhaustive sweep of a tiny domain needs no gradient at all.
func TestBoundarySizes(t *testing.T) {
	forms := []string{"bytes=0-0", "bytes=0-499", "bytes=500-", "bytes=-1", "bytes=-500", "bytes=900-5000"}
	cases := 0
	for size := int64(0); size <= 3; size++ {
		for _, h := range forms {
			cases++
			r, err := ParseRange(h, size)
			if err != nil {
				continue
			}
			if ierr := invariants(r, size); ierr != nil {
				t.Errorf("ParseRange(%q, %d) = %+v: %v (Content-Range: %s)",
					h, size, r, ierr, r.ContentRange(size))
			}
		}
	}
	fmt.Printf("  %d cases examined (%d sizes x %d forms)\n", cases, 4, len(forms))
}

// TestBoundarySizesFixed is the same sweep against the corrected parser.
func TestBoundarySizesFixed(t *testing.T) {
	forms := []string{"bytes=0-0", "bytes=0-499", "bytes=500-", "bytes=-1", "bytes=-500", "bytes=900-5000"}
	for size := int64(0); size <= 3; size++ {
		for _, h := range forms {
			r, err := ParseRangeFixed(h, size)
			if err != nil {
				continue
			}
			if ierr := invariants(r, size); ierr != nil {
				t.Errorf("ParseRangeFixed(%q, %d) = %+v: %v", h, size, r, ierr)
			}
		}
	}
}
