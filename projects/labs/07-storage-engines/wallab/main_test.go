package main

import (
	"errors"
	"io"
	"testing"
)

func TestEveryTruncatedPrefix(t *testing.T) {
	var log []byte
	ends := []int{0}
	for _, p := range []string{"", "a", "longer payload"} {
		log = append(log, frame([]byte(p))...)
		ends = append(ends, len(log))
	}
	for cut := 0; cut <= len(log); cut++ {
		want := 0
		for i, end := range ends {
			if end <= cut {
				want = i
			}
		}
		n, valid, err := scan(log[:cut])
		if n != want || valid != ends[want] {
			t.Fatalf("cut %d: got (%d,%d), want (%d,%d)", cut, n, valid, want, ends[want])
		}
		if cut == valid && err != nil || cut != valid && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("cut %d: unexpected error %v", cut, err)
		}
	}
}

func TestPayloadBitFlipsAndLengthBound(t *testing.T) {
	original := frame([]byte("a record whose payload must be checked"))
	for i := 8; i < len(original); i++ {
		bad := append([]byte(nil), original...)
		bad[i] ^= 1
		if _, _, err := scan(bad); !errors.Is(err, errCorrupt) {
			t.Fatalf("payload byte %d: %v", i, err)
		}
	}
	if _, _, err := scan([]byte{255, 255, 255, 255, 0, 0, 0, 0}); !errors.Is(err, errCorrupt) {
		t.Fatalf("oversize length: %v", err)
	}
}

func FuzzScan(f *testing.F) {
	f.Add(frame([]byte("seed")))
	f.Add([]byte{255, 255, 255, 255})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, valid, _ := scan(b)
		if valid < 0 || valid > len(b) {
			t.Fatalf("invalid recovered offset %d of %d", valid, len(b))
		}
	})
}
