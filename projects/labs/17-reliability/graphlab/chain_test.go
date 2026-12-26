package main

import (
	"strings"
	"testing"
	"time"
)

const s = time.Second

func TestCheck(t *testing.T) {
	r := Check([]Hop{{"app", 10 * s, 2, 0}, {"gateway", 4 * s, 3, s / 2}, {"orders", 2 * s, 1, 0}})
	if r.User != 20*s || r.Calls != 6 {
		t.Errorf("user waits %v and %d calls, want 20s and 6", r.User, r.Calls)
	}
	if len(r.Findings) != 2 || !strings.Contains(r.Findings[0], "gateway may take 13s, but app waits only 10s: its last attempt is cut off") {
		t.Errorf("findings: %q", r.Findings)
	}
	r = Check([]Hop{{"app", 5 * s, 1, 0}, {"gateway", 4 * s, 3, 0}})
	if len(r.Findings) != 1 || !strings.Contains(r.Findings[0], "attempt 3 is never seen") {
		t.Errorf("findings: %q", r.Findings)
	}
	if r = Check([]Hop{{"app", 4 * s, 1, 0}, {"gateway", s, 3, s / 4}}); len(r.Findings) != 0 {
		t.Errorf("a sound chain, and it complains: %q", r.Findings)
	}
}
