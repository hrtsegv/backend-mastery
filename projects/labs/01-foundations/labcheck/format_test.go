package labcheck

import "testing"

func TestFormatAgree(t *testing.T) {
	for _, id := range []int64{0, 1, 42, 9_000_000_000} {
		if a, b := FormatSprintf(id), FormatConcat(id); a != b {
			t.Fatalf("id %d: %q != %q", id, a, b)
		}
	}
}

func BenchmarkFormatSprintf(b *testing.B) {
	for b.Loop() {
		FormatSprintf(123456789)
	}
}

func BenchmarkFormatConcat(b *testing.B) {
	for b.Loop() {
		FormatConcat(123456789)
	}
}
