//go:build weak

// The test suite that reaches high coverage and asserts almost nothing. Run it
// alone to see what a coverage percentage does and does not tell you:
//
//	go test -tags weak -cover -run TestWeak ./06-go-production/testlab
package testlab

import "testing"

// TestWeakCoverage executes every branch of ParseRange and checks only that it
// returned something. This is what "we have tests" can mean.
func TestWeakCoverage(t *testing.T) {
	cases := []struct {
		header string
		size   int64
	}{
		{"bytes=0-499", 1000}, {"bytes=0-0", 1000}, {"bytes=500-", 1000},
		{"bytes=-500", 1000}, {"bytes=-5000", 1000}, {"bytes=900-5000", 1000},
		{"items=0-10", 1000}, {"bytes=", 1000}, {"bytes=500", 1000},
		{"bytes=0-1,2-3", 1000}, {"bytes=abc-def", 1000}, {"bytes=-", 1000},
		{"bytes=-0", 1000}, {"bytes=1000-1200", 1000}, {"bytes=500-100", 1000},
		{"bytes=99999999999999999999-", 1000}, {"bytes=-5", 0}, {"bytes=0-5", 0},
	}
	for _, c := range cases {
		// The only property asserted is "it does not panic". This is the shape
		// of a great many real test suites.
		r, err := ParseRange(c.header, c.size)
		_, _ = r, err
	}
	t.Log("every branch executed; nothing asserted")
}
